package validate

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type sensitiveVariableReferences struct{}

// SensitiveVariableReferences marks every variable referenced from a sensitive resource
// field (a field listed in the resource type's sensitive_fields, such as a secret's value)
// as sensitive, then validates that a sensitive variable, and a reference to a sensitive
// resource field or to a resource that has one, is only used in places that are themselves
// sensitive: a sensitive resource field or another sensitive variable. Anywhere else the
// secret would end up in plain text in the deployed resource or in CLI output.
//
// It inspects unresolved references, so it must run before variable resolution.
func SensitiveVariableReferences() bundle.Mutator {
	return &sensitiveVariableReferences{}
}

func (m *sensitiveVariableReferences) Name() string {
	return "validate:sensitive_variable_references"
}

// variableReference is an unresolved reference to the variable name, found in value at path.
type variableReference struct {
	path  dyn.Path
	name  string
	value dyn.Value
}

// fieldReference is an unresolved reference to the resource field target, found in value at path.
type fieldReference struct {
	path   dyn.Path
	target dyn.Path
	value  dyn.Value
}

func (m *sensitiveVariableReferences) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	refs, fieldRefs := unresolvedReferences(b.Config.Value())

	err := inferSensitiveVariables(b, refs)
	if err != nil {
		return diag.FromErr(err)
	}

	var diags diag.Diagnostics
	for _, r := range refs {
		if !isSensitiveVariable(b, r.name) || isSensitiveLocation(b, r.path) {
			continue
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Sensitive variable %q is used in a non-sensitive field", r.name),
			Detail: fmt.Sprintf(`The variable "%s" is sensitive, so its value must not appear in plain text.
A variable is sensitive when it is marked with "sensitive: true" or used as the value of a sensitive resource field (such as resources.secrets.*.value). It can only be used in such a field or in the definition of another sensitive variable.`, r.name),
			Locations: r.value.Locations(),
			Paths:     dyn.ToStructPaths(r.path),
		})
	}
	for _, r := range fieldRefs {
		if !dresources.RefersToSensitiveResourceField(r.target) || isSensitiveLocation(b, r.path) {
			continue
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Sensitive resource field %q is used in a non-sensitive field", r.target.String()),
			Detail: fmt.Sprintf(`The field "%s" is sensitive, so its value must not appear in plain text, but "%s" refers to it.
A sensitive resource field can only be referenced from a sensitive resource field or from the definition of a sensitive variable.`, r.target, r.path),
			Locations: r.value.Locations(),
			Paths:     dyn.ToStructPaths(r.path),
		})
	}
	return diags
}

// unresolvedReferences collects the unresolved variable and resource field references in the config.
func unresolvedReferences(root dyn.Value) ([]variableReference, []fieldReference) {
	var refs []variableReference
	var fieldRefs []fieldReference
	_ = dyn.WalkReadOnly(root, func(p dyn.Path, v dyn.Value) error {
		// Target overrides are merged into the root before this runs; walking them
		// too would report the same reference twice and flag targets not being deployed.
		if len(p) == 1 && p[0].Key() == "targets" {
			return dyn.ErrSkip
		}
		// SetVariables copies the default into the value; skip the copy so that a
		// reference in the default is reported once.
		if len(p) == 3 && p[0].Key() == "variables" && p[2].Key() == "value" {
			d, err := dyn.GetByPath(root, dyn.NewPath(p[0], p[1], dyn.Key("default")))
			if err == nil && reflect.DeepEqual(d.AsAny(), v.AsAny()) {
				return dyn.ErrSkip
			}
		}
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		for _, r := range ref.References() {
			// The walk reuses the path's backing array for sibling nodes.
			if name, ok := dynvar.VariableName(r); ok {
				refs = append(refs, variableReference{path: slices.Clone(p), name: name, value: v})
			} else if target, ok := referencedField(r); ok {
				fieldRefs = append(fieldRefs, fieldReference{path: slices.Clone(p), target: target, value: v})
			}
		}
		return nil
	})
	return refs, fieldRefs
}

// inferSensitiveVariables marks every variable referenced from a sensitive resource
// field as sensitive, so the marker does not have to be repeated on such a variable.
func inferSensitiveVariables(b *bundle.Bundle, refs []variableReference) error {
	return b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		for _, r := range refs {
			// A reference to an undeclared variable is reported by variable resolution.
			v, ok := b.Config.Variables[r.name]
			if !ok || config.IsExplicitlyEnabled(v.Sensitive) || !dresources.IsSensitiveResourceField(r.path) {
				continue
			}
			var err error
			root, err = dyn.SetByPath(root, dyn.NewPath(dyn.Key("variables"), dyn.Key(r.name), dyn.Key("sensitive")), dyn.V(true))
			if err != nil {
				return dyn.InvalidValue, err
			}
		}
		return root, nil
	})
}

// SensitiveVariables returns the variables that are sensitive in the configuration
// root: marked with "sensitive: true" or referenced from a sensitive resource field,
// as [SensitiveVariableReferences] infers it. Target sections are not read; pass a
// target's value as root to get those its references make sensitive.
func SensitiveVariables(root dyn.Value) map[string]bool {
	out := map[string]bool{}
	if m, ok := root.Get("variables").AsMap(); ok {
		for _, pair := range m.Pairs() {
			if sensitive, ok := pair.Value.Get("sensitive").AsBool(); ok && sensitive {
				out[pair.Key.MustString()] = true
			}
		}
	}
	refs, _ := unresolvedReferences(root)
	for _, r := range refs {
		if dresources.IsSensitiveResourceField(r.path) {
			out[r.name] = true
		}
	}
	return out
}

// SensitiveLocationFunc returns a function that reports whether a value at a path may
// hold a secret, using the same set of sensitive variables as SensitiveVariables, so
// that output rendered after an early error redacts the same variables everywhere.
func SensitiveLocationFunc(b *bundle.Bundle) func(dyn.Path) bool {
	sensitive := SensitiveVariables(b)
	return func(p dyn.Path) bool {
		if len(p) >= 2 && p[0].Key() == "variables" {
			return sensitive[p[1].Key()]
		}
		return dresources.IsSensitiveResourceField(p)
	}
}

func isSensitiveVariable(b *bundle.Bundle, name string) bool {
	// A variable declared without a body is nil until InitializeVariables runs, and
	// SensitiveVariables can run after loading stopped before that.
	v := b.Config.Variables[name]
	return v != nil && config.IsExplicitlyEnabled(v.Sensitive)
}

// referencedField returns the resource field a reference like "resources.secrets.s.value" points to.
func referencedField(ref string) (dyn.Path, bool) {
	p, err := dyn.NewPathFromString(ref)
	if err != nil || len(p) < 1 || p[0].Key() != "resources" {
		return nil, false
	}
	return p, true
}

// isSensitiveLocation reports whether a value at path p may hold a secret: it is part
// of the definition of a sensitive variable or a sensitive resource field.
func isSensitiveLocation(b *bundle.Bundle, p dyn.Path) bool {
	if len(p) >= 2 && p[0].Key() == "variables" {
		return isSensitiveVariable(b, p[1].Key())
	}
	return dresources.IsSensitiveResourceField(p)
}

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
// as sensitive, then validates that a sensitive variable is only referenced from places
// that are themselves sensitive: a sensitive resource field or another sensitive variable.
// Anywhere else the secret would end up in plain text in the deployed resource or in CLI
// output.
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

func (m *sensitiveVariableReferences) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	refs := variableReferences(b.Config.Value())

	err := inferSensitiveVariables(b, refs)
	if err != nil {
		return diag.FromErr(err)
	}

	var diags diag.Diagnostics
	for _, r := range refs {
		if !isSensitiveVariable(b, r.name) || IsSensitiveLocation(b, r.path) {
			continue
		}
		diags = append(diags, sensitiveReferenceDiagnostic(r))
	}
	return diags
}

// SensitiveVariableReferencesIn reports the references to sensitive variables in v, the
// value at path p, that are not in a sensitive location. It checks a value that the config
// did not hold when SensitiveVariableReferences ran, such as a view definition loaded from
// its file_path, so it must run before variable resolution too.
func SensitiveVariableReferencesIn(b *bundle.Bundle, p dyn.Path, v dyn.Value) diag.Diagnostics {
	var diags diag.Diagnostics
	_ = dyn.WalkReadOnly(v, func(rel dyn.Path, v dyn.Value) error {
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		path := slices.Concat(p, rel)
		for _, r := range ref.References() {
			name, ok := dynvar.VariableName(r)
			if !ok || !isSensitiveVariable(b, name) || IsSensitiveLocation(b, path) {
				continue
			}
			diags = append(diags, sensitiveReferenceDiagnostic(variableReference{path: path, name: name, value: v}))
		}
		return nil
	})
	return diags
}

func sensitiveReferenceDiagnostic(r variableReference) diag.Diagnostic {
	return diag.Diagnostic{
		Severity: diag.Error,
		Summary:  fmt.Sprintf("Sensitive variable %q is used in a non-sensitive field", r.name),
		Detail: fmt.Sprintf(`The variable "%s" is sensitive, so its value must not appear in plain text.
A variable is sensitive when it is marked with "sensitive: true" or used as the value of a sensitive resource field (such as resources.secrets.*.value). It can only be used in such a field or in the definition of another sensitive variable.`, r.name),
		Locations: r.value.Locations(),
		Paths:     dyn.ToStructPaths(r.path),
	}
}

// variableReferences collects the unresolved variable references in the config.
func variableReferences(root dyn.Value) []variableReference {
	var refs []variableReference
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
			name, ok := dynvar.VariableName(r)
			if !ok {
				continue
			}
			// The walk reuses the path's backing array for sibling nodes.
			refs = append(refs, variableReference{path: slices.Clone(p), name: name, value: v})
		}
		return nil
	})
	return refs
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

func isSensitiveVariable(b *bundle.Bundle, name string) bool {
	v, ok := b.Config.Variables[name]
	return ok && config.IsExplicitlyEnabled(v.Sensitive)
}

// IsSensitiveLocation reports whether a value at path p may hold a secret: it is part
// of the definition of a sensitive variable or a sensitive resource field.
func IsSensitiveLocation(b *bundle.Bundle, p dyn.Path) bool {
	if len(p) >= 2 && p[0].Key() == "variables" {
		return isSensitiveVariable(b, p[1].Key())
	}
	return dresources.IsSensitiveResourceField(p)
}

package validate

import (
	"context"
	"fmt"
	"reflect"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/reftable"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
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
	path  *structpath.PathNode
	name  string
	value structvar.View
}

// fieldReference is an unresolved reference to the resource field target, found in value at path.
type fieldReference struct {
	path   *structpath.PathNode
	target *structpath.PathNode
	value  structvar.View
}

func (m *sensitiveVariableReferences) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	refs, fieldRefs := unresolvedReferences(b.Config.View())

	inferSensitiveVariables(b, refs)

	var diags diag.Diagnostics
	for _, r := range refs {
		if !isSensitiveVariable(b, r.name) || IsSensitiveLocation(b, r.path) {
			continue
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Sensitive variable %q is used in a non-sensitive field", r.name),
			Detail: fmt.Sprintf(`The variable "%s" is sensitive, so its value must not appear in plain text.
A variable is sensitive when it is marked with "sensitive: true" or used as the value of a sensitive resource field (such as resources.secrets.*.value). It can only be used in such a field or in the definition of another sensitive variable.`, r.name),
			Locations: r.value.Locations(),
			Paths:     []*structpath.PathNode{r.path},
		})
	}
	for _, r := range fieldRefs {
		if !dresources.RefersToSensitiveResourceField(r.target) || IsSensitiveLocation(b, r.path) {
			continue
		}
		diags = append(diags, diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("Sensitive resource field %q is used in a non-sensitive field", r.target.String()),
			Detail: fmt.Sprintf(`The field "%s" is sensitive, so its value must not appear in plain text, but "%s" refers to it.
A sensitive resource field can only be referenced from a sensitive resource field or from the definition of a sensitive variable.`, r.target, r.path),
			Locations: r.value.Locations(),
			Paths:     []*structpath.PathNode{r.path},
		})
	}
	return diags
}

// unresolvedReferences collects the unresolved variable and resource field references in the config.
func unresolvedReferences(root structvar.View) ([]variableReference, []fieldReference) {
	var refs []variableReference
	var fieldRefs []fieldReference
	_ = structvar.Walk(root, func(p *structpath.PathNode, v structvar.View) error {
		// Target overrides are merged into the root before this runs; walking them
		// too would report the same reference twice and flag targets not being deployed.
		if p.Len() == 1 && p.KeyAt(0) == "targets" {
			return structvar.ErrSkip
		}
		// SetVariables copies the default into the value; skip the copy so that a
		// reference in the default is reported once.
		if p.Len() == 3 && p.KeyAt(0) == "variables" && p.KeyAt(2) == "value" {
			d := root.Get("variables").Get(p.KeyAt(1)).Get("default")
			if d.IsValid() && reflect.DeepEqual(d.AsAny(), v.AsAny()) {
				return structvar.ErrSkip
			}
		}
		s, ok := v.AsString()
		if !ok {
			return nil
		}
		ref, ok := structvar.NewRef(s)
		if !ok {
			return nil
		}
		for _, r := range ref.References() {
			if name, ok := reftable.VariableName(r); ok {
				refs = append(refs, variableReference{path: p, name: name, value: v})
			} else if target, ok := referencedField(r); ok {
				fieldRefs = append(fieldRefs, fieldReference{path: p, target: target, value: v})
			}
		}
		return nil
	})
	return refs, fieldRefs
}

// inferSensitiveVariables marks every variable referenced from a sensitive resource
// field as sensitive, so the marker does not have to be repeated on such a variable.
func inferSensitiveVariables(b *bundle.Bundle, refs []variableReference) {
	for _, r := range refs {
		// A reference to an undeclared variable is reported by variable resolution.
		v, ok := b.Config.Variables[r.name]
		if !ok || v == nil || config.IsExplicitlyEnabled(v.Sensitive) || !dresources.IsSensitiveResourceField(r.path) {
			continue
		}
		v.Sensitive = new(true)
	}
}

// SensitiveVariables returns the variables that are sensitive in the configuration
// root: marked with "sensitive: true" or referenced from a sensitive resource field,
// as [SensitiveVariableReferences] infers it. Target sections are not read; pass a
// target's value as root to get those its references make sensitive.
func SensitiveVariables(root structvar.View) map[string]bool {
	out := map[string]bool{}
	for name, v := range root.Get("variables").MapItems() {
		if sensitive, ok := v.Get("sensitive").AsBool(); ok && sensitive {
			out[name] = true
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

func isSensitiveVariable(b *bundle.Bundle, name string) bool {
	v, ok := b.Config.Variables[name]
	return ok && v != nil && config.IsExplicitlyEnabled(v.Sensitive)
}

// referencedField returns the resource field a reference like "resources.secrets.s.value" points to.
func referencedField(ref string) (*structpath.PathNode, bool) {
	p, err := structpath.ParsePath(ref)
	if err != nil || p.Len() < 1 || p.KeyAt(0) != "resources" {
		return nil, false
	}
	return p, true
}

// IsSensitiveLocation reports whether a value at path p may hold a secret: it is part
// of the definition of a sensitive variable or a sensitive resource field.
func IsSensitiveLocation(b *bundle.Bundle, p *structpath.PathNode) bool {
	if p.Len() >= 2 && p.KeyAt(0) == "variables" {
		return isSensitiveVariable(b, p.KeyAt(1))
	}
	return dresources.IsSensitiveResourceField(p)
}

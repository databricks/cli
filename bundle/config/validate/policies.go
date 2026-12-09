package validate

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// policyIDKeys are the policies fields that compose the policy's ID. The API marks them required
// on create only in prose, so the generated required-field validation does not cover them.
var policyIDKeys = []string{"on_securable_type", "on_securable_fullname", "name"}

// Policies rejects policies that bundles cannot deploy: any policy type other than
// POLICY_TYPE_SERVICE, which is the only one supported for now, and a policy without the fields
// its ID is made of.
func Policies() bundle.ReadOnlyMutator {
	return &policies{}
}

type policies struct{ bundle.RO }

func (*policies) Name() string {
	return "validate:policies"
}

func (*policies) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.Key("policies"), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			// Nil entries are reported by AllResourcesHaveValues.
			if _, ok := v.AsMap(); !ok {
				return v, nil
			}
			key := p[2].Key()

			for _, field := range policyIDKeys {
				if _, ok := v.Get(field).AsString(); !ok {
					diags = append(diags, diag.Diagnostic{
						Severity:  diag.Error,
						Summary:   "policies." + key + ": " + field + " is required",
						Locations: v.Locations(),
						Paths:     dyn.ToStructPaths(p),
					})
				}
			}

			// A missing policy_type is reported by Required.
			policyType := v.Get("policy_type")
			value, ok := policyType.AsString()
			if !ok || dynvar.ContainsVariableReference(value) || value == string(catalog.PolicyTypePolicyTypeService) {
				return v, nil
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "policies." + key + ": policy_type " + value + " is not supported; bundles support only service policies (POLICY_TYPE_SERVICE) for now",
				Locations: policyType.Locations(),
				Paths:     dyn.ToStructPaths(p.Append(dyn.Key("policy_type"))),
			})
			return v, nil
		},
	)
	if err != nil {
		diags = append(diags, diag.FromErr(err)...)
	}

	return diags
}

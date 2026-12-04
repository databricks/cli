package validate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

// StarResourceKey records in telemetry whether a resource key in the config contains
// "*" and warns about such keys when a --select selector contains "*". While such a key
// exists, a selector containing "*" must name a resource exactly: patterns are refused
// (see deployplan.ResolveSelectors). Selectors without "*" are not affected, so they
// get no warning, and neither does a command without --select, which would otherwise
// fail "bundle validate --strict".
func StarResourceKey() bundle.Mutator {
	return &starResourceKey{}
}

type starResourceKey struct{}

func (v *starResourceKey) Name() string {
	return "validate:star_resource_key"
}

func (v *starResourceKey) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	selectHasStar := slices.ContainsFunc(b.Select, func(s string) bool { return strings.Contains(s, "*") })

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			key := p[len(p)-1].Key()
			if !strings.Contains(key, "*") {
				return v, nil
			}
			b.Telemetry.ResourceKeyHasStar = true
			if !selectHasStar {
				return v, nil
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   fmt.Sprintf("resource key %q contains \"*\", so --select patterns are refused until it is renamed (renaming a resource key recreates the resource)", key),
				Locations: v.Locations(),
				Paths:     dyn.ToStructPaths(p),
			})
			return v, nil
		},
	)
	// Map iteration order is random; keep the output stable.
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		return strings.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	if err != nil {
		diags = append(diags, diag.FromErr(err)...)
	}

	return diags
}

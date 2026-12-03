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

// ReservedResourceKey records in telemetry whether a resource key contains "*" and,
// when --select is used, warns about it. A --select selector containing "*" is a
// pattern (e.g. "jobs.*" or "etl_*"), and patterns are refused while such a key
// exists (see deployplan.ResolveSelectors). Without --select the key is harmless, so
// it does not warn, which would fail "bundle validate --strict".
func ReservedResourceKey() bundle.Mutator {
	return &reservedResourceKey{}
}

type reservedResourceKey struct{}

func (v *reservedResourceKey) Name() string {
	return "validate:reserved_resource_key"
}

func (v *reservedResourceKey) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			key := p[len(p)-1].Key()
			if !strings.Contains(key, "*") {
				return v, nil
			}
			b.Telemetry.ResourceKeyHasStar = true
			if len(b.Select) == 0 {
				return v, nil
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Warning,
				Summary:   fmt.Sprintf("resource key %q contains \"*\"; --select patterns cannot be used until it is renamed", key),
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

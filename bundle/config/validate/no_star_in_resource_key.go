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

// renameResourceKeyDetail tells the user how to rename a resource key that is not allowed.
const renameResourceKeyDetail = "Rename the key. Renaming a deployed resource deletes it and creates it again under the new key; to keep it, run `bundle deployment unbind` first, then bind it again under the new key."

// NoStarInResourceKey rejects resource keys containing "*". Such a resource is
// practically unusable already: a reference to it (${resources.jobs.foo*bar.id})
// doesn't parse, so nothing can point at it, and it can't have permissions or
// grants. "*" is also how --select spells a pattern.
func NoStarInResourceKey() bundle.Mutator {
	return &noStarInResourceKey{}
}

type noStarInResourceKey struct{}

func (m *noStarInResourceKey) Name() string {
	return "validate:no_star_in_resource_key"
}

func (m *noStarInResourceKey) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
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
			severity := diag.Error
			if b.AllowStarInResourceKey {
				severity = diag.Warning
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  severity,
				Summary:   fmt.Sprintf("resource key %q contains \"*\", which is not allowed", key),
				Detail:    renameResourceKeyDetail,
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

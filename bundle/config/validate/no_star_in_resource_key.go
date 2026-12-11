package validate

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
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

	for _, group := range b.Config.Resources.AllResources() {
		for key := range group.Resources {
			if !strings.Contains(key, "*") {
				continue
			}
			b.Telemetry.ResourceKeyHasStar = true
			severity := diag.Error
			if b.AllowStarInResourceKey {
				severity = diag.Warning
			}
			p := structpath.NewPath(nil, "resources", group.Description.PluralName, key)
			diags = append(diags, diag.Diagnostic{
				Severity:  severity,
				Summary:   fmt.Sprintf("resource key %q contains \"*\", which is not allowed", key),
				Detail:    renameResourceKeyDetail,
				Locations: b.Config.GetLocationsOfExact(p),
				Paths:     []*structpath.PathNode{p},
			})
		}
	}
	// Map iteration order is random; keep the output stable.
	slices.SortFunc(diags, func(a, b diag.Diagnostic) int {
		return strings.Compare(a.Paths[0].String(), b.Paths[0].String())
	})
	return diags
}

package validate

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type noPathSyntaxInResourceKey struct{ bundle.RO }

// NoPathSyntaxInResourceKey rejects resource keys that contain "." or "[".
// The deployment engine identifies a resource by a path string such as
// "resources.jobs.<key>" and parses it back into components, so such a key
// resolves to a different resource path. With b.AllowStarInResourceKey it only
// warns, like NoStarInResourceKey.
func NoPathSyntaxInResourceKey() bundle.ReadOnlyMutator {
	return &noPathSyntaxInResourceKey{}
}

func (m *noPathSyntaxInResourceKey) Name() string {
	return "validate:no_path_syntax_in_resource_key"
}

func (m *noPathSyntaxInResourceKey) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	severity := diag.Error
	if b.AllowStarInResourceKey {
		severity = diag.Warning
	}

	for _, group := range b.Config.Resources.AllResources() {
		for key := range group.Resources {
			if !strings.ContainsAny(key, ".[") {
				continue
			}
			p := structpath.NewPath(nil, "resources", group.Description.PluralName, key)
			diags = append(diags, diag.Diagnostic{
				Severity:  severity,
				Summary:   fmt.Sprintf("resource key %q must not contain \".\" or \"[\"", key),
				Detail:    renameResourceKeyDetail,
				Locations: b.Config.GetLocationsOfExact(p),
				Paths:     []*structpath.PathNode{p},
			})
		}
	}

	sortDiagnostics(diags)

	return diags
}

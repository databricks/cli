package validate

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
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

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			key := p[2].Key()
			if strings.ContainsAny(key, ".[") {
				diags = append(diags, diag.Diagnostic{
					Severity:  severity,
					Summary:   fmt.Sprintf("resource key %q must not contain \".\" or \"[\"", key),
					Detail:    renameResourceKeyDetail,
					Locations: v.Locations(),
					Paths:     dyn.ToStructPaths(p),
				})
			}
			return v, nil
		},
	)
	if err != nil {
		return diag.FromErr(err)
	}

	sortDiagnostics(diags)

	return diags
}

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

// NoDotInResourceKey rejects resource keys containing ".". Resource keys are joined
// with "." into paths such as resources.jobs.<key> and ${resources.jobs.<key>.id}, so a
// dotted key can't be told apart from a nested field: planning such a bundle crashed.
// No release could deploy one, so this is an error in every command.
func NoDotInResourceKey() bundle.Mutator {
	return &noDotInResourceKey{}
}

type noDotInResourceKey struct{}

func (m *noDotInResourceKey) Name() string {
	return "validate:no_dot_in_resource_key"
}

func (m *noDotInResourceKey) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	_, err := dyn.MapByPattern(
		b.Config.Value(),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()),
		func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			key := p[len(p)-1].Key()
			if !strings.Contains(key, ".") {
				return v, nil
			}
			diags = append(diags, diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("resource key %q contains \".\", which is not allowed", key),
				Detail:    "Rename the key, for example by replacing \".\" with \"_\".",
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

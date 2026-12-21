package validate

import (
	"context"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

// LibraryType rejects a library entry that sets none of the library types, for example
// because of a typo such as "wheel" for "whl" (only a warning, and the field is dropped).
// The API rejects such an entry, and plan cannot compare cluster libraries without a type:
// they are matched by it. With b.AllowStarInResourceKey (destroy, summary, unbind) it only
// warns: those commands send no libraries, and destroy worked on such a config before.
func LibraryType() bundle.ReadOnlyMutator {
	return &libraryType{}
}

type libraryType struct{ bundle.RO }

func (*libraryType) Name() string {
	return "validate:library_type"
}

func (*libraryType) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	severity := diag.Error
	if b.AllowStarInResourceKey {
		severity = diag.Warning
	}

	check := func(p *structpath.PathNode, libs *[]compute.Library) bool {
		for i, lib := range *libs {
			ip := structpath.NewIndex(p, i)
			// A whole-entry reference is checked where the referenced entry is defined.
			if b.Config.IsReferenceAt(ip) || hasLibraryType(lib) {
				continue
			}
			diags = diags.Append(diag.Diagnostic{
				Severity:  severity,
				Summary:   "library type is required",
				Detail:    "Set one of whl, jar, pypi, maven, cran or requirements",
				Locations: b.Config.GetLocationsOf(ip),
				Paths:     []*structpath.PathNode{ip},
			})
		}
		return true
	}

	r := &b.Config.Resources
	for _, nested := range []bool{false, true} {
		r.IterateTaskLibraries(nested, check)
	}
	r.IterateClusterLibraries(check)
	for _, name := range slices.Sorted(maps.Keys(r.ClusterPolicies)) {
		if policy := r.ClusterPolicies[name]; policy != nil && policy.Libraries != nil {
			check(structpath.NewPath(nil, "resources", "cluster_policies", name, "libraries"), &policy.Libraries)
		}
	}

	sortDiagnostics(diags)
	return diags
}

// hasLibraryType reports whether lib sets one of the library types (egg is accepted but
// not suggested in the error: it is deprecated).
func hasLibraryType(lib compute.Library) bool {
	return lib.Whl != "" || lib.Jar != "" || lib.Pypi != nil || lib.Maven != nil || lib.Cran != nil ||
		lib.Requirements != "" || lib.Egg != "" //nolint:staticcheck // a deprecated type still sets the library type
}

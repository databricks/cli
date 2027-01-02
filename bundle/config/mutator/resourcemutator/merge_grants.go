package resourcemutator

import (
	"context"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/catalog"
)

// grantResourceTypes are the resource types whose grants are merged by principal.
var grantResourceTypes = []string{
	"catalogs",
	"schemas",
	"external_locations",
	"secrets",
	"volumes",
	"registered_models",
	"vector_search_indexes",
}

type mergeGrants struct{}

// MergeGrants returns a mutator that deduplicates grant entries.
// It merges entries with the same principal and deduplicates privileges.
func MergeGrants() bundle.Mutator {
	return &mergeGrants{}
}

func (m *mergeGrants) Name() string {
	return "MergeGrants"
}

func (m *mergeGrants) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	type resourceGrants struct {
		typ, name string
		grants    *[]catalog.PrivilegeAssignment
	}
	var all []resourceGrants
	b.Config.Resources.IterateAllGrants(func(typ, name string, grants *[]catalog.PrivilegeAssignment) bool {
		if slices.Contains(grantResourceTypes, typ) {
			all = append(all, resourceGrants{typ, name, grants})
		}
		return true
	})
	// In one batch, so that the locations of all resources are copied once, not once per resource.
	var err error
	b.Config.Update(func(sv *structvar.StructVar) {
		for _, g := range all {
			if err = mergeGrantsOf(sv, g.typ, g.name, g.grants); err != nil {
				return
			}
		}
	})
	return diag.FromErr(err)
}

// mergeGrantsOf merges the grants of the resource name of type typ by principal, and
// deduplicates the privileges of each grant.
func mergeGrantsOf(sv *structvar.StructVar, typ, name string, grants *[]catalog.PrivilegeAssignment) error {
	if len(*grants) == 0 {
		return nil
	}

	// Merge grant entries by principal. This concatenates privileges
	// for entries with the same principal via the standard merge semantics.
	path := structpath.NewPath(nil, "resources", typ, name, "grants")
	err := sv.MergeElementsByKey(path, "principal", func(v structvar.View) string {
		s, _ := v.AsString()
		return s
	}, false)
	if err != nil {
		return err
	}

	// Deduplicate privileges within each grant entry (the merge replaced the slice).
	gs := *grants
	for i := range gs {
		privileges, sources := deduplicatePrivileges(gs[i].Privileges)
		if len(privileges) == len(gs[i].Privileges) {
			continue
		}
		gs[i].Privileges = privileges
		sv.UpdateSequence(structpath.NewPath(path, i, "privileges"), sources)
	}
	return nil
}

// deduplicatePrivileges removes duplicate privileges, preserving the order of first
// appearance. It also returns, for every remaining privilege, its index in the input.
func deduplicatePrivileges(in []catalog.Privilege) ([]catalog.Privilege, [][]int) {
	seen := make(map[catalog.Privilege]bool, len(in))
	out := make([]catalog.Privilege, 0, len(in))
	sources := make([][]int, 0, len(in))
	for i, p := range in {
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
		sources = append(sources, []int{i})
	}
	return out, sources
}

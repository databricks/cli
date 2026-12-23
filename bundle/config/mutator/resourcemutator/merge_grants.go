package resourcemutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/dyn/merge"
)

// grantsPattern matches the grants of every resource. Only resource types that
// support grants have the field.
var grantsPattern = dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey(), dyn.Key("grants"))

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
	return diag.FromErr(b.Config.Mutate(m.merge))
}

func (m *mergeGrants) merge(v dyn.Value) (dyn.Value, error) {
	if v.Kind() == dyn.KindNil {
		return v, nil
	}

	referenced := referencedPaths(v)
	return dyn.MapByPattern(v, grantsPattern, func(p dyn.Path, grants dyn.Value) (dyn.Value, error) {
		entries, ok := grants.AsSequence()
		// A reference that points into the list would change meaning when entries move.
		if !ok || isReferenced(referenced, p) {
			return grants, nil
		}
		return mergeGrantEntries(entries, grants.Locations())
	})
}

// mergeGrantEntries merges entries with the same principal and deduplicates their
// privileges, keeping the order of first appearance. This runs before ${resources...}
// references are resolved, so an entry whose privileges hold one stays as written:
// merging it with a literal list fails, and a value that duplicates a privilege
// already in the list would make every plan show an update.
func mergeGrantEntries(entries []dyn.Value, locations []diag.Location) (dyn.Value, error) {
	out := make([]dyn.Value, 0, len(entries))
	merged := make(map[string]int, len(entries))
	for _, entry := range entries {
		principal, ok := mergeablePrincipal(entry)
		if !ok {
			out = append(out, entry)
			continue
		}
		i, seen := merged[principal]
		if !seen {
			merged[principal] = len(out)
			out = append(out, entry)
			continue
		}
		// Entries with the same principal expression resolve to the same principal.
		nv, err := merge.Merge(out[i], entry)
		if err != nil {
			return dyn.InvalidValue, err
		}
		out[i] = nv
	}

	for _, i := range merged {
		nv, err := dyn.Map(out[i], "privileges", deduplicateSequence)
		if err != nil {
			return dyn.InvalidValue, err
		}
		out[i] = nv
	}
	return dyn.NewValue(out, locations), nil
}

// mergeablePrincipal returns the principal of an entry whose privileges are literal
// (or absent), and false for any other entry.
func mergeablePrincipal(entry dyn.Value) (string, bool) {
	if entry.Kind() != dyn.KindMap {
		return "", false
	}
	principal, ok := entry.Get("principal").AsString()
	if !ok {
		return "", false
	}
	privileges := entry.Get("privileges")
	switch privileges.Kind() {
	case dyn.KindInvalid, dyn.KindNil:
		return principal, true
	case dyn.KindSequence:
	default:
		return "", false
	}
	for _, privilege := range privileges.MustSequence() {
		s, ok := privilege.AsString()
		if !ok || dynvar.ContainsVariableReference(s) {
			return "", false
		}
	}
	return principal, true
}

// referencedPaths returns the paths of every ${...} reference in the configuration.
func referencedPaths(v dyn.Value) []dyn.Path {
	var paths []dyn.Path
	_ = dyn.WalkReadOnly(v, func(_ dyn.Path, v dyn.Value) error {
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		for _, r := range ref.References() {
			if p, err := dyn.NewPathFromString(r); err == nil {
				paths = append(paths, p)
			}
		}
		return nil
	})
	return paths
}

func isReferenced(referenced []dyn.Path, p dyn.Path) bool {
	for _, r := range referenced {
		if r.HasPrefix(p) {
			return true
		}
	}
	return false
}

// deduplicateSequence removes duplicate values from a dyn sequence,
// preserving the order of first appearance.
func deduplicateSequence(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
	elements, ok := v.AsSequence()
	if !ok {
		return v, nil
	}

	seen := make(map[string]bool, len(elements))
	out := make([]dyn.Value, 0, len(elements))
	for _, elem := range elements {
		key, _ := elem.AsString()
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, elem)
	}

	return dyn.NewValue(out, v.Locations()), nil
}

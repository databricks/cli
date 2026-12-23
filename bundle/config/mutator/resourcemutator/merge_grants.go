package resourcemutator

import (
	"context"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/merge"
)

// resourcePattern matches every resource. Only resource types that support grants
// have the field.
var resourcePattern = dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey())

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
	return diag.FromErr(b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		return mergeAllGrants(v, func(p dyn.Path) {
			if b.MergedGrants == nil {
				b.MergedGrants = map[string]bool{}
			}
			b.MergedGrants[p.String()] = true
		})
	}))
}

func (m *mergeGrants) merge(v dyn.Value) (dyn.Value, error) {
	return mergeAllGrants(v, func(dyn.Path) {})
}

// mergeAllGrants merges the grants of every resource and calls changed with the path of
// each list whose entries it merged and of each privileges list it shortened, since
// an index into them now counts the merged elements.
func mergeAllGrants(v dyn.Value, changed func(dyn.Path)) (dyn.Value, error) {
	if v.Kind() == dyn.KindNil {
		return v, nil
	}
	return dyn.MapByPattern(v, resourcePattern, func(p dyn.Path, resource dyn.Value) (dyn.Value, error) {
		// A resource written as a whole as ${var...} is resolved later.
		if resource.Kind() != dyn.KindMap {
			return resource, nil
		}
		gp := p.Append(dyn.Key("grants"))
		return dyn.Map(resource, "grants", func(_ dyn.Path, grants dyn.Value) (dyn.Value, error) {
			// A list given as a ${resources...} reference cannot be merged (and is not deployed); WarnGrants reports it.
			entries, ok := grants.AsSequence()
			if !ok {
				return grants, nil
			}
			out, err := mergeGrantEntries(gp, entries, changed)
			if err != nil {
				return grants, err
			}
			return dyn.NewValue(out, grants.Locations()), nil
		})
	})
}

// mergeGrantEntries merges entries with the same principal and deduplicates their
// privileges, keeping the order of first appearance. An entry whose privileges are not
// a list (a ${resources...} reference) cannot be merged, so it
// stays apart; WarnGrants reports the principal.
func mergeGrantEntries(p dyn.Path, entries []dyn.Value, changed func(dyn.Path)) ([]dyn.Value, error) {
	out := make([]dyn.Value, 0, len(entries))
	byPrincipal := make(map[string]int, len(entries))
	for _, entry := range entries {
		principal, ok := mergeablePrincipal(entry)
		if !ok {
			out = append(out, entry)
			continue
		}
		j, seen := byPrincipal[principal]
		if !seen {
			byPrincipal[principal] = len(out)
			out = append(out, entry)
			continue
		}
		nv, err := merge.Merge(out[j], entry)
		if err != nil {
			return nil, err
		}
		out[j] = nv
	}

	if len(out) != len(entries) {
		changed(p)
	}
	for i, entry := range out {
		if entry.Kind() != dyn.KindMap {
			continue
		}
		before := sequenceLen(entry.Get("privileges"))
		nv, err := dyn.Map(entry, "privileges", deduplicateSequence)
		if err != nil {
			return nil, err
		}
		if sequenceLen(nv.Get("privileges")) != before {
			changed(p.Append(dyn.Index(i), dyn.Key("privileges")))
		}
		out[i] = nv
	}
	return out, nil
}

// mergeablePrincipal returns the principal of an entry whose privileges are a list
// (or absent), and false for any other entry.
func mergeablePrincipal(entry dyn.Value) (string, bool) {
	if entry.Kind() != dyn.KindMap {
		return "", false
	}
	principal, ok := entry.Get("principal").AsString()
	if !ok {
		return "", false
	}
	switch entry.Get("privileges").Kind() {
	case dyn.KindInvalid, dyn.KindNil, dyn.KindSequence:
		return principal, true
	default:
		return "", false
	}
}

func sequenceLen(v dyn.Value) int {
	s, _ := v.AsSequence()
	return len(s)
}

// deduplicateSequence removes duplicate strings from a dyn sequence,
// preserving the order of first appearance.
func deduplicateSequence(_ dyn.Path, v dyn.Value) (dyn.Value, error) {
	elements, ok := v.AsSequence()
	if !ok {
		return v, nil
	}

	seen := make(map[string]bool, len(elements))
	out := make([]dyn.Value, 0, len(elements))
	for _, elem := range elements {
		key, ok := elem.AsString()
		if !ok {
			out = append(out, elem)
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, elem)
	}

	return dyn.NewValue(out, v.Locations()), nil
}

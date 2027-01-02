package resourcemutator

import (
	"context"
	"slices"
	"strings"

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
	var diags diag.Diagnostics
	err := b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		var err error
		v, diags, err = mergeAllGrants(v)
		return v, err
	})
	return diags.Extend(diag.FromErr(err))
}

func (m *mergeGrants) merge(v dyn.Value) (dyn.Value, error) {
	v, _, err := mergeAllGrants(v)
	return v, err
}

func mergeAllGrants(v dyn.Value) (dyn.Value, diag.Diagnostics, error) {
	if v.Kind() == dyn.KindNil {
		return v, nil, nil
	}

	var diags diag.Diagnostics
	referenced := referencedPaths(v)
	v, err := dyn.MapByPattern(v, grantsPattern, func(p dyn.Path, grants dyn.Value) (dyn.Value, error) {
		entries, ok := grants.AsSequence()
		if !ok {
			return grants, nil
		}
		out, err := mergeGrantEntries(p, entries, referenced)
		if err != nil {
			return grants, err
		}
		if principals := duplicatePrincipals(out); len(principals) > 0 {
			d := diag.Warningf("%s: the entries for %s cannot be merged, so each is sent as its own change; write one entry per principal", p, strings.Join(principals, ", "))
			d[0].Locations = grants.Locations()
			diags = diags.Extend(d)
		}
		return dyn.NewValue(out, grants.Locations()), nil
	})
	// The configuration is rebuilt from typed structs between mutators, and Go map order
	// changes the order of resources of one type. Each summary starts with its path.
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return strings.Compare(a.Summary, b.Summary)
	})
	return v, diags, err
}

// mergeGrantEntries merges entries with the same principal and deduplicates their
// privileges, keeping the order of first appearance. This runs before ${resources...}
// references are resolved, so an entry whose privileges hold one is not merged with
// others (only its identical privilege strings are dropped): merging it with a literal
// list fails, and a value that duplicates a privilege already in the list would make
// every plan show an update. A list that a reference
// indexes into keeps its entries in place, so the reference keeps its meaning.
func mergeGrantEntries(p dyn.Path, entries []dyn.Value, referenced []dyn.Path) ([]dyn.Value, error) {
	keepEntries := isIndexedInto(referenced, p)
	out := make([]dyn.Value, 0, len(entries))
	merged := make(map[string]int, len(entries))
	for i, entry := range entries {
		// Identical strings, references included, are safe to drop.
		if entry.Kind() == dyn.KindMap && !isIndexedInto(referenced, p.Append(dyn.Index(i), dyn.Key("privileges"))) {
			var err error
			entry, err = dyn.Map(entry, "privileges", deduplicateSequence)
			if err != nil {
				return nil, err
			}
		}
		principal, ok := mergeablePrincipal(entry)
		if !ok || keepEntries {
			out = append(out, entry)
			continue
		}
		j, seen := merged[principal]
		if !seen {
			merged[principal] = len(out)
			out = append(out, entry)
			continue
		}
		// Entries with the same principal expression resolve to the same principal.
		nv, err := merge.Merge(out[j], entry)
		if err != nil {
			return nil, err
		}
		nv, err = dyn.Map(nv, "privileges", deduplicateSequence)
		if err != nil {
			return nil, err
		}
		out[j] = nv
	}
	return out, nil
}

// duplicatePrincipals returns the sorted principals that more than one entry names.
func duplicatePrincipals(entries []dyn.Value) []string {
	count := make(map[string]int, len(entries))
	for _, entry := range entries {
		if principal, ok := entry.Get("principal").AsString(); ok {
			count[principal]++
		}
	}
	var out []string
	for principal, n := range count {
		if n > 1 {
			out = append(out, principal)
		}
	}
	slices.Sort(out)
	return out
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

// isIndexedInto reports whether a reference points inside the value at p. A reference
// to the value as a whole is not affected by merging or deduplicating it.
func isIndexedInto(referenced []dyn.Path, p dyn.Path) bool {
	for _, r := range referenced {
		if len(r) > len(p) && r.HasPrefix(p) {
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

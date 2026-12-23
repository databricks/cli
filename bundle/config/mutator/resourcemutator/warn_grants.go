package resourcemutator

import (
	"context"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
)

type warnGrants struct{}

// WarnGrants warns about grants that MergeGrants could not merge and about references
// that index into grants it merged. MergeGrants runs before ${resources...} references
// resolve, and again on just the resources Python code changed, so the warnings come
// from here: once, on the final configuration.
func WarnGrants() bundle.Mutator {
	return &warnGrants{}
}

func (m *warnGrants) Name() string {
	return "WarnGrants"
}

func (m *warnGrants) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	root := b.Config.Value()

	_, _ = dyn.MapByPattern(root, resourcePattern, func(p dyn.Path, resource dyn.Value) (dyn.Value, error) {
		grants := resource.Get("grants")
		if !grants.IsValid() || grants.Kind() == dyn.KindNil {
			return resource, nil
		}
		gp := p.Append(dyn.Key("grants"))
		entries, ok := grants.AsSequence()
		if !ok {
			diags = diags.Extend(warnAt(grants, "%s is a reference to another list; grants written this way are not deployed. List the entries instead", gp))
			return resource, nil
		}
		if principals := duplicatePrincipals(entries); len(principals) > 0 {
			diags = diags.Extend(warnAt(grants, "%s: the entries for %s cannot be merged because the privileges of one are not a list (for example a reference), so each is sent as its own change and can revoke what the other grants. Write one entry per principal", gp, strings.Join(principals, ", ")))
		}
		return resource, nil
	})

	if len(b.MergedGrants) > 0 {
		diags = diags.Extend(warnIndexesIntoMergedGrants(root, b.MergedGrants))
	}
	// Python code and target overrides change the order of resources between commands.
	slices.SortStableFunc(diags, func(a, b diag.Diagnostic) int {
		return strings.Compare(a.Summary+locationString(a), b.Summary+locationString(b))
	})
	return diags
}

func warnIndexesIntoMergedGrants(root dyn.Value, mergedGrants map[string]bool) diag.Diagnostics {
	var diags diag.Diagnostics
	_ = dyn.WalkReadOnly(root, func(_ dyn.Path, v dyn.Value) error {
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		for _, r := range ref.References() {
			if merged, ok := indexesIntoMergedGrants(mergedGrants, r); ok {
				diags = diags.Extend(warnAt(v, "${%s} indexes into %s, which was shortened by merging entries with the same principal or dropping repeated privileges, so the index counts the shortened list. Refer to a field that does not depend on the position", r, merged))
			}
		}
		return nil
	})
	return diags
}

// indexesIntoMergedGrants returns the merged list that the reference r points inside.
func indexesIntoMergedGrants(merged map[string]bool, r string) (string, bool) {
	p, err := dyn.NewPathFromString(r)
	if err != nil {
		return "", false
	}
	for i := len(p) - 1; i > 0; i-- {
		if prefix := p[:i].String(); merged[prefix] {
			return prefix, true
		}
	}
	return "", false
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

func locationString(d diag.Diagnostic) string {
	if len(d.Locations) == 0 {
		return ""
	}
	return d.Locations[0].String()
}

func warnAt(v dyn.Value, format string, args ...any) diag.Diagnostics {
	d := diag.Warningf(format, args...)
	d[0].Locations = v.Locations()
	return d
}

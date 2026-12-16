package mutator

import (
	"context"
	"fmt"
	"sync"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/internal/validation/generated"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
)

type warnInternalFields struct{}

// WarnInternalFields warns about, and removes, every field tagged `bundle:"internal"` that the
// user's configuration sets. The CLI fills these fields in itself, so a value written by hand is
// either overwritten or reaches the state and the API without the checks the CLI applies when it
// sets them. They are treated like unknown fields: a warning, and the value is ignored.
// It runs in ProcessStaticResources, after resources' variables are resolved and before the
// Python mutators, whose models don't declare internal fields.
// The fields come from generated.InternalFields (./task generate-validation).
func WarnInternalFields() bundle.Mutator {
	return &warnInternalFields{}
}

func (m *warnInternalFields) Name() string {
	return "WarnInternalFields"
}

// internalFieldHints names what to set instead, for internal fields the CLI fills in from a
// configuration field.
var internalFieldHints = map[string]string{
	"resources.apps.*.thumbnail": "Set thumbnail_path to a PNG or JPEG file instead.",
}

var internalFieldsTrie = sync.OnceValues(func() (*dyn.TrieNode, error) {
	trie := &dyn.TrieNode{}
	for k := range generated.InternalFields {
		pattern, err := dyn.NewPatternFromString(k)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q for internal fields: %w", k, err)
		}
		if err := trie.Insert(pattern); err != nil {
			return nil, fmt.Errorf("failed to insert pattern %q into trie: %w", k, err)
		}
	}
	return trie, nil
})

func (m *warnInternalFields) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	trie, err := internalFieldsTrie()
	if err != nil {
		return diag.FromErr(err)
	}

	var diags diag.Diagnostics
	err = b.Config.Mutate(func(root dyn.Value) (dyn.Value, error) {
		// Walk the configuration rather than look the patterns up: a value can still be a
		// ${var...} string where a map belongs, and then it holds no fields to check.
		return dyn.Walk(root, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
			pattern, ok := trie.SearchPath(p)
			if !ok {
				return v, nil
			}
			m, ok := v.AsMap()
			if !ok {
				return v, nil
			}
			drop := map[string]bool{}
			for _, key := range generated.InternalFields[pattern.String()] {
				pair, ok := m.GetPairByString(key)
				if !ok {
					continue
				}
				detail := "The CLI sets this field. The value in the configuration is ignored."
				if hint := internalFieldHints[pattern.String()+"."+key]; hint != "" {
					detail += " " + hint
				}
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Warning,
					Summary:   "internal field: " + key,
					Detail:    detail,
					Locations: pair.Key.Locations(),
					Paths:     dyn.ToStructPaths(p.Append(dyn.Key(key))),
				})
				drop[key] = true
			}
			if len(drop) == 0 {
				return v, nil
			}
			out := dyn.NewMapping()
			for _, kv := range m.Pairs() {
				if !drop[kv.Key.MustString()] {
					out.SetLoc(kv.Key.MustString(), kv.Key.Locations(), kv.Value)
				}
			}
			return dyn.NewValue(out, v.Locations()), nil
		})
	})
	return diags.Extend(diag.FromErr(err))
}

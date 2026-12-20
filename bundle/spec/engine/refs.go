package engine

import (
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// The engine's side of the reference kernel (spec §5). The text and the walkers are generated and
// in the rt package; this file runs the rounds over the whole config.

// refText is the text of a string after one pass of the kernel, with the engine's lookup.
func (s *state) refText(v string) string {
	return rt.ResolveOnce(v, s.refLookup)
}

// refAny is the kernel over a free-form value: the value with its references resolved, and whether
// any changed.
func (s *state) refAny(v any) (any, bool) {
	return rt.ResolveAny(v, s.refLookup)
}

// resolveRefs runs the rounds of reference resolution over the whole config (X4). A round queues the
// updates of every reference from the values at its start, then applies them, so a chain of
// references takes one round per link. The rounds stop when a round changes nothing. If the last
// round still changed something, the config may hold unresolved references, and a warning says so.
func (s *state) resolveRefs() {
	for round := 1; round <= rt.MaxResolveRounds; round++ {
		s.refUpd = s.refUpd[:0]
		s.collectRefUpdates()
		if len(s.refUpd) == 0 {
			return
		}
		for _, apply := range s.refUpd {
			apply()
		}
		if round == rt.MaxResolveRounds {
			s.diags = append(s.diags, Diagnostic{
				Severity: diag.Warning,
				Summary:  "Variables references are too deep, stopping resolution after 11 rounds. Unresolved variables may remain.",
				Rule:     Rule{Line: 164},
			})
		}
	}
}

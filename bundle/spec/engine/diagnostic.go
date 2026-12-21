package engine

import "github.com/databricks/cli/libs/diag"

// Rule identifies the spec rule that emitted a diagnostic: its line in initialize.dspec and its Δ
// marker, or "" when the rule has none. The zero Rule belongs to a diagnostic of the loader.
type Rule struct {
	Line   int
	Marker string
	// NoPath is the rule's annotation `path: none`: Go reports the diagnostic without a path. Its
	// location is still that of the field of the rule.
	NoPath bool
}

// Diagnostic is a diagnostic of the engine with the rule that emitted it, so that a difference from
// the old pipeline can be traced to the rule that makes it.
type Diagnostic struct {
	diag.Diagnostic
	Rule Rule
}

// Diagnostics is a list of engine diagnostics.
type Diagnostics []Diagnostic

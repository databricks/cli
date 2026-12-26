package engine

import (
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/diag"
)

// Rule identifies the spec rule that emitted a diagnostic: its line in initialize.dspec and its Δ
// marker, or "" when the rule has none. The zero Rule belongs to a diagnostic of the loader.
type Rule struct {
	Line   int
	Marker string
	// NoPath is the rule's annotation `path: none`: Go reports the diagnostic without a path. Its
	// location is still that of the field of the rule.
	NoPath bool
	// NoLocation is the annotation `location: none`: Go's diagnostic names no place in a file.
	NoLocation bool
	// Stop is the annotation `stop:`: the rule is of the first steps of Go's Initialize, and an
	// error of it ends the phase at that point (spec G5). StopNone for any other rule.
	Stop Stop
	// Detail is the detail clause of a rule a step reports with. A hole of the clause stands between
	// NUL bytes, as the expression the spec writes; report gives the detail to the diagnostic when it
	// has no hole, and the step fills the holes of one that has (state.detailOf).
	Detail string
}

// detail is the detail clause of the rule with its holes filled: holes maps the expression of each
// hole, as the spec writes it, to its text.
func (r Rule) detail(holes map[string]string) string {
	parts := strings.Split(r.Detail, "\x00")
	for i := 1; i < len(parts); i += 2 {
		text, ok := holes[parts[i]]
		if !ok {
			panic("no value for the hole {" + parts[i] + "} of the detail of the rule at line " + strconv.Itoa(r.Line))
		}
		parts[i] = text
	}
	return strings.Join(parts, "")
}

// Stop is a stop point of the initialize phase (spec G5), in the order Go reaches them.
type Stop uint8

const (
	StopNone Stop = iota
	// StopEntry: the steps Go runs before it writes anything.
	StopEntry
	// StopUser: the steps from the current user to the default of the workspace root.
	StopUser
	// StopRoot: the step that writes "~" out in the workspace root.
	StopRoot
	// StopLast is the other end: a rule of the steps after Go's last check, which has not run
	// after any error. It is no point an error ends the phase at.
	StopLast
)

// Diagnostic is a diagnostic of the engine with the rule that emitted it, so that a difference from
// the old pipeline can be traced to the rule that makes it.
type Diagnostic struct {
	diag.Diagnostic
	Rule Rule
}

// Diagnostics is a list of engine diagnostics.
type Diagnostics []Diagnostic

package main

import (
	"github.com/databricks/cli/bundle/spec/engine"
)

// expectedDiff is a difference the spec makes on purpose: the Δn marker of the rule that emits the
// diagnostic, the path pattern it applies to ("" for any), and a one-line reason. A diagnostic of the
// new side whose rule carries the marker is an expected difference, not a mismatch.
type expectedDiff struct {
	marker string
	path   string
	reason string
}

// expectedDiffs is the table of deliberate differences that the corpus can see. Each entry names a
// marker of the spec; the marker's own rationale is kept with the spec, not here.
var expectedDiffs = []expectedDiff{
	{
		marker: "Δ6a",
		path:   "resources.jobs.*.deployment",
		reason: "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker: "Δ6a",
		path:   "resources.pipelines.*.deployment",
		reason: "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker: "Δ29",
		path:   "resources.jobs.*.format",
		reason: "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker: "Δ29",
		path:   "resources.jobs.*.edit_mode",
		reason: "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker: "Δ20",
		reason: "a permission entry without a level or a principal is dropped and the user is told; Go drops it silently",
	},
	{
		marker: "Δ23",
		reason: "a permission entry with several principals keeps the first and the user is told; Go keeps the first silently",
	},
	{
		marker: "Δ50",
		reason: "a node type or cloud attributes that an instance pool replaces are dropped and the user is told; Go drops them silently",
	},
	{
		marker: "Δ51",
		path:   "permissions",
		reason: "top-level permissions that reach no level of a resource type are skipped and the user is told; Go skips them silently",
	},
}

// expectedFor is the entry that explains a diagnostic of the new side, or nil. The id is the rule's
// marker; a rule without a marker explains nothing.
func expectedFor(d engine.Diagnostic) *expectedDiff {
	for i := range expectedDiffs {
		e := &expectedDiffs[i]
		if d.Rule.Marker != e.marker {
			continue
		}
		if e.path == "" || e.path == diagPath(d.Diagnostic) {
			return e
		}
	}
	return nil
}

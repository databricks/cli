package main

import "github.com/databricks/cli/libs/diag"

// expectedDiff is a difference the spec makes on purpose: the Δn marker of the rule that emits the
// diagnostic, the path pattern it applies to ("" for any), its message, and a one-line reason. A
// diagnostic of the new side that matches an entry is an expected difference, not a mismatch.
type expectedDiff struct {
	marker  string
	path    string
	summary string
	reason  string
}

// expectedDiffs is the table of deliberate differences that the corpus can see. Each entry names a
// marker of the spec; the marker's own rationale is kept with the spec, not here.
var expectedDiffs = []expectedDiff{
	{
		marker:  "Δ6a",
		path:    "resources.jobs.*.deployment",
		summary: "user value replaced by the CLI value (Go annotate_jobs.go)",
		reason:  "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker:  "Δ6a",
		path:    "resources.pipelines.*.deployment",
		summary: "user value replaced by the CLI value (Go annotate_pipelines.go)",
		reason:  "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker:  "Δ29",
		path:    "resources.jobs.*.format",
		summary: "user value replaced by the CLI value (Go annotate_jobs.go)",
		reason:  "the CLI value wins and the user is told; Go overwrites silently",
	},
	{
		marker:  "Δ29",
		path:    "resources.jobs.*.edit_mode",
		summary: "user value replaced by the CLI value (Go annotate_jobs.go)",
		reason:  "the CLI value wins and the user is told; Go overwrites silently",
	},
}

// expectedFor is the entry that explains a diagnostic of the new side, or nil.
func expectedFor(d diag.Diagnostic) *expectedDiff {
	for i := range expectedDiffs {
		e := &expectedDiffs[i]
		if d.Summary != e.summary {
			continue
		}
		if e.path == "" || e.path == diagPath(d) {
			return e
		}
	}
	return nil
}

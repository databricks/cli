package main

import (
	"strings"

	"github.com/databricks/cli/bundle/spec/engine"
)

// expectedDiff is a difference the spec makes on purpose: the Δn marker of the rule behind it, the path
// pattern it applies to ("" for any), and a one-line reason. A diagnostic of the new side whose rule
// carries the marker is an expected difference, not a mismatch. An entry with a class names a
// difference of the config instead (the class key of the comparison). An entry with a config test
// names a class of config differences of a rule that writes a value or of a kernel statement, which
// have no diagnostic to carry their marker: it applies only to a pair in which the interpreter recorded
// the marker (the rule or the statement did apply), and only to the differences the test accepts.
type expectedDiff struct {
	marker string
	path   string
	class  string
	config func(d diff) bool
	// reported restricts a config entry to a pair in which a diagnostic of the marker was given.
	reported bool
	reason   string
}

// expectedDiffs is the table of deliberate differences that the corpus can see. Each entry names a
// marker of the spec; the marker's own rationale is kept with the spec, not here. A diagnostic whose
// rule has a marker that is not in the table is a mismatch.
var expectedDiffs = []expectedDiff{
	{marker: "Δ2", reason: "an element of a keyed list without its key is reported; Go merges all such elements into one silently"},
	{marker: "Δ4", reason: "a map given to a non-complex variable in a target is its default, with a warning"},
	{marker: "Δ4", class: "missing in new at targets.*.variables.*.type", reason: "Go copies type: complex into the target variable when the same file defines the variable; the spec keeps the target as written (the copy depends on the file split)"},
	{marker: "Δ5", reason: "compute_id and cluster_id both set: compute_id is used and the user is told"},
	{marker: "Δ6a", path: "resources.jobs.*.deployment", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ6a", path: "resources.pipelines.*.deployment", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ7", reason: "a secret value that comes from a variable definition or a variable with a default is reported"},
	{marker: "Δ8", reason: "a sync pattern that resolves outside the sync root matches nothing, with a warning"},
	{marker: "Δ9", reason: "a workspace root that is not absolute is an error"},
	{marker: "Δ11", reason: "the variable overrides file: not an object is an error, an unknown key is a warning"},
	{marker: "Δ12", reason: "an embedded reference to a map, a list, an absent value or a null is reported"},
	{marker: "Δ15", reason: "a UC name that matches two bundle catalogs or schemas is an error"},
	{marker: "Δ15", config: firstOfTwoNames, reported: true, reason: "Go replaces a UC name that two resources have by a reference to the first one in map order; the spec reports the name and keeps it"},
	{marker: "Δ17", reason: "an alert parent_path outside /Workspace is sent as written, with a warning"},
	{marker: "Δ18", config: untitledJob, reason: "a job without a name is named Untitled before the name prefix; Go applies the prefix first, so the name is the prefix alone"},
	{marker: "Δ20", reason: "a permission entry without a level or a principal is dropped, with a warning"},
	{marker: "Δ21", reason: "two apps with one source code path are an error"},
	{marker: "Δ23", reason: "a permission entry with several principals keeps the first, with a warning"},
	{marker: "Δ27", reason: "an exact /Workspace or /Volumes root is prefixed again, with a warning"},
	{marker: "Δ29", path: "resources.jobs.*.format", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ29", path: "resources.jobs.*.edit_mode", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ41", reason: "an include entry that names a file with glob characters loads that file, with a warning"},
	{marker: "Δ42", reason: "a sync pattern of an included file is joined to its folder, with a warning when its meaning changes"},
	{marker: "Δ43", reason: "the deprecated environment variables BUNDLE_ROOT and DATABRICKS_BUNDLE_ENV are reported"},
	{marker: "Δ44", reason: "** in a pipeline library path matches one directory level, with a warning"},
	{marker: "Δ45", reason: "a development root path without the user name as a path segment is reported"},
	{marker: "Δ46", reason: "an include entry that is not a YAML or JSON file is an error at the entry"},
	{marker: "Δ48", reason: "a pipeline flag that the presets override is reported"},
	{marker: "Δ49", reason: "a variable made sensitive over an explicit false is reported"},
	{marker: "Δ50", reason: "a cluster field or a schedule that the rules drop is reported"},
	{marker: "Δ52", config: keptReference, reason: "a reference past the end of a list or through a null stays as written; Go then leaves every other reference of that pass unresolved too, the spec resolves them"},
	{marker: "Δ51", reason: "top-level permissions that do not reach a resource type are reported"},
}

// expectedFor is the entry that explains a diagnostic of the new side, or nil. The id is the rule's
// marker; a rule without a marker explains nothing.
func expectedFor(d engine.Diagnostic) *expectedDiff {
	if d.Rule.Marker == "" {
		return nil
	}
	for i := range expectedDiffs {
		e := &expectedDiffs[i]
		if e.class != "" || e.config != nil || d.Rule.Marker != e.marker {
			continue
		}
		if e.path == "" || e.path == diagPath(d.Diagnostic) {
			return e
		}
	}
	return nil
}

// expectedClass is the entry that explains a difference of the config, or nil: by its class, or by
// the config test of a marker the interpreter recorded in this pair (marks).
func expectedClass(d diff, marks map[string]int) *expectedDiff {
	for i := range expectedDiffs {
		e := &expectedDiffs[i]
		switch {
		case e.class != "" && e.class == d.Class:
			return e
		case e.config != nil && e.reported && marks["diagnostic "+e.marker] > 0 && e.config(d):
			return e
		case e.config != nil && !e.reported && marks[e.marker] > 0 && e.config(d):
			return e
		}
	}
	return nil
}

// keptReference is the config difference of Δ52: a value where the old side still holds a reference
// (Go dropped the substitutions of the pass) and the new side has it resolved.
func keptReference(d diff) bool {
	return strings.HasPrefix(d.Class, "value at ") && strings.Contains(d.Old, "${") && !strings.Contains(d.New, "${")
}

// untitledJob is the config difference of Δ18: a job name that is the old side's name (the prefix
// alone) followed by the default name. The values are the JSON strings of the report.
func untitledJob(d diff) bool {
	return d.Class == "value at resources.jobs.*.name" && d.New == strings.TrimSuffix(d.Old, `"`)+`Untitled"`
}

// firstOfTwoNames is the config difference of Δ15: a UC name field where the old side holds a reference
// to a catalog or a schema of the bundle and the new side the name as written.
func firstOfTwoNames(d diff) bool {
	return strings.HasPrefix(d.Class, "value at resources.") && strings.Contains(d.Old, "${resources.") && !strings.Contains(d.New, "${")
}

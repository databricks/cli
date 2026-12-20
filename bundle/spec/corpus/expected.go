package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/diag"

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
	// old names a diagnostic of the old side that the marker's rule does not give on purpose: it is
	// expected in a pair whose new config passes the test (with reported: and whose new side gave a
	// diagnostic of the marker instead).
	old    func(o diag.Diagnostic, newCfg any) bool
	reason string
}

// expectedDiffs is the table of deliberate differences that the corpus can see. Each entry names a
// marker of the spec; the marker's own rationale is kept with the spec, not here. A diagnostic whose
// rule has a marker that is not in the table is a mismatch.
var expectedDiffs = []expectedDiff{
	{marker: "Δ3", config: shorterList, reason: "an exact duplicate of an element of a set list is not appended; Go keeps both in the sync lists"},
	{marker: "Δ2", reason: "an element of a keyed list without its key is reported; Go merges all such elements into one silently"},
	{marker: "Δ4", reason: "a map given to a non-complex variable in a target is its default, with a warning; the shorthand and a map written under default: are one value after Go's rewrite, so both forms are reported"},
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
	{marker: "Δ21", old: appsWithoutPath, reason: "apps that write no source code path (a git source) do not share one; Go compares their empty paths"},
	{marker: "Δ23", reason: "a permission entry with several principals keeps the first, with a warning"},
	{marker: "Δ27", reason: "an exact /Workspace or /Volumes root is prefixed again, with a warning"},
	{marker: "Δ29", path: "resources.jobs.*.format", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ29", path: "resources.jobs.*.edit_mode", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ41", reason: "an include entry that names a file with glob characters loads that file, with a warning"},
	{marker: "Δ41", config: extraInNew, reported: true, reason: "the file such an entry names is loaded: what it defines is in the new config only"},
	{marker: "Δ42", reason: "a sync pattern of an included file is joined to its folder, with a warning when its meaning changes"},
	{marker: "Δ43", reason: "the deprecated environment variables BUNDLE_ROOT and DATABRICKS_BUNDLE_ENV are reported"},
	{marker: "Δ44", reason: "** in a pipeline library path matches one directory level, with a warning"},
	{marker: "Δ45", reason: "a development root path without the user name as a path segment is reported"},
	{marker: "Δ46", reason: "an include entry that is not a YAML or JSON file is an error at the entry"},
	{marker: "Δ46", old: upperCaseExtension, reason: "an included file with its extension in upper case is loaded; Go rejects it"},
	{marker: "Δ48", reason: "a pipeline flag that the presets override is reported"},
	{marker: "Δ49", reason: "a variable made sensitive over an explicit false is reported"},
	{marker: "Δ50", reason: "a cluster field or a schedule that the rules drop is reported"},
	{marker: "Δ52", config: keptReference, reason: "a reference past the end of a list or through a null stays as written; Go then leaves every other reference of that pass unresolved too, the spec resolves them"},
	{marker: "Δ54", old: timeConversion, reason: "a timestamp in a complex variable is a value; Go fails to convert it back from its typed config"},
	{marker: "Δ55", old: indexIntoReference, reason: "a block written as one whole reference to a resource stays a reference; Go fails when it looks for a path below it"},
	{marker: "Δ53", reason: "the default targets are named in sorted order"},
	{marker: "Δ53", old: twoDefaults, reported: true, reason: "Go names the default targets in map order, which changes from run to run"},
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
		if e.class != "" || e.config != nil || e.old != nil || d.Rule.Marker != e.marker {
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

// expectedOld is the entry that explains a diagnostic of the old side that the new side does not
// give, or nil.
func expectedOld(o diag.Diagnostic, nw engine.Diagnostics, newCfg any) *expectedDiff {
	for i := range expectedDiffs {
		e := &expectedDiffs[i]
		if e.old == nil || !e.old(o, newCfg) {
			continue
		}
		if !e.reported || slices.ContainsFunc(nw, func(d engine.Diagnostic) bool { return d.Rule.Marker == e.marker }) {
			return e
		}
	}
	return nil
}

// shorterList is the config difference of Δ3: a list that is shorter on the new side.
func shorterList(d diff) bool {
	o, errO := strconv.Atoi(d.Old)
	n, errN := strconv.Atoi(d.New)
	return strings.HasPrefix(d.Class, "length of list at ") && errO == nil && errN == nil && n < o
}

// extraInNew is the config difference of Δ41: a value only the new side has.
func extraInNew(d diff) bool {
	return strings.HasPrefix(d.Class, "extra in new at ")
}

// timeConversion is the old diagnostic of Δ54: Go's internal error for a time value.
func timeConversion(o diag.Diagnostic, _ any) bool {
	return strings.Contains(o.Summary, `cannot convert struct field to dynamic type "time"`)
}

// indexIntoReference is the old diagnostic of Δ55: Go's path step looks for a field below a value that
// is the text of a reference.
func indexIntoReference(o diag.Diagnostic, _ any) bool {
	return strings.HasPrefix(o.Summary, "failed to normalize paths: expected a map to index ") && strings.HasSuffix(o.Summary, ", found string")
}

// twoDefaults is the old diagnostic of Δ53.
func twoDefaults(o diag.Diagnostic, _ any) bool {
	return strings.HasPrefix(o.Summary, "multiple targets are marked as default (")
}

// appsWithoutPath is the old diagnostic of Δ21 in a bundle where no two apps write the same source
// code path and at least two write none: the duplicate Go reports is the empty path.
func appsWithoutPath(o diag.Diagnostic, newCfg any) bool {
	if o.Summary != "Duplicate app source code path" {
		return false
	}
	apps, _ := dig(newCfg, "resources", "apps").(map[string]any)
	seen := map[string]bool{}
	without := 0
	for _, a := range apps {
		p, _ := dig(a, "source_code_path").(string)
		switch {
		case p == "":
			without++
		case seen[p]:
			return false
		}
		seen[p] = true
	}
	return without > 1
}

// upperCaseExtension is the old diagnostic of Δ46 in a bundle whose include list names a YAML or JSON
// file by an extension that is not in lower case.
func upperCaseExtension(o diag.Diagnostic, newCfg any) bool {
	if o.Summary != "Files in the 'include' configuration section must be YAML or JSON files." {
		return false
	}
	entries, _ := dig(newCfg, "include").([]any)
	for _, e := range entries {
		s, _ := e.(string)
		ext := filepath.Ext(s)
		if ext != strings.ToLower(ext) && slices.Contains([]string{".yml", ".yaml", ".json"}, strings.ToLower(ext)) {
			return true
		}
	}
	return false
}

// dig reads a value of a JSON tree by its keys; nil when a step is missing.
func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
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

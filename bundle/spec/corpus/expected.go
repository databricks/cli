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
	old func(o diag.Diagnostic, newCfg any) bool
	// kernel restricts an old entry to a pair in which the interpreter recorded the marker: the
	// statement of the kernel that the marker is on did apply.
	kernel bool
	// compat is the compatibility class of the difference: C0 diagnostics only; C1 a bundle that
	// failed now works; C2 the resulting config changes (the old result was wrong or not
	// deterministic); C3 a new warning, Go's value is kept; C4 a new error where the old behavior
	// always failed later.
	compat string
	reason string
}

// expectedDiffs is the table of the differences from the Go pipeline: every Δ marker of the spec has an
// entry with its compatibility class (the linter checks both ways). The marker's own rationale is kept
// with the spec, not here. A diagnostic whose rule has a marker that is not in the table is a mismatch.
var expectedDiffs = []expectedDiff{
	{marker: "Δ2", compat: "C3", reason: "an app resource without a name is reported; Go merges all such elements into one silently"},
	{marker: "Δ4", class: "missing in new at targets.*.variables.*.type", compat: "C0", reason: "Go copies type: complex into the target variable when the same file defines the variable; the spec keeps the target as written (the copy depends on the file split)"},
	{marker: "Δ5", compat: "C3", reason: "compute_id and cluster_id both set: compute_id is used and the user is told"},
	{marker: "Δ3", config: shorterList, compat: "C2", reason: "an exact duplicate of an element of a set list is not appended; Go keeps both in the sync lists"},
	{marker: "Δ8", compat: "C3", reason: "a sync pattern that resolves outside the sync root matches nothing, with a warning"},
	{marker: "Δ42", compat: "C3", reason: "a sync pattern of an included file is joined to its folder, with a warning when its meaning changes"},
	{marker: "Δ48", compat: "C3", reason: "a pipeline flag that the presets override is reported"},
	{marker: "Δ6a", path: "resources.jobs.*.deployment", compat: "C3", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ6a", path: "resources.pipelines.*.deployment", compat: "C3", reason: "the CLI value wins and the user is told; Go overwrites silently"},
	{marker: "Δ7", compat: "C3", reason: "a secret value that comes from a variable with a default is reported for the ${variables.X.value} spelling too"},
	{marker: "Δ9", compat: "C4", reason: "a workspace root that is not absolute is an error"},
	{marker: "Δ11", compat: "C3", reason: "the variable overrides file: not an object is an error, an unknown key is a warning"},
	{marker: "Δ15", compat: "C4", reason: "a UC name that matches two bundle catalogs or schemas is an error"},
	{marker: "Δ15", config: lastStepField, reported: true, compat: "C4", reason: "after the error the fields of Go's last steps are not written (G5); Go has no error there and writes them"},
	{marker: "Δ15", config: firstOfTwoNames, reported: true, compat: "C4", reason: "Go replaces a UC name that two resources have by a reference to the first one in map order; the spec reports the name and keeps it"},
	{marker: "Δ20", compat: "C3", reason: "a permission entry without a level or a principal is dropped, with a warning"},
	{marker: "Δ21", compat: "C4", reason: "two apps with one source code path are an error"},
	{marker: "Δ21", old: appsWithoutPath, compat: "C1", reason: "apps that write no source code path (a git source) do not share one; Go compares their empty paths"},
	{marker: "Δ23", compat: "C3", reason: "a permission entry with several principals keeps the first, with a warning"},
	{marker: "Δ27", compat: "C3", reason: "an exact /Workspace or /Volumes root is prefixed again, with a warning"},
	{marker: "Δ41", compat: "C3", reason: "an include entry that names a file with glob characters loads that file, with a warning"},
	{marker: "Δ41", config: extraInNew, reported: true, compat: "C2", reason: "the file such an entry names is loaded: what it defines is in the new config only"},
	{marker: "Δ44", compat: "C3", reason: "** in a pipeline library path matches one directory level, with a warning"},
	{marker: "Δ45", compat: "C3", reason: "a development root path without the user name as a path segment is reported"},
	{marker: "Δ46", old: upperCaseExtension, compat: "C1", reason: "an included file with its extension in upper case is loaded; Go rejects it"},
	{marker: "Δ52", config: keptReference, compat: "C2", reason: "a reference past the end of a list or through a null stays as written; Go then leaves every other reference of that pass unresolved too, the spec resolves them"},
	{marker: "Δ54", old: timeConversion, compat: "C1", reason: "a timestamp in a complex variable is a value; Go fails to convert it back from its typed config"},
	{marker: "Δ55", old: indexIntoReference, compat: "C1", reason: "a block written as one whole reference to a resource stays a reference; Go fails when it looks for a path below it"},
	{marker: "Δ53", compat: "C0", reason: "the default targets are named in sorted order"},
	{marker: "Δ53", old: twoDefaults, reported: true, compat: "C0", reason: "Go names the default targets in map order, which changes from run to run"},
	{marker: "Δ51", compat: "C3", reason: "top-level permissions that do not reach a resource type are reported"},
	{marker: "Δ56", old: stepIntoReference, kernel: true, compat: "C1", reason: "a reference that steps into a value written as one whole reference resolves; Go fails with the kind of the reference text"},
	{marker: "Δ57", compat: "C2", reason: "a workspace.current_user section that a file wrote is ignored, with a warning; Go takes it as the current user"},
	{marker: "Δ57", config: anyDiff, reported: true, compat: "C2", reason: "the user is the one the workspace reports: its name, and every path and owner derived from it"},
	{marker: "Δ57", old: noCurrentUser, reported: true, compat: "C1", reason: "a written section without a user name fails in Go; here it is not read"},
	{marker: "Δ58", config: anyDiff, compat: "C2", reason: "a list or a map given to a variable in an environments section is its default, as in a targets section; Go drops it"},
	{marker: "Δ58", old: droppedInEnvironments, kernel: true, compat: "C2", reason: "Go's warning for the value it drops"},
	{marker: "Δ59", compat: "C0", reason: "a pip path outside the sync root has the message of every other local path"},
	{marker: "Δ59", old: pipOutsideSyncRoot, reported: true, compat: "C0", reason: "Go's message is that of the failed open under the sync root"},
	// Differences no pair of the corpus shows: the entry gives the marker its class.
	{marker: "Δ31", compat: "C2", reason: "a pipeline's waits are computed from the other pipelines as written; Go adds them in key order, so a later pipeline sees the waits of an earlier one"},
	{marker: "Δ34", compat: "C2", reason: "the cloud is read from the host name; the SDK may ask the host's metadata first, so the tag rules differ on a host whose name does not tell its cloud"},
	{marker: "Δ35", compat: "C0", reason: "an unknown cloud is an error; Go panics"},
	{marker: "Δ36", compat: "C0", reason: "Go's warning for a file trigger that matches no synced file is not given: it needs the list of synced files"},
	{marker: "Δ40", compat: "C1", reason: "a bundle root with glob characters in its path works; Go refuses it (the corpus copies a bundle to a folder without them)"},
	{marker: "Δ47", compat: "C2", reason: "the folder of an artifact is literal text in its default wheel pattern; Go joins it into the pattern unescaped, so glob characters in the folder change what matches"},
	{marker: "Δ60", compat: "C0", reason: "the app permission warning is given for an app that fails a source check too"},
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
func expectedOld(o diag.Diagnostic, nw engine.Diagnostics, newCfg any, marks map[string]int) *expectedDiff {
	for i := range expectedDiffs {
		e := &expectedDiffs[i]
		if e.old == nil || !e.old(o, newCfg) || (e.kernel && marks[e.marker] == 0) {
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

// lastStepField is the config difference of an error only the spec reports: the fields the rules marked
// `stop: last` write (the deployment block, format and edit_mode of a job, the deployment block of a
// pipeline) are in the old config and not in the new one.
func lastStepField(d diff) bool {
	for _, f := range []string{"resources.jobs.*.deployment", "resources.jobs.*.format", "resources.jobs.*.edit_mode", "resources.pipelines.*.deployment"} {
		if d.Class == "missing in new at "+f {
			return true
		}
	}
	return false
}

// firstOfTwoNames is the config difference of Δ15: a UC name field where the old side holds a reference
// to a catalog or a schema of the bundle and the new side the name as written.
func firstOfTwoNames(d diff) bool {
	return strings.HasPrefix(d.Class, "value at resources.") && strings.Contains(d.Old, "${resources.") && !strings.Contains(d.New, "${")
}

// stepIntoReference is the old diagnostic of Δ56: Go's lookup finds the text of a reference where it
// steps into the value.
func stepIntoReference(o diag.Diagnostic, _ any) bool {
	return strings.HasPrefix(o.Summary, "expected a map to index ") && strings.HasSuffix(o.Summary, ", found string")
}

// anyDiff is the config difference of a marker that changes an input of the whole config: the current
// user (Δ57), the value of a variable (Δ58). It applies only to a pair in which the marker did apply.
func anyDiff(diff) bool { return true }

// noCurrentUser is the old diagnostic of Δ57 for a written section that has no user name.
func noCurrentUser(o diag.Diagnostic, _ any) bool {
	return o.Summary == "unable to expand workspace root: current user not set"
}

// pipOutsideSyncRoot is the old diagnostic of Δ59.
func pipOutsideSyncRoot(o diag.Diagnostic, _ any) bool {
	return strings.HasPrefix(o.Summary, "unable to determine if ") && strings.HasSuffix(o.Summary, ": invalid argument")
}

// droppedInEnvironments is the old diagnostic of Δ58: a warning of the normalization below environments.
func droppedInEnvironments(o diag.Diagnostic, _ any) bool {
	return o.Severity == diag.Warning && strings.HasPrefix(diagPath(o), "environments.") && strings.Contains(diagPath(o), ".variables.")
}

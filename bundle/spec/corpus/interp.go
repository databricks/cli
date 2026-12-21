package main

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// The new side of the comparison: "typed" is the typed engine (bundle/spec/engine); "interp" is the
// reference interpreter (bundle/spec/interp), which runs the spec itself. Both are compared with the
// old pipeline by the same policies.
const (
	sideTyped   = "typed"
	sideInterp  = "interp"
	sideVsTyped = "vs-typed"
	// sideOld runs the old pipeline only, to write its recordings (-record).
	sideOld = "old"
)

// plainDiags is the diagnostics of the engine as the old pipeline's type, for the policies that compare
// two sides' diagnostics.
func plainDiags(ds engine.Diagnostics) diag.Diagnostics {
	out := make(diag.Diagnostics, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.Diagnostic)
	}
	return out
}

// runInterp runs the reference interpreter to stage, in the working directory dir. It returns the tree
// as plain data, the fields it left out by reason, the Δ markers of the kernel statements that applied,
// its diagnostics in the engine's form, so the diagnostic policies apply, and the stop point Initialize
// ended at (spec G5; "" when it ran to its end).
func runInterp(specSrc, dir string, st engine.Stage, in engine.Inputs, pyLoad, pyMutate *interp.PythonRun) (any, map[string]int, map[string]int, engine.Diagnostics, string, error) {
	it, err := interp.New(specSrc, dir, st, in)
	if err != nil {
		return nil, nil, nil, nil, "", err
	}
	if err := it.SetPython(pyLoad, pyMutate); err != nil {
		return nil, nil, nil, nil, "", err
	}
	tree, ds := it.Output()
	firings.add(it.RuleLines(), it.Fired)
	return tree, it.Unsupported, it.Marks, fromInterp(ds), it.Stop, nil
}

// firings sums, over the pairs of a run, how often each rule of the spec fired in the interpreter. A
// rule that never fires is not exercised by the corpus: the report lists those.
var firings = &firingCount{rules: map[int]string{}, fired: map[int]int{}}

type firingCount struct {
	mu    sync.Mutex
	rules map[int]string
	fired map[int]int
}

func (f *firingCount) add(rules map[int]string, fired map[int]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	maps.Copy(f.rules, rules)
	for line, n := range fired {
		f.fired[line] += n
	}
}

// unfired are the rules that never fired, as "line kind header", in spec order.
func (f *firingCount) unfired() []string {
	var lines []int
	for line := range f.rules {
		if f.fired[line] == 0 {
			lines = append(lines, line)
		}
	}
	slices.Sort(lines)
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = fmt.Sprintf("%d %s", line, f.rules[line])
	}
	return out
}

// fromInterp converts the interpreter's diagnostics to the engine's: the path of each one, its
// location, and the spec rule that emitted it.
func fromInterp(ds []interp.Diag) engine.Diagnostics {
	out := make(engine.Diagnostics, 0, len(ds))
	for _, d := range ds {
		node := pathNode(d.Parts())
		nd := engine.Diagnostic{
			Severity: d.Severity, Summary: d.Summary, Detail: d.Detail,
			Rule: engine.Rule{Line: d.Rule.Line, Marker: d.Rule.Marker},
		}
		if node != nil || d.AtRoot {
			nd.Paths = []*structpath.PathNode{node}
		}
		for _, parts := range d.MoreParts() {
			nd.Paths = append(nd.Paths, pathNode(parts))
		}
		if d.Loc.File != "" {
			nd.Locations = []diag.Location{{File: d.Loc.File, Line: d.Loc.Line, Column: d.Loc.Col}}
		}
		out = append(out, nd)
	}
	return out
}

// pathNode is a path of a diagnostic of the interpreter as the diagnostics of the engine hold one.
func pathNode(parts []any) *structpath.PathNode {
	var node *structpath.PathNode
	for _, part := range parts {
		switch p := part.(type) {
		case string:
			node = structpath.NewStringKey(node, p)
		case int:
			node = structpath.NewIndex(node, p)
		}
	}
	return node
}

// interpDiffs compares the old config with the interpreter's tree. The interpreter's tree is generic
// data, and the old side is the typed config, whose JSON has the encoder's own rules (a zero field that
// was written is sent, an empty struct is written as {}, a reference in an int field is 0). So the tree
// is read into the typed config the way the old pipeline reads its own tree, and the
// two typed configs are compared as JSON, as configDiffs does for the typed engine.
func interpDiffs(old, tree any) []diff {
	// A value a rule wrote is read against the type of its field first, as the old pipeline reads the
	// tree after each mutator (an int in a float field, a number in a string field).
	read, err := bundletest.ReadPlainTree(tree)
	if err != nil {
		return []diff{{Class: "config: interp tree does not fit the config types", Message: err.Error()}}
	}
	out := configDiffs(old, &read.Root)
	if strictProjection {
		strictDiffs(read, &out)
	}
	return out
}

// interpEncoderDiffs is interpDiffs for -encoder: the old side is the JSON "bundle validate -o json"
// prints, which shows a zero a file wrote, a null, and the text of a reference that is pending in a
// field that is not a string. The interpreter's tree is printed the same way: read into the config
// types, redacted, and converted back with the tree itself as the reference, so a value of the tree
// that the types cannot hold is kept as the tree has it.
func interpEncoderDiffs(old, tree any) []diff {
	read, err := bundletest.ReadPlainTree(tree)
	if err != nil {
		return []diff{{Class: "config: interp tree does not fit the config types", Message: err.Error()}}
	}
	redacted, err := dresources.RedactSensitiveConfigValues(&read.Root)
	if err != nil {
		return []diff{{Class: "config: new redact", Message: err.Error()}}
	}
	printed, err := read.Output(redacted)
	if err != nil {
		return []diff{{Class: "config: new encode", Message: err.Error()}}
	}
	nw, err := toAny(printed)
	if err != nil {
		return []diff{{Class: "config: new encode", Message: err.Error()}}
	}
	var out []diff
	walkJSON(reflect.TypeFor[config.Root](), reflect.TypeFor[config.Root](), nil, old, nw, &out)
	return out
}

// strictProjection makes the reading of the interpreter's tree into the config types strict (-strict):
// a scalar that the reading converts to another kind, and a value that it drops, are differences of
// their own class. Without it they are silent.
var strictProjection bool

// strictDiffs reports what the config types changed of the tree as the interpreter gave it.
func strictDiffs(read *bundletest.PlainTree, out *[]diff) {
	root := reflect.TypeFor[config.Root]()
	for _, c := range read.Conversions() {
		var path []pathSeg
		for _, part := range c.Path {
			key, isKey := part.(string)
			path = append(path, pathSeg{key: key, index: !isKey})
		}
		if c.To == "" {
			*out = append(*out, diff{Class: "strict: dropped by the config types at " + pattern(root, path), New: c.From})
			continue
		}
		*out = append(*out, diff{Class: fmt.Sprintf("strict: %s read as %s at %s", c.From, c.To, pattern(root, path)), Old: fmt.Sprint(c.Value)})
	}
}

// The comparison of the typed engine with the interpreter (vs-typed) is restricted to what the typed
// engine implements: the fields that a compiled rule or a step writes, and the diagnostics of those
// rules (engine.OwnedFields, engine.OwnedRules). The interpreter runs the whole spec, so without the
// restriction every rule not built yet would be a difference; with it, a difference is a bug of a
// step, of the generator or of the spec.

// ownedDiags are the diagnostics of the rules the typed engine implements.
func ownedDiags(ds engine.Diagnostics) engine.Diagnostics {
	return slices.DeleteFunc(slices.Clone(ds), func(d engine.Diagnostic) bool {
		return !engine.OwnedRules[d.Rule.Line]
	})
}

// ownedDiffs are the config differences at a field the typed engine implements, or below one.
func ownedDiffs(diffs []diff) []diff {
	return slices.DeleteFunc(diffs, func(d diff) bool {
		_, pat, ok := strings.Cut(d.Class, " at ")
		return !ok || !ownedField(pat)
	})
}

// ownedField reports whether a path pattern of the report ("a.*.b.[].c") is an owned field or below one.
func ownedField(pat string) bool {
	for _, f := range engine.OwnedFields {
		// the engine writes a list element as "[*]", the report as ".[]"
		f = strings.ReplaceAll(f, "[*]", ".[]")
		if pat == f || strings.HasPrefix(pat, f+".") {
			return true
		}
	}
	return false
}

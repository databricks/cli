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
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/structs/structpath"
)

// The new side of the comparison: "typed" is the typed engine (bundle/spec/engine); "interp" is the
// reference interpreter (bundle/spec/interp), which runs the spec itself. Both are compared with the
// old pipeline by the same policies.
const (
	sideTyped   = "typed"
	sideInterp  = "interp"
	sideVsTyped = "vs-typed"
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
// and its diagnostics in the engine's form, so the diagnostic policies apply.
func runInterp(specSrc, dir string, st engine.Stage, in engine.Inputs) (any, map[string]int, map[string]int, engine.Diagnostics, error) {
	it, err := interp.New(specSrc, dir, st, in)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	tree, ds := it.Output()
	firings.add(it.RuleLines(), it.Fired)
	return tree, it.Unsupported, it.Marks, fromInterp(ds), nil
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
			Severity: d.Severity, Summary: d.Summary,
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
// is read into the typed config the way the old pipeline reads its own tree (convert.ToTyped), and the
// two typed configs are compared as JSON, as configDiffs does for the typed engine.
func interpDiffs(old, tree any) []diff {
	var root config.Root
	// A value a rule wrote is read against the type of its field first, as the old pipeline reads the
	// tree after each mutator (an int in a float field, a number in a string field).
	d := toDyn(tree)
	v, _ := convert.Normalize(&root, d)
	if err := convert.ToTyped(&root, v); err != nil {
		return []diff{{Class: "config: interp tree does not fit the config types", Message: err.Error()}}
	}
	out := configDiffs(old, &root)
	if strictProjection {
		strictDiffs("", d, v, &out)
	}
	return out
}

// interpEncoderDiffs is interpDiffs for -encoder: the old side is the JSON "bundle validate -o json"
// prints, which shows a zero a file wrote, a null, and the text of a reference that is pending in a
// field that is not a string. The interpreter's tree is printed the same way: read into the config
// types, redacted, and converted back with the tree itself as the reference (convert.FromTyped), so a
// value of the tree that the types cannot hold is kept as the tree has it.
func interpEncoderDiffs(old, tree any) []diff {
	var root config.Root
	v, _ := convert.Normalize(&root, toDyn(tree))
	if err := convert.ToTyped(&root, v); err != nil {
		return []diff{{Class: "config: interp tree does not fit the config types", Message: err.Error()}}
	}
	redacted, err := dresources.RedactSensitiveConfigValues(&root)
	if err != nil {
		return []diff{{Class: "config: new redact", Message: err.Error()}}
	}
	converted, err := convert.FromTyped(redacted, v)
	if err != nil {
		return []diff{{Class: "config: new encode", Message: err.Error()}}
	}
	nw, err := toAny(converted.AsAny())
	if err != nil {
		return []diff{{Class: "config: new encode", Message: err.Error()}}
	}
	var out []diff
	walkJSON(reflect.TypeFor[config.Root](), reflect.TypeFor[config.Root](), "", old, nw, &out)
	return out
}

// strictProjection makes the reading of the interpreter's tree into the config types strict (-strict):
// a scalar that the reading converts to another kind, and a value that it drops, are differences of
// their own class. Without it they are silent.
var strictProjection bool

// strictDiffs compares the tree as the interpreter gave it (a) with the tree as the config types read
// it (b).
func strictDiffs(path string, a, b dyn.Value, out *[]diff) {
	root := reflect.TypeFor[config.Root]()
	switch a.Kind() {
	case dyn.KindMap:
		if b.Kind() != dyn.KindMap {
			break
		}
		for _, p := range a.MustMap().Pairs() {
			k := p.Key.MustString()
			bm := b.MustMap()
			bv, ok := bm.GetByString(k)
			if !ok {
				if p.Value.Kind() != dyn.KindNil {
					*out = append(*out, diff{Class: "strict: dropped by the config types at " + pattern(root, join(path, k)), New: p.Value.Kind().String()})
				}
				continue
			}
			strictDiffs(join(path, k), p.Value, bv, out)
		}
		return
	case dyn.KindSequence:
		if b.Kind() != dyn.KindSequence {
			break
		}
		for i, e := range a.MustSequence() {
			if i < len(b.MustSequence()) {
				strictDiffs(fmt.Sprintf("%s[%d]", path, i), e, b.MustSequence()[i], out)
			}
		}
		return
	default:
	}
	if a.Kind() != b.Kind() && a.Kind() != dyn.KindNil {
		*out = append(*out, diff{Class: fmt.Sprintf("strict: %s read as %s at %s", a.Kind(), b.Kind(), pattern(root, path)), Old: fmt.Sprint(a.AsAny())})
	}
}

// toDyn is plain data (maps, lists, scalars, nil) as a dyn value, for convert.ToTyped.
func toDyn(x any) dyn.Value {
	switch x := x.(type) {
	case nil:
		return dyn.NilValue
	case map[string]any:
		m := make(map[string]dyn.Value, len(x))
		for k, v := range x {
			m[k] = toDyn(v)
		}
		return dyn.V(m)
	case []any:
		l := make([]dyn.Value, len(x))
		for i, v := range x {
			l[i] = toDyn(v)
		}
		return dyn.V(l)
	}
	return dyn.V(x)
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

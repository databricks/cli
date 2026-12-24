package main

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/interp"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

// runInterp runs the reference interpreter to stage, in the working directory dir. It returns the tree
// as plain data, the fields it left out by reason, the Δ markers of the kernel statements that applied,
// its diagnostics in the form the diagnostic policies compare, and the stop point Initialize
// ended at (spec G5; "" when it ran to its end).
func runInterp(specSrc, dir string, st interp.Stage, in interp.Inputs, pyLoad, pyMutate *interp.PythonRun) (any, map[string]int, map[string]int, newDiags, string, error) {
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

// fromInterp converts the interpreter's diagnostics to diag.Diagnostic: the path of each one, its
// location, and the spec rule that emitted it.
func fromInterp(ds []interp.Diag) newDiags {
	out := make(newDiags, 0, len(ds))
	for _, d := range ds {
		node := pathNode(d.Parts())
		nd := newDiag{
			Severity: d.Severity, Summary: d.Summary, Detail: d.Detail,
			Rule: specRule{Line: d.Rule.Line, Marker: d.Rule.Marker},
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

// pathNode is a path of a diagnostic of the interpreter as a structpath.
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
// data, and the pipeline's side is the typed config, whose JSON has the encoder's own rules (a zero field that
// was written is sent, an empty struct is written as {}, a reference in an int field is 0). So the tree
// is read into the typed config the way the pipeline reads a file, and the two typed configs are
// compared as JSON.
func interpDiffs(old, tree any) []diff {
	// A value a rule wrote is read against the type of its field first, as the old pipeline reads the
	// tree (an int in a float field, a number in a string field).
	read, err := readTypedTree(tree)
	if err != nil {
		return []diff{{Class: "config: interp tree does not fit the config types", Message: err.Error()}}
	}
	out := configDiffs(old, &read.Root)
	if strictProjection {
		strictDiffs(read, &out)
	}
	return out
}

// strictProjection makes the reading of the interpreter's tree into the config types strict (-strict):
// a scalar that the reading converts to another kind, and a value that it drops, are differences of
// their own class. Without it they are silent.
var strictProjection bool

// strictDiffs reports what the config types changed of the tree as the interpreter gave it.
func strictDiffs(read *typedTree, out *[]diff) {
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

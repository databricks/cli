package main

import (
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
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

// runInterp runs the reference interpreter to stage. It returns the tree as plain data, the fields it
// left out by reason, and its diagnostics in the engine's form, so the diagnostic policies apply.
func runInterp(specSrc, dir string, st engine.Stage, in engine.Inputs) (any, map[string]int, engine.Diagnostics, error) {
	it, err := interp.New(specSrc, dir, st, in)
	if err != nil {
		return nil, nil, nil, err
	}
	tree, ds := it.Output()
	return tree, it.Unsupported, fromInterp(ds), nil
}

// fromInterp converts the interpreter's diagnostics to the engine's: the path of each one, its
// location, and the spec rule that emitted it.
func fromInterp(ds []interp.Diag) engine.Diagnostics {
	out := make(engine.Diagnostics, 0, len(ds))
	for _, d := range ds {
		var node *structpath.PathNode
		for _, part := range d.Parts() {
			switch p := part.(type) {
			case string:
				node = structpath.NewDotString(node, p)
			case int:
				node = structpath.NewIndex(node, p)
			}
		}
		nd := engine.Diagnostic{
			Severity: d.Severity, Summary: d.Summary,
			Rule: engine.Rule{Line: d.Rule.Line, Marker: d.Rule.Marker},
		}
		if node != nil {
			nd.Paths = []*structpath.PathNode{node}
		}
		if d.Loc.File != "" {
			nd.Locations = []diag.Location{{File: d.Loc.File, Line: d.Loc.Line, Column: d.Loc.Col}}
		}
		out = append(out, nd)
	}
	return out
}

// interpDiffs compares the old config with the interpreter's tree, as configDiffs compares it with the
// typed engine: both as JSON, with the path patterns named from the config types.
func interpDiffs(old, tree any) []diff {
	oj, err := toAny(old)
	if err != nil {
		return []diff{{Class: "config: old encode", Message: err.Error()}}
	}
	nj, err := toAny(tree)
	if err != nil {
		return []diff{{Class: "config: interp encode", Message: err.Error()}}
	}
	var out []diff
	walkJSON(reflect.TypeFor[config.Root](), reflect.TypeFor[config.Root](), "", oj, nj, &out)
	return out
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

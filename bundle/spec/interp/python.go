package interp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// The Python phases (spec §9). The interpreter does not run Python: it is given the files of the two
// runs, and takes from them what Python did, which is the input of the two epochs.

// PythonRun is the files of one run of the Python process: the tree it was given (input.json) and the
// tree and the locations it returned (output.json, locations.json).
type PythonRun struct {
	Input, Output, Locations, Diagnostics []byte
}

// pythonFile is the name Go gives the YAML that Python generated, in the bundle root: a value of
// Python without a location of its own is written there (python_mutator.go loadOutput).
const pythonFile = "__generated_by_python__.yml"

// SetPython gives the interpreter the two runs; a phase that did not run is nil. It is called before
// the first value is read.
func (in *Interp) SetPython(load, mutate *PythonRun) error {
	if load == nil {
		return nil
	}
	before, after, err := in.pythonTrees(load)
	if err != nil || after == nil {
		return err
	}
	in.pythonAdd(before, after)
	if mutate == nil {
		return nil
	}
	before, after, err = in.pythonTrees(mutate)
	if err != nil || after == nil {
		return err
	}
	in.pythonWrites = map[string]*Value{}
	in.pythonKeys = map[string][]string{}
	in.pythonDiff(parsePath("resources"), before.Get("resources"), after.Get("resources"))
	return nil
}

// pythonTrees are the trees of a run, the returned one with the locations Python gave: a value has the
// location of the nearest path above it that Python names, else it is of the generated file. The
// diagnostics of the run are reported as they are; after is nil for a run that returned an error or a
// tree the loader cannot read (Y4).
func (in *Interp) pythonTrees(run *PythonRun) (before, after *Value, err error) {
	if before, err = parseJSON(string(run.Input), "input.json"); err != nil {
		return nil, nil, err
	}
	failed, err := in.pythonDiags(run.Diagnostics)
	if err != nil || failed || len(run.Output) == 0 {
		return before, nil, err
	}
	locs := map[string]Loc{}
	dec := json.NewDecoder(bytes.NewReader(run.Locations))
	for dec.More() {
		var e struct {
			Path         string
			Line, Column int
		}
		if err := dec.Decode(&e); err != nil {
			return nil, nil, fmt.Errorf("locations.json: %w", err)
		}
		// The file of a value is the one its relative paths are taken from: for a value of Python that is
		// the generated file in the bundle root, not the Python file (Y4). The line is Python's.
		locs[parsePath(e.Path).String()] = Loc{File: rt.SlashPath(filepath.Join(in.dir, pythonFile)), Line: e.Line, Col: e.Column}
	}
	file := filepath.Join(in.dir, pythonFile)
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(run.Output)).Decode(&doc); err != nil {
		in.loadError(Diag{Severity: diag.Error, Summary: fmt.Sprintf("failed to parse output file: %v", err)})
		return before, nil, nil
	}
	first := len(in.Diags)
	in.duplicateKeys(&doc, file, nil, true)
	l := &yamlLoader{file: file, active: map[*yaml.Node]bool{}}
	after = l.load(&doc)
	if l.err != nil {
		l.err.Summary = strings.Replace(l.err.Summary, "failed to load "+file+": ", "failed to parse output file: ", 1)
		in.loadError(*l.err)
		return before, nil, nil
	}
	pythonLocate(nil, after, Loc{File: rt.SlashPath(file), Line: 1, Col: 1}, locs)
	for i := first; i < len(in.Diags); i++ {
		// a key Python wrote twice: Go's text for it, at the place Python names for the value
		d := &in.Diags[i]
		d.Summary = fmt.Sprintf("duplicate key %q; the last value is used", d.Path.key())
		d.Detail = "Python code wrote the key twice to one mapping, for example as the keys 1 and \"1\" of a dict. A future release will reject duplicate keys."
		d.Loc = pythonLoc(d.Path, locs, d.Loc)
	}
	return before, after, nil
}

// pythonDiags reports the diagnostics a run of Python returned (diagnostics.json: one JSON object per
// line), and says whether one of them is an error.
func (in *Interp) pythonDiags(data []byte) (failed bool, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var e struct {
			Severity, Summary, Path string
			Location                struct {
				File         string
				Line, Column int
			}
		}
		if err := dec.Decode(&e); err != nil {
			return false, fmt.Errorf("diagnostics.json: %w", err)
		}
		d := Diag{Severity: diag.Warning, Summary: e.Summary, Path: parsePath(e.Path), Loc: Loc{File: e.Location.File, Line: e.Location.Line, Col: e.Location.Column}}
		if e.Severity == "error" {
			d.Severity = diag.Error
			failed = true
		}
		in.Diags = append(in.Diags, d)
	}
	if failed {
		in.loadFailed = true
	}
	return failed, nil
}

// pythonLoc is the location of the nearest path at or above p that Python names, else def.
func pythonLoc(p path, locs map[string]Loc, def Loc) Loc {
	for n := len(p); n > 0; n-- {
		if l, ok := locs[p[:n].String()]; ok {
			return l
		}
	}
	return def
}

func pythonLocate(p path, v *Value, loc Loc, locs map[string]Loc) {
	if l, ok := locs[p.String()]; ok {
		loc = l
	}
	v.Loc = loc
	if s, ok := v.V.(string); ok && rt.Refs(s) != nil {
		v.Raw = s
	}
	for _, k := range v.Keys {
		pythonLocate(p.with(seg{Key: k}), v.Fields[k], loc, locs)
	}
	for i, e := range v.Elems {
		pythonLocate(p.with(seg{Idx: i, IsIdx: true}), e, loc, locs)
	}
}

// pythonAdd is epoch 1 (Y1): a resource the load_resources run returned that it was not given is input,
// as a resource of a file is. It is read against the schema like one (L2).
func (in *Interp) pythonAdd(before, after *Value) {
	added := NewMap()
	res := after.Get("resources")
	for _, t := range res.Keys {
		for _, k := range res.Fields[t].Keys {
			if before.Get("resources").Get(t).Get(k).IsSet() {
				continue
			}
			if !added.Get(t).IsSet() {
				added.Set(t, NewMap())
			}
			added.Fields[t].Set(k, res.Fields[t].Fields[k])
		}
	}
	if len(added.Keys) == 0 {
		return
	}
	root := NewMap()
	root.Set("resources", added)
	n, ok := in.normalize(schemaRoot, nil, root)
	if !ok {
		return
	}
	n = in.normalizeLeaves(n)
	settleWritten(nil, n)
	if merged := in.merge(nil, in.tree, n); !merged.IsFail() {
		in.tree = merged
	}
}

// pythonDiff is epoch 2 (Y2): what the apply_mutators run changed below a resource. A changed scalar, a
// new key and a removed key are each one write at their path; a list that changed is one write of the
// whole list, whose elements are then those of the tree Python was given, with the rules of the first
// epochs applied. Removing an empty map, an empty list or a null is no change (Y3).
func (in *Interp) pythonDiff(p path, before, after *Value) {
	switch {
	case before.K == mapv && after.K == mapv && isMapType(p) && !sameKeys(before, after):
		// a map (tags) that gained or lost a key: the rules of the map are those of a write
		in.pythonWrites[p.String()] = after
	case before.K == mapv && after.K == mapv:
		for _, k := range before.Keys {
			b := before.Fields[k]
			if !after.Get(k).IsSet() {
				if b.IsSet() && !pythonEmpty(b) {
					in.pythonWrites[p.with(seg{Key: k}).String()] = Abs
				}
				continue
			}
			in.pythonDiff(p.with(seg{Key: k}), b, after.Fields[k])
		}
		for _, k := range after.Keys {
			if !before.Get(k).IsSet() {
				in.pythonWrites[p.with(seg{Key: k}).String()] = after.Fields[k]
				in.pythonKeys[p.String()] = append(in.pythonKeys[p.String()], k)
			}
		}
	case pythonEqual(before, after):
	default:
		in.pythonWrites[p.String()] = after
	}
}

// isMapType reports whether the field p is of a map type of the schema (not a struct).
func isMapType(p path) bool {
	t, _ := typeAt(p)
	return deref(t).Kind() == reflect.Map
}

// sameKeys reports whether two maps have the same keys with a value.
func sameKeys(a, b *Value) bool {
	for _, k := range a.Keys {
		if a.Fields[k].IsSet() != b.Get(k).IsSet() {
			return false
		}
	}
	for _, k := range b.Keys {
		if b.Fields[k].IsSet() != a.Get(k).IsSet() {
			return false
		}
	}
	return true
}

func pythonEmpty(v *Value) bool {
	return (v.K == mapv && len(v.Keys) == 0) || (v.K == list && len(v.Elems) == 0)
}

// pythonEqual compares two JSON values; a whole float that came back as an int is the same number
// (apply_python_output.go isWholeFloatAsInt).
func pythonEqual(a, b *Value) bool {
	if a.K == scalar && b.K == scalar {
		x, xok := number(a)
		y, yok := number(b)
		if xok && yok {
			return x == y
		}
	}
	if a.K != b.K {
		return false
	}
	switch a.K {
	case list:
		if len(a.Elems) != len(b.Elems) {
			return false
		}
		for i := range a.Elems {
			if !pythonEqual(a.Elems[i], b.Elems[i]) {
				return false
			}
		}
		return true
	case mapv:
		if len(a.Keys) != len(b.Keys) {
			return false
		}
		for _, k := range a.Keys {
			if !b.Get(k).IsSet() && a.Fields[k].IsSet() || !pythonEqual(a.Fields[k], b.Get(k)) {
				return false
			}
		}
		return true
	default:
		return Equal(a, b)
	}
}

// pythonWrite is the value a mutator wrote at p, the input of the field in epoch 2: it replaces what the
// files and the target give. A list keeps the locations of the files for the values Python did not
// change (apply_python_output.go: an unchanged property keeps its location).
func (in *Interp) pythonWrite(p path, inp *Value) (*Value, bool) {
	v, ok := in.pythonWrites[p.String()]
	if !ok {
		keys := in.pythonKeys[p.String()]
		if len(keys) == 0 || inp.K != mapv {
			return nil, false
		}
		// keys a mutator added to this map: each is a write of its own, and the map has them
		c := *inp
		c.Fields = maps.Clone(inp.Fields)
		c.Keys = slices.Clone(inp.Keys)
		for _, k := range keys {
			c.Set(k, in.pythonWrites[p.with(seg{Key: k}).String()])
		}
		return &c, true
	}
	if v.K == list && inp.K == list {
		key := ""
		if class := in.mergeClassOf(p); strings.HasPrefix(class, "keyed(") {
			key = strings.TrimSuffix(strings.TrimPrefix(class, "keyed("), ")")
		}
		v = in.pythonGraft(p, inp, v, key)
	}
	return v, true
}

// pythonGraft is the list nw with the locations of old for equal values: the elements are matched by
// the key of the list's merge class, else by their position.
func (in *Interp) pythonGraft(p path, old, nw *Value, key string) *Value {
	out := &Value{K: list, Loc: old.Loc}
	for i, e := range nw.Elems {
		var from *Value
		for j, o := range old.Elems {
			if (key == "" && i == j) || (key != "" && in.elemKey(p, o, key) == in.elemKey(p, e, key)) {
				from = o
				break
			}
		}
		if from != nil {
			e = graftLoc(from, e)
		}
		out.Elems = append(out.Elems, e)
	}
	return out
}

// graftLoc gives nw the locations of old where both hold the same scalar, key by key.
func graftLoc(old, nw *Value) *Value {
	switch {
	case old.K == scalar && nw.K == scalar && pythonEqual(old, nw):
		c := *nw
		c.Loc = old.Loc
		return &c
	case old.K == mapv && nw.K == mapv:
		c := *nw
		c.Loc = old.Loc
		c.Fields = map[string]*Value{}
		for _, k := range nw.Keys {
			c.Fields[k] = nw.Fields[k]
			if o := old.Get(k); o.IsSet() {
				c.Fields[k] = graftLoc(o, nw.Fields[k])
			}
		}
		return &c
	case old.K == list && nw.K == list && len(old.Elems) == len(nw.Elems):
		c := *nw
		c.Loc = old.Loc
		c.Elems = make([]*Value, len(nw.Elems))
		for i := range nw.Elems {
			c.Elems[i] = graftLoc(old.Elems[i], nw.Elems[i])
		}
		return &c
	}
	return nw
}

// pythonWrote reports whether p is a value a mutator wrote, or is below one: a rule marked
// `mutated: skip` does not apply there.
func (in *Interp) pythonWrote(p path) bool {
	for n := len(p); n >= 3; n-- {
		if _, ok := in.pythonWrites[p[:n].String()]; ok {
			return true
		}
	}
	return false
}

package interp

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"go.yaml.in/yaml/v4"
)

// rootFileNames are the bundle root file names, in the order the root is looked for (spec L1).
var rootFileNames = []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml"}

// loadTree builds the input tree: the root file, its include entries, and the merge of the files in
// order (spec §3, L5). The root is found by the Go rule (the first candidate that exists); the spec's
// checks on the root and the includes run as rules. A bundle with no root file has an empty tree.
func (in *Interp) loadTree() error {
	in.tree = NewMap()
	var root *Value
	var rootPath string
	var rootEntries []string
	for _, name := range rootFileNames {
		p := filepath.Join(in.dir, name)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		v, err := parseFileValue(p)
		if err != nil {
			return err
		}
		root, rootPath = v, p
		rootEntries = includeEntries(v)
		break
	}
	if root == nil {
		return nil
	}
	in.tree = in.normalizeFile(rootPath, root)
	var rels []string
	for _, e := range rootEntries {
		for _, f := range includeMatches(in.dir, e) {
			v, err := parseFileValue(f)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(in.dir, f)
			rels = append(rels, filepath.ToSlash(rel))
			in.tree = in.merge(nil, in.tree, in.normalizeFile(f, v))
		}
	}
	in.includeFiles = rels
	in.rootIncludes = len(root.Get("include").Elems)
	in.foldAliases()
	return nil
}

// includeEntries are the strings of the root's include list.
func includeEntries(root *Value) []string {
	inc := root.Get("include")
	var out []string
	for _, e := range inc.Elems {
		if s, ok := e.Text(); ok {
			out = append(out, s)
		}
	}
	return out
}

// includeMatches are the files an include entry names: the file itself, or the sorted glob matches
// of a pattern, once each (the same rule as includeFiles in the typed engine).
func includeMatches(dir, entry string) []string {
	full := filepath.Join(dir, entry)
	if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
		return []string{full}
	}
	m, _ := filepath.Glob(full)
	return m
}

// parseFileValue reads a YAML file into the value tree, with the locations of its values.
func parseFileValue(path string) (*Value, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return NewMap(), nil
	}
	return fromYAML(doc.Content[0], path, map[*yaml.Node]bool{}), nil
}

// fromYAML converts a YAML node. A key with no value is an explicit null: absent, with its location.
// A string that holds a ${...} reference keeps its text in Raw.
// An alias that names a node being converted (a recursive document) is absent: no config is written
// that way.
func fromYAML(n *yaml.Node, file string, busy map[*yaml.Node]bool) *Value {
	if busy[n] {
		return Abs
	}
	busy[n] = true
	defer delete(busy, n)
	loc := Loc{File: file, Line: n.Line, Col: n.Column}
	switch n.Kind {
	case yaml.MappingNode:
		return mappingValue(n, file, loc, busy)
	case yaml.SequenceNode:
		out := &Value{K: list, Loc: loc, Anchor: n.Anchor != ""}
		for _, c := range n.Content {
			out.Elems = append(out.Elems, fromYAML(c, file, busy))
		}
		return out
	case yaml.AliasNode:
		return fromYAML(n.Alias, file, busy)
	default:
	}
	anchor := n.Anchor != ""
	switch n.ShortTag() {
	case "!!null":
		return &Value{K: absent, Loc: loc, Null: true, Anchor: anchor}
	case "!!bool":
		if b, err := strconv.ParseBool(n.Value); err == nil {
			return &Value{K: scalar, V: b, Loc: loc, Anchor: anchor}
		}
	case "!!int":
		// Base 10 first, without the leading zeros (010 is ten, not octal), then the base of the prefix:
		// the order of libs/dyn/yamlloader.
		if i, err := strconv.ParseInt(strings.TrimLeft(n.Value, "0"), 10, 64); err == nil {
			return &Value{K: scalar, V: i, Loc: loc, Anchor: anchor}
		}
		if i, err := strconv.ParseInt(n.Value, 0, 64); err == nil {
			return &Value{K: scalar, V: i, Loc: loc, Anchor: anchor}
		}
	case "!!float":
		if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
			return &Value{K: scalar, V: f, Loc: loc, Anchor: anchor}
		}
	}
	v := &Value{K: scalar, V: n.Value, Loc: loc, Anchor: anchor}
	if rt.Refs(n.Value) != nil {
		v.Raw = n.Value
	}
	return v
}

// mappingValue converts a YAML mapping. A merge key (<<) names one map or a list of maps: their keys
// come first, in order, and the keys the mapping writes itself replace them (libs/dyn/yamlloader).
func mappingValue(n *yaml.Node, file string, loc Loc, busy map[*yaml.Node]bool) *Value {
	own := NewMap()
	own.KeyLoc = map[string]Loc{}
	var merge *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.ShortTag() == "!!merge" {
			merge = n.Content[i+1]
			continue
		}
		own.Set(k.Value, fromYAML(n.Content[i+1], file, busy))
		own.KeyLoc[k.Value] = Loc{File: file, Line: k.Line, Col: k.Column}
	}
	out := NewMap()
	out.Loc = loc
	out.Anchor = n.Anchor != ""
	out.KeyLoc = map[string]Loc{}
	if merge != nil {
		nodes := []*yaml.Node{merge}
		if merge.Kind == yaml.SequenceNode {
			nodes = merge.Content
		}
		for _, m := range nodes {
			mv := fromYAML(m, file, busy)
			for _, k := range mv.Keys {
				out.Set(k, mv.Fields[k])
				out.KeyLoc[k] = mv.KeyLoc[k]
			}
		}
	}
	for _, k := range own.Keys {
		out.Set(k, own.Fields[k])
		out.KeyLoc[k] = own.KeyLoc[k]
	}
	return out
}

// normalizeFile is L2 for the value of one file: the kernel normalization against the schema (drops
// and warnings), then the formal part of the spec, the `**` input rule, on every scalar leaf.
func (in *Interp) normalizeFile(file string, v *Value) *Value {
	if !in.typed {
		return in.normalizeLeaves(v)
	}
	n, ok := in.normalize(schemaRoot, nil, v)
	if !ok {
		return NewMap()
	}
	in.fileDefs(rt.SlashPath(file), nil, n)
	return in.normalizeLeaves(n)
}

// normalizeLeaves applies the `**` normalization (L2) to every scalar leaf, before the merge.
func (in *Interp) normalizeLeaves(v *Value) *Value {
	return in.normalizeAt(nil, v)
}

func (in *Interp) normalizeAt(p path, v *Value) *Value {
	switch v.K {
	case mapv:
		out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, Null: v.Null, KeyLoc: v.KeyLoc}
		for _, k := range v.Keys {
			out.Set(k, in.normalizeAt(p.with(seg{Key: k}), v.Fields[k]))
		}
		return out
	case list:
		out := &Value{K: list, Loc: v.Loc}
		for i, e := range v.Elems {
			out.Elems = append(out.Elems, in.normalizeAt(p.with(seg{Idx: i, IsIdx: true}), e))
		}
		return out
	case scalar:
		r := in.deepInput()
		if r == nil {
			return v
		}
		n := in.runValue(r, p, v, true)
		if n.IsFail() {
			in.Unsupported[n.Msg]++
			return v
		}
		if !n.IsSet() {
			return v
		}
		n.Loc = v.Loc
		n.Raw = v.Raw
		return n
	default:
	}
	return v
}

// deepInput is the `**` input rule, or nil when the spec has none.
func (in *Interp) deepInput() *rule {
	for _, r := range in.rules {
		if r.kind == "input" && onlyDeep(r.pats) {
			return r
		}
	}
	return nil
}

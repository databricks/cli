package interp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// rootFileNames are the bundle root file names, in the order the root is looked for (spec L1).
var rootFileNames = []string{"databricks.yml", "databricks.yaml", "bundle.yml", "bundle.yaml"}

// loadTree builds the input tree: the root file, its include entries, and the merge of the files in
// order (spec §3, L5). The root is found by the Go rule (the first candidate that exists); the spec's
// checks on the root and the includes run as rules. A bundle with no root file has an empty tree. A
// file the loader cannot read (L2) is reported and ends the load: the tree is what was read before it.
func (in *Interp) loadTree() {
	in.tree = NewMap()
	var root *Value
	var rootPath string
	var rootEntries []string
	for _, name := range rootFileNames {
		p := filepath.Join(in.dir, name)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		v, ok := in.parseFile(p)
		if !ok {
			return
		}
		root, rootPath = v, p
		rootEntries = includeEntries(v)
		break
	}
	if root == nil {
		return
	}
	in.tree = in.normalizeFile(rootPath, root)
	if !includesOK(in.dir, rootEntries) {
		// L4: an entry that fails its check ends the load of the includes; the rules report it
		rootEntries = nil
	}
	var rels []string
	for _, e := range rootEntries {
		for _, f := range includeMatches(in.dir, e) {
			v, ok := in.parseFile(f)
			if !ok {
				return
			}
			rel, _ := filepath.Rel(in.dir, f)
			rels = append(rels, filepath.ToSlash(rel))
			merged := in.merge(nil, in.tree, in.normalizeFile(f, v))
			if merged.IsFail() {
				// N2: a kind mismatch ends the load; the files after this one are not read
				in.loadError(Diag{Severity: diag.Error, Summary: merged.Msg})
				return
			}
			in.tree = merged
		}
	}
	in.includeFiles = rels
	in.rootIncludes = len(root.Get("include").Elems)
	settleWritten(nil, in.tree)
	in.foldAliases()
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

// includesOK reports whether every include entry of the root file passes the checks of L4 (the rules
// of include[*] with severity E): relative, a valid pattern, a match for a literal name, and only YAML
// or JSON files.
func includesOK(dir string, entries []string) bool {
	for _, e := range entries {
		if strings.HasPrefix(e, "/") {
			return false
		}
		if _, err := filepath.Match(e, ""); err != nil {
			return false
		}
		m := includeMatches(dir, e)
		if len(m) == 0 && !strings.ContainsAny(e, "*?[") {
			return false
		}
		for _, f := range m {
			switch strings.ToLower(filepath.Ext(f)) {
			case ".yml", ".yaml", ".json":
			default:
				return false
			}
		}
	}
	return true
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

// parseFile reads a YAML file into the value tree, with the locations of its values (L2). Its
// duplicate keys are reported as warnings. ok is false for a file the loader cannot read: the error is
// reported with Go's text (bundle/config/root.go LoadFromBytes, libs/dyn/yamlloader), and the load ends.
func (in *Interp) parseFile(path string) (v *Value, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		in.loadError(Diag{Severity: diag.Error, Summary: err.Error()})
		return nil, false
	}
	var doc yaml.Node
	err = yaml.NewDecoder(bytes.NewReader(b)).Decode(&doc)
	if errors.Is(err, io.EOF) {
		return NewMap(), true
	}
	if err != nil {
		// A file that is not YAML: one error class, with the text of the parser.
		in.loadError(Diag{Severity: diag.Error, Summary: fmt.Sprintf("failed to load %s: %v", path, err)})
		return nil, false
	}
	in.duplicateKeys(&doc, path, nil, true)
	l := &yamlLoader{file: path, active: map[*yaml.Node]bool{}}
	v = l.load(&doc)
	if l.err != nil {
		in.loadError(*l.err)
		return nil, false
	}
	if d := targetsShape(path, v); d != nil {
		if d.Rule.Marker != "" {
			in.Marks[d.Rule.Marker]++
		}
		in.loadError(*d)
		return nil, false
	}
	return v, true
}

// targetsShape is the error of a file whose targets section the loader cannot take (L2): a scalar, or
// a target whose variables block is a scalar (Go config/root.go scalarTargetsError and the walk of
// rewriteTargetShorthands). Under the old name environments those shapes are left to the normalization,
// as in Go; one written as one whole reference, which the normalization lets through, is the error (Δ61).
func targetsShape(file string, v *Value) *Diag {
	if e := v.Get("environments"); e.K == scalar && isPureRef(e) {
		return &Diag{Severity: diag.Error, Summary: "expected map, found " + kindName(e), Path: parsePath("environments"), Loc: e.Loc, Rule: Rule{Marker: "Δ61"}}
	}
	t := v.Get("targets")
	if t.K == scalar {
		return &Diag{Severity: diag.Error, Summary: "expected map, found " + kindName(t), Path: parsePath("targets"), Loc: t.Loc}
	}
	targets := t.Elems
	for _, k := range t.Keys {
		targets = append(targets, t.Fields[k])
	}
	for _, tg := range targets {
		if vars := tg.Get("variables"); vars.K == scalar {
			return &Diag{Severity: diag.Error, Summary: fmt.Sprintf("failed to rewrite %s: expected a map or sequence, found %s", file, kindName(vars))}
		}
	}
	return nil
}

// loadError reports a file the loader cannot read; no rule runs on a bundle that did not load.
func (in *Interp) loadError(d Diag) {
	in.Diags = append(in.Diags, d)
	in.loadFailed = true
}

// duplicateKeys reports every key that repeats an earlier key of its mapping: a warning at the later
// key, whose value is the one used (libs/dyn/yamlloader/duplicates.go). Aliases are not followed, so a
// mapping reused through aliases is reported once; the mappings a merge key names are part of the
// mapping that merges them. known is false when an empty key is on the way: the warning has no path.
func (in *Interp) duplicateKeys(n *yaml.Node, file string, p path, known bool) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			in.duplicateKeys(c, file, p, known)
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			in.duplicateKeys(c, file, p.with(seg{Idx: i, IsIdx: true}), known)
		}
	case yaml.MappingNode:
		first := map[string]*yaml.Node{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.Kind != yaml.ScalarNode {
				continue
			}
			switch key.ShortTag() {
			case "!!str", "!!null":
			case "!!merge":
				merged := []*yaml.Node{value}
				if value.Kind == yaml.SequenceNode {
					merged = value.Content
				}
				for _, m := range merged {
					in.duplicateKeys(m, file, p, known)
				}
				continue
			default:
				continue
			}
			vp, vknown := p.with(seg{Key: key.Value}), known && key.Value != ""
			if f, ok := first[key.Value]; ok {
				d := Diag{
					Severity: diag.Warning,
					Summary:  fmt.Sprintf("duplicate key %q (first defined at line %d, column %d); the last value is used", key.Value, f.Line, f.Column),
					Loc:      Loc{File: file, Line: key.Line, Col: key.Column},
				}
				if vknown {
					d.Path = vp
				}
				in.Diags = append(in.Diags, d)
			} else {
				first[key.Value] = key
			}
			in.duplicateKeys(value, file, vp, vknown)
		}
	default:
	}
}

// yamlLoader converts the YAML nodes of one file, as libs/dyn/yamlloader/loader.go does. err is the
// first error: the file is then not loaded.
type yamlLoader struct {
	file string
	// active are the aliases being expanded: one that is reached again names itself.
	active map[*yaml.Node]bool
	err    *Diag
}

// fail records an error of the loader with Go's text: "failed to load <file>: yaml (<location>): <text>".
func (l *yamlLoader) fail(n *yaml.Node, format string, args ...any) *Value {
	if l.err == nil {
		loc := fmt.Sprintf("%s:%d:%d", l.file, n.Line, n.Column)
		l.err = &Diag{Severity: diag.Error, Summary: fmt.Sprintf("failed to load %s: yaml (%s): %s", l.file, loc, fmt.Sprintf(format, args...))}
	}
	return Abs
}

// load converts a YAML node. A key with no value is an explicit null: absent, with its location.
// A string that holds a ${...} reference keeps its text in Raw.
func (l *yamlLoader) load(n *yaml.Node) *Value {
	if l.err != nil {
		return Abs
	}
	loc := Loc{File: l.file, Line: n.Line, Col: n.Column}
	switch n.Kind {
	case yaml.DocumentNode:
		return l.load(n.Content[0])
	case yaml.MappingNode:
		return l.mapping(n, loc)
	case yaml.SequenceNode:
		out := &Value{K: list, Loc: loc, Anchor: n.Anchor != ""}
		for _, c := range n.Content {
			out.Elems = append(out.Elems, l.load(c))
		}
		return out
	case yaml.AliasNode:
		if l.active[n] {
			return l.fail(n, "cyclic reference to anchor %q", n.Value)
		}
		l.active[n] = true
		defer delete(l.active, n)
		return l.load(n.Alias)
	case yaml.ScalarNode:
	default:
		return l.fail(n, "unknown node kind: %v", n.Kind)
	}
	anchor := n.Anchor != ""
	switch st := n.ShortTag(); st {
	case "!!str", "!!timestamp":
		// A timestamp is read as its text: the config has no time field, and a string field takes it so.
	case "!!null":
		return &Value{K: absent, Loc: loc, Null: true, Anchor: anchor}
	case "!!bool":
		switch strings.ToLower(n.Value) {
		case "true":
			return &Value{K: scalar, V: true, Loc: loc, Anchor: anchor}
		case "false":
			return &Value{K: scalar, V: false, Loc: loc, Anchor: anchor}
		}
		return l.fail(n, "invalid bool value: %v", n.Value)
	case "!!int":
		// Base 10 first, without the leading zeros (010 is ten, not octal), then the base of the prefix.
		if i, err := strconv.ParseInt(strings.TrimLeft(n.Value, "0"), 10, 64); err == nil {
			return &Value{K: scalar, V: i, Loc: loc, Anchor: anchor}
		}
		if i, err := strconv.ParseInt(n.Value, 0, 64); err == nil {
			return &Value{K: scalar, V: i, Loc: loc, Anchor: anchor}
		}
		return l.fail(n, "invalid int value: %v", n.Value)
	case "!!float":
		if f, ok := yamlFloat(n.Value); ok {
			return &Value{K: scalar, V: f, Loc: loc, Anchor: anchor}
		}
		return l.fail(n, "invalid float value: %v", n.Value)
	default:
		return l.fail(n, "unknown tag: %v", st)
	}
	v := &Value{K: scalar, V: n.Value, Loc: loc, Anchor: anchor}
	if rt.Refs(n.Value) != nil {
		v.Raw = n.Value
	}
	return v
}

// yamlFloat is a YAML float: a number, or an infinity or a NaN in the YAML spelling.
func yamlFloat(s string) (float64, bool) {
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, true
	}
	low := strings.ToLower(s)
	inf := math.Inf(1)
	if rest, ok := strings.CutPrefix(low, "-"); ok {
		low, inf = rest, math.Inf(-1)
	} else {
		low = strings.TrimPrefix(low, "+")
	}
	switch low {
	case ".inf":
		return inf, true
	case ".nan":
		return math.NaN(), true
	}
	return 0, false
}

// mapping converts a YAML mapping. A merge key (<<) names one map or a list of maps: their keys come
// first, in order, and the keys the mapping writes itself replace them. A mapping has one merge key.
func (l *yamlLoader) mapping(n *yaml.Node, loc Loc) *Value {
	own := NewMap()
	own.KeyLoc = map[string]Loc{}
	var merge *yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != yaml.ScalarNode {
			return l.fail(n, "key is not a scalar")
		}
		switch st := k.ShortTag(); st {
		case "!!str", "!!null":
			// an unquoted null as a key is the string "null"
		case "!!merge":
			if merge != nil {
				if l.err == nil {
					l.err = &Diag{
						Severity: diag.Error,
						Summary:  "duplicate YAML merge key ('<<') is not allowed; to merge multiple maps, use a sequence: '<<: [*anchor1, *anchor2]'",
						Loc:      Loc{File: l.file, Line: k.Line, Col: k.Column},
					}
				}
				return Abs
			}
			merge = n.Content[i+1]
			continue
		default:
			return l.fail(n, "invalid key tag: %v", st)
		}
		own.Set(k.Value, l.load(n.Content[i+1]))
		own.KeyLoc[k.Value] = Loc{File: l.file, Line: k.Line, Col: k.Column}
	}
	out := NewMap()
	out.Loc = loc
	out.Anchor = n.Anchor != ""
	out.KeyLoc = map[string]Loc{}
	if merge != nil {
		var nodes []*yaml.Node
		switch merge.Kind {
		case yaml.SequenceNode:
			nodes = merge.Content
		case yaml.MappingNode, yaml.AliasNode:
			nodes = []*yaml.Node{merge}
		default:
			return l.fail(merge, "map merge requires map or sequence of maps as the value")
		}
		for _, m := range nodes {
			mv := l.load(m)
			if l.err == nil && mv.K != mapv {
				return l.fail(merge, "map merge requires map or sequence of maps as the value")
			}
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
	// a rule of the load (L8) reads the paths of the file it runs on
	in.fileTree = v
	n, ok := in.normalize(schemaRoot, nil, v)
	in.fileTree = nil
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

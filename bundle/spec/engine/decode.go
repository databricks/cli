package engine

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// decoder turns YAML nodes into typed values. It has no reflection: the generated decode functions
// call these helpers for each field. The helpers follow libs/dyn/convert/normalize.go: the same
// coercions, the same warnings and the same drops.
type decoder struct {
	meta  *Meta
	file  int32
	path  []pathPart
	diags diag.Diagnostics
}

// pathPart is one step of the path of a value: a key, or a list index when isIndex is set.
type pathPart struct {
	key     string
	index   int
	isIndex bool
}

// pushKey and pushIndex extend the path of the value being decoded, for diagnostics.
func (d *decoder) pushKey(k string) { d.path = append(d.path, pathPart{key: k}) }
func (d *decoder) pushIndex(i int)  { d.path = append(d.path, pathPart{index: i, isIndex: true}) }
func (d *decoder) pop()             { d.path = d.path[:len(d.path)-1] }

// structPaths builds the structpath node of the current path, for a diagnostic.
func (d *decoder) structPaths() []*structpath.PathNode {
	return structPaths(d.path)
}

// structPaths is a path of parts as the one structpath node of a diagnostic.
func structPaths(parts []pathPart) []*structpath.PathNode {
	var node *structpath.PathNode
	for _, p := range parts {
		if p.isIndex {
			node = structpath.NewIndex(node, p.index)
		} else {
			// a key that is not a plain name is written in brackets, as Go's dyn.ToStructPath does
			node = structpath.NewStringKey(node, p.key)
		}
	}
	return []*structpath.PathNode{node}
}

func (d *decoder) location(n *yaml.Node) diag.Location {
	return diag.Location{File: d.meta.Files[d.file], Line: n.Line, Column: n.Column}
}

func (d *decoder) warn(n *yaml.Node, summary string) {
	d.diags = append(d.diags, diag.Diagnostic{
		Severity:  diag.Warning,
		Summary:   summary,
		Locations: []diag.Location{d.location(n)},
		Paths:     d.structPaths(),
	})
}

func (d *decoder) pos(n *yaml.Node) Pos {
	return Pos{File: d.file, Line: int32(n.Line), Col: int32(n.Column)}
}

// deref follows an alias to the node it names. Anchors name plain nodes, so one step is enough.
func deref(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}

// merged is a mapping with its YAML merge key ("<<") applied, as the old loader applies it
// (libs/dyn/yamlloader loadMapping): the maps the key names are merged in order, a later one over
// an earlier one, and the keys the mapping writes itself win over all of them. A key keeps the
// place of its first occurrence. A mapping without the key is returned as it is. A merge value that
// is not a map or a list of maps is left alone: its key is then an unknown key of the mapping.
func merged(n *yaml.Node) *yaml.Node {
	at := -1
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i]; k.Value == "<<" && k.ShortTag() == "!!merge" {
			at = i
			break
		}
	}
	if at < 0 {
		return n
	}
	var maps []*yaml.Node
	switch m := deref(n.Content[at+1]); m.Kind {
	case yaml.SequenceNode:
		for _, e := range m.Content {
			maps = append(maps, deref(e))
		}
	case yaml.MappingNode:
		maps = []*yaml.Node{m}
	default:
		// a scalar is not a map to merge
	}
	if len(maps) == 0 {
		return n
	}
	out := mergedMap{node: *n, index: map[string]int{}}
	out.node.Content = nil
	for _, m := range maps {
		if m.Kind != yaml.MappingNode {
			return n
		}
		out.addAll(merged(m), -1)
	}
	out.addAll(n, at)
	return &out.node
}

// mergedMap is a mapping being built by merged: index is the place of each key in the content.
type mergedMap struct {
	node  yaml.Node
	index map[string]int
}

// addAll sets the entries of m, except the one at skip: a key that is there gets the new value.
func (o *mergedMap) addAll(m *yaml.Node, skip int) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if i == skip {
			continue
		}
		k, v := m.Content[i], m.Content[i+1]
		if at, ok := o.index[k.Value]; ok {
			o.node.Content[at+1] = v
			continue
		}
		o.index[k.Value] = len(o.node.Content)
		o.node.Content = append(o.node.Content, k, v)
	}
}

// kindName is dyn.Kind for a node, as the warnings name it.
func kindName(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "map"
	case yaml.SequenceNode:
		return "sequence"
	default:
		// other kinds need no action here
	}
	switch n.ShortTag() {
	case "!!null":
		return "nil"
	case "!!bool":
		return "bool"
	case "!!int":
		return "int"
	case "!!float":
		return "float"
	}
	return "string"
}

var pureRefRE = regexp.MustCompile(`^\$\{[^{}]*\}$`)

// isPureRef reports whether s is one ${...} reference, the case the normalizer keeps verbatim.
// isNull reports whether a node is a null scalar.
func isNull(n *yaml.Node) bool {
	n = deref(n)
	return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null"
}

func isPureRef(s string) bool {
	return pureRefRE.MatchString(s)
}

// setRef records s as the pending reference of fm.
func (d *decoder) setRef(fm *FieldMeta, s string) {
	fm.Ref = int32(len(d.meta.Refs))
	d.meta.Refs = append(d.meta.Refs, s)
	d.meta.RefSeen = true
}

// null records an explicit null. The normalizer warns for scalars; containers accept null silently.
func (d *decoder) null(n *yaml.Node, fm *FieldMeta, expected string, warn bool) {
	fm.Pres = Null
	fm.Pos = d.pos(n)
	if warn {
		d.warn(n, fmt.Sprintf("expected a %s value, found null", expected))
	}
}

func (d *decoder) mismatch(n *yaml.Node, expected string) {
	d.warn(n, fmt.Sprintf("expected %s, found %s", expected, kindName(n)))
}

// str decodes a string field. A bool, int or float is written as text. It returns the value and
// whether one is stored; a pending reference is stored as the text and recorded in fm.
func (d *decoder) str(n *yaml.Node, fm *FieldMeta) (string, bool) {
	n = deref(n)
	if n.Kind == yaml.ScalarNode {
		tag := n.ShortTag()
		if tag == "!!null" {
			d.null(n, fm, "string", true)
			return "", false
		}
		text, ok := scalarText(n)
		if ok {
			fm.Pos = d.pos(n)
			fm.Pres = Set
			if strings.Contains(text, "${") {
				d.setRef(fm, text)
			}
			return text, true
		}
	}
	d.mismatch(n, "string")
	return "", false
}

// scalarText is a scalar as the string field of the normalizer reads it.
func scalarText(n *yaml.Node) (string, bool) {
	switch n.ShortTag() {
	case "!!str", "!!timestamp":
		return n.Value, true
	case "!!bool":
		b, ok := boolValue(n.Value)
		return strconv.FormatBool(b), ok
	case "!!int":
		i, ok := intValue(n.Value)
		return strconv.FormatInt(i, 10), ok
	case "!!float":
		f, err := strconv.ParseFloat(n.Value, 64)
		return strconv.FormatFloat(f, 'f', -1, 64), err == nil
	}
	return "", false
}

// boolValue parses a YAML 1.1 bool name, as the normalizer does for strings, and the YAML 1.2
// true and false of a !!bool node.
func boolValue(s string) (bool, bool) {
	switch s {
	case "true", "True", "TRUE", "y", "Y", "yes", "Yes", "YES", "on", "On", "ON":
		return true, true
	case "false", "False", "FALSE", "n", "N", "no", "No", "NO", "off", "Off", "OFF":
		return false, true
	}
	return false, false
}

// intValue parses an integer the way libs/dyn/yamlloader does: base 10 first, then any base.
func intValue(s string) (int64, bool) {
	if i, err := strconv.ParseInt(strings.TrimLeft(s, "0"), 10, 64); err == nil {
		return i, true
	}
	i, err := strconv.ParseInt(s, 0, 64)
	return i, err == nil
}

// boolean decodes a bool field. A string is parsed with YAML's names for bool.
func (d *decoder) boolean(n *yaml.Node, fm *FieldMeta) (bool, bool) {
	n = deref(n)
	if n.Kind == yaml.ScalarNode {
		switch n.ShortTag() {
		case "!!null":
			d.null(n, fm, "bool", true)
			return false, false
		case "!!bool":
			b, _ := boolValue(n.Value)
			fm.Pos, fm.Pres = d.pos(n), Set
			return b, true
		case "!!str":
			if b, ok := boolValue(n.Value); ok {
				fm.Pos, fm.Pres = d.pos(n), Set
				return b, true
			}
			if isPureRef(n.Value) {
				fm.Pos, fm.Pres = d.pos(n), Set
				d.setRef(fm, n.Value)
				return false, false
			}
		}
	}
	d.mismatch(n, "bool")
	return false, false
}

// integer decodes an int field. A float with no precision loss is accepted, a string is parsed.
func (d *decoder) integer(n *yaml.Node, fm *FieldMeta) (int64, bool) {
	n = deref(n)
	if n.Kind == yaml.ScalarNode {
		switch n.ShortTag() {
		case "!!null":
			d.null(n, fm, "int", true)
			return 0, false
		case "!!int":
			if i, ok := intValue(n.Value); ok {
				fm.Pos, fm.Pres = d.pos(n), Set
				return i, true
			}
		case "!!float":
			f, err := strconv.ParseFloat(n.Value, 64)
			if err == nil && f == float64(int64(f)) {
				fm.Pos, fm.Pres = d.pos(n), Set
				return int64(f), true
			}
			if err == nil {
				d.warn(n, fmt.Sprintf(`cannot accurately represent "%g" as integer due to precision loss`, f))
				return 0, false
			}
		case "!!str":
			if i, err := strconv.ParseInt(n.Value, 10, 64); err == nil {
				fm.Pos, fm.Pres = d.pos(n), Set
				return i, true
			}
			if isPureRef(n.Value) {
				fm.Pos, fm.Pres = d.pos(n), Set
				d.setRef(fm, n.Value)
				return 0, false
			}
			d.warn(n, fmt.Sprintf("cannot parse %q as an integer", n.Value))
			return 0, false
		}
	}
	d.mismatch(n, "int")
	return 0, false
}

// float decodes a float field, the same way as integer.
func (d *decoder) float(n *yaml.Node, fm *FieldMeta) (float64, bool) {
	n = deref(n)
	if n.Kind == yaml.ScalarNode {
		switch n.ShortTag() {
		case "!!null":
			d.null(n, fm, "float", true)
			return 0, false
		case "!!float", "!!int":
			if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
				fm.Pos, fm.Pres = d.pos(n), Set
				return f, true
			}
			if i, ok := intValue(n.Value); ok {
				fm.Pos, fm.Pres = d.pos(n), Set
				return float64(i), true
			}
		case "!!str":
			if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
				fm.Pos, fm.Pres = d.pos(n), Set
				return f, true
			}
			if isPureRef(n.Value) {
				fm.Pos, fm.Pres = d.pos(n), Set
				d.setRef(fm, n.Value)
				return 0, false
			}
			d.warn(n, fmt.Sprintf("cannot parse %q as a floating point number", n.Value))
			return 0, false
		}
	}
	d.mismatch(n, "float")
	return 0, false
}

// object returns the mapping of a struct field, or false when the value is not one. A pure
// reference is kept as pending for the whole object.
func (d *decoder) object(n *yaml.Node, fm *FieldMeta) (*yaml.Node, bool) {
	n = deref(n)
	switch {
	case n.Kind == yaml.MappingNode:
		fm.Pos, fm.Pres = d.pos(n), Set
		return merged(n), true
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null":
		d.null(n, fm, "map", false)
		return nil, false
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" && isPureRef(n.Value):
		fm.Pos, fm.Pres = d.pos(n), Set
		d.setRef(fm, n.Value)
		return nil, false
	}
	d.mismatch(n, "map")
	return nil, false
}

// sequence returns the items of a list field, or false. A pure reference is kept as pending.
func (d *decoder) sequence(n *yaml.Node, fm *FieldMeta) ([]*yaml.Node, bool) {
	n = deref(n)
	switch {
	case n.Kind == yaml.SequenceNode:
		fm.Pos, fm.Pres = d.pos(n), Set
		items := make([]*yaml.Node, len(n.Content))
		for i, c := range n.Content {
			items[i] = deref(c)
		}
		return items, true
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null":
		d.null(n, fm, "sequence", false)
		return nil, false
	case n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" && isPureRef(n.Value):
		fm.Pos, fm.Pres = d.pos(n), Set
		d.setRef(fm, n.Value)
		return nil, false
	}
	d.mismatch(n, "sequence")
	return nil, false
}

// unknown warns about a key that is not a field of the struct, with the normalizer's wording.
func (d *decoder) unknown(k *yaml.Node) {
	d.warn(k, "unknown field: "+k.Value)
}

// duplicate warns when a key that was already written is written again. The last one wins.
func (d *decoder) duplicate(k *yaml.Node, fm *FieldMeta) {
	if fm.Pres == Absent {
		return
	}
	d.warn(k, fmt.Sprintf("duplicate key %q (first defined at line %d, column %d)", k.Value, fm.Pos.Line, fm.Pos.Col))
}

// anyValue converts a node to the untyped value of a field of type any: a map, a list or a scalar.
func (d *decoder) anyValue(n *yaml.Node) any {
	n = deref(n)
	switch n.Kind {
	case yaml.MappingNode:
		n = merged(n)
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			out[n.Content[i].Value] = d.anyValue(n.Content[i+1])
		}
		return out
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, c := range n.Content {
			out[i] = d.anyValue(c)
		}
		return out
	default:
		// other kinds need no action here
	}
	switch n.ShortTag() {
	case "!!null":
		return nil
	case "!!bool":
		b, _ := boolValue(n.Value)
		return b
	case "!!int":
		i, _ := intValue(n.Value)
		return i
	case "!!float":
		f, _ := strconv.ParseFloat(n.Value, 64)
		return f
	}
	if strings.Contains(n.Value, "${") {
		d.meta.RefSeen = true
	}
	return n.Value
}

// anyField decodes a field of type any and records it as set.
func (d *decoder) anyField(n *yaml.Node, fm *FieldMeta) (any, bool) {
	n = deref(n)
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		d.null(n, fm, "value", false)
		return nil, false
	}
	fm.Pos, fm.Pres = d.pos(n), Set
	return d.anyValue(n), true
}

// The y* helpers evaluate the input rules that run on a YAML node before it is decoded (the generated
// shorthandTargetVariable). A node made here takes the position of the node it stands for.

// yIf is a ternary over nodes.
func yIf(c bool, t, f *yaml.Node) *yaml.Node {
	if c {
		return t
	}
	return f
}

// yMapOf is the one-entry mapping {k: v}, at the position of v.
func yMapOf(k string, v *yaml.Node) *yaml.Node {
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k, Line: v.Line, Column: v.Column}
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Line: v.Line, Column: v.Column, Content: []*yaml.Node{key, v}}
}

// yIsSet is a node that is present and not null (a null is absent).
func yIsSet(n *yaml.Node) bool {
	return n != nil && !isNull(n)
}

func yIsScalar(n *yaml.Node) bool {
	return yIsSet(n) && n.Kind == yaml.ScalarNode
}

func yIsList(n *yaml.Node) bool {
	return yIsSet(n) && n.Kind == yaml.SequenceNode
}

func yIsMap(n *yaml.Node) bool {
	return yIsSet(n) && n.Kind == yaml.MappingNode
}

// yKeysAmong is whether a mapping's keys, sorted, are one of the shapes.
func yKeysAmong(n *yaml.Node, shapes [][]string) bool {
	var keys []string
	for i := 0; i+1 < len(n.Content); i += 2 {
		keys = append(keys, n.Content[i].Value)
	}
	slices.Sort(keys)
	for _, shape := range shapes {
		if slices.Equal(keys, shape) {
			return true
		}
	}
	return false
}

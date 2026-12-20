package engine

import (
	"os"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"go.yaml.in/yaml/v4"
)

// A file is decoded from its event stream (bundle/spec/yamlevent), not from a node tree: the
// generated sdecode functions (gen_sdecode.go) walk the flat array of events by index, so a file costs
// its events and the values it decodes, and no node. An alias is the index of the value it names, so
// it is read in place. The scalar rules (decode.go) read a scalar event as a node on the stack.

// sdec decodes one stream. The path, the diagnostics, the meta and the scalar rules are the decoder's.
type sdec struct {
	decoder
	ev  []yamlevent.Event
	buf []byte
}

var streamTags = [...]string{
	yamlevent.TagStr:       "!!str",
	yamlevent.TagNull:      "!!null",
	yamlevent.TagBool:      "!!bool",
	yamlevent.TagInt:       "!!int",
	yamlevent.TagFloat:     "!!float",
	yamlevent.TagTimestamp: "!!timestamp",
	yamlevent.TagMerge:     "!!merge",
}

// at follows an alias to the value it names.
func (d *sdec) at(v int32) int32 {
	if d.ev[v].Kind == yamlevent.KindAlias {
		return d.ev[v].End
	}
	return v
}

// after is the index of the event that follows the value at v.
func (d *sdec) after(v int32) int32 {
	if k := d.ev[v].Kind; k == yamlevent.KindMapStart || k == yamlevent.KindSeqStart {
		return d.ev[v].End + 1
	}
	return v + 1
}

// count is the number of elements of the list at v.
func (d *sdec) count(v int32) int {
	n := 0
	for it, end := v+1, d.ev[v].End; it < end; it = d.after(it) {
		n++
	}
	return n
}

// entries is the number of entries of the map at v.
func (d *sdec) entries(v int32) int {
	n := 0
	for k, end := v+1, d.ev[v].End; k < end; k = d.after(k + 1) {
		n++
	}
	return n
}

func (d *sdec) raw(v int32) []byte {
	e := &d.ev[v]
	return d.buf[e.Off : e.Off+e.Len]
}

func (d *sdec) spos(v int32) Pos {
	e := &d.ev[v]
	return Pos{File: d.file, Line: e.Line, Col: e.Col}
}

// node is the event at v as a node without its content: what the scalar rules and the warnings read.
func (d *sdec) node(v int32) yaml.Node {
	e := &d.ev[v]
	n := yaml.Node{Line: int(e.Line), Column: int(e.Col)}
	switch e.Kind {
	case yamlevent.KindMapStart:
		n.Kind, n.Tag = yaml.MappingNode, "!!map"
	case yamlevent.KindSeqStart:
		n.Kind, n.Tag = yaml.SequenceNode, "!!seq"
	default:
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, streamTags[e.Tag], string(d.raw(v))
	}
	return n
}

func (d *sdec) sstr(v int32, fm *FieldMeta) (string, bool) {
	n := d.node(d.at(v))
	return d.str(&n, fm)
}

func (d *sdec) sboolean(v int32, fm *FieldMeta) (bool, bool) {
	n := d.node(d.at(v))
	return d.boolean(&n, fm)
}

func (d *sdec) sinteger(v int32, fm *FieldMeta) (int64, bool) {
	n := d.node(d.at(v))
	return d.integer(&n, fm)
}

func (d *sdec) sfloat(v int32, fm *FieldMeta) (float64, bool) {
	n := d.node(d.at(v))
	return d.float(&n, fm)
}

// sobject is decoder.object: the index of the map of a struct field, or false.
func (d *sdec) sobject(v int32, fm *FieldMeta) (int32, bool) {
	v = d.at(v)
	if d.ev[v].Kind == yamlevent.KindMapStart {
		fm.Pos, fm.Pres = d.spos(v), Set
		return v, true
	}
	n := d.node(v)
	d.object(&n, fm)
	return 0, false
}

// ssequence is decoder.sequence: the index of the list of a list field, or false.
func (d *sdec) ssequence(v int32, fm *FieldMeta) (int32, bool) {
	v = d.at(v)
	if d.ev[v].Kind == yamlevent.KindSeqStart {
		fm.Pos, fm.Pres = d.spos(v), Set
		return v, true
	}
	n := d.node(v)
	d.sequence(&n, fm)
	return 0, false
}

func (d *sdec) sunknown(k int32) {
	n := d.node(k)
	d.unknown(&n)
}

func (d *sdec) sduplicate(k int32, fm *FieldMeta) {
	if fm.Pres != Absent {
		n := d.node(k)
		d.duplicate(&n, fm)
	}
}

func (d *sdec) sisNull(v int32) bool {
	e := &d.ev[d.at(v)]
	return e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagNull
}

// sanyField is decoder.anyField.
func (d *sdec) sanyField(v int32, fm *FieldMeta) (any, bool) {
	v = d.at(v)
	if d.sisNull(v) {
		n := d.node(v)
		d.null(&n, fm, "value", false)
		return nil, false
	}
	fm.Pos, fm.Pres = d.spos(v), Set
	return d.sanyValue(v), true
}

// sanyValue is decoder.anyValue.
func (d *sdec) sanyValue(v int32) any {
	v = d.at(v)
	e := &d.ev[v]
	switch e.Kind {
	case yamlevent.KindMapStart:
		out := make(map[string]any, d.entries(v))
		for k := v + 1; k < e.End; k = d.after(k + 1) {
			out[string(d.raw(k))] = d.sanyValue(k + 1)
		}
		return out
	case yamlevent.KindSeqStart:
		out := make([]any, 0, d.count(v))
		for it := v + 1; it < e.End; it = d.after(it) {
			out = append(out, d.sanyValue(it))
		}
		return out
	default:
		// a scalar
	}
	if e.Tag == yamlevent.TagStr || e.Tag == yamlevent.TagTimestamp || e.Tag == yamlevent.TagMerge {
		s := string(d.raw(v))
		if strings.Contains(s, "${") {
			d.meta.RefSeen = true
		}
		return s
	}
	n := d.node(v)
	return d.anyValue(&n)
}

// shorthand applies the input rule of a target variable to the entry at v and returns the value to
// decode: v itself, or a one-entry mapping around it that is added to the events.
func (d *sdec) shorthand(v int32) int32 {
	n := shorthandTargetVariable(evNode{d: d, v: v})
	if n.wrap == "" {
		return n.v
	}
	return d.wrapped(n.wrap, n.v)
}

// wrapped appends the mapping {key: value at v} to the events and returns its index. The mapping and
// its key take the position of v, and the value is an alias of v, so it is read in place.
func (d *sdec) wrapped(key string, v int32) int32 {
	line, col := d.ev[v].Line, d.ev[v].Col
	m := int32(len(d.ev))
	off := uint32(len(d.buf))
	d.buf = append(d.buf, key...)
	d.ev = append(d.ev,
		yamlevent.Event{Kind: yamlevent.KindMapStart, Line: line, Col: col, End: m + 3},
		yamlevent.Event{Kind: yamlevent.KindKey, Line: line, Col: col, Off: off, Len: uint32(len(key)), End: m + 1},
		yamlevent.Event{Kind: yamlevent.KindAlias, Line: line, Col: col, End: d.at(v)},
		yamlevent.Event{Kind: yamlevent.KindMapEnd, Line: line, Col: col, End: m + 3},
	)
	return m
}

// evNode is a value of an input rule that runs on the events of a file before the value is decoded
// (the generated shorthandTargetVariable): the value at event v, the one-entry mapping {wrap: value
// at v} when wrap is set, or no value when v is negative.
type evNode struct {
	d    *sdec
	v    int32
	wrap string
}

// evAbsent is no value.
var evAbsent = evNode{v: -1}

// The ev* helpers evaluate an input rule. An alias is neither a scalar, a list nor a map here: the
// rule reads the value as it is written.

func evIf(c bool, t, f evNode) evNode {
	if c {
		return t
	}
	return f
}

// evMapOf is the one-entry mapping {k: v}.
func evMapOf(k string, v evNode) evNode {
	v.wrap = k
	return v
}

// evIsSet is a value that is present and not null (a null is absent).
func evIsSet(n evNode) bool {
	return n.v >= 0 && (n.wrap != "" || !n.d.sisNull(n.v))
}

func (n evNode) kind() yamlevent.Kind {
	if n.wrap != "" {
		return yamlevent.KindMapStart
	}
	return n.d.ev[n.v].Kind
}

func evIsScalar(n evNode) bool {
	return evIsSet(n) && n.kind() == yamlevent.KindScalar
}

func evIsList(n evNode) bool {
	return evIsSet(n) && n.kind() == yamlevent.KindSeqStart
}

func evIsMap(n evNode) bool {
	return evIsSet(n) && n.kind() == yamlevent.KindMapStart
}

// evKeysAmong is whether a mapping's keys, sorted, are one of the shapes.
func evKeysAmong(n evNode, shapes [][]string) bool {
	keys := []string{n.wrap}
	if n.wrap == "" {
		keys = keys[:0]
		d := n.d
		for k, end := n.v+1, d.ev[n.v].End; k < end; k = d.after(k + 1) {
			keys = append(keys, string(d.raw(k)))
		}
	}
	slices.Sort(keys)
	for _, shape := range shapes {
		if slices.Equal(keys, shape) {
			return true
		}
	}
	return false
}

// readStream reads a file as an event stream. A file the lexer of yamlevent does not read is read by
// the YAML library there, so the error of a file that is not YAML is the library's.
func readStream(path string) (*yamlevent.Stream, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return yamlevent.Read(path, data)
}

// decodeStream decodes the stream of a file into a new tree. The file gets the next index in the
// meta's file table, so the caller decodes files in order to keep the indices in the load order.
func decodeStream(meta *Meta, path string, s *yamlevent.Stream) (*config.Root, *RootMeta, *decoder) {
	meta.Files = append(meta.Files, path)
	d := &sdec{decoder: decoder{meta: meta, file: int32(len(meta.Files) - 1)}, ev: s.Events, buf: s.Buf}
	cfg := &config.Root{}
	m := &RootMeta{}
	if len(d.ev) == 0 || d.ev[0].Kind != yamlevent.KindMapStart {
		return cfg, m, &d.decoder
	}
	d.sdecodeRoot(0, cfg, m)
	return cfg, m, &d.decoder
}

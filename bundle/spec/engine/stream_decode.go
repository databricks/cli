package engine

import (
	"bytes"
	"os"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/bundle/spec/yamlevent"
	"go.yaml.in/yaml/v4"
)

// The config is decoded from an event stream (bundle/spec/yamlevent), not from a node tree: the
// decoder (refl_sdecode.go) walks the flat array of events by index, so a load costs its events and
// the values it decodes, and no node. The stream is the merged events of the files of a bundle
// (stream_merge.go), each with its file, or the events of one value. An alias is the index of the
// value it names, so it is read in place. The scalar rules (decode.go) read a scalar event as a node
// on the stack.

// sdec decodes one stream: the events of a file, or the merged events of the files of a bundle. The
// path, the diagnostics, the meta and the scalar rules are the decoder's.
type sdec struct {
	decoder
	ev  []yamlevent.Event
	buf []byte
	// src and files are set for the merged stream of several files (stream_merge.go): src is the
	// file of each event, an index of Meta.Files, and files the checks of the files by that index,
	// which hold the events and the text of each file.
	src   []int32
	files []*sdec
	// in is the file whose events the decoder reads while it is at a value the merged stream only
	// names (enter), and outer the merged stream meanwhile.
	in    *sdec
	outer struct {
		ev  []yamlevent.Event
		src []int32
	}
	// seen is the stack of the fields the check of a file has seen in the structs that are open,
	// and elem the meta the check gives the elements of a list.
	seen []seenField
	elem FieldMeta
	// mute is set while the warnings are not wanted: for the questions the merge asks a file, and
	// for the decode of a value that was checked before.
	mute bool
	// pending are the fields of the load whose decode waits until they are read (deferField).
	pending map[*config.Target]pendingField
	// deferred is set during the check of a field whose decode waits, and refKeys are the keys of
	// the resources of the targets that hold a reference, found by that check, with the place of
	// their value: a rule of the load reports them, for every target (step_keys.go).
	deferred bool
	refKeys  []refKey
	// placesAny is set while a value of type any in the variables is decoded: the places of what is
	// inside it are kept (Meta.anyPlaces).
	placesAny bool
	// load is set for the decode of the files of a bundle, merged or not: a set list drops its equal
	// elements and a written zero follows the presence clause there (refl_sdecode.go). It is not set
	// for the decode of a value a reference resolved to.
	load bool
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

// kindExtern is an event of the merged stream that stands for a map or a list of one file, which the
// merge did not copy: the value at index End of the events of the file (stream_merge.go). The
// decoder reads such a value in its file.
const kindExtern yamlevent.Kind = 1 << 7

// enter is the value to read for the value at v, and whether the decoder moved to the events of a
// file for it: the caller calls leave when it has read the value.
func (d *sdec) enter(v int32) (int32, bool) {
	e := &d.ev[v]
	if e.Kind != kindExtern {
		return v, false
	}
	to := e.End
	d.enterFile(d.files[d.src[v]])
	return to, true
}

func (d *sdec) enterFile(c *sdec) {
	d.outer.ev, d.outer.src = d.ev, d.src
	d.in = c
	d.ev, d.buf, d.src, d.file = c.ev, c.buf, nil, c.file
}

// leave returns to the merged stream. The file keeps the events and the text the decoder added.
func (d *sdec) leave() {
	d.in.ev, d.in.buf = d.ev, d.buf
	d.ev, d.src = d.outer.ev, d.outer.src
	d.in = nil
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
	if d.src != nil {
		return d.files[d.src[v]].buf[e.Off : e.Off+e.Len]
	}
	return d.buf[e.Off : e.Off+e.Len]
}

func (d *sdec) spos(v int32) Pos {
	e := &d.ev[v]
	if d.src != nil {
		return Pos{File: d.src[v], Line: e.Line, Col: e.Col}
	}
	return Pos{File: d.file, Line: e.Line, Col: e.Col}
}

// node is the event at v as a node without its content: what the scalar rules and the warnings read.
// The rules place a value in the file of the decoder, which is the file of the event.
func (d *sdec) node(v int32) yaml.Node {
	e := &d.ev[v]
	if d.src != nil {
		d.file = d.src[v]
	}
	d.quiet = d.mute || e.Flags&flagChecked != 0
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
		fm.place(d.meta, d.spos(v), Set)
		return d.smerged(v), true
	}
	n := d.node(v)
	d.object(&n, fm)
	return 0, false
}

// flagInPlace marks an alias event the decoder added for a value it moved (smerged): the value is
// read as if it were written there. It is a bit of Event.Flags that yamlevent does not use.
const flagInPlace uint8 = 1 << 7

// flagChecked marks the events of a list of the merged stream whose warnings the merge reported
// (stream_merge.go): the decoder reports nothing for them. It is a bit of Event.Flags that yamlevent
// does not use.
const flagChecked uint8 = 1 << 5

// smerged is the map at v with its YAML merge key ("<<") applied, as the old loader applies it
// (libs/dyn/yamlloader loadMapping): the maps the key names are merged in order, a later one over
// an earlier one, and the keys the map writes itself win over all of them. A key keeps the place of
// its first occurrence. A map without the key is returned as it is. A merge value that is not a map
// or a list of maps is left alone: its key is then an unknown key of the map. The merged map is
// added to the events, at the position of v: a scalar is copied, any other value is an alias of the
// value in its place.
func (d *sdec) smerged(v int32) int32 {
	at := int32(-1)
	end := d.ev[v].End
	for k := v + 1; k < end; k = d.after(k + 1) {
		if d.ev[k].Tag == yamlevent.TagMerge && string(d.raw(k)) == "<<" {
			at = k
			break
		}
	}
	if at < 0 {
		return v
	}
	var maps []int32
	switch mv := d.at(at + 1); d.ev[mv].Kind {
	case yamlevent.KindSeqStart:
		for it, e := mv+1, d.ev[mv].End; it < e; it = d.after(it) {
			maps = append(maps, d.at(it))
		}
	case yamlevent.KindMapStart:
		maps = []int32{mv}
	default:
		// a scalar is not a map to merge
	}
	if len(maps) == 0 {
		return v
	}
	out := mergedMap{d: d, index: map[string]int{}}
	for _, m := range maps {
		if d.ev[m].Kind != yamlevent.KindMapStart {
			return v
		}
		out.addAll(d.smerged(m), -1)
	}
	out.addAll(v, at)
	line, col := d.ev[v].Line, d.ev[v].Col
	start := int32(len(d.ev))
	checked := d.ev[v].Flags & flagChecked
	d.ev = append(d.ev, yamlevent.Event{Kind: yamlevent.KindMapStart, Flags: flagExpand | checked, Line: line, Col: col})
	if d.src != nil {
		d.src = append(d.src, d.src[v])
	}
	for _, kv := range out.entries {
		i := int32(len(d.ev))
		key := d.ev[kv[0]]
		key.End = i
		val := d.ev[d.at(kv[1])]
		if val.Kind == yamlevent.KindScalar {
			val.End = i + 1
		} else {
			val = yamlevent.Event{Kind: yamlevent.KindAlias, Flags: flagInPlace | checked, Line: val.Line, Col: val.Col, End: d.at(kv[1])}
		}
		d.ev = append(d.ev, key, val)
		if d.src != nil {
			d.src = append(d.src, d.src[kv[0]], d.src[d.at(kv[1])])
		}
	}
	last := int32(len(d.ev))
	d.ev = append(d.ev, yamlevent.Event{Kind: yamlevent.KindMapEnd, Line: line, Col: col, End: last})
	if d.src != nil {
		d.src = append(d.src, d.src[v])
	}
	d.ev[start].End = last
	return start
}

// mergedMap is a map being built by smerged: the key and value events of its entries, and the place
// of each key in them.
type mergedMap struct {
	d       *sdec
	entries [][2]int32
	index   map[string]int
}

// addAll sets the entries of the map at m, except the one with the key event skip: a key that is
// there gets the new value.
func (o *mergedMap) addAll(m, skip int32) {
	d := o.d
	for k, end := m+1, d.ev[m].End; k < end; k = d.after(k + 1) {
		if k == skip {
			continue
		}
		key := string(d.raw(k))
		if at, ok := o.index[key]; ok {
			o.entries[at][1] = k + 1
			continue
		}
		o.index[key] = len(o.entries)
		o.entries = append(o.entries, [2]int32{k, k + 1})
	}
}

// ssequence is decoder.sequence: the index of the list of a list field, or false.
func (d *sdec) ssequence(v int32, fm *FieldMeta) (int32, bool) {
	v = d.at(v)
	if d.ev[v].Kind == yamlevent.KindSeqStart {
		fm.place(d.meta, d.spos(v), Set)
		return v, true
	}
	n := d.node(v)
	d.sequence(&n, fm)
	return 0, false
}

// sunknown warns about the key at k, which the struct it is in does not have. A key whose value is
// an anchor, or a list or a map of nothing but such values, is a block the file keeps for its
// aliases and is not reported (Go libs/dyn/convert/normalize.go isAnchorContainer).
func (d *sdec) sunknown(k int32) {
	v, ext := d.enter(k + 1)
	anchors := d.anchorContainer(v)
	if ext {
		d.leave()
	}
	if anchors {
		return
	}
	n := d.node(k)
	d.unknown(&n)
}

// anchorContainer reports whether the value at v is named by an anchor, is an alias of one, or is a
// list or a map that is not empty and holds only such values.
func (d *sdec) anchorContainer(v int32) bool {
	e := &d.ev[v]
	if e.Flags&yamlevent.FlagAnchor != 0 || e.Kind == yamlevent.KindAlias {
		return true
	}
	n := 0
	switch e.Kind {
	case yamlevent.KindSeqStart:
		for it := v + 1; it < e.End; it = d.after(it) {
			if !d.anchorContainer(it) {
				return false
			}
			n++
		}
	case yamlevent.KindMapStart:
		for k := v + 1; k < e.End; k = d.after(k + 1) {
			if !d.anchorContainer(k + 1) {
				return false
			}
			n++
		}
	default:
		// a scalar without an anchor is not such a block
	}
	return n > 0
}

func (d *sdec) sduplicate(k int32, fm *FieldMeta) {
	if fm.Pres() != Absent {
		n := d.node(k)
		d.duplicate(&n, fm)
	}
}

func (d *sdec) sisNull(v int32) bool {
	e := &d.ev[d.at(v)]
	return e.Kind == yamlevent.KindScalar && e.Tag == yamlevent.TagNull
}

// sanyField decodes a field of type any and records it as set. A null is recorded and gives no value.
func (d *sdec) sanyField(v int32, fm *FieldMeta) (any, bool) {
	v = d.at(v)
	if d.sisNull(v) {
		n := d.node(v)
		d.null(&n, fm, "value", false)
		return nil, false
	}
	fm.place(d.meta, d.spos(v), Set)
	if d.inVariables() {
		d.placesAny = true
		defer func() { d.placesAny = false }()
	}
	return d.sanyValue(v), true
}

// inVariables reports whether the decoder is in the variables of the root or of a target, whose
// values a reference copies into the fields of the resources.
func (d *sdec) inVariables() bool {
	return len(d.path) > 0 && d.path[0].text() == "variables" || len(d.path) > 2 && d.path[2].text() == "variables"
}

// sanyValue is decoder.anyValue.
func (d *sdec) sanyValue(v int32) any {
	if to, ext := d.enter(v); ext {
		out := d.sanyValue(to)
		d.leave()
		return out
	}
	v = d.at(v)
	e := &d.ev[v]
	switch e.Kind {
	case yamlevent.KindMapStart:
		v = d.smerged(v)
		e = &d.ev[v]
		out := make(map[string]any, d.entries(v))
		var places map[string]anyPlace
		if d.placesAny && d.entries(v) > 0 {
			places = make(map[string]anyPlace, d.entries(v))
		}
		for k := v + 1; k < e.End; k = d.after(k + 1) {
			out[string(d.raw(k))] = d.sanyValue(k + 1)
			if places != nil {
				places[string(d.raw(k))] = anyPlace{key: d.spos(k), val: d.spos(d.at(k + 1))}
			}
		}
		if places != nil {
			d.meta.placeAny(out, places)
		}
		return out
	case yamlevent.KindSeqStart:
		out := make([]any, 0, d.count(v))
		var places []Pos
		for it := v + 1; it < e.End; it = d.after(it) {
			out = append(out, d.sanyValue(it))
			if d.placesAny {
				places = append(places, d.spos(d.at(it)))
			}
		}
		if len(places) > 0 {
			d.meta.placeAny(out, places)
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

// refKey is a resource of a target whose key holds a reference.
type refKey struct {
	target, group, key string
	pos                Pos
}

// noteRefKey records the key name of the map the check is at when the map is a resource group of a
// target and the key holds a reference. vv is the value of the key.
func (d *sdec) noteRefKey(name []byte, vv int32) {
	if !d.deferred || len(d.path) != 4 || !bytes.Contains(name, []byte("${")) || len(rt.RefMatches(string(name))) == 0 {
		return
	}
	d.refKeys = append(d.refKeys, refKey{target: d.path[1].text(), group: d.path[3].text(), key: string(name), pos: d.spos(vv)})
}

// shorthand applies the input rule of a target variable to the entry at v and returns the value to
// decode: v itself, or a one-entry mapping around it that is added to the events.
func (d *sdec) shorthand(v int32) int32 {
	if e := &d.ev[v]; e.Kind == yamlevent.KindAlias && e.Flags&flagInPlace != 0 {
		v = e.End
	}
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
	checked := d.ev[v].Flags & flagChecked
	m := int32(len(d.ev))
	var off uint32
	if d.src != nil {
		c := d.files[d.src[v]]
		off = uint32(len(c.buf))
		c.buf = append(c.buf, key...)
		d.src = append(d.src, c.file, c.file, c.file, c.file)
	} else {
		off = uint32(len(d.buf))
		d.buf = append(d.buf, key...)
	}
	d.ev = append(d.ev,
		yamlevent.Event{Kind: yamlevent.KindMapStart, Flags: flagExpand | checked, Line: line, Col: col, End: m + 3},
		yamlevent.Event{Kind: yamlevent.KindKey, Flags: checked, Line: line, Col: col, Off: off, Len: uint32(len(key)), End: m + 1},
		yamlevent.Event{Kind: yamlevent.KindAlias, Flags: checked, Line: line, Col: col, End: d.at(v)},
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

// evIsPresent is a value that is present and not null (a null is absent).
func evIsPresent(n evNode) bool {
	return n.v >= 0 && (n.wrap != "" || !n.d.sisNull(n.v))
}

func (n evNode) kind() yamlevent.Kind {
	if n.wrap != "" {
		return yamlevent.KindMapStart
	}
	return n.d.ev[n.v].Kind
}

func evIsScalar(n evNode) bool {
	return evIsPresent(n) && n.kind() == yamlevent.KindScalar
}

func evIsList(n evNode) bool {
	return evIsPresent(n) && n.kind() == yamlevent.KindSeqStart
}

func evIsMap(n evNode) bool {
	return evIsPresent(n) && n.kind() == yamlevent.KindMapStart
}

// evKeysAmong is whether a mapping's keys, sorted, are one of the shapes.
func evKeysAmong(n evNode, shapes [][]string) bool {
	keys := []string{n.wrap}
	if n.wrap == "" {
		keys = keys[:0]
		d := n.d
		// the keys are those of the map with its merge key applied, as the old loader reads it
		v := d.smerged(n.v)
		for k, end := v+1, d.ev[v].End; k < end; k = d.after(k + 1) {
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
	d := &sdec{meta: meta, file: int32(len(meta.Files) - 1), ev: s.Events, buf: s.Buf}
	cfg := &config.Root{}
	m := &RootMeta{}
	if len(d.ev) == 0 || d.ev[0].Kind != yamlevent.KindMapStart {
		return cfg, m, &d.decoder
	}
	d.sreflRoot(0, cfg, m)
	return cfg, m, &d.decoder
}

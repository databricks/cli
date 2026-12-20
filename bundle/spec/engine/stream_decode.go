package engine

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/spec/streammerge"
	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// The stream load decodes a file from its event stream (bundle/spec/streammerge) instead of a node
// tree: the generated sdecode functions (gen_sdecode.go) walk the flat array of events by index, so a
// file costs its events and the values it decodes, and no node. An alias is the index of the value it
// names, so it is read in place. The scalar rules are the node decoder's own: a scalar event is handed
// to them as a node on the stack.

// sdec decodes one stream. It is a decoder, so the path, the diagnostics and the meta are shared with
// the node decoder it falls back to.
type sdec struct {
	decoder
	ev  []streammerge.Event
	buf []byte
}

var streamTags = [...]string{
	streammerge.TagStr:       "!!str",
	streammerge.TagNull:      "!!null",
	streammerge.TagBool:      "!!bool",
	streammerge.TagInt:       "!!int",
	streammerge.TagFloat:     "!!float",
	streammerge.TagTimestamp: "!!timestamp",
	streammerge.TagMerge:     "!!merge",
}

// at follows an alias to the value it names.
func (d *sdec) at(v int32) int32 {
	if d.ev[v].Kind == streammerge.KindAlias {
		return d.ev[v].End
	}
	return v
}

// after is the index of the event that follows the value at v.
func (d *sdec) after(v int32) int32 {
	if k := d.ev[v].Kind; k == streammerge.KindMapStart || k == streammerge.KindSeqStart {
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
	case streammerge.KindMapStart:
		n.Kind, n.Tag = yaml.MappingNode, "!!map"
	case streammerge.KindSeqStart:
		n.Kind, n.Tag = yaml.SequenceNode, "!!seq"
	default:
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, streamTags[e.Tag], string(d.raw(v))
	}
	return n
}

// tree is the value at v as a node tree: for the few values a rule rewrites as nodes.
func (d *sdec) tree(v int32) *yaml.Node {
	if e := &d.ev[v]; e.Kind == streammerge.KindAlias {
		// an alias stays one, with its own position, as the library gives it
		return &yaml.Node{Kind: yaml.AliasNode, Line: int(e.Line), Column: int(e.Col), Alias: d.tree(e.End)}
	}
	n := d.node(v)
	if e := &d.ev[v]; e.Kind == streammerge.KindMapStart || e.Kind == streammerge.KindSeqStart {
		for c := v + 1; c < e.End; c = d.after(c) {
			if d.ev[c].Kind == streammerge.KindKey {
				k := d.node(c)
				n.Content = append(n.Content, &k)
				continue
			}
			n.Content = append(n.Content, d.tree(c))
		}
	}
	return &n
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
	if d.ev[v].Kind == streammerge.KindMapStart {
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
	if d.ev[v].Kind == streammerge.KindSeqStart {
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
	return e.Kind == streammerge.KindScalar && e.Tag == streammerge.TagNull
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
	case streammerge.KindMapStart:
		out := make(map[string]any, d.entries(v))
		for k := v + 1; k < e.End; k = d.after(k + 1) {
			out[string(d.raw(k))] = d.sanyValue(k + 1)
		}
		return out
	case streammerge.KindSeqStart:
		out := make([]any, 0, d.count(v))
		for it := v + 1; it < e.End; it = d.after(it) {
			out = append(out, d.sanyValue(it))
		}
		return out
	default:
		// a scalar
	}
	if e.Tag == streammerge.TagStr || e.Tag == streammerge.TagTimestamp || e.Tag == streammerge.TagMerge {
		s := string(d.raw(v))
		if strings.Contains(s, "${") {
			d.meta.RefSeen = true
		}
		return s
	}
	n := d.node(v)
	return d.anyValue(&n)
}

// streamFile is a file read for the stream load: its stream, or its node tree when the tokenizer does
// not take the file (the node decoder then reads it, and reports what is wrong with it).
type streamFile struct {
	s   *streammerge.Stream
	doc *yaml.Node
	err error
}

func readStream(path string) streamFile {
	data, err := os.ReadFile(path)
	if err != nil {
		return streamFile{err: err}
	}
	if s, _, err := streammerge.Tokenize(path, data); err == nil {
		return streamFile{s: s}
	}
	doc, err := parseFile(path)
	return streamFile{doc: doc, err: err}
}

// decodeStream is decodeDoc for a file read by readStream.
func decodeStream(meta *Meta, path string, f streamFile) (*config.Root, *RootMeta, *decoder) {
	if f.s == nil {
		return decodeDoc(meta, path, f.doc)
	}
	meta.Files = append(meta.Files, path)
	d := &sdec{meta: meta, file: int32(len(meta.Files) - 1), ev: f.s.Events, buf: f.s.Buf}
	cfg := &config.Root{}
	m := &RootMeta{}
	if len(d.ev) == 0 || d.ev[0].Kind != streammerge.KindMapStart {
		return cfg, m, &d.decoder
	}
	if ReflDecode {
		d.sreflRoot(0, cfg, m)
		return cfg, m, &d.decoder
	}
	d.sdecodeRoot(0, cfg, m)
	return cfg, m, &d.decoder
}

// StreamLoad makes LoadAt decode the files from event streams (loadStreams). It is an experiment
// switch, like NodeLoad.
var StreamLoad bool

// loadStreams is loadFiles with every file read as an event stream and decoded by the stream
// decoder; the typed merge is the same.
func loadStreams(bundleRoot string) (*config.Root, *Meta, diag.Diagnostics, includeList, error) {
	meta := &Meta{Files: []string{""}, Refs: []string{""}}
	var diags diag.Diagnostics

	rootPath, err := findRoot(bundleRoot)
	if err != nil {
		return nil, nil, diags, includeList{}, err
	}
	rootFile := readStream(rootPath)
	if rootFile.err != nil {
		return nil, nil, diags, includeList{}, rootFile.err
	}
	rootCfg, rootMeta, d := decodeStream(meta, rootPath, rootFile)
	diags = append(diags, d.diags...)

	acc := &config.Root{}
	accMeta := &RootMeta{}
	meta.Root = accMeta
	mergeRoot(acc, accMeta, rootCfg, rootMeta)

	files := includeFiles(bundleRoot, rootCfg.Include)
	read := make([]streamFile, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Go(func() {
			read[i] = readStream(f)
		})
	}
	wg.Wait()
	for i, f := range files {
		if read[i].err != nil {
			return nil, nil, diags, includeList{}, read[i].err
		}
		cfg, m, d := decodeStream(meta, f, read[i])
		diags = append(diags, d.diags...)
		mergeRoot(acc, accMeta, cfg, m)
	}
	var inc includeList
	inc.root = len(rootCfg.Include)
	for _, f := range files {
		rel, err := filepath.Rel(bundleRoot, f)
		if err != nil {
			return nil, nil, diags, includeList{}, err
		}
		inc.files = append(inc.files, rel)
	}
	return acc, meta, diags, inc, nil
}

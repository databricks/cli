// Package core holds what every decoder in decodebench shares: the side
// channel (Entry), diagnostics and the scalar conversion rules. Sharing them
// keeps the approaches comparable: they differ only in how they find fields
// and write values, not in what a YAML scalar means.
package core

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Flags record presence that the Go zero value cannot express.
type Flags uint8

const (
	// FlagNull: the value was written as null (or left empty: "key:").
	FlagNull Flags = 1 << iota
	// FlagZero: a scalar written as its zero value (false, 0, 0.0, "").
	FlagZero
	// FlagEmpty: an empty mapping or sequence ({} or []).
	FlagEmpty
	// FlagRef: a field that cannot hold a string was written as a
	// ${...} reference; Ref has the text and the typed field stays zero.
	FlagRef
)

// Entry is one decoded field, sequence element or map entry. Entries form a
// tree through Parent and are stored in document order in one flat slice,
// which is the only source of truth: lookup and iteration both derive from it.
type Entry struct {
	Parent int32  // index of the parent entry; -1 for top-level keys
	Index  int32  // sequence index, or -1 when Key is set
	Key    string // JSON field name or map key
	Line   int32
	Col    int32
	Flags  Flags
	Ref    string
}

type Severity uint8

const (
	Warning Severity = iota + 1
	Error
)

type Diag struct {
	Sev   Severity
	Line  int32
	Col   int32
	Entry int32 // entry that gives the path context; -1 for the root
	Msg   string
}

// Res is the outcome of decoding one value.
type Res uint8

const (
	// Skip: nothing to write (null, reference or error; flags/diags recorded).
	Skip Res = iota
	// Set: write the value / descend into the container.
	Set
	// SetZero: write the value; it is the zero value (ForceSendFields).
	SetZero
)

// MaxAliasDerefs bounds alias expansion, which also stops alias cycles.
const MaxAliasDerefs = 10000

// State accumulates the side channel and diagnostics of one decode.
type State struct {
	File    string
	Entries []Entry
	Diags   []Diag

	aliases int
	// discard keeps only the latest entry (benchmark-only: measures decoding
	// without the side channel; flags and diagnostics paths are meaningless).
	discard bool
}

func NewState(file string) *State {
	return &State{File: file}
}

// NewStateDiscard returns a State that does not keep the side channel.
func NewStateDiscard(file string) *State {
	return &State{File: file, discard: true, Entries: make([]Entry, 0, 1)}
}

// NewStateSized pre-sizes the entry slice to the number of nodes in doc, an
// upper bound for the entries a decode records (one per value node). Every
// decoder uses it: growing the slice by appending dominated decode time on
// large inputs (copying plus GC scanning of the pointerful entries).
func NewStateSized(file string, doc *yaml.Node) *State {
	return &State{File: file, Entries: make([]Entry, 0, countNodes(doc))}
}

func countNodes(n *yaml.Node) int {
	if n == nil {
		return 0
	}
	c := 1
	for _, ch := range n.Content {
		c += countNodes(ch)
	}
	return c
}

// Result is what a decode returns besides the struct.
type Result struct {
	File    string
	Entries []Entry
	Diags   []Diag
}

func (st *State) Result() *Result {
	return &Result{File: st.File, Entries: st.Entries, Diags: st.Diags}
}

// Root returns the top-level node of a document, or nil for an empty one.
func Root(doc *yaml.Node) *yaml.Node {
	if doc == nil {
		return nil
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil
		}
		return doc.Content[0]
	}
	return doc
}

// Push records an entry for a value node and returns its index.
func (st *State) Push(parent int32, key string, index int32, n *yaml.Node) int32 {
	if st.discard {
		st.Entries = st.Entries[:0]
	}
	st.Entries = append(st.Entries, Entry{
		Parent: parent,
		Index:  index,
		Key:    key,
		Line:   int32(n.Line),
		Col:    int32(n.Column),
	})
	return int32(len(st.Entries) - 1)
}

func (st *State) diag(sev Severity, n *yaml.Node, e int32, msg string) {
	st.Diags = append(st.Diags, Diag{Sev: sev, Line: int32(n.Line), Col: int32(n.Column), Entry: e, Msg: msg})
}

func (st *State) Errorf(n *yaml.Node, e int32, format string, args ...any) {
	st.diag(Error, n, e, fmt.Sprintf(format, args...))
}

func (st *State) Warnf(n *yaml.Node, e int32, format string, args ...any) {
	st.diag(Warning, n, e, fmt.Sprintf(format, args...))
}

// Deref follows aliases. It returns nil (with an error recorded) once the
// expansion budget is exhausted.
func (st *State) Deref(n *yaml.Node, e int32) *yaml.Node {
	orig := n
	for n.Kind == yaml.AliasNode {
		st.aliases++
		if st.aliases > MaxAliasDerefs || n.Alias == nil {
			st.Errorf(orig, e, "alias expansion limit exceeded")
			return nil
		}
		n = n.Alias
	}
	return n
}

// KindName names a node kind in "expected X, found Y" messages.
func KindName(n *yaml.Node) string {
	switch n.Kind {
	case yaml.MappingNode:
		return "map"
	case yaml.SequenceNode:
		return "sequence"
	case yaml.ScalarNode:
		switch tag(n) {
		case "!!str":
			return "string"
		case "!!int":
			return "int"
		case "!!float":
			return "float"
		case "!!bool":
			return "bool"
		case "!!null":
			return "null"
		}
		return "scalar"
	}
	return "node"
}

func tag(n *yaml.Node) string {
	if n.Tag != "" {
		return n.Tag
	}
	return n.ShortTag()
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && tag(n) == "!!null"
}

// isRef reports whether a scalar is a string containing a ${...} reference.
func isRef(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && tag(n) == "!!str" && strings.Contains(n.Value, "${")
}

// begin handles null, references and wrong kinds common to all non-string
// values. It returns n (dereferenced) and whether the caller should proceed.
func (st *State) begin(n *yaml.Node, e int32) (*yaml.Node, bool) {
	n = st.Deref(n, e)
	if n == nil {
		return nil, false
	}
	if isNull(n) {
		st.Entries[e].Flags |= FlagNull
		return nil, false
	}
	if isRef(n) {
		st.Entries[e].Flags |= FlagRef
		st.Entries[e].Ref = n.Value
		return nil, false
	}
	return n, true
}

func (st *State) wrongKind(n *yaml.Node, e int32, want string) {
	st.Errorf(n, e, "expected %s, found %s", want, KindName(n))
}

// String decodes a string field. A reference is a valid string, so it is
// stored as is. Non-string scalars keep their literal text.
func (st *State) String(n *yaml.Node, e int32) (string, Res) {
	n = st.Deref(n, e)
	if n == nil {
		return "", Skip
	}
	if n.Kind != yaml.ScalarNode {
		st.wrongKind(n, e, "string")
		return "", Skip
	}
	if isNull(n) {
		st.Entries[e].Flags |= FlagNull
		return "", Skip
	}
	if n.Value == "" {
		st.Entries[e].Flags |= FlagZero
		return "", SetZero
	}
	return n.Value, Set
}

func (st *State) Bool(n *yaml.Node, e int32) (bool, Res) {
	n, ok := st.begin(n, e)
	if !ok {
		return false, Skip
	}
	if n.Kind == yaml.ScalarNode && tag(n) == "!!bool" {
		switch strings.ToLower(n.Value) {
		case "true":
			return true, Set
		case "false":
			st.Entries[e].Flags |= FlagZero
			return false, SetZero
		}
	}
	st.wrongKind(n, e, "bool")
	return false, Skip
}

// Int decodes into a signed integer of the given bit size.
func (st *State) Int(n *yaml.Node, e int32, bits int) (int64, Res) {
	n, ok := st.begin(n, e)
	if !ok {
		return 0, Skip
	}
	if n.Kind != yaml.ScalarNode {
		st.wrongKind(n, e, "int")
		return 0, Skip
	}
	var v int64
	switch tag(n) {
	case "!!int":
		i, err := strconv.ParseInt(n.Value, 0, bits)
		if err != nil {
			st.Errorf(n, e, "cannot represent %s as int%d", n.Value, bits)
			return 0, Skip
		}
		v = i
	case "!!float":
		f, err := parseFloat(n.Value)
		lim := math.Ldexp(1, bits-1)
		if err != nil || f != math.Trunc(f) || f < -lim || f >= lim {
			st.Errorf(n, e, "cannot represent %s as int%d without loss", n.Value, bits)
			return 0, Skip
		}
		v = int64(f)
	default:
		st.wrongKind(n, e, "int")
		return 0, Skip
	}
	if v == 0 {
		st.Entries[e].Flags |= FlagZero
		return 0, SetZero
	}
	return v, Set
}

func (st *State) Float(n *yaml.Node, e int32) (float64, Res) {
	n, ok := st.begin(n, e)
	if !ok {
		return 0, Skip
	}
	if n.Kind != yaml.ScalarNode {
		st.wrongKind(n, e, "float")
		return 0, Skip
	}
	var v float64
	switch tag(n) {
	case "!!float":
		f, err := parseFloat(n.Value)
		if err != nil {
			st.Errorf(n, e, "cannot parse %s as float", n.Value)
			return 0, Skip
		}
		v = f
	case "!!int":
		i, err := strconv.ParseInt(n.Value, 0, 64)
		if err != nil {
			st.Errorf(n, e, "cannot represent %s as float64 without loss", n.Value)
			return 0, Skip
		}
		v = float64(i)
		if i > 1<<53 || i < -(1<<53) {
			st.Warnf(n, e, "%s loses precision as float64", n.Value)
		}
	default:
		st.wrongKind(n, e, "float")
		return 0, Skip
	}
	if v == 0 {
		st.Entries[e].Flags |= FlagZero
		return 0, SetZero
	}
	return v, Set
}

func parseFloat(s string) (float64, error) {
	switch s {
	case ".inf", ".Inf", ".INF", "+.inf", "+.Inf", "+.INF":
		return math.Inf(1), nil
	case "-.inf", "-.Inf", "-.INF":
		return math.Inf(-1), nil
	case ".nan", ".NaN", ".NAN":
		return math.NaN(), nil
	}
	return strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
}

// Struct checks that n can be decoded into a struct. On success it returns
// the mapping node to iterate.
func (st *State) Struct(n *yaml.Node, e int32) (*yaml.Node, bool) {
	return st.container(n, e, yaml.MappingNode, "map")
}

func (st *State) Seq(n *yaml.Node, e int32) (*yaml.Node, bool) {
	return st.container(n, e, yaml.SequenceNode, "sequence")
}

func (st *State) Map(n *yaml.Node, e int32) (*yaml.Node, bool) {
	return st.container(n, e, yaml.MappingNode, "map")
}

func (st *State) container(n *yaml.Node, e int32, kind yaml.Kind, want string) (*yaml.Node, bool) {
	n, ok := st.begin(n, e)
	if !ok {
		return nil, false
	}
	if n.Kind != kind {
		st.wrongKind(n, e, want)
		return nil, false
	}
	if len(n.Content) == 0 {
		st.Entries[e].Flags |= FlagEmpty
	}
	return n, true
}

// Key validates the key at m.Content[i] (i even). It returns the key and false
// when the pair must be skipped (non-scalar or duplicate key); dups is the
// scratch set for large mappings, created lazily by the caller via *dups.
func (st *State) Key(m *yaml.Node, i int, e int32, dups *map[string]struct{}) (string, bool) {
	k := m.Content[i]
	if k.Kind == yaml.AliasNode {
		k = st.Deref(k, e)
		if k == nil {
			return "", false
		}
	}
	if k.Kind != yaml.ScalarNode {
		st.Errorf(k, e, "expected string key, found %s", KindName(k))
		return "", false
	}
	name := k.Value
	if isDup(m, i, name, dups) {
		st.Warnf(k, e, "duplicate key: %s", name)
		return "", false
	}
	return name, true
}

const dupLinearLimit = 32

func isDup(m *yaml.Node, i int, name string, dups *map[string]struct{}) bool {
	pairs := len(m.Content) / 2
	if pairs <= dupLinearLimit {
		for j := 0; j < i; j += 2 {
			k := m.Content[j]
			for k.Kind == yaml.AliasNode && k.Alias != nil {
				k = k.Alias
			}
			if k.Kind == yaml.ScalarNode && k.Value == name {
				return true
			}
		}
		return false
	}
	if *dups == nil {
		*dups = make(map[string]struct{}, pairs)
	}
	if _, ok := (*dups)[name]; ok {
		return true
	}
	(*dups)[name] = struct{}{}
	return false
}

// WrittenZero reports whether entry e was written as a value that
// libs/dyn/convert treats as zero (dyn.Value.IsZero): null, a zero scalar, or
// an empty mapping or sequence. Such fields go to ForceSendFields. References
// do not.
func (st *State) WrittenZero(e int32) bool {
	return st.Entries[e].Flags&(FlagNull|FlagZero|FlagEmpty) != 0
}

// UnknownField reports a key that the target struct does not have.
func (st *State) UnknownField(m *yaml.Node, i int, e int32, name string) {
	st.Warnf(m.Content[i], e, "unknown field: %s", name)
}

// Any decodes an interface{} field generically. Its children get no entries.
func (st *State) Any(n *yaml.Node, e int32) (any, Res) {
	n = st.Deref(n, e)
	if n == nil {
		return nil, Skip
	}
	if isNull(n) {
		st.Entries[e].Flags |= FlagNull
		return nil, Skip
	}
	return st.anyValue(n, e), Set
}

func (st *State) anyValue(n *yaml.Node, e int32) any {
	n = st.Deref(n, e)
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		var dups map[string]struct{}
		for i := 0; i < len(n.Content); i += 2 {
			k, ok := st.Key(n, i, e, &dups)
			if !ok {
				continue
			}
			out[k] = st.anyValue(n.Content[i+1], e)
		}
		return out
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, c := range n.Content {
			out[i] = st.anyValue(c, e)
		}
		return out
	case yaml.ScalarNode:
		switch tag(n) {
		case "!!null":
			return nil
		case "!!bool":
			return strings.ToLower(n.Value) == "true"
		case "!!int":
			if i, err := strconv.ParseInt(n.Value, 0, 64); err == nil {
				return int(i)
			}
			return n.Value
		case "!!float":
			if f, err := parseFloat(n.Value); err == nil {
				return f
			}
			return n.Value
		}
		return n.Value
	}
	return nil
}

// Native decodes an SDK native type (duration, timestamp, field mask) from a
// string through its UnmarshalJSON. A reference is pending like for any
// non-string field.
func (st *State) Native(n *yaml.Node, e int32, u json.Unmarshaler) Res {
	n, ok := st.begin(n, e)
	if !ok {
		return Skip
	}
	if n.Kind != yaml.ScalarNode {
		st.wrongKind(n, e, "string")
		return Skip
	}
	if err := u.UnmarshalJSON([]byte(strconv.Quote(n.Value))); err != nil {
		st.Errorf(n, e, "cannot parse %q: %v", n.Value, err)
		return Skip
	}
	return Set
}

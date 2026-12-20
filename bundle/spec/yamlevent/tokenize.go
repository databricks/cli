package yamlevent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/cli/libs/diag"
	"go.yaml.in/yaml/v4"
)

// Diag is a diagnostic of the tokenizer or the merge, with the position of the input it is about and
// the path of the value (empty when it has none).
type Diag struct {
	Severity diag.Severity
	Summary  string
	Loc      Loc
	Path     string
}

// Read reads one file into a stream, without the check pass of Tokenize: for a reader that checks
// the events itself. A file the lexer does not read is read with go-yaml; err is a file that cannot
// be loaded.
func Read(file string, src []byte) (*Stream, error) {
	s := &Stream{File: file}
	err := lexYAML(src, s)
	if errors.Is(err, errFallback) {
		s.Fallback = true
		err = fallback(file, src, s)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Tokenize reads one file into a stream. Files the lexer does not read fall back to go-yaml. The
// diagnostics are the file's duplicate keys (warnings); err is a file that cannot be loaded, with the
// text the reference interpreter gives ("failed to load <file>: ...").
func Tokenize(file string, src []byte) (*Stream, []Diag, error) {
	s, err := Read(file, src)
	if err != nil {
		return nil, nil, err
	}
	diags, err := s.check()
	if err != nil {
		return nil, diags, err
	}
	return s, diags, nil
}

// fallback reads a file with go-yaml and converts its node tree to events. It reads the first
// document, as the old loader does.
func fallback(file string, src []byte, s *Stream) error {
	var doc yaml.Node
	err := yaml.NewDecoder(bytes.NewReader(src)).Decode(&doc)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to load %s: %w", file, err)
	}
	c := &converter{s: s, file: file, index: map[*yaml.Node]int32{}}
	if len(doc.Content) == 0 {
		return nil
	}
	c.node(doc.Content[0], KindScalar)
	return c.err
}

type converter struct {
	s     *Stream
	file  string
	index map[*yaml.Node]int32
	err   error
}

func (c *converter) fail(n *yaml.Node, format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf("failed to load %s: yaml (%s:%d:%d): %s", c.file, c.file, n.Line, n.Column, fmt.Sprintf(format, args...))
	}
}

func (c *converter) emit(k Kind, n *yaml.Node) int32 {
	c.s.Events = append(c.s.Events, Event{Kind: k, Line: int32(n.Line), Col: int32(n.Column)})
	i := int32(len(c.s.Events) - 1)
	c.s.Events[i].End = i
	if n.Anchor != "" {
		c.s.Events[i].Flags |= FlagAnchor
		c.index[n] = i
	}
	return i
}

// node converts a node; k is KindKey for a mapping key.
func (c *converter) node(n *yaml.Node, k Kind) {
	if c.err != nil {
		return
	}
	switch n.Kind {
	case yaml.MappingNode, yaml.SequenceNode:
		if k == KindKey {
			c.fail(n, "key is not a scalar")
			return
		}
		start, end := KindMapStart, KindMapEnd
		if n.Kind == yaml.SequenceNode {
			start, end = KindSeqStart, KindSeqEnd
		}
		i := c.emit(start, n)
		for j, ch := range n.Content {
			ck := KindScalar
			if n.Kind == yaml.MappingNode && j%2 == 0 {
				ck = KindKey
			}
			c.node(ch, ck)
		}
		c.s.Events = append(c.s.Events, Event{Kind: end, Line: int32(n.Line), Col: int32(n.Column)})
		c.s.Events[i].End = int32(len(c.s.Events) - 1)
	case yaml.AliasNode:
		target, ok := c.index[n.Alias]
		if !ok || c.s.Events[target].End == target && c.s.Events[target].Kind != KindScalar {
			c.fail(n, "cyclic reference to anchor %q", n.Value)
			return
		}
		if k == KindKey {
			c.fail(n, "key is not a scalar")
			return
		}
		i := c.emit(KindAlias, n)
		c.s.Events[i].End = target
	case yaml.ScalarNode:
		tag, ok := tagOf(n.ShortTag())
		if !ok {
			c.fail(n, "unknown tag: %v", n.ShortTag())
			return
		}
		i := c.emit(k, n)
		c.s.Buf = append(c.s.Buf, n.Value...)
		e := &c.s.Events[i]
		e.Tag, e.Off, e.Len = tag, uint32(len(c.s.Buf)-len(n.Value)), uint32(len(n.Value))
	default:
		c.fail(n, "unknown node kind: %v", n.Kind)
	}
}

func tagOf(t string) (Tag, bool) {
	switch t {
	case "!!str":
		return TagStr, true
	case "!!null":
		return TagNull, true
	case "!!bool":
		return TagBool, true
	case "!!int":
		return TagInt, true
	case "!!float":
		return TagFloat, true
	case "!!timestamp":
		return TagTimestamp, true
	case "!!merge":
		return TagMerge, true
	}
	return TagStr, false
}

// frame is an open container of the check pass.
type frame struct {
	ev int32
	// key is the current key of a map; n the number of elements of a sequence so far.
	key int32
	n   int32
	// keys is where the keys of this map start in the pass's key stack.
	keys    int
	special bool
}

// check is one pass over the events of a stream: it reports duplicate keys (last wins, as the old
// loader warns), rejects a second merge key in a map, checks the scalar values and marks the
// containers whose subtree the merge has to expand (an alias, a merge key or a duplicate key). The
// lexer and the fallback share it.
func (s *Stream) check() ([]Diag, error) {
	var diags []Diag
	var stack []frame
	var keys []int32
	for i := int32(0); i < int32(len(s.Events)); i++ {
		e := &s.Events[i]
		if len(stack) > 0 && e.Kind != KindMapEnd && e.Kind != KindSeqEnd && e.Kind != KindKey {
			if top := &stack[len(stack)-1]; s.Events[top.ev].Kind == KindSeqStart {
				top.n++
			}
		}
		switch e.Kind {
		case KindMapStart, KindSeqStart:
			stack = append(stack, frame{ev: i, key: -1, keys: len(keys)})
		case KindKey:
			top := &stack[len(stack)-1]
			top.key = i
			switch e.Tag {
			case TagStr, TagNull:
			case TagMerge:
				top.special = true
			default:
				return diags, s.fail(i, "invalid key tag: !!%s", e.Tag.String())
			}
			keys = append(keys, i)
		case KindAlias:
			stack[len(stack)-1].special = true
		case KindScalar:
			if err := s.checkScalar(i); err != nil {
				return diags, err
			}
		case KindMapEnd, KindSeqEnd:
			top := stack[len(stack)-1]
			if e.Kind == KindMapEnd {
				d, dup, err := s.duplicates(keys[top.keys:], stack)
				if err != nil {
					return diags, err
				}
				diags = append(diags, d...)
				top.special = top.special || dup
			}
			keys = keys[:top.keys]
			stack = stack[:len(stack)-1]
			if top.special {
				s.Events[top.ev].Flags |= FlagSpecial
				if len(stack) > 0 {
					stack[len(stack)-1].special = true
				}
			}
		case KindInvalid:
		}
	}
	return diags, nil
}

func (s *Stream) fail(i int32, format string, args ...any) error {
	e := &s.Events[i]
	return fmt.Errorf("failed to load %s: yaml (%s:%d:%d): %s", s.File, s.File, e.Line, e.Col, fmt.Sprintf(format, args...))
}

// checkScalar fails on a bool, int or float that the interpreter's loader cannot read.
func (s *Stream) checkScalar(i int32) error {
	e := &s.Events[i]
	switch e.Tag {
	case TagBool, TagInt, TagFloat:
		if _, ok := Value(e.Tag, s.Text(i)).(string); ok {
			return s.fail(i, "invalid %s value: %v", e.Tag.String(), s.Text(i))
		}
	case TagStr, TagNull, TagTimestamp, TagMerge:
	}
	return nil
}

// duplicates reports the keys of one map that repeat an earlier key, at the later key (the value of
// the later one is used). A second merge key is an error.
func (s *Stream) duplicates(keys []int32, stack []frame) (diags []Diag, dup bool, err error) {
	merges := 0
	// A large map (the jobs of a bundle) is checked by sorting its keys, which allocates no string per
	// key; a small one by comparing its keys.
	var seen map[int32]int32
	if len(keys) > 16 {
		seen = s.sortedDuplicates(keys)
	}
	for j, k := range keys {
		if s.Events[k].Tag == TagMerge {
			if merges++; merges > 1 {
				e := &s.Events[k]
				return nil, true, fmt.Errorf("duplicate YAML merge key ('<<') is not allowed; to merge multiple maps, use a sequence: '<<: [*anchor1, *anchor2]' (%s:%d:%d)", s.File, e.Line, e.Col)
			}
			continue
		}
		text := s.Bytes(k)
		prev := int32(-1)
		if len(keys) > 16 {
			if p, ok := seen[k]; ok {
				prev = p
			}
		} else {
			for _, q := range keys[:j] {
				if s.Events[q].Tag != TagMerge && bytes.Equal(s.Bytes(q), text) {
					prev = q
					break
				}
			}
		}
		if prev >= 0 {
			p, e := &s.Events[prev], &s.Events[k]
			diags = append(diags, Diag{
				Severity: diag.Warning,
				Summary:  fmt.Sprintf("duplicate key %q (first defined at line %d, column %d); the last value is used", text, p.Line, p.Col),
				Loc:      Loc{File: s.File, Line: int(e.Line), Col: int(e.Col)},
				Path:     s.pathOf(stack, k),
			})
			dup = true
		}
	}
	return diags, dup, nil
}

// sortedDuplicates maps each key of keys that repeats an earlier one to the first one, nil when none
// repeats. Merge keys are not compared.
func (s *Stream) sortedDuplicates(keys []int32) map[int32]int32 {
	sorted := slices.Clone(keys)
	slices.SortFunc(sorted, func(a, b int32) int {
		if c := bytes.Compare(s.Bytes(a), s.Bytes(b)); c != 0 {
			return c
		}
		return int(a - b)
	})
	var out map[int32]int32
	for i := 1; i < len(sorted); i++ {
		a, b := sorted[i-1], sorted[i]
		if s.Events[b].Tag == TagMerge || !bytes.Equal(s.Bytes(a), s.Bytes(b)) {
			continue
		}
		if out == nil {
			out = map[int32]int32{}
		}
		first := a
		if p, ok := out[a]; ok {
			first = p
		}
		out[b] = first
	}
	return out
}

// pathOf is the path of key k of the innermost open map, from the open containers. The mappings a
// merge key names are part of the mapping that merges them, so "<<" is not a step. An empty key on
// the way gives no path.
func (s *Stream) pathOf(stack []frame, k int32) string {
	var sb strings.Builder
	merged := false
	for _, f := range stack {
		switch {
		case s.Events[f.ev].Kind == KindMapStart:
			key := f.key
			if f.ev == stack[len(stack)-1].ev {
				key = k
			}
			if s.Events[key].Tag == TagMerge {
				merged = true
				continue
			}
			if s.Events[key].Len == 0 {
				return ""
			}
			if sb.Len() > 0 {
				sb.WriteByte('.')
			}
			sb.Write(s.Bytes(key))
		case merged:
			// the index in a merge key's list of maps
			merged = false
		default:
			sb.WriteString("[" + strconv.Itoa(int(f.n-1)) + "]")
		}
		if s.Events[f.ev].Kind == KindMapStart {
			merged = false
		}
	}
	return sb.String()
}

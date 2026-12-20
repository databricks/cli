// Package yamlevent tokenizes a YAML or JSON file into a flat array of fixed-size event records: a
// positioned event stream, the YAML events of the file without a tree. A container event holds the
// index of its closing event, so the span of a value is two indices and skipping it is O(1); an alias
// holds the index of the value its anchor names (the anchor's id is that index), so expanding it is a
// jump back to a span. A scalar's text is a span of the stream's buffer: the source bytes, or text
// decoded after them.
//
// The lexer reads the YAML subset bundles use; any input outside it is read with go-yaml
// (go.yaml.in/yaml/v4, which exports no event or token API) and its node tree converted to the same
// events, so a stream is the same whichever path read it. TestLexerMatchesLibrary checks that on every
// YAML and JSON file of the acceptance tests.
package yamlevent

import (
	"strconv"
	"strings"
)

// Kind is the kind of an event.
type Kind uint8

const (
	KindInvalid Kind = iota
	// KindScalar is a scalar value; KindKey is a scalar that is a map key (the event before a value).
	KindScalar
	KindKey
	KindMapStart
	KindMapEnd
	KindSeqStart
	KindSeqEnd
	// KindAlias is a reference to the anchored value at index End of the same stream.
	KindAlias
)

func (t Tag) String() string {
	return [...]string{"str", "null", "bool", "int", "float", "timestamp", "merge"}[t]
}

func (k Kind) String() string {
	return [...]string{"invalid", "scalar", "key", "map", "endmap", "seq", "endseq", "alias"}[k]
}

// Tag is the resolved YAML tag of a scalar (go-yaml's resolution of a plain scalar, !!str for any
// other style).
type Tag uint8

const (
	TagStr Tag = iota
	TagNull
	TagBool
	TagInt
	TagFloat
	TagTimestamp
	// TagMerge is the merge key <<.
	TagMerge
)

// Flags of an event.
const (
	// FlagSpecial on a container: its subtree holds an alias, a merge key or a duplicate key, so it
	// cannot be copied event by event; the merge expands it.
	FlagSpecial uint8 = 1 << iota
	// FlagAnchor: the value is named by an anchor.
	FlagAnchor
)

// Event is one record of a stream: 24 bytes, no pointers. A scalar's text is Buf[Off:Off+Len] of its
// stream (the source bytes, or decoded text appended after them for a scalar with escapes or folding).
type Event struct {
	Kind  Kind
	Tag   Tag
	Flags uint8
	_     uint8
	// Line and Col are 1-based, Col in characters, as go-yaml reports them.
	Line, Col int32
	Off, Len  uint32
	// End is the index of the closing event of a container (the event itself for a scalar), or the
	// index of the anchored value for an alias.
	End int32
}

// Stream is the tokenized form of one file. Events[0] is the root value; a file with no document
// has no events.
type Stream struct {
	File   string
	Buf    []byte
	Events []Event
	// Fallback is set when the file was outside the lexer's YAML subset and was read with go-yaml.
	Fallback bool
}

// Text is the text of a scalar or key event.
func (s *Stream) Text(i int32) string {
	e := &s.Events[i]
	return string(s.Buf[e.Off : e.Off+e.Len])
}

// Bytes is the text of a scalar or key event, without a copy.
func (s *Stream) Bytes(i int32) []byte {
	e := &s.Events[i]
	return s.Buf[e.Off : e.Off+e.Len]
}

// Loc is a source position.
type Loc struct {
	File      string
	Line, Col int
}

func (l Loc) String() string {
	return l.File + ":" + strconv.Itoa(l.Line) + ":" + strconv.Itoa(l.Col)
}

// Next is the index after the value at index i: past the closing event of a container; an alias is
// one event.
func (s *Stream) Next(i int32) int32 {
	e := &s.Events[i]
	if e.Kind == KindAlias {
		return i + 1
	}
	return e.End + 1
}

// Value converts a scalar to its Go value as the reference interpreter does (interp/load.go): string,
// bool, int64, float64, or nil for a null.
func Value(tag Tag, text string) any {
	switch tag {
	case TagNull:
		return nil
	case TagBool:
		return strings.ToLower(text) == "true"
	case TagInt:
		if i, err := strconv.ParseInt(strings.TrimLeft(text, "0"), 10, 64); err == nil {
			return i
		}
		if i, err := strconv.ParseInt(text, 0, 64); err == nil {
			return i
		}
		return text
	case TagFloat:
		if f, ok := yamlFloat(text); ok {
			return f
		}
		return text
	case TagStr, TagTimestamp, TagMerge:
	}
	return text
}

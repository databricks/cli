// Package streammerge merges the files of a bundle (the root file, its includes, and the selected
// target) on event streams instead of trees. It is a prototype: it stops at one merged event stream,
// with a source position on every event, that a decoder would consume once. It does no decoding into
// structs, runs no rules and resolves no variables.
//
// Each file is tokenized into a flat array of fixed-size event records (Stream). A container event
// holds the index of its closing event, so the value of a map key is a span of indices and moving
// past it is O(1). The merge keeps one cursor per input; at a map it builds, per input, a small index
// of key to value span (the only buffering: spans, not copied subtrees), emits the keys in the order
// the tree merge would produce, and recurses with the cursors at the spans. A subtree that only one
// input writes is copied as it is.
package streammerge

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

func (s *Stream) bytes(i int32) []byte {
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

// Value converts a scalar to its Go value as the reference interpreter does (interp/load.go): string,
// bool, int64, float64, or nil for a null.
func scalarValue(tag Tag, text string) any {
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

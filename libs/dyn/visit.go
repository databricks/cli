package dyn

import (
	"errors"
	"fmt"
	"slices"
)

// This error is returned if the path indicates that a map or sequence is expected, but the value is nil.
type cannotTraverseNilError struct {
	p Path
}

func (e cannotTraverseNilError) Error() string {
	component := e.p[len(e.p)-1]
	switch {
	case component.isKey():
		return fmt.Sprintf("expected a map to index %q, found nil", e.p)
	case component.isIndex():
		return fmt.Sprintf("expected a sequence to index %q, found nil", e.p)
	default:
		panic("invalid component")
	}
}

func IsCannotTraverseNilError(err error) bool {
	_, ok := errors.AsType[cannotTraverseNilError](err)
	return ok
}

// noSuchKeyError keeps the map that lacked the key rather than precomputed
// suggestions: most misses are expected and the error is discarded, so the
// suggestions are computed only when asked for.
type noSuchKeyError struct {
	p Path
	m Mapping
}

// suggestions returns the keys of e.m close to the failed key, the last component of e.p.
func (e noSuchKeyError) suggestions() []string {
	return suggestKeys(e.m, e.p[len(e.p)-1].Key())
}

func (e noSuchKeyError) Error() string {
	return fmt.Sprintf("key not found at %q%s", e.p, didYouMean(e.suggestions()))
}

func IsNoSuchKeyError(err error) bool {
	_, ok := errors.AsType[noSuchKeyError](err)
	return ok
}

// SuggestedReferences returns drop-in replacement references for a noSuchKeyError
// (nil otherwise), rebuilt by swapping the failed segment of reference for each
// suggestion (e.g. "var.hst" -> ["var.host"]).
func SuggestedReferences(err error, reference string) []string {
	e, ok := errors.AsType[noSuchKeyError](err)
	if !ok {
		return nil
	}
	suggestions := e.suggestions()
	if len(suggestions) == 0 {
		return nil
	}
	// Last component of e.p is the failed key (same in original and rewritten space).
	failedKey := e.p[len(e.p)-1].Key()
	refs := make([]string, len(suggestions))
	for i, s := range suggestions {
		refs[i] = replaceKey(reference, failedKey, s)
	}
	return refs
}

type indexOutOfBoundsError struct {
	p Path
}

func (e indexOutOfBoundsError) Error() string {
	return fmt.Sprintf("index out of bounds at %q", e.p)
}

func IsIndexOutOfBoundsError(err error) bool {
	_, ok := errors.AsType[indexOutOfBoundsError](err)
	return ok
}

type expectedMapToIndexError struct {
	p Path
	v Value
}

func (e expectedMapToIndexError) Error() string {
	return fmt.Sprintf("expected a map to index %q, found %s", e.p, e.v.Kind())
}

type expectedSequenceToIndexError struct {
	p Path
	v Value
}

func (e expectedSequenceToIndexError) Error() string {
	return fmt.Sprintf("expected a sequence to index %q, found %s", e.p, e.v.Kind())
}

type visitOptions struct {
	// The function to apply to the value once found.
	//
	// If this function returns the same value as it receives as argument,
	// the original visit function call returns the original value unmodified.
	//
	// If this function returns a new value, the original visit function call
	// returns a value with all the intermediate values updated.
	//
	// If this function returns an error, the original visit function call
	// returns this error and the value is left unmodified.
	fn func(Path, Value) (Value, error)
}

func visit(v Value, prefix Path, suffix Pattern, opts visitOptions) (Value, error) {
	if len(suffix) == 0 {
		return opts.fn(slices.Clone(prefix), v)
	}

	// Initialize prefix if it is empty.
	// It is pre-allocated to its maximum size to avoid additional allocations.
	if len(prefix) == 0 {
		prefix = make(Path, 0, len(suffix))
	}

	component := suffix[0]
	suffix = suffix[1:]

	// Visit the value with the current component.
	return component.visit(v, prefix, suffix, opts)
}

func (c pathComponent) visit(v Value, prefix Path, suffix Pattern, opts visitOptions) (Value, error) {
	path := append(prefix, c)

	switch {
	case c.isKey():
		// Expect a map to be set if this is a key.
		switch v.Kind() {
		case KindMap:
			// OK
		case KindNil:
			return InvalidValue, cannotTraverseNilError{path}
		default:
			return InvalidValue, expectedMapToIndexError{p: path, v: v}
		}

		m := v.MustMap()

		// Lookup current value in the map.
		ev, ok := m.GetByString(c.key)
		if !ok {
			return InvalidValue, noSuchKeyError{p: path, m: m}
		}

		// Recursively transform the value.
		nv, err := visit(ev, path, suffix, opts)
		if err != nil {
			return InvalidValue, err
		}

		// Return the original value if the value hasn't changed.
		if nv.eq(ev) {
			return v, nil
		}

		// Return an updated map value.
		m = m.Clone()
		m.SetLoc(c.key, nil, nv)
		return Value{
			v: m,
			k: KindMap,
			l: v.l,
		}, nil

	case c.isIndex():
		// Expect a sequence to be set if this is an index.
		switch v.Kind() {
		case KindSequence:
			// OK
		case KindNil:
			return InvalidValue, cannotTraverseNilError{path}
		default:
			return InvalidValue, expectedSequenceToIndexError{p: path, v: v}
		}

		s := v.MustSequence()

		// Lookup current value in the sequence.
		if c.index < 0 || c.index >= len(s) {
			return InvalidValue, indexOutOfBoundsError{path}
		}

		// Recursively transform the value.
		ev := s[c.index]
		nv, err := visit(ev, path, suffix, opts)
		if err != nil {
			return InvalidValue, err
		}

		// Return the original value if the value hasn't changed.
		if nv.eq(ev) {
			return v, nil
		}

		// Return an updated sequence value.
		s = slices.Clone(s)
		s[c.index] = nv
		return Value{
			v: s,
			k: KindSequence,
			l: v.l,
		}, nil

	default:
		panic("invalid component")
	}
}

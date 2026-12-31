package dynvar

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/dyn"
)

// Resolve resolves variable references in the given input value using the provided lookup function.
// It returns the resolved output value and any error encountered during the resolution process.
//
// For example, given the input value:
//
//	{
//	    "a": "a",
//	    "b": "${a}",
//	    "c": "${b}${b}",
//	}
//
// The output value will be:
//
//	{
//	    "a": "a",
//	    "b": "a",
//	    "c": "aa",
//	}
//
// If the input value contains a variable reference that cannot be resolved, an error is returned.
// If a cycle is detected in the variable references, an error is returned.
// If for some path the resolution function returns [ErrSkipResolution], the variable reference is left in place.
// This is useful when some variable references are not yet ready to be interpolated.
func Resolve(in dyn.Value, fn Lookup) (out dyn.Value, err error) {
	return resolver{in: in, fn: fn}.run()
}

// ResolveWithNilHook is [Resolve], and also calls onNilInterpolated each time a
// reference that resolves to null is part of a longer string, where it is
// written as the text "<nil>".
func ResolveWithNilHook(in dyn.Value, fn Lookup, onNilInterpolated func()) (out dyn.Value, err error) {
	return resolver{in: in, fn: fn, onNilInterpolated: onNilInterpolated}.run()
}

// Escaper returns value as it is written into the string at path at, where before
// is that string's text ahead of the reference ref (without "${}"). The path is in
// the lookup's terms: base followed by the path in the input for a string of the
// input, or the referenced path for a string reached through another reference.
type Escaper func(at dyn.Path, ref, before, value string) string

// ResolveWithEscape is [ResolveWithNilHook], and also passes each value written
// into a longer string through escape. base is the path of in the lookup's root.
func ResolveWithEscape(in dyn.Value, base dyn.Path, fn Lookup, onNilInterpolated func(), escape Escaper) (out dyn.Value, err error) {
	return resolver{in: in, fn: fn, onNilInterpolated: onNilInterpolated, escape: escape, base: base}.run()
}

// ReferenceError is returned for an unresolved variable reference. Suggestions
// are carried as data so callers (which can import libs/diag) format them.
type ReferenceError struct {
	Reference   string   // original reference text, e.g. "var.hst"
	Suggestions []string // corrected references, e.g. ["var.host", "var.hosts"]
}

func (e *ReferenceError) Error() string {
	return fmt.Sprintf("reference does not exist: ${%s}", e.Reference)
}

type lookupResult struct {
	v   dyn.Value
	err error
}

type resolver struct { //nolint:recvcheck // value receiver for run(), pointer for mutation methods
	in dyn.Value
	fn Lookup

	refs     map[string]Ref
	resolved map[string]dyn.Value

	// Memoization for lookups.
	lookups map[string]lookupResult

	onNilInterpolated func()

	// escape, base and paths (the input path of each key of refs) serve ResolveWithEscape.
	escape Escaper
	base   dyn.Path
	paths  map[string]dyn.Path
}

func (r resolver) run() (out dyn.Value, err error) {
	err = r.collectVariableReferences()
	if err != nil {
		return dyn.InvalidValue, err
	}

	err = r.resolveVariableReferences()
	if err != nil {
		return dyn.InvalidValue, err
	}

	out, err = r.replaceVariableReferences()
	if err != nil {
		return dyn.InvalidValue, err
	}

	return out, nil
}

func (r *resolver) collectVariableReferences() (err error) {
	r.refs = make(map[string]Ref)
	r.paths = make(map[string]dyn.Path)

	// First walk the input to gather all values with a variable reference.
	_, err = dyn.Walk(r.in, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		ref, ok := NewRef(v)
		if !ok {
			// Skip values without variable references.
			return v, nil
		}

		r.refs[p.String()] = ref
		r.paths[p.String()] = slices.Clone(p)
		return v, nil
	})

	return err
}

func (r *resolver) resolveVariableReferences() (err error) {
	// Initialize cache for lookups.
	r.lookups = make(map[string]lookupResult)

	// Initialize cache for resolved variable references.
	r.resolved = make(map[string]dyn.Value)

	// Resolve each variable reference (in order).
	// We sort the keys here to ensure that we always resolve the same variable reference first.
	// This is done such that the cycle detection error is deterministic. If we did not do this,
	// we could enter the cycle at any point in the cycle and return varying errors.
	keys := slices.Sorted(maps.Keys(r.refs))
	for _, key := range keys {
		v, err := r.resolveRef(r.refs[key], []string{key})
		if err != nil {
			return err
		}
		r.resolved[key] = v
	}

	return nil
}

func (r *resolver) resolveRef(ref Ref, seen []string) (dyn.Value, error) {
	// This is an unresolved variable reference.
	deps := ref.References()

	// Resolve each of the dependencies, then interpolate them in the ref.
	resolved := make([]dyn.Value, len(deps))
	complete := true

	for j, dep := range deps {
		// Cycle detection.
		if slices.Contains(seen, dep) {
			return dyn.InvalidValue, fmt.Errorf(
				"cycle detected in field resolution: %s",
				strings.Join(append(seen, dep), " -> "),
			)
		}

		v, err := r.resolveKey(dep, append(seen, dep))

		// If we should skip resolution of this key, index j will hold an invalid [dyn.Value].
		if errors.Is(err, ErrSkipResolution) {
			complete = false
			continue
		} else if err != nil {
			// Otherwise, propagate the error.
			return dyn.InvalidValue, err
		}

		resolved[j] = v
	}

	// Interpolate the resolved values.
	if ref.IsPure() && complete {
		// If the variable reference is pure, we can substitute it.
		// This is useful for interpolating values of non-string types.
		//
		// Note: we use the location of the variable reference to preserve the information
		// of where it is used. This also means that relative path resolution is done
		// relative to where a variable is used, not where it is defined.
		//
		return dyn.NewValue(resolved[0].Value(), ref.Value.Locations()), nil
	}

	// Not pure; perform string interpolation.
	//
	// Substitute by byte offset rather than by searching for the match text: the same
	// reference may also appear escaped ("$${foo} ${foo}"), and a search would replace
	// that occurrence instead, corrupting the literal and leaving the real one unresolved.
	var sb strings.Builder
	consumed := 0
	for j := range ref.Matches {
		// The value is invalid if resolution returned [ErrSkipResolution].
		// We must skip those and leave the original variable reference in place,
		// which happens naturally by not advancing past its span.
		if !resolved[j].IsValid() {
			continue
		}

		// Try to turn the resolved value into a string.
		s, ok := resolved[j].AsString()
		if !ok {
			// Only allow primitive types to be converted to string.
			switch resolved[j].Kind() {
			case dyn.KindString, dyn.KindBool, dyn.KindInt, dyn.KindFloat, dyn.KindTime, dyn.KindNil:
				if resolved[j].Kind() == dyn.KindNil && r.onNilInterpolated != nil {
					r.onNilInterpolated()
				}
				s = fmt.Sprint(resolved[j].AsAny())
			default:
				return dyn.InvalidValue, fmt.Errorf("cannot interpolate non-primitive value of type %s into string", resolved[j].Kind())
			}
		}

		start, end := ref.Spans[j][0], ref.Spans[j][1]
		if r.escape != nil {
			s = r.escape(r.location(seen), deps[j], ref.Str[:start], s)
		}
		sb.WriteString(ref.Str[consumed:start])
		sb.WriteString(s)
		consumed = end
	}
	sb.WriteString(ref.Str[consumed:])

	return dyn.NewValue(sb.String(), ref.Value.Locations()), nil
}

func (r *resolver) resolveKey(key string, seen []string) (dyn.Value, error) {
	// Check if we have already looked up this key.
	if v, ok := r.lookups[key]; ok {
		return v.v, v.err
	}

	// Parse the key into a path.
	p, err := dyn.NewPathFromString(key)
	if err != nil {
		return dyn.InvalidValue, err
	}

	// Look up the value for the given key.
	v, err := r.fn(p)
	if err != nil {
		if dyn.IsNoSuchKeyError(err) {
			// Carry suggestions as data; the caller formats them via libs/diag.
			err = &ReferenceError{Reference: key, Suggestions: dyn.SuggestedReferences(err, key)}
		}

		// Cache the return value and return to the caller.
		r.lookups[key] = lookupResult{v: dyn.InvalidValue, err: err}
		return dyn.InvalidValue, err
	}

	// If the returned value is a valid variable reference, resolve it.
	ref, ok := NewRef(v)
	if ok {
		v, err = r.resolveRef(ref, seen)
	}

	// Cache the return value and return to the caller.
	r.lookups[key] = lookupResult{v: v, err: err}
	return v, err
}

func (r *resolver) replaceVariableReferences() (dyn.Value, error) {
	// Walk the input and replace all variable references.
	return dyn.Walk(r.in, func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
		// Only strings with a reference were resolved; skip the others before building their path.
		if v.Kind() != dyn.KindString {
			return v, nil
		}
		nv, ok := r.resolved[p.String()]
		if !ok {
			// No variable reference; return the original value.
			return v, nil
		}

		// We have a variable reference; return the resolved value.
		return nv, nil
	})
}

// location returns where the string being interpolated is, for the Escaper: seen
// starts with the key of a string of the input, and each later entry is the path of
// a referenced value that was itself a string with references.
func (r *resolver) location(seen []string) dyn.Path {
	if len(seen) > 1 {
		p, err := dyn.NewPathFromString(seen[len(seen)-1])
		if err == nil {
			return p
		}
	}
	return append(slices.Clone(r.base), r.paths[seen[0]]...)
}

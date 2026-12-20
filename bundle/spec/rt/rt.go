// Package rt is the hand-written runtime of the generated rule code in bundle/spec/engine.
//
// A value of the rule language is an Opt: a typed value and whether it is set. Absent is the zero
// Opt. The helpers are the builtins of LANG.md that the generated code calls: plain functions on
// Opts, with no reflection and no state. Regular expressions are compiled by the generated code
// (once, through sync.OnceValue), so this package holds none.
package rt

import (
	"cmp"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Opt is a value that may be absent.
type Opt[T any] struct {
	V  T
	Ok bool
}

// Some returns a set value.
func Some[T any](v T) Opt[T] { return Opt[T]{V: v, Ok: true} }

// Bool is the set result of a predicate.
func Bool(b bool) Opt[bool] { return Opt[bool]{V: b, Ok: true} }

// Or is a ?? b: a when set, else b.
func Or[T any](a, b Opt[T]) Opt[T] {
	if a.Ok {
		return a
	}
	return b
}

// Truthy is the condition of ?: and of the boolean operators. Absent is false.
func Truthy(b Opt[bool]) bool { return b.Ok && b.V }

// IsSet is is_set(x).
func IsSet[T any](x Opt[T]) Opt[bool] { return Bool(x.Ok) }

// Eq is x == y; an absent side equals nothing.
func Eq[T comparable](x, y Opt[T]) Opt[bool] { return Bool(x.Ok && y.Ok && x.V == y.V) }

// Ne is x != y.
func Ne[T comparable](x, y Opt[T]) Opt[bool] { return Bool(!x.Ok || !y.Ok || x.V != y.V) }

// Le is a <= b.
func Le[T cmp.Ordered](a, b Opt[T]) Opt[bool] { return Bool(a.Ok && b.Ok && a.V <= b.V) }
func Gt[T cmp.Ordered](a, b Opt[T]) Opt[bool] { return Bool(a.Ok && b.Ok && a.V > b.V) }

// Not is !x.
func Not(x Opt[bool]) Opt[bool] { return Bool(!Truthy(x)) }

// And is a && b.
func And(a, b Opt[bool]) Opt[bool] { return Bool(Truthy(a) && Truthy(b)) }

// Or2 is a || b.
func Or2(a, b Opt[bool]) Opt[bool] { return Bool(Truthy(a) || Truthy(b)) }

// Cond is c ? a : b. Both sides are already evaluated, so this selects, it does not branch.
func Cond[T any](c bool, a, b Opt[T]) Opt[T] {
	if c {
		return a
	}
	return b
}

// If is v when c holds, else absent: a conditional path.
func If[T any](c bool, v Opt[T]) Opt[T] {
	if c {
		return v
	}
	return Opt[T]{}
}

// ToAny converts a set value to an any value, so two types can be coalesced.
func ToAny[T any](x Opt[T]) Opt[any] {
	if !x.Ok {
		return Opt[any]{}
	}
	return Some(any(x.V))
}

// Concat is a + b on strings. An absent side is the empty string, so prefix(kind, absent, n) is n.
// The result is absent only when both sides are. (Spec question: LANG does not say what + does with
// absent; the prefix rule of the name presets needs this reading.)
func Concat(a, b Opt[string]) Opt[string] {
	if !a.Ok && !b.Ok {
		return Opt[string]{}
	}
	return Some(a.V + b.V)
}

// Len is the length of a list of strings.
func Len(xs Opt[[]string]) Opt[int64] {
	if !xs.Ok {
		return Opt[int64]{}
	}
	return Some(int64(len(xs.V)))
}

// In is x in xs.
func In(x Opt[string], xs Opt[[]string]) Opt[bool] {
	return Bool(x.Ok && xs.Ok && slices.Contains(xs.V, x.V))
}

// At is xs[i] for a list of strings: absent when out of range.
func At(xs Opt[[]string], i int) Opt[string] {
	if !xs.Ok || i >= len(xs.V) {
		return Opt[string]{}
	}
	return Some(xs.V[i])
}

// IsAbs is is_abs(p) for a slash path.
func IsAbs(p Opt[string]) Opt[bool] {
	return Bool(p.Ok && strings.HasPrefix(p.V, "/"))
}

// Under is under(p, dir): p equals dir or is below it.
func Under(p, dir Opt[string]) Opt[bool] {
	if !p.Ok || !dir.Ok {
		return Bool(false)
	}
	return Bool(p.V == dir.V || strings.HasPrefix(p.V, strings.TrimSuffix(dir.V, "/")+"/"))
}

// Dir is dir(p).
func Dir(p Opt[string]) Opt[string] {
	if !p.Ok {
		return p
	}
	return Some(path.Dir(p.V))
}

// Base is base(p).
func Base(p Opt[string]) Opt[string] {
	if !p.Ok {
		return p
	}
	return Some(path.Base(p.V))
}

// Rel is rel(base, p): p relative to base.
func Rel(base, p Opt[string]) Opt[string] {
	if !base.Ok || !p.Ok {
		return Opt[string]{}
	}
	r, err := filepath.Rel(base.V, p.V)
	if err != nil {
		return Opt[string]{}
	}
	return Some(filepath.ToSlash(r))
}

// StartsWith is starts_with(s, prefix).
func StartsWith(s, prefix Opt[string]) Opt[bool] {
	return Bool(s.Ok && prefix.Ok && strings.HasPrefix(s.V, prefix.V))
}

// EndsWith is ends_with(s, suffix).
func EndsWith(s, suffix Opt[string]) Opt[bool] {
	return Bool(s.Ok && suffix.Ok && strings.HasSuffix(s.V, suffix.V))
}

// Contains is contains(s, sub).
func Contains(s, sub Opt[string]) Opt[bool] {
	return Bool(s.Ok && sub.Ok && strings.Contains(s.V, sub.V))
}

// Lower is lower(s).
func Lower(s Opt[string]) Opt[string] {
	if !s.Ok {
		return s
	}
	return Some(strings.ToLower(s.V))
}

// StripMarks is strip_marks(s): the string decomposed, its combining marks removed, and recomposed
// (libs/textutil NormalizeMarks, which the old pipeline applies to user names).
func StripMarks(s Opt[string]) Opt[string] {
	if !s.Ok {
		return s
	}
	out, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), s.V)
	if err != nil {
		return Opt[string]{}
	}
	return Some(out)
}

// Abs is abs(p): the cleaned absolute path (filepath.Abs). Only a relative p reads the working folder.
func Abs(p Opt[string]) Opt[string] {
	if !p.Ok {
		return p
	}
	a, err := filepath.Abs(p.V)
	if err != nil {
		return Opt[string]{}
	}
	return Some(a)
}

// Slash is slash(s): the path with the host separators made slashes (filepath.ToSlash).
func Slash(s Opt[string]) Opt[string] {
	if !s.Ok {
		return s
	}
	return Some(filepath.ToSlash(s.V))
}

// Ancestors is ancestors(p): the folders that contain p, nearest first, ending at the root.
func Ancestors(p Opt[string]) Opt[[]string] {
	if !p.Ok {
		return Opt[[]string]{}
	}
	var out []string
	for d := filepath.Dir(p.V); ; {
		out = append(out, d)
		up := filepath.Dir(d)
		if up == d {
			break
		}
		d = up
	}
	return Some(out)
}

// Sort is sort(xs): the strings in ascending order, a new list.
func Sort(xs Opt[[]string]) Opt[[]string] {
	if !xs.Ok {
		return Opt[[]string]{}
	}
	out := slices.Clone(xs.V)
	slices.Sort(out)
	return Some(out)
}

// Join is join(xs, sep).
func Join(xs Opt[[]string], sep Opt[string]) Opt[string] {
	if !xs.Ok || !sep.Ok {
		return Opt[string]{}
	}
	return Some(strings.Join(xs.V, sep.V))
}

// Split is split(s, sep).
func Split(s, sep Opt[string]) Opt[[]string] {
	if !s.Ok || !sep.Ok {
		return Opt[[]string]{}
	}
	return Some(strings.Split(s.V, sep.V))
}

// Trim is trim(s, cutset).
func Trim(s, cutset Opt[string]) Opt[string] {
	if !s.Ok || !cutset.Ok {
		return Opt[string]{}
	}
	return Some(strings.Trim(s.V, cutset.V))
}

// Matches is matches(s, re) for a pattern the generated code compiled.
func Matches(s Opt[string], re *regexp.Regexp) Opt[bool] {
	return Bool(s.Ok && re.MatchString(s.V))
}

// ReplaceAll is replace(s, re, with) for a pattern the generated code compiled.
func ReplaceAll(s Opt[string], re *regexp.Regexp, with string) Opt[string] {
	if !s.Ok {
		return s
	}
	return Some(re.ReplaceAllString(s.V, with))
}

// Lit is lit(raw): the text of an as-written string, absent when it holds a reference.
func Lit(raw Opt[string]) Opt[string] {
	if !raw.Ok || strings.Contains(raw.V, "${") {
		return Opt[string]{}
	}
	return raw
}

// IndexAny is x[k] for a value of type any that holds a JSON object: absent when x is not an
// object or has no such key.
func IndexAny(x Opt[any], k Opt[string]) Opt[any] {
	m, ok := x.V.(map[string]any)
	if !x.Ok || !k.Ok || !ok {
		return Opt[any]{}
	}
	v, ok := m[k.V]
	return Opt[any]{V: v, Ok: ok && v != nil}
}

// Text is the text of a scalar: a string as it is, a bool or a number as its literal. Absent for
// other values, which a reference cannot hold.
func Text[T any](x Opt[T]) Opt[string] {
	if !x.Ok {
		return Opt[string]{}
	}
	switch v := any(x.V).(type) {
	case string:
		return Some(v)
	case bool:
		return Some(strconv.FormatBool(v))
	case int64:
		return Some(strconv.FormatInt(v, 10))
	case float64:
		return Some(strconv.FormatFloat(v, 'f', -1, 64))
	}
	return Opt[string]{}
}

var refRE = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`\$\{([^{}]*)\}`) })

// maxResolveRounds bounds the resolution of references that name references (spec X4).
const maxResolveRounds = 11

// ResolveText replaces each ${path} of v by the text that lookup gives it. A path lookup does not
// know stays as written. The rounds stop at a fixed point or at the limit.
func ResolveText(v Opt[string], lookup func(path string) (Opt[string], bool)) Opt[string] {
	if !v.Ok {
		return v
	}
	text := v.V
	for range maxResolveRounds {
		next := refRE().ReplaceAllStringFunc(text, func(m string) string {
			val, ok := lookup(m[2 : len(m)-1])
			if !ok {
				return m
			}
			return val.V
		})
		if next == text {
			break
		}
		text = next
	}
	return Some(text)
}

// AddForceSend lists an omitempty field whose value is empty, so the JSON keeps it: the list of the
// struct's ForceSendFields. The Go SDK marshal reads the list (Go structaccess updateForceSendFields).
func AddForceSend(fields *[]string, name string) {
	if !slices.Contains(*fields, name) {
		*fields = append(*fields, name)
	}
}

// RemoveForceSend unlists a field that is cleared, so the JSON drops its zero value again.
func RemoveForceSend(fields *[]string, name string) {
	*fields = slices.DeleteFunc(*fields, func(f string) bool { return f == name })
}

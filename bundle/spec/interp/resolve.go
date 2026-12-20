package interp

import (
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
)

// refMode is the mode of a reference by its root (spec §7 ref_policy): a reference to a resource is
// deferred to plan time and kept as written; every other root is resolved now.
func refMode(name string) string {
	root, _, _ := strings.Cut(name, ".")
	if root == "resources" {
		return "defer"
	}
	return "resolve"
}

// refPath is the path a reference names. var.X is variables.X.value (X2).
func refPath(name string) path {
	if rest, ok := strings.CutPrefix(name, "var."); ok {
		name = "variables." + rest + ".value"
	}
	return parsePath(name)
}

// resolveRefs substitutes the references of a string value (spec §5 X3, X4), with the grammar and the
// rounds of the kernel in rt. A string that is one whole reference takes the referenced value with its
// type. An embedded reference takes its text; an absent or non-scalar value leaves the reference as
// written, and the check X3 reports it. A failure of a referenced value is the failure of the string.
// The as-written text is kept in Raw.
func (in *Interp) resolveRefs(p path, v *Value) *Value {
	// A string a default or an xform wrote has no as-written text, but its references still resolve.
	if v.Raw == "" {
		text, ok := v.V.(string)
		if !ok || !strings.Contains(text, "${") {
			return v
		}
		c := *v
		c.Raw = text
		v = &c
	}
	var failed *Value
	lookup := func(name string) (rt.Opt[string], bool) {
		if refMode(name) == "defer" {
			return rt.Opt[string]{}, false
		}
		target := in.final(refPath(name))
		if target.IsFail() {
			failed = target
			return rt.Opt[string]{}, false
		}
		s, ok := target.Text()
		return rt.Opt[string]{V: s, Ok: ok}, true
	}
	if rt.IsPure(v.Raw) {
		name := rt.Refs(v.Raw)[0]
		if refMode(name) == "defer" {
			return v
		}
		target := in.final(refPath(name))
		if target.IsFail() {
			return target
		}
		if target.K == absent {
			return Abs
		}
		out := *target
		out.Loc = v.Loc
		out.Raw = v.Raw
		return &out
	}
	text := rt.Some(resolveText(v.Raw, lookup))
	if failed != nil {
		return failed
	}
	out := Str(text.V)
	out.Loc = v.Loc
	out.Raw = v.Raw
	return out
}

// resolveText replaces the references of text that lookup gives a text for, pass after pass, until
// the text no longer changes or rt.MaxResolveRounds passes have run.
func resolveText(text string, lookup func(string) (rt.Opt[string], bool)) string {
	for range rt.MaxResolveRounds {
		var sb strings.Builder
		pos := 0
		for _, m := range rt.RefMatches(text) {
			val, ok := lookup(m.Path)
			if !ok || !val.Ok {
				continue
			}
			sb.WriteString(text[pos:m.Start])
			sb.WriteString(val.V)
			pos = m.End
		}
		if pos == 0 {
			break
		}
		sb.WriteString(text[pos:])
		text = sb.String()
	}
	return text
}

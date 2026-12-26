package interp

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
)

// refMode is the mode of a reference: the spec's own function ref_mode (§11 ref_policy and ref_init).
// resolve: the value is substituted now; defer and keep: the reference stays as written.
func (in *Interp) refMode(name string) string {
	if m, ok := in.modes[name]; ok {
		return m
	}
	mode := "resolve"
	if d, ok := in.funcs["ref_mode"]; ok && len(d.Params) == 1 {
		v := in.evalDef(&ctx{in: in, bind: map[string]*Value{d.Params[0]: Str(name)}}, d)
		if s, ok := v.Text(); ok {
			mode = s
		}
	} else if root, _, _ := strings.Cut(name, "."); root == "resources" {
		mode = "defer"
	}
	in.modes[name] = mode
	return mode
}

// refPath is the path a reference names. var.X is variables.X.value (X2).
func refPath(name string) path {
	p := parsePath(name)
	if len(p) >= 2 && p[0].Key == "var" && !p[1].IsIdx {
		// var.X.a[0] is variables.X.value.a[0]
		out := path{{Key: "variables"}, p[1], {Key: "value"}}
		return append(out, p[2:]...)
	}
	return p
}

// refKind is what a reference to an absent value is (X7), as Go's lookup in the tree with the
// missing struct fields filled in gives it.
type refKind int

const (
	// refValue is a reference to a value, or to a struct field of the schema without one: its zero value.
	refValue refKind = iota
	// refMissing is a reference to a key that no map has: "reference does not exist".
	refMissing
	// refKept is a reference through a null or past the end of a list: Go keeps it as written.
	refKept
	// refBadStep is a reference that steps into a value of the wrong kind: an error of the lookup.
	refBadStep
	// refNull is a reference to a key written with no value: inside a string it is the text "<nil>" (X3).
	refNull
	// refCyclic is a reference to a field on a cycle of references: the string is resolved in rounds (X4).
	refCyclic
)

// badStep reports a reference that steps into a value of the wrong kind (X7), with the text of Go's
// lookup (libs/dyn/visit.go): at is the path up to the step, found the kind of the value before it.
func (in *Interp) badStep(at path, found string) (*Value, refKind) {
	want := "map"
	if at[len(at)-1].IsIdx {
		want = "sequence"
	}
	in.Diags = append(in.Diags, Diag{Severity: diag.Error, Summary: fmt.Sprintf("expected a %s to index %q, found %s", want, at.String(), found), ofRefs: true})
	return Abs, refBadStep
}

// refTarget is the value a resolved reference takes, and what the reference is when there is none.
func (in *Interp) refTarget(name string) (*Value, refKind) {
	p := refPath(name)
	// X3: a variable whose value is one whole reference to an explicit null has no value in Go's second
	// pass, the one over the resources: a reference to it from a resource names a key that no map has.
	if len(p) >= 3 && p[0].Key == "variables" && p[2].Key == "value" && len(in.refSite) > 0 && in.refSite[0].Key == "resources" {
		if v := in.final(p[:3]); v.Null && v.Raw != "" {
			return Abs, refMissing
		}
	}
	// A reference that steps into a value written as one whole reference reads what that reference
	// resolves to (X7 Δ56); Go fails there, so the pair records the marker.
	for n := 1; n < len(p); n++ {
		if l := in.layerOf(p[:n]); isPureRef(l.v) && in.refMode(rt.Refs(l.v.Raw)[0]) == "resolve" {
			in.Marks["Δ56"]++
			return in.stepInto(in.final(p[:n]), p, n)
		}
	}
	if in.busy[p.String()] || in.cyclic[p.String()] {
		in.noteCycle(p)
		return Abs, refCyclic
	}
	v := in.final(p)
	if in.cyclic[p.String()] {
		return Abs, refCyclic
	}
	if v.IsFail() {
		return v, refValue
	}
	if v.IsSet() {
		if t, isField := typeAt(p); isField || len(p) == 1 {
			v = zeroFilled(t, v, nil)
		}
		return v, refValue
	}
	// The deepest step that has a value decides: below it, a struct field of the schema reads as its
	// zero value, a list element or a step below a null or a scalar is kept, and a map key is missing.
	n := len(p)
	for n > 0 && !in.final(p[:n]).IsSet() {
		n--
	}
	if n == 0 {
		// no step of the path has a value: the first one is a key the root does not have
		if z := schemaZero(p); z != nil {
			t, _ := typeAt(p)
			return zeroFilled(t, z, nil), refValue
		}
		if !in.typed {
			return Abs, refValue
		}
		return Abs, refMissing
	}
	if n < len(p) {
		have := in.final(p[:n])
		next := p[n]
		_, isField := typeAt(p[:n+1])
		switch {
		case have.K == scalar, have.K == list && !next.IsIdx, have.K == mapv && next.IsIdx:
			return in.badStep(p[:n+1], kindName(have))
		case n+1 == len(p) && !next.IsIdx && in.final(p).Null:
			// the reference names the null itself, not a step through it
			return Abs, refNull
		case next.IsIdx || in.final(p[:n+1]).Null:
			return Abs, refKept
		case !isField && in.typed:
			return Abs, refMissing
		}
	}
	if z := schemaZero(p); z != nil {
		t, _ := typeAt(p)
		return zeroFilled(t, z, nil), refValue
	}
	if !in.typed {
		return Abs, refValue
	}
	return Abs, refMissing
}

// stepInto is the value at p below v, the value of p[:n]: the steps of a reference into a value that
// was substituted for a whole reference, which has no fields of its own in the tree.
func (in *Interp) stepInto(v *Value, p path, n int) (*Value, refKind) {
	for i := n; i < len(p); i++ {
		s := p[i]
		switch {
		case v.IsFail():
			return v, refValue
		case !v.IsSet():
			return Abs, refKept
		case s.IsIdx && v.K == list:
			if s.Idx >= len(v.Elems) {
				return Abs, refKept
			}
			v = v.Elems[s.Idx]
		case !s.IsIdx && v.K == mapv:
			if !v.Get(s.Key).IsSet() && !v.Get(s.Key).Null {
				return Abs, refMissing
			}
			v = v.Get(s.Key)
		default:
			return in.badStep(p[:i+1], kindName(v))
		}
	}
	return v, refValue
}

// zeroFilled is the value of a struct of the schema as a reference reads it (X7): every field of the
// struct that the value does not have is there as its zero value, in the structs below it too. Go
// resolves against the tree normalized with convert.IncludeMissingFields (libs/dyn/convert/normalize.go:
// 208-250). A type that is already being filled is not filled again (a recursive type).
func zeroFilled(t reflect.Type, v *Value, seen []reflect.Type) *Value {
	t = deref(t)
	if t == nilType {
		return v
	}
	switch t.Kind() {
	case reflect.Struct:
		if nativeStringTypes[t.PkgPath()+"."+t.Name()] || v.K != mapv {
			return v
		}
		seen = append(seen, t)
		out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, KeyLoc: v.KeyLoc}
		for _, k := range v.Keys {
			c := v.Fields[k]
			if f, ok := jsonField(t, k); ok {
				c = zeroFilled(f.Type, c, seen)
			}
			out.Set(k, c)
		}
		for _, f := range promoted(t) {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				continue
			}
			if _, ok := out.Fields[name]; ok {
				continue
			}
			ft := deref(f.Type)
			if slices.Contains(seen, ft) {
				continue
			}
			switch ft.Kind() {
			case reflect.Struct:
				if nativeStringTypes[ft.PkgPath()+"."+ft.Name()] {
					out.Set(name, Str(""))
				} else {
					out.Set(name, zeroFilled(ft, NewMap(), seen))
				}
			case reflect.Map:
				out.Set(name, NewMap())
			case reflect.Slice:
				out.Set(name, &Value{K: list})
			case reflect.String:
				out.Set(name, Str(""))
			case reflect.Bool:
				out.Set(name, Bool(false))
			case reflect.Int, reflect.Int32, reflect.Int64:
				out.Set(name, Int(0))
			case reflect.Float32, reflect.Float64:
				out.Set(name, Float(0))
			default:
			}
		}
		return out
	case reflect.Map:
		if v.K != mapv {
			return v
		}
		out := &Value{K: mapv, Fields: map[string]*Value{}, Loc: v.Loc, KeyLoc: v.KeyLoc}
		for _, k := range v.Keys {
			out.Set(k, zeroFilled(t.Elem(), v.Fields[k], append(seen, t)))
		}
		return out
	case reflect.Slice:
		if v.K != list {
			return v
		}
		out := &Value{K: list, Loc: v.Loc}
		for _, e := range v.Elems {
			out.Elems = append(out.Elems, zeroFilled(t.Elem(), e, append(seen, t)))
		}
		return out
	default:
	}
	return v
}

// resolveRefs substitutes the references of a string value (spec §5 X3, X4, X7), with the grammar and
// the rounds of the kernel in rt. A string that is one whole reference takes the referenced value with
// its type. An embedded reference takes its text; a map or a list leaves the reference as written, and
// the check X3 reports it. A reference to a key that does not exist is an error; one through a null or
// past the end of a list stays as written. A failure of a referenced value is the failure of the
// string. The as-written text is kept in Raw.
func (in *Interp) resolveRefs(p path, v *Value) *Value {
	defer func(site path) { in.refSite = site }(in.refSite)
	in.refSite = p
	// A string a default or a rewrite wrote has no as-written text, but its references still resolve.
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
	cyclic := false
	lookup := func(name string) (rt.Opt[string], bool) {
		if in.refMode(name) != "resolve" {
			return rt.Opt[string]{}, false
		}
		target, kind := in.refTarget(name)
		if kind == refCyclic {
			cyclic = true
			return rt.Opt[string]{}, false
		}
		if target.IsFail() {
			failed = target
			return rt.Opt[string]{}, false
		}
		if kind == refMissing {
			in.missingRef(name)
			return rt.Opt[string]{}, false
		}
		if kind == refBadStep {
			return rt.Opt[string]{}, false
		}
		if kind == refNull {
			// X3: Go formats the null with fmt.Sprint (libs/dyn/dynvar/resolve.go:191)
			return rt.Opt[string]{V: "<nil>", Ok: true}, true
		}
		if target.K == mapv || target.K == list {
			// X3: Go's text for a map or a list in an embedded reference (libs/dyn/dynvar/resolve.go)
			in.Diags = append(in.Diags, Diag{Severity: diag.Error, Summary: "cannot interpolate non-primitive value of type " + kindName(target) + " into string", ofRefs: true})
			return rt.Opt[string]{}, false
		}
		s, ok := target.Text()
		return rt.Opt[string]{V: s, Ok: ok}, true
	}
	if rt.IsPure(v.Raw) {
		name := rt.Refs(v.Raw)[0]
		if in.refMode(name) != "resolve" {
			return v
		}
		target, kind := in.refTarget(name)
		switch {
		case target.IsFail():
			return target
		case kind == refMissing:
			in.missingRef(name)
			return v
		case kind == refKept:
			in.Marks["Δ52"]++
			return v
		case kind == refBadStep:
			return v
		case kind == refCyclic:
			return in.cycleResult(v)
		}
		out := *target
		out.Loc = v.Loc
		out.Raw = v.Raw
		// X3: the value of a whole reference to an explicit null is that null, so a reference to this
		// field reads a null too
		out.Null = kind == refNull
		return &out
	}
	text := rt.Some(resolveText(v.Raw, lookup))
	if failed != nil {
		return failed
	}
	if cyclic {
		return in.cycleResult(v)
	}
	out := Str(text.V)
	out.Loc = v.Loc
	out.Raw = v.Raw
	return out
}

// cycleResult is the value of a string that refers to a field on a cycle of references: as written
// when the cycle is an error, else what the rounds leave (X4).
func (in *Interp) cycleResult(v *Value) *Value {
	if in.stringCycle {
		return v
	}
	out := *in.rounds(v, rt.MaxResolveRounds)
	out.Raw = v.Raw
	return &out
}

// missingRef reports a reference to a path that does not exist, with Go's text (dynvar.ReferenceError).
func (in *Interp) missingRef(name string) {
	// X7: Go reports the error of a reference without a path and without a location; the names it
	// suggests are the detail (resolve_variable_references.go resolveErrorDiags)
	d := Diag{Severity: diag.Error, Summary: "reference does not exist: ${" + name + "}"}
	if refs := in.suggestedRefs(name); len(refs) > 0 {
		d.Detail = "did you mean:"
		if len(refs) > 1 {
			d.Detail = "did you mean one of:"
		}
		for _, r := range refs {
			d.Detail += "\n  ${" + r + "}"
		}
	}
	in.Diags = append(in.Diags, d)
}

// suggestedRefs are the references Go suggests for a reference to a key that no map has: the reference
// with the key that failed replaced by each key of that map within an edit distance of 2, the nearest
// first (libs/dyn/suggest.go suggestKeys, replaceKey). The map is that of the tree with the fields of
// the schema filled in, so a struct field without a value is a candidate too.
func (in *Interp) suggestedRefs(name string) []string {
	p := refPath(name)
	// the first step that is a key no map has; a struct field of the schema is there with or without a value
	var keys []string
	n := 0
	for ; n < len(p); n++ {
		t, _ := typeAt(p[:n])
		t = deref(t)
		if p[n].IsIdx {
			return nil
		}
		if t.Kind() == reflect.Struct {
			if _, ok := jsonField(t, p[n].Key); ok {
				continue
			}
			keys = structKeys(t)
			break
		}
		// A map of the schema is read as the files wrote it, since a reference in it is being resolved;
		// a value below a field of any type (the value of a variable) is the value the lookup stepped into.
		have := in.written(p[:n])
		if t.Kind() != reflect.Map {
			have = in.final(p[:n])
		}
		if have.K != mapv {
			return nil
		}
		if slices.Contains(have.Keys, p[n].Key) {
			continue
		}
		keys = have.Keys
		break
	}
	if n == len(p) {
		return nil
	}
	failed := p[n].Key
	type candidate struct {
		key  string
		dist int
	}
	var cs []candidate
	for _, k := range keys {
		if d := editDistance(failed, k); d <= 2 {
			cs = append(cs, candidate{k, d})
		}
	}
	slices.SortStableFunc(cs, func(a, b candidate) int { return a.dist - b.dist })
	// the key is replaced where the reference as written has it (var.x is variables.x.value)
	written := parsePath(name)
	at := slices.IndexFunc(written, func(s seg) bool { return !s.IsIdx && s.Key == failed })
	var out []string
	for _, c := range cs {
		if at < 0 {
			out = append(out, c.key)
			continue
		}
		r := slices.Clone(written)
		r[at] = seg{Key: c.key}
		out = append(out, r.String())
	}
	return out
}

// editDistance is the Levenshtein distance of two strings, by bytes (libs/dyn/suggest.go).
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := range len(a) {
		cur := make([]int, len(b)+1)
		cur[0] = i + 1
		for j := range len(b) {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			cur[j+1] = min(cur[j]+1, prev[j+1]+1, prev[j]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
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

// normalizeSubstituted is X8: the value substituted for a whole reference is read against the type of
// the field p it was written in, as the value of a file is at load (L2): a value of the wrong kind
// and a key the type does not have are dropped with a warning, a scalar is converted. Go normalizes
// the tree again after each round of resolution (resolve_variable_references.go:318-321).
func (in *Interp) normalizeSubstituted(p path, v *Value) *Value {
	if !in.typed {
		return v
	}
	t, _ := typeAt(p)
	if t == nilType {
		return v
	}
	n, ok := in.normalize(t, p, v)
	if !ok {
		return Abs
	}
	n.Raw = v.Raw
	return n
}

// workspacePathFields are the five workspace paths whose text gets the /Workspace prefix (L11), in the
// order Go looks for them.
var workspacePathFields = []string{"root_path", "file_path", "artifact_path", "state_path", "resource_path"}

// rewriteWorkspacePrefix is L11: a string that holds the literal /Workspace/ or /Workspace directly
// before a reference to one of the five workspace paths loses that literal, with a warning for each
// pattern found, which names the text before any rewrite and the text after the rewrites so far (Go
// rewrite_workspace_prefix.go, a step of Initialize before any reference is resolved).
func (in *Interp) rewriteWorkspacePrefix(p path, v *Value) *Value {
	text, ok := v.V.(string)
	if !ok || v.K != scalar || !strings.Contains(text, "/Workspace") {
		return v
	}
	out := text
	for _, f := range workspacePathFields {
		ref := "${workspace." + f + "}"
		for _, pat := range []string{"/Workspace/" + ref, "/Workspace" + ref} {
			if !strings.Contains(out, pat) {
				continue
			}
			out = strings.ReplaceAll(out, pat, ref)
			in.Diags = append(in.Diags, Diag{Severity: diag.Warning, Summary: fmt.Sprintf("substring %q found in %q. Please update this to %q.", pat, text, out), Detail: "For more information, please refer to: https://docs.databricks.com/en/release-notes/dev-tools/bundles.html#workspace-paths", Path: p, Loc: v.Loc})
		}
	}
	if out == text {
		return v
	}
	c := *v
	c.V, c.Raw = out, out
	return &c
}

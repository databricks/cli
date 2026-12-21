package interp

import (
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/spec/rt"
)

// inlineFields are the fields of L9, which the target merges (Go MergeTargetOverrides, root.go:458-466).
var inlineFields = []string{"bundle", "workspace", "artifacts", "resources", "sync", "permissions", "presets"}

// inlineState is the inlining of complex variables into the fields of L9 for the selected target (L9a).
type inlineState struct {
	target string
	// out is the input of each field the inlining changed, or the failure of the first field that has
	// an error. A field not in out is read as written.
	out map[string]*Value
	// names are the variables the inlining replaced, in the order of the inlining (L9b).
	names []string
}

func (st *inlineState) prefix() string {
	return "failed to perform target override for target=" + st.target + ": "
}

// inlinesField reports whether the target merge of the top-level field key is preceded by the inlining.
func inlinesField(key string) bool {
	return slices.Contains(inlineFields, key)
}

// inlinedInput is the input of a field of L9 that the inlining (L9a) gives: the value the merge reads
// as ".", and the failure of the first field whose inlining fails.
func (in *Interp) inlinedInput(p path, raw *Value) *Value {
	if v, ok := in.planInline().out[p[0].Key]; ok {
		return v
	}
	return raw
}

// planInline runs the inlining of L9a once, over the fields of L9 in their order, as Go does before the
// merge. The first error ends it.
func (in *Interp) planInline() *inlineState {
	if in.inl != nil {
		return in.inl
	}
	st := &inlineState{out: map[string]*Value{}}
	in.inl = st
	t, ok := in.final(parsePath("bundle.target")).Text()
	if !ok {
		return st
	}
	st.target = t
	tgt := in.written(path{{Key: "targets"}, {Key: t}})
	for _, f := range inlineFields {
		p := path{{Key: f}}
		tv := tgt.Get(f)
		if k := tv.K; k != mapv && k != list {
			continue
		}
		out, changed, msg := in.inlineAt(p, in.inputOf(p), tv, st)
		if msg != "" {
			if isUnsupported(msg) {
				st.out[f] = Fail(msg)
			} else {
				st.out[f] = Fail(st.prefix() + msg)
			}
			return st
		}
		if changed {
			st.out[f] = out
		}
	}
	return st
}

// inlineAt is inline(B, T) of L9a: the input base with the complex variables it refers to replaced by
// the values the target overrides, and whether it changed. msg is the error, without the prefix of the
// target, when there is one.
func (in *Interp) inlineAt(p path, base, tgt *Value, st *inlineState) (out *Value, changed bool, msg string) {
	if k := tgt.K; k != mapv && k != list {
		return base, false, ""
	}
	if name, ok := in.complexRef(base); ok {
		v, msg := in.inlineValue(p, base, name, tgt, st)
		if msg != "" {
			return base, false, msg
		}
		// The variable's value keeps the location of the reference; its leaves keep their own.
		v = dup(v)
		v.Loc = base.Loc
		n, ok := in.normalizeInline(p, v)
		if !ok {
			return base, false, unsupported + "the value of " + p.String() + " is dropped by its normalization"
		}
		// The reference is replaced whether or not the target reaches into the value.
		inlined, _, msg := in.inlineAt(p, n, tgt, st)
		return inlined, true, msg
	}
	// A sequence is merged, not descended into: only maps are.
	if base.K != mapv || tgt.K != mapv {
		return base, false, ""
	}
	for _, k := range tgt.Keys {
		child, ok := base.Fields[k]
		if !ok {
			continue
		}
		v, changedChild, msg := in.inlineAt(p.with(seg{Key: k}), child, tgt.Fields[k], st)
		if msg != "" {
			return base, false, msg
		}
		if changedChild {
			if out == nil {
				out = &Value{K: mapv, Keys: slices.Clone(base.Keys), Fields: maps.Clone(base.Fields), Loc: base.Loc, Null: base.Null, Anchor: base.Anchor, KeyLoc: base.KeyLoc}
			}
			out.Fields[k] = v
		}
	}
	if out == nil {
		return base, false, ""
	}
	return out, true, ""
}

// dup is a copy of a value that the caller may set a location on.
func dup(v *Value) *Value {
	c := *v
	return &c
}

// complexRef is complexVariableReference (L9a): the name of the variable X when base is exactly
// ${var.X} or ${variables.X.value} and variables.X is of type complex.
func (in *Interp) complexRef(base *Value) (string, bool) {
	s, ok := base.V.(string)
	if !ok || base.K != scalar || !rt.IsPure(s) {
		return "", false
	}
	refs := rt.Refs(s)
	if len(refs) != 1 {
		return "", false
	}
	p := refPath(refs[0])
	if len(p) != 3 || p[0].Key != "variables" || p[1].IsIdx || p[2].Key != "value" {
		return "", false
	}
	name := p[1].Key
	if typ, ok := in.final(path{{Key: "variables"}, {Key: name}, {Key: "type"}}).Text(); !ok || typ != "complex" {
		return "", false
	}
	return name, true
}

// inlineValue is the value of the variable name that the reference base gives (L9a): the checks of
// sensitivity and Python first, then select_value, then the kinds. msg is the reason of an error.
func (in *Interp) inlineValue(p path, base *Value, name string, tgt *Value, st *inlineState) (*Value, string) {
	ref, _ := base.V.(string)
	// fail is the error of the variable, as Go's inlineAt wraps it; an unsupported one is not an error.
	fail := func(text string) string {
		if isUnsupported(text) {
			return text
		}
		return fmt.Sprintf("cannot merge the target override into %s: %s", p, text)
	}
	sensitive := in.callDef("inline_sensitive", map[string]*Value{"k": Str(name)})
	if sensitive.IsFail() {
		return nil, fail(sensitive.Msg)
	}
	if b, _ := sensitive.V.(bool); b {
		return nil, fail(fmt.Sprintf("it is set to %s, a sensitive variable", ref))
	}
	python, msg := in.letBool("may_run_python")
	if msg != "" {
		return nil, fail(msg)
	}
	if python {
		return nil, fail(fmt.Sprintf("it is set to %s, and the bundle may run Python code, which can make that variable sensitive; set targets.<target>.variables.%s.default to replace the whole value instead", ref, name))
	}
	v := in.callDef("select_value", map[string]*Value{"k": Str(name)})
	if v.IsFail() {
		return nil, fail(v.Msg)
	}
	st.names = append(st.names, name)
	if !v.IsSet() {
		return nil, fail(fmt.Sprintf("it is set to %s, which is defined with a lookup", ref))
	}
	if v.K != mapv && v.K != list {
		if s, ok := v.V.(string); ok && v.K == scalar && len(rt.Refs(s)) > 0 {
			return nil, fail(fmt.Sprintf("it is set to %s, which is defined as %s; set targets.<target>.variables.%s.default to replace the whole value instead", ref, s, name))
		}
		return nil, fail(fmt.Sprintf("it is set to %s, whose value is not a map or a sequence; set targets.<target>.variables.%s.default to replace the whole value instead", ref, name))
	}
	if v.K != tgt.K {
		return nil, fail(fmt.Sprintf("it is set to %s, whose value is a %s, and the target sets a %s", ref, kindWord(v), kindWord(tgt)))
	}
	return v, ""
}

// kindWord names a map or a sequence as Go's diagnostics do (dyn.Kind).
func kindWord(v *Value) string {
	if v.K == list {
		return "sequence"
	}
	return "map"
}

// normalizeInline is the kernel normalization (L2) of an inlined value against the type of its field,
// with its values left out of the warnings.
func (in *Interp) normalizeInline(p path, v *Value) (*Value, bool) {
	t, ok := schemaReflectType(p)
	if !ok {
		return nil, false
	}
	in.omitValues = true
	defer func() { in.omitValues = false }()
	return in.normalize(t, p, v)
}

// checkInlinedSensitive is L9b: after the merge of resources, a variable that the inlining replaced
// is an error when a reference to it is in a sensitive field of the merged resources.
func (in *Interp) checkInlinedSensitive(merged *Value) *Value {
	st := in.inl
	if st == nil || len(st.names) == 0 {
		return merged
	}
	sites := map[string]bool{}
	sensitiveRefVars(merged, path{{Key: "resources"}}, sites)
	for _, name := range st.names {
		if sites[name] {
			return Fail(st.prefix() + "cannot merge a target override into the value of ${var." + name + "}: the merged configuration makes it a sensitive variable")
		}
	}
	return merged
}

// sensitiveRefVars adds to out the variables that a reference in a sensitive field of v names (the
// test of schema(p).sensitive); p is the path of v.
func sensitiveRefVars(v *Value, p path, out map[string]bool) {
	switch v.K {
	case mapv:
		for _, k := range v.Keys {
			sensitiveRefVars(v.Fields[k], p.with(seg{Key: k}), out)
		}
	case list:
		for i, e := range v.Elems {
			sensitiveRefVars(e, p.with(seg{Idx: i, IsIdx: true}), out)
		}
	case scalar:
		s, ok := v.V.(string)
		if !ok || !isSensitiveResourceField(p) {
			return
		}
		for _, r := range rt.Refs(s) {
			if rp := refPath(r); len(rp) >= 2 && rp[0].Key == "variables" && !rp[1].IsIdx {
				out[rp[1].Key] = true
			}
		}
	default:
	}
}

// callDef is the value of the function name with its parameters bound.
func (in *Interp) callDef(name string, bind map[string]*Value) *Value {
	d, ok := in.funcs[name]
	if !ok {
		return Fail(unsupported + name + " is not a function")
	}
	return in.evalDef(&ctx{in: in, bind: bind, phase: phaseSelect}, d)
}

// letBool is the value of the let name, a bool. msg is the failure of it, when it fails.
func (in *Interp) letBool(name string) (b bool, msg string) {
	d, ok := in.lets[name]
	if !ok {
		return false, unsupported + name + " is not a let"
	}
	v := in.evalDef(&ctx{in: in, phase: phaseSelect}, d)
	if v.IsFail() {
		return false, v.Msg
	}
	b, _ = v.V.(bool)
	return b, ""
}

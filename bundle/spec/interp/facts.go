package interp

import (
	"context"
	pathpkg "path"
	"reflect"
	"strings"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/patchwheel"
	"github.com/databricks/cli/libs/structs/structinfo"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structtag"
)

// schemaAt is the required fields and the enum values of the config at p, from the tables Go's
// validate.Required and validate.Enum walk (libs/structs/structinfo). ok is false for a path that is
// not in the config.
func schemaAt(p path) (required, enum []string, ok bool) {
	t, ok := schemaReflectType(p)
	if !ok {
		return nil, nil, false
	}
	info := structinfo.For(t)
	for info.Kind == structinfo.KindPtr {
		info = info.Elem
	}
	for _, i := range info.Required {
		required = append(required, info.Fields[i].Key)
	}
	return required, info.Enum, true
}

// schemaFacts is schema(path) (LANG builtins): the facts of a field as a map {type, enum, required,
// sensitive, zero, tf_only}. A fact that does not hold for the field is absent. The tables are the
// repo's own: the generated required and enum fields, the sensitive fields of the resource configs and
// the Terraform-only fields.
func (in *Interp) schemaFacts(c *ctx, arg dspec.Expr) *Value {
	var p path
	if _, isThis := arg.(dspec.This); isThis {
		if !c.hasField {
			return Fail("schema of value outside a field")
		}
		p = c.field
	} else {
		v := c.eval(arg)
		if v.IsFail() {
			return v
		}
		s, ok := v.Text()
		if !ok {
			return NewMap()
		}
		p = refPath(s)
	}
	m := NewMap()
	if t := schemaType(p); t != "" {
		m.Set("type", Str(t))
	}
	if z := schemaZero(p); z != nil {
		m.Set("zero", z)
	}
	if optionalField(p) {
		m.Set("optional", Bool(true))
	}
	tag := bundleTag(p)
	if tag.Internal() {
		m.Set("internal", Bool(true))
	}
	if tag.ReadOnly() {
		m.Set("readonly", Bool(true))
	}
	if fields, vals, ok := schemaAt(p); ok {
		if len(fields) > 0 {
			m.Set("required_fields", StrList(fields))
		}
		if vals != nil {
			m.Set("enum", StrList(vals))
		}
	}
	if len(p) > 0 && !p[len(p)-1].IsIdx {
		if fields, _, ok := schemaAt(p[:len(p)-1]); ok {
			for _, f := range fields {
				if f == p[len(p)-1].Key {
					m.Set("required", Bool(true))
				}
			}
		}
	}
	if isSensitiveResourceField(p) {
		m.Set("sensitive", Bool(true))
	}
	if len(p) > 3 && p[0].Key == "resources" {
		if field, err := structpath.ParsePath(p[3:].String()); err == nil {
			if terraform_dabs_map.TerraformOnlyFields[p[1].Key].Contains(field) {
				m.Set("tf_only", Bool(true))
			}
		}
	}
	return m
}

// isSensitiveResourceField is schema(p).sensitive: p is a field of a resource that a sensitive field
// pattern of its type names (dresources/redact_config.go:79-93, IsSensitiveResourceField).
func isSensitiveResourceField(p path) bool {
	if len(p) <= 3 || p[0].Key != "resources" {
		return false
	}
	field, err := structpath.ParsePath(p[3:].String())
	if err != nil {
		return false
	}
	for _, rule := range dresources.GetResourceConfig(p[1].Key).SensitiveFields {
		if field.HasPatternPrefix(rule.Field) {
			return true
		}
	}
	return false
}

// schemaZero is the zero value of a struct field of the schema (X7: a known field without a value
// reads as its zero value): "" for a string, 0, false, an empty map or list. nil for a path that is not
// a struct field, or whose type has no zero the tree can hold (an any field).
func schemaZero(p path) *Value {
	t, isField := typeAt(p)
	if !isField {
		return nil
	}
	t = deref(t)
	if t.Kind() == reflect.Struct && nativeStringTypes[t.PkgPath()+"."+t.Name()] {
		return Str("")
	}
	switch typeName(t) {
	case "string":
		return Str("")
	case "bool":
		return Bool(false)
	case "int":
		return Int(0)
	case "float":
		return Float(0)
	case "map", "object":
		return NewMap()
	case "list":
		return &Value{K: list}
	}
	return nil
}

// fileDefs records what one file defines, for defs and file_resources: the path of every key of a map
// (a key written with an explicit null counts, LANG precise definition 11), and the resources.
func (in *Interp) fileDefs(file string, p path, v *Value) {
	if v.K != mapv {
		return
	}
	for _, k := range v.Keys {
		cp := p.with(seg{Key: k})
		in.defs[cp.String()]++
		// resources.T.K, at the root or in a target
		if n := len(cp); n >= 3 && cp[n-3].Key == "resources" && (n == 3 || (n == 5 && (cp[0].Key == "targets" || cp[0].Key == "environments"))) {
			r := NewMap()
			r.Set("group", Str(cp[n-2].Key))
			r.Set("key", Str(k))
			r.Set("path", Str(cp.String()))
			in.fileResources[file] = append(in.fileResources[file], r)
		}
		in.fileDefs(file, cp, v.Fields[k])
	}
}

// refSites is ref_sites(prefix) (LANG precise definition 7): the paths of the fields whose as-written
// string holds a reference that starts with prefix, at a segment boundary. var.X counts as
// variables.X.value. The fields of the targets and the variables.*.value copies are not sites; the
// fields of the selected target are, at the paths they are merged into.
func (in *Interp) refSites(prefix string) *Value {
	out := &Value{K: list}
	var walk func(p path, v *Value)
	walk = func(p path, v *Value) {
		switch v.K {
		case mapv:
			for _, k := range v.Keys {
				if len(p) == 0 && (k == "targets" || k == "environments") {
					continue
				}
				if len(p) == 2 && p[0].Key == "variables" && k == "value" {
					continue
				}
				walk(p.with(seg{Key: k}), v.Fields[k])
			}
		case list:
			for i, e := range v.Elems {
				walk(p.with(seg{Idx: i, IsIdx: true}), e)
			}
		case scalar:
			s, ok := v.V.(string)
			if !ok {
				return
			}
			for _, r := range rt.Refs(s) {
				name := refPath(r).String()
				if name == prefix || strings.HasPrefix(name, prefix+".") || strings.HasPrefix(name, prefix+"[") {
					out.Elems = append(out.Elems, Str(p.String()))
					return
				}
			}
		default:
		}
	}
	walk(nil, in.tree)
	if t := in.final(parsePath("bundle.target")); t.IsSet() {
		name, _ := t.Text()
		tv := in.written(path{{Key: "targets"}, {Key: name}})
		for _, k := range tv.Keys {
			walk(path{{Key: k}}, tv.Fields[k])
		}
	}
	return out
}

// refsIn is refs_in(v): the references in every string of the subtree v, as path strings, in the
// order of the tree.
func refsIn(v, out *Value) {
	switch v.K {
	case mapv:
		for _, k := range v.Keys {
			refsIn(v.Fields[k], out)
		}
	case list:
		for _, e := range v.Elems {
			refsIn(e, out)
		}
	case scalar:
		s := v.Raw
		if s == "" {
			s, _ = v.V.(string)
		}
		for _, r := range rt.Refs(s) {
			out.Elems = append(out.Elems, Str(r))
		}
	default:
	}
}

// moreBuiltins are the builtins that read the files, the schema tables, the repo's helpers or the
// running CLI. ok is false for a name that is not one of them.
func (in *Interp) moreBuiltins(name string, arg func(int) *Value) (*Value, bool) {
	switch name {
	case "segments":
		s := strOf(arg(0))
		if rs := rt.Refs(s); len(rs) > 0 {
			s = rs[0]
		}
		out := &Value{K: list}
		for _, sg := range parsePath(s) {
			if sg.IsIdx {
				out.Elems = append(out.Elems, Int(int64(sg.Idx)))
			} else {
				out.Elems = append(out.Elems, Str(sg.Key))
			}
		}
		return out, true
	case "sum":
		var n int64
		for _, e := range arg(0).Elems {
			i, _ := e.V.(int64)
			n += i
		}
		return Int(n), true
	case "count":
		return Int(int64(len(arg(0).Elems))), true
	case "cli_version":
		return Str(in.cliVersion()), true
	case "script_exit":
		// LANG precise definition 13: a hook is not run while restricted execution is set
		if _, ok := in.inputs.Env["DATABRICKS_BUNDLE_RESTRICTED_CODE_EXECUTION"]; ok {
			return Fail("running scripts is not allowed when DATABRICKS_BUNDLE_RESTRICTED_CODE_EXECUTION is set"), true
		}
		if in.inputs.ScriptExit == nil {
			return nil, false
		}
		if status, ok := in.inputs.ScriptExit[strOf(arg(0))]; ok {
			return Int(int64(status)), true
		}
		return Abs, true
	case "cli_is_dev":
		// verify_cli_version.go: the prerelease of the version is exactly "dev"
		_, pre, _ := strings.Cut(in.cliVersion(), "-")
		pre, _, _ = strings.Cut(pre, "+")
		return Bool(pre == "dev"), true
	case "command":
		return nonEmptyStr(in.inputs.Command), true
	case "defs":
		p := refPath(strOf(arg(0)))
		n := in.defs[p.String()]
		if in.stage != StageLoad && !underTargets(p) {
			// after the load a key written in the section of the selected target is a place of the path too
			if t, ok := in.final(parsePath("bundle.target")).Text(); ok && t != "" {
				for _, name := range []string{"targets", "environments"} {
					n += in.defs[append(path{{Key: name}, {Key: t}}, p...).String()]
				}
			}
		}
		return Int(int64(n)), true
	case "file_resources":
		return &Value{K: list, Elems: in.fileResources[strOf(arg(0))]}, true
	case "ref_sites":
		return in.refSites(strOf(arg(0))), true
	case "refs_in":
		out := &Value{K: list}
		refsIn(arg(0), out)
		return out, true
	case "valid_glob":
		_, err := pathpkg.Match(strOf(arg(0)), "")
		return Bool(err == nil), true
	case "latest_wheels":
		var paths []string
		for _, e := range arg(0).Elems {
			paths = append(paths, strOf(e))
		}
		// The helper logs with its context and nothing else; an evaluation has none to give it.
		return slashList(patchwheel.FilterLatestWheels(context.TODO(), paths)), true
	}
	return nil, false
}

// optionalField reports whether p is a struct field of the config whose JSON tag has omitempty or
// omitzero: a field Go does not send when it is empty (libs/dyn/convert/struct_info.go ForceEmpty). A
// map value and a list element are not struct fields.
func optionalField(p path) bool {
	f, ok := structFieldAt(p)
	if !ok {
		return false
	}
	_, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
	for o := range strings.SplitSeq(opts, ",") {
		if o == "omitempty" || o == "omitzero" {
			return true
		}
	}
	return false
}

// structFieldAt is the struct field of the config at p, as the decoder finds it (a promoted field of an
// embedded struct is shadowed by one of the struct itself); ok is false for a map value, a list element
// and a path that is not in the config.
func structFieldAt(p path) (reflect.StructField, bool) {
	if len(p) == 0 || p[len(p)-1].IsIdx {
		return reflect.StructField{}, false
	}
	t, _ := typeAt(p[:len(p)-1])
	t = deref(t)
	if t.Kind() != reflect.Struct {
		return reflect.StructField{}, false
	}
	return jsonField(t, p[len(p)-1].Key)
}

// bundleTag is the bundle tag of the struct field at p: internal (the CLI sets the field) and readonly
// (the configuration does not set it), libs/structs/structtag. Empty for a path that is no struct field.
func bundleTag(p path) structtag.BundleTag {
	f, ok := structFieldAt(p)
	if !ok {
		return ""
	}
	return structtag.BundleTag(f.Tag.Get("bundle"))
}

// declaredField is the struct field of the config at p and whether the struct that declares it records
// what was written in its ForceSendFields (libs/dyn/convert/to_typed.go:112-123). The fields of an
// embedded struct are governed by that struct's own ForceSendFields. ok is false for a map value, a
// list element and a path that is not in the config.
func declaredField(p path) (f reflect.StructField, recorded, ok bool) {
	if len(p) == 0 || p[len(p)-1].IsIdx {
		return f, false, false
	}
	t, _ := typeAt(p[:len(p)-1])
	t = deref(t)
	if t.Kind() != reflect.Struct {
		return f, false, false
	}
	queue := []reflect.Type{t}
	for i := 0; i < len(queue); i++ {
		st := queue[i]
		fsf, has := st.FieldByName("ForceSendFields")
		for sf := range st.Fields() {
			if sf.Anonymous && deref(sf.Type).Kind() == reflect.Struct && sf.Tag.Get("json") == "" {
				queue = append(queue, deref(sf.Type))
				continue
			}
			if name, _, _ := strings.Cut(sf.Tag.Get("json"), ","); name == p[len(p)-1].Key {
				return sf, has && len(fsf.Index) == 1, true
			}
		}
	}
	return f, false, false
}

// keepsZero reports whether a zero scalar a file wrote at p stays a value after the load (spec §4, the
// presence table). Go converts its typed config back to the tree after every step, and a zero is then
// kept only when something records that it was written (libs/dyn/convert/from_typed.go:147, 169): the
// field has no omitempty, or the struct that declares it has ForceSendFields, or the field is a
// pointer or of any type. A map value and a list element are always kept.
func keepsZero(p path) bool {
	f, recorded, ok := declaredField(p)
	if !ok || recorded || f.Type.Kind() == reflect.Pointer || f.Type.Kind() == reflect.Interface {
		return true
	}
	return !optionalField(p)
}

// nullIsEmptyBlock reports whether a null a file wrote at p is an empty block after the load: a struct
// field that is no pointer, in a struct that records the written key (from_typed.go:176-184).
func nullIsEmptyBlock(p path) bool {
	f, recorded, ok := declaredField(p)
	return ok && recorded && f.Type.Kind() == reflect.Struct
}

// settleWritten gives the merged tree the presence the old pipeline has after its load (spec §4, the
// presence table): a zero scalar in a field that does not keep one is removed, and a null in a struct
// field that records it becomes an empty block. It runs once, on the merged tree: a zero of a later
// file has replaced the earlier value by then.
func settleWritten(p path, v *Value) {
	switch v.K {
	case mapv:
		for _, k := range append([]string(nil), v.Keys...) {
			c := v.Fields[k]
			cp := p.with(seg{Key: k})
			switch {
			case c.K == scalar && c.Raw == "" && isZeroScalar(c) && !keepsZero(cp):
				v.Delete(k)
			case c.K == absent && c.Null && nullIsEmptyBlock(cp):
				v.Set(k, &Value{K: mapv, Fields: map[string]*Value{}, Loc: c.Loc, KeyLoc: c.KeyLoc})
			default:
				settleWritten(cp, c)
			}
		}
	case list:
		for i, c := range v.Elems {
			settleWritten(p.with(seg{IsIdx: true, Idx: i}), c)
		}
	case absent, scalar, failure:
	}
}

// isZeroScalar reports whether a scalar is the zero of its kind: "", false, 0.
func isZeroScalar(v *Value) bool {
	switch x := v.V.(type) {
	case string:
		return x == ""
	case bool:
		return !x
	case int64:
		return x == 0
	case float64:
		return x == 0
	}
	return false
}

// cliVersion is the version of the CLI of the run: the input, else the version of the build.
func (in *Interp) cliVersion() string {
	if in.inputs.CLIVersion != "" {
		return in.inputs.CLIVersion
	}
	return build.GetInfo().Version
}

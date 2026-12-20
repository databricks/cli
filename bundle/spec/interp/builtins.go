package interp

import (
	"encoding/base64"
	"encoding/json"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Masterminds/semver/v3"
	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/rt"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// unsupported is the failure of a builtin or effect the interpreter does not model yet. A field that
// depends on one is left out of the output and counted, not reported as a difference.
const unsupported = "unsupported: "

// effectNames are the values an effect provides under a bare name (LANG §6): the git repository,
// the resolved host and the current user.
var effectNames = map[string]bool{"git": true, "host": true, "user": true}

func (in *Interp) isEffect(n string) bool { return effectNames[n] }

// effectValue is a bare effect name. git and user are maps of their fields; an empty field is absent.
func (in *Interp) effectValue(n string) (*Value, bool) {
	switch n {
	case "host":
		return nonEmptyStr(in.inputs.Host), true
	case "git":
		if in.inputs.Git == nil {
			return Abs, true
		}
		m := NewMap()
		m.Set("worktree", nonEmptyStr(rt.SlashPath(in.inputs.Git.Worktree)))
		m.Set("branch", nonEmptyStr(in.inputs.Git.Branch))
		m.Set("commit", nonEmptyStr(in.inputs.Git.Commit))
		m.Set("origin_url", nonEmptyStr(in.inputs.Git.OriginURL))
		return m, true
	case "user":
		if in.inputs.User == nil {
			return Abs, true
		}
		m := NewMap()
		m.Set("user_name", nonEmptyStr(in.inputs.User.UserName))
		m.Set("display_name", nonEmptyStr(in.inputs.User.DisplayName))
		return m, true
	}
	return nil, false
}

// nonEmptyStr is a written string: "" is absent.
func nonEmptyStr(s string) *Value {
	if s == "" {
		return Abs
	}
	return Str(s)
}

// strArg reads a string argument. ok is false for absent (the caller decides) and for a failure,
// which the caller returns as is.
func strArg(v *Value) (string, bool) {
	s, ok := v.V.(string)
	return s, ok && v.K == scalar
}

// builtin evaluates a builtin call. Arguments are evaluated here, so that a builtin may stop early.
func (in *Interp) builtin(c *ctx, name string, argExprs []dspec.Expr) *Value {
	args := make([]*Value, len(argExprs))
	// The first-set and path-of arguments are not evaluated eagerly; every other builtin is strict.
	if name == "keys" || name == "len" {
		if v, ok := in.keySetArg(c, argExprs[0]); ok {
			return in.keyBuiltin(name, v)
		}
	}
	if name != "first_set" && name != "is_set" && name != "failed" && name != "reason" && name != "fail" {
		for i, a := range argExprs {
			args[i] = c.eval(a)
			if args[i].IsFail() && name != "first_set" {
				return args[i]
			}
		}
	}
	arg := func(i int) *Value {
		if i < len(args) && args[i] != nil {
			return args[i]
		}
		return Abs
	}
	switch name {
	case "is_set":
		v := c.eval(argExprs[0])
		if v.IsFail() {
			return v
		}
		return Bool(v.IsSet())
	case "failed":
		return Bool(c.eval(argExprs[0]).IsFail())
	case "reason":
		v := c.eval(argExprs[0])
		if v.IsFail() {
			return Str(v.Msg)
		}
		return Abs
	case "fail":
		msg, _ := strArg(c.eval(argExprs[0]))
		return Fail(msg)
	case "first_set":
		for _, a := range argExprs {
			v := c.eval(a)
			if v.IsFail() {
				return v
			}
			if v.IsSet() {
				return v
			}
		}
		return Abs
	case "first_filled":
		for _, a := range argExprs {
			v := c.eval(a)
			if v.IsFail() {
				return v
			}
			if s, ok := v.Text(); ok && s != "" {
				return v
			}
		}
		return Abs
	case "len":
		switch v := arg(0); v.K {
		case list:
			return Int(int64(len(v.Elems)))
		case mapv:
			return Int(int64(len(v.Keys)))
		case scalar:
			s, _ := strArg(v)
			return Int(int64(len([]rune(s))))
		case absent:
			return Int(0)
		default:
		}
		return Fail("len of " + arg(0).String())
	case "keys":
		out := &Value{K: list}
		if v := arg(0); v.K == mapv {
			for _, k := range v.Keys {
				out.Elems = append(out.Elems, Str(k))
			}
		}
		return out
	case "values":
		out := &Value{K: list}
		if v := arg(0); v.K == mapv {
			for _, k := range v.Keys {
				out.Elems = append(out.Elems, v.Fields[k])
			}
		}
		return out
	case "flag":
		if s, _ := strArg(arg(0)); s == "target" && in.inputs.Target != "" {
			return Str(in.inputs.Target)
		}
		return Abs
	case "env":
		s, _ := strArg(arg(0))
		if v, ok := in.inputs.Env[s]; ok {
			return Str(v)
		}
		return Abs
	case "is_map":
		return Bool(arg(0).K == mapv)
	case "is_list":
		return Bool(arg(0).K == list)
	case "is_string":
		_, ok := arg(0).V.(string)
		return Bool(ok && arg(0).K == scalar)
	case "is_kind":
		return Bool(isKind(arg(0), strOf(arg(1))))
	case "type_of":
		return Str(typeOf(arg(0)))
	case "text":
		return textOf(arg(0))
	case "to_json":
		b, err := json.Marshal(toGo(arg(0)))
		if err != nil {
			return Fail(err.Error())
		}
		return Str(string(b))
	case "from_json":
		s, ok := strArg(arg(0))
		if !ok {
			return Fail("from_json needs a string")
		}
		var x any
		if err := json.Unmarshal([]byte(s), &x); err != nil {
			return Fail("not JSON: " + err.Error())
		}
		if x == nil {
			return Abs
		}
		return fromGo(x)
	case "parse":
		s, _ := strArg(arg(0))
		switch strOf(arg(1)) {
		case "bool":
			if b, err := strconv.ParseBool(s); err == nil {
				return Bool(b)
			}
		case "int":
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return Int(n)
			}
		case "float":
			if f, err := strconv.ParseFloat(s, 64); err == nil {
				return Float(f)
			}
		}
		return Abs
	case "has_ref":
		s, ok := strArg(arg(0))
		return Bool(ok && len(rt.Refs(s)) > 0)
	case "is_pure_ref":
		s, ok := strArg(arg(0))
		return Bool(ok && rt.IsPure(s))
	case "refs":
		s, _ := strArg(arg(0))
		return StrList(rt.Refs(s))
	case "lit":
		s, ok := strArg(arg(0))
		if !ok {
			return Abs
		}
		if len(rt.Refs(s)) > 0 {
			return Abs
		}
		return Str(s)
	case "under":
		return Bool(under(strOf(arg(0)), strOf(arg(1))))
	case "is_abs":
		s, _ := strArg(arg(0))
		return Bool(pathpkg.IsAbs(s))
	case "abs":
		// A relative path is relative to the bundle folder: the spec's working directory. The result is
		// a slash path, as every path of an expression is (rt.SlashPath).
		p := strOf(arg(0))
		if !filepath.IsAbs(p) {
			p = filepath.Join(in.dir, p)
		}
		return Str(rt.SlashPath(filepath.Clean(p)))
	case "exists":
		_, err := os.Stat(strOf(arg(0)))
		return Bool(err == nil)
	case "dir":
		return Str(pathpkg.Dir(strOf(arg(0))))
	case "base":
		return Str(pathpkg.Base(strOf(arg(0))))
	case "slash":
		return Str(filepath.ToSlash(strOf(arg(0))))
	case "rel":
		r, err := filepath.Rel(strOf(arg(0)), strOf(arg(1)))
		if err != nil {
			return Fail(err.Error())
		}
		return Str(filepath.ToSlash(r))
	case "path_join":
		return Str(pathJoin(strOf(arg(0)), strOf(arg(1))))
	case "strip_ext":
		s := strOf(arg(0))
		return Str(s[:len(s)-len(filepath.Ext(s))])
	case "ancestors":
		out := &Value{K: list}
		for d := pathpkg.Dir(strOf(arg(0))); ; d = pathpkg.Dir(d) {
			out.Elems = append(out.Elems, Str(d))
			if d == "/" || d == "." || d == "" {
				break
			}
		}
		return out
	case "file_of":
		if v := arg(0); v.Loc.File != "" && !v.Null {
			return Str(rt.SlashPath(v.Loc.File))
		}
		return Abs
	case "stat":
		return statOf(strOf(arg(0)))
	case "read":
		if s, ok := strArg(arg(0)); ok {
			b, err := os.ReadFile(s)
			if err != nil {
				return Fail(err.Error())
			}
			return Str(string(b))
		}
		return Abs
	case "glob":
		if s, ok := strArg(arg(0)); ok {
			m, err := filepath.Glob(s)
			if err != nil {
				return Fail(err.Error())
			}
			slices.Sort(m)
			return StrList(m)
		}
		return Abs
	case "escape_glob":
		return Str(escapeGlob(strOf(arg(0))))
	case "glob_in":
		return globIn(strOf(arg(0)), strOf(arg(1)))
	case "match_entry":
		dir, e := strOf(arg(0)), strOf(arg(1))
		if statOf(filepath.Join(dir, e)).V == "file" {
			return StrList([]string{pathpkg.Clean(filepath.Join(dir, e))})
		}
		return globIn(dir, e)
	case "contains":
		s, ok := strArg(arg(0))
		if !ok {
			return Abs
		}
		return Bool(strings.Contains(s, strOf(arg(1))))
	case "starts_with":
		return Bool(strings.HasPrefix(strOf(arg(0)), strOf(arg(1))))
	case "ends_with":
		return Bool(strings.HasSuffix(strOf(arg(0)), strOf(arg(1))))
	case "matches":
		re, err := regexp.Compile(strOf(arg(1)))
		if err != nil {
			return Fail(err.Error())
		}
		return Bool(re.MatchString(strOf(arg(0))))
	case "replace":
		re, err := regexp.Compile(strOf(arg(1)))
		if err != nil {
			return Fail(err.Error())
		}
		return Str(re.ReplaceAllString(strOf(arg(0)), strOf(arg(2))))
	case "trim":
		return Str(strings.Trim(strOf(arg(0)), strOf(arg(1))))
	case "lower":
		return Str(strings.ToLower(strOf(arg(0))))
	case "upper":
		return Str(strings.ToUpper(strOf(arg(0))))
	case "split":
		return StrList(strings.Split(strOf(arg(0)), strOf(arg(1))))
	case "join":
		var parts []string
		for _, e := range arg(0).Elems {
			parts = append(parts, strOf(e))
		}
		return Str(strings.Join(parts, strOf(arg(1))))
	case "base64":
		return Str(base64.StdEncoding.EncodeToString([]byte(strOf(arg(0)))))
	case "strip_marks":
		return Str(stripMarks(strOf(arg(0))))
	case "satisfies":
		v, err := semver.NewVersion(strOf(arg(0)))
		if err != nil {
			return Fail(err.Error())
		}
		cons, err := semver.NewConstraint(strOf(arg(1)))
		if err != nil {
			return Fail(err.Error())
		}
		return Bool(cons.Check(v))
	case "version":
		return versionOf(strOf(arg(0)))
	case "min", "max":
		return minMax(name, args)
	case "sort":
		return sortValues(arg(0))
	case "unique":
		out := &Value{K: list}
		seen := map[string]bool{}
		for _, x := range arg(0).Elems {
			if k := x.String(); !seen[k] {
				seen[k] = true
				out.Elems = append(out.Elems, x)
			}
		}
		return out
	case "flatten":
		out := &Value{K: list}
		for _, x := range arg(0).Elems {
			if x.K == list {
				out.Elems = append(out.Elems, x.Elems...)
			}
		}
		return out
	case "to_map":
		out := NewMap()
		for _, p := range arg(0).Elems {
			if p.K == list && len(p.Elems) == 2 {
				out.Set(strOf(p.Elems[0]), p.Elems[1])
			}
		}
		return out
	case "at":
		s, _ := strArg(arg(0))
		if rs := rt.Refs(s); len(rs) == 1 {
			s = rs[0]
		}
		return c.pathValue(parsePath(s))
	case "merge":
		p := path(nil)
		if c.hasField {
			p = c.field
		}
		return in.merge(p, arg(0), arg(1))
	case "schema":
		return in.schemaFacts(c, argExprs[0])
	}
	// Builtins that need the workspace, the Terraform schema, or a value the interpreter does not
	// model yet (cli_version, command, lookup, cluster_get, list_by_name, script_exit, defs,
	// file_resources, latest_wheels, count, sum, ref_sites, refs_in, valid_glob) end here.
	return Fail(unsupported + "builtin " + name)
}

// strOf reads a string or the text of a scalar; "" otherwise. Builtins over strings treat an absent
// argument as "" only where the caller tests it first.
func strOf(v *Value) string {
	if s, ok := v.Text(); ok {
		return s
	}
	return ""
}

func isKind(v *Value, k string) bool {
	switch k {
	case "string":
		_, ok := v.V.(string)
		return v.K == scalar && ok
	case "bool":
		_, ok := v.V.(bool)
		return v.K == scalar && ok
	case "int":
		_, ok := v.V.(int64)
		return v.K == scalar && ok
	case "float":
		_, ok := v.V.(float64)
		return v.K == scalar && ok
	case "map":
		return v.K == mapv
	case "list":
		return v.K == list
	}
	return false
}

func typeOf(v *Value) string {
	switch v.K {
	case scalar:
		switch v.V.(type) {
		case string:
			return "string"
		case bool:
			return "bool"
		case int64:
			return "int"
		}
		return "float"
	case list:
		return "list"
	case mapv:
		return "map"
	case failure:
		return "failure"
	default:
	}
	return "absent"
}

// textOf is LANG text(v): a scalar as it is, a map and a list as JSON with sorted keys.
func textOf(v *Value) *Value {
	if v.IsFail() {
		return v
	}
	if s, ok := v.Text(); ok {
		return Str(s)
	}
	if v.K == absent {
		return Abs
	}
	b, _ := json.Marshal(toGo(v))
	return Str(string(b))
}

// toGo converts a value to plain Go data for JSON; json.Marshal sorts the map keys.
func toGo(v *Value) any {
	switch v.K {
	case scalar:
		return v.V
	case list:
		out := make([]any, len(v.Elems))
		for i, e := range v.Elems {
			out[i] = toGo(e)
		}
		return out
	case mapv:
		out := map[string]any{}
		for _, k := range v.Keys {
			out[k] = toGo(v.Fields[k])
		}
		return out
	default:
	}
	return nil
}

// fromGo converts JSON data to a value. Numbers that are whole are ints.
func fromGo(x any) *Value {
	switch x := x.(type) {
	case string:
		return Str(x)
	case bool:
		return Bool(x)
	case float64:
		if x == float64(int64(x)) {
			return Int(int64(x))
		}
		return Float(x)
	case []any:
		out := &Value{K: list}
		for _, e := range x {
			out.Elems = append(out.Elems, fromGo(e))
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := NewMap()
		for _, k := range keys {
			out.Set(k, fromGo(x[k]))
		}
		return out
	}
	return Abs
}

func under(p, dir string) bool {
	if dir == "" {
		return false
	}
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// pathJoin is Go path.Join of a and b, without cleaning "." and "..".
func pathJoin(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return strings.TrimRight(a, "/") + "/" + strings.TrimLeft(b, "/")
}

// statOf is LANG stat(p): absent, file, notebook or dir. A file is a notebook when it is a notebook
// source (the first line of a Databricks source file, or an ipynb file). Symlinks are followed.
func statOf(p string) *Value {
	fi, err := os.Stat(p)
	if err != nil {
		return Str("absent")
	}
	if fi.IsDir() {
		return Str("dir")
	}
	if strings.HasSuffix(p, ".ipynb") {
		return Str("notebook")
	}
	if b, err := os.ReadFile(p); err == nil && strings.HasPrefix(string(b), "# Databricks notebook source") {
		return Str("notebook")
	}
	return Str("file")
}

// escapeGlob is LANG escape_glob: the four characters filepath.Match treats as special are bracketed.
func escapeGlob(s string) string {
	r := strings.NewReplacer(`[`, `[[]`, `\`, `[\\]`, `*`, `[*]`, `?`, `[?]`)
	return r.Replace(s)
}

// globIn is LANG glob_in(dir, p): the sorted absolute matches of p under the literal folder dir.
func globIn(dir, p string) *Value {
	m, err := filepath.Glob(escapeGlob(dir) + "/" + p)
	if err != nil {
		return Fail(err.Error())
	}
	return slashList(m)
}

// slashList is a list of paths of this machine as slash paths, sorted.
func slashList(paths []string) *Value {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = rt.SlashPath(p)
	}
	slices.Sort(out)
	return StrList(out)
}

// stripMarks is LANG strip_marks: NFC of the text without combining marks (precise definitions 4).
func stripMarks(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		return s
	}
	return out
}

// versionOf is LANG version(s): the longest prefix of dot-separated decimal components (precise
// definitions 5).
func versionOf(s string) *Value {
	out := &Value{K: list}
	for part := range strings.SplitSeq(s, ".") {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			break
		}
		out.Elems = append(out.Elems, Int(n))
	}
	return out
}

func minMax(name string, args []*Value) *Value {
	var best *Value
	for _, a := range args {
		if a.K != scalar {
			return Fail(name + " needs numbers")
		}
		if best == nil {
			best = a
			continue
		}
		c, ok := compare(a, best)
		if !ok {
			return Fail(name + " needs numbers")
		}
		if (name == "min" && c < 0) || (name == "max" && c > 0) {
			best = a
		}
	}
	if best == nil {
		return Abs
	}
	return best
}

func sortValues(xs *Value) *Value {
	if xs.K != list {
		return Abs
	}
	out := &Value{K: list, Elems: append([]*Value(nil), xs.Elems...)}
	slices.SortStableFunc(out.Elems, func(a, b *Value) int {
		if c, ok := compare(a, b); ok {
			return c
		}
		return 0
	})
	return out
}

// schemaFacts is schema(path) (LANG builtins): a map of the facts. Only type is modeled here, so the
// other facts are absent (the field is not in the map), and a rule that reads one stays unsupported.
func (in *Interp) schemaFacts(c *ctx, arg dspec.Expr) *Value {
	var p path
	if _, isThis := arg.(dspec.This); isThis {
		if !c.hasField {
			return Fail(unsupported + "schema of . outside a field")
		}
		p = c.field
	} else {
		s, ok := c.eval(arg).Text()
		if !ok {
			return Fail(unsupported + "schema of a value")
		}
		p = parsePath(s)
	}
	m := NewMap()
	if t := schemaType(p); t != "" {
		m.Set("type", Str(t))
	}
	return m
}

// merge is the kernel merge of spec §4 (N1, N2, N6 for maps and scalars; lists by merge class).
func (in *Interp) merge(p path, a, b *Value) *Value {
	if a.IsFail() {
		return a
	}
	if b.IsFail() {
		return b
	}
	if a.K == absent {
		return b
	}
	if b.K == absent {
		return a
	}
	if a.K == mapv && b.K == mapv {
		out := NewMap()
		for _, k := range a.Keys {
			out.Set(k, a.Fields[k])
		}
		for _, k := range b.Keys {
			if x, ok := out.Fields[k]; ok {
				out.Set(k, in.merge(p.with(seg{Key: k}), x, b.Fields[k]))
			} else {
				out.Set(k, b.Fields[k])
			}
		}
		return out
	}
	if a.K == list && b.K == list {
		return in.mergeLists(p, a, b)
	}
	if a.K == scalar && b.K == scalar {
		return b
	}
	return Fail("merge of " + typeOf(a) + " and " + typeOf(b))
}

// mergeLists is N2: lists merge by the class of their path (merge_class, a let of the spec). The
// keyed classes merge equal keys in place; set appends the elements not already present; append
// keeps both lists.
func (in *Interp) mergeLists(p path, a, b *Value) *Value {
	class := in.mergeClassOf(p)
	out := &Value{K: list, Loc: a.Loc, Elems: append([]*Value(nil), a.Elems...)}
	switch {
	case strings.HasPrefix(class, "keyed(") && in.stage != engine.StageInit:
		// Go folds the elements of one key in Initialize (MergeJobClusters and the like); the load and
		// the target merge append.
		out.Elems = append(out.Elems, b.Elems...)
	case strings.HasPrefix(class, "keyed("):
		key := strings.TrimSuffix(strings.TrimPrefix(class, "keyed("), ")")
		out.Elems = nil
		for _, x := range append(append([]*Value(nil), a.Elems...), b.Elems...) {
			k := elemKey(x, key)
			merged := false
			for i, y := range out.Elems {
				if elemKey(y, key) == k {
					out.Elems[i] = in.merge(p, y, x)
					merged = true
					break
				}
			}
			if !merged {
				out.Elems = append(out.Elems, x)
			}
		}
	case class == "set":
		for _, x := range b.Elems {
			dup := false
			for _, y := range out.Elems {
				if Equal(x, y) {
					dup = true
					break
				}
			}
			if !dup {
				out.Elems = append(out.Elems, x)
			}
		}
	default:
		out.Elems = append(out.Elems, b.Elems...)
	}
	return out
}

// elemKey is the value of the key field of a list element, "" when it has none (N4). A cluster label
// is compared in lower case, and a cluster without one is the "default" cluster.
func elemKey(x *Value, key string) string {
	if x.K != mapv {
		return ""
	}
	s, _ := x.Get(key).Text()
	if key == "label" {
		if s == "" {
			return "default"
		}
		return strings.ToLower(s)
	}
	return s
}

// foldKeyed folds the elements of one key in every keyed list of a tree (N5), as the merge of a list
// with an empty one does.
func (in *Interp) foldKeyed(p path, v *Value) *Value {
	switch v.K {
	case mapv:
		for _, k := range v.Keys {
			v.Fields[k] = in.foldKeyed(p.with(seg{Key: k}), v.Fields[k])
		}
	case list:
		for i, e := range v.Elems {
			v.Elems[i] = in.foldKeyed(p.with(seg{Idx: i, IsIdx: true}), e)
		}
		if strings.HasPrefix(in.mergeClassOf(p), "keyed(") {
			return in.mergeLists(p, v, &Value{K: list})
		}
	default:
	}
	return v
}

// mergeClassOf is the merge class of a path from the spec's merge_class let: the class of the first
// entry whose pattern matches the dotted path. Absent a match the class is "append".
func (in *Interp) mergeClassOf(p path) string {
	d, ok := in.lets["merge_class"]
	if !ok {
		return "append"
	}
	ex, err := in.parse(d.Expr)
	if err != nil {
		return "append"
	}
	table := (&ctx{in: in}).eval(ex)
	for _, row := range table.Elems {
		if row.K != list || len(row.Elems) != 2 {
			continue
		}
		re, _ := row.Elems[0].Text()
		class, _ := row.Elems[1].Text()
		// The table names the lists of a resource by its type (jobs.j.tasks), without "resources.".
		if regexp.MustCompile(re).MatchString(strings.TrimPrefix(p.String(), "resources.")) {
			return class
		}
	}
	return "append"
}

// keySetArg is the value a keys or len call reads when its argument is a path: the input layer of the
// map, whose keys the files and the defaults give. The final children are not read, so a rule that
// counts the targets does not depend on the rules of the targets. ok is false for other arguments.
func (in *Interp) keySetArg(c *ctx, e dspec.Expr) (*Value, bool) {
	p, isPath, _ := c.refPath(e)
	if !isPath {
		return nil, false
	}
	return in.layerOf(p).v, true
}

// keyBuiltin is keys or len of a value: a map's keys in order, or the number of a list's elements or
// a map's keys. An absent value has no keys.
func (in *Interp) keyBuiltin(name string, v *Value) *Value {
	if name == "len" {
		switch v.K {
		case list:
			return Int(int64(len(v.Elems)))
		case mapv:
			return Int(int64(len(v.Keys)))
		case absent:
			return Int(0)
		case scalar, failure:
		}
		return Fail("len of " + v.String())
	}
	out := &Value{K: list}
	if v.K == mapv {
		for _, k := range v.Keys {
			out.Elems = append(out.Elems, Str(k))
		}
	}
	return out
}

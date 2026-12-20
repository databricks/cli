package interp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Masterminds/semver/v3"
	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/notebook"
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
		switch s, _ := strArg(arg(0)); {
		case s == "target":
			return nonEmptyStr(in.inputs.Target)
		case s == "var" && len(in.inputs.Vars) > 0:
			return StrList(in.inputs.Vars)
		default:
			if v, ok := in.inputs.Flags[s]; ok {
				return Str(v)
			}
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
		// The second argument is the file the text was read from: a failure then has the loader's text.
		v, err := parseJSON(s, strOf(arg(1)))
		if err != nil {
			return Fail(err.Error())
		}
		return v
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
		// A relative path is relative to the bundle folder (to the working directory while the bundle
		// folder is being found, L1). The result is a slash path, as every path of an expression is.
		return Str(absPath(in.dir, strOf(arg(0)), in.windows))
	case "is_os_abs":
		s, _ := strArg(arg(0))
		return Bool(osAbs(s, in.windows))
	case "exists":
		_, err := os.Stat(strOf(arg(0)))
		return Bool(err == nil)
	case "dir":
		return Str(pathpkg.Dir(strOf(arg(0))))
	case "base":
		return Str(pathpkg.Base(strOf(arg(0))))
	case "slash":
		return Str(osSlash(strOf(arg(0)), in.windows))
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
	case "loc":
		// the place a value is written, as Go prints a location (libs/dyn/location.go String)
		if v := arg(0); v.Loc.File != "" {
			return Str(fmt.Sprintf("%s:%d:%d", v.Loc.File, v.Loc.Line, v.Loc.Col))
		}
		return Abs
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
			// filepath.Glob gives a match with the separators of the OS and a pattern without a
			// wildcard as it was written: both are slash paths here, as every path of an expression
			return slashList(m)
		}
		return Abs
	case "os":
		if in.windows {
			return Str("windows")
		}
		return Str(runtime.GOOS)
	case "escape_glob":
		return Str(escapeGlob(strOf(arg(0))))
	case "glob_in":
		return globIn(strOf(arg(0)), strOf(arg(1)))
	case "match_entry":
		dir, e := strOf(arg(0)), strOf(arg(1))
		if statOf(filepath.Join(dir, e)).V == "file" {
			return StrList([]string{rt.SlashPath(pathpkg.Clean(filepath.Join(dir, e)))})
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
	case "byte_len":
		return Int(int64(len(strOf(arg(0)))))
	case "content_type":
		return Str(http.DetectContentType([]byte(strOf(arg(0)))))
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
	if v, ok := in.moreBuiltins(name, arg); ok {
		return v
	}
	// The builtins that need the workspace or run a command (cluster_get, list_by_name, script_exit)
	// end here: the harness has no fake for them.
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

// statOf is LANG stat(p): absent, file, notebook or dir. A file is a notebook when libs/notebook detects
// it as one (a Jupyter file, or a source file whose first line is the notebook header of its language).
// Symlinks are followed.
func statOf(p string) *Value {
	fi, err := os.Stat(p)
	if err != nil {
		return Str("absent")
	}
	if fi.IsDir() {
		return Str("dir")
	}
	if nb, _, err := notebook.Detect(filepath.FromSlash(p)); err == nil && nb {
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
		// N6: the result keeps the location of a
		out := NewMap()
		out.Loc, out.KeyLoc = a.Loc, a.KeyLoc
		for _, k := range a.Keys {
			out.Set(k, a.Fields[k])
		}
		for _, k := range b.Keys {
			if x, ok := out.Fields[k]; ok {
				m := in.merge(p.with(seg{Key: k}), x, b.Fields[k])
				if m.IsFail() {
					return m
				}
				out.Set(k, m)
			} else {
				out.Set(k, b.Fields[k])
			}
		}
		return out
	}
	if a.K == list && b.K == list {
		return in.mergeLists(p, a, b)
	}
	if a.K == scalar && b.K == scalar && mergeKind(a) == mergeKind(b) {
		// N6: a scalar keeps b's location; a value of b that no file wrote keeps the location of a
		if b.Loc.File == "" && a.Loc.File != "" {
			c := *b
			c.Loc = a.Loc
			return &c
		}
		return b
	}
	return Fail("cannot merge " + mergeKind(a) + " with " + mergeKind(b))
}

// mergeKind is the kind of a value as Go's merge names it in its error (libs/dyn/kind.go).
func mergeKind(v *Value) string {
	switch v.K {
	case mapv:
		return "map"
	case list:
		return "sequence"
	case scalar:
		switch v.V.(type) {
		case string:
			return "string"
		case bool:
			return "bool"
		case int64:
			return "int"
		case float64:
			return "float"
		}
	case absent, failure:
	}
	return "nil"
}

// mergeLists is N2: lists merge by the class of their path (merge_class, a let of the spec). set
// appends the elements not already present; every other class keeps both lists. The elements of one
// key of a keyed list are folded later, when the list is read (foldKeyed): Go folds them in Initialize,
// after it resolved the references of the resources, so a key may be written as a reference.
func (in *Interp) mergeLists(p path, a, b *Value) *Value {
	out := &Value{K: list, Loc: a.Loc, Elems: append([]*Value(nil), a.Elems...)}
	if in.mergeClassOf(p) != "set" {
		out.Elems = append(out.Elems, b.Elems...)
		return out
	}
	for _, x := range b.Elems {
		dup := false
		for _, y := range out.Elems {
			if Equal(x, y) {
				dup = true
				break
			}
		}
		if dup {
			// N3 set: the exact duplicate is not appended
			in.Marks["Δ3"]++
			continue
		}
		out.Elems = append(out.Elems, x)
	}
	return out
}

// foldKeyed folds the elements of one key of a keyed list (N3, N5): the first one stays in its place
// and the later ones are merged into it. The key is compared after its references are resolved.
func (in *Interp) foldKeyed(p path, l *Value) *Value {
	class := in.mergeClassOf(p)
	if l.K != list || !strings.HasPrefix(class, "keyed(") {
		return l
	}
	key := strings.TrimSuffix(strings.TrimPrefix(class, "keyed("), ")")
	out := &Value{K: list, Loc: l.Loc}
	var keys []string
	for _, x := range l.Elems {
		k := in.elemKey(p, x, key)
		merged := false
		for i := range out.Elems {
			if keys[i] == k {
				// the lists of the element merge by their own class (the privileges of a grant are a set)
				at := p.with(seg{IsIdx: true, Idx: i})
				m := in.merge(at, out.Elems[i], x)
				if m.IsFail() {
					// Go folds after it resolved the references of the resources (N3), so a block
					// written as one whole reference is merged as the value it names
					m = in.merge(at, in.resolveDeep(at, out.Elems[i]), in.resolveDeep(at, x))
				}
				out.Elems[i] = m
				merged = true
				break
			}
		}
		if !merged {
			out.Elems = append(out.Elems, x)
			keys = append(keys, k)
		}
	}
	// The key of each element is written: an element without one gets "" (the default label for a
	// cluster), as Go's fold sets the key field of every element (libs/dyn/merge/elements_by_key.go).
	for i, x := range out.Elems {
		if x.K != mapv {
			continue
		}
		if s, ok := x.Get(key).Text(); ok && s == keys[i] {
			continue
		}
		if kv := x.Get(key); kv.K == scalar && kv.Raw != "" && key != "label" {
			// a key written as a reference keeps its text: it resolves with the element
			continue
		}
		c := &Value{K: mapv, Fields: map[string]*Value{}, Loc: x.Loc, KeyLoc: x.KeyLoc, Anchor: x.Anchor}
		for _, f := range x.Keys {
			c.Set(f, x.Fields[f])
		}
		kv := Str(keys[i])
		kv.Loc = x.Get(key).Loc
		c.Set(key, kv)
		out.Elems[i] = c
	}
	if key == "task_key" {
		// N3: the fold of the tasks of a job leaves them sorted by key (Go merge_job_tasks.go:47), so
		// every rule of an element reads the list in the order of the output.
		idx := make([]int, len(out.Elems))
		for i := range idx {
			idx[i] = i
		}
		slices.SortStableFunc(idx, func(a, b int) int { return strings.Compare(keys[a], keys[b]) })
		sorted := make([]*Value, len(idx))
		for i, j := range idx {
			sorted[i] = out.Elems[j]
		}
		out.Elems = sorted
	}
	return out
}

// elemKey is the key of a list element for the fold, with its references resolved.
func (in *Interp) elemKey(p path, x *Value, key string) string {
	if k := x.Get(key); k.K == scalar && k.Raw != "" {
		if r := in.resolveRefs(p, k); r.K == scalar {
			c := NewMap()
			c.Set(key, r)
			return elemKey(c, key)
		}
	}
	return elemKey(x, key)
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

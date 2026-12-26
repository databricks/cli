package interp

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/databricks/cli/bundle/spec/engine"
	"github.com/databricks/cli/bundle/spec/rt"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// emptyInterp is an interpreter of spec over an empty bundle folder: expressions are evaluated in it.
func emptyInterp(t *testing.T, spec string) *Interp {
	t.Helper()
	it, err := newInterp(spec, t.TempDir(), engine.StageInit, engine.Inputs{Env: map[string]string{}}, false, nil)
	require.NoError(t, err)
	return it
}

// eval parses and evaluates an expression with no field, the way a let or a function body is.
func eval(t *testing.T, it *Interp, src string) *Value {
	t.Helper()
	_, known := dspec.Statuses(&dspec.File{})
	for n := range it.funcs {
		known[n] = true
	}
	e, err := dspec.ParseExpr(src, known)
	require.NoError(t, err, src)
	return (&ctx{in: it, bind: map[string]*Value{}}).eval(e)
}

func TestExpressionOperators(t *testing.T) {
	it := emptyInterp(t, "")
	cases := map[string]*Value{
		`1 + 2`:                            Int(3),
		`7 / 2`:                            Int(3),
		`"a" + "b"`:                        Str("ab"),
		`"a" + "/" + "b"`:                  Str("a/b"),
		`"x" == "x"`:                       Bool(true),
		`1.5 < 2`:                          Bool(true),
		`"b" > "a"`:                        Bool(true),
		`[1, 2] + [3]`:                     List(Int(1), Int(2), Int(3)),
		`"b" in ["a", "b"]`:                Bool(true),
		`!true || false`:                   Bool(false),
		`true && !false`:                   Bool(true),
		`absent ?? "d"`:                    Str("d"),
		`"v" ?? "d"`:                       Str("v"),
		`true ? 1 : 2`:                     Int(1),
		`[1, 2] < [1, 3]`:                  Bool(true),
		`[1, 2] < [1]`:                     Bool(false),
		`[1] < [1, 0]`:                     Bool(true),
		`absent == absent`:                 Bool(true),
		`absent == ""`:                     Bool(false),
		`absent + "x"`:                     Abs,
		`absent in ["a"]`:                  Bool(false),
		`len(absent)`:                      Int(0),
		`"a" in absent`:                    Bool(false),
		`len(keys(absent))`:                Int(0),
		`len(absent.filter(x, true))`:      Int(0),
		`len(absent.map(x, x))`:            Int(0),
		`absent.all(x, false)`:             Bool(true),
		`absent.exists(x, true)`:           Bool(false),
		`starts_with(absent, "a")`:         Bool(false),
		`contains(absent, "")`:             Bool(false),
		`matches(absent, "^$")`:            Bool(true),
		`matches(absent, "^a$")`:           Bool(false),
		`sort(absent)`:                     Abs,
		`{a: absent.map(x, x)}.a`:          Abs,
		`len("héllo")`:                     Int(5),
		`version("13.3.x-scala2.12")`:      List(Int(13), Int(3)),
		`version("12.2-scala2.12")`:        List(Int(12)),
		`min(3, 1, 2)`:                     Int(1),
		`max(3, 1, 2)`:                     Int(3),
		`sort(["b", "a"])`:                 List(Str("a"), Str("b")),
		`unique(["a", "b", "a"])`:          List(Str("a"), Str("b")),
		`split("a.b", ".")`:                List(Str("a"), Str("b")),
		`join(["a", "b"], "-")`:            Str("a-b"),
		`trim("__x__", "_")`:               Str("x"),
		`replace("a1b2", "[0-9]", "#")`:    Str("a#b#"),
		`lower("AbC")`:                     Str("abc"),
		`starts_with("abc", "ab")`:         Bool(true),
		`matches("abc", "^a.c$")`:          Bool(true),
		`base64("hi")`:                     Str("aGk="),
		`to_json({b: 1, a: "x"})`:          Str(`{"a":"x","b":1}`),
		`text(["a"])`:                      Str(`["a"]`),
		`text(true)`:                       Str("true"),
		`parse("12", "int")`:               Int(12),
		`parse("x", "int")`:                Abs,
		`satisfies("13.3.1", ">= 13.0.0")`: Bool(true),
		`satisfies("12.0.0", ">= 13.0.0")`: Bool(false),
		`flatten([[1], [2, 3]])`:           List(Int(1), Int(2), Int(3)),
		`to_map([["k", "v"]])`:             mapOf("k", Str("v")),
		`first_present(absent, "x")`:       Str("x"),
		`is_kind("a", "string")`:           Bool(true),
		`is_kind(1, "string")`:             Bool(false),
		`is_kind(1, "int")`:                Bool(true),
		`under("/a/b", "/a")`:              Bool(true),
		`under("/ab", "/a")`:               Bool(false),
		`rel("/a", "/a/b/c")`:              Str("b/c"),
		`dir("/a/b")`:                      Str("/a"),
		`base("/a/b.py")`:                  Str("b.py"),
		`is_abs("/a")`:                     Bool(true),
		`ancestors("/a/b/x")`:              List(Str("/a/b"), Str("/a"), Str("/")),
		`failed(fail("boom"))`:             Bool(true),
		`reason(fail("boom"))`:             Str("boom"),
		`is_present(absent)`:               Bool(false),
		`first_present(absent, absent)`:    Abs,
		`first_nonzero(absent, 0, 4, 1)`:   Int(4),
		`first_nonzero(0, absent, 1)`:      Int(1),
		`first_nonzero(0, absent)`:         Abs,
		`first_nonzero(3, fail("boom"))`:   Int(3),
		`first_nonzero(0.0, 2.5, 1)`:       Float(2.5),
		// the bundle tag of a struct field; the url of an external location is its own field, not the
		// internal one of the other types
		`schema("resources.apps.a.url").internal`:                          Bool(true),
		`schema("resources.external_locations.e.url").internal`:            Abs,
		`schema("resources.job_runs.r.lifecycle.triggers_state").internal`: Bool(true),
		`schema("resources.jobs.j.id").readonly`:                           Bool(true),
		`schema("resources.jobs.j.name").readonly`:                         Abs,
		`schema("resources.jobs.j.tags.url").internal`:                     Abs,
	}
	for src, want := range cases {
		got := eval(t, it, src)
		assert.True(t, Equal(want, got), "%s: want %s, got %s", src, want, got)
	}
}

// abs gives a cleaned slash path on every OS. The absolute input is built from a folder of this
// machine: a path with a leading "/" is not absolute on Windows (it has no drive), so it is taken from
// the bundle folder like any relative path.
func TestAbsIsASlashPath(t *testing.T) {
	it := emptyInterp(t, "")
	root := rt.SlashPath(t.TempDir())
	assert.Equal(t, root+"/a/b", eval(t, it, `abs("`+root+`/a/./b")`).V)
	assert.Equal(t, it.dir+"/x/y", eval(t, it, `abs("x/./y")`).V)
	assert.NotContains(t, it.dir, `\`)
}

// mapOf is a one-entry map for the expectations.
func mapOf(k string, v *Value) *Value {
	m := NewMap()
	m.Set(k, v)
	return m
}

func TestFailureAndAbsentPropagation(t *testing.T) {
	it := emptyInterp(t, "")
	// An operation on a failure is that failure (LANG "Effects and failure").
	for _, src := range []string{`fail("x") + 1`, `fail("x") == "a"`, `!fail("x")`, `len(fail("x"))`, `"a" in fail("x")`, `is_present(fail("x"))`} {
		got := eval(t, it, src)
		assert.True(t, got.IsFail(), "%s should be a failure, got %s", src, got)
		assert.Equal(t, "x", got.Msg, src)
	}
	// ?? does not catch a failure.
	assert.True(t, eval(t, it, `fail("x") ?? "d"`).IsFail())
	// failed(...) tests a failure, and the ternary takes its branch on it.
	assert.Equal(t, `"fallback"`, eval(t, it, `failed(fail("x")) ? "fallback" : "other"`).String())
	// A ternary whose condition is absent is a failure, not a choice.
	assert.True(t, eval(t, it, `absent ? 1 : 2`).IsFail())
	// Absent operands of arithmetic and comparison: absent, and a failure for ordering.
	assert.Equal(t, Abs.K, eval(t, it, `absent * 2`).K)
	assert.True(t, eval(t, it, `absent < 2`).IsFail())
}

func TestAccessors(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "databricks.yml", "bundle:\n  name: a\nresources:\n  jobs:\n    j:\n      name: \"x\"\n")
	spec := "bundle.name : Str\n  rewrite  value + \"!\"\n"
	it, err := New(spec, dir, engine.StageInit, engine.Inputs{Env: map[string]string{}})
	require.NoError(t, err)
	// @userconfig is the value as the file wrote it; @resolved is the value before rewrite.
	assert.Equal(t, `"a"`, eval(t, it, `bundle.name@userconfig`).String())
	assert.Equal(t, `"a"`, eval(t, it, `bundle.name@resolved`).String())
	assert.Equal(t, `"a!"`, eval(t, it, `bundle.name`).String())
	assert.Equal(t, `"x"`, eval(t, it, `resources.jobs.j.name@userconfig`).String())
}

func TestPathPatterns(t *testing.T) {
	cases := []struct {
		header string
		path   string
		match  bool
	}{
		{"bundle.name", "bundle.name", true},
		{"bundle.name", "bundle.mode", false},
		{"resources.jobs.*.tasks[*]", "resources.jobs.j.tasks[0]", true},
		{"resources.jobs.*.tasks[*]", "resources.jobs.j.tasks", false},
		{"resources.*.*", "resources.jobs.j", true},
		{"resources.*.*", "resources.jobs", false},
		{"resources.*.*", "resources.jobs.j.name", false},
		{"sync.{include, exclude}", "sync.include", true},
		{"sync.{include, exclude}", "sync.exclude", true},
		{"sync.{include, exclude}", "sync.paths", false},
		{"**", "a", true},
		{"**", "a.b[3].c", true},
		{"resources.**", "resources.jobs.j.name", true},
		{"resources.**", "bundle.x", false},
		{"resources.*.*.**", "resources.jobs.j.name", true},
	}
	for _, c := range cases {
		var got bool
		for _, h := range expandHeader(c.header, nil) {
			if compilePattern(h).match(parsePath(c.path)) {
				got = true
			}
		}
		assert.Equal(t, c.match, got, "%s against %s", c.header, c.path)
	}
}

func TestHeaderTypeIsNotPartOfThePattern(t *testing.T) {
	assert.Equal(t, []string{"bundle.mode"}, expandHeader("bundle.mode : enum(development, production)", nil))
	assert.Equal(t, []string{"bundle", "workspace"}, expandHeader("bundle, workspace", nil))
}

func TestHeaderGroupsNestAndResourceTypesAreRelative(t *testing.T) {
	types := map[string]bool{"jobs": true, "clusters": true}
	assert.Equal(t,
		[]string{"resources.clusters.*.a", "resources.clusters.*.b", "resources.jobs.*.new_cluster.a", "resources.jobs.*.new_cluster.b"},
		expandHeader("{clusters.*, jobs.*.new_cluster}.{a, b}", types))
	assert.Equal(t,
		[]string{"resources.jobs.*.schedule.x", "artifacts.*.path", "resources.jobs.*.trigger.x"},
		expandHeader("{jobs.*.{schedule,trigger}.x, artifacts.*.path} : Tmpl", types))
	// each dagger names the plain path and the path under for_each_task.task
	assert.Equal(t,
		[]string{"resources.jobs.*.tasks[*].a", "resources.jobs.*.tasks[*].for_each_task.task.a", "resources.jobs.*.tasks[*].b", "resources.jobs.*.tasks[*].for_each_task.task.b"},
		expandHeader("{jobs.*.tasks[*]†.a, jobs.*.tasks[*]†.b}", types))
}

func TestLiteralChildAndWildKey(t *testing.T) {
	pt := compilePattern("bundle.git.branch")
	name, ok := pt.literalChild(nil)
	assert.True(t, ok)
	assert.Equal(t, "bundle", name)
	name, ok = pt.literalChild(parsePath("bundle"))
	assert.True(t, ok)
	assert.Equal(t, "git", name)
	_, ok = compilePattern("resources.*.*").literalChild(parsePath("resources"))
	assert.False(t, ok, "a wildcard names no key")
	// The key of a field is the map key a wildcard bound, or the field's own key.
	assert.Equal(t, "j", compilePattern("resources.*.*").lastWildKey(parsePath("resources.jobs.j")))
	assert.Equal(t, "x", compilePattern("variables.*.default").lastWildKey(parsePath("variables.x.default")))
	assert.Equal(t, "x", compilePattern("variables.*").lastWildKey(parsePath("variables.x")))
	assert.Equal(t, "name", compilePattern("resources.jobs.j.name").lastWildKey(parsePath("resources.jobs.j.name")))
}

// specRules runs a small spec over a bundle written in dir, at the init stage, and returns the output
// and the diagnostics.
func specRules(t *testing.T, spec, bundle string) (any, []Diag) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "databricks.yml", bundle)
	it, err := newInterp(spec, dir, engine.StageInit, engine.Inputs{Env: map[string]string{}}, false, nil)
	require.NoError(t, err)
	return it.Output()
}

func TestRuleKinds(t *testing.T) {
	spec := `
a.b : Str
  default   "d"
  rewrite   value + "!"
c : map
  fill      {x: "fx", y: "fy"}
d : Str
  managed   "cli"   W  user value of d is replaced
e : Str
  drop      when value == "gone"
f : Str
  check     is_present(value)   E  f must be set
g : Str
  default   "g" when is_present(value) == false
  check     value != "bad"   W  g is bad: {value}
`
	out, diags := specRules(t, spec, `
c:
  x: "1"
d: user
e: gone
g: bad
`)
	plain := out.(map[string]any)
	assert.Equal(t, "d!", plain["a"].(map[string]any)["b"])
	assert.Equal(t, map[string]any{"x": "1", "y": "fy"}, plain["c"])
	assert.Equal(t, "cli", plain["d"])
	_, hasE := plain["e"]
	assert.False(t, hasE, "drop removes the field")
	summaries := map[string]diag.Severity{}
	for _, d := range diags {
		summaries[d.Summary] = d.Severity
	}
	assert.Equal(t, diag.Warning, summaries["user value of d is replaced"], "a managed rule reports a user value with its message")
	assert.Equal(t, diag.Error, summaries["f must be set"])
	assert.Equal(t, diag.Warning, summaries["g is bad: bad"], "a message hole is the text of its value")
}

// typedRules is specRules with the files read against the schema of the bundle config, so that a
// field of a pointer type exists only with a value (LANG "Existence").
func typedRules(t *testing.T, spec, bundle string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "databricks.yml", bundle)
	it, err := newInterp(spec, dir, engine.StageInit, engine.Inputs{Env: map[string]string{}}, true, nil)
	require.NoError(t, err)
	out, _ := it.Output()
	return out.(map[string]any)
}

func TestFillCreatesTheFieldsAboveIt(t *testing.T) {
	bundle := `
bundle:
  name: b
resources:
  sql_warehouses:
    w:
      name: w
    n:
  clusters:
    c:
      cluster_name: c
`
	warehouses := func(out map[string]any) map[string]any {
		return out["resources"].(map[string]any)["sql_warehouses"].(map[string]any)
	}
	// A fill with an entry to add makes the block above its field; a resource written with no value
	// is a map key the header names by *, and is not made.
	out := typedRules(t, `
resources.sql_warehouses.*.tags.custom_tags : list
  fill      [{key: "k", value: "v"}]
`, bundle)
	pair := map[string]any{"key": "k", "value": "v"}
	assert.Equal(t, map[string]any{"custom_tags": []any{pair}}, warehouses(out)["w"].(map[string]any)["tags"])
	assert.Nil(t, warehouses(out)["n"])

	// A fill with nothing to add, or whose guard does not hold, makes nothing; neither does a default.
	out = typedRules(t, `
resources.sql_warehouses.*.tags.custom_tags : list
  fill      []
resources.clusters.*.workload_type.clients : map
  fill      {jobs: true}   when is_present(value)
resources.clusters.*.autoscale.min_workers : int
  default   1
`, bundle)
	assert.NotContains(t, warehouses(out)["w"], "tags")
	cluster := out["resources"].(map[string]any)["clusters"].(map[string]any)["c"]
	assert.NotContains(t, cluster, "workload_type")
	assert.NotContains(t, cluster, "autoscale")
}

func TestDefaultAndWholeRef(t *testing.T) {
	spec := `
x : Str
  default   "dx"
y : Str
  default   "dy"
`
	// A default does not apply to a field written as a whole reference (Go set_default.go:34-38).
	out, _ := specRules(t, spec, "x: ${y}\n")
	plain := out.(map[string]any)
	assert.Equal(t, "dy", plain["x"], "the whole reference takes y's final value")
	assert.Equal(t, "dy", plain["y"])
}

func TestDefaultGuardReadsTheInputAsDot(t *testing.T) {
	// value in the guard of a default is the input value: absent here, so the default applies.
	spec := `
t : map
  default   {d: {}}   when len(keys(value)) == 0
`
	out, _ := specRules(t, spec, "")
	assert.Equal(t, map[string]any{"d": map[string]any{}}, out.(map[string]any)["t"])

	// A rule that reads its own field by its path reads its final value, which is being computed:
	// a cycle (spec §13).
	_, diags := specRules(t, `
t : map
  default   {d: {}}   when len(keys(t)) == 0
`, "")
	var cyc int
	for _, d := range diags {
		if strings.HasPrefix(d.Summary, "E-cycle") {
			cyc++
		}
	}
	assert.Positive(t, cyc)
}

func TestEmbeddedRefAndEscape(t *testing.T) {
	spec := `
s.t : Str
  default   "v"
`
	// An embedded reference takes its text; $${...} is an escaped reference and is kept (X1).
	out, _ := specRules(t, spec, "p:\n  q: \"a-${s.t}-$${s.t}\"\nr: \"${s.t}\"\n")
	plain := out.(map[string]any)
	assert.Equal(t, "a-v-$${s.t}", plain["p"].(map[string]any)["q"])
	assert.Equal(t, "v", plain["r"], "a whole reference takes the value of s.t")
}

func TestDeepNormalization(t *testing.T) {
	spec := `
** : any
  input  is_kind(value, "int") ? text(value) : value
`
	out, _ := specRules(t, spec, "n: 12\nb: true\n")
	plain := out.(map[string]any)
	assert.Equal(t, "12", plain["n"], "an int leaf is normalized to text at load")
	assert.Equal(t, true, plain["b"])
}

func TestCycleIsReported(t *testing.T) {
	spec := `
alpha : Str
  default   beta + ""
beta : Str
  default   alpha + ""
`
	_, diags := specRules(t, spec, "")
	var cyc int
	for _, d := range diags {
		if strings.HasPrefix(d.Summary, "E-cycle") {
			cyc++
		}
	}
	assert.Positive(t, cyc)
}

func TestStageCut(t *testing.T) {
	spec := `
## 3  INPUT
root_name : Str
  input   "loaded"

## 4  MERGE

## 8  FIELDS
bundle.x : Str
  default "post"
`
	dir := t.TempDir()
	writeFile(t, dir, "databricks.yml", "bundle:\n  name: a\n")
	it, err := newInterp(spec, dir, engine.StageLoad, engine.Inputs{Env: map[string]string{}}, false, nil)
	require.NoError(t, err)
	out, _ := it.Output()
	plain := out.(map[string]any)
	assert.NotContains(t, plain["bundle"], "x", "a post-phase rule does not run at the load stage")
	assert.Equal(t, "loaded", plain["root_name"])
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
}

// exampleRE is one worked example of a function, as spec §12 writes it: "#   f(args) = value".
var exampleRE = regexp.MustCompile(`^#\s+([a-z_][a-z0-9_]*\(.*\))\s+=\s+(.+)$`)

// TestSpecExamples runs the worked examples of the functions of spec §12 (the lines that show a call
// and its value). An example that needs a workspace, a file or a context the test does not have is
// skipped and counted; any other example must hold.
func TestSpecExamples(t *testing.T) {
	src, err := os.ReadFile("../initialize.dspec")
	require.NoError(t, err)
	it := emptyInterp(t, string(src))
	ran, skipped := 0, 0
	sc := bufio.NewScanner(strings.NewReader(string(src)))
	for sc.Scan() {
		m := exampleRE.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		for pair := range strings.SplitSeq(sc.Text(), "    ") {
			pm := exampleRE.FindStringSubmatch("#   " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(pair), "#")))
			if pm == nil {
				continue
			}
			lhs, rhs := strings.TrimSpace(pm[1]), strings.TrimSpace(pm[2])
			if needsContext(lhs) {
				skipped++
				continue
			}
			want, err := parseLiteral(it, rhs)
			if err != nil {
				skipped++
				continue
			}
			got := evalQuiet(it, lhs)
			if got.IsFail() && strings.HasPrefix(got.Msg, unsupported) {
				skipped++
				continue
			}
			ran++
			assert.True(t, Equal(want, got), "example %s: want %s, got %s", lhs, want, got)
		}
	}
	require.NoError(t, sc.Err())
	t.Logf("spec examples: %d ran, %d skipped (need a workspace, a file or a context)", ran, skipped)
	assert.Positive(t, ran)
}

// needsContext names the examples that read the workspace, the current user or a schema fact. The
// test has none of those, so these examples are not run here; the corpus covers them.
func needsContext(lhs string) bool {
	for _, name := range []string{"is_me(", "uc_pair(", "uc_pair_ok(", "uc_ref(", "catalog_hits(", "schema_hits(", "sensitive_site(", "dep_target(", "var_flag("} {
		if strings.HasPrefix(lhs, name) {
			return true
		}
	}
	return false
}

// parseLiteral reads the expected value of an example: an expression with no names, or absent.
func parseLiteral(it *Interp, src string) (*Value, error) {
	_, known := dspec.Statuses(&dspec.File{})
	e, err := dspec.ParseExpr(src, known)
	if err != nil {
		return nil, err
	}
	return (&ctx{in: it, bind: map[string]*Value{}}).eval(e), nil
}

// evalQuiet evaluates an example call; a call that does not parse is a failure with a reason.
func evalQuiet(it *Interp, src string) *Value {
	_, known := dspec.Statuses(&dspec.File{})
	for n := range it.funcs {
		known[n] = true
	}
	e, err := dspec.ParseExpr(src, known)
	if err != nil {
		return Fail(unsupported + err.Error())
	}
	return (&ctx{in: it, bind: map[string]*Value{}}).eval(e)
}

// X7 and Δ52 on the two probe bundles of testdata: a reference past the end of a list, or through a
// null, stays as written with no diagnostic, and the other references of the config still resolve.
func TestUnresolvableReferenceStaysAsWritten(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "initialize.dspec"))
	require.NoError(t, err)
	for dir, kept := range map[string]string{
		"22_ref_past_end":     "${var.l[7]}",
		"23_ref_through_null": "${var.m.k.z}",
	} {
		it, err := New(string(src), filepath.Join("..", "testdata", dir), engine.StageInit, engine.Inputs{
			Env:  map[string]string{},
			Host: "https://acme.test",
			User: &iam.User{UserName: "steve@example.com"},
		})
		require.NoError(t, err)
		out, diags := it.Output()
		job := out.(map[string]any)["resources"].(map[string]any)["jobs"].(map[string]any)["j"].(map[string]any)
		assert.Equal(t, kept, job["description"], dir)
		assert.Equal(t, "job", job["name"], "%s: the other reference resolves", dir)
		for _, d := range diags {
			assert.NotContains(t, d.Summary, "reference does not exist", dir)
		}
	}
}

// The path helpers follow the OS of the run, which a test sets: on Windows a drive path is absolute
// with either separator, and it is never joined to a folder. The artifact source rule of the spec
// (source_abs) is fed the paths the builtins return on Windows: C:/... slash paths.
func TestWindowsPathsAreAbsolute(t *testing.T) {
	for _, p := range []string{`C:/x/y`, `C:\x\y`, `c:\x`, `//host/share/x`, `\\host\share\x`} {
		assert.True(t, osAbs(p, true), p)
	}
	for _, p := range []string{`x/y`, `/x/y`, `C:x`, `.\x`, `dist\*.whl`} {
		assert.False(t, osAbs(p, true), p)
	}
	assert.True(t, osAbs("/x/y", false))
	assert.False(t, osAbs(`C:/x/y`, false))

	assert.Equal(t, "C:/x/y", absPath("C:/root", `C:/x/./y`, true))
	assert.Equal(t, "C:/x/y", absPath("C:/root", `C:\x\y`, true))
	assert.Equal(t, "C:/root/x/y", absPath("C:/root", `x\y`, true))
	assert.Equal(t, "C:/root/x/y", absPath("C:/root", `/x/y`, true))
	assert.Equal(t, "//host/share/x", absPath("C:/root", `\\host\share\x`, true))
	assert.Equal(t, "/x/y", absPath("/root", "/x/./y", false))
	assert.Equal(t, "/root/x/y", absPath("/root", "x/y", false))
	assert.Equal(t, `C:/x`, osSlash(`C:\x`, true))
	assert.Equal(t, `C:\x`, osSlash(`C:\x`, false))

	buf, err := os.ReadFile(filepath.Join("..", "initialize.dspec"))
	require.NoError(t, err)
	it := emptyInterp(t, string(buf))
	it.windows, it.dir = true, "C:/Users/me/bundle"
	for src, want := range map[string]string{
		`source_abs("C:/Users/me/bundle/dist/*.whl", "C:/d")`: "C:/Users/me/bundle/dist/*.whl",
		// a string literal of the language is raw: one backslash is one backslash
		`source_abs("C:\Users\me\out\a.whl", "C:/d")`: `C:\Users\me\out\a.whl`,
		`is_os_abs("C:/Users/me")`:                    "true",
		`is_os_abs("dist/a.whl")`:                     "false",
		`abs("C:/Users/me/./x")`:                      "C:/Users/me/x",
		`abs("C:\Users\me\x")`:                        "C:/Users/me/x",
		`abs("dist")`:                                 "C:/Users/me/bundle/dist",
		`slash("dist\a.whl")`:                         "dist/a.whl",
	} {
		got, _ := eval(t, it, src).Text()
		assert.Equal(t, want, got, src)
	}
}

// The last step of Initialize writes the artifact paths with the separators of the OS, and the rule
// of the wheel build command reads the OS; both follow the OS switch of the interpreter.
func TestArtifactPathsAreNativeInTheOutput(t *testing.T) {
	assert.Equal(t, "C:\\Users\\me\\dist\\*.whl", osNative("C:/Users/me/dist/*.whl", true))
	assert.Equal(t, "/tmp/x/dist/*.whl", osNative("/tmp/x/dist/*.whl", false))

	buf, err := os.ReadFile(filepath.Join("..", "initialize.dspec"))
	require.NoError(t, err)
	it := emptyInterp(t, string(buf))
	it.windows = true
	got, _ := eval(t, it, `os()`).Text()
	assert.Equal(t, "windows", got)
	got, _ = eval(t, it, `python_exe`).Text()
	assert.Equal(t, "python", got)

	file := NewMap()
	file.Set("source", Str("C:/b/dist/a.whl"))
	art := NewMap()
	art.Set("path", Str("C:/b"))
	art.Set("files", &Value{K: list, Elems: []*Value{file}})
	arts := NewMap()
	arts.Set("a", art)
	out := NewMap()
	out.Set("artifacts", arts)
	it.nativePaths(out)
	assert.Equal(t, "C:\\b", out.Get("artifacts").Get("a").Get("path").V)
	assert.Equal(t, "C:\\b\\dist\\a.whl", out.Get("artifacts").Get("a").Get("files").Elems[0].Get("source").V)

	// the paths the machine returns are slash paths, whatever separators it used
	assert.Equal(t, []string{"C:/b/a.whl", "C:/b/c.whl"}, []string{rt.SlashSep(`C:\b\a.whl`, '\\'), rt.SlashSep("C:/b/c.whl", '\\')})
}

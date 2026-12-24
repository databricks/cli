package dspec

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseExprAcceptsAndRejects(t *testing.T) {
	funcs := map[string]bool{"is_nonempty": true, "ws_prefix": true}
	cases := []struct {
		name string
		src  string
		ok   bool
	}{
		{"path", "bundle.mode", true},
		{"ternary", `a ? "x" : "y"`, true},
		{"nested ternary", `a ? b : c ? d : e`, true},
		{"coalesce", "presets.jobs_max_concurrent_runs ?? 1", true},
		{"wildcard", "resources.jobs.*.all(j, is_present(j.run_as))", true},
		{"index wildcard", "tasks[*].task_key", true},
		{"index", `targets[bundle.target].default == true`, true},
		{"accessor", "bundle.compute_id@userconfig", true},
		{"sibling", "parent.catalog_name@resolved", true},
		{"this field", "value.task_key", true},
		{"field named value", "value.value", true},
		{"this macro", "value.all(p, p.level == 1)", true},
		{"this alone", "value in keys(targets)", true},
		{"old this", ". in keys(targets)", false},
		{"old sibling", "..catalog_name", false},
		{"map literal", `{default: value}`, true},
		{"map key named value", `{key: k, value: value}`, true},
		{"empty map", `{}`, true},
		{"list literal", `["a", "b"]`, true},
		{"in operator", `x in ["a"]`, true},
		{"function", `is_nonempty(env("X"))`, true},
		{"unknown function", "nosuch(x)", false},
		{"bare words", "a dog", false},
		{"prose after number", "1 2", false},
		{"unknown method", "xs.frob(v, v)", false},
		{"macro without variable", "xs.all(1, 2)", false},
		{"bad char", "a # b", false},
		{"unterminated string", `"abc`, false},
		{"empty", "  ", false},
		{"trailing operator", "a ==", false},
		{"sibling without name", "parent(x)", false},
		{"parent alone", "parent", false},
		{"unclosed paren", "(a", false},
		{"bad map key", "{1: 2}", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseExpr(c.src, funcs)
			assert.Equal(t, c.ok, err == nil, "err=%v", err)
		})
	}
}

func TestParseExprShape(t *testing.T) {
	e, err := ParseExpr(`resources.jobs.*.name`, nil)
	require.NoError(t, err)
	w, ok := e.(*Select)
	require.True(t, ok, "%T", e)
	assert.Equal(t, "name", w.Name)
	_, ok = w.X.(*Wild)
	assert.True(t, ok)

	e, err = ParseExpr(`xs.filter(k, k != "")`, nil)
	require.NoError(t, err)
	m, ok := e.(*Macro)
	require.True(t, ok)
	assert.Equal(t, "filter", m.Name)
	assert.Equal(t, "k", m.Var)

	e, err = ParseExpr(`value.all(p, p)`, nil)
	require.NoError(t, err)
	m, ok = e.(*Macro)
	require.True(t, ok)
	assert.IsType(t, This{}, m.X)
}

func TestUsesName(t *testing.T) {
	assert.True(t, usesName("is_x(a) && b", "is_x"))
	assert.False(t, usesName("obj.is_x", "is_x"), "a field of another value is not a use")
	assert.False(t, usesName("is_xy(a)", "is_x"))
	assert.True(t, usesName("(is_x)", "is_x"))
}

func TestFuncHeader(t *testing.T) {
	name, params, prose, expr, ok := funcHeader("is_blank(s)                = matches(s, \"^x$\")")
	require.True(t, ok)
	assert.Equal(t, "is_blank", name)
	assert.Equal(t, []string{"s"}, params)
	assert.False(t, prose)
	assert.Equal(t, `matches(s, "^x$")`, expr)

	_, _, prose, _, ok = funcHeader("owner_thing(a) is written in prose")
	require.True(t, ok)
	assert.True(t, prose)

	_, _, prose, _, _ = funcHeader("x == y")
	assert.True(t, prose, "== is not an assignment")
}

// A field header may run over several lines while a {a, b} group is open: the rule below it belongs to
// the whole header, and the continuation lines are not rule text.
func TestMultiLineHeader(t *testing.T) {
	src := "a.x : Str\n  check     is_present(value)   E\n" +
		"workspace.{host, profile,\n           auth_type,\n           client_id}\n  check     !has_ref(value@userconfig)   W\n"
	rs := rules(src)
	require.Len(t, rs, 2)
	assert.Equal(t, "is_present(value)   E", rs[0].Text, "the continuation of the next header is not text of this rule")
	assert.Equal(t, "workspace.{host, profile, auth_type, client_id}", rs[1].Field)
	assert.Equal(t, 6, rs[1].Line)
}

// TestClassifyAgreesWithCheckPy runs bundle/spec/check.py on initialize.dspec and requires the same
// X, R or E status for every rule. check.py is the definition of the classification.
func TestClassifyAgreesWithCheckPy(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	specDir, err := filepath.Abs("..")
	require.NoError(t, err)
	spec := filepath.Join(specDir, "initialize.dspec")
	checker := filepath.Join(specDir, "check.py")

	var stdout bytes.Buffer
	cmd := exec.Command(py, checker, spec)
	// the checker reads and prints UTF-8 (Δ, §, →) on every platform, whatever its locale
	cmd.Env = append(os.Environ(), "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8")
	cmd.Stdout = &stdout
	cmd.Stderr = os.Stderr
	require.NoError(t, cmd.Run())

	want := map[int]byte{}
	for line := range strings.SplitSeq(stdout.String(), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || len(f[0]) != 1 || !strings.ContainsAny(f[0], "XRE") {
			continue
		}
		n, err := strconv.Atoi(f[1])
		require.NoError(t, err, line)
		want[n] = f[0][0]
	}
	src, err := os.ReadFile(spec)
	require.NoError(t, err)
	got := Classify(Parse(string(src)))

	require.Len(t, got, len(want), "rule count")
	var mismatches []string
	counts := map[Status]int{}
	for _, r := range got {
		counts[r.Status]++
		if byte(r.Status) != want[r.Rule.Line] {
			mismatches = append(mismatches, strconv.Itoa(r.Rule.Line)+": go "+string(r.Status)+" py "+string(want[r.Rule.Line])+" "+r.Reason)
		}
	}
	assert.Empty(t, mismatches)
	t.Logf("executable X=%d rests-on-English R=%d English E=%d", counts[X], counts[R], counts[E])
}

func TestMessageAndDetail(t *testing.T) {
	line := `check !is_present(value)   at res_path(field)   E  Cannot use both   path: none   location: none   Δ21   detail: The key "{key}" is:\n\{"a": 1\}`
	sev, msg := Severity(line)
	assert.Equal(t, byte('E'), sev)
	assert.Equal(t, "Cannot use both", msg)
	assert.Equal(t, `The key "{key}" is:\n\{"a": 1\}`, Detail(line))
	assert.True(t, NoPath(line))
	assert.True(t, NoLocation(line))
	assert.Equal(t, "check !is_present(value)   at res_path(field)", SplitTail(line))

	parts, exprs, err := Template(Detail(line))
	require.NoError(t, err)
	assert.Equal(t, []string{`The key "`, "\" is:\n{\"a\": 1}"}, parts)
	assert.Equal(t, []string{"key"}, exprs)

	assert.Empty(t, Detail(`check is_present(value)   E  no detail here`))
	assert.Equal(t, "entry", Stop(`check is_present(value)   E  a message   stop: entry`))
	assert.Equal(t, "a message", messageOf(t, `check is_present(value)   E  a message   stop: user`))
	assert.Empty(t, Stop(`check is_present(value)   E  a message`))
	assert.False(t, NoLocation(`check is_present(value)   E  a message   path: none`))
}

func messageOf(t *testing.T, line string) string {
	t.Helper()
	_, msg := Severity(line)
	return msg
}

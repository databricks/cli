package main

import (
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// compileExpr parses and compiles one expression of a rule with no scope: the list and string
// literals, and the macros over them, need none.
func compileExpr(t *testing.T, src string) (val, *compiler) {
	t.Helper()
	c := &compiler{known: map[string]bool{}}
	e, err := dspec.ParseExpr(src, c.known)
	require.NoError(t, err)
	v, err := c.eval(e, &scope{})
	require.NoError(t, err)
	return v, c
}

func TestMacroMapOverStringsEmitsLoopMethod(t *testing.T) {
	v, c := compileExpr(t, `["a", "b"].map(x, x)`)
	assert.Equal(t, "[]string", v.ty)
	require.Len(t, c.methods, 1)
	m := c.methods[0]
	assert.Contains(t, m, "func (s *state) macroMap")
	assert.Contains(t, m, "for _, kv := range xs.V {")
	assert.Contains(t, m, "out = append(out, v.V)")
}

func TestMacroFlatMapOverStringsEmitsLoopMethod(t *testing.T) {
	v, c := compileExpr(t, `["a"].flat_map(x, [x, x])`)
	assert.Equal(t, "[]string", v.ty)
	require.Len(t, c.methods, 1)
	assert.Contains(t, c.methods[0], "out = append(out, v.V...)")
}

func TestMacroOverNonListIsRejected(t *testing.T) {
	c := &compiler{known: map[string]bool{}}
	e, err := dspec.ParseExpr(`"a".map(x, x)`, c.known)
	require.NoError(t, err)
	_, err = c.eval(e, &scope{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a list or a map", err.Error())
}

func TestMacroInsideAMacroNamesBothElements(t *testing.T) {
	// the inner body reads the element of the outer macro: each loop has a variable of its own
	_, c := compileExpr(t, `["a", "b"].filter(a, ["a"].all(s, s == a))`)
	require.Len(t, c.methods, 2)
	inner, outer := c.methods[0], c.methods[1]
	assert.Contains(t, inner, "kv string, xs rt.Opt[[]string]", "the inner helper takes the outer element")
	assert.Contains(t, inner, "for _, kv_1 := range xs.V {")
	assert.Contains(t, inner, "rt.Eq(rt.Some(kv_1), rt.Some(kv))")
	assert.Contains(t, outer, "for _, kv := range xs.V {")
}

func TestOperatorsAndBranchesStopEarly(t *testing.T) {
	v, c := compileExpr(t, `is_present("a") && !(is_present("b") || is_present("c"))`)
	assert.Equal(t, "(rt.Truthy(rt.IsSet(rt.Some(`a`))) && !(rt.Truthy(rt.IsSet(rt.Some(`b`))) || rt.Truthy(rt.IsSet(rt.Some(`c`)))))", c.truthy(v))

	// a cheap ?: is a selection; one with a costly branch is a helper that computes the branch taken
	v, c = compileExpr(t, `is_present("a") ? "x" : "y"`)
	assert.Contains(t, v.opt, "rt.Cond(")
	assert.Empty(t, c.methods)
	v, c = compileExpr(t, `is_present("a") ? stat("x") : "y"`)
	assert.Regexp(t, `^s\.cond\d+\(\)$`, v.opt)
	require.Len(t, c.methods, 1)
	assert.Contains(t, c.methods[0], "{\n\t\treturn s.stat(rt.Some(`x`))\n\t}\n\treturn rt.Some(`y`)\n")
	// the same expression again is the same helper
	e, err := dspec.ParseExpr(`is_present("a") ? stat("x") : "y"`, c.known)
	require.NoError(t, err)
	again, err := c.eval(e, &scope{})
	require.NoError(t, err)
	assert.Equal(t, v.opt, again.opt)
	assert.Len(t, c.methods, 1)
}

func TestNamedTimesCountsWordsOnly(t *testing.T) {
	assert.Equal(t, 2, namedTimes(`is_nonempty(a) ? a : b`, "a"))
	assert.Equal(t, 1, namedTimes(`is_nonempty(a) ? a : b`, "b"))
	// a field after a dot and text in a string are not the variable
	assert.Equal(t, 1, namedTimes(`p.a == "a" ? a : ab`, "a"))
}

func TestCallBindsARepeatedCostlyArgument(t *testing.T) {
	spec := dspec.Parse("## 12 FUNCTIONS\ntwice(a, b) = is_present(a) ? a : b\n")
	c := newCompiler(spec, nil, nil)
	require.Contains(t, c.funcs, "twice")
	e, err := dspec.ParseExpr(`twice(stat("x"), stat("y"))`, c.known)
	require.NoError(t, err)
	v, err := c.eval(e, &scope{})
	require.NoError(t, err)
	// a is named twice, so it is a parameter computed once; b is named once and stays in its branch
	assert.Regexp(t, "^s\\.fnTwice\\d+\\(s\\.stat\\(rt\\.Some\\(`x`\\)\\)\\)$", v.opt)
	all := strings.Join(c.methods, "")
	assert.Contains(t, all, "(arg0 rt.Opt[string]) rt.Opt[string] {")
	assert.Contains(t, all, "return arg0\n")
	assert.Contains(t, all, "return s.stat(rt.Some(`y`))\n")
	assert.NotContains(t, all, "s.stat(rt.Some(`x`))", "the costly argument is computed by the caller, once")
}

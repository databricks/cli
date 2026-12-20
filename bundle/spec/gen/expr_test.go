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
	assert.True(t, strings.Contains(err.Error(), "not a list or a map"), err.Error())
}

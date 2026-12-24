package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/spec/dspec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const stepSpec = `## 8 RULES
a.b : Str
  default   "x"
  check     is_present(value)            E
  check     value != "y"             E
a.b : Str   (again)
  check     value != "z"             E
c, d : map
  input     merge(value, tgt[key])
let n = 1
`

func stepResults() []dspec.Result {
	return dspec.Classify(dspec.Parse(stepSpec))
}

func TestRuleIDsCountPerHeaderAndKind(t *testing.T) {
	ids := ruleIDs(stepResults())
	assert.Equal(t, map[int]string{
		3: "a.b#default#1",
		4: "a.b#check#1",
		5: "a.b#check#2",
		// a header that is written again continues the count of its field
		7: "a.b#check#3",
		9: "c, d#input#1",
	}, ids)
}

func writeStepFile(t *testing.T, body string) string {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "step_x.go"), []byte("package engine\n\n"+body), 0o644))
	// generated files and tests declare no steps
	require.NoError(t, os.WriteFile(filepath.Join(dir, "gen_x.go"), []byte("package engine\n\n//spec:claims nothing\nfunc (s *state) gen() {}\n"), 0o644))
	return dir
}

func TestLoadStepsReadsDirectives(t *testing.T) {
	dir := writeStepFile(t, `// stepOne does one thing.
//
//spec:phase select
//spec:claims a.b#check#1
//spec:claims c, d#input#1 @ c
//spec:reads a.x a.y
//spec:writes a.b
func (s *state) stepOne() {}

// helper is not a step.
func (s *state) helper() {}
`)
	got, err := loadSteps(dir)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, &stepDecl{
		fn: "stepOne", file: "step_x.go", phase: phaseSelect,
		claims: []string{"a.b#check#1", "c, d#input#1 @ c"},
		reads:  []string{"a.x", "a.y"},
		writes: []string{"a.b"},
	}, got[0])
}

func TestLoadStepsRejectsBadDeclarations(t *testing.T) {
	for name, body := range map[string]string{
		"unknown directive": "//spec:claim a.b#check#1\nfunc (s *state) f() {}\n",
		"no claim":          "//spec:writes a.b\nfunc (s *state) f() {}\n",
		"parameters":        "//spec:claims a.b#check#1\nfunc (s *state) f(k string) {}\n",
		"not a method":      "//spec:claims a.b#check#1\nfunc f() {}\n",
		"unknown phase":     "//spec:phase later\n//spec:claims a.b#check#1\nfunc (s *state) f() {}\n",
	} {
		_, err := loadSteps(writeStepFile(t, body))
		assert.Error(t, err, name)
	}
}

func withSteps(t *testing.T, decls ...*stepDecl) {
	old := stepDecls
	stepDecls = decls
	t.Cleanup(func() { stepDecls = old })
}

func TestCoverCountsCompiledClaimedAndUncovered(t *testing.T) {
	withSteps(t, &stepDecl{fn: "stepOne", claims: []string{"a.b#check#1", "a.b#check#3"}})
	cov, err := cover(stepResults(), map[int][]string{3: {"a.b"}})
	require.NoError(t, err)
	assert.Equal(t, []int{3}, cov.compiled)
	assert.Equal(t, []int{4, 7}, cov.claimed)
	assert.Equal(t, []int{5, 9}, cov.uncovered)
	assert.Len(t, cov.stepRules, 2)
}

func TestCoverRejectsBadClaims(t *testing.T) {
	compiled := map[int][]string{3: {"a.b"}, 9: {"c"}}
	for name, claims := range map[string][]string{
		"unknown rule":               {"a.b#check#9"},
		"compiled and claimed":       {"a.b#default#1"},
		"claimed twice":              {"a.b#check#1", "a.b#check#1"},
		"field compiled and claimed": {"c, d#input#1 @ c"},
		"field not in the header":    {"c, d#input#1 @ e"},
		"whole rule partly compiled": {"c, d#input#1"},
	} {
		withSteps(t, &stepDecl{fn: "stepOne", claims: claims})
		_, err := cover(stepResults(), compiled)
		assert.Error(t, err, name)
	}
}

func TestCoverAcceptsAFieldOfAPartlyCompiledRule(t *testing.T) {
	withSteps(t, &stepDecl{fn: "stepOne", claims: []string{"c, d#input#1 @ d"}})
	cov, err := cover(stepResults(), map[int][]string{9: {"c"}})
	require.NoError(t, err)
	// the rule counts once, as compiled; the step still reports with it
	assert.Equal(t, []int{9}, cov.compiled)
	assert.Empty(t, cov.claimed)
	assert.Contains(t, cov.stepRules, 9)
}

func TestCheckUncoveredOnlyShrinks(t *testing.T) {
	cov := &coverage{ids: ruleIDs(stepResults()), uncovered: []int{5, 9}}
	path := filepath.Join(t.TempDir(), "uncovered.txt")
	write := func(body string) { require.NoError(t, os.WriteFile(path, []byte(body), 0o644)) }

	write("# note\na.b#check#2\nc, d#input#1\n")
	require.NoError(t, checkUncovered(cov, path, false))

	// an uncovered rule that is not listed fails, and shrinking does not add it
	write("# note\na.b#check#2\n")
	require.ErrorContains(t, checkUncovered(cov, path, false), "c, d#input#1")
	require.ErrorContains(t, checkUncovered(cov, path, true), "c, d#input#1")

	// a listed rule that is covered fails, until the list is shrunk
	write("# note\na.b#check#1\na.b#check#2\nc, d#input#1\n")
	require.ErrorContains(t, checkUncovered(cov, path, false), "a.b#check#1")
	require.NoError(t, checkUncovered(cov, path, true))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "# note\na.b#check#2\nc, d#input#1\n", string(got))
}

func TestStepRunsAfterItsReadsAndBeforeItsReaders(t *testing.T) {
	withSteps(t, &stepDecl{fn: "stepOne", phase: phasePost, claims: []string{"x"}, reads: []string{"a"}, writes: []string{"b.x"}})
	nodes := []*nodeRules{
		{pattern: "c", phase: phasePost, reads: map[string]bool{"b.x.y": true}},
		{pattern: "a.k", phase: phasePost, reads: map[string]bool{}},
		{pattern: "b.x", phase: phasePost, reads: map[string]bool{}},
	}
	nodes = append(nodes, stepNodes()...)
	ordered, _, err := orderNodes(nodes, nodes)
	require.NoError(t, err)
	at := map[string]int{}
	for i, n := range ordered {
		at[n.pattern] = i
	}
	// after a.k (a field below one it reads) and b.x (the generated rules of the field it writes),
	// before c (which reads below what it writes)
	assert.Less(t, at["a.k"], at["step.stepOne"])
	assert.Less(t, at["b.x"], at["step.stepOne"])
	assert.Less(t, at["step.stepOne"], at["c"])
}

func TestStepInACycleIsAnError(t *testing.T) {
	withSteps(t, &stepDecl{fn: "stepOne", phase: phasePost, claims: []string{"x"}, reads: []string{"a"}, writes: []string{"b"}})
	nodes := []*nodeRules{{pattern: "a", phase: phasePost, reads: map[string]bool{"b": true}}}
	nodes = append(nodes, stepNodes()...)
	_, _, err := orderNodes(nodes, nodes)
	assert.ErrorContains(t, err, "wait for each other")
}

func TestStaleEntryNamesTheNearestID(t *testing.T) {
	cov := &coverage{ids: ruleIDs(stepResults()), uncovered: []int{5}}
	path := filepath.Join(t.TempDir(), "uncovered.txt")
	require.NoError(t, os.WriteFile(path, []byte("a.b#check#2\na.bb#check#3\n"), 0o644))
	err := checkUncovered(cov, path, false)
	// an id that is not in the spec is most likely a renamed one
	require.ErrorContains(t, err, `a.bb#check#3    (not a rule of the spec; renamed? the nearest id is "a.b#check#3")`)

	withSteps(t, &stepDecl{fn: "stepOne", claims: []string{"a.b#chek#1"}})
	_, err = cover(stepResults(), nil)
	require.ErrorContains(t, err, `renamed? the nearest id is "a.b#check#1"`)
}

package ptyterm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScrubEnv(t *testing.T) {
	tests := []struct {
		name    string
		environ []string
		want    []string
	}{
		{
			name:    "keeps unrelated variables in order",
			environ: []string{"HOME=/h", "PATH=/bin", "TERM=dumb"},
			want:    []string{"HOME=/h", "PATH=/bin", "TERM=dumb"},
		},
		{
			name:    "removes agent detection even when empty",
			environ: []string{"CLAUDECODE=", "HOME=/h", "AGENT=x"},
			want:    []string{"HOME=/h"},
		},
		{
			name:    "removes the claude code child session marker",
			environ: []string{"CLAUDE_CODE_CHILD_SESSION=1", "HOME=/h"},
			want:    []string{"HOME=/h"},
		},
		{
			name:    "removes the variables that switch agent features off or tag skill use",
			environ: []string{"DATABRICKS_NOT_AN_AGENT=1", "DATABRICKS_CLI_DISABLE_AGENT_FEATURES=1", "DATABRICKS_SKILLS_INVOKED=x", "HOME=/h"},
			want:    []string{"HOME=/h"},
		},
		{
			name:    "removes stale terminal size",
			environ: []string{"COLUMNS=80", "LINES=24", "HOME=/h"},
			want:    []string{"HOME=/h"},
		},
		{
			name:    "keeps color and CI variables for the test to decide",
			environ: []string{"NO_COLOR=1", "CLICOLOR=0", "CLICOLOR_FORCE=1", "FORCE_COLOR=1", "CI=true"},
			want:    []string{"NO_COLOR=1", "CLICOLOR=0", "CLICOLOR_FORCE=1", "FORCE_COLOR=1", "CI=true"},
		},
		{
			name:    "matches the whole key, not a prefix",
			environ: []string{"AGENT_NAME=x", "AGENTS=y", "KIRO_HOME=z"},
			want:    []string{"AGENT_NAME=x", "AGENTS=y", "KIRO_HOME=z"},
		},
		{
			name:    "keeps a value that contains an equals sign",
			environ: []string{"AGENT=a=b", "FOO=a=b"},
			want:    []string{"FOO=a=b"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ScrubEnv(tc.environ))
		})
	}
}

// The acceptance harness scrubs the same agent variables before its tests run.
// The two lists are in different packages, so this test reads the harness source
// and fails when they disagree: a variable added on one side must be added on
// the other.
func TestScrubEnvMatchesAcceptanceHarness(t *testing.T) {
	// The harness also unsets these, but they do not change agent detection, so
	// ScrubEnv keeps them. Color is the test's decision, and the venv location and
	// the install hint are not agent detection either.
	notAgent := []string{"CLICOLOR", "CLICOLOR_FORCE", "FORCE_COLOR", "UV_PROJECT_ENVIRONMENT", "DATABRICKS_AITOOLS_AUTO_INSTALL"}

	harness := harnessScrubNames(t, filepath.Join("..", "..", "..", "acceptance", "acceptance_test.go"))
	for _, name := range notAgent {
		assert.Contains(t, harness, name, "%s is listed as not agent detection, but the harness does not unset it", name)
	}
	var fromHarness []string
	for _, name := range harness {
		if !slices.Contains(notAgent, name) {
			fromHarness = append(fromHarness, name)
		}
	}
	slices.Sort(fromHarness)

	assert.Equal(t, slices.Sorted(maps.Keys(agentEnvVars)), slices.Compact(fromHarness))
}

// harnessScrubNames returns the names that the file unsets with os.Unsetenv: the
// string literal arguments, and the strings of a literal list whose range body
// unsets its loop variable.
func harnessScrubNames(t *testing.T, path string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	require.NoError(t, err)

	var names []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if isOsUnsetenv(n) {
				if lit, ok := n.Args[0].(*ast.BasicLit); ok {
					names = append(names, unquoteLit(t, lit))
				}
			}
		case *ast.RangeStmt:
			list, isList := n.X.(*ast.CompositeLit)
			if !isList || !unsetsIn(n.Body) {
				return true
			}
			for _, elt := range list.Elts {
				names = append(names, unquoteLit(t, elt.(*ast.BasicLit)))
			}
		}
		return true
	})
	return names
}

func isOsUnsetenv(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Unsetenv" || len(call.Args) != 1 {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "os"
}

func unsetsIn(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && isOsUnsetenv(call) {
			found = true
		}
		return !found
	})
	return found
}

func unquoteLit(t *testing.T, lit *ast.BasicLit) string {
	t.Helper()
	s, err := strconv.Unquote(lit.Value)
	require.NoError(t, err)
	return s
}

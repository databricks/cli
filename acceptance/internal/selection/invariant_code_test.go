package selection_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/acceptance/internal/selection"
)

// selectedDirs returns the dirs the selection picked, sorted.
func selectedDirs(result selection.Result) []string {
	var dirs []string
	for _, test := range result.Selected {
		dirs = append(dirs, test.Dir)
	}
	slices.Sort(dirs)
	return slices.Compact(dirs)
}

// The interrupted and crashed suites share code that no cloud suite runs. A change to it must
// not select a cloud suite, or the PR cloud run covers the whole matrix of every cloud suite.
func TestFromDiffInvariantLocalOnlyCode(t *testing.T) {
	root := "../.."
	suites, err := selection.FindInvariantDirs(root)
	require.NoError(t, err)
	dirs := map[string]bool{}
	for _, suite := range suites {
		dirs[suite] = true
	}

	for _, file := range []string{"interrupted.go", "interrupted_end.go", "crashed.go"} {
		t.Run(file, func(t *testing.T) {
			selected := selectedDirs(selection.FromDiff(root, "M\tacceptance/bundle/invariant/"+file, dirs, nil, 100))
			// The suites the file is written for.
			assert.Contains(t, selected, "bundle/invariant/"+strings.TrimSuffix(strings.TrimSuffix(file, "_end.go"), ".go")+"_create")
			for _, suite := range selected {
				config, _ := internal.LoadConfig(t, filepath.Join(root, suite))
				assert.Falsef(t, config.Cloud == nil || *config.Cloud, "%s selects %s, which runs on cloud", file, suite)
			}
		})
	}

	// Every suite runs through the Variant interface and the registry in invariant.go.
	assert.Equal(t, suites, selectedDirs(selection.FromDiff(root, "M\tacceptance/bundle/invariant/invariant.go", dirs, nil, 100)))
}

func TestFromDiffInvariantCodeUsers(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		// The package: shared names another file uses, a method that goes with its type, an
		// init that runs for every suite, and its own test.
		"bundle/invariant/shared.go":     "package invariant\n\nfunc Shared() { _ = thing{} }\n",
		"bundle/invariant/thing.go":      "package invariant\n\ntype thing struct{}\n",
		"bundle/invariant/method.go":     "package invariant\n\nfunc (*thing) m() {}\n",
		"bundle/invariant/onlyb.go":      "package invariant\n\nfunc OnlyB() { configPath := 1; _ = configPath }\n",
		"bundle/invariant/unused.go":     "package invariant\n\nfunc configPath() {}\n",
		"bundle/invariant/harness.go":    "package invariant\n\nfunc Harness() {}\n",
		"bundle/invariant/init.go":       "package invariant\n\nfunc init() {}\n",
		"bundle/invariant/sideeffect.go": "package invariant\n\nvar _ = register()\n\nfunc register() int { return 0 }\n",
		"bundle/invariant/onlyc.go":      "package invariant\n\nfunc OnlyC() { _ = Table() }\n",
		// A type that the file declaring it uses, with its method elsewhere.
		"bundle/invariant/owntype.go":   "package invariant\n\ntype own struct{}\n\nfunc Own() { own{}.m() }\n",
		"bundle/invariant/ownmethod.go": "package invariant\n\nfunc (own) m() {}\n",
		// A constant named only as a composite literal key.
		"bundle/invariant/table.go":  "package invariant\n\nvar byKind = map[string]int{kindA: 1}\n\nfunc Table() int { return len(byKind) }\n",
		"bundle/invariant/kinds.go":  "package invariant\n\nconst kindA = \"a\"\n",
		"bundle/invariant/x_test.go": "package invariant\n",
		// Suite a uses Shared, suite b OnlyB; the harness outside the package runs for both.
		"bundle/invariant/a/test.toml": "",
		"bundle/invariant/a/suite.go":  "package a\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { invariant.Shared() }\n",
		"bundle/invariant/b/test.toml": "",
		"bundle/invariant/b/suite.go":  "package b\n\nimport inv \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { inv.OnlyB(); inv.Own() }\n",
		// Suite c uses OnlyC; suite d runs c's code by importing its package.
		"bundle/invariant/c/test.toml": "",
		"bundle/invariant/c/suite.go":  "package c\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc Run() { invariant.OnlyC() }\n",
		"bundle/invariant/d/test.toml": "",
		"bundle/invariant/d/suite.go":  "package d\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant/c\"\n\nfunc run() { c.Run() }\n",
		"runner_test.go":               "package acceptance\n\nimport \"testing\"\n\nfunc TestInvariant(t *testing.T) { run() }\n",
		"helper_test.go":               "package acceptance\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { invariant.Harness() }\n",
		// Another test in the harness dir runs no suite, so what it names isn't used by all.
		"other_test.go": "package acceptance\n\nimport (\n\t\"testing\"\n\n\t\"github.com/databricks/cli/acceptance/bundle/invariant\"\n)\n\nfunc TestOther(t *testing.T) { invariant.OnlyB() }\n",
	}
	for path, contents := range files {
		path = filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	dirs := map[string]bool{"bundle/invariant/a": true, "bundle/invariant/b": true, "bundle/invariant/c": true, "bundle/invariant/d": true}
	all := []string{"bundle/invariant/a", "bundle/invariant/b", "bundle/invariant/c", "bundle/invariant/d"}

	for _, tc := range []struct {
		diff string
		want []string
	}{
		{
			diff: "M\tacceptance/bundle/invariant/shared.go",
			want: []string{"bundle/invariant/a"},
		},
		{
			diff: "M\tacceptance/bundle/invariant/thing.go",
			want: []string{"bundle/invariant/a"},
		},
		{
			diff: "M\tacceptance/bundle/invariant/method.go",
			want: []string{"bundle/invariant/a"},
		},
		{
			diff: "M\tacceptance/bundle/invariant/ownmethod.go",
			want: []string{"bundle/invariant/b"},
		},
		{
			diff: "M\tacceptance/bundle/invariant/onlyb.go",
			want: []string{"bundle/invariant/b"},
		},
		// OnlyB's local configPath is not the function of the same name.
		{
			diff: "M\tacceptance/bundle/invariant/unused.go",
		},
		{
			diff: "M\tacceptance/bundle/invariant/onlyc.go",
			want: []string{"bundle/invariant/c", "bundle/invariant/d"},
		},
		{
			diff: "M\tacceptance/bundle/invariant/kinds.go",
			want: []string{"bundle/invariant/c", "bundle/invariant/d"},
		},
		{
			diff: "M\tacceptance/bundle/invariant/harness.go",
			want: all,
		},
		{
			diff: "M\tacceptance/bundle/invariant/init.go",
			want: all,
		},
		{
			diff: "M\tacceptance/bundle/invariant/sideeffect.go",
			want: all,
		},
		{
			diff: "M\tacceptance/bundle/invariant/x_test.go",
		},
		// A deleted file's users can't be told any more.
		{
			diff: "D\tacceptance/bundle/invariant/gone.go",
			want: all,
		},
	} {
		t.Run(tc.diff, func(t *testing.T) {
			assert.Equal(t, tc.want, selectedDirs(selection.FromDiff(root, tc.diff, dirs, nil, 100)))
		})
	}
}

// A dot import names the package's members bare, which the mapping doesn't follow, so a change
// to the package selects every suite.
func TestFromDiffInvariantDotImport(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"bundle/invariant/shared.go":   "package invariant\n\nfunc Shared() {}\n",
		"bundle/invariant/other.go":    "package invariant\n\nfunc Other() {}\n",
		"runner_test.go":               "package acceptance\n\nimport \"testing\"\n\nfunc TestInvariant(t *testing.T) {}\n",
		"bundle/invariant/a/test.toml": "",
		"bundle/invariant/a/suite.go":  "package a\n\nimport . \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { Shared() }\n",
		"bundle/invariant/b/test.toml": "",
		"bundle/invariant/b/suite.go":  "package b\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { invariant.Other() }\n",
	}
	for path, contents := range files {
		path = filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	dirs := map[string]bool{"bundle/invariant/a": true, "bundle/invariant/b": true}
	assert.Equal(t, []string{"bundle/invariant/a", "bundle/invariant/b"}, selectedDirs(selection.FromDiff(root, "M\tacceptance/bundle/invariant/shared.go", dirs, nil, 100)))
}

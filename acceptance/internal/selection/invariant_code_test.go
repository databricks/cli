package selection_test

import (
	"os"
	"path/filepath"
	"slices"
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
			require.NotEmpty(t, selected)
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
		"bundle/invariant/shared.go":  "package invariant\n\nfunc Shared() { _ = thing{} }\n",
		"bundle/invariant/thing.go":   "package invariant\n\ntype thing struct{}\n",
		"bundle/invariant/method.go":  "package invariant\n\nfunc (thing) m() {}\n",
		"bundle/invariant/onlyb.go":   "package invariant\n\nfunc OnlyB() { configPath := 1; _ = configPath }\n",
		"bundle/invariant/unused.go":  "package invariant\n\nfunc configPath() {}\n",
		"bundle/invariant/harness.go": "package invariant\n\nfunc Harness() {}\n",
		"bundle/invariant/init.go":    "package invariant\n\nfunc init() {}\n",
		"bundle/invariant/x_test.go":  "package invariant\n",
		// Suite a uses Shared, suite b OnlyB; the harness outside the package runs for both.
		"bundle/invariant/a/test.toml": "",
		"bundle/invariant/a/suite.go":  "package a\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { invariant.Shared() }\n",
		"bundle/invariant/b/test.toml": "",
		"bundle/invariant/b/suite.go":  "package b\n\nimport inv \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { inv.OnlyB() }\n",
		"runner_test.go":               "package acceptance\n\nimport \"github.com/databricks/cli/acceptance/bundle/invariant\"\n\nfunc run() { invariant.Harness() }\n",
	}
	for path, contents := range files {
		path = filepath.Join(root, filepath.FromSlash(path))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	dirs := map[string]bool{"bundle/invariant/a": true, "bundle/invariant/b": true}

	for _, tc := range []struct {
		diff string
		want []string
	}{
		{"M\tacceptance/bundle/invariant/shared.go", []string{"bundle/invariant/a"}},
		{"M\tacceptance/bundle/invariant/thing.go", []string{"bundle/invariant/a"}},
		{"M\tacceptance/bundle/invariant/method.go", []string{"bundle/invariant/a"}},
		{"M\tacceptance/bundle/invariant/onlyb.go", []string{"bundle/invariant/b"}},
		// OnlyB's local configPath is not the function of the same name.
		{"M\tacceptance/bundle/invariant/unused.go", nil},
		{"M\tacceptance/bundle/invariant/harness.go", []string{"bundle/invariant/a", "bundle/invariant/b"}},
		{"M\tacceptance/bundle/invariant/init.go", []string{"bundle/invariant/a", "bundle/invariant/b"}},
		{"M\tacceptance/bundle/invariant/x_test.go", nil},
		// A deleted file's users can't be told any more.
		{"D\tacceptance/bundle/invariant/gone.go", []string{"bundle/invariant/a", "bundle/invariant/b"}},
	} {
		t.Run(tc.diff, func(t *testing.T) {
			assert.Equal(t, tc.want, selectedDirs(selection.FromDiff(root, tc.diff, dirs, nil, 100)))
		})
	}
}

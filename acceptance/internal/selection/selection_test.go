package selection_test

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/databricks/cli/acceptance/internal"
	"github.com/databricks/cli/acceptance/internal/selection"
)

var testDirs = map[string]bool{
	"bundle/added":           true,
	"bundle/modified":        true,
	"bundle/regenerated":     true,
	"bundle/moved":           true,
	"bundle/untouched":       true,
	"bundle/invariant/jobs":  true,
	"bundle/invariant/apps":  true,
	"cmd/sync/nested":        true,
	"cmd/sync/nested/deeper": true,
}

// fromDiff selects against a root with no materialized configs, so no test dir contradicts a
// variant filter. TestFromDiffSkipsConfigNotInMatrix covers the case where one does.
func fromDiff(t *testing.T, diff string, limit int) selection.Result {
	return selection.FromDiff(t.TempDir(), diff, testDirs, nil, limit)
}

// diffLines joins name-status records the way `git diff --name-status` prints them.
func diffLines(lines ...string) string {
	return strings.Join(lines, "\n")
}

func TestFromDiffStatuses(t *testing.T) {
	diff := diffLines(
		"A\tacceptance/bundle/added/script",
		"M\tacceptance/bundle/modified/databricks.yml",
		"R100\tacceptance/bundle/old/script\tacceptance/bundle/moved/script",
		"M\tlibs/dyn/value.go",
	)
	result := fromDiff(t, diff, 10)
	assert.Zero(t, result.Dropped)
	assert.Equal(t, map[string][]string{
		"bundle/added":    nil,
		"bundle/modified": nil,
		"bundle/moved":    nil,
	}, result.Tests())
}

func TestFromDiffPriority(t *testing.T) {
	diff := diffLines(
		"R100\tacceptance/bundle/old/script\tacceptance/bundle/moved/script",
		"M\tacceptance/bundle/regenerated/output.txt",
		"M\tacceptance/bundle/modified/script",
		"A\tacceptance/bundle/added/script",
	)
	// The cap keeps added first, then a changed fixture, then a moved dir, and last a dir
	// where only the golden output was regenerated.
	scored := []string{"bundle/added", "bundle/modified", "bundle/moved", "bundle/regenerated"}
	for limit := 1; limit <= len(scored); limit++ {
		result := fromDiff(t, diff, limit)
		assert.Len(t, result.Selected, limit)
		assert.Equal(t, len(scored)-limit, result.Dropped, "limit=%d", limit)
		for _, dir := range scored[:limit] {
			assert.Contains(t, result.Tests(), dir, "limit=%d", limit)
		}
	}
}

func TestFromDiffScores(t *testing.T) {
	// Scores add up: a new dir counts as new (5) plus its fixtures (5) plus its goldens
	// (1); a dir whose script and golden both changed counts 5+1. A dir that only moved
	// scores the move alone, since the identical renames it brings along are not changes.
	diff := diffLines(
		"A\tacceptance/bundle/added/script",
		"A\tacceptance/bundle/added/output.txt",
		"M\tacceptance/bundle/modified/script",
		"M\tacceptance/bundle/modified/output.txt",
		"R100\tacceptance/bundle/old/script\tacceptance/bundle/moved/script",
		"R100\tacceptance/bundle/old/output.txt\tacceptance/bundle/moved/output.txt",
		"M\tacceptance/bundle/regenerated/output.txt",
		"M\tacceptance/bundle/untouched/databricks.yml",
	)
	result := fromDiff(t, diff, 10)
	scores := map[string]int{}
	for _, test := range result.Selected {
		scores[test.Dir] = test.Score
	}
	assert.Equal(t, map[string]int{
		"bundle/added":       11,
		"bundle/modified":    6,
		"bundle/untouched":   5,
		"bundle/moved":       1,
		"bundle/regenerated": 1,
	}, scores)
}

func TestFromDiffFixtureBeatsOutputInSameDir(t *testing.T) {
	// A dir with both a fixture and an output change ranks as a fixture change.
	diff := diffLines(
		"M\tacceptance/bundle/modified/output.txt",
		"M\tacceptance/bundle/modified/databricks.yml",
		"M\tacceptance/bundle/regenerated/out.requests.txt",
	)
	result := fromDiff(t, diff, 1)
	assert.Equal(t, map[string][]string{"bundle/modified": nil}, result.Tests())
	assert.Equal(t, 1, result.Dropped)
}

func TestFromDiffNestedFixture(t *testing.T) {
	// "out" is matched against the path relative to the test dir, so a file in a
	// subdirectory is a fixture even when its own name starts with "out".
	diff := diffLines(
		"M\tacceptance/bundle/modified/subdir/outer.py",
		"M\tacceptance/bundle/regenerated/output.txt",
	)
	result := fromDiff(t, diff, 1)
	assert.Equal(t, map[string][]string{"bundle/modified": nil}, result.Tests())
	assert.Equal(t, 1, result.Dropped)
}

func TestFromDiffInvariantConfigRanksAsFixture(t *testing.T) {
	// The invariant config is the fixture its dirs are generated from, so it outranks
	// a dir whose output was regenerated.
	diff := diffLines(
		"M\tacceptance/bundle/regenerated/output.txt",
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
	)
	result := fromDiff(t, diff, 2)
	assert.NotContains(t, result.Tests(), "bundle/regenerated")
	assert.Equal(t, 1, result.Dropped)
}

func TestFromDiffNewInvariantConfig(t *testing.T) {
	// A new invariant config adds a variant of every invariant dir, so it scores as a new
	// test on top of the fixture change. Changing an existing config, or adding one of its
	// -init.sh companions, only changes how an existing variant runs.
	for status, want := range map[string]int{"A": 10, "M": 5} {
		result := fromDiff(t, diffLines(status+"\tacceptance/bundle/invariant/configs/job.yml.tmpl"), 10)
		assert.Equal(t, want, result.Selected[0].Score, "status=%s", status)
	}

	result := fromDiff(t, diffLines("A\tacceptance/bundle/invariant/configs/job.yml.tmpl-init.sh"), 10)
	assert.Equal(t, 5, result.Selected[0].Score)
}

func TestFromDiffTwoInvariantConfigs(t *testing.T) {
	// Two changed configs restrict the invariant dirs to the variants of both, as filters
	// naming the same key are alternatives.
	diff := diffLines(
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
		"M\tacceptance/bundle/invariant/configs/pipeline.yml.tmpl",
	)
	result := fromDiff(t, diff, 10)
	both := []string{"INPUT_CONFIG=job.yml.tmpl", "INPUT_CONFIG=pipeline.yml.tmpl"}
	assert.Equal(t, map[string][]string{
		"bundle/invariant/jobs": both,
		"bundle/invariant/apps": both,
	}, result.Tests())
}

func TestFromDiffConfigAndItsInitScript(t *testing.T) {
	// A config and its setup script name the same variant, so the filter is kept.
	diff := diffLines(
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl-init.sh",
	)
	result := fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/jobs": {"INPUT_CONFIG=job.yml.tmpl"},
		"bundle/invariant/apps": {"INPUT_CONFIG=job.yml.tmpl"},
	}, result.Tests())
}

func TestFromDiffHyphenatedConfigName(t *testing.T) {
	// The companion script names the config it belongs to, whose own name may contain a
	// hyphen: only the exact suffix is stripped.
	diff := diffLines("M\tacceptance/bundle/invariant/configs/my-config.yml.tmpl-init.sh")
	result := fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/jobs": {"INPUT_CONFIG=my-config.yml.tmpl"},
		"bundle/invariant/apps": {"INPUT_CONFIG=my-config.yml.tmpl"},
	}, result.Tests())
}

func TestFromDiffMovedDirWithNewConfig(t *testing.T) {
	// The move is a change to the dir itself, so it runs every variant, including the one
	// the new config adds, and scores the move.
	diff := diffLines(
		"A\tacceptance/bundle/invariant/configs/job.yml.tmpl",
		"R100\tacceptance/bundle/invariant/old/script\tacceptance/bundle/invariant/jobs/script",
	)
	result := fromDiff(t, diff, 10)
	scores := map[string]int{}
	for _, test := range result.Selected {
		scores[test.Name()] = test.Score
	}
	assert.Equal(t, 1, scores["bundle/invariant/jobs"])
	assert.Nil(t, result.Tests()["bundle/invariant/jobs"])
}

func TestFromDiffNewConfigScoresOnlyItsVariant(t *testing.T) {
	// Each variant is scored on its own: adding one config makes that config's variant new
	// without making the variant of a config that was merely changed look new too.
	diff := diffLines(
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
		"A\tacceptance/bundle/invariant/configs/pipeline.yml.tmpl",
	)
	result := fromDiff(t, diff, 10)
	scores := map[string]int{}
	for _, test := range result.Selected {
		scores[test.Name()] = test.Score
	}
	assert.Equal(t, map[string]int{
		"bundle/invariant/apps/INPUT_CONFIG=job.yml.tmpl":      5,
		"bundle/invariant/apps/INPUT_CONFIG=pipeline.yml.tmpl": 10,
		"bundle/invariant/jobs/INPUT_CONFIG=job.yml.tmpl":      5,
		"bundle/invariant/jobs/INPUT_CONFIG=pipeline.yml.tmpl": 10,
	}, scores)
}

func TestFromDiffNestedDir(t *testing.T) {
	// A file maps to the innermost test dir that owns it.
	diff := diffLines("M\tacceptance/cmd/sync/nested/deeper/script")
	result := fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{"cmd/sync/nested/deeper": nil}, result.Tests())
}

func TestFromDiffInvariantConfig(t *testing.T) {
	// A changed invariant config re-enables every invariant dir, restricted to that config.
	diff := diffLines("M\tacceptance/bundle/invariant/configs/job.yml.tmpl")
	result := fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/jobs": {"INPUT_CONFIG=job.yml.tmpl"},
		"bundle/invariant/apps": {"INPUT_CONFIG=job.yml.tmpl"},
	}, result.Tests())
}

func TestFromDiffInvariantConfigAndDir(t *testing.T) {
	// A non-config change to an invariant dir unlocks all of its variants; the
	// regenerated test.toml files are ignored.
	diff := diffLines(
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
		"M\tacceptance/bundle/invariant/jobs/script",
		"M\tacceptance/bundle/invariant/apps/out.test.toml",
	)
	result := fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/jobs": nil,
		"bundle/invariant/apps": {"INPUT_CONFIG=job.yml.tmpl"},
	}, result.Tests())
}

func TestFromDiffEmptyDiff(t *testing.T) {
	result := fromDiff(t, "", 10)
	assert.Empty(t, result.Tests())
	assert.Zero(t, result.Dropped)
}

func TestFromDiffInvariantTestToml(t *testing.T) {
	// test.toml is hand-written, so changing it selects the dir it belongs to. out.test.toml
	// next to it is generated whenever the matrix changes, and selects nothing.
	result := fromDiff(t, diffLines("M\tacceptance/bundle/invariant/jobs/test.toml"), 10)
	assert.Equal(t, map[string][]string{"bundle/invariant/jobs": nil}, result.Tests())

	result = fromDiff(t, diffLines("M\tacceptance/bundle/invariant/jobs/out.test.toml"), 10)
	assert.Empty(t, result.Tests())
}

func TestFromDiffInvariantDocs(t *testing.T) {
	// A file beside the suites is shared by all of them, but a doc there or in a suite runs in none.
	result := fromDiff(t, diffLines("M\tacceptance/bundle/invariant/workers/worker.py"), 10)
	assert.Equal(t, map[string][]string{"bundle/invariant/jobs": nil, "bundle/invariant/apps": nil}, result.Tests())

	result = fromDiff(t, diffLines(
		"M\tacceptance/bundle/invariant/DESIGN.md",
		"A\tacceptance/bundle/invariant/jobs/README.md",
	), 10)
	assert.Empty(t, result.Tests())
}

func TestFromDiffSkipsConfigNotInMatrix(t *testing.T) {
	// An invariant dir that does not run the changed config would be selected with every
	// variant skipped, spending the limit on a test that runs nothing.
	root := t.TempDir()
	for dir, configs := range map[string]string{
		"bundle/invariant/jobs": `["job.yml.tmpl", "app.yml.tmpl"]`,
		"bundle/invariant/apps": `["app.yml.tmpl"]`,
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
		contents := "EnvMatrix.INPUT_CONFIG = " + configs + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, "test.toml"), []byte(contents), 0o644))
	}

	diff := diffLines("M\tacceptance/bundle/invariant/configs/job.yml.tmpl")
	result := selection.FromDiff(root, diff, testDirs, nil, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/jobs": {"INPUT_CONFIG=job.yml.tmpl"},
	}, result.Tests())
}

func TestFromDiffFixtureSources(t *testing.T) {
	// The test.toml files merge as the harness merges them: bundle/ subscribes its tests,
	// bundle/untouched opts out, and cmd/sync/nested subscribes to another fixture.
	root := t.TempDir()
	for dir, contents := range map[string]string{
		"bundle":           "Fixtures.ptytest = true\n",
		"bundle/untouched": "Fixtures.ptytest = false\n",
		"cmd/sync/nested":  "Fixtures.wheel = true\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, dir, "test.toml"), []byte(contents), 0o644))
	}
	fixtures := map[string]internal.Fixture{
		"ptytest": {Sources: []string{"acceptance/fixtures/ptytest/", "acceptance/internal/ptytest/"}},
		"wheel":   {Sources: []string{"acceptance/fixtures/wheel/"}},
	}
	subscribers := map[string][]string{
		"bundle/added":          nil,
		"bundle/modified":       nil,
		"bundle/regenerated":    nil,
		"bundle/moved":          nil,
		"bundle/invariant/jobs": nil,
		"bundle/invariant/apps": nil,
	}

	for _, line := range []string{
		"M\tacceptance/internal/ptytest/terminal.go",
		"A\tacceptance/fixtures/ptytest/new.go",
		"D\tacceptance/fixtures/ptytest/old.go",
		// A file that moves out of a fixture changed it too.
		"R100\tacceptance/internal/ptytest/moved.go\tacceptance/internal/other/moved.go",
	} {
		t.Run(line, func(t *testing.T) {
			result := selection.FromDiff(root, diffLines(line), testDirs, fixtures, 10)
			assert.Equal(t, subscribers, result.Tests())
		})
	}

	// A test the branch changed ranks above one that only subscribes, and one that does both
	// above either. A changed invariant config narrows a dir to one variant, but the fixture
	// changed what every variant runs on.
	diff := diffLines(
		"M\tacceptance/fixtures/ptytest/ptytest.go",
		"M\tacceptance/cmd/sync/nested/deeper/databricks.yml",
		"M\tacceptance/bundle/modified/databricks.yml",
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
	)
	result := selection.FromDiff(root, diff, testDirs, fixtures, 3)
	assert.Equal(t, []selection.Test{
		{Dir: "bundle/invariant/apps", Score: 7},
		{Dir: "bundle/invariant/jobs", Score: 7},
		{Dir: "bundle/modified", Score: 7},
	}, result.Selected)
	assert.Equal(t, 4, result.Dropped)

	// A moved test that subscribes still ranks below a test the branch edited.
	result = selection.FromDiff(root, diffLines(
		"R100\tacceptance/bundle/old/script\tacceptance/bundle/moved/script",
		"M\tacceptance/internal/ptytest/terminal.go",
		"M\tacceptance/cmd/sync/nested/databricks.yml",
	), testDirs, fixtures, 10)
	assert.Equal(t, selection.Test{Dir: "cmd/sync/nested", Score: 5}, result.Selected[0])
	assert.Contains(t, result.Selected, selection.Test{Dir: "bundle/moved", Score: 3})

	// A test dir nested in a subscribing one inherits the subscription.
	result = selection.FromDiff(root, diffLines("M\tacceptance/fixtures/wheel/wheel.go"), testDirs, fixtures, 10)
	assert.Equal(t, []selection.Test{{Dir: "cmd/sync/nested", Score: 2}, {Dir: "cmd/sync/nested/deeper", Score: 2}}, result.Selected)

	// A fixture with no Sources, like the CLI, a change elsewhere, or a file in a source
	// directory that the fixture doesn't build selects nothing.
	result = selection.FromDiff(root, diffLines(
		"M\tacceptance/fixtures/cli/cli.go",
		"M\tacceptance/internal/fixture.go",
		"M\tacceptance/internal/ptytest/README.md",
		"M\tacceptance/internal/ptytest/terminal_test.go",
		"M\tacceptance/internal/ptytest/testdata/cases.toml",
	), testDirs, fixtures, 10)
	assert.Empty(t, result.Selected)
}

func TestFromDiffRenameOutOfTestDir(t *testing.T) {
	// The dir that lost the file may no longer pass, so it runs in full. The whole dir moving
	// away is different: its old dir is gone, so only the new one is selected.
	diff := diffLines("R100\tacceptance/bundle/modified/databricks.yml\tdocs/example.yml")
	result := fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{"bundle/modified": nil}, result.Tests())

	diff = diffLines("R100\tacceptance/bundle/old/script\tacceptance/bundle/moved/script")
	result = fromDiff(t, diff, 10)
	assert.Equal(t, map[string][]string{"bundle/moved": nil}, result.Tests())
}

func TestFromDiffMovedScoresMoveAndChange(t *testing.T) {
	// Only an identical rename is a pure move. A rename that rewrote the script, or a move
	// that came with another change, is scored for the change as well.
	scoreOf := func(diff, name string) int {
		for _, test := range fromDiff(t, diff, 10).Selected {
			if test.Name() == name {
				return test.Score
			}
		}
		return 0
	}

	moved := "acceptance/bundle/old/script\tacceptance/bundle/moved/script"
	assert.Equal(t, 1, scoreOf(diffLines("R100\t"+moved), "bundle/moved"))
	assert.Equal(t, 5, scoreOf(diffLines("R090\t"+moved), "bundle/moved"))
	assert.Equal(t, 6, scoreOf(diffLines(
		"R100\t"+moved,
		"M\tacceptance/bundle/moved/databricks.yml",
	), "bundle/moved"))
}

func TestFromDiffTiesAreAlphabetical(t *testing.T) {
	// Tests that score the same are ordered by name, so the limit cuts the same set whatever
	// order the diff lists the changed files in.
	lines := []string{
		"M\tacceptance/bundle/invariant/configs/pipeline.yml.tmpl",
		"M\tacceptance/bundle/invariant/configs/job.yml.tmpl",
	}
	expected := []string{
		"bundle/invariant/apps/INPUT_CONFIG=job.yml.tmpl",
		"bundle/invariant/apps/INPUT_CONFIG=pipeline.yml.tmpl",
	}

	for _, diff := range []string{diffLines(lines...), diffLines(lines[1], lines[0])} {
		result := fromDiff(t, diff, 2)
		var names []string
		for _, test := range result.Selected {
			names = append(names, test.Name())
		}
		assert.Equal(t, expected, names)
	}
}

// tools/testmask skips the PR cloud run when the selection leaves it no test enabled for
// cloud, and it tells by rules of its own. Its tests take the same cases
// (TestNeedsCloudRunAgreesWithTheSelection): a case changed to fit a new rule here fails
// there until tools/testmask/cloud.go follows.
func TestFromDiffAgreesWithTestmask(t *testing.T) {
	var shared struct {
		Files    map[string]string
		Fixtures map[string][]string
		Cases    []struct {
			Name     string
			Changed  []string
			CloudRun bool
		}
	}
	_, err := toml.DecodeFile(filepath.Join("testdata", "cloud_run.toml"), &shared)
	require.NoError(t, err)
	require.NotEmpty(t, shared.Cases)

	repo := t.TempDir()
	for name, contents := range shared.Files {
		path := filepath.Join(repo, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	// The harness finds the tests and loads their test.toml files from the acceptance directory.
	t.Chdir(filepath.Join(repo, "acceptance"))
	dirs, err := selection.AllTestDirs(".")
	require.NoError(t, err)
	fixtures := map[string]internal.Fixture{}
	for name, sources := range shared.Fixtures {
		fixtures[name] = internal.Fixture{Sources: sources}
	}

	for _, tc := range shared.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			// tools/testmask sees the names of the changed files only, so the answer must not
			// depend on whether a file was added, modified or deleted.
			for _, status := range []string{"A", "M", "D"} {
				var lines []string
				for _, file := range tc.Changed {
					lines = append(lines, status+"\t"+file)
				}
				result := selection.FromDiff(".", diffLines(lines...), dirs, fixtures, math.MaxInt)

				// On cloud, the harness skips a selected test unless its test.toml files set Cloud.
				var cloud []string
				for _, test := range result.Selected {
					config, _ := internal.LoadConfig(t, test.Dir)
					if config.Cloud != nil && *config.Cloud {
						cloud = append(cloud, test.Name())
					}
				}
				assert.Equal(t, tc.CloudRun, len(cloud) > 0, "status %s: cloud tests selected: %v", status, cloud)
			}
		})
	}
}

func TestFromGitExclusionChanges(t *testing.T) {
	const before = "Cloud = false\nEnvMatrixExclude.old = [\"INPUT_CONFIG=old.yml.tmpl\"]\n"
	const added = before + "EnvMatrixExclude.new = [\"INPUT_CONFIG=new.yml.tmpl\"]\n"
	for _, tc := range []struct {
		name    string
		before  string
		after   string
		parent  string
		script  bool
		stage   bool
		commit  bool
		wantDir bool
	}{
		{name: "added exclusion", before: before, after: added},
		{name: "first exclusion", before: "Cloud = false\n", after: "Cloud = false\nEnvMatrixExclude.new = [\"INPUT_CONFIG=new.yml.tmpl\"]\n"},
		{name: "empty config", before: "", after: "EnvMatrixExclude.new = [\"INPUT_CONFIG=new.yml.tmpl\"]\n"},
		{name: "staged exclusion", before: before, after: added, stage: true},
		{name: "committed exclusion", before: before, after: added, stage: true, commit: true},
		{name: "removed exclusion", before: before, after: "Cloud = false\n", wantDir: true},
		{name: "replaced exclusion", before: before, after: "Cloud = false\nEnvMatrixExclude.old = [\"INPUT_CONFIG=new.yml.tmpl\"]\n", wantDir: true},
		{name: "other setting changed", before: before, after: strings.Replace(added, "false", "true", 1), wantDir: true},
		{name: "script changed too", before: before, after: added, script: true, wantDir: true},
		{name: "invalid config", before: before, after: added + "invalid = [\n", wantDir: true},
		{name: "invalid rule type", before: before, after: before + "EnvMatrixExclude.new = 1\n", wantDir: true},
		{name: "unknown setting", before: before, after: added + "Unknown = true\n", wantDir: true},
		{name: "overrides inherited exclusion", before: before, after: added, parent: "EnvMatrixExclude.new = [\"INPUT_CONFIG=other.yml.tmpl\"]\n", wantDir: true},
		{name: "distinct inherited exclusion", before: before, after: added, parent: "EnvMatrixExclude.other = [\"INPUT_CONFIG=other.yml.tmpl\"]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			t.Chdir(repo)
			runSelectionGit(t, "init", "--quiet", "--initial-branch=main")
			root := filepath.Join(repo, "acceptance")
			dir := "bundle/invariant/jobs"
			configPath := filepath.Join(root, dir, "test.toml")
			scriptPath := filepath.Join(root, dir, "script")
			require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o755))
			require.NoError(t, os.WriteFile(configPath, []byte(tc.before), 0o644))
			require.NoError(t, os.WriteFile(scriptPath, []byte("echo before\n"), 0o644))
			if tc.parent != "" {
				require.NoError(t, os.WriteFile(filepath.Join(root, "bundle/invariant/test.toml"), []byte(tc.parent), 0o644))
			}
			runSelectionGit(t, "add", ".")
			runSelectionGit(t, "commit", "--quiet", "-m", "baseline")
			runSelectionGit(t, "update-ref", "refs/remotes/origin/main", "HEAD")
			require.NoError(t, os.WriteFile(configPath, []byte(tc.after), 0o644))
			if tc.script {
				require.NoError(t, os.WriteFile(scriptPath, []byte("echo after\n"), 0o644))
			}
			if tc.stage {
				runSelectionGit(t, "add", ".")
			}
			if tc.commit {
				runSelectionGit(t, "commit", "--quiet", "-m", "add exclusion")
			}

			// Both the inspection command (repo root) and harness (acceptance/) use FromGit.
			for _, cwd := range []string{repo, root} {
				t.Chdir(cwd)
				result, err := selection.FromGit(root, "", map[string]bool{dir: true}, nil, 10)
				require.NoError(t, err)
				want := map[string][]string{}
				if tc.wantDir {
					want[dir] = nil
				}
				assert.Equal(t, want, result.Tests())
			}
		})
	}
}

func TestFromGitExplicitBase(t *testing.T) {
	// A stacked merge-queue group: main, an earlier group's commit that adds one test, and
	// this group's commit that adds another and only adds an exclusion to an invariant
	// config. Its checkout is shallow and has no origin/main, only the fetched base commit.
	const config = "bundle/invariant/jobs/test.toml"
	const before = "Cloud = false\n"
	const added = before + "EnvMatrixExclude.new = [\"INPUT_CONFIG=new.yml.tmpl\"]\n"
	dirs := map[string]bool{"bundle/earlier": true, "bundle/this": true, "bundle/invariant/jobs": true}

	origin := t.TempDir()
	t.Chdir(origin)
	write := func(path, contents string) {
		path = filepath.Join(origin, "acceptance", path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	commit := func(message string) string {
		runSelectionGit(t, "add", ".")
		runSelectionGit(t, "commit", "--quiet", "-m", message)
		return strings.TrimSpace(runSelectionGit(t, "rev-parse", "HEAD"))
	}
	runSelectionGit(t, "init", "--quiet", "--initial-branch=main")
	write(config, before)
	write("bundle/invariant/jobs/script", "echo\n")
	commit("main")
	runSelectionGit(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	write("bundle/earlier/script", "echo\n")
	write(config, "Cloud = true\n")
	earlier := commit("earlier group")
	write("bundle/this/script", "echo\n")
	write(config, strings.Replace(added, "false", "true", 1))
	commit("this group")

	root := filepath.Join(origin, "acceptance")
	// The selection a test script runs in its own repo must not see the outer run's base.
	t.Setenv(selection.BaseEnvVar, strings.Repeat("0", 40))
	result, err := selection.FromGit(root, "", dirs, nil, 10)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"bundle/earlier": nil, "bundle/this": nil, "bundle/invariant/jobs": nil}, result.Tests())

	result, err = selection.FromGit(root, earlier, dirs, nil, 10)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"bundle/this": nil}, result.Tests())

	shallow := filepath.Join(t.TempDir(), "shallow")
	// Without --no-local, git ignores --depth for a local path.
	runSelectionGit(t, "clone", "--quiet", "--no-local", "--depth=1", "--no-tags", origin, shallow)
	t.Chdir(shallow)
	assert.Equal(t, "true", strings.TrimSpace(runSelectionGit(t, "rev-parse", "--is-shallow-repository")))
	runSelectionGit(t, "update-ref", "-d", "refs/remotes/origin/main")
	runSelectionGit(t, "fetch", "--quiet", "--depth=1", "--no-tags", "origin", earlier)
	result, err = selection.FromGit(filepath.Join(shallow, "acceptance"), earlier, dirs, nil, 10)
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{"bundle/this": nil}, result.Tests())

	_, err = selection.FromGit(filepath.Join(shallow, "acceptance"), "", dirs, nil, 10)
	assert.ErrorContains(t, err, "git diff --merge-base origin/main failed")

	_, err = selection.FromGit(filepath.Join(shallow, "acceptance"), strings.Repeat("0", 40), dirs, nil, 10)
	assert.ErrorContains(t, err, "git diff "+strings.Repeat("0", 40)+" failed")
}

// runSelectionGit runs git with a fixed identity and returns its output.
func runSelectionGit(t *testing.T, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.test", "-c", "commit.gpgsign=false"}, args...)
	out, err := exec.Command("git", args...).CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return string(out)
}

func TestFromDiffFixtureNarrowsInvariantTests(t *testing.T) {
	// The invariant tests subscribe for the configs that use the fixture: those configs are
	// the variants a change to it selects, unless the test's own script uses it as well.
	root := t.TempDir()
	matrix := "EnvMatrix.INPUT_CONFIG = [\"job.yml.tmpl\", \"py.yml.tmpl\"]\n"
	for path, contents := range map[string]string{
		"bundle/invariant/test.toml":                   "Fixtures.wheel = true\n",
		"bundle/invariant/configs/job.yml.tmpl":        "",
		"bundle/invariant/configs/py.yml.tmpl":         "",
		"bundle/invariant/configs/py.yml.tmpl-init.sh": "uv pip install \"$DATABRICKS_BUNDLES_WHEEL\"\n",
		"bundle/invariant/no_drift/script":             "",
		"bundle/invariant/no_drift/test.toml":          matrix,
		"bundle/invariant/bitmap/script":               "python -m x < $DATABRICKS_BUNDLES_WHEEL\n",
		"bundle/invariant/bitmap/test.toml":            matrix,
		"bundle/invariant/job_only/script":             "",
		"bundle/invariant/job_only/test.toml":          "EnvMatrix.INPUT_CONFIG = [\"job.yml.tmpl\"]\n",
	} {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(contents), 0o644))
	}
	dirs := map[string]bool{"bundle/invariant/no_drift": true, "bundle/invariant/bitmap": true, "bundle/invariant/job_only": true}
	diff := diffLines("M\tpython/databricks/bundles/core.py")

	wheel := internal.Fixture{Sources: []string{"python/databricks/"}, Uses: regexp.MustCompile(`\bDATABRICKS_BUNDLES_WHEEL\b`)}
	result := selection.FromDiff(root, diff, dirs, map[string]internal.Fixture{"wheel": wheel}, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/no_drift": {"INPUT_CONFIG=py.yml.tmpl"},
		"bundle/invariant/bitmap":   nil,
	}, result.Tests())

	// Each variant scores for what selected it: the changed config as a change, the config
	// that uses the fixture as a subscription.
	both := diffLines("M\tpython/databricks/bundles/core.py", "M\tacceptance/bundle/invariant/configs/job.yml.tmpl")
	result = selection.FromDiff(root, both, map[string]bool{"bundle/invariant/no_drift": true}, map[string]internal.Fixture{"wheel": wheel}, 10)
	assert.Equal(t, []selection.Test{
		{Dir: "bundle/invariant/no_drift", Filter: "INPUT_CONFIG=job.yml.tmpl", Score: 5},
		{Dir: "bundle/invariant/no_drift", Filter: "INPUT_CONFIG=py.yml.tmpl", Score: 2},
	}, result.Selected)

	// A script.prepare above the tests that uses the fixture runs with every variant.
	require.NoError(t, os.WriteFile(filepath.Join(root, "bundle/invariant/script.prepare"), []byte("ls $DATABRICKS_BUNDLES_WHEEL\n"), 0o644))
	result = selection.FromDiff(root, diff, dirs, map[string]internal.Fixture{"wheel": wheel}, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/no_drift": nil,
		"bundle/invariant/bitmap":   nil,
		"bundle/invariant/job_only": nil,
	}, result.Tests())
	require.NoError(t, os.Remove(filepath.Join(root, "bundle/invariant/script.prepare")))

	// Without a pattern to tell which configs use it, every variant runs.
	wheel.Uses = nil
	result = selection.FromDiff(root, diff, dirs, map[string]internal.Fixture{"wheel": wheel}, 10)
	assert.Equal(t, map[string][]string{
		"bundle/invariant/no_drift": nil,
		"bundle/invariant/bitmap":   nil,
		"bundle/invariant/job_only": nil,
	}, result.Tests())
}

func TestResultKeep(t *testing.T) {
	// The limit applies after the tests a run skips are dropped, which don't count as cut.
	result := selection.Result{Selected: []selection.Test{
		{Dir: "a", Score: 5}, {Dir: "local", Score: 5}, {Dir: "b", Filter: "X=1", Score: 2}, {Dir: "b", Filter: "X=2", Score: 2}, {Dir: "c", Score: 1},
	}, Limit: math.MaxInt}
	kept := result.Keep(func(dir string) bool { return dir != "local" }, 3)
	assert.Equal(t, selection.Result{Selected: []selection.Test{
		{Dir: "a", Score: 5}, {Dir: "b", Filter: "X=1", Score: 2}, {Dir: "b", Filter: "X=2", Score: 2},
	}, Dropped: 1, Limit: 3}, kept)
}

func TestVariantsOfInvariantSuite(t *testing.T) {
	// TestInvariant materializes nothing, so a suite's variants come from its test.toml files,
	// merged as the harness merges them, with the exclusions applied. A stale out.test.toml
	// is not read.
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"bundle/test.toml":                       "EnvMatrix.DMS = [\"\", \"true\"]\n",
		"bundle/invariant/test.toml":             "EnvMatrix.INPUT_CONFIG = [\"a.yml.tmpl\", \"b.yml.tmpl\"]\n",
		"bundle/invariant/migrate/test.toml":     "EnvMatrix.DMS = [\"\"]\nEnvMatrixExclude.no_b = [\"INPUT_CONFIG=b.yml.tmpl\"]\n",
		"bundle/invariant/migrate/out.test.toml": "EnvMatrix.INPUT_CONFIG = [\"c.yml.tmpl\"]\n",
		"bundle/invariant/no_drift/test.toml":    "EnvMatrix.READPLAN = [\"\"]\n",
		"bundle/invariant/configs/a.yml.tmpl":    "",
	})
	assert.Equal(t, [][]string{{"DMS=", "INPUT_CONFIG=a.yml.tmpl"}}, selection.Variants(root, "bundle/invariant/migrate"))
	assert.Len(t, selection.Variants(root, "bundle/invariant/no_drift"), 4)

	dirs, err := selection.FindInvariantDirs(root)
	require.NoError(t, err)
	assert.Equal(t, []string{"bundle/invariant/migrate", "bundle/invariant/no_drift"}, dirs)
}

package internal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFixture(t *testing.T, srcDir, name, script, config string) {
	dir := filepath.Join(srcDir, name)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, FixtureScript), []byte(script), 0o644))
	if config != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, FixtureConfigFile), []byte(config), 0o644))
	}
}

func TestFixturesRunOncePerVaryValue(t *testing.T) {
	srcDir := t.TempDir()
	// Each run appends to a log outside FIXTURE_CACHE_DIR, so the test can count the runs.
	writeFixture(t, srcDir, "counted", `echo "$V" >> "$RUN_LOG"; echo "OUT=$FIXTURE_CACHE_DIR/x" >> "$FIXTURE_ENV"; echo "$FIXTURE_CACHE_DIR" >> "$FIXTURE_PATH"`, `Vary = ["V"]`)
	runLog := filepath.Join(t.TempDir(), "runs")
	f := NewFixtures(t.Context(), srcDir, t.TempDir(), append(os.Environ(), "RUN_LOG="+runLog, "V=default"))

	outs := map[string]string{}
	for _, env := range [][]string{{"V=a"}, {"V=b"}, {"V=a"}, {}} {
		inst, err := f.Start("counted", env)
		require.NoError(t, err)
		exports, err := inst.Wait(t.Context())
		require.NoError(t, err)
		require.Len(t, exports.Env, 1)
		require.Len(t, exports.Path, 1)
		outs[strings.Join(env, ",")] = exports.Env[0]
	}
	f.Close()

	runs, err := os.ReadFile(runLog)
	require.NoError(t, err)
	// The test that does not set V gets the value from the process environment.
	assert.Equal(t, "a\nb\ndefault\n", string(runs))
	assert.NotEqual(t, outs["V=a"], outs["V=b"])
}

func TestFixturesFailureOutputOnce(t *testing.T) {
	srcDir := t.TempDir()
	writeFixture(t, srcDir, "broken", "echo the build log; exit 3", "")
	f := NewFixtures(t.Context(), srcDir, t.TempDir(), os.Environ())
	defer f.Close()

	inst, err := f.Start("broken", []string{})
	require.NoError(t, err)
	_, err1 := inst.Wait(t.Context())
	_, err2 := inst.Wait(t.Context())
	require.Error(t, err1)
	require.Error(t, err2)
	assert.Contains(t, err1.Error(), "the build log")
	assert.NotContains(t, err2.Error(), "the build log")
	assert.Contains(t, err2.Error(), "fixture broken failed: exit status 3")
}

func TestFixturesUnknown(t *testing.T) {
	f := NewFixtures(t.Context(), t.TempDir(), t.TempDir(), os.Environ())
	defer f.Close()
	_, err := f.Start("missing", []string{})
	assert.ErrorContains(t, err, `unknown fixture "missing"`)
}

func TestFixturesUnknownConfigKey(t *testing.T) {
	srcDir := t.TempDir()
	writeFixture(t, srcDir, "typo", "true", `Varies = ["V"]`)
	f := NewFixtures(t.Context(), srcDir, t.TempDir(), os.Environ())
	defer f.Close()
	_, err := f.Start("typo", []string{"V=1"})
	assert.ErrorContains(t, err, `fixture "typo": unknown keys in fixture.toml: [Varies]`)
}

func TestFixturesBuildDirWithSameName(t *testing.T) {
	srcDir := t.TempDir()
	writeFixture(t, srcDir, "selection", `echo "OUT=$FIXTURE_CACHE_DIR" >> "$FIXTURE_ENV"`, "")
	buildDir := t.TempDir()
	// A file with the fixture's name, as the harness before fixtures left it.
	require.NoError(t, os.WriteFile(filepath.Join(buildDir, "selection"), []byte("binary"), 0o755))
	f := NewFixtures(t.Context(), srcDir, buildDir, os.Environ())
	defer f.Close()

	inst, err := f.Start("selection", []string{})
	require.NoError(t, err)
	_, err = inst.Wait(t.Context())
	require.NoError(t, err)
}

func TestFixturesExportNativePaths(t *testing.T) {
	srcDir := t.TempDir()
	// Only the separators change: a trailing one is kept, so "${P}name" stays inside the directory.
	writeFixture(t, srcDir, "paths", `echo "P=$FIXTURE_CACHE_DIR/x/" >> "$FIXTURE_ENV"; echo "V=a/b" >> "$FIXTURE_ENV"; echo "$FIXTURE_CACHE_DIR/bin" >> "$FIXTURE_PATH"`, "")
	buildDir := t.TempDir()
	f := NewFixtures(t.Context(), srcDir, buildDir, os.Environ())
	defer f.Close()

	inst, err := f.Start("paths", []string{})
	require.NoError(t, err)
	exports, err := inst.Wait(t.Context())
	require.NoError(t, err)
	out := filepath.Join(buildDir, "fixtures", "paths")
	assert.Equal(t, []string{"P=" + filepath.Join(out, "x") + string(filepath.Separator), "V=a/b"}, exports.Env)
	assert.Equal(t, []string{filepath.Join(out, "bin")}, exports.Path)
}

func TestAddFixtureRepls(t *testing.T) {
	dir := t.TempDir()
	exports := []FixtureExports{
		{Env: []string{"CLI=" + filepath.Join(dir, "1.8.0", "databricks"), "PLAIN=1.8.0-x"}},
		{Repls: []ScriptRepl{{Literal: "1.8.0", New: "[CLI_VERSION]", Order: -100}}},
	}
	var repls testdiff.ReplacementsContext
	AddFixtureRepls(&repls, exports)

	// The path wins over the version in it, and values that are not paths are kept.
	in := filepath.Join(dir, "1.8.0", "databricks") + " 1.8.0 1.8.0-x"
	assert.Equal(t, "[CLI] [CLI_VERSION] [CLI_VERSION]-x", repls.Replace(in))
}

func TestFixturesInheritance(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.MkdirAll(filepath.Join("parent", "child"), 0o755))
	require.NoError(t, os.WriteFile("test.toml", []byte("Fixtures.cli = true\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join("parent", "test.toml"), []byte("Fixtures.wheel = true\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join("parent", "child", "test.toml"), []byte("Fixtures.wheel = false\n"), 0o644))

	parent, _ := LoadConfig(t, "parent")
	assert.Equal(t, map[string]bool{"cli": true, "wheel": true}, parent.Fixtures)
	child, _ := LoadConfig(t, filepath.Join("parent", "child"))
	assert.Equal(t, map[string]bool{"cli": true, "wheel": false}, child.Fixtures)
}

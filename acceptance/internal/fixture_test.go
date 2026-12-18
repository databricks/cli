package internal

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestFixtures(t *testing.T, registry map[string]Fixture, env []string) *Fixtures {
	f := NewFixtures(registry, t.TempDir(), t.TempDir(), env)
	t.Cleanup(func() { f.Close() })
	return f
}

func TestFixturesRunOncePerVaryValue(t *testing.T) {
	var mu sync.Mutex
	var runs []string
	registry := map[string]Fixture{"counted": {
		Vary: []string{"V"},
		Run: func(ctx context.Context, fx *FixtureContext) (FixtureExports, error) {
			mu.Lock()
			runs = append(runs, fx.Getenv("V"))
			mu.Unlock()
			return FixtureExports{Env: []string{"OUT=" + fx.CacheDir}}, nil
		},
	}}
	f := newTestFixtures(t, registry, []string{"V=default"})

	outs := map[string]string{}
	for _, env := range [][]string{{"V=a"}, {"V=b"}, {"V=a"}, {}} {
		inst, err := f.Start(t.Context(), "counted", env)
		require.NoError(t, err)
		exports, err := inst.Wait(t.Context())
		require.NoError(t, err)
		outs[strings.Join(env, ",")] = exports.Env[0]
	}
	f.Close()

	// The test that does not set V gets the value from the harness environment.
	assert.Equal(t, []string{"a", "b", "default"}, runs)
	// Each instance has its own cache directory.
	assert.NotEqual(t, outs["V=a"], outs["V=b"])
}

func TestFixturesFailureOutputOnce(t *testing.T) {
	registry := map[string]Fixture{"broken": {
		Run: func(ctx context.Context, fx *FixtureContext) (FixtureExports, error) {
			err := fx.Run(ctx, fx.CacheDir, nil, "go", "env", "-unknown-flag")
			return FixtureExports{}, err
		},
	}}
	f := newTestFixtures(t, registry, os.Environ())

	inst, err := f.Start(t.Context(), "broken", []string{})
	require.NoError(t, err)
	_, err1 := inst.Wait(t.Context())
	_, err2 := inst.Wait(t.Context())
	require.Error(t, err1)
	require.Error(t, err2)
	// The command line and what it printed, in the first error only.
	assert.Contains(t, err1.Error(), "$ go env -unknown-flag")
	assert.Contains(t, err1.Error(), "unknown-flag")
	assert.NotContains(t, err2.Error(), "$ go env")
	assert.Contains(t, err2.Error(), "fixture broken failed: exit status")
}

func TestFixturesPanic(t *testing.T) {
	registry := map[string]Fixture{"buggy": {
		Run: func(ctx context.Context, fx *FixtureContext) (FixtureExports, error) {
			panic("fixture bug")
		},
	}}
	f := newTestFixtures(t, registry, nil)

	inst, err := f.Start(t.Context(), "buggy", []string{})
	require.NoError(t, err)
	_, err = inst.Wait(t.Context())
	assert.ErrorContains(t, err, "fixture buggy failed: panic: fixture bug")
}

func TestFixturesUnknown(t *testing.T) {
	f := newTestFixtures(t, map[string]Fixture{}, nil)
	_, err := f.Start(t.Context(), "missing", []string{})
	assert.ErrorContains(t, err, `unknown fixture "missing"`)
}

func TestFixturesBuildDirWithSameName(t *testing.T) {
	registry := map[string]Fixture{"selection": {
		Run: func(ctx context.Context, fx *FixtureContext) (FixtureExports, error) {
			return FixtureExports{}, nil
		},
	}}
	buildDir := t.TempDir()
	// A file with the fixture's name, as the harness before fixtures left it.
	require.NoError(t, os.WriteFile(filepath.Join(buildDir, "selection"), []byte("binary"), 0o755))
	f := NewFixtures(registry, t.TempDir(), buildDir, nil)
	defer f.Close()

	inst, err := f.Start(t.Context(), "selection", []string{})
	require.NoError(t, err)
	_, err = inst.Wait(t.Context())
	require.NoError(t, err)
}

func TestFixturesUnsubscribed(t *testing.T) {
	registry := map[string]Fixture{
		"ptytest": {Uses: regexp.MustCompile(`\bptytest\b`)},
		"wheel":   {Uses: regexp.MustCompile(`\bDATABRICKS_BUNDLES_WHEEL\b`)},
		"cli":     {},
	}
	f := newTestFixtures(t, registry, nil)
	script := "trace ptytest -- $CLI version\necho $DATABRICKS_BUNDLES_WHEEL\n"

	assert.Equal(t, []string{"ptytest", "wheel"}, f.Unsubscribed(map[string]bool{"cli": true}, script))
	assert.Equal(t, []string{"wheel"}, f.Unsubscribed(map[string]bool{"ptytest": true}, script))
	// A child that drops an inherited fixture is checked like one that never had it.
	assert.Equal(t, []string{"ptytest"}, f.Unsubscribed(map[string]bool{"ptytest": false, "wheel": true}, script))
	assert.Empty(t, f.Unsubscribed(nil, "trace $CLI version\n"))
}

func TestAddFixtureRepls(t *testing.T) {
	dir := t.TempDir()
	exports := []FixtureExports{
		{Env: []string{"CLI=" + filepath.Join(dir, "1.8.0", "databricks"), "PLAIN=1.8.0-x"}},
		{Repls: []FixtureRepl{{Literal: "1.8.0", New: "[CLI_VERSION]"}}},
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

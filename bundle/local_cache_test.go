package bundle

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalCacheConventionalNamesShareRecovery(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, ".databricks", "bundle")
	recovery := []string{
		"default/resources.json",
		"default/resources.json.wal",
		"default/snapshots/plan.json",
		"default/sync-snapshots/snapshot.json",
		"default/released-deploy-locks.json",
		"default/python/input.json",
	}
	for _, relative := range recovery {
		path := filepath.Join(base, filepath.FromSlash(relative))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(relative), 0o600))
	}
	original := filepath.Join(root, "databricks.yml")
	require.NoError(t, os.WriteFile(original, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	for _, name := range config.FileNames {
		selected := filepath.Join(root, name)
		if selected != original {
			require.NoError(t, os.Rename(original, selected))
		}
		t.Setenv(env.RootVariable, selected)
		b, diags := mustLoad(t)
		require.Empty(t, diags)
		require.NotNil(t, b)
		got, err := b.ScopeLocalCacheDir(base)
		require.NoError(t, err)
		assert.Equal(t, base, got)
		for _, relative := range recovery {
			data, err := os.ReadFile(filepath.Join(got, filepath.FromSlash(relative)))
			require.NoError(t, err)
			assert.Equal(t, relative, string(data))
		}
		assert.NoDirExists(t, filepath.Join(base, "entrypoints"))
		original = selected
	}
}

func TestLocalCacheSelectionCreatesNoFiles(t *testing.T) {
	for _, name := range append(config.FileNames, "custom.json") {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			selected := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(selected, nil, 0o600))
			base := filepath.Join(root, "cache")
			b := &Bundle{ConfigFilePath: selected}
			_, err := b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.NoDirExists(t, base)

			// A path lookup must not need a writable cache or a filesystem lock.
			require.NoError(t, os.WriteFile(base, nil, 0o600))
			_, err = b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.FileExists(t, base)
		})
	}
}

func TestLocalCacheCustomEntrypointsAreIndependent(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(t.TempDir(), "shared")
	for _, name := range []string{"custom.json", "independent.yaml", "resources.json", "bundle[prod]+(x){y}^$.json"} {
		path := filepath.Join(root, name)
		require.NoError(t, os.WriteFile(path, nil, 0o600))
		got, err := (&Bundle{ConfigFilePath: path}).ScopeLocalCacheDir(base)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(base, "entrypoints", name+".d"), got)
	}
	assert.NoDirExists(t, base)
}

func TestLocalCacheRequiresSelectedConfig(t *testing.T) {
	_, err := (&Bundle{}).ScopeLocalCacheDir(t.TempDir())
	assert.ErrorContains(t, err, "without a bundle configuration file")
}

func TestLocalCacheRelativeBaseTracksWorkingDirectory(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	selected := filepath.Join(first, "databricks.yml")
	require.NoError(t, os.WriteFile(selected, nil, 0o600))
	b := &Bundle{ConfigFilePath: selected}
	for _, dir := range []string{first, second} {
		t.Chdir(dir)
		got, err := b.ScopeLocalCacheDir("cache")
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(dir, "cache"), got)
	}
}

func TestLocalCacheLongEntrypointsRetainRecovery(t *testing.T) {
	for _, length := range []int{253, 254, 255} {
		t.Run(strconv.Itoa(length), func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			name := strings.Repeat("a", length-len(".json")) + ".json"
			original := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(original, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			t.Setenv(env.RootVariable, original)
			b, diags := mustLoad(t)
			require.Empty(t, diags)
			require.NotNil(t, b)
			cache, err := b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.LessOrEqual(t, len(filepath.Base(cache)), 255)
			if length == 253 {
				assert.Equal(t, filepath.Join(base, "entrypoints", name+".d"), cache)
			}
			for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
				state := filepath.Join(cache, "default", recovery)
				require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
				require.NoError(t, os.WriteFile(state, []byte(recovery), 0o600))
			}
			got, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, cache, got)
			for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
				data, err := os.ReadFile(filepath.Join(got, "default", recovery))
				require.NoError(t, err)
				assert.Equal(t, recovery, string(data))
			}
		})
	}
}

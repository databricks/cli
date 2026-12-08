package bundle

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalCachePreservesEachYAMLRoot(t *testing.T) {
	for _, name := range config.YAMLFileNames {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, name), nil, 0o600))
			require.NoError(t, os.Mkdir(filepath.Join(base, "default"), 0o700))
			wal := filepath.Join(base, "default", "resources.json.wal")
			require.NoError(t, os.WriteFile(wal, []byte("pending recovery"), 0o600))
			b := &Bundle{ConfigFilePath: filepath.Join(root, name)}
			got, err := b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, base, got)
			for _, sibling := range config.YAMLFileNames {
				if sibling == name {
					continue
				}
				require.NoError(t, os.WriteFile(filepath.Join(root, sibling), nil, 0o600))
				other := &Bundle{ConfigFilePath: filepath.Join(root, sibling)}
				got, err = other.ScopeLocalCacheDir(base)
				require.NoError(t, err)
				assert.Equal(t, filepath.Join(base, "entrypoints", sibling), got)
			}
			got, err = b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, base, got)
			require.NoError(t, os.Remove(filepath.Join(root, name)))
			owner, err := readLocalCacheOwner(filepath.Join(base, "entrypoints", localCacheOwnerFile))
			require.NoError(t, err)
			assert.Equal(t, name, owner)
			data, err := os.ReadFile(wal)
			require.NoError(t, err)
			assert.Equal(t, "pending recovery", string(data))
		})
	}
}

func TestLocalCacheRejectsAmbiguousUnmarkedRecovery(t *testing.T) {
	for _, target := range []string{"default", "entrypoints"} {
		t.Run(target, func(t *testing.T) {
			testLocalCacheRejectsAmbiguousUnmarkedRecovery(t, target)
		})
	}
}

func testLocalCacheRejectsAmbiguousUnmarkedRecovery(t *testing.T, target string) {
	t.Helper()
	root := t.TempDir()
	base := t.TempDir()
	for _, name := range []string{"databricks.yml", "bundle.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), nil, 0o600))
	}
	require.NoError(t, os.Mkdir(filepath.Join(base, target), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(base, target, ResourcesFilename), []byte("pending recovery"), 0o600))
	b := &Bundle{ConfigFilePath: filepath.Join(root, "bundle.yaml")}
	_, err := b.ScopeLocalCacheDir(base)
	require.ErrorContains(t, err, "multiple YAML roots could own existing local cache")
	assert.Contains(t, err.Error(), "DATABRICKS_BUNDLE_TMP")
	_, err = os.Stat(filepath.Join(base, "entrypoints", localCacheOwnerFile))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestLocalCacheRejectsInvalidOwner(t *testing.T) {
	for _, owner := range []string{"", "custom.json", "../databricks.yml"} {
		t.Run(owner, func(t *testing.T) {
			base := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(base, "entrypoints"), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(base, "entrypoints", localCacheOwnerFile), []byte(owner), 0o600))
			b := &Bundle{ConfigFilePath: filepath.Join(t.TempDir(), "databricks.yml")}
			_, err := b.ScopeLocalCacheDir(base)
			assert.ErrorContains(t, err, "invalid local cache owner")
		})
	}
}

func TestLocalCacheOwnerDoesNotReserveTargetName(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(base, localCacheOwnerFile), 0o700))
	b := &Bundle{ConfigFilePath: filepath.Join(root, "databricks.yml")}
	got, err := b.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
	assert.DirExists(t, filepath.Join(base, localCacheOwnerFile))
}

func TestLocalCacheConcurrentInitialization(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	for _, name := range []string{"databricks.yml", "bundle.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), nil, 0o600))
	}
	type result struct {
		name string
		path string
		err  error
	}
	results := make(chan result, 16)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			name := []string{"databricks.yml", "bundle.yaml"}[i%2]
			b := &Bundle{ConfigFilePath: filepath.Join(root, name)}
			path, err := b.ScopeLocalCacheDir(base)
			results <- result{name: name, path: path, err: err}
		})
	}
	wg.Wait()
	close(results)
	for result := range results {
		require.NoError(t, result.err)
		if result.name == "databricks.yml" {
			assert.Equal(t, base, result.path)
		} else {
			assert.Equal(t, filepath.Join(base, "entrypoints", result.name), result.path)
		}
	}
}

func TestLoadDoesNotCreateLocalCache(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	_, err := Load(t.Context(), root)
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, ".databricks"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

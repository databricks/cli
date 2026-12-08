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
				assert.Equal(t, filepath.Join(base, "entrypoints", sibling+".d"), got)
			}
			got, err = b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, base, got)
			require.NoError(t, os.Remove(filepath.Join(root, name)))
			owner, err := readLocalCacheOwner(filepath.Join(base, "entrypoints", localCacheOwnerDir))
			require.NoError(t, err)
			assert.Equal(t, name, owner)
			for _, sibling := range config.YAMLFileNames {
				if sibling == name {
					continue
				}
				other := &Bundle{ConfigFilePath: filepath.Join(root, sibling)}
				_, err := other.ScopeLocalCacheDir(base)
				assert.ErrorContains(t, err, "belongs to missing YAML root "+name)
			}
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
	_, err = os.Stat(filepath.Join(base, "entrypoints", localCacheOwnerDir))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestLocalCacheRejectsInvalidOwner(t *testing.T) {
	for _, tc := range []struct {
		name            string
		owners          []string
		fileRecord      bool
		directoryRecord bool
	}{
		{
			name:       "file record",
			fileRecord: true,
		},
		{
			name:   "unknown owner",
			owners: []string{"custom.json"},
		},
		{
			name:            "directory record",
			owners:          []string{"databricks.yml"},
			directoryRecord: true,
		},
		{
			name:   "competing owners",
			owners: []string{"databricks.yml", "bundle.yaml"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(base, "entrypoints"), 0o700))
			path := filepath.Join(base, "entrypoints", localCacheOwnerDir)
			if tc.fileRecord {
				require.NoError(t, os.WriteFile(path, nil, 0o600))
			} else {
				require.NoError(t, os.Mkdir(path, 0o700))
				for _, owner := range tc.owners {
					if tc.directoryRecord {
						require.NoError(t, os.Mkdir(filepath.Join(path, owner), 0o700))
					} else {
						require.NoError(t, os.WriteFile(filepath.Join(path, owner), nil, 0o600))
					}
				}
			}
			b := &Bundle{ConfigFilePath: filepath.Join(t.TempDir(), "databricks.yml")}
			_, err := b.ScopeLocalCacheDir(base)
			assert.ErrorContains(t, err, "invalid local cache owner")
		})
	}
}

func TestLocalCacheDoesNotTransferRecoveryToRemainingSibling(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	ownerPath := filepath.Join(root, "databricks.yml")
	siblingPath := filepath.Join(root, "bundle.yaml")
	require.NoError(t, os.WriteFile(ownerPath, nil, 0o600))
	require.NoError(t, os.WriteFile(siblingPath, nil, 0o600))
	owner := &Bundle{ConfigFilePath: ownerPath}
	sibling := &Bundle{ConfigFilePath: siblingPath}
	ownerCache, err := owner.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	require.Equal(t, base, ownerCache)
	siblingCache, err := sibling.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	require.NotEqual(t, ownerCache, siblingCache)
	for _, path := range []string{ownerCache, siblingCache} {
		require.NoError(t, os.MkdirAll(filepath.Join(path, "default"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(path, "default", ResourcesFilename+".wal"), []byte(path), 0o600))
	}

	// Removing the original leaves exactly one YAML, but it still belongs to the
	// sibling deployment and must not inherit the original deployment's recovery.
	require.NoError(t, os.Remove(ownerPath))
	_, err = sibling.ScopeLocalCacheDir(base)
	assert.ErrorContains(t, err, "belongs to missing YAML root databricks.yml")
	for _, path := range []string{ownerCache, siblingCache} {
		data, err := os.ReadFile(filepath.Join(path, "default", ResourcesFilename+".wal"))
		require.NoError(t, err)
		assert.Equal(t, path, string(data))
	}
}

func TestLocalCacheResumesEmptyOwnerInitialization(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	path := filepath.Join(base, "entrypoints", localCacheOwnerDir)
	require.NoError(t, os.MkdirAll(path, 0o700))
	b := &Bundle{ConfigFilePath: filepath.Join(root, "databricks.yml")}
	got, err := b.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
	owner, err := readLocalCacheOwner(path)
	require.NoError(t, err)
	assert.Equal(t, "databricks.yml", owner)
}

func TestLocalCacheOwnerDoesNotReserveTargetName(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(base, localCacheOwnerDir), 0o700))
	b := &Bundle{ConfigFilePath: filepath.Join(root, "databricks.yml")}
	got, err := b.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
	assert.DirExists(t, filepath.Join(base, localCacheOwnerDir))
}

func TestLocalCacheConcurrentInitialization(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	// A JSON entrypoint may already have state when competing YAML roots
	// initialize their owner. Its namespace is not unmarked legacy recovery.
	jsonCache := filepath.Join(base, "entrypoints", "resources.json.d", "entrypoints")
	require.NoError(t, os.MkdirAll(jsonCache, 0o700))
	state := filepath.Join(jsonCache, ResourcesFilename)
	require.NoError(t, os.WriteFile(state, []byte("JSON recovery"), 0o600))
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
			assert.Equal(t, filepath.Join(base, "entrypoints", result.name+".d"), result.path)
		}
	}
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "JSON recovery", string(data))
}

func TestLoadDoesNotCreateLocalCache(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	_, err := Load(t.Context(), root)
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, ".databricks"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

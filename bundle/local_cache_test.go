package bundle

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/env"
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
				assert.ErrorContains(t, err, "belongs to missing bundle root "+name)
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
	_, err = readLocalCacheOwner(filepath.Join(base, "entrypoints", localCacheOwnerDir))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestLocalCacheIgnoresUnrelatedSharedTMPFiles(t *testing.T) {
	for _, name := range []string{"databricks.yml", "databricks.json", "custom.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			path := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			for _, relative := range []string{
				"README.txt",
				"resources.json",
				"default/python/resources.json",
				"default/python/resources.json.wal",
				"other/project/resources.json.wal",
			} {
				file := filepath.Join(base, filepath.FromSlash(relative))
				require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
				require.NoError(t, os.WriteFile(file, []byte("unrelated"), 0o600))
			}
			b := &Bundle{ConfigFilePath: path}
			_, err := b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			data, err := os.ReadFile(filepath.Join(base, "other", "project", "resources.json.wal"))
			require.NoError(t, err)
			assert.Equal(t, "unrelated", string(data))
		})
	}
}

func TestLocalCacheIgnoresInaccessibleSharedTMPDirectory(t *testing.T) {
	for _, name := range []string{"databricks.yml", "databricks.json", "custom.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			path := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			blocked := filepath.Join(base, "other-user")
			require.NoError(t, os.Mkdir(blocked, 0o000))
			if _, err := os.ReadDir(blocked); !errors.Is(err, fs.ErrPermission) {
				t.Skip("directory read permissions are not enforced")
			}
			_, err := (&Bundle{ConfigFilePath: path}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
		})
	}
}

func TestLegacyLocalCacheRecoveryPaths(t *testing.T) {
	for _, target := range []string{"default", "python", "entrypoints"} {
		for _, recovery := range []string{
			ResourcesFilename,
			ResourcesFilename + ".wal",
			"terraform/" + TerraformStateFilename,
			"terraform/" + TerraformStateBackupFilename,
			"snapshots/staged.zip",
			"sync-snapshots/snapshot.json",
		} {
			t.Run(target+"/"+recovery, func(t *testing.T) {
				base := t.TempDir()
				path := filepath.Join(base, target, filepath.FromSlash(recovery))
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte("retained recovery"), 0o600))
				pending, err := hasLegacyLocalCacheFiles(base, false)
				require.NoError(t, err)
				assert.True(t, pending)
			})
		}
	}
}

func TestLegacyLocalCacheTargetSymlinks(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(t.TempDir(), "notes.txt")
	require.NoError(t, os.WriteFile(file, []byte("unrelated"), 0o600))
	if err := os.Symlink(file, filepath.Join(base, "notes")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	pending, err := hasLegacyLocalCacheFiles(base, false)
	require.NoError(t, err)
	assert.False(t, pending)
	state := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(state, ResourcesFilename+".wal"), []byte("recovery"), 0o600))
	require.NoError(t, os.Symlink(state, filepath.Join(base, "default")))
	pending, err = hasLegacyLocalCacheFiles(base, false)
	require.NoError(t, err)
	assert.True(t, pending)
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
	// A new command must recheck ownership even if the sibling ran earlier.
	_, err = (&Bundle{ConfigFilePath: siblingPath}).ScopeLocalCacheDir(base)
	assert.ErrorContains(t, err, "belongs to missing bundle root databricks.yml")
	for _, path := range []string{ownerCache, siblingCache} {
		data, err := os.ReadFile(filepath.Join(path, "default", ResourcesFilename+".wal"))
		require.NoError(t, err)
		assert.Equal(t, path, string(data))
	}
}

func TestLocalCacheRemembersUnselectedYAMLSibling(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	owner := filepath.Join(root, "databricks.yml")
	sibling := filepath.Join(root, "bundle.yaml")
	require.NoError(t, os.WriteFile(owner, nil, 0o600))
	require.NoError(t, os.WriteFile(sibling, nil, 0o600))
	_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheSiblingsDir, "bundle.yaml"))
	require.NoError(t, os.Mkdir(filepath.Join(base, "default"), 0o700))
	wal := filepath.Join(base, "default", ResourcesFilename+".wal")
	require.NoError(t, os.WriteFile(wal, []byte("retained recovery"), 0o600))
	require.NoError(t, os.Remove(owner))
	_, err = (&Bundle{ConfigFilePath: sibling}).ScopeLocalCacheDir(base)
	require.ErrorContains(t, err, "belongs to missing bundle root databricks.yml")
	data, err := os.ReadFile(wal)
	require.NoError(t, err)
	assert.Equal(t, "retained recovery", string(data))
}

func TestLocalCacheReservedJSONCannotAbandonMissingOwner(t *testing.T) {
	for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
		t.Run(recovery, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			owner := filepath.Join(root, "databricks.yml")
			sibling := filepath.Join(root, "databricks.json")
			for _, path := range []string{owner, sibling} {
				require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			}
			_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			_, err = (&Bundle{ConfigFilePath: sibling}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			require.DirExists(t, filepath.Join(base, "entrypoints", "databricks.json.d"))
			state := filepath.Join(base, "default", recovery)
			require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
			require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
			require.NoError(t, os.Remove(owner))
			_, err = (&Bundle{ConfigFilePath: sibling}).ScopeLocalCacheDir(base)
			require.ErrorContains(t, err, "belongs to missing bundle root databricks.yml")
			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.Equal(t, "retained recovery", string(data))
		})
	}
}

func TestLocalCacheMissingOwnerUnreadableRecovery(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	owner := filepath.Join(root, "databricks.yml")
	sibling := filepath.Join(root, "databricks.json")
	for _, path := range []string{owner, sibling} {
		require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	}
	_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	target := filepath.Join(base, "default")
	require.NoError(t, os.Mkdir(target, 0o700))
	wal := filepath.Join(target, ResourcesFilename+".wal")
	require.NoError(t, os.WriteFile(wal, []byte("retained recovery"), 0o600))
	require.NoError(t, os.Remove(owner))
	require.NoError(t, os.Chmod(target, 0o000))
	t.Cleanup(func() { require.NoError(t, os.Chmod(target, 0o700)) })
	if _, err := os.Stat(wal); !errors.Is(err, fs.ErrPermission) {
		t.Skip("directory search permissions are not enforced")
	}
	_, err = (&Bundle{ConfigFilePath: sibling}).ScopeLocalCacheDir(base)
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.NoDirExists(t, filepath.Join(base, "entrypoints", "databricks.json.d"))
	require.NoError(t, os.Chmod(target, 0o700))
	data, err := os.ReadFile(wal)
	require.NoError(t, err)
	assert.Equal(t, "retained recovery", string(data))
}

func TestLocalCacheRenameWithIndependentSibling(t *testing.T) {
	for _, sibling := range []string{"bundle.yaml", "databricks.json"} {
		t.Run(sibling, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			owner := filepath.Join(root, "databricks.yml")
			for _, name := range []string{"databricks.yml", sibling} {
				require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(`{"bundle":{"name":"test"}}`), 0o600))
			}
			_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			state := filepath.Join(base, "default", ResourcesFilename)
			require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
			require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
			selected := filepath.Join(root, "bundle.yml")
			require.NoError(t, os.Rename(owner, selected))
			got, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, base, got)
			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.Equal(t, "retained recovery", string(data))
		})
	}
}

func TestLocalCacheReservationSurvivesPrunedNamespace(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	owner := filepath.Join(root, "databricks.yml")
	sibling := filepath.Join(root, "bundle.yaml")
	for _, path := range []string{owner, sibling} {
		require.NoError(t, os.WriteFile(path, nil, 0o600))
	}
	_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	_, err = (&Bundle{ConfigFilePath: sibling}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	state := filepath.Join(base, "retained", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
	// Destroying the legacy target "entrypoints" prunes empty namespace dirs.
	require.NoError(t, os.Remove(filepath.Join(base, "entrypoints", "bundle.yaml.d")))
	require.NoError(t, os.Remove(owner))
	_, err = (&Bundle{ConfigFilePath: sibling}).ScopeLocalCacheDir(base)
	require.ErrorContains(t, err, "belongs to missing bundle root databricks.yml")
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "retained recovery", string(data))
}

func TestLocalCacheDestroyLeftoversDoNotBlockNewRoot(t *testing.T) {
	for _, name := range []string{"databricks.yml", "databricks.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			original := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(original, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			cache, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Join(cache, "default"), 0o700))
			for _, filename := range []string{"deployment.json", "released-deploy-locks.json"} {
				require.NoError(t, os.WriteFile(filepath.Join(cache, "default", filename), []byte("destroy leftover"), 0o600))
			}
			require.NoError(t, os.Remove(original))
			selected := filepath.Join(root, "custom.yaml")
			require.NoError(t, os.WriteFile(selected, nil, 0o600))
			got, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(base, "entrypoints", "custom.yaml.d"), got)
			for _, filename := range []string{"deployment.json", "released-deploy-locks.json"} {
				data, err := os.ReadFile(filepath.Join(cache, "default", filename))
				require.NoError(t, err)
				assert.Equal(t, "destroy leftover", string(data))
			}
		})
	}
}

func TestLocalCachePythonScratchDoesNotBlockNewRoot(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filename string
		unmarked bool
	}{
		{
			name:     "unmarked YAML",
			filename: "databricks.yml",
			unmarked: true,
		},
		{
			name:     "conventional YAML",
			filename: "databricks.yml",
		},
		{
			name:     "conventional JSON",
			filename: "databricks.json",
		},
		{
			name:     "custom YAML",
			filename: "custom.yml",
		},
		{
			name:     "custom JSON",
			filename: "custom.json",
		},
	} {
		for _, recovery := range []string{"", "default/resources.json", "default/resources.json.wal", "python/resources.json", "python/resources.json.wal", "default/python/resources.json", "default/python/resources.json.wal", "default/sync-snapshots/snapshot.json"} {
			t.Run(tc.name+"/"+recovery, func(t *testing.T) {
				root := t.TempDir()
				base := t.TempDir()
				original := filepath.Join(root, tc.filename)
				require.NoError(t, os.WriteFile(original, []byte(`{"bundle":{"name":"test"}}`), 0o600))
				cache := base
				if !tc.unmarked {
					var err error
					cache, err = (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
					require.NoError(t, err)
				}
				python := filepath.Join(cache, "default", "python")
				require.NoError(t, os.MkdirAll(python, 0o700))
				for _, name := range []string{"input.json", "output.json", "diagnostics.json", "locations.json"} {
					require.NoError(t, os.WriteFile(filepath.Join(python, name), []byte("scratch"), 0o600))
				}
				state := filepath.Join(cache, filepath.FromSlash(recovery))
				if recovery != "" {
					require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
					require.NoError(t, os.WriteFile(state, []byte("pending recovery"), 0o600))
				}
				selected := filepath.Join(root, "renamed.yaml")
				require.NoError(t, os.Rename(original, selected))
				got, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
				// Unmarked legacy caches only have recovery directly under a target.
				// Established custom namespaces still protect every retained file.
				legacy := tc.unmarked || slices.Contains(config.FileNames, tc.filename)
				unrelated := legacy && filepath.Dir(filepath.FromSlash(recovery)) == filepath.Join("default", "python")
				if recovery == "" || unrelated {
					require.NoError(t, err)
					assert.Equal(t, filepath.Join(base, "entrypoints", "renamed.yaml.d"), got)
				} else {
					if tc.unmarked {
						require.ErrorContains(t, err, "contains recovery without a YAML root")
					} else {
						require.ErrorContains(t, err, "belongs to missing bundle root "+tc.filename)
					}
				}
				if recovery != "" {
					data, err := os.ReadFile(state)
					require.NoError(t, err)
					assert.Equal(t, "pending recovery", string(data))
				}
				for _, name := range []string{"input.json", "output.json", "diagnostics.json", "locations.json"} {
					data, err := os.ReadFile(filepath.Join(python, name))
					require.NoError(t, err)
					assert.Equal(t, "scratch", string(data))
				}
			})
		}
	}
}

func TestLocalCachePreservesConventionalRenames(t *testing.T) {
	for _, start := range config.FileNames {
		for _, recovery := range []string{"", ResourcesFilename, ResourcesFilename + ".wal", "deployment.json", "released-deploy-locks.json", "snapshots/snapshot.json"} {
			t.Run(start+"/"+recovery, func(t *testing.T) {
				root := t.TempDir()
				base := t.TempDir()
				name := start
				require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(`{"bundle":{"name":"test"}}`), 0o600))
				b := &Bundle{ConfigFilePath: filepath.Join(root, name)}
				got, err := b.ScopeLocalCacheDir(base)
				require.NoError(t, err)
				require.Equal(t, base, got)
				require.NoError(t, os.MkdirAll(filepath.Join(base, "default", "python"), 0o700))
				state := filepath.Join(base, "default", recovery)
				if recovery != "" {
					require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
					require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
				}
				for _, next := range append(slices.Clone(config.FileNames), start) {
					if next == name {
						continue
					}
					require.NoError(t, os.Rename(filepath.Join(root, name), filepath.Join(root, next)))
					b.ConfigFilePath = filepath.Join(root, next)
					got, err := b.ScopeLocalCacheDir(base)
					require.NoError(t, err)
					assert.Equal(t, base, got)
					assert.NoDirExists(t, filepath.Join(base, "entrypoints", next+localCacheEntrypointSuffix))
					if recovery != "" {
						data, err := os.ReadFile(state)
						require.NoError(t, err)
						assert.Equal(t, "retained recovery", string(data))
					}
					name = next
				}
			})
		}
	}
}

func TestLocalCacheKeepsReservedConventionalJSON(t *testing.T) {
	for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
		t.Run(recovery, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			path := filepath.Join(root, "databricks.json")
			require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			// Earlier selections may already have an independent JSON namespace.
			// Initializing a base owner must not strand that established recovery.
			require.NoError(t, reserveLocalCache(base, "databricks.json"))
			namespace := filepath.Join(base, "entrypoints", "databricks.json.d")
			state := filepath.Join(namespace, "default", recovery)
			require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
			require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
			b := &Bundle{ConfigFilePath: path}
			got, err := b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, namespace, got)
			yaml := filepath.Join(root, "databricks.yml")
			require.NoError(t, os.WriteFile(yaml, nil, 0o600))
			got, err = (&Bundle{ConfigFilePath: yaml}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, base, got)
			got, err = b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, namespace, got)
			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.Equal(t, "retained recovery", string(data))
		})
	}
}

func TestLocalCacheRequiresSelectedConfig(t *testing.T) {
	base := t.TempDir()
	got, err := (&Bundle{}).ScopeLocalCacheDir(base)
	assert.ErrorContains(t, err, "without a bundle configuration file")
	assert.Empty(t, got)
	assert.NoDirExists(t, filepath.Join(base, "entrypoints"))
}

func TestLocalCacheJSONOwnerDoesNotTransferRecoveryToYAML(t *testing.T) {
	for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
		t.Run(recovery, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			json := filepath.Join(root, "databricks.json")
			require.NoError(t, os.WriteFile(json, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			owner := &Bundle{ConfigFilePath: json}
			got, err := owner.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			require.Equal(t, base, got)
			yaml := filepath.Join(root, "databricks.yml")
			require.NoError(t, os.WriteFile(yaml, nil, 0o600))
			// The next command observes and reserves the newly created sibling.
			_, err = (&Bundle{ConfigFilePath: json}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			state := filepath.Join(base, "default", recovery)
			require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
			require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
			require.NoError(t, os.Remove(json))
			_, err = (&Bundle{ConfigFilePath: yaml}).ScopeLocalCacheDir(base)
			assert.ErrorContains(t, err, "belongs to missing bundle root databricks.json")
			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.Equal(t, "retained recovery", string(data))
		})
	}
}

func TestLocalCacheConversionPreservesOrRejectsRecovery(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		for _, name := range []string{"databricks.json", "custom.json", "custom.yaml"} {
			for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal", "terraform/" + TerraformStateFilename, "terraform/" + TerraformStateBackupFilename, "sync-snapshots/snapshot.json"} {
				t.Run(fmt.Sprintf("%t/%s/%s", recorded, name, recovery), func(t *testing.T) {
					root := t.TempDir()
					base := t.TempDir()
					original := filepath.Join(root, "databricks.yml")
					require.NoError(t, os.WriteFile(original, nil, 0o600))
					if recorded {
						_, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
						require.NoError(t, err)
					}
					require.NoError(t, os.Remove(original))
					require.NoError(t, os.MkdirAll(filepath.Join(base, "default"), 0o700))
					state := filepath.Join(base, "default", recovery)
					require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
					require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
					selected := filepath.Join(root, name)
					require.NoError(t, os.WriteFile(selected, []byte(`{"bundle":{"name":"test"}}`), 0o600))
					got, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
					if recorded && name == "databricks.json" {
						require.NoError(t, err)
						assert.Equal(t, base, got)
						assert.FileExists(t, filepath.Join(base, "entrypoints", localCacheOwnerDir, name))
					} else {
						require.ErrorContains(t, err, "restore")
						assert.NotContains(t, err.Error(), "remove "+filepath.ToSlash(base))
						assert.Contains(t, err.Error(), "set DATABRICKS_BUNDLE_TMP to a separate empty directory")
					}
					assert.NoDirExists(t, filepath.Join(base, "entrypoints", name+localCacheEntrypointSuffix))
					data, err := os.ReadFile(state)
					require.NoError(t, err)
					assert.Equal(t, "retained recovery", string(data))
				})
			}
		}
	}
}

func TestLocalCacheIgnoresEmptyLegacyScaffolding(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "other.json"), nil, 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "default", "python"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(base, "entrypoints", "other.json.d", "default"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(base, "entrypoints", "other.json.d", "default", ResourcesFilename), []byte("independent state"), 0o600))
	path := filepath.Join(root, "databricks.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	got, err := (&Bundle{ConfigFilePath: path}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
}

func TestLocalCacheConcurrentYAMLRename(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	old := filepath.Join(root, "databricks.yml")
	selected := filepath.Join(root, "bundle.yaml")
	require.NoError(t, os.WriteFile(old, nil, 0o600))
	_, err := (&Bundle{ConfigFilePath: old}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	require.NoError(t, os.Rename(old, selected))
	type result struct {
		path string
		err  error
	}
	results := make(chan result, 16)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			path, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
			results <- result{path: path, err: err}
		})
	}
	wg.Wait()
	close(results)
	for result := range results {
		require.NoError(t, result.err)
		assert.Equal(t, base, result.path)
	}
	assert.NoDirExists(t, filepath.Join(base, "entrypoints", "bundle.yaml.d"))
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
	require.NoError(t, os.WriteFile(filepath.Join(root, "resources.json"), nil, 0o600))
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

func TestLocalCacheDoesNotAbandonMissingEntrypointRecovery(t *testing.T) {
	for _, name := range []string{"databricks.yml", "databricks.json", "custom.yaml", "custom.json"} {
		for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal", "terraform/" + TerraformStateFilename, "terraform/" + TerraformStateBackupFilename, "sync-snapshots/snapshot.json"} {
			t.Run(name+"/"+recovery, func(t *testing.T) {
				root := t.TempDir()
				base := t.TempDir()
				original := filepath.Join(root, "original.json")
				require.NoError(t, os.WriteFile(original, []byte(`{"bundle":{"name":"test"}}`), 0o600))
				namespace, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				state := filepath.Join(namespace, "default", recovery)
				require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
				require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
				selected := filepath.Join(root, name)
				require.NoError(t, os.Rename(original, selected))
				_, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
				require.ErrorContains(t, err, "belongs to missing bundle root original.json")
				assert.Contains(t, err.Error(), "remove "+filepath.ToSlash(namespace))
				owner, err := readLocalCacheOwner(filepath.Join(base, "entrypoints", localCacheOwnerDir))
				assert.ErrorIs(t, err, os.ErrNotExist)
				assert.Empty(t, owner)
				data, err := os.ReadFile(state)
				require.NoError(t, err)
				assert.Equal(t, "retained recovery", string(data))
			})
		}
	}
}

func TestLocalCacheEstablishedYAMLKeepsItsOwnRecovery(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	yaml := filepath.Join(root, "databricks.yml")
	json := filepath.Join(root, "databricks.json")
	for _, path := range []string{yaml, json} {
		require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	}
	b := &Bundle{ConfigFilePath: yaml}
	got, err := b.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	require.Equal(t, base, got)
	jsonCache := filepath.Join(base, "entrypoints", "databricks.json.d")
	// Observing the sibling reserves its independent identity even before use.
	require.FileExists(t, filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheSiblingsDir, "databricks.json"))
	got, err = (&Bundle{ConfigFilePath: json}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	require.Equal(t, jsonCache, got)
	state := filepath.Join(base, "default", ResourcesFilename)
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("YAML recovery"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(jsonCache, ResourcesFilename+".wal"), []byte("JSON recovery"), 0o600))
	require.NoError(t, os.Remove(json))
	got, err = b.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "YAML recovery", string(data))
	// Restoring the JSON filename also restores access to its separate cache.
	require.NoError(t, os.WriteFile(json, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	got, err = (&Bundle{ConfigFilePath: json}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, jsonCache, got)
}

func TestLoadDoesNotCreateLocalCache(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	_, err := Load(t.Context(), root)
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(root, ".databricks"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestLocalCacheReusesSuccessfulSelection(t *testing.T) {
	for _, name := range []string{"databricks.yml", "databricks.json", "custom.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			t.Setenv(env.TempDirVariable, base)
			path := filepath.Join(root, name)
			require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
			b := &Bundle{ConfigFilePath: path}
			b.Config.Bundle.Target = "default"
			selected, err := b.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			lock := filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheLockFile)
			require.NoError(t, os.Remove(lock))
			require.NoError(t, os.Mkdir(lock, 0o700))

			// State getters and early Python scratch share the successful selection,
			// even if a later filesystem lock cannot be opened.
			got, err := b.GetLocalStateDir(t.Context(), "python")
			require.NoError(t, err)
			assert.Equal(t, filepath.Join(selected, "default", "python"), got)
			results := make(chan string, 16)
			errors := make(chan error, 16)
			var wg sync.WaitGroup
			for range 16 {
				wg.Go(func() {
					got, err := b.ScopeLocalCacheDir(base)
					results <- got
					errors <- err
				})
			}
			wg.Wait()
			close(results)
			close(errors)
			for err := range errors {
				assert.NoError(t, err)
			}
			for result := range results {
				assert.Equal(t, selected, result)
			}

			// A fresh command must still perform the ownership transaction.
			_, err = (&Bundle{ConfigFilePath: path}).ScopeLocalCacheDir(base)
			assert.Error(t, err)
		})
	}
}

func TestLocalCacheRetriesFailedSelection(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(t.TempDir(), "databricks.yml")
	b := &Bundle{ConfigFilePath: path}
	_, err := b.ScopeLocalCacheDir(base)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	got, err := b.ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
}

func TestLocalCacheRechecksChangedSelection(t *testing.T) {
	root := t.TempDir()
	yaml := filepath.Join(root, "databricks.yml")
	json := filepath.Join(root, "custom.json")
	for _, path := range []string{yaml, json} {
		require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	}
	b := &Bundle{ConfigFilePath: yaml}
	for range 2 {
		base := t.TempDir()
		got, err := b.ScopeLocalCacheDir(base)
		require.NoError(t, err)
		assert.Equal(t, base, got)
		b.ConfigFilePath = json
		got, err = b.ScopeLocalCacheDir(base)
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(base, "entrypoints", "custom.json.d"), got)
		b.ConfigFilePath = yaml
	}
}

func TestLocalCacheRelativeBaseTracksWorkingDirectory(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "databricks.yml")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	b := &Bundle{ConfigFilePath: path}
	for range 2 {
		t.Chdir(t.TempDir())
		base, err := filepath.Abs("cache")
		require.NoError(t, err)
		got, err := b.ScopeLocalCacheDir("cache")
		require.NoError(t, err)
		assert.Equal(t, base, got)
	}
}

func TestLocalCacheSharedTMPProtectsOnlyRegisteredRoots(t *testing.T) {
	for _, name := range []string{"original.json", "databricks.yml", "databricks.json"} {
		for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
			t.Run(name+"/"+recovery, func(t *testing.T) {
				root := t.TempDir()
				otherRoot := t.TempDir()
				base := t.TempDir()
				original := filepath.Join(root, name)
				require.NoError(t, os.WriteFile(original, []byte(`{"bundle":{"name":"test"}}`), 0o600))
				cache, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				state := filepath.Join(cache, "default", recovery)
				require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
				require.NoError(t, os.WriteFile(state, []byte("retained recovery"), 0o600))
				require.NoError(t, os.Remove(original))

				other := filepath.Join(otherRoot, "bundle.yaml")
				require.NoError(t, os.WriteFile(other, nil, 0o600))
				otherCache, err := (&Bundle{ConfigFilePath: other}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				assert.NotEqual(t, cache, otherCache)
				if slices.Contains(config.FileNames, name) {
					assert.Equal(t, filepath.Join(base, "entrypoints", "bundle.yaml.d"), otherCache)
				} else {
					assert.Equal(t, base, otherCache)
				}

				selected := filepath.Join(root, "new.yaml")
				require.NoError(t, os.WriteFile(selected, nil, 0o600))
				_, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
				require.ErrorContains(t, err, "belongs to missing bundle root "+name)
				got, err := (&Bundle{ConfigFilePath: other}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				assert.Equal(t, otherCache, got)
				data, err := os.ReadFile(state)
				require.NoError(t, err)
				assert.Equal(t, "retained recovery", string(data))
			})
		}
	}
}

func TestLocalCacheRetainsMultipleRootRegistrations(t *testing.T) {
	for _, name := range []string{"databricks.yml", "custom.json"} {
		for _, recovery := range []string{"", ResourcesFilename, ResourcesFilename + ".wal"} {
			t.Run(name+"/"+recovery, func(t *testing.T) {
				root := t.TempDir()
				otherRoot := t.TempDir()
				base := t.TempDir()
				original := filepath.Join(root, name)
				other := filepath.Join(otherRoot, name)
				for _, path := range []string{original, other} {
					require.NoError(t, os.WriteFile(path, nil, 0o600))
				}
				cache, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				got, err := (&Bundle{ConfigFilePath: other}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				assert.Equal(t, cache, got)
				state := filepath.Join(cache, "default", recovery)
				if recovery != "" {
					require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
					require.NoError(t, os.WriteFile(state, []byte("shared recovery"), 0o600))
				}
				selected := filepath.Join(root, "bundle.yaml")
				require.NoError(t, os.Rename(original, selected))
				got, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
				if recovery == "" {
					require.NoError(t, err)
					if name == "databricks.yml" {
						assert.Equal(t, filepath.Join(base, "entrypoints", "bundle.yaml.d"), got)
					} else {
						assert.Equal(t, base, got)
					}
				} else {
					require.ErrorContains(t, err, "belongs to missing bundle root "+name)
					if name == "databricks.yml" {
						assert.Contains(t, err.Error(), "multiple bundle directories")
					}
					data, err := os.ReadFile(state)
					require.NoError(t, err)
					assert.Equal(t, "shared recovery", string(data))
				}
				got, err = (&Bundle{ConfigFilePath: other}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				assert.Equal(t, cache, got)
			})
		}
	}
}

func TestLocalCacheRegistersDiscoveredSiblingForItsRoot(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	owner := filepath.Join(root, "databricks.yml")
	sibling := filepath.Join(root, "databricks.json")
	for _, path := range []string{owner, sibling} {
		require.NoError(t, os.WriteFile(path, []byte(`{"bundle":{"name":"test"}}`), 0o600))
	}
	_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	state := filepath.Join(base, "entrypoints", "databricks.json.d", "default", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("sibling recovery"), 0o600))
	require.NoError(t, os.Remove(sibling))
	other := filepath.Join(t.TempDir(), "other.yaml")
	require.NoError(t, os.WriteFile(other, nil, 0o600))
	_, err = (&Bundle{ConfigFilePath: other}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	selected := filepath.Join(root, "new.yaml")
	require.NoError(t, os.WriteFile(selected, nil, 0o600))
	_, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
	require.ErrorContains(t, err, "belongs to missing bundle root databricks.json")
	got, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, base, got)
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "sibling recovery", string(data))
}

func TestLocalCacheDefaultCacheDoesNotClaimForeignNamespace(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, ".databricks", "bundle")
	owner := filepath.Join(root, "databricks.yml")
	require.NoError(t, os.WriteFile(owner, nil, 0o600))
	_, err := (&Bundle{ConfigFilePath: owner}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	other := filepath.Join(t.TempDir(), "other.yaml")
	require.NoError(t, os.WriteFile(other, nil, 0o600))
	cache, err := (&Bundle{ConfigFilePath: other}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	state := filepath.Join(cache, "default", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("foreign recovery"), 0o600))
	require.NoError(t, os.Remove(other))
	selected := filepath.Join(root, "selected.json")
	require.NoError(t, os.WriteFile(selected, nil, 0o600))
	_, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "foreign recovery", string(data))
}

func TestLocalCacheDefaultCacheDoesNotClaimForeignOwner(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, ".databricks", "bundle")
	foreign := filepath.Join(t.TempDir(), "databricks.yml")
	require.NoError(t, os.WriteFile(foreign, nil, 0o600))
	_, err := (&Bundle{ConfigFilePath: foreign}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	state := filepath.Join(base, "default", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("foreign owner recovery"), 0o600))
	require.NoError(t, os.Remove(foreign))
	selected := filepath.Join(root, "bundle.yaml")
	require.NoError(t, os.WriteFile(selected, nil, 0o600))
	got, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(base, "entrypoints", "bundle.yaml.d"), got)
	registrations, _, err := localCacheRootRegistrations(base, root)
	require.NoError(t, err)
	here, elsewhere, err := localCacheOwnerRegistrations(filepath.Join(base, "entrypoints", localCacheOwnerDir), registrations, "databricks.yml")
	require.NoError(t, err)
	assert.False(t, here)
	assert.True(t, elsewhere)
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "foreign owner recovery", string(data))
}

func TestLocalCachePhysicalRootAliases(t *testing.T) {
	for _, kind := range []string{"symlink", "case"} {
		t.Run(kind, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "Project")
			base := filepath.Join(parent, "Cache")
			require.NoError(t, os.Mkdir(root, 0o700))
			require.NoError(t, os.Mkdir(base, 0o700))
			rootAlias := filepath.Join(parent, "ProjectLink")
			baseAlias := filepath.Join(parent, "CacheLink")
			if kind == "symlink" {
				if err := os.Symlink(root, rootAlias); err != nil {
					t.Skipf("cannot create directory symlink: %v", err)
				}
				require.NoError(t, os.Symlink(base, baseAlias))
			} else {
				rootAlias = filepath.Join(parent, "PROJECT")
				baseAlias = filepath.Join(parent, "CACHE")
				if _, err := os.Stat(rootAlias); errors.Is(err, os.ErrNotExist) {
					t.Skip("filesystem is case sensitive")
				}
			}
			original := filepath.Join(root, "databricks.yml")
			require.NoError(t, os.WriteFile(original, nil, 0o600))
			_, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
			require.NoError(t, err)
			_, err = (&Bundle{ConfigFilePath: filepath.Join(rootAlias, "databricks.yml")}).ScopeLocalCacheDir(baseAlias)
			require.NoError(t, err)
			state := filepath.Join(base, "default", ResourcesFilename+".wal")
			require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
			require.NoError(t, os.WriteFile(state, []byte("alias recovery"), 0o600))
			require.NoError(t, os.Rename(original, filepath.Join(root, "bundle.yaml")))
			got, err := (&Bundle{ConfigFilePath: filepath.Join(rootAlias, "bundle.yaml")}).ScopeLocalCacheDir(baseAlias)
			require.NoError(t, err)
			assert.Equal(t, baseAlias, got)
			entries, err := os.ReadDir(filepath.Join(base, "entrypoints", localCacheOwnerDir, localCacheRootsDir))
			require.NoError(t, err)
			assert.Len(t, entries, 1)
			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.Equal(t, "alias recovery", string(data))
		})
	}
}

func TestLocalCacheDefaultCacheMovesWithProject(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "original")
	base := filepath.Join(root, ".databricks", "bundle")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "databricks.yml"), nil, 0o600))
	_, err := (&Bundle{ConfigFilePath: filepath.Join(root, "databricks.yml")}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	state := filepath.Join(base, "default", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("moved recovery"), 0o600))
	moved := filepath.Join(parent, "moved")
	require.NoError(t, os.Rename(root, moved))
	require.NoError(t, os.Rename(filepath.Join(moved, "databricks.yml"), filepath.Join(moved, "bundle.yaml")))
	movedBase := filepath.Join(moved, ".databricks", "bundle")
	got, err := (&Bundle{ConfigFilePath: filepath.Join(moved, "bundle.yaml")}).ScopeLocalCacheDir(movedBase)
	require.NoError(t, err)
	assert.Equal(t, movedBase, got)
	entries, err := os.ReadDir(filepath.Join(movedBase, "entrypoints", localCacheOwnerDir, localCacheRootsDir))
	require.NoError(t, err)
	assert.Len(t, entries, 1)
	data, err := os.ReadFile(filepath.Join(movedBase, "default", ResourcesFilename+".wal"))
	require.NoError(t, err)
	assert.Equal(t, "moved recovery", string(data))
}

func TestLocalCacheUnknownOwnerRequiresProvenance(t *testing.T) {
	for _, defaultCache := range []bool{false, true} {
		t.Run(strconv.FormatBool(defaultCache), func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			if defaultCache {
				base = filepath.Join(root, ".databricks", "bundle")
			}
			metadata := filepath.Join(base, "entrypoints", localCacheOwnerDir)
			require.NoError(t, os.MkdirAll(metadata, 0o700))
			require.NoError(t, createLocalCacheRecord(filepath.Join(metadata, "databricks.yml")))
			state := filepath.Join(base, "default", ResourcesFilename+".wal")
			require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
			require.NoError(t, os.WriteFile(state, []byte("unregistered recovery"), 0o600))
			selected := filepath.Join(root, "bundle.yaml")
			require.NoError(t, os.WriteFile(selected, nil, 0o600))
			got, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
			if defaultCache {
				require.NoError(t, err)
				assert.Equal(t, base, got)
			} else {
				require.ErrorContains(t, err, "has no recorded directory for bundle root databricks.yml")
				original := filepath.Join(root, "databricks.yml")
				require.NoError(t, os.WriteFile(original, nil, 0o600))
				_, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
				require.ErrorContains(t, err, "has no recorded directory")
				got, err = (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
				require.NoError(t, err)
				assert.Equal(t, base, got)
			}
			data, err := os.ReadFile(state)
			require.NoError(t, err)
			assert.Equal(t, "unregistered recovery", string(data))
		})
	}
}

func TestLocalCacheDefaultCacheRegistersPrereleaseNamespaces(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, ".databricks", "bundle")
	state := filepath.Join(base, "entrypoints", "missing.json.d", "default", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("prerelease recovery"), 0o600))
	selected := filepath.Join(root, "databricks.yml")
	require.NoError(t, os.WriteFile(selected, nil, 0o600))
	_, err := (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
	require.ErrorContains(t, err, "belongs to missing bundle root missing.json")
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "prerelease recovery", string(data))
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
			registrations, _, err := localCacheRootRegistrations(base, root)
			require.NoError(t, err)
			assert.FileExists(t, filepath.Join(registrations, name))
			selected := filepath.Join(root, "renamed.json")
			require.NoError(t, os.Rename(original, selected))
			_, err = (&Bundle{ConfigFilePath: selected}).ScopeLocalCacheDir(base)
			require.ErrorContains(t, err, "belongs to missing bundle root "+name)
			for _, recovery := range []string{ResourcesFilename, ResourcesFilename + ".wal"} {
				data, err := os.ReadFile(filepath.Join(cache, "default", recovery))
				require.NoError(t, err)
				assert.Equal(t, recovery, string(data))
			}
		})
	}
}

func TestLocalCacheWindowsLongRawNamespaceIsNotMigrated(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows permits these raw components longer than 255 UTF-8 bytes")
	}
	root := t.TempDir()
	base := t.TempDir()
	name := strings.Repeat("é", 128) + ".json"
	original := filepath.Join(root, name)
	require.NoError(t, os.WriteFile(original, nil, 0o600))
	raw := filepath.Join(base, "entrypoints", name+".d")
	state := filepath.Join(raw, "default", ResourcesFilename+".wal")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o700))
	require.NoError(t, os.WriteFile(state, []byte("raw recovery"), 0o600))
	got, err := (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
	require.NoError(t, err)
	assert.Equal(t, raw, got)

	// Once both representations exist, choosing either could lose pending writes.
	compact := fmt.Sprintf("%x.d", sha256.Sum256([]byte(name)))
	require.NoError(t, os.Mkdir(filepath.Join(base, "entrypoints", compact), 0o700))
	_, err = (&Bundle{ConfigFilePath: original}).ScopeLocalCacheDir(base)
	require.ErrorContains(t, err, "conflicting local caches")
	data, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, "raw recovery", string(data))
}

func TestLocalCacheRootLocationAcrossWindowsVolumes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows volume paths")
	}
	got, err := localCacheRootLocation(`C:\Cache`, `D:\Project`)
	require.NoError(t, err)
	assert.Equal(t, `d:\Project`, got)
	got, err = localCacheRootLocation(`C:\Project\.databricks\bundle`, `c:\Project`)
	require.NoError(t, err)
	assert.Equal(t, `..\..`, got)
}

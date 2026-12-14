package bundle

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalCacheCaseAliases(t *testing.T) {
	for _, name := range append(config.FileNames, "custom.json") {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			base := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(`{"bundle":{"name":"test"}}`), 0o600))
			original := &Bundle{ConfigFilePath: filepath.Join(root, name)}
			alias := &Bundle{ConfigFilePath: filepath.Join(root, strings.ToUpper(name[:1])+name[1:])}
			want, err := original.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			got, err := alias.ScopeLocalCacheDir(base)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestLocalCacheWindowsLongRawNamespaceIsNotMigrated(t *testing.T) {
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

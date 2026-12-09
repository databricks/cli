package bundle

import (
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

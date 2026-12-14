package apps

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBundleContainsProject(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "Project")
	child := filepath.Join(root, "child")
	outside := filepath.Join(base, "Project-other")
	for _, dir := range []string{root, child, outside} {
		require.NoError(t, os.MkdirAll(dir, 0o700))
	}
	configFile := filepath.Join(root, "databricks.json")
	for _, tc := range []struct {
		project string
		want    bool
	}{
		{
			project: root,
			want:    true,
		},
		{
			project: child,
			want:    true,
		},
		{
			project: outside,
		},
		{
			project: base,
		},
	} {
		t.Run(filepath.Base(tc.project), func(t *testing.T) {
			got, err := bundleContainsProject(configFile, tc.project)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	t.Run("case alias", func(t *testing.T) {
		alias := filepath.Join(base, "project", "child")
		if _, err := os.Stat(alias); err != nil {
			t.Skip("filesystem is case sensitive")
		}
		got, err := bundleContainsProject(configFile, alias)
		require.NoError(t, err)
		assert.True(t, got)
	})
	t.Run("symlinks", func(t *testing.T) {
		alias := filepath.Join(base, "alias")
		if err := os.Symlink(root, alias); err != nil {
			t.Skipf("cannot create directory symlink: %v", err)
		}
		got, err := bundleContainsProject(configFile, filepath.Join(alias, "child"))
		require.NoError(t, err)
		assert.True(t, got)
		got, err = bundleContainsProject(filepath.Join(alias, "databricks.json"), child)
		require.NoError(t, err)
		assert.True(t, got)
		link := filepath.Join(root, "outside-link")
		require.NoError(t, os.Symlink(outside, link))
		got, err = bundleContainsProject(configFile, link)
		require.NoError(t, err)
		assert.False(t, got)
	})
}

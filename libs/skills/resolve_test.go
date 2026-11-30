package skills

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveWithoutDirAndEmptyBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(fstest.MapFS{}))
	src, err := Resolve(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", ""))
	assert.ErrorIs(t, err, ErrNoSource)
	assert.Nil(t, src)
}

// The folder is built with the host's separator, so on Windows the label is
// converted from a backslash path. On other hosts it is the same path.
func TestResolveWithDir(t *testing.T) {
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", filepath.Join("testdata", "release"))
	src, err := Resolve(ctx)
	require.NoError(t, err)

	catalog, err := src.Catalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, "1.2.0", catalog.Version)
	assert.Equal(t, "testdata/release", catalog.Label)
}

func TestLocalCatalogWithoutDirAndEmptyBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(fstest.MapFS{}))
	catalog, err := LocalCatalog(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", ""))
	assert.NoError(t, err)
	assert.Nil(t, catalog)
}

// The acceptance fixture is the release that later acceptance tests point
// DATABRICKS_SKILLS_DIR at, so this checks that it stays a valid release.
func TestLocalCatalogFromAcceptanceFixture(t *testing.T) {
	dir := filepath.Join("..", "..", "acceptance", "cmd", "skills", "release")
	catalog, err := LocalCatalog(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir))
	require.NoError(t, err)
	require.Len(t, catalog.Skills, 5)
	assert.Equal(t, "-foo", catalog.Skills[0].Name)
	assert.Equal(t, "demo-skill", catalog.Skills[1].Name)
	assert.Equal(t, "future-skill", catalog.Skills[2].Name)
	assert.Equal(t, "guide-skill", catalog.Skills[3].Name)
	assert.Equal(t, "preview-skill", catalog.Skills[4].Name)
}

func TestResolveWithoutDirServesBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", "")

	src, err := Resolve(ctx)
	require.NoError(t, err)

	catalog, err := src.Catalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, BundledLabel, catalog.Label)
	assert.True(t, catalog.FetchedAt.IsZero())
}

func TestResolveDirWinsOverBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))
	dir := filepath.Join("..", "..", "acceptance", "cmd", "skills", "release")
	ctx := env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", dir)

	src, err := Resolve(ctx)
	require.NoError(t, err)

	catalog, err := src.Catalog(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, BundledLabel, catalog.Label)
	assert.False(t, catalog.Stale)
}

func TestLocalCatalogWithoutDirReadsBundledCopy(t *testing.T) {
	t.Cleanup(SetBundledFSForTest(os.DirFS("testdata/release")))

	catalog, err := LocalCatalog(env.Set(t.Context(), "DATABRICKS_SKILLS_DIR", ""))
	require.NoError(t, err)
	require.NotNil(t, catalog)
	assert.Equal(t, BundledLabel, catalog.Label)
	assert.NotEmpty(t, catalog.Skills)
}

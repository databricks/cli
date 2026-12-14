package fileset

import (
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/require"
)

func collectRelativePaths(files []File) []string {
	var relativePaths []string
	for _, f := range files {
		relativePaths = append(relativePaths, f.Relative)
	}
	return relativePaths
}

func TestGlobFilesetInLiteralDirectory(t *testing.T) {
	dir := t.TempDir()
	const selected = "entrypoints/bundle[prod]+(x){y}^$.json.d/.internal"
	const other = "entrypoints/bundlep.json.d/.internal"
	for _, name := range []string{
		selected + "/notebook.py",
		selected + "/README",
		selected + "/sub/ignored.py",
		selected + "/sub.d/child",
		other + "/unexpected.py",
	} {
		testutil.Touch(t, dir, filepath.FromSlash(name))
	}
	root := vfs.MustNew(dir)
	g := NewGlobSetInPath(root, selected, []string{"/*.*"})
	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{selected + "/notebook.py", selected + "/sub.d/child"}, collectRelativePaths(files))
	for i := range files {
		// The returned relative path must still belong to its original filesystem root.
		_, err := files[i].IsNotebook()
		require.NoError(t, err)
	}
}

func TestGlobFileset(t *testing.T) {
	root := vfs.MustNew("./")
	entries, err := root.ReadDir(".")
	require.NoError(t, err)

	// Remove testdata folder from entries
	entries = slices.DeleteFunc(entries, func(de fs.DirEntry) bool {
		return de.Name() == "testdata"
	})

	g, err := NewGlobSet(root, []string{
		"./*.go",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)

	require.Len(t, entries, len(files))
	for _, f := range files {
		exists := slices.ContainsFunc(entries, func(de fs.DirEntry) bool {
			return de.Name() == path.Base(f.Relative)
		})
		require.True(t, exists)
	}

	g, err = NewGlobSet(root, []string{
		"./*.js",
	})
	require.NoError(t, err)

	files, err = g.Files()
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestGlobFilesetWithRelativeRoot(t *testing.T) {
	root := vfs.MustNew("../set")
	entries, err := root.ReadDir(".")
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"./*.go",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.Len(t, entries, len(files))
}

func TestGlobFilesetRecursively(t *testing.T) {
	root := vfs.MustNew("../git")
	var entries []string
	err := fs.WalkDir(root, "testdata", func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			entries = append(entries, path)
		}
		return nil
	})
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"testdata/*",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, collectRelativePaths(files))
}

func TestGlobFilesetDir(t *testing.T) {
	root := vfs.MustNew("../git")
	var entries []string
	err := fs.WalkDir(root, "testdata/a", func(path string, d fs.DirEntry, err error) error {
		if !d.IsDir() {
			entries = append(entries, path)
		}
		return nil
	})
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"testdata/a",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, collectRelativePaths(files))
}

func TestGlobFilesetDoubleQuotesWithFilePatterns(t *testing.T) {
	root := vfs.MustNew("../git")
	var entries []string
	err := fs.WalkDir(root, "testdata", func(path string, d fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".txt") {
			entries = append(entries, path)
		}
		return nil
	})
	require.NoError(t, err)

	g, err := NewGlobSet(root, []string{
		"testdata/**/*.txt",
	})
	require.NoError(t, err)

	files, err := g.Files()
	require.NoError(t, err)
	require.ElementsMatch(t, entries, collectRelativePaths(files))
}

package sync

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/fileset"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupFiles(t *testing.T) string {
	dir := t.TempDir()

	for _, f := range []([]string){
		[]string{dir, "a.go"},
		[]string{dir, "b.go"},
		[]string{dir, "ab.go"},
		[]string{dir, "abc.go"},
		[]string{dir, "c.go"},
		[]string{dir, "d.go"},
		[]string{dir, ".databricks", "e.go"},
		[]string{dir, "test", "sub1", "f.go"},
		[]string{dir, "test", "sub1", "sub2", "g.go"},
		[]string{dir, "test", "sub1", "sub2", "h.txt"},
	} {
		testutil.Touch(t, f...)
	}

	return dir
}

func relativePaths(files []fileset.File) []string {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Relative)
	}
	slices.Sort(paths)
	return paths
}

func TestFileListFiles(t *testing.T) {
	ctx := t.Context()

	dir := setupFiles(t)
	root := vfs.MustNew(dir)

	l, err := NewFileList(ctx, root, root, []string{"."}, []string{}, []string{})
	require.NoError(t, err)

	fileList, err := l.Files(ctx)
	require.NoError(t, err)
	require.Len(t, fileList, 9)

	l, err = NewFileList(ctx, root, root, []string{"."}, []string{}, []string{"*.go"})
	require.NoError(t, err)

	fileList, err = l.Files(ctx)
	require.NoError(t, err)
	require.Len(t, fileList, 1)

	l, err = NewFileList(ctx, root, root, []string{"."}, []string{"./.databricks/*.go"}, []string{})
	require.NoError(t, err)

	fileList, err = l.Files(ctx)
	require.NoError(t, err)
	require.Len(t, fileList, 10)
}

func TestRecursiveExclude(t *testing.T) {
	ctx := t.Context()

	dir := setupFiles(t)
	root := vfs.MustNew(dir)

	l, err := NewFileList(ctx, root, root, []string{"."}, []string{}, []string{"test/**"})
	require.NoError(t, err)

	fileList, err := l.Files(ctx)
	require.NoError(t, err)
	require.Len(t, fileList, 6)
}

func TestNegateExclude(t *testing.T) {
	ctx := t.Context()

	dir := setupFiles(t)
	root := vfs.MustNew(dir)

	l, err := NewFileList(ctx, root, root, []string{"."}, []string{}, []string{"./*", "!*.txt"})
	require.NoError(t, err)

	fileList, err := l.Files(ctx)
	require.NoError(t, err)
	require.Len(t, fileList, 1)
	require.Equal(t, "test/sub1/sub2/h.txt", fileList[0].Relative)
}

// TestFileListNestedRoot pins the two-root semantics: gitignore rules at the
// worktree root must govern a sync root nested below it. If NewFileList treated
// the sync root as the worktree root, the parent .gitignore would not be loaded
// and ignored.go would leak into the listing.
func TestFileListNestedRoot(t *testing.T) {
	ctx := t.Context()

	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, ".gitignore"), "ignored.go\n")
	testutil.Touch(t, dir, "sub", "keep.go")
	testutil.Touch(t, dir, "sub", "ignored.go")

	worktreeRoot := vfs.MustNew(dir)
	syncRoot := vfs.MustNew(filepath.Join(dir, "sub"))

	l, err := NewFileList(ctx, worktreeRoot, syncRoot, []string{"."}, nil, nil)
	require.NoError(t, err)

	fileList, err := l.Files(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"keep.go"}, relativePaths(fileList))
}

// TestFileListExcludeAppliesToIncludedIgnoredFiles pins that an exclude also drops a
// gitignored file that an include selects: excludes win over includes.
func TestFileListExcludeAppliesToIncludedIgnoredFiles(t *testing.T) {
	ctx := t.Context()

	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, ".gitignore"), "dist/\n")
	testutil.Touch(t, dir, "main.py")
	testutil.Touch(t, dir, "dist", "app.whl")
	testutil.Touch(t, dir, "dist", "build.log")
	root := vfs.MustNew(dir)

	l, err := NewFileList(ctx, root, root, []string{"."}, []string{"dist/*"}, []string{"*.log"})
	require.NoError(t, err)
	files, err := l.Files(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{".gitignore", "dist/app.whl", "main.py"}, relativePaths(files))
}

// TestFileListEmptyPathsIsNop pins that empty paths select no files: callers
// that want the whole root must say so with ["."]. There is no implicit default.
func TestFileListEmptyPathsIsNop(t *testing.T) {
	ctx := t.Context()

	dir := setupFiles(t)
	root := vfs.MustNew(dir)

	l, err := NewFileList(ctx, root, root, nil, nil, nil)
	require.NoError(t, err)
	files, err := l.Files(ctx)
	require.NoError(t, err)
	require.Empty(t, files)
}

// Excludes apply to every listed file, including files under a sync path that is a
// symlink. Before, excludes were listed by walking the root, which does not follow
// symlinks, so these files were uploaded despite matching an exclude.
func TestFileListExcludesUnderSymlinkedPath(t *testing.T) {
	dir := t.TempDir()
	testutil.Touch(t, dir, "shared", "a.log")
	testutil.Touch(t, dir, "shared", "a.py")
	testutil.Touch(t, dir, "shared", "sub", "c.log")
	testutil.Touch(t, dir, "b.log")
	if err := os.Symlink("shared", filepath.Join(dir, "link")); err != nil {
		t.Skipf("cannot create symlink: %s", err)
	}
	if err := os.Symlink("b.log", filepath.Join(dir, "linkfile.log")); err != nil {
		t.Skipf("cannot create symlink: %s", err)
	}
	root := vfs.MustNew(dir)

	for _, tc := range []struct {
		paths   []string
		exclude []string
		want    []string
	}{
		{
			paths:   []string{"link", "linkfile.log"},
			exclude: []string{"*.log"},
			want:    []string{"link/a.py"},
		},
		{
			paths:   []string{"link/sub"},
			exclude: []string{"*.log"},
			want:    []string{},
		},
		{
			paths:   []string{"link"},
			exclude: []string{"link"},
			want:    []string{},
		},
	} {
		l, err := NewFileList(t.Context(), root, root, tc.paths, nil, tc.exclude)
		require.NoError(t, err)
		files, err := l.Files(t.Context())
		require.NoError(t, err)
		assert.Equal(t, tc.want, relativePaths(files), tc.paths)
	}
}

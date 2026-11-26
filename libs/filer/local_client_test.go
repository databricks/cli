package filer_test

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLocalTestClient(t *testing.T) filer.Filer {
	f, err := filer.NewLocalClient(t.TempDir())
	require.NoError(t, err)
	return f
}

func TestLocalClientReadWrite(t *testing.T) {
	ctx := t.Context()
	f := newLocalTestClient(t)

	// Write fails because the intermediate directory doesn't exist.
	err := f.Write(ctx, "/foo/bar", strings.NewReader(`hello world`))
	assert.ErrorIs(t, err, fs.ErrNotExist)

	_, err = f.Read(ctx, "/foo/bar")
	assert.ErrorIs(t, err, fs.ErrNotExist)

	require.NoError(t, f.Mkdir(ctx, "/dir"))
	_, err = f.Read(ctx, "/dir")
	assert.ErrorIs(t, err, fs.ErrInvalid)

	err = f.Write(ctx, "/foo/bar", strings.NewReader(`hello world`), filer.CreateParentDirectories)
	require.NoError(t, err)
	assert.Equal(t, `hello world`, readString(t, f, "/foo/bar"))

	err = f.Write(ctx, "/foo/bar", strings.NewReader(`hello universe`))
	assert.ErrorIs(t, err, fs.ErrExist)

	err = f.Write(ctx, "/foo/bar", strings.NewReader(`hello universe`), filer.OverwriteIfExists)
	require.NoError(t, err)
	assert.Equal(t, `hello universe`, readString(t, f, "/foo/bar"))

	err = f.Write(ctx, "/foo/qux", strings.NewReader(`hello universe`))
	require.NoError(t, err)

	info, err := f.Stat(ctx, "/foo")
	require.NoError(t, err)
	assert.Equal(t, "foo", info.Name())
	assert.True(t, info.Mode().IsDir())
	assert.True(t, info.IsDir())

	info, err = f.Stat(ctx, "/foo/bar")
	require.NoError(t, err)
	assert.Equal(t, "bar", info.Name())
	assert.True(t, info.Mode().IsRegular())
	assert.False(t, info.IsDir())

	err = f.Delete(ctx, "/doesnt_exist")
	assert.ErrorIs(t, err, fs.ErrNotExist)

	_, err = f.Stat(ctx, "/doesnt_exist")
	assert.ErrorIs(t, err, fs.ErrNotExist)

	require.NoError(t, f.Delete(ctx, "/foo/bar"))

	err = f.Delete(ctx, "/foo")
	assert.ErrorIs(t, err, fs.ErrInvalid)

	require.NoError(t, f.Delete(ctx, "/foo", filer.DeleteRecursively))

	// Deleting the root must fail, otherwise later writes under it would fail.
	err = f.Delete(ctx, "/")
	assert.ErrorIs(t, err, fs.ErrInvalid)
}

func TestLocalClientReadDir(t *testing.T) {
	ctx := t.Context()
	f := newLocalTestClient(t)

	entries, err := f.ReadDir(ctx, ".")
	require.NoError(t, err)
	assert.Empty(t, entries)

	require.NoError(t, f.Write(ctx, "/hello.txt", strings.NewReader(`hello world`)))
	require.NoError(t, f.Mkdir(ctx, "/dir"))
	require.NoError(t, f.Write(ctx, "/dir/world.txt", strings.NewReader(`hello world`)))
	// Mkdir creates intermediate directories.
	require.NoError(t, f.Mkdir(ctx, "/dir/a/b/c"))

	_, err = f.ReadDir(ctx, "/dir/a/b/c/d/e")
	assert.ErrorIs(t, err, fs.ErrNotExist)

	entries, err = f.ReadDir(ctx, ".")
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "dir", entries[0].Name())
	assert.True(t, entries[0].IsDir())
	assert.Equal(t, "hello.txt", entries[1].Name())
	assert.False(t, entries[1].IsDir())
	info, err := entries[1].Info()
	require.NoError(t, err)
	assert.Positive(t, info.ModTime().Unix())

	entries, err = f.ReadDir(ctx, "/dir")
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "a", entries[0].Name())
	assert.True(t, entries[0].IsDir())
	assert.Equal(t, "world.txt", entries[1].Name())
	assert.False(t, entries[1].IsDir())
	info, err = entries[1].Info()
	require.NoError(t, err)
	assert.Positive(t, info.ModTime().Unix())

	entries, err = f.ReadDir(ctx, "/dir/a/b")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "c", entries[0].Name())
	assert.True(t, entries[0].IsDir())

	_, err = f.ReadDir(ctx, "/hello.txt")
	assert.ErrorIs(t, err, fs.ErrInvalid)

	require.NoError(t, f.Mkdir(ctx, "empty-dir"))
	entries, err = f.ReadDir(ctx, "empty-dir")
	require.NoError(t, err)
	assert.Empty(t, entries)

	err = f.Write(ctx, "dir-with-one-file/my-file.txt", strings.NewReader("abc"), filer.CreateParentDirectories)
	require.NoError(t, err)
	entries, err = f.ReadDir(ctx, "dir-with-one-file")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "my-file.txt", entries[0].Name())
	assert.False(t, entries[0].IsDir())
}

func TestLocalClientRecursiveDelete(t *testing.T) {
	ctx := t.Context()
	f := newLocalTestClient(t)

	for i, name := range []string{
		"dir/file1",
		"dir/file2",
		"dir/subdir1/file3",
		"dir/subdir1/file4",
		"dir/subdir2/file5",
		"dir/subdir2/file6",
	} {
		content := fmt.Sprintf("content%d", i+1)
		require.NoError(t, f.Write(ctx, name, strings.NewReader(content), filer.CreateParentDirectories))
		assert.Equal(t, content, readString(t, f, name))
	}

	entries, err := f.ReadDir(ctx, "dir")
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.Equal(t, []string{"file1", "file2", "subdir1", "subdir2"}, names)

	err = f.Delete(ctx, "dir")
	assert.ErrorIs(t, err, fs.ErrInvalid)

	require.NoError(t, f.Delete(ctx, "dir", filer.DeleteRecursively))
	_, err = f.ReadDir(ctx, "dir")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestLocalClientConcurrentExclusiveWrite(t *testing.T) {
	assertConcurrentExclusiveWrite(t, newLocalTestClient(t))
}

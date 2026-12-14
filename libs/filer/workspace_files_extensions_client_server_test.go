package filer_test

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/filer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertJupyterLanguage checks that name reads back as a Jupyter notebook of the
// given language. The workspace rewrites the payload on import, so only the format
// and the language survive the round trip.
func assertJupyterLanguage(t *testing.T, f filer.Filer, name, language string) {
	t.Helper()
	var nb struct {
		Nbformat int `json:"nbformat"`
		Metadata struct {
			LanguageInfo struct {
				Name string `json:"name"`
			} `json:"language_info"`
		} `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal([]byte(readString(t, f, name)), &nb))
	assert.Equal(t, 4, nb.Nbformat)
	assert.Equal(t, language, nb.Metadata.LanguageInfo.Name)
}

func entryNames(entries []fs.DirEntry) []string {
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestWorkspaceFilesExtensionsClientReadDir(t *testing.T) {
	ctx := t.Context()
	f := newWorkspaceFilesExtensionsTestFiler(t)

	for _, file := range []struct {
		name    string
		content string
	}{
		{
			name:    "dir1/dir2/dir3/file.txt",
			content: "file content",
		},
		{
			name:    "dir1/notebook.py",
			content: "# Databricks notebook source\nprint('first upload'))",
		},
		{
			name:    "foo.py",
			content: "print('foo')",
		},
		{
			name:    "foo.r",
			content: "print('foo')",
		},
		{
			name:    "foo.scala",
			content: "println('foo')",
		},
		{
			name:    "foo.sql",
			content: "SELECT 'foo'",
		},
		{
			name:    "py1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/py1.ipynb"),
		},
		{
			name:    "pyNb.py",
			content: "# Databricks notebook source\nprint('first upload'))",
		},
		{
			name:    "r1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/r1.ipynb"),
		},
		{
			name:    "rNb.r",
			content: "# Databricks notebook source\nprint('first upload'))",
		},
		{
			name:    "scala1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/scala1.ipynb"),
		},
		{
			name:    "scalaNb.scala",
			content: "// Databricks notebook source\n println(\"first upload\"))",
		},
		{
			name:    "sql1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/sql1.ipynb"),
		},
		{
			name:    "sqlNb.sql",
			content: "-- Databricks notebook source\n SELECT \"first upload\"",
		},
	} {
		require.NoError(t, f.Write(ctx, file.name, strings.NewReader(file.content), filer.CreateParentDirectories))
	}

	// Notebooks are listed with the extension of their language, or .ipynb.
	entries, err := f.ReadDir(ctx, ".")
	require.NoError(t, err)
	assert.Equal(t, []string{
		"dir1",
		"foo.py",
		"foo.r",
		"foo.scala",
		"foo.sql",
		"py1.ipynb",
		"pyNb.py",
		"r1.ipynb",
		"rNb.r",
		"scala1.ipynb",
		"scalaNb.scala",
		"sql1.ipynb",
		"sqlNb.sql",
	}, entryNames(entries))

	entries, err = f.ReadDir(ctx, "dir1")
	require.NoError(t, err)
	assert.Equal(t, []string{"dir2", "notebook.py"}, entryNames(entries))
}

func newWorkspaceFilesExtensionsFilerWithFixtures(t *testing.T) filer.Filer {
	ctx := t.Context()
	f := newWorkspaceFilesExtensionsTestFiler(t)
	for _, file := range []struct {
		name    string
		content string
	}{
		{
			name:    "foo.py",
			content: "# Databricks notebook source\nprint('first upload'))",
		},
		{
			name:    "bar.py",
			content: "print('foo')",
		},
		{
			name:    "p1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/py1.ipynb"),
		},
		{
			name:    "r1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/r1.ipynb"),
		},
		{
			name:    "scala1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/scala1.ipynb"),
		},
		{
			name:    "sql1.ipynb",
			content: testutil.ReadFile(t, "testdata/notebooks/sql1.ipynb"),
		},
		{
			name:    "pretender",
			content: "not a notebook",
		},
		{
			name:    "dir/file.txt",
			content: "file content",
		},
		{
			name:    "scala-notebook.scala",
			content: "// Databricks notebook source\nprintln('first upload')",
		},
	} {
		require.NoError(t, f.Write(ctx, file.name, strings.NewReader(file.content), filer.CreateParentDirectories))
	}
	return f
}

func TestWorkspaceFilesExtensionsClientRead(t *testing.T) {
	ctx := t.Context()
	f := newWorkspaceFilesExtensionsFilerWithFixtures(t)

	assert.Equal(t, "# Databricks notebook source\nprint('first upload'))", readString(t, f, "foo.py"))
	assert.Equal(t, "print('foo')", readString(t, f, "bar.py"))
	assert.Equal(t, "file content", readString(t, f, "dir/file.txt"))
	assert.Equal(t, "// Databricks notebook source\nprintln('first upload')", readString(t, f, "scala-notebook.scala"))
	assert.Equal(t, "not a notebook", readString(t, f, "pretender"))

	assertJupyterLanguage(t, f, "p1.ipynb", "python")
	assertJupyterLanguage(t, f, "r1.ipynb", "r")
	assertJupyterLanguage(t, f, "scala1.ipynb", "scala")
	assertJupyterLanguage(t, f, "sql1.ipynb", "sql")

	for _, name := range []string{
		"non-existent.py",
		// A regular file is not read as a notebook with its extension stripped.
		"pretender.py",
		"pretender.ipynb",
		// A Scala notebook is not read as a Python notebook.
		"scala-notebook.py",
	} {
		_, err := f.Read(ctx, name)
		assert.ErrorIs(t, err, fs.ErrNotExist, name)
	}

	_, err := f.Read(ctx, "dir")
	assert.ErrorIs(t, err, fs.ErrInvalid)
}

func TestWorkspaceFilesExtensionsClientDelete(t *testing.T) {
	ctx := t.Context()
	f := newWorkspaceFilesExtensionsFilerWithFixtures(t)

	for _, name := range []string{
		"foo.py",       // notebook
		"bar.py",       // file
		"p1.ipynb",     // Python Jupyter notebook
		"r1.ipynb",     // R Jupyter notebook
		"scala1.ipynb", // Scala Jupyter notebook
		"sql1.ipynb",   // SQL Jupyter notebook
	} {
		require.NoError(t, f.Delete(ctx, name), name)
		_, err := f.Stat(ctx, name)
		assert.ErrorIs(t, err, fs.ErrNotExist, name)
	}

	for _, name := range []string{
		"non-existent.py",
		// A regular file is not deleted as a notebook with its extension stripped.
		"pretender.py",
		"pretender.ipynb",
		// A Scala notebook is not deleted as a Python notebook.
		"scala-notebook.py",
	} {
		err := f.Delete(ctx, name)
		assert.ErrorIs(t, err, fs.ErrNotExist, name)
	}
	// None of the misnamed deletes removed the objects they resolve to without the extension.
	assert.Equal(t, "not a notebook", readString(t, f, "pretender"))
	assert.Equal(t, "// Databricks notebook source\nprintln('first upload')", readString(t, f, "scala-notebook.scala"))

	err := f.Delete(ctx, "dir")
	assert.ErrorIs(t, err, fs.ErrInvalid)

	require.NoError(t, f.Delete(ctx, "dir", filer.DeleteRecursively))
	_, err = f.Stat(ctx, "dir")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

func TestWorkspaceFilesExtensionsClientStat(t *testing.T) {
	ctx := t.Context()
	f := newWorkspaceFilesExtensionsFilerWithFixtures(t)

	for _, name := range []string{
		"foo.py",       // notebook
		"bar.py",       // file
		"p1.ipynb",     // Python Jupyter notebook
		"r1.ipynb",     // R Jupyter notebook
		"scala1.ipynb", // Scala Jupyter notebook
		"sql1.ipynb",   // SQL Jupyter notebook
		// Notebook extensions match case-insensitively, as in local notebook detection.
		"foo.PY",
		"p1.IPYNB",
	} {
		info, err := f.Stat(ctx, name)
		require.NoError(t, err, name)
		assert.Equal(t, name, info.Name())
		assert.False(t, info.IsDir())
	}

	info, err := f.Stat(ctx, "dir")
	require.NoError(t, err)
	assert.Equal(t, "dir", info.Name())
	assert.True(t, info.IsDir())

	for _, name := range []string{
		"non-existent.py",
		// A regular file is not reported as a notebook with its extension stripped.
		"pretender.py",
		"pretender.ipynb",
		// A Scala notebook is not reported as a Python notebook.
		"scala-notebook.py",
	} {
		_, err := f.Stat(ctx, name)
		assert.ErrorIs(t, err, fs.ErrNotExist, name)
	}
}

func TestWorkspaceFilesExtensionsClientDirectoriesAreNotNotebooks(t *testing.T) {
	ctx := t.Context()
	f := newWorkspaceFilesExtensionsTestFiler(t)

	require.NoError(t, f.Mkdir(ctx, "foo"))

	_, err := f.Read(ctx, "foo.py")
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// A notebook is stored without its extension, but the extension-aware filer only
// resolves it by the name with the extension.
func TestWorkspaceFilesExtensionsClientNotebooksNeedTheirExtension(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   func(t *testing.T, f filer.Filer, name string) error
	}{
		{
			name: "read",
			op: func(t *testing.T, f filer.Filer, name string) error {
				r, err := f.Read(t.Context(), name)
				if err == nil {
					r.Close()
				}
				return err
			},
		},
		{
			name: "stat",
			op: func(t *testing.T, f filer.Filer, name string) error {
				_, err := f.Stat(t.Context(), name)
				return err
			},
		},
		{
			name: "delete",
			op: func(t *testing.T, f filer.Filer, name string) error {
				return f.Delete(t.Context(), name)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkspaceFilesExtensionsTestFiler(t)
			require.NoError(t, f.Write(t.Context(), "foo.ipynb", strings.NewReader(testutil.ReadFile(t, "testdata/notebooks/py1.ipynb"))))

			assert.ErrorIs(t, tc.op(t, f, "foo"), fs.ErrNotExist)
			assert.NoError(t, tc.op(t, f, "foo.ipynb"))
		})
	}
}

// A notebook keeps the format it was written in: a source notebook is not found
// under its .ipynb name, and a Jupyter notebook is not found under its source name.
func TestWorkspaceFilesExtensionsClientExportFormatIsPreserved(t *testing.T) {
	for _, tc := range []struct {
		language      string
		sourceName    string
		sourceContent string
		jupyter       string
	}{
		{
			language:      "python",
			sourceName:    "foo.py",
			sourceContent: "# Databricks notebook source\nprint('foo')",
			jupyter:       "testdata/notebooks/py1.ipynb",
		},
		{
			language:      "r",
			sourceName:    "foo.r",
			sourceContent: "# Databricks notebook source\nprint('foo')",
			jupyter:       "testdata/notebooks/r1.ipynb",
		},
		{
			language:      "scala",
			sourceName:    "foo.scala",
			sourceContent: "// Databricks notebook source\nprintln('foo')",
			jupyter:       "testdata/notebooks/scala1.ipynb",
		},
		{
			language:      "sql",
			sourceName:    "foo.sql",
			sourceContent: "-- Databricks notebook source\nselect 'foo'",
			jupyter:       "testdata/notebooks/sql1.ipynb",
		},
	} {
		t.Run("source_"+tc.language, func(t *testing.T) {
			ctx := t.Context()
			f := newWorkspaceFilesExtensionsTestFiler(t)
			require.NoError(t, f.Write(ctx, tc.sourceName, strings.NewReader(tc.sourceContent)))
			assert.Equal(t, tc.sourceContent, readString(t, f, tc.sourceName))

			_, err := f.Stat(ctx, "foo.ipynb")
			assert.ErrorIs(t, err, fs.ErrNotExist)
			_, err = f.Read(ctx, "foo.ipynb")
			assert.ErrorIs(t, err, fs.ErrNotExist)
			assert.ErrorIs(t, f.Delete(ctx, "foo.ipynb"), fs.ErrNotExist)
		})

		t.Run("jupyter_"+tc.language, func(t *testing.T) {
			ctx := t.Context()
			f := newWorkspaceFilesExtensionsTestFiler(t)
			require.NoError(t, f.Write(ctx, "foo.ipynb", strings.NewReader(testutil.ReadFile(t, tc.jupyter))))
			assertJupyterLanguage(t, f, "foo.ipynb", tc.language)

			_, err := f.Stat(ctx, tc.sourceName)
			assert.ErrorIs(t, err, fs.ErrNotExist)
			_, err = f.Read(ctx, tc.sourceName)
			assert.ErrorIs(t, err, fs.ErrNotExist)
			assert.ErrorIs(t, f.Delete(ctx, tc.sourceName), fs.ErrNotExist)
		})
	}
}

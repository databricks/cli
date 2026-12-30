package filer_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The already-exists error names the path that was written, with its extension,
// for files and for notebooks, which the workspace stores without the extension.
func TestWorkspaceFilesClientWriteExistsNamesUploadPath(t *testing.T) {
	const root = "/Users/tester/exists"
	f, err := filer.NewWorkspaceFilesClient(newTestserverWorkspaceClient(t), root)
	require.NoError(t, err)

	jupyter := `{"cells": [{"cell_type": "code", "source": ["print(1)"], "metadata": {}, "outputs": [], "execution_count": null}], "metadata": {"language_info": {"name": "python"}}, "nbformat": 4, "nbformat_minor": 2}`
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"file.txt", "hello"},
		{"pyNb.py", "# Databricks notebook source\nprint(1)"},
		{"sqlNb.sql", "-- Databricks notebook source\nselect 1"},
		{"jupyterNb.ipynb", jupyter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			require.NoError(t, f.Write(ctx, tc.name, strings.NewReader(tc.content), filer.CreateParentDirectories))

			err := f.Write(ctx, tc.name, strings.NewReader(tc.content))
			assert.ErrorIs(t, err, fs.ErrExist)
			assert.EqualError(t, err, "file already exists: "+root+"/"+tc.name)
		})
	}
}

// A notebook upload whose name a file holds is refused like any existing path,
// so callers that skip existing files (workspace import-dir) skip it.
func TestWorkspaceFilesClientWriteNotebookOverFileExists(t *testing.T) {
	const root = "/Users/tester/exists"
	ctx := t.Context()
	f, err := filer.NewWorkspaceFilesClient(newTestserverWorkspaceClient(t), root)
	require.NoError(t, err)

	require.NoError(t, f.Write(ctx, "dup.py", strings.NewReader("print(1)"), filer.CreateParentDirectories))

	err = f.Write(ctx, "dup.py", strings.NewReader("# Databricks notebook source\nprint(1)"))
	assert.ErrorIs(t, err, fs.ErrExist)
	assert.EqualError(t, err, "file already exists: "+root+"/dup.py")
}

// When the node the error names isn't the upload's name, the error is returned
// as is, so callers that skip existing files stop instead of skipping it. The
// test server names the notebook's source name "dup.py" for these uploads.
func TestWorkspaceFilesClientWriteNotebookOtherNameNotExists(t *testing.T) {
	const root = "/Users/tester/exists"
	jupyter := `{"cells": [], "metadata": {"language_info": {"name": "python"}}, "nbformat": 4, "nbformat_minor": 2}`
	for _, tc := range []struct {
		name    string
		content string
	}{
		{
			name:    "dup.ipynb",
			content: jupyter,
		},
		{
			name:    "dup.PY",
			content: "# Databricks notebook source\nprint(1)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f, err := filer.NewWorkspaceFilesClient(newTestserverWorkspaceClient(t), root)
			require.NoError(t, err)
			require.NoError(t, f.Write(ctx, "dup.py", strings.NewReader("print(1)"), filer.CreateParentDirectories))

			err = f.Write(ctx, tc.name, strings.NewReader(tc.content))
			assert.ErrorContains(t, err, "Node named 'dup.py' already exists")
			assert.NotErrorIs(t, err, fs.ErrExist)
		})
	}
}

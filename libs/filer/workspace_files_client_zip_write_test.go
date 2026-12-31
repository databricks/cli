package filer_test

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// zipArchive returns an archive with an empty file for each name and no
// directory entries, as Python's zipfile and "zip -D" write it.
func zipArchive(t *testing.T, names ...string) *bytes.Reader {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		_, err := zw.Create(name)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return bytes.NewReader(buf.Bytes())
}

func TestWorkspaceFilesClientWriteZipCreatesEntryFolders(t *testing.T) {
	ctx := t.Context()
	f := newWorkspaceFilesTestFiler(t)

	// "new" doesn't exist yet, so the first upload also misses the archive's parent.
	err := f.Write(ctx, "new/fixtures.zip", zipArchive(t, "top.txt", "cases/a/one.json"),
		filer.CreateParentDirectories, filer.OverwriteIfExists)
	require.NoError(t, err)

	for _, name := range []string{"new/top.txt", "new/cases/a/one.json"} {
		_, err = f.Stat(ctx, name)
		assert.NoError(t, err, name)
	}
}

func TestWorkspaceFilesClientWriteZipNamesArchiveWhenFolderIsMissing(t *testing.T) {
	tests := []struct {
		name    string
		archive []string
		mode    []filer.WriteMode
	}{
		{
			// Entries extracted before the 404 are kept, so the upload isn't repeated.
			name:    "without overwrite",
			archive: []string{"cases/one.json"},
			mode:    []filer.WriteMode{filer.CreateParentDirectories},
		},
		{
			name:    "an entry name the CLI doesn't map to a folder",
			archive: []string{"./cases/one.json"},
			mode:    []filer.WriteMode{filer.CreateParentDirectories, filer.OverwriteIfExists},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkspaceFilesTestFiler(t)
			err := f.Write(t.Context(), "fixtures.zip", zipArchive(t, tc.archive...), tc.mode...)
			assert.ErrorContains(t, err, "unable to import /Users/tester/filer/fixtures.zip: the workspace extracts a .zip into /Users/tester/filer and could not find the folder of one of its entries")
		})
	}
}

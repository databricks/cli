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

func TestWorkspaceFilesClientWriteZipEntryFolders(t *testing.T) {
	const archiveError = "unable to import /Users/tester/filer/fixtures.zip: the workspace extracts a .zip into /Users/tester/filer and could not find the folder of one of its entries"
	tests := []struct {
		name    string
		archive []string
		mode    []filer.WriteMode
		// The file the extraction writes, when it succeeds.
		extracted string
		wantErr   string
	}{
		{
			// workspace import-dir creates the folders itself and writes without
			// CreateParentDirectories.
			name:      "without CreateParentDirectories, with overwrite",
			archive:   []string{"cases/one.json"},
			mode:      []filer.WriteMode{filer.OverwriteIfExists},
			extracted: "cases/one.json",
		},
		{
			name:      "a ./ prefix",
			archive:   []string{"./cases/one.json"},
			mode:      []filer.WriteMode{filer.CreateParentDirectories, filer.OverwriteIfExists},
			extracted: "cases/one.json",
		},
		{
			// top.txt is extracted before the 404, so a second upload would conflict on it.
			name:    "without overwrite",
			archive: []string{"top.txt", "cases/one.json"},
			mode:    []filer.WriteMode{filer.CreateParentDirectories},
			wantErr: archiveError,
		},
		{
			name:    "without CreateParentDirectories or overwrite",
			archive: []string{"cases/one.json"},
			wantErr: archiveError,
		},
		{
			name:    "an entry name the CLI doesn't map to a folder",
			archive: []string{"/abs/one.json"},
			mode:    []filer.WriteMode{filer.CreateParentDirectories, filer.OverwriteIfExists},
			wantErr: archiveError,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkspaceFilesTestFiler(t)
			err := f.Write(t.Context(), "fixtures.zip", zipArchive(t, tc.archive...), tc.mode...)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			_, err = f.Stat(t.Context(), tc.extracted)
			assert.NoError(t, err)
		})
	}
}

func TestWorkspaceFilesClientWriteZipMissingParent(t *testing.T) {
	// Without CreateParentDirectories, a missing parent is still reported as missing.
	f := newWorkspaceFilesTestFiler(t)
	err := f.Write(t.Context(), "missing/fixtures.zip", zipArchive(t, "cases/one.json"), filer.OverwriteIfExists)
	assert.EqualError(t, err, "no such directory: /Users/tester/filer/missing")
}

package filer

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func zipOf(t *testing.T, names ...string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		_, err := zw.Create(name)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestZipEntryFolders(t *testing.T) {
	tests := []struct {
		name string
		body []byte
		want []string
	}{
		{
			name: "files at the top level need no folder",
			body: zipOf(t, "a.txt", "b.txt"),
		},
		{
			name: "folders without an entry of their own",
			body: zipOf(t, "cases/one.json", "cases/two.json", "data/x.csv"),
			want: []string{"cases", "data"},
		},
		{
			name: "only the deepest folder of a path, since mkdirs creates its parents",
			body: zipOf(t, "a/b/c/d.txt", "a/e.txt"),
			want: []string{"a/b/c"},
		},
		{
			name: "folders with an entry are still listed for the files in them",
			body: zipOf(t, "pkg/", "pkg/setup.py"),
			want: []string{"pkg"},
		},
		{
			name: "names are cleaned",
			body: zipOf(t, "./cases/one.json", "a/../b/c.txt", "d//e.txt"),
			want: []string{"b", "cases", "d"},
		},
		{
			name: "macOS metadata and names that are absolute or leave the archive's folder are skipped",
			body: zipOf(t, "__MACOSX/x/._a", "../up/a.txt", "/abs/a.txt", "a/../../b/c.txt", "ok/a.txt"),
			want: []string{"ok"},
		},
		{
			name: "a body that isn't a zip archive",
			body: []byte("not a zip"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, zipEntryFolders(tc.body))
		})
	}
}

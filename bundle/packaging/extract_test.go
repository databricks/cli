package packaging

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractRejectsEntriesThatEscape(t *testing.T) {
	tests := []struct {
		name string
		file string
	}{
		{
			name: "parent",
			file: "../evil.txt",
		},
		{
			name: "nested parent",
			file: "foo/../../evil.txt",
		},
		{
			name: "backslash",
			file: `foo\bar.txt`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := writeRawZip(t, test.file)
			err := Extract(path, t.TempDir())
			require.Error(t, err)
			assert.Contains(t, err.Error(), "escapes the archive")
		})
	}
}

func TestExtractRejectsASymlink(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: "link"}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(hdr)
	require.NoError(t, err)
	_, err = w.Write([]byte("/tmp/evil"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	path := filepath.Join(t.TempDir(), "link.dab")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
	err = Extract(path, t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symlink")
}

func writeRawZip(t *testing.T, name string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	_, err := zw.Create(name)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	path := filepath.Join(t.TempDir(), "pkg.dab")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
	return path
}

//go:build unix

package snapshot

import (
	"archive/zip"
	"bytes"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAddLocalFileToZipNamedPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "my_test_code-0.0.1-py3-none-any.whl")
	require.NoError(t, syscall.Mkfifo(pipe, 0o644))

	// Opening the pipe would block here with no writer.
	err := addLocalFileToZip(zip.NewWriter(&bytes.Buffer{}), pipe, "artifacts/.internal")
	assert.ErrorContains(t, err, "is not a regular file")
}

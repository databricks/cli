//go:build unix

package patchwheel

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPatchWheelNamedPipe(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "my_test_code-0.0.1-py3-none-any.whl")
	require.NoError(t, syscall.Mkfifo(pipe, 0o644))

	// Opening the pipe would block here with no writer.
	_, _, err := PatchWheel(pipe, t.TempDir())
	assert.ErrorContains(t, err, "is not a regular file")
}

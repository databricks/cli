//go:build unix

package libraries

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckSourcesNamedPipe(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "code.tgz")
	require.NoError(t, syscall.Mkfifo(pipe, 0o644))

	// Opening the pipe would block here with no writer.
	diags := CheckSources(map[string][]LocationToUpdate{pipe: nil}).Apply(t.Context(), &bundle.Bundle{SyncRootPath: dir})
	require.Len(t, diags, 1)
	assert.Equal(t, "code.tgz is not a regular file", diags[0].Summary)
}

package filer_test

import (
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

func TestLocalClientConcurrentExclusiveWrite(t *testing.T) {
	assertConcurrentExclusiveWrite(t, newLocalTestClient(t))
}

func TestLocalClientErrorsPrintForwardSlashes(t *testing.T) {
	f := newLocalTestClient(t)
	_, err := f.Read(t.Context(), "a/b.txt")
	require.ErrorContains(t, err, "a/b.txt")
	assert.NotContains(t, err.Error(), `\`, "error has a backslash: %s", err)
}

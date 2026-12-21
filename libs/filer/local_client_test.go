package filer_test

import (
	"testing"

	"github.com/databricks/cli/libs/filer"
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

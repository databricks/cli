package filer_test

import (
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/filer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// assertConcurrentExclusiveWrite checks that concurrent writes without
// OverwriteIfExists let exactly one writer create the file. The lock file in
// libs/locker relies on this.
func assertConcurrentExclusiveWrite(t *testing.T, f filer.Filer) {
	t.Helper()
	ctx := t.Context()

	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := range writers {
		wg.Go(func() {
			errs[i] = f.Write(ctx, "file", strings.NewReader(fmt.Sprintf("writer-%d", i)))
		})
	}
	wg.Wait()

	winner := -1
	for i, err := range errs {
		if err == nil {
			assert.Equal(t, -1, winner, "more than one writer created the file")
			winner = i
			continue
		}
		assert.ErrorIs(t, err, fs.ErrExist)
	}
	require.NotEqual(t, -1, winner, "no writer created the file")
	assert.Equal(t, fmt.Sprintf("writer-%d", winner), readString(t, f, "file"))

	// Writers that lost must not leave anything behind.
	entries, err := f.ReadDir(ctx, ".")
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "file", entries[0].Name())
}

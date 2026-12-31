//go:build unix

package ptyterm

import (
	"os"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A read that fails for a reason other than EOF, EIO or the drain's deadline is
// a read failure. It must not be reported as truncated output, which would blame
// the output for arriving late. The master is closed before the pump starts, so
// its first read fails with os.ErrClosed. The pump is built by hand because no
// PTY read can be made to fail that way.
func TestPumpReportsReadFailureNotTruncation(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer w.Close()
	require.NoError(t, r.Close())

	s := &Session{
		master:   r,
		screen:   termemu.NewScreen(10, 2),
		holdGap:  20 * time.Millisecond,
		pumpDone: make(chan struct{}),
		exited:   make(chan struct{}),
	}
	t.Cleanup(func() { _ = s.screen.Close() })
	go s.pump()

	err = s.Drain(t.Context())
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrOutputTruncated)
	assert.ErrorIs(t, err, os.ErrClosed)
	assert.ErrorContains(t, err, "read from terminal failed")
}

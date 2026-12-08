//go:build unix

package ptyterm

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The screen's answers to queries are written to the master, and WriteContext
// ends a blocked write with a deadline on the master. An answer that is written
// during such a deadline is lost, and the child then waits for it forever. The
// answers have their own descriptor, so a deadline set for typed input does not
// reach them. The master's deadline is checked first, so the test shows the
// deadline is in effect.
func TestReplySinkIsNotAffectedByMasterWriteDeadline(t *testing.T) {
	s, err := Start(t.Context(), []string{"/bin/sh", "-c", "sleep 100"}, Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.NoError(t, s.master.SetWriteDeadline(time.Now()))
	_, err = s.master.Write([]byte("x"))
	require.ErrorIs(t, err, os.ErrDeadlineExceeded)

	_, err = s.replies.Write([]byte("\x1b[1;1R"))
	assert.NoError(t, err)
}

// The answers to queries must reach the child's input queue. A child reads them
// with its own timing, which differs between systems, so this counts the queued
// bytes directly. The child stays alive without reading, so nothing drains them.
func TestScreenAnswersReachInputQueue(t *testing.T) {
	s, err := Start(t.Context(), []string{"/bin/sh", "-c", `stty -icanon -echo; printf '\033]11;?\033\\\033[6n'; printf ready; sleep 5`}, Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	require.Eventually(t, func() bool {
		return s.Screen().FlushSnapshot(false).Contains("ready")
	}, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		n, err := PendingInput(s.pty.Slave())
		return err == nil && n >= len("\x1b[1;1R")
	}, 5*time.Second, 10*time.Millisecond)
}

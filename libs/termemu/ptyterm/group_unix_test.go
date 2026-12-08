//go:build unix

package ptyterm

import (
	"os"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type groupSignal struct {
	pgid int
	sig  syscall.Signal
}

// recordGroupKills makes the group signals sent during the test visible. Each
// signal is still sent, so the child behaves as it would without the recorder.
// The test must not run in parallel, since groupKill is package state.
func recordGroupKills(t *testing.T) *[]groupSignal {
	t.Helper()
	var sent []groupSignal
	kill := groupKill
	groupKill = func(pid int, sig syscall.Signal) error {
		sent = append(sent, groupSignal{pid, sig})
		return kill(pid, sig)
	}
	t.Cleanup(func() { groupKill = kill })
	return &sent
}

// Close signals the process group only while the leader runs. Once the leader is
// reaped, its ID can name a different group, so Close must not signal by that ID
// even when a descendant still runs in the original group. A descendant is
// therefore left alone, and the test kills it at the end.
func TestCloseSignalsGroupOnlyWhileLeaderRuns(t *testing.T) {
	t.Run("leader running", func(t *testing.T) {
		s, err := Start(t.Context(), []string{"/bin/sleep", "100"}, Options{})
		require.NoError(t, err)
		sent := recordGroupKills(t)

		require.NoError(t, s.Close())
		require.NotEmpty(t, *sent)
		assert.Equal(t, groupSignal{-s.cmd.Process.Pid, syscall.SIGTERM}, (*sent)[0])
	})

	t.Run("leader reaped, group empty", func(t *testing.T) {
		s, err := Start(t.Context(), []string{"/bin/sh", "-c", "exit 0"}, Options{})
		require.NoError(t, err)
		_, err = s.Wait(t.Context())
		require.NoError(t, err)
		sent := recordGroupKills(t)

		require.NoError(t, s.Close())
		assert.Empty(t, *sent)
	})

	t.Run("leader reaped, descendant running", func(t *testing.T) {
		restore := SetDrainLimit(time.Second)
		t.Cleanup(restore)
		// The kernel sends SIGHUP to the foreground group when the session leader
		// exits. The shell ignores HUP and sleep inherits that disposition, so the
		// descendant outlives its leader on every host, and the check below does not
		// depend on whether init reaps the dead descendant.
		s, err := Start(t.Context(), []string{"/bin/sh", "-c", `trap '' HUP; sleep 30 & echo "child=$!"; exit 0`}, Options{})
		require.NoError(t, err)
		var child int
		require.Eventually(t, func() bool {
			m := regexp.MustCompile(`child=(\d+)`).FindStringSubmatch(s.Screen().Snapshot().Text())
			if m == nil {
				return false
			}
			child, _ = strconv.Atoi(m[1])
			return true
		}, 5*time.Second, 10*time.Millisecond, "the shell prints the descendant's pid")
		t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
		_, err = s.Wait(t.Context())
		require.NoError(t, err)
		sent := recordGroupKills(t)

		assert.ErrorIs(t, s.Signal(os.Kill), os.ErrProcessDone, "a reaped leader takes no KILL by ID")
		require.NoError(t, s.Close())
		assert.Empty(t, *sent, "Close after the leader is reaped must not signal the group by ID")
		assert.NoError(t, syscall.Kill(child, 0), "the descendant is left running, not signaled")
	})
}

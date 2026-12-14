//go:build linux

package ptyterm

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// A descendant that outlives its shell is reparented to the nearest child
// subreaper. When that process never reaps it, the descendant stays a zombie in
// the group, which still answers the group probe, so Close must not wait out the
// grace period for it. The zombie's parent is checked so that a setup which did
// not orphan the process cannot pass the test.
func TestCloseIsNotDelayedByOrphanedZombieMember(t *testing.T) {
	require.NoError(t, unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0))
	t.Cleanup(func() { _ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0) })

	// The subshell forks sleep 0 and exits, so sleep 0 is orphaned while the
	// leader keeps running in the foreground.
	s, err := Start(t.Context(), []string{"/bin/sh", "-c", "(sleep 0 &); echo ready; sleep 30"}, Options{})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return strings.Contains(s.Screen().Snapshot().Text(), "ready")
	}, 5*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		return zombieMemberOf(s.cmd.Process.Pid)
	}, 5*time.Second, 10*time.Millisecond, "the orphaned sleep must exit as a zombie of this process")

	began := time.Now()
	require.NoError(t, s.Close())
	assert.Less(t, time.Since(began), termGrace/2, "Close must not wait for a zombie member to leave the group")
}

// zombieMemberOf reports whether a zombie whose parent is this process is in the
// process group pgid. The stat line is "pid (comm) state ppid pgrp ...", and comm
// may contain spaces, so the fields are read after its closing parenthesis.
func zombieMemberOf(pgid int) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		rest := stat[bytes.LastIndexByte(stat, ')')+1:]
		fields := strings.Fields(string(rest))
		if len(fields) < 3 {
			continue
		}
		if fields[0] == "Z" && fields[1] == strconv.Itoa(os.Getpid()) && fields[2] == strconv.Itoa(pgid) {
			return true
		}
	}
	return false
}

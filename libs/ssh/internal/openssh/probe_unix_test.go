//go:build unix

package openssh

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// assertDescendantStopped checks that the process with pid, a descendant of a probed command,
// stops once the run has returned.
func assertDescendantStopped(t *testing.T, pid int) {
	assert.Eventually(t, func() bool { return processStopped(pid) }, 5*time.Second, 10*time.Millisecond,
		"descendant %d of the probed command is still running", pid)
}

// processStopped reports whether pid no longer runs. A process killed together with its parent
// stays a zombie until init reaps it, so on Linux a zombie counts as stopped.
func processStopped(pid int) bool {
	if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return true
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	// The state is the field after the ")" that closes the command name.
	i := bytes.LastIndexByte(stat, ')')
	return i >= 0 && i+2 < len(stat) && stat[i+2] == 'Z'
}

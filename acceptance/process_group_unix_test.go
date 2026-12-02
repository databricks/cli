//go:build unix

package acceptance_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Scripts run in their own process group so a timeout kills everything they
// started. That takes them out of the terminal's and the CI runner's process
// group, so a signal to the test binary is relayed to them here.
var scriptGroups = struct {
	sync.Mutex
	pgids map[int]bool
}{pgids: map[int]bool{}}

var startSignalRelay = sync.OnceFunc(func() {
	ch := make(chan os.Signal, 1)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		// Notify would un-ignore a signal ignored at startup (e.g. under nohup).
		if !signal.Ignored(sig) {
			signal.Notify(ch, sig)
		}
	}
	go relaySignal(ch)
})

func startScript(cmd *exec.Cmd) error {
	startSignalRelay()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	scriptGroups.Lock()
	defer scriptGroups.Unlock()
	if err := cmd.Start(); err != nil {
		return err
	}
	scriptGroups.pgids[cmd.Process.Pid] = true
	return nil
}

func scriptExited(cmd *exec.Cmd) {
	scriptGroups.Lock()
	defer scriptGroups.Unlock()
	delete(scriptGroups.pgids, cmd.Process.Pid)
}

func killScript(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// relaySignal kills every running script and exits, as the signal would have
// done without the relay. The lock is never released, so no script starts after.
func relaySignal(ch <-chan os.Signal) {
	sig := (<-ch).(syscall.Signal)
	scriptGroups.Lock()
	for pgid := range scriptGroups.pgids {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
	os.Exit(128 + int(sig))
}

func TestRunWithLogKillsProcessGroupOnTimeout(t *testing.T) {
	// The background subshell holds fd 3, so the pipe reaches EOF only once the
	// whole group, not just bash, is dead.
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", "(echo started >&3; sleep 60) & wait")
	cmd.ExtraFiles = []*os.File{w}
	out, err := os.Create(filepath.Join(t.TempDir(), "output.txt"))
	require.NoError(t, err)
	defer out.Close()

	_, err = runWithLog(t, cmd, out, false, 2*time.Second)
	assert.ErrorContains(t, err, "killed due to a timeout")
	require.NoError(t, w.Close())

	require.NoError(t, r.SetReadDeadline(time.Now().Add(10*time.Second)))
	data, err := io.ReadAll(r)
	require.NoError(t, err, "a process in the script's group survived the timeout")
	assert.Equal(t, "started\n", string(data))
}

//go:build unix

package acceptance_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Scripts run in their own process group, which takes them out of the
// terminal's and the CI runner's group. So the first interrupt signal stops
// every script as a timeout does, a second one or the end of the grace period
// kills them, and the signal is then raised again.
var scripts = struct {
	sync.Mutex
	interrupted bool
	pgids       map[int]bool
	running     sync.WaitGroup
}{pgids: map[int]bool{}}

const interruptGracePeriod = 10 * time.Second

var startSignalRelay = sync.OnceFunc(func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, process.InterruptSignals()...)
	go relaySignals(ch)
})

func startScript(cmd *exec.Cmd) error {
	startSignalRelay()
	scripts.Lock()
	defer scripts.Unlock()
	if scripts.interrupted {
		return errors.New("interrupted")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scripts.pgids[cmd.Process.Pid] = true
	scripts.running.Add(1)
	return nil
}

// scriptExited kills whatever the script left running, such as a background job.
func scriptExited(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	scripts.Lock()
	delete(scripts.pgids, cmd.Process.Pid)
	scripts.Unlock()
	scripts.running.Done()
}

// waitIfInterrupted blocks for good once an interrupt signal arrived, so that the output of a
// stopped script never reaches the comparison or -update before the relay raises the signal.
func waitIfInterrupted() {
	scripts.Lock()
	interrupted := scripts.interrupted
	scripts.Unlock()
	if interrupted {
		select {}
	}
}

func signalScripts(sig syscall.Signal) {
	scripts.Lock()
	defer scripts.Unlock()
	scripts.interrupted = true
	for pgid := range scripts.pgids {
		_ = syscall.Kill(-pgid, sig)
	}
}

func relaySignals(ch chan os.Signal) {
	sig := <-ch
	// go test -json reads this output through go, which a SIGTERM to the group ends. A write to that
	// broken pipe must then fail, not kill this process before it has stopped the scripts.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	signalScripts(syscall.SIGTERM)
	stopped := make(chan struct{})
	go func() {
		scripts.running.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-ch:
		signalScripts(syscall.SIGKILL)
	case <-time.After(interruptGracePeriod):
		signalScripts(syscall.SIGKILL)
	}
	process.Raise(sig)
	// Raise returns only if sig was ignored when the process started.
	os.Exit(1)
}

func TestRunWithLogStopsProcessGroup(t *testing.T) {
	tests := []struct {
		name    string
		script  string
		wantErr string
	}{
		{
			name:    "timeout",
			script:  "(echo started >&3; sleep 60) & wait",
			wantErr: "killed due to a timeout",
		},
		{
			name:   "job left running",
			script: "(sleep 60) > /dev/null 2>&1 & echo started >&3",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The subshell holds fd 3, so the pipe reaches EOF only once the
			// whole group, not just bash, is gone.
			r, w, err := os.Pipe()
			require.NoError(t, err)
			defer r.Close()

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash", "-c", tt.script)
			cmd.ExtraFiles = []*os.File{w}
			out, err := os.Create(filepath.Join(t.TempDir(), "output.txt"))
			require.NoError(t, err)
			defer out.Close()

			start := time.Now()
			_, err = runWithLog(t, cmd, out, false, 2*time.Second)
			// Long before the sleep would end by itself.
			assert.Less(t, time.Since(start), 30*time.Second)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
			require.NoError(t, w.Close())

			require.NoError(t, r.SetReadDeadline(time.Now().Add(10*time.Second)))
			data, err := io.ReadAll(r)
			require.NoError(t, err, "a process in the script's group survived")
			assert.Equal(t, "started\n", string(data))
		})
	}
}

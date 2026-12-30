//go:build unix

package softwareartifacts

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/process"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// signalChildEnv is set in a child process that a test starts from the test binary, so that the signals that the
// child sends to itself cannot end the test process.
const signalChildEnv = "SOFTWAREARTIFACTS_SIGNAL_CHILD"

// interruptIgnored is whether the test process started with SIGINT ignored, as a background job of a shell script
// does. It is read before a test catches SIGINT, because catching a signal clears the record that it was ignored.
var interruptIgnored = signal.Ignored(os.Interrupt)

// A closing terminal sends SIGHUP twice: the shell relays one to its foreground job, and the kernel sends one when the
// shell exits. The second one must not end the process before the export file is removed.
func TestPushRemovesTheExportFileWhenTheTerminalCloses(t *testing.T) {
	if os.Getenv(signalChildEnv) != "" {
		err := pushDuringSignals(t, syscall.SIGHUP)
		assert.EqualError(t, err, "export "+localSource+" from the local Docker image store: hangup signal received")
		return
	}
	if !slices.Contains(process.InterruptSignals(), os.Signal(syscall.SIGHUP)) {
		t.Skip("the test process ignores SIGHUP, as under nohup")
	}

	tempDir, out, err := runInChild(t)

	assert.NoError(t, err, "the import must fail with the signal, and the child must not end by it:\n%s", out)
	assert.Empty(t, exportFiles(t, tempDir))
}

func TestPushStopsTheProcessOnASecondCtrlC(t *testing.T) {
	if os.Getenv(signalChildEnv) != "" {
		_ = pushDuringSignals(t, syscall.SIGINT)
		t.Error("the import returned, so a second Ctrl-C did not stop the process")
		return
	}
	skipIfInterruptIgnored(t)

	_, out, err := runInChild(t)

	exitErr, ok := errors.AsType[*exec.ExitError](err)
	require.True(t, ok, "the child did not fail: %v\n%s", err, out)
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	require.True(t, ok)
	assert.True(t, status.Signaled() && status.Signal() == syscall.SIGINT, "the child must end by SIGINT, got %v:\n%s", err, out)
}

// After a command, the CLI catches Ctrl-C again, as the auto-install hook does, so push must leave Ctrl-C to it.
func TestPushLeavesCtrlCToOtherHandlersAfterItReturns(t *testing.T) {
	if os.Getenv(signalChildEnv) != "" {
		caught := make(chan os.Signal, 1)
		signal.Notify(caught, os.Interrupt)
		defer signal.Stop(caught)
		isolateHome(t)
		store := &localStore{client: &fakeDocker{inspectErr: errors.New("the daemon broke")}}
		_, err := push(cmdio.MockDiscard(t.Context()), parseReference(t, localSource), localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, store, progressInterval)
		require.Error(t, err)
		// A context callback runs on its own goroutine, so one that push leaves behind can run after it returns.
		time.Sleep(100 * time.Millisecond)
		require.NoError(t, syscall.Kill(os.Getpid(), syscall.SIGINT))
		select {
		case <-caught:
		case <-time.After(10 * time.Second):
			t.Error("Ctrl-C did not reach the handler of the test")
		}
		return
	}
	skipIfInterruptIgnored(t)

	_, out, err := runInChild(t)

	require.NoError(t, err, "the child must get Ctrl-C after the import returns, and not end by it:\n%s", out)
}

// pushDuringSignals imports a local image whose export sends sig to this process again and again, and returns the
// error of the import.
func pushDuringSignals(t *testing.T, sig syscall.Signal) error {
	isolateHome(t)
	img, err := random.Image(1024, 1)
	require.NoError(t, err)
	export := &signalingExport{sig: sig}
	_, err = push(cmdio.MockDiscard(t.Context()), parseReference(t, localSource), localNames(), destination{host: "dar.invalid", tokens: staticTokens(darToken)}, &localStore{client: &fakeDocker{image: img, export: export}}, progressInterval)
	assert.Equal(t, 1, export.files, "the export file did not exist during the export")
	return err
}

// signalingExport sends sig to this process 20 times in half a second at its first read, as a closing terminal or a
// user who presses Ctrl-C more than once does. It gives no bytes, and a next read fails.
type signalingExport struct {
	sig   syscall.Signal
	files int
	sent  bool
}

func (e *signalingExport) Read([]byte) (int, error) {
	if e.sent {
		return 0, errors.New("the import did not stop on the signal")
	}
	e.sent = true
	files, err := filepath.Glob(filepath.Join(os.TempDir(), exportFilePattern))
	if err != nil {
		return 0, err
	}
	e.files = len(files)
	for range 20 {
		if err := syscall.Kill(os.Getpid(), e.sig); err != nil {
			return 0, err
		}
		time.Sleep(25 * time.Millisecond)
	}
	// A signal reaches the process some time after kill returns.
	time.Sleep(100 * time.Millisecond)
	return 0, nil
}

// runInChild runs t again in a child process, with signalChildEnv set and a new temp directory. It returns the
// directory, and the output and the error of the child.
func runInChild(t *testing.T) (string, string, error) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), signalChildEnv+"=1", "TMPDIR="+dir)
	out, err := cmd.CombinedOutput()
	return dir, string(out), err
}

func skipIfInterruptIgnored(t *testing.T) {
	if interruptIgnored {
		t.Skip("the test process ignores SIGINT, as a background job of a shell script does")
	}
}

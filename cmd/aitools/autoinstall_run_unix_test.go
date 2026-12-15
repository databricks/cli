//go:build unix

package aitools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/process"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// autoInstallSignalHelperEnv makes TestMain run the hook in a helper process,
// which the test signals during the gate lookup. The CLI ends by the signal,
// so it cannot run in the test process.
const autoInstallSignalHelperEnv = "AITOOLS_TEST_SIGNAL_HELPER"

// loginSignalHelperEnv makes TestMain run a login that asks the question in a
// helper process, which the test signals at the question.
const loginSignalHelperEnv = "AITOOLS_TEST_LOGIN_SIGNAL_HELPER"

// sigintIgnoredAtStart is whether the test process started with SIGINT
// ignored. It is read before any test catches SIGINT, which clears the record.
var sigintIgnoredAtStart = signal.Ignored(syscall.SIGINT)

// gateLookupStarted is what the helper prints when its gate lookup starts.
const gateLookupStarted = "looking the gate up"

// signalPhaseEnv makes the helper wait for the signal during the first checks
// of the run, before it takes the lock, instead of during the gate lookup.
const signalPhaseEnv = "AITOOLS_TEST_SIGNAL_PHASE"

// checksStarted is what the helper prints when it waits during the first
// checks, and runReturned what it prints once the run returned.
const (
	checksStarted = "checking the environment"
	runReturned   = "the run returned"
)

func init() {
	runTestHelper = runAutoInstallSignalHelperProcess
}

// runAutoInstallSignalHelperProcess runs the hook when
// TestAutoInstallEndsByTheSignal re-executes the test binary as the helper,
// and the login when TestAskAtLoginEndsByTheSignal does.
func runAutoInstallSignalHelperProcess() {
	if os.Getenv(loginSignalHelperEnv) != "" {
		runLoginSignalHelper()
		os.Exit(0)
	}
	if os.Getenv(autoInstallSignalHelperEnv) == "" {
		return
	}
	// The root command ends the CLI by the signal that the hook returns;
	// exiting normally fails the test.
	if sig := runAutoInstallSignalHelper(); sig != nil {
		process.Raise(sig)
	}
	os.Exit(0)
}

func runAutoInstallSignalHelper() os.Signal {
	// The helper is a new process: it has the real clock, not the test's.
	now = func() time.Time { return autoInstallTestNow }
	// Only the signal ends the lookup.
	gateTimeout = time.Hour
	// A lookup that waits for the manifest until it is stopped.
	gateOn = func(ctx context.Context, _ string) (bool, error) {
		fmt.Fprintln(os.Stderr, gateLookupStarted)
		<-ctx.Done()
		return false, ctx.Err()
	}
	if os.Getenv(signalPhaseEnv) == "checks" {
		// The first check of the run waits for the signal.
		rootInUserHome = func(ctx context.Context) bool {
			fmt.Fprintln(os.Stderr, checksStarted)
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
			return false
		}
	}
	// TestMain has no *testing.T, so t.Context() is unavailable here.
	//nolint:gocritic
	ctx := context.Background()
	ctx = cmdio.InContext(ctx, cmdio.NewTestIO(os.Stdin, io.Discard, os.Stderr))
	ctx = telemetry.WithNewLogger(ctx)
	sig := runAutoInstallHook(ctx)
	fmt.Fprintln(os.Stderr, runReturned)
	return sig
}

// runLoginSignalHelper runs a login that asks the question through the root
// command, as main.go wires it, with stdin a pipe that nobody writes to, and
// with debug logs on stderr. It prints the consent events buffered when the
// run after the login returns. The root command ends the process by the
// signal; returning fails the test.
func runLoginSignalHelper() {
	// The helper is a new process: it has the real clock, not the test's.
	now = func() time.Time { return autoInstallTestNow }
	// A signal at the question ends the run before the post-command hook, so
	// the login hook prints the consent events.
	login := func(cmd *cobra.Command, profile string) os.Signal {
		sig := AskAtLogin(cmd, profile)
		for _, e := range telemetry.BufferedEvents(cmd.Context()) {
			if c := e.AitoolsConsentEvent; c != nil {
				fmt.Fprintf(os.Stderr, "consent event: %s %s %s\n", c.Occasion, c.Answer, c.Previous)
			}
		}
		return sig
	}
	// TestMain has no *testing.T, so t.Context() is unavailable here.
	//nolint:gocritic
	ctx := context.Background()
	cli := root.NewTree(ctx, root.WithAfterCommand(autoUpdateAfterCommand), root.WithAfterLogin(login))
	cli.Add(newLoginStandIn())
	cli.SetIn(cmdio.FakeTTYReader(os.Stdin))
	cli.SetOut(cmdio.FakeTTY(io.Discard))
	cli.SetErr(cmdio.FakeTTY(os.Stderr))
	if err := cli.Execute(ctx, []string{"auth", "login", "--log-level", "debug"}); err != nil {
		if exit, ok := errors.AsType[*root.SignalExit](err); ok {
			process.Raise(exit.Signal)
		}
	}
}

// Ctrl+C at the question of the login ends the CLI by the signal, only after
// the question was recorded as asked: the consent stays unknown and no later
// login asks again. Nothing is installed. The question is logged as
// unanswered and uploaded with the profile the login saved, before the
// signal ends the CLI.
func TestAskAtLoginEndsByTheSignal(t *testing.T) {
	// The helper inherits a SIGINT ignored at start, as in a background job
	// of a shell without job control, and the CLI then rightly does not end
	// by it.
	if sigintIgnoredAtStart {
		t.Skip("SIGINT was ignored when the test started")
	}
	home := setupAutoInstallHome(t, unaskedState)
	ws := newWorkspaceStandIn(t, map[string]string{}, http.StatusOK)
	saveLoginProfile(t, "host = "+ws.server.URL+"\ntoken = dapi-login\n")
	helper := exec.Command(os.Args[0])
	helper.Env = append(os.Environ(), loginSignalHelperEnv+"=1", "DATABRICKS_CLI_DISABLE_TELEMETRY=")
	stdin, err := helper.StdinPipe()
	require.NoError(t, err)
	t.Cleanup(func() { _ = stdin.Close() })
	var stderr lockedBuffer
	helper.Stderr = &stderr
	require.NoError(t, helper.Start())

	// The card and the line that takes the answer are two writes, and the
	// debug logs of the config that resolves meanwhile can come between them.
	output := waitForOutput(t, &stderr, installQuestion)
	// The card is styled for the helper's terminal; the question line is not.
	plain := ansi.Strip(output)
	card := strings.Index(plain, cursorCard)
	require.True(t, card >= 0 && card < strings.Index(plain, installQuestion), "the card is not above the question:\n%s", output)
	// Ctrl+C does not wait for the config that the login uploads with, which
	// resolves while the question waits, so the signal is sent once it has.
	waitForOutput(t, &stderr, "finished resolving profile test to upload with")
	require.NoError(t, helper.Process.Signal(syscall.SIGINT))
	output = waitForOutput(t, &stderr, "logs uploaded successfully")
	assert.Contains(t, output, "consent event: AUTH_LOGIN_QUESTION UNANSWERED UNKNOWN")

	waitErr := make(chan error, 1)
	go func() { waitErr <- helper.Wait() }()
	select {
	case err := <-waitErr:
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		require.True(t, ok, "the helper exited with %v; it printed:\n%s", err, stderr.String())
		status := exitErr.Sys().(syscall.WaitStatus)
		assert.True(t, status.Signaled(), "the helper must end by the signal, got %v", err)
		assert.Equal(t, syscall.SIGINT, status.Signal())
	case <-time.After(10 * time.Second):
		_ = helper.Process.Kill()
		t.Fatal("the signal did not end the helper")
	}

	state, err := consent.Load(t.Context())
	require.NoError(t, err)
	assert.Equal(t, consent.State{ConsentAsked: true, ID: "treatment-machine"}, state)
	assert.NoDirExists(t, filepath.Join(home, ".cursor", "skills"))
	assert.Equal(t, []string{"consent AUTH_LOGIN_QUESTION UNANSWERED UNKNOWN"}, eventKinds(ws.received()))
}

// A signal during the first checks of the run stops it before it takes the
// lock, looks the gate up or counts an attempt, and still ends the CLI by that
// signal once the run returned.
func TestAutoInstallStopsBeforeTheLockOnASignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			if (sig == syscall.SIGINT && sigintIgnoredAtStart) || !slices.Contains(process.InterruptSignals(), os.Signal(sig)) {
				t.Skipf("%v was ignored when the test started", sig)
			}
			setupAutoInstallHome(t, "")
			t.Setenv("TERM", "xterm")
			helper := exec.Command(os.Args[0])
			helper.Env = append(os.Environ(), autoInstallSignalHelperEnv+"=1", signalPhaseEnv+"=checks")
			var stderr lockedBuffer
			helper.Stderr = &stderr
			require.NoError(t, helper.Start())

			waitForOutput(t, &stderr, checksStarted)
			require.NoError(t, helper.Process.Signal(sig))

			waitErr := make(chan error, 1)
			go func() { waitErr <- helper.Wait() }()
			select {
			case err := <-waitErr:
				exitErr, ok := errors.AsType[*exec.ExitError](err)
				require.True(t, ok, "the helper exited with %v; it printed:\n%s", err, stderr.String())
				status := exitErr.Sys().(syscall.WaitStatus)
				assert.True(t, status.Signaled(), "the helper must end by the signal, got %v", err)
				assert.Equal(t, sig, status.Signal())
			case <-time.After(10 * time.Second):
				_ = helper.Process.Kill()
				t.Fatal("the signal did not end the helper")
			}
			out := stderr.String()
			assert.Contains(t, out, runReturned, "the run returns before the CLI ends by the signal")
			assert.NotContains(t, out, gateLookupStarted)

			state, err := consent.Load(t.Context())
			require.NoError(t, err)
			assert.Equal(t, consent.State{Consented: true, ID: "treatment-machine"}, state, "no attempt and no gate failure")
		})
	}
}

// A signal during the gate lookup ends the CLI by that signal, so that the
// shell stops the script or loop that ran the command, and only after the
// version is recorded: the next command does not look the gate up again.
func TestAutoInstallEndsByTheSignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			// The helper inherits a SIGINT or SIGHUP ignored at start (e.g.
			// under nohup or a backgrounded runner), and then rightly leaves it
			// alone.
			if (sig == syscall.SIGINT && sigintIgnoredAtStart) || !slices.Contains(process.InterruptSignals(), os.Signal(sig)) {
				t.Skipf("%v was ignored when the test started", sig)
			}
			setupAutoInstallHome(t, "")
			t.Setenv("TERM", "xterm")
			helper := exec.Command(os.Args[0])
			helper.Env = append(os.Environ(), autoInstallSignalHelperEnv+"=1")
			var stderr lockedBuffer
			helper.Stderr = &stderr
			require.NoError(t, helper.Start())

			waitForOutput(t, &stderr, gateLookupStarted)
			require.NoError(t, helper.Process.Signal(sig))

			waitErr := make(chan error, 1)
			go func() { waitErr <- helper.Wait() }()
			select {
			case err := <-waitErr:
				exitErr, ok := errors.AsType[*exec.ExitError](err)
				require.True(t, ok, "the helper exited with %v; it printed:\n%s", err, stderr.String())
				status := exitErr.Sys().(syscall.WaitStatus)
				assert.True(t, status.Signaled(), "the helper must end by the signal, got %v", err)
				assert.Equal(t, sig, status.Signal())
			case <-time.After(10 * time.Second):
				_ = helper.Process.Kill()
				t.Fatal("the signal did not end the helper")
			}

			state, err := consent.Load(t.Context())
			require.NoError(t, err)
			assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: 3, LastRun: autoInstallTestNow, Consented: true, ID: "treatment-machine"}, state)
		})
	}
}

// waitForOutput waits until the helper has printed want to out, its
// cmd.Stderr, and returns all that it printed so far.
func waitForOutput(t *testing.T, out *lockedBuffer, want string) string {
	t.Helper()
	if !assert.Eventually(t, func() bool { return strings.Contains(out.String(), want) }, 10*time.Second, 10*time.Millisecond) {
		t.Fatalf("the helper did not print %q; it printed:\n%s", want, out.String())
	}
	return out.String()
}

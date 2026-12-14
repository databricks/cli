package openssh

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/atomicfile"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want string
	}{
		{"ubuntu", "OpenSSH_9.6p1 Ubuntu-3ubuntu13.20, OpenSSL 3.0.13 30 Jan 2024\n", "9.6p1"},
		{"macos", "OpenSSH_9.8p1, LibreSSL 3.3.6\n", "9.8p1"},
		{"windows", "OpenSSH_for_Windows_9.5p1, LibreSSL 3.8.2\r\n", "9.5p1"},
		{"openbsd without portable suffix", "OpenSSH_9.9, LibreSSL 4.0.0\n", "9.9"},
		{"warning before the version line", "Warning: something odd in ~/.ssh/config\nOpenSSH_9.6p1 Ubuntu-3ubuntu13.20, OpenSSL 3.0.13 30 Jan 2024\n", "9.6p1"},
		{"another implementation", "Dropbear v2022.83\n", ""},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, parseVersion(tt.out))
		})
	}
}

func TestParseKex(t *testing.T) {
	got := parseKex("curve25519-sha256\n  sntrup761x25519-sha512@openssh.com \r\n\nmlkem768x25519-sha256\n")
	assert.Equal(t, []string{"curve25519-sha256", KexSNTRUP761X25519, KexMLKEM768X25519}, got)

	empty := parseKex("")
	assert.NotNil(t, empty)
	assert.Empty(t, empty)
}

type sshCall struct {
	combined bool
	args     string
}

// stubSSH replaces runSSH with responses keyed by the joined arguments, and records the calls.
// Probe runs the calls concurrently, so the stub is safe for concurrent use and the recorded
// order is not meaningful.
func stubSSH(t *testing.T, responses map[string]func() ([]byte, error)) *[]sshCall {
	var mu sync.Mutex
	var calls []sshCall
	orig := runSSH
	t.Cleanup(func() { runSSH = orig })
	runSSH = func(ctx context.Context, combined bool, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		mu.Lock()
		calls = append(calls, sshCall{combined: combined, args: joined})
		mu.Unlock()
		_, hasDeadline := ctx.Deadline()
		assert.True(t, hasDeadline, "every ssh call must be bounded by a timeout")
		respond, ok := responses[joined]
		if !assert.True(t, ok, "unexpected ssh call: %s", joined) {
			return nil, fmt.Errorf("unexpected ssh call: %s", joined)
		}
		return respond()
	}
	return &calls
}

func ok(out string) func() ([]byte, error) {
	return func() ([]byte, error) { return []byte(out), nil }
}

func fail(err error) func() ([]byte, error) {
	return func() ([]byte, error) { return nil, err }
}

func TestProbe(t *testing.T) {
	const versionOut = "OpenSSH_9.6p1 Ubuntu-3ubuntu13.20, OpenSSL 3.0.13 30 Jan 2024\n"
	const kexOut = "curve25519-sha256\nsntrup761x25519-sha512@openssh.com\n"
	exitErr := &exec.ExitError{}

	tests := []struct {
		name      string
		responses map[string]func() ([]byte, error)
		want      Client
	}{
		{
			name:      "both succeed",
			responses: map[string]func() ([]byte, error){"-V": ok(versionOut), "-Q kex": ok(kexOut)},
			want:      Client{Version: "9.6p1", Kex: []string{"curve25519-sha256", KexSNTRUP761X25519}},
		},
		{
			name:      "version fails, kex still read",
			responses: map[string]func() ([]byte, error){"-V": fail(exec.ErrNotFound), "-Q kex": ok(kexOut)},
			want:      Client{Kex: []string{"curve25519-sha256", KexSNTRUP761X25519}},
		},
		{
			name:      "client too old for -Q",
			responses: map[string]func() ([]byte, error){"-V": ok(versionOut), "-Q kex": fail(exitErr)},
			want:      Client{Version: "9.6p1"},
		},
		{
			name:      "no ssh",
			responses: map[string]func() ([]byte, error){"-V": fail(exec.ErrNotFound), "-Q kex": fail(exec.ErrNotFound)},
			want:      Client{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := stubSSH(t, tt.responses)
			p := Start(t.Context())
			p.wg.Wait()
			assert.Equal(t, tt.want, p.Collect())
			// -V prints to stderr, so it needs the combined output; -Q kex prints to stdout.
			assert.ElementsMatch(t, []sshCall{{combined: true, args: "-V"}, {combined: false, args: "-Q kex"}}, *calls)
		})
	}
}

// hangingSSH replaces runSSH with calls that block until the probe's context ends, like an ssh
// stuck on a broken config, except for the arguments in responses, which return at once. It
// returns the deadlines the hanging calls saw.
func hangingSSH(t *testing.T, responses map[string]func() ([]byte, error)) func() []time.Time {
	var mu sync.Mutex
	var deadlines []time.Time
	orig := runSSH
	t.Cleanup(func() { runSSH = orig })
	runSSH = func(ctx context.Context, combined bool, args ...string) ([]byte, error) {
		if respond, ok := responses[strings.Join(args, " ")]; ok {
			return respond()
		}
		deadline, _ := ctx.Deadline()
		mu.Lock()
		deadlines = append(deadlines, deadline)
		mu.Unlock()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return func() []time.Time {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(deadlines)
	}
}

// shortCollectGrace shortens collectGrace for the test.
func shortCollectGrace(t *testing.T) {
	orig := collectGrace
	collectGrace = 50 * time.Millisecond
	t.Cleanup(func() { collectGrace = orig })
}

func TestCollectBoundsWaitForHangingSSH(t *testing.T) {
	shortCollectGrace(t)
	deadlines := hangingSSH(t, nil)

	p := Start(t.Context())
	// Both calls run at the same time: wait until both have started.
	require.Eventually(t, func() bool { return len(deadlines()) == 2 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, deadlines()[0], deadlines()[1], "both ssh calls must share one deadline")

	start := time.Now()
	assert.Equal(t, Client{}, p.Collect())
	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, collectGrace)
	assert.Less(t, elapsed, probeTimeout/2, "Collect waited for the hanging calls past its grace")

	// Collect stops the calls rather than leaving them to run into the timeout.
	stopped := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(probeTimeout / 2):
		t.Fatal("Collect did not stop the hanging ssh calls")
	}
}

func TestCollectKeepsFinishedObservations(t *testing.T) {
	shortCollectGrace(t)
	const versionOut = "OpenSSH_9.6p1 Ubuntu-3ubuntu13.20, OpenSSL 3.0.13 30 Jan 2024\n"
	// -V answers at once; -Q kex hangs.
	hangingSSH(t, map[string]func() ([]byte, error){"-V": ok(versionOut)})

	p := Start(t.Context())
	require.Eventually(t, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.observed.Version != ""
	}, 10*time.Second, time.Millisecond)

	assert.Equal(t, Client{Version: "9.6p1"}, p.Collect())
	p.wg.Wait()
}

func TestCollectWaitsForObservationsFinishingWithinGrace(t *testing.T) {
	const versionOut = "OpenSSH_9.6p1 Ubuntu-3ubuntu13.20, OpenSSL 3.0.13 30 Jan 2024\n"
	const kexOut = "curve25519-sha256\n"
	// Like a command that fails at once: Collect runs right after Start, before ssh answers.
	slow := func(out string) func() ([]byte, error) {
		return func() ([]byte, error) {
			time.Sleep(20 * time.Millisecond)
			return []byte(out), nil
		}
	}
	stubSSH(t, map[string]func() ([]byte, error){"-V": slow(versionOut), "-Q kex": slow(kexOut)})

	assert.Equal(t, Client{Version: "9.6p1", Kex: []string{"curve25519-sha256"}}, Start(t.Context()).Collect())
}

func TestStartStopsWhenContextIsCanceled(t *testing.T) {
	hangingSSH(t, nil)

	ctx, cancel := context.WithCancel(t.Context())
	p := Start(ctx)
	// A Ctrl-C cancels the command's context; the probe must stop with it.
	cancel()

	stopped := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(probeTimeout / 2):
		t.Fatal("the probe did not stop when the context was canceled")
	}
	assert.Equal(t, Client{}, p.Collect())
}

func TestProbeTimeoutStopsHangingSSH(t *testing.T) {
	origTimeout := probeTimeout
	probeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { probeTimeout = origTimeout })
	hangingSSH(t, nil)

	// Without Collect, the timeout alone ends the calls.
	start := time.Now()
	p := Start(t.Context())
	p.wg.Wait()
	assert.Less(t, time.Since(start), 10*probeTimeout)
	assert.Equal(t, Client{}, p.Collect())
}

// helperRoleEnv makes the test binary run as a helper process of
// TestRunCommandStopsWrapperThatHoldsOutput instead of running the tests.
const helperRoleEnv = "OPENSSH_TEST_HELPER_ROLE"

const (
	// roleLauncher is an ssh wrapper that starts a child and waits for it. The child inherits
	// the wrapper's output, so the output stays open after the wrapper is killed.
	roleLauncher = "launcher"
	// roleHoldingChild is the launcher's child. It keeps the inherited output open.
	roleHoldingChild = "holding-child"
	// roleNoisy prints more than maxOutputBytes to stdout and to stderr, then exits.
	roleNoisy = "noisy"
)

// helperPIDFileEnv names a file the holding child writes its PID to, so a test can check that
// the child is gone after the run.
const helperPIDFileEnv = "OPENSSH_TEST_HELPER_PID_FILE"

// holdingChildSleep is how long the child keeps the output open. It is far longer than the
// probe's timeout and wait delay, so a run that waits for the child stands out.
const holdingChildSleep = 20 * time.Second

func TestMain(m *testing.M) {
	switch os.Getenv(helperRoleEnv) {
	case roleLauncher:
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), helperRoleEnv+"="+roleHoldingChild)
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		_ = child.Run()
	case roleHoldingChild:
		if path := os.Getenv(helperPIDFileEnv); path != "" {
			// Atomic, so the test never reads a partly written PID.
			_ = atomicfile.Write(path, []byte(strconv.Itoa(os.Getpid())), 0o600)
		}
		time.Sleep(holdingChildSleep)
	case roleNoisy:
		chunk := strings.Repeat("x", 4096)
		for range 4 * maxOutputBytes / len(chunk) {
			fmt.Fprint(os.Stdout, chunk)
			fmt.Fprint(os.Stderr, chunk)
		}
	default:
		m.Run()
	}
}

func TestRunCommandStopsWrapperThatHoldsOutput(t *testing.T) {
	t.Setenv(helperRoleEnv, roleLauncher)

	for _, combined := range []bool{true, false} {
		t.Run(fmt.Sprintf("combined=%v", combined), func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			t.Setenv(helperPIDFileEnv, pidFile)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			errc := make(chan error, 1)
			go func() {
				_, err := runCommand(ctx, os.Args[0], combined)
				errc <- err
			}()

			// Cancel only once the holding child runs. A run canceled earlier never starts the
			// child, and on a loaded Windows runner starting the launcher and its child can take
			// longer than a fixed timeout.
			pid := waitForPID(t, pidFile, errc)
			cancel()

			// The run stops within probeWaitDelay of the cancellation, even though the child
			// keeps the output open. The margin is for slow runners.
			select {
			case err := <-errc:
				assert.Error(t, err)
			case <-time.After(5 * probeWaitDelay):
				t.Fatal("the child kept the run open past the cancellation")
			}
			assertDescendantStopped(t, pid)
		})
	}
}

// waitForPID returns the PID the holding child writes to path. It fails the test if the run
// that errc reports on ends first, since the child will then never start.
func waitForPID(t *testing.T, path string, errc <-chan error) int {
	t.Helper()
	deadline := time.After(holdingChildSleep / 2)
	for {
		if b, err := os.ReadFile(path); err == nil {
			pid, err := strconv.Atoi(string(b))
			require.NoError(t, err)
			return pid
		}
		select {
		case err := <-errc:
			t.Fatalf("the run ended before the holding child started: %v", err)
		case <-deadline:
			t.Fatal("the holding child did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestRunCommandRejectsOversizedOutput(t *testing.T) {
	t.Setenv(helperRoleEnv, roleNoisy)

	for _, combined := range []bool{true, false} {
		t.Run(fmt.Sprintf("combined=%v", combined), func(t *testing.T) {
			out, err := runCommand(t.Context(), os.Args[0], combined)
			assert.ErrorIs(t, err, errOutputTooLarge)
			assert.Nil(t, out)
		})
	}
}

func TestLimitedBuffer(t *testing.T) {
	b := &limitedBuffer{limit: 4}

	n, err := b.Write([]byte("abc"))
	assert.Equal(t, 3, n)
	assert.NoError(t, err)

	// A write that would cross the limit is rejected whole, and so is every write after it.
	_, err = b.Write([]byte("de"))
	assert.ErrorIs(t, err, errOutputTooLarge)
	_, err = b.Write([]byte("f"))
	assert.ErrorIs(t, err, errOutputTooLarge)

	assert.True(t, b.exceeded)
	assert.Equal(t, "abc", b.buf.String())
}

func TestSupportsKex(t *testing.T) {
	c := Client{Kex: []string{KexSNTRUP761X25519}}

	supported, known := c.SupportsKex(KexSNTRUP761X25519)
	assert.True(t, supported)
	assert.True(t, known)

	supported, known = c.SupportsKex(KexMLKEM768X25519)
	assert.False(t, supported)
	assert.True(t, known)

	supported, known = Client{}.SupportsKex(KexMLKEM768X25519)
	assert.False(t, supported)
	assert.False(t, known)
}

func TestClientTelemetry(t *testing.T) {
	assert.Nil(t, Client{}.Telemetry())

	assert.Equal(t, &protos.SshLocalClient{OpensshVersion: "9.6p1"}, Client{Version: "9.6p1"}.Telemetry())

	assert.Equal(t, &protos.SshLocalClient{
		KexMlkem768x25519Sha256:  protos.SshKexSupportUnsupported,
		KexSntrup761x25519Sha512: protos.SshKexSupportUnsupported,
	}, Client{Kex: []string{}}.Telemetry())

	assert.Equal(t, &protos.SshLocalClient{
		OpensshVersion:           "9.6p1",
		KexMlkem768x25519Sha256:  protos.SshKexSupportUnsupported,
		KexSntrup761x25519Sha512: protos.SshKexSupportSupported,
	}, Client{Version: "9.6p1", Kex: []string{"curve25519-sha256", KexSNTRUP761X25519}}.Telemetry())
}

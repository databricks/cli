//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// skipUnlessLinux skips a test whose outcome depends on the terminal outliving
// its session leader. darwin revokes the terminal when the leader exits, so a
// descendant cannot hold it open there (see Drain).
func skipUnlessLinux(t testing.TB) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("darwin revokes the terminal when the leader exits, so a descendant cannot hold it open")
	}
}

// --env TERM=... must win over --term, so a test can pick its TERM with --env,
// the same way it sets any other variable.
func TestEnvTermWinsOverTermFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "term flag", args: []string{"--term", "screen"}, want: "screen"},
		{name: "env overrides term flag", args: []string{"--term", "screen", "--env", "TERM=dumb"}, want: "dumb"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM", "linux")
			args := append(tc.args, "--", "sh", "-c", "echo term=$TERM")
			var stdout, stderr bytes.Buffer
			tape := strings.NewReader("wait \"term=" + tc.want + "\"\nexpect-exit 0\n")
			code := run(args, tape, &stdout, &stderr)
			require.Equal(t, 0, code, "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
			assert.Contains(t, stdout.String(), "exit code: 0")
		})
	}
}

// PTYTEST_SIZE sets the size when --size does not, and --size wins over it.
func TestSizeEnvIsDefaultForSizeFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "env",
			want: "20 60",
		},
		{
			name: "flag wins",
			args: []string{"--size", "70x25"},
			want: "25 70",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(sizeEnv, "60x20")
			args := append(tc.args, "--", "sh", "-c", "echo size=$(stty size)")
			var stdout, stderr bytes.Buffer
			tape := strings.NewReader("wait \"size=" + tc.want + "\"\nexpect-exit 0\n")
			code := run(args, tape, &stdout, &stderr)
			require.Equal(t, 0, code, "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
		})
	}
}

// A descendant that holds the terminal open without printing keeps the drain
// going after the child exits with 7. The wait then times out on a screen that
// never changes. The report must still show the status, then the truncation
// note, as an exit command would, and not the status alone.
func TestRunFailureAfterExitNotesTruncationOnPTY(t *testing.T) {
	skipUnlessLinux(t)
	args := []string{"--timeout", "30s", "--", "sh", "-c", "trap '' HUP; sleep 30 & exit 7"}
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader("wait \"never\" --timeout 1s\n"), &stdout, &stderr)
	require.Equal(t, 1, code)
	assert.Equal(t, "exit code: 7\nnote: output truncated: the terminal stayed open after the process exited\n", stdout.String())
	assert.Contains(t, stderr.String(), "--- ptytest FAILED: line 1: wait \"never\" --timeout 1s: timed out after 1s ---")
}

// A raw-mode child that never reads fills its input queue, and a type larger
// than the queue blocks. The run must end at --timeout and name the queue, not
// hang past the deadline.
func TestRunTypeIntoFullInputQueueFailsAtTimeout(t *testing.T) {
	args := []string{"--timeout", "1s", "--", "sh", "-c", "stty raw -echo; echo ready; sleep 100"}
	tape := "wait \"ready\"\ntype \"" + strings.Repeat("x", 512<<10) + "\"\nexpect-exit 0\n"
	var stdout, stderr bytes.Buffer
	began := time.Now()
	code := run(args, strings.NewReader(tape), &stdout, &stderr)
	require.Equal(t, 1, code)
	assert.Less(t, time.Since(began), 5*time.Second)
	assert.Contains(t, stderr.String(), "the program's input queue is full and did not drain before the run ended: context deadline exceeded")
}

// failingWriter fails every write, as a stdout that is closed or full does.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// A report that cannot be written fails the run. The exit code alone does not say
// why, so the reason must reach stderr.
func TestRunReportsWriteErrorOnStderr(t *testing.T) {
	var stderr bytes.Buffer
	code := run([]string{"--", "sh", "-c", "echo hi"}, strings.NewReader("wait \"hi\"\nexpect-exit 0\n"), failingWriter{}, &stderr)
	require.Equal(t, 1, code)
	assert.Equal(t, "ptytest: writing report: disk full\n", stderr.String())
}

// closeFailingFile accepts every write and fails Close, as a file system does when
// it reports a delayed write error only on close.
type closeFailingFile struct{}

func (closeFailingFile) Write(p []byte) (int, error) { return len(p), nil }

func (closeFailingFile) Close() error { return errors.New("no space left on device") }

// A run that passed must still fail when the --raw file cannot be closed, since
// the file may be incomplete. The close error must reach stderr, because the exit
// code alone does not say why.
func TestRunFailsWhenOutputCloseFails(t *testing.T) {
	createRaw = func(string) (io.WriteCloser, error) { return closeFailingFile{}, nil }
	t.Cleanup(func() { createRaw = defaultCreateRaw })
	args := []string{"--raw", filepath.Join(t.TempDir(), "out"), "--", "sh", "-c", "exit 0"}
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader("expect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 1, code, "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	assert.Contains(t, stderr.String(), "no space left on device")
}

// releaseAfterFailure is the stderr of a run. The failure block is the last thing
// the run writes before the program is closed, and it is written after the screen
// at failure was read, so a write of its end marks the point after which late
// output may arrive without being part of the failure.
type releaseAfterFailure struct {
	mark string
	buf  bytes.Buffer
}

func (r *releaseAfterFailure) Write(p []byte) (int, error) {
	r.buf.Write(p)
	if bytes.Contains(p, []byte("--- end screen at failure ---")) {
		if err := os.WriteFile(r.mark, nil, 0o644); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// The program prints ready, then waits. A descendant that holds the terminal
// writes ARRIVED only once the failure block has been written, so the late output
// cannot be in the screen at failure, whatever the machine's timing. The test
// waits for ready before the failing wait, so the screen has it.
func TestRunFailureScreenPredatesLateOutputOnPTY(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "reported")
	script := fmt.Sprintf("trap '' HUP; echo ready; (while [ ! -e '%s' ]; do sleep 0.01; done; printf ARRIVED) & sleep 30", mark)
	args := []string{"--timeout", "30s", "--", "sh", "-c", script}
	var stdout bytes.Buffer
	stderr := &releaseAfterFailure{mark: mark}
	code := run(args, strings.NewReader("wait \"ready\"\nwait \"ARRIVED\" --timeout 100ms\n"), &stdout, stderr)
	require.Equal(t, 1, code)
	require.FileExists(t, mark, "the failure block was not written")
	assert.Contains(t, stderr.buf.String(), "--- ptytest FAILED: line 2: wait \"ARRIVED\" --timeout 100ms: timed out after 100ms ---\n--- screen at failure ---\nready\n--- end screen at failure ---\n")
	// The header names the awaited text, so only the body after it is checked.
	_, body, _ := strings.Cut(stderr.buf.String(), "\n")
	assert.NotContains(t, body, "ARRIVED")
}

// A run that ends at --timeout kills the program. The kill is the harness's, so
// the transcript shows the failure and no exit status for the program.
func TestRunTimeoutKillPrintsNoExitStatusOnPTY(t *testing.T) {
	args := []string{"--timeout", "300ms", "--", "sh", "-c", "sleep 30"}
	var stdout, stderr bytes.Buffer
	began := time.Now()
	code := run(args, strings.NewReader("wait \"never\"\n"), &stdout, &stderr)
	require.Equal(t, 1, code)
	assert.Less(t, time.Since(began), 10*time.Second)
	assert.Contains(t, stderr.String(), "--- ptytest FAILED: line 1: wait \"never\": context deadline exceeded ---")
	assert.Empty(t, stdout.String())
}

// A child that is silent for longer than the no-frame timeout, then writes once,
// is not a program that never settles. Silence is not output, so the wait must
// accept the write as an ordinary boundary.
func TestWaitSucceedsAfterSilenceLongerThanNoFrameTimeoutOnPTY(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--", "sh", "-c", "sleep 2.25; echo READY"}, strings.NewReader("wait \"READY\" --timeout 5s\nexpect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 0, code, "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
}

// ptytestSignalEnv selects the step that TestIgnoredSignalsHelper runs in the
// child test process.
const ptytestSignalEnv = "PTYTEST_SIGNAL_HELPER"

// A command backgrounded from a non-interactive shell starts with INT ignored,
// and the program ptytest runs must still end of the SIGINT it is sent. The
// helper is started under sh with the trap set, which is the shape of the
// acceptance selftest run from such a shell.
func TestProgramDiesOfSigintWhenHarnessIgnoresIt(t *testing.T) {
	for _, step := range []string{"signal INT", "key Ctrl-C"} {
		t.Run(step, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", "-c", `trap "" INT QUIT; exec "$0" -test.run='^TestIgnoredSignalsHelper$'`, os.Args[0])
			cmd.Env = append(os.Environ(), ptytestSignalEnv+"="+step)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "helper output:\n%s", out)
		})
	}
}

// TestIgnoredSignalsHelper runs only in the child process started above.
func TestIgnoredSignalsHelper(t *testing.T) {
	step := os.Getenv(ptytestSignalEnv)
	if step == "" {
		t.Skip("run by TestProgramDiesOfSigintWhenHarnessIgnoresIt")
	}
	tape := "wait \"ready\"\n" + step + "\nexpect-signal INT --timeout 5s\n"
	var stdout, stderr bytes.Buffer
	code := run([]string{"--", "sh", "-c", "echo ready; exec cat"}, strings.NewReader(tape), &stdout, &stderr)
	require.Equal(t, 0, code, "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
}

// A run that passes although the terminal stayed open after the exit still notes it
// on stderr, where a reader sees it without comparing a golden. The stdout report
// carries the same note, and a failing run already prints it on stderr.
func TestRunTruncationNoteReachesStderrOnPass(t *testing.T) {
	skipUnlessLinux(t)
	args := []string{"--timeout", "30s", "--", "sh", "-c", "trap '' HUP; sleep 30 & exit 0"}
	var stdout, stderr bytes.Buffer
	code := run(args, strings.NewReader("expect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 0, code, "stdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	assert.Equal(t, "exit code: 0\nnote: output truncated: the terminal stayed open after the process exited\n", stdout.String())
	assert.Equal(t, "ptytest: note: output truncated: the terminal stayed open after the process exited\n", stderr.String())
}

// --svg writes one file per snapshot into the current directory, named after the
// snapshot. An unnamed snapshot takes its number, so the files are complete even
// when the run fails after them.
func TestSVGFlagWritesOneFilePerSnapshot(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	tape := "wait \"ready\"\nsnapshot first\nsnapshot\neof\nexpect-exit 0\n"
	var stdout, stderr bytes.Buffer
	code := run([]string{"--svg", "--", "sh", "-c", "echo ready; exec cat"}, strings.NewReader(tape), &stdout, &stderr)
	require.Equal(t, 0, code, stderr.String())
	for _, name := range []string{"out.first.svg", "out.01.svg"} {
		doc, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err, name)
		assert.True(t, strings.HasPrefix(string(doc), "<svg "), name)
		assert.Contains(t, string(doc), "ready", name)
	}
}

// A failing run still writes the images of the snapshots it reached.
func TestSVGFlagKeepsImagesOfReachedSnapshotsOnFailure(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	tape := "wait \"ready\"\nsnapshot reached\nwait \"never shown\" --timeout 1s\n"
	var stdout, stderr bytes.Buffer
	code := run([]string{"--svg", "--", "sh", "-c", "echo ready; exec cat"}, strings.NewReader(tape), &stdout, &stderr)
	require.Equal(t, 1, code)
	_, err := os.Stat(filepath.Join(dir, "out.reached.svg"))
	require.NoError(t, err)
}

// The replay goes to the harness's directory, named replay.svg for the first run and
// N.replay.svg after it, and its path is a TESTLOG line, which the harness logs.
func TestReplayWrittenToReplayDirAndNamedPerRun(t *testing.T) {
	replayDir := filepath.Join(t.TempDir(), "ptytest")
	t.Setenv(replayDirEnv, replayDir)
	for range 2 {
		var stdout, stderr bytes.Buffer
		code := run([]string{"--", "sh", "-c", "echo ready; exec cat"}, strings.NewReader("wait \"ready\"\neof\nexpect-exit 0\n"), &stdout, &stderr)
		require.Equal(t, 0, code, stderr.String())
	}
	for _, name := range []string{"replay.svg", "2.replay.svg"} {
		doc, err := os.ReadFile(filepath.Join(replayDir, name))
		require.NoError(t, err, name)
		assert.NoError(t, xmlValid(doc), name)
		assert.Contains(t, string(doc), `<animate attributeName="opacity"`)
	}
}

// A replay that cannot be written is a note, and the run keeps its own result.
func TestReplayWriteFailureIsANoteNotAFailure(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, nil, 0o644))
	t.Setenv(replayDirEnv, filepath.Join(blocker, "ptytest"))
	var stdout, stderr bytes.Buffer
	code := run([]string{"--", "sh", "-c", "echo ready; exec cat"}, strings.NewReader("wait \"ready\"\neof\nexpect-exit 0\n"), &stdout, &stderr)
	assert.Equal(t, 0, code)
	assert.Contains(t, stderr.String(), "TESTLOG: ptytest: replay not written:")
	assert.NotContains(t, stdout.String(), "replay")
}

// The replay holds the whole run. The program prints while the tape sleeps, and no
// step judges that output, so only a recorder that runs beside the tape keeps it.
func TestReplayRecordsOutputBetweenTapeSteps(t *testing.T) {
	replayDir := filepath.Join(t.TempDir(), "ptytest")
	t.Setenv(replayDirEnv, replayDir)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--", "sh", "-c", "sleep 0.2; echo late"}, strings.NewReader("sleep 1s\nexpect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 0, code, stderr.String())
	doc, err := os.ReadFile(filepath.Join(replayDir, "replay.svg"))
	require.NoError(t, err)
	assert.Contains(t, string(doc), "<tspan>late</tspan>")
}

// A run wider than the golden canvas still gets its replay, since only snapshots are
// compared at that width.
func TestReplayWrittenForScreenWiderThanGoldenCanvas(t *testing.T) {
	replayDir := filepath.Join(t.TempDir(), "ptytest")
	t.Setenv(replayDirEnv, replayDir)
	var stdout, stderr bytes.Buffer
	code := run([]string{"--size", "200x5", "--", "sh", "-c", "echo wide"}, strings.NewReader("wait \"wide\"\nexpect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 0, code, stderr.String())
	assert.NotContains(t, stderr.String(), "replay not written")
	_, err := os.Stat(filepath.Join(replayDir, "replay.svg"))
	require.NoError(t, err)
}

// Two ptytest runs in one test directory cannot both write out.NAME.svg: the second
// would replace the image the golden compares, so it fails instead.
func TestSVGFlagRefusesImageNameWrittenByEarlierRun(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	tape := "wait \"ready\"\nsnapshot shared\nexpect-exit 0\n"
	var stdout, stderr bytes.Buffer
	code := run([]string{"--svg", "--", "sh", "-c", "echo ready"}, strings.NewReader(tape), &stdout, &stderr)
	require.Equal(t, 0, code, stderr.String())
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--svg", "--", "sh", "-c", "echo ready"}, strings.NewReader(tape), &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "out.shared.svg already exists")
}

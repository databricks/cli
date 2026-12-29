package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSize(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantCols int
		wantRows int
		wantErr  bool
	}{
		{
			name:     "default size",
			in:       "120x40",
			wantCols: 120,
			wantRows: 40,
		},
		{
			name:    "missing separator",
			in:      "120",
			wantErr: true,
		},
		{
			name:    "extra field",
			in:      "120x40x1",
			wantErr: true,
		},
		{
			name:    "zero columns",
			in:      "0x40",
			wantErr: true,
		},
		{
			name:    "not a number",
			in:      "wide x40",
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cols, rows, err := parseSize(tc.in)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantCols, cols)
			assert.Equal(t, tc.wantRows, rows)
		})
	}
}

// The program inherits the environment, then the terminal's TERM, COLUMNS and
// LINES, then the --env values. Go's exec keeps the last value of a name, so the
// terminal's replace the shell's and an --env TERM replaces --term.
func TestChildEnvironmentOrder(t *testing.T) {
	got := childEnvironment([]string{"HOME=/home/u", "TERM=linux", "COLUMNS=80"}, "xterm-256color", 120, 40, []string{"TERM=dumb"})
	assert.Equal(t, []string{"HOME=/home/u", "TERM=linux", "COLUMNS=80", "TERM=xterm-256color", "COLUMNS=120", "LINES=40", "TERM=dumb"}, got)
}

// A bad PTYTEST_SIZE names the variable, since no flag was given.
func TestRunErrorNamesSizeEnv(t *testing.T) {
	t.Setenv(sizeEnv, "wide")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--", "sh"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), sizeEnv+` "wide": want COLSxROWS`)
}

func TestRunErrorExitsWithoutCommand(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "no command", args: nil, want: "no command: put it after --"},
		{name: "only flags", args: []string{"--size", "80x24"}, want: "no command: put it after --"},
		{name: "bad env", args: []string{"--env", "NOEQUALS", "--", "sh"}, want: `--env "NOEQUALS": want K=V`},
		{name: "bad size", args: []string{"--size", "wide", "--", "sh"}, want: `--size "wide": want COLSxROWS`},
		{name: "unknown flag", args: []string{"--bogus", "--", "sh"}, want: "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tc.args, strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, 1, code)
			assert.Contains(t, stderr.String(), tc.want)
			assert.Empty(t, stdout.String())
		})
	}
}

func TestRunMissingTapeFileFails(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-tape")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--tape", missing, "--", "sh", "-c", "exit 0"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "no-such-tape")
}

// --background takes only the two modes the goldens are written for, so a typo fails before the program starts.
func TestRunRejectsUnknownBackground(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--background", "blue", "--", "sh", "-c", "exit 0"}, strings.NewReader("expect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), `--background "blue": want dark or light`)
	assert.Empty(t, stdout.String(), "the program must not start")
}

// A zero or negative bound would end the run or the settle at once, so the driver
// refuses it before the program starts.
func TestRunRejectsNonPositiveSettle(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--settle", "-1s", "--", "sh", "-c", "exit 0"}, strings.NewReader("expect-exit 0\n"), &stdout, &stderr)
	require.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "--settle -1s must be positive")
}

// The replay's title is the test's directory below the harness's replay root, even
// when the test's own path holds "ptytest".
func TestReplayTitleIsTestDirectory(t *testing.T) {
	assert.Equal(t, "cmd/selftest/tui/spinner", replayTitle(filepath.FromSlash("/src/cli/acceptance/build/ptytest/cmd/selftest/tui/spinner")))
	assert.Equal(t, "selftest/ptytest", replayTitle(filepath.FromSlash("/src/cli/acceptance/build/ptytest/selftest/ptytest")))
	assert.Equal(t, "replays", replayTitle(filepath.FromSlash("/tmp/replays")))
}

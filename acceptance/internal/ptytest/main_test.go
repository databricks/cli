package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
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

// The child sees the shell's variables that the pin does not remove, then the --env
// values. Go's exec keeps the last value of a repeated name, so an --env value
// replaces the pinned one, as the --term flag is replaced by --env TERM.
func TestCanonicalEnvPinsColorCIAndTerm(t *testing.T) {
	environ := []string{
		"HOME=/home/u", "PATH=/bin", "TZ=UTC", "LANG=C.UTF-8",
		"TERM=linux",
		"NO_COLOR=1", "CLICOLOR=0", "CLICOLOR_FORCE=1", "COLORTERM=truecolor", "COLORFGBG=0;15", "TERM_PROGRAM=vscode", "WT_SESSION=1",
		"CI=true", "GITHUB_ACTIONS=true", "BUILD_ID=7", "CODEBUILD_BUILD_ARN=arn",
		"COLUMNS=80", "LINES=24", "CLAUDECODE=1",
	}
	assert.Equal(t, []string{"HOME=/home/u", "PATH=/bin", "TZ=UTC", "LANG=C.UTF-8"}, canonicalEnv(environ))
}

func TestChildEnvironmentAppliesEnvLast(t *testing.T) {
	environ := []string{"TERM=linux", "NO_COLOR=1", "HOME=/home/u"}

	got := childEnvironment(environ, []string{"NO_COLOR=0", "TERM=dumb"})
	assert.Equal(t, []string{"HOME=/home/u", "NO_COLOR=0", "TERM=dumb"}, got)
}

// The replay directory is the harness's instruction to ptytest, not to the program.
func TestCanonicalEnvDropsReplayDir(t *testing.T) {
	assert.Equal(t, []string{"HOME=/home/u"}, canonicalEnv([]string{replayDirEnv + "=/tmp/replay", "HOME=/home/u"}))
}

// PTYTEST_SIZE is the harness's default for ptytest, not the program's.
func TestCanonicalEnvDropsSize(t *testing.T) {
	assert.Equal(t, []string{"HOME=/home/u"}, canonicalEnv([]string{sizeEnv + "=60x20", "HOME=/home/u"}))
}

// A bad PTYTEST_SIZE names the variable, since no flag was given.
func TestRunErrorNamesSizeEnv(t *testing.T) {
	t.Setenv(sizeEnv, "wide")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--", "sh"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), sizeEnv+` "wide": want COLSxROWS`)
}

// The binary pins what termenv reads for color. FORCE_COLOR is not one of them:
// termenv never reads it, and the harness removes it from its own environment.
func TestCanonicalEnvKeepsForceColor(t *testing.T) {
	assert.Equal(t, []string{"FORCE_COLOR=1"}, canonicalEnv([]string{"FORCE_COLOR=1"}))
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

// The harness script unsets the CI variables for the runs that do not use a
// terminal, and pinnedEnvVars removes them from the children ptytest starts. The
// two lists must match, or a golden can pass on one path and fail on the other.
// The color and terminal variables are pinned for ptytest only, so they are not
// in the script.
func TestPinnedCIVarsMatchHarnessScript(t *testing.T) {
	colorAndTerminal := []string{"TERM", "COLORTERM", "COLORFGBG", "NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "TERM_PROGRAM", "WT_SESSION", "GOOGLE_CLOUD_SHELL", "ConEmuANSI", "ANSICON", "ANSICON_VER"}

	script, err := os.ReadFile(filepath.Join("..", "..", "cmd", "aitools", "auto-install", "script.prepare"))
	require.NoError(t, err)
	var fromScript []string
	found := false
	for line := range strings.SplitSeq(string(script), "\n") {
		words := strings.Fields(line)
		if len(words) < 2 || words[0] != "unset" || words[1] != "CI" {
			continue
		}
		found = true
		for _, name := range words[1:] {
			if name != "DATABRICKS_AITOOLS_AUTO_INSTALL" {
				fromScript = append(fromScript, name)
			}
		}
	}
	require.True(t, found, "script.prepare has no unset line for the CI variables")

	var pinnedCI []string
	for name := range pinnedEnvVars {
		if !slices.Contains(colorAndTerminal, name) {
			pinnedCI = append(pinnedCI, name)
		}
	}
	slices.Sort(pinnedCI)
	slices.Sort(fromScript)
	assert.Equal(t, pinnedCI, fromScript)
}

// The replay's title is the test's directory below the harness's replay root, even
// when the test's own path holds "ptytest".
func TestReplayTitleIsTestDirectory(t *testing.T) {
	assert.Equal(t, "cmd/selftest/tui/spinner", replayTitle(filepath.FromSlash("/src/cli/acceptance/build/ptytest/cmd/selftest/tui/spinner")))
	assert.Equal(t, "selftest/ptytest", replayTitle(filepath.FromSlash("/src/cli/acceptance/build/ptytest/selftest/ptytest")))
	assert.Equal(t, "replays", replayTitle(filepath.FromSlash("/tmp/replays")))
}

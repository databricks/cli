// Command ptytest runs a program on a pseudo-terminal and drives it with a tape:
// it types, waits for what the screen shows, takes snapshots, and checks how the
// program exits. Acceptance tests use it for prompts and pickers, whose output
// depends on what is on screen, which a plain stdout capture cannot show.
//
// The screen shows the program's output as the program drew it. Replacements are
// not applied here: the acceptance harness replaces the text of output.txt after
// the run, so a value in a golden is replaced the same way for every test. A
// wait matches the raw value for that reason.
//
// The tape grammar is documented in libs/termemu/tape/doc.go. It is read from
// --tape, or from stdin, so a test can give it as a heredoc:
//
//	ptytest -- $CLI auth login <<'TAPE'
//	wait "profile name"
//	key Enter
//	expect-exit 0
//	TAPE
//
// Each child runs in one canonical environment: the agent variables and COLUMNS
// and LINES are scrubbed, and the color, CI and TERM variables are removed, so
// the program sees the --term terminal, 256 colors by default, whatever the
// shell exports. A test sets a variable with --env, which is applied last, so
// --env NO_COLOR=1 sets color off. --env TERM=... replaces --term.
//
// The report goes to stdout: one block per snapshot and the exit status. On a
// failure, a block with the error, the screen and the raw output tail goes to
// stderr. The exit code is 0 when the tape completes and 1 otherwise. A run that
// passes prints its notes on stderr too, such as the note that output was cut off
// after the exit, since a passing run has no block.
//
// --svg writes each snapshot as out.NAME.svg in the current directory, one screen
// per file. When the harness sets replayDirEnv, the whole run is also written as
// an animated replay there, and its path is printed on stderr as a TESTLOG line,
// which the harness logs under -v instead of recording it in output.txt.
//
// Platforms without a PTY implementation fail at start, so tests that use it
// set GOOS.windows = false in their test.toml.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"image/color"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/databricks/cli/libs/termemu/ptyterm"
	"github.com/databricks/cli/libs/termemu/svg"
	"github.com/databricks/cli/libs/termemu/tape"
)

// replayDirEnv names the directory the harness gives a test for its replay. The
// harness sets it in runTest (acceptance/acceptance_test.go) and clears the
// directory first, so the replays in it are this run's.
const replayDirEnv = "ACC_REPLAY_DIR"

// sizeEnv gives the size when --size is not set, so a test directory can set one
// size for all its tapes with an Env entry in test.toml.
const sizeEnv = "PTYTEST_SIZE"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// envFlags collects the repeated --env K=V flags.
type envFlags []string

func (e *envFlags) String() string {
	return strings.Join(*e, " ")
}

func (e *envFlags) Set(v string) error {
	if !strings.Contains(v, "=") {
		return fmt.Errorf("--env %q: want K=V", v)
	}
	*e = append(*e, v)
	return nil
}

// createRaw creates the --raw file. A test replaces it to make its close fail,
// which no device path does on every Unix platform.
var createRaw = defaultCreateRaw

func defaultCreateRaw(name string) (io.WriteCloser, error) {
	return os.Create(name)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ptytest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	size := fs.String("size", "", "terminal size as COLSxROWS (default: $"+sizeEnv+", else ptyterm's, 120x40)")
	termType := fs.String("term", "xterm-256color", "TERM for the program")
	background := fs.String("background", "dark", "background the screen reports to OSC 10 and 11 queries, as the SVG images draw it: dark (light gray on near-black) or light (black on white)")
	timeout := fs.Duration("timeout", 60*time.Second, "bound on the whole run")
	waitTimeout := fs.Duration("wait-timeout", 10*time.Second, "bound on each wait, and on waiting for the exit")
	settle := fs.Duration("settle", 300*time.Millisecond, "how long the screen must stay unchanged for a snapshot")
	stdoutFile := fs.String("stdout", "", "write the program's stdout to FILE instead of the terminal")
	rawFile := fs.String("raw", "", "write every byte the program prints to FILE")
	tapeFile := fs.String("tape", "", "read the tape from FILE instead of stdin")
	svgOut := fs.Bool("svg", false, "write each snapshot as out.NAME.svg in the current directory, one screen per file")
	var extraEnv envFlags
	fs.Var(&extraEnv, "env", "K=V added to the program's environment, repeatable")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	// Without --size or sizeEnv the size is ptyterm's default, so there is one default to change.
	sizeSource, sizeValue := "--size", *size
	if sizeValue == "" {
		sizeSource, sizeValue = sizeEnv, env.Get(context.Background(), sizeEnv)
	}
	var cols, rows int
	if sizeValue != "" {
		var err error
		cols, rows, err = parseSize(sizeValue)
		if err != nil {
			return fail(stderr, fmt.Errorf("%s %w", sizeSource, err))
		}
	}
	// A zero or negative bound would end the run or the settle at once, and fail or
	// pass on that rather than on the screen.
	for name, d := range map[string]time.Duration{"--timeout": *timeout, "--wait-timeout": *waitTimeout, "--settle": *settle} {
		if d <= 0 {
			return fail(stderr, fmt.Errorf("%s %v must be positive", name, d))
		}
	}
	fg, bg, err := backgroundColors(*background)
	if err != nil {
		return fail(stderr, err)
	}
	theme := backgroundTheme(*background)
	argv := fs.Args()
	if len(argv) == 0 {
		return fail(stderr, errors.New("no command: put it after --, as in ptytest -- CMD ARGS"))
	}

	sinks := []tape.Sink{tape.NewTextSink(stdout, stderr)}
	notes := &noteSink{}
	sinks = append(sinks, notes)
	if *svgOut {
		sinks = append(sinks, newSVGSink(".", theme))
	}
	replayDir := env.Get(context.Background(), replayDirEnv)
	// The files the run writes. The normal path closes them through closeOutputs to
	// see their errors, since a file system can report a failed write only when it
	// is closed. The deferred call covers the early returns, and closeOutputs closes
	// each file once, whichever calls it first.
	var outputs []io.Closer
	closeOutputs := sync.OnceValue(func() error {
		var err error
		for _, f := range outputs {
			err = errors.Join(err, f.Close())
		}
		return err
	})
	defer func() { _ = closeOutputs() }()
	in := stdin
	if *tapeFile != "" {
		f, err := os.Open(*tapeFile)
		if err != nil {
			return fail(stderr, err)
		}
		defer f.Close()
		in = f
	}
	// Parse before starting the program, so a bad tape fails without side effects.
	t, err := tape.Parse(in)
	if err != nil {
		return fail(stderr, err)
	}

	var progOut *os.File
	var rawOut io.Writer
	if *stdoutFile != "" {
		f, err := os.Create(*stdoutFile)
		if err != nil {
			return fail(stderr, err)
		}
		outputs = append(outputs, f)
		progOut = f
	}
	if *rawFile != "" {
		f, err := createRaw(*rawFile)
		if err != nil {
			return fail(stderr, err)
		}
		outputs = append(outputs, f)
		rawOut = f
	}

	childEnv := childEnvironment(os.Environ(), extraEnv)

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	sess, err := ptyterm.Start(ctx, argv, ptyterm.Options{
		Cols:       cols,
		Rows:       rows,
		Term:       *termType,
		Env:        childEnv,
		Stdout:     progOut,
		RawLog:     rawOut,
		Foreground: fg,
		Background: bg,
	})
	if err != nil {
		return fail(stderr, err)
	}
	defer sess.Close()

	// The recording runs beside the tape, so the replay holds the whole run, including
	// output that arrives while the tape sleeps or waits for the exit.
	var rec *driver.Recorder
	if replayDir != "" {
		rec = driver.Record(ctx, sess)
		sinks = append(sinks, markSink{rec})
	}

	r := &tape.Runner{
		Term: sess,
		Sink: tape.MultiSink(sinks...),
		Opts: driver.Options{
			WaitTimeout:  *waitTimeout,
			SettleWindow: *settle,
			ExitTimeout:  *waitTimeout,
			RawTail:      sess.RawTail,
			Recorder:     rec,
		},
	}
	runErr := r.Run(ctx, t)
	// The pump writes the stdout and raw files, so the session is closed before
	// they are. Its own close error is not a failure of the output, as before.
	_ = sess.Close()
	// The recording is stopped after the close, since the close is what ends the output
	// of a program that was still running.
	var recording *driver.Recording
	if rec != nil {
		recording = rec.Stop()
	}
	// A file that does not close may be incomplete, so the run fails even when the
	// tape passed. Its error has its own label, since it is not a report error.
	closeErr := closeOutputs()
	if closeErr != nil {
		fmt.Fprintf(stderr, "ptytest: closing output file: %v\n", closeErr)
	}
	if recording != nil {
		writeReplay(replayDir, recording, theme, failureOf(runErr), stderr)
	}
	if runErr != nil {
		// A *tape.LineError is already in the failure block on stderr. Any other
		// error is a Sink failure, such as a report that could not be written,
		// which nothing else prints.
		lineErr, isLine := errors.AsType[*tape.LineError](runErr)
		if !isLine || error(lineErr) != runErr { //nolint:errorlint // identity, not a chain match: errors.Is would also match a wrapped LineError
			fmt.Fprintf(stderr, "ptytest: writing report: %v\n", runErr)
		}
		return 1
	}
	if closeErr != nil {
		return 1
	}
	// A passing run has no failure block, so its notes go to stderr here.
	for _, note := range notes.texts {
		fmt.Fprintf(stderr, "ptytest: note: %s\n", note)
	}
	return 0
}

// noteSink keeps the notes of a run, so the binary can print them on stderr when
// the run passes. The other calls have nothing to record here.
type noteSink struct {
	texts []string
}

func (n *noteSink) Snapshot(tape.Frame) error                            { return nil }
func (n *noteSink) Exit(termemu.ExitStatus) error                        { return nil }
func (n *noteSink) Failure(error, *termemu.Snapshot, []byte, bool) error { return nil }
func (n *noteSink) Note(text string) error {
	n.texts = append(n.texts, text)
	return nil
}

// canonicalEnv returns environ with the agent scrub of ptyterm.ScrubEnv, and
// without the variables that decide whether a program colors its output or
// thinks it runs in CI. Goldens record one state of those variables, so the
// binary pins it and a test varies it with --env. A shell that exports
// COLORTERM or CI would otherwise change colors or prompts on one machine
// and not another.
func canonicalEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range ptyterm.ScrubEnv(environ) {
		key, _, _ := strings.Cut(kv, "=")
		// The replay directory and the size are instructions to this binary, not to
		// the program; a ptytest the program runs would write into this run's replay,
		// or start at this run's size.
		if !pinnedEnvVars[key] && key != replayDirEnv && key != sizeEnv {
			out = append(out, kv)
		}
	}
	return out
}

// childEnvironment returns the environment of the program. The --env values come
// after the canonical environment, so a test can set back a value the binary
// removes, and the last value of a name is the one the program sees.
func childEnvironment(environ, extra []string) []string {
	return append(canonicalEnv(environ), extra...)
}

// pinnedEnvVars are removed from every child. NO_COLOR, CLICOLOR and
// CLICOLOR_FORCE, COLORTERM, COLORFGBG and TERM_PROGRAM are read by termenv
// (github.com/muesli/termenv, output.go and termenv_unix.go), which cmdio's
// capabilities use to pick the color profile. FORCE_COLOR is not: termenv does
// not read it, and the harness removes it from its own environment. CI turns color off in cmdio and is also read by
// termenv. The CI/CD providers are the variables that the Databricks SDK's
// useragent/cicd.go checks, and libs/aitools/agents/hint.go reads that answer
// too. WT_SESSION is set by Windows Terminal and read by bubbletea and by
// selftest tui profile, so without the pin a golden would depend on the
// developer's terminal. TERM is removed so that the --term value, not the shell's, reaches the
// child; an --env TERM is added after this and wins.
var pinnedEnvVars = map[string]bool{
	"TERM":                   true,
	"COLORTERM":              true,
	"COLORFGBG":              true,
	"NO_COLOR":               true,
	"CLICOLOR":               true,
	"CLICOLOR_FORCE":         true,
	"TERM_PROGRAM":           true,
	"WT_SESSION":             true,
	"GOOGLE_CLOUD_SHELL":     true,
	"ConEmuANSI":             true,
	"ANSICON":                true,
	"ANSICON_VER":            true,
	"CI":                     true,
	"GITHUB_ACTIONS":         true,
	"GITLAB_CI":              true,
	"JENKINS_URL":            true,
	"TF_BUILD":               true,
	"CIRCLECI":               true,
	"TRAVIS":                 true,
	"BITBUCKET_BUILD_NUMBER": true,
	"PROJECT_ID":             true,
	"BUILD_ID":               true,
	"PROJECT_NUMBER":         true,
	"LOCATION":               true,
	"CODEBUILD_BUILD_ARN":    true,
	"TFC_RUN_ID":             true,
}

// backgroundColors returns the colors the screen reports for --background: the
// ones the image draws, so a program that paints the reported background matches
// the page. A program that asks for the background then takes the mode's
// brightness, so a test can cover light mode without a terminal of its own.
func backgroundColors(mode string) (fg, bg color.Color, err error) {
	switch mode {
	case "dark", "light":
		fg, bg = backgroundTheme(mode).Colors()
		return fg, bg, nil
	}
	return nil, nil, fmt.Errorf("--background %q: want dark or light", mode)
}

// parseSize parses COLSxROWS, such as 120x40.
func parseSize(s string) (int, int, error) {
	c, r, ok := strings.Cut(s, "x")
	cols, cerr := strconv.Atoi(c)
	rows, rerr := strconv.Atoi(r)
	if !ok || cerr != nil || rerr != nil || cols <= 0 || rows <= 0 {
		return 0, 0, fmt.Errorf("%q: want COLSxROWS, such as 120x40", s)
	}
	return cols, rows, nil
}

func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "ptytest: %v\n", err)
	return 1
}

// failureOf returns the message of the failure a run ended with, or "" when the run
// did not fail in a tape command. A Sink failure is not a failure of the program, so
// the replay does not show it.
func failureOf(runErr error) string {
	if lineErr, ok := errors.AsType[*tape.LineError](runErr); ok {
		return lineErr.Error()
	}
	return ""
}

// writeReplay writes the replay of a run into dir. It never fails the run: a replay
// is for a person to watch, so a failure to write it is a note on stderr, marked as
// a TESTLOG line so the harness logs it instead of recording it in output.txt.
func writeReplay(dir string, rec *driver.Recording, theme svg.Theme, failure string, stderr io.Writer) {
	doc, err := svg.Replay(rec, svg.ReplayOptions{Theme: theme, Title: replayTitle(dir), Failure: failure})
	if err != nil {
		fmt.Fprintf(stderr, "TESTLOG: ptytest: replay not written: %v\n", err)
		return
	}
	path, err := createReplay(dir, doc)
	if err != nil {
		fmt.Fprintf(stderr, "TESTLOG: ptytest: replay not written: %v\n", err)
		return
	}
	fmt.Fprintf(stderr, "TESTLOG: ptytest replay: %s\n", filepath.ToSlash(path))
}

// replayRoot is the part of a replay directory that the harness puts before the test's
// directory: acceptance/build/ptytest/<test dir> (runTest in acceptance_test.go).
const replayRoot = "/build/ptytest/"

// replayTitle names the test in the replay's title bar: its directory below the
// harness's replay root, or the last element of dir when dir is not below it.
func replayTitle(dir string) string {
	if _, test, ok := strings.Cut(filepath.ToSlash(dir), replayRoot); ok && test != "" {
		return test
	}
	return filepath.Base(dir)
}

// createReplay writes doc to a new file in dir: replay.svg for the first ptytest run
// of a test, and N.replay.svg for the Nth. The harness clears the replays before the
// test, so the names do not collide with an earlier run, and a name that exists is
// skipped rather than overwritten, so two runs in one directory keep both. The file
// is 0600, since it holds the program's output unsanitized.
func createReplay(dir, doc string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		name := "replay.svg"
		if n > 1 {
			name = strconv.Itoa(n) + ".replay.svg"
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(doc)
		return path, errors.Join(err, f.Close())
	}
}

// backgroundTheme returns the theme --background draws the image in. The mode has
// been checked by backgroundColors.
func backgroundTheme(mode string) svg.Theme {
	if mode == "light" {
		return svg.ThemeLight
	}
	return svg.ThemeDark
}

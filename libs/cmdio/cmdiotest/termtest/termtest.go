// Package termtest drives cmdio's interactive prompts as a black box: it
// wires a [cmdio.NewTestIOWith] up to an OS pipe for input and
// in-memory buffers for output, calls the public entry points
// ([cmdio.RunPrompt], [cmdio.Secret], [cmdio.SelectOrdered], …) in a
// goroutine, and exposes the rendered screen via a termemu.Screen.
//
// Tests neither construct the underlying tea.Model nor reach into cmdio's
// internals — they hand opts in and read (value, err) out, the same way a
// real command does.
//
// Typical usage:
//
//	tm := termtest.NewPrompt(t, cmdio.PromptOptions{Label: "Workspace name"})
//	tm.WaitFor("Workspace name")
//	tm.Golden("01-empty")
//	tm.Type("hello")
//	tm.Golden("02-after-typing")
//	tm.Type(termtest.KeyEnter)
//	value, err := tm.Result()
//
// # Golden files
//
// Golden(step) compares the rendered screen against
// testdata/<TestName>/<step>.golden. The screen comes from termemu, which
// shows what the user would see, not the raw escape-sequence stream, so the
// goldens are stable across changes to escape sequences as long as the
// visible UI matches. The styled, modes and queries goldens record those
// sequences on purpose. To create or refresh goldens, pass -update to `go test`
// (the flag is registered by [testdiff.OverwriteMode]).
package termtest

import (
	"bytes"
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/testdiff"
	"github.com/stretchr/testify/require"
)

// Key constants are termemu's, so the cmdio harness and the ptytest tapes name
// the same bytes. Bubbletea's input parser converts them into the same KeyMsg
// values a real keypress would produce. Pass them straight to (*Term).Type — the
// bytes go down the same pipe as ordinary typed text.
const (
	KeyEnter     = termemu.KeyEnter
	KeyTab       = termemu.KeyTab
	KeyBackspace = termemu.KeyBackspace
	KeyEsc       = termemu.KeyEsc
	KeyCtrlC     = termemu.KeyCtrlC
	KeyCtrlD     = termemu.KeyCtrlD
	KeyUp        = termemu.KeyUp
	KeyDown      = termemu.KeyDown
	KeyRight     = termemu.KeyRight
	KeyLeft      = termemu.KeyLeft
	KeyHome      = termemu.KeyHome
	KeyEnd       = termemu.KeyEnd
	KeyDelete    = termemu.KeyDelete
	KeyCtrlA     = termemu.KeyCtrlA
	KeyCtrlB     = termemu.KeyCtrlB
	KeyCtrlE     = termemu.KeyCtrlE
	KeyCtrlF     = termemu.KeyCtrlF
	KeyCtrlH     = termemu.KeyCtrlH
	KeyCtrlJ     = termemu.KeyCtrlJ
	KeyCtrlN     = termemu.KeyCtrlN
	KeyCtrlP     = termemu.KeyCtrlP
	KeyCtrlU     = termemu.KeyCtrlU
	KeyCtrlW     = termemu.KeyCtrlW

	// Modified keys in the encodings terminals send for them. Legacy terminals
	// prefix Alt combinations with Esc; terminals with the kitty keyboard protocol or
	// xterm's modifyOtherKeys enabled send CSI forms.
	KeyAltEnter                 = termemu.KeyAltEnter
	KeyAltLeft                  = termemu.KeyAltLeft
	KeyAltF                     = termemu.KeyAltF
	KeyShiftEnterKitty          = termemu.KeyShiftEnterKitty
	KeyShiftEnterModifyOtherKey = termemu.KeyShiftEnterModifyOtherKey
	KeyEscKitty                 = termemu.KeyEscKitty
)

// Paste wraps text in bracketed-paste markers, the way a terminal delivers a
// paste when the program has enabled bracketed paste mode.
func Paste(text string) string {
	return "\x1b[200~" + text + "\x1b[201~"
}

const (
	// defaultTimeout bounds how long any single wait (Golden,
	// WaitFor, Close, Result) blocks before declaring failure. Generous
	// so heavy CI load doesn't fail tests that would otherwise pass — if
	// the test is going to fail it fails anyway, just a bit slower.
	defaultTimeout = 5 * time.Second
	pollInterval   = 5 * time.Millisecond

	// updateSettleWait is the fixed delay Golden() waits in update mode
	// before snapshotting. Update mode is interactive (the author has
	// passed -update to regenerate goldens), so a small fixed sleep is
	// enough — if the result looks mid-frame the author re-runs.
	updateSettleWait = 200 * time.Millisecond

	// settleQuiet is how long [Term.Settle] waits for output to stop. A
	// keystroke's redraw lands well within it.
	settleQuiet = 50 * time.Millisecond
)

// resultMsg carries the (value, err) the goroutine running the cmdio entry
// point produced. T is string for RunPrompt / Secret / SelectOrdered and int
// for RunSelect.
type resultMsg[T any] struct {
	value T
	err   error
}

// Term wraps a goroutine running a cmdio prompt/select call. Stdin is an
// OS-level pipe we write to (bubbletea's cancelreader only knows how to
// unblock os.File-backed inputs cleanly on Quit; io.Pipe would leak the
// input goroutine); cmdio's stderr (where the TUI renders) is a
// synchronized buffer we drain into the termemu.Screen on demand.
type Term[T any] struct {
	t    *testing.T
	opts Options

	inW *os.File
	inR *os.File

	done chan resultMsg[T]
	// returned closes when the cmdio call returns; finished closes once the
	// leftover capture and input cleanup are done too.
	returned chan struct{}
	finished chan struct{}

	mu   sync.Mutex
	out  bytes.Buffer
	term *termemu.Screen
	obs  *observer
	// raw is the screen's raw log: every byte the program wrote, including
	// the ones written after Close.
	raw bytes.Buffer
	// screenOpts are the options every screen of this harness is built with, see
	// newScreen. replay is the screen read from the first replayAt bytes of raw,
	// see replayLocked.
	screenOpts []termemu.ScreenOption
	replay     *termemu.Snapshot
	replayAt   int
	// closed is set by Close. The live screen is then final, and the raw log
	// holds bytes it never took, so reads stop replaying the log.
	closed bool

	// Query responder state; see [Responder].
	answered  int
	replies   sync.WaitGroup
	replyMu   sync.Mutex
	lastReply chan struct{}
	inWMu     sync.Mutex

	// leftover holds the input bytes the program left unread on exit, when
	// [Options.CaptureLeftover] is set.
	leftover    []byte
	leftoverErr error
}

// Options adjusts [RunWith]. The zero value gives the same harness as [Run].
type Options struct {
	// Env sets environment variables in the command's context (see
	// libs/env). An empty value reads as unset to cmdio's color checks.
	Env map[string]string

	// ColorFromEnv derives cmdio's color capability from Env alone, the way
	// a real command does from its environment, instead of forcing it on.
	// The process environment is not inherited, so variables termenv also
	// reads (COLORFGBG, GOOGLE_CLOUD_SHELL, ...) on the machine running the
	// tests don't change the decision. A variable Env leaves out is unset.
	ColorFromEnv bool

	// StdoutNotTTY and StderrNotTTY make cmdio treat the stream as
	// redirected.
	StdoutNotTTY bool
	StderrNotTTY bool

	// CaptureStdout feeds cmdio's stdout into the screen as well, for
	// programs that render there through cmdio (the pager). Both streams then
	// share one screen, as on a real terminal. Streams gives a program that
	// takes its streams as arguments (tableview) the screen directly.
	CaptureStdout bool

	// HeaderTemplate and Template are the command's text templates;
	// [cmdio.RenderIterator] only pages when Template is set.
	HeaderTemplate string
	Template       string

	// Responder, when non-nil, answers terminal queries the program writes.
	Responder *Responder

	// CaptureLeftover reads the input bytes still unread after the program
	// returns; see [Term.Leftover]. Unsupported on Windows.
	CaptureLeftover bool

	// MapNewline makes the screen treat LF as CR LF, the way a terminal in
	// cooked mode shows plain lines written to it (cmdio.LogString output).
	// Off Windows the harness already does, so it only has an effect on
	// Windows.
	MapNewline bool

	// StdinTTY makes stdin look like a terminal to cmdio, so the paths that
	// need one run, such as NewTeaProgram's wait for the terminal's replies
	// before quitting. Input still comes from the pipe.
	StdinTTY bool

	// ScreenRows, when positive, replaces the screen's height of
	// [cmdio.TestTerminalHeight] rows. LF on the last row scrolls the top
	// line off the screen, so programs that print more lines than that (the
	// pager draining several pages) need a taller screen to keep every line.
	// The window size the program is told about is unchanged.
	ScreenRows int

	// Normalize, when non-nil, rewrites every screen snapshot (Snapshot and
	// SnapshotStyled, and the goldens made from them) before it is compared or
	// written, e.g. to blank out a spinner frame that changes over time. The
	// modes and queries logs are not rewritten.
	Normalize func(string) string
}

// Responder answers the terminal queries a program writes (see
// [Term.SnapshotQueries] for their names) by writing replies to its input,
// after Delay. A real terminal answers within milliseconds locally and much
// later over a slow link; a long Delay models the latter.
type Responder struct {
	Delay time.Duration

	// Replies overrides the reply for a query name. Queries without an
	// entry get [DefaultReply].
	Replies map[string]string
}

// DefaultReply returns the reply a typical xterm-compatible terminal sends
// for a query name, or "" for an unknown one: DECRQM modes are reported as
// "reset", the kitty keyboard flags as 0, the foreground as white, the
// background as black and the cursor position as the top-left corner.
func DefaultReply(query string) string {
	if mode, ok := strings.CutPrefix(query, "DECRQM ?"); ok {
		return "\x1b[?" + mode + ";2$y"
	}
	switch query {
	case "kitty-keyboard-flags":
		return "\x1b[?0u"
	// OSC 10 and OSC 11 are the foreground and background color queries.
	case "OSC 10":
		return "\x1b]10;rgb:ffff/ffff/ffff\x1b\\"
	case "OSC 11":
		return "\x1b]11;rgb:0000/0000/0000\x1b\\"
	case "CPR":
		return "\x1b[1;1R"
	case "DA1":
		return "\x1b[?62;22c"
	}
	return ""
}

type streamsKey struct{}

type streams struct {
	in  io.Reader
	out io.Writer
}

// Streams returns the input and output the harness wired into ctx, for
// programs that take their streams as arguments instead of reading them from
// cmdio (e.g. libs/tableview). Output goes to the screen.
func Streams(ctx context.Context) (io.Reader, io.Writer) {
	s := ctx.Value(streamsKey{}).(streams)
	return s.in, s.out
}

// NewPrompt runs [cmdio.RunPrompt] in a goroutine and returns a harness for
// it.
func NewPrompt(t *testing.T, opts cmdio.PromptOptions) *Term[string] {
	t.Helper()
	return Run(t, func(ctx context.Context) (string, error) {
		return cmdio.RunPrompt(ctx, opts)
	})
}

// NewSecret runs [cmdio.Secret] in a goroutine and returns a harness for it.
func NewSecret(t *testing.T, label string) *Term[string] {
	t.Helper()
	return Run(t, func(ctx context.Context) (string, error) {
		return cmdio.Secret(ctx, label)
	})
}

// NewSelect runs [cmdio.RunSelect] in a goroutine and returns a harness for
// it.
func NewSelect(t *testing.T, opts cmdio.SelectOptions) *Term[int] {
	t.Helper()
	return Run(t, func(ctx context.Context) (int, error) {
		return cmdio.RunSelect(ctx, opts)
	})
}

// NewSelectOrdered runs [cmdio.SelectOrdered] in a goroutine and returns a
// harness for it.
func NewSelectOrdered(t *testing.T, items []cmdio.Tuple, label string) *Term[string] {
	t.Helper()
	return Run(t, func(ctx context.Context) (string, error) {
		return cmdio.SelectOrdered(ctx, items, label)
	})
}

// Run drives an interactive command through the same terminal harness as the prompts.
func Run[T any](t *testing.T, fn func(ctx context.Context) (T, error)) *Term[T] {
	t.Helper()
	return RunWith(t, Options{}, fn)
}

// RunWith is [Run] with the adjustments in opts.
func RunWith[T any](t *testing.T, opts Options, fn func(ctx context.Context) (T, error)) *Term[T] {
	t.Helper()
	inR, inW, err := os.Pipe()
	require.NoError(t, err, "open input pipe")
	tt := &Term[T]{
		t:        t,
		opts:     opts,
		inW:      inW,
		inR:      inR,
		done:     make(chan resultMsg[T], 1),
		returned: make(chan struct{}),
		finished: make(chan struct{}),
		obs:      newObserver(),
	}
	// Off Windows the screen maps LF to CR LF, as bubbletea v2 assumes when its
	// input is a pipe: charm.land/bubbletea/v2 v2.1.1, tea.go, (*Program).Run,
	// sets mapNl := runtime.GOOS != "windows" && p.ttyInput == nil. The
	// ultraviolet renderer relies on the same mapping, so it moves to column 0
	// with a line feed, see github.com/charmbracelet/ultraviolet
	// terminal_renderer.go, relativeCursorMove, the tMapNewline branch. The
	// mapping is the screen's, so a program's CSI 20 l or ESC c does not undo it.
	if runtime.GOOS != "windows" || opts.MapNewline {
		tt.screenOpts = append(tt.screenOpts, termemu.WithLFMapping())
	}
	tt.term = tt.newScreen(termemu.WithRawLog(&tt.raw))
	ctx := t.Context()
	// Bubble Tea decides its terminal queries from these, and its environment
	// is the process's. Clear them so the goldens don't depend on the terminal
	// the tests run in; opts.Env can still set them.
	for _, k := range []string{"SSH_TTY", "WT_SESSION", "TERM_PROGRAM"} {
		ctx = env.Set(ctx, k, "") //nolint:fatcontext // one value per variable, set once before the run
	}
	for k, v := range opts.Env {
		ctx = env.Set(ctx, k, v) //nolint:fatcontext // one value per variable, set once before the run
	}
	screen := &syncWriter{mu: &tt.mu, buf: &tt.out}
	// The streams stand for terminals unless redirected, to cmdio's isTTY
	// as well as to the capability flags, so a renderer built for one of
	// them decides color the way it would for a real terminal.
	errW := terminalWriter(screen, !opts.StderrNotTTY)
	stdout := io.Discard
	if opts.CaptureStdout {
		stdout = terminalWriter(screen, !opts.StdoutNotTTY)
	}
	var in io.Reader = inR
	if opts.StdinTTY {
		in = cmdio.FakeTTYReader(inR)
	}
	cio := cmdio.NewTestIOWith(in, stdout, errW, cmdio.TestOptions{
		StdinTTY:       true,
		StdoutTTY:      !opts.StdoutNotTTY,
		StderrTTY:      !opts.StderrNotTTY,
		Environ:        colorEnviron(opts.Env, opts.ColorFromEnv),
		HeaderTemplate: opts.HeaderTemplate,
		Template:       opts.Template,
	})
	ctx = cmdio.InContext(ctx, cio)
	ctx = context.WithValue(ctx, streamsKey{}, streams{in: inR, out: errW})
	if opts.Responder != nil {
		go tt.respondLoop()
	}
	go func() {
		v, err := fn(ctx)
		close(tt.returned)
		if opts.CaptureLeftover {
			tt.captureLeftover()
		}
		tt.done <- resultMsg[T]{value: v, err: err}
		// Deliver the result before closing inR: on Windows bubbletea cannot
		// cancel a read on a pipe, so its read loop can stay blocked in
		// ReadFile on inR and inR.Close waits for that read until Close
		// closes inW.
		_ = inR.Close()
		close(tt.finished)
	}()
	t.Cleanup(tt.Close)
	return tt
}

// screenRows returns the screen height for ScreenRows: the default unless
// the value is positive, so a negative value cannot size a grid.
func screenRows(n int) int {
	if n > 0 {
		return n
	}
	return cmdio.TestTerminalHeight
}

// syncWriter is the io.Writer cmdio gives bubbletea as stderr. Writes from
// the program goroutine race with our drain calls, so the buffer is mutex-
// guarded.
type syncWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// TypeBurst writes keys into the program's stdin in a single write, the way
// input arrives when the user types faster than the program reads (over a
// slow link, from an IME commit, or from an unbracketed paste).
func (tt *Term[T]) TypeBurst(keys ...string) {
	tt.t.Helper()
	tt.write(strings.Join(keys, ""))
}

func (tt *Term[T]) write(s string) {
	tt.t.Helper()
	tt.inWMu.Lock()
	defer tt.inWMu.Unlock()
	_, err := tt.inW.Write([]byte(s))
	if err == nil {
		return
	}
	// A write fails once the program has returned and its end of the pipe is
	// closed. The keys are lost, as on a real terminal, and the goldens that
	// follow show the early exit. The pipe is closed just before finished,
	// so wait for it.
	select {
	case <-tt.finished:
		return
	case <-time.After(defaultTimeout):
	}
	require.NoError(tt.t, err, "write to stdin pipe")
}

// Type writes a string into the program's stdin. The string can be ordinary
// text or one of the Key* constants — they're all just bytes the user would
// have typed on a real terminal. After a lone Esc the call sleeps for
// [termemu.EscDisambiguationDelay] so a follow-up Type lands in a separate
// bubbletea Read; see the constant's comment for why that matters.
func (tt *Term[T]) Type(s string) {
	tt.t.Helper()
	tt.write(s)
	if s == KeyEsc {
		time.Sleep(termemu.EscDisambiguationDelay)
	}
}

// Settle waits until the program has written nothing for settleQuiet, or has
// returned. That bounds output, not input: a program can be slow to read, so
// a quiet window does not show it has consumed the previous write. When the
// next write depends on that, wait for the screen to show the state the
// program reached instead, e.g. with [Term.WaitForScreen].
func (tt *Term[T]) Settle() {
	tt.t.Helper()
	deadline := time.Now().Add(defaultTimeout)
	last, quietSince := len(tt.Raw()), time.Now()
	for time.Since(quietSince) < settleQuiet {
		select {
		case <-tt.finished:
			return
		case <-time.After(pollInterval):
		}
		if n := len(tt.Raw()); n != last {
			last, quietSince = n, time.Now()
		}
		if time.Now().After(deadline) {
			tt.t.Fatalf("Settle: program still writing or reading input after %s", defaultTimeout)
		}
	}
}

// WaitForExit waits up to grace for the program to return and reports whether
// it did. It does not wait for replies the responder still owes or for the
// input to be released. It never fails, so it can wait on a key that a program
// may ignore.
func (tt *Term[T]) WaitForExit(grace time.Duration) bool {
	select {
	case <-tt.returned:
		return true
	case <-time.After(grace):
		return false
	}
}

// WaitForReplies blocks until every query the program has written so far has
// been answered: the replies are written to the program's input, which may not
// have read them yet. Call it before typing when the test must not interleave
// keys with replies. It needs Options.Responder.
func (tt *Term[T]) WaitForReplies() {
	tt.t.Helper()
	require.NotNil(tt.t, tt.opts.Responder, "WaitForReplies requires Options.Responder")
	tt.drainPending()
	tt.scheduleReplies()
	tt.replyMu.Lock()
	last := tt.lastReply
	tt.replyMu.Unlock()
	if last != nil {
		select {
		case <-last:
		case <-time.After(defaultTimeout):
			tt.t.Fatalf("WaitForReplies: replies not written within %s", defaultTimeout)
		}
	}
}

// WaitForScreen blocks until substr is visible on the rendered screen, or
// the default timeout elapses. Unlike [Term.WaitFor], which matches anything
// ever written, it only matches what is on screen now, e.g. a spinner that
// replaced a prompt.
//
// The poll reads the screen without committing the trailing run, see observe.
func (tt *Term[T]) WaitForScreen(substr string) {
	tt.t.Helper()
	deadline := time.Now().Add(defaultTimeout)
	for {
		got := tt.observeText()
		if strings.Contains(got, substr) {
			return
		}
		if time.Now().After(deadline) {
			tt.t.Fatalf("WaitForScreen(%q) timed out after %s\n--- current screen ---\n%s", substr, defaultTimeout, got)
		}
		time.Sleep(pollInterval)
	}
}

// WaitForOrExit is [Term.WaitFor] for programs that may return before
// rendering anything, e.g. a prompt that is not supported in the current
// environment. It reports whether substr appeared; false means the program
// returned first.
func (tt *Term[T]) WaitForOrExit(substr string) bool {
	tt.t.Helper()
	deadline := time.Now().Add(defaultTimeout)
	for {
		if strings.Contains(tt.Raw(), substr) {
			return true
		}
		select {
		case <-tt.finished:
			return strings.Contains(tt.Raw(), substr)
		default:
		}
		if time.Now().After(deadline) {
			tt.t.Fatalf("WaitForOrExit(%q) timed out after %s\n--- captured raw output ---\n%s", substr, defaultTimeout, tt.Raw())
		}
		time.Sleep(pollInterval)
	}
}

// WaitFor blocks until substr appears in the raw output stream or on the
// screen, or the default timeout elapses. bubbletea v2 redraws only the cells
// that change, so text shown on screen need not appear whole in the stream:
// typed "ab" can arrive as "a", then "b" inserted before the cursor. Returns
// the captured raw output.
func (tt *Term[T]) WaitFor(substr string) string {
	tt.t.Helper()
	deadline := time.Now().Add(defaultTimeout)
	for {
		got := tt.Raw()
		if strings.Contains(got, substr) || strings.Contains(tt.observeText(), substr) {
			return got
		}
		if time.Now().After(deadline) {
			tt.t.Fatalf("WaitFor(%q) timed out after %s\n--- captured raw output ---\n%s", substr, defaultTimeout, got)
		}
		time.Sleep(pollInterval)
	}
}

// Snapshot returns the current screen contents as text, with trailing
// whitespace trimmed from each line and trailing empty lines dropped.
func (tt *Term[T]) Snapshot() string {
	return tt.normalize(tt.screenSnapshot().Text())
}

// screenSnapshot is the screen as a capture shows it: the trailing run
// committed. It is read through the same replay as a poll (see replayLocked),
// so a capture and a poll agree on every prefix of the output.
func (tt *Term[T]) screenSnapshot() *termemu.Snapshot {
	tt.drainPending()
	tt.mu.Lock()
	defer tt.mu.Unlock()
	if tt.closed {
		return tt.term.Snapshot()
	}
	return tt.replayLocked()
}

// observe returns the screen as a poll sees it. The live screen is never
// committed, because a commit between the writes of one grapheme starts a new
// cell for the mark that follows, such as a variation selector: a capture that
// committed it would then show a different screen than a later poll. A held run
// is therefore read from a replay (replayLocked), which commits it only in the
// replay's copy.
func (tt *Term[T]) observe() *termemu.Snapshot {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	tt.drainLocked()
	snap, pending := tt.term.Observe()
	if !pending {
		return snap
	}
	return tt.replayLocked()
}

// observeText is the text of observe, normalized as Snapshot's is.
func (tt *Term[T]) observeText() string {
	return tt.normalize(tt.observe().Text())
}

// observeStyled is observe rendered as SnapshotStyled renders it.
func (tt *Term[T]) observeStyled() string {
	return tt.normalize(styledString(tt.observe()))
}

// replayLocked returns the screen with its trailing run committed, built by
// replaying the raw log into a second screen. The screen gives the same snapshot
// for any split of its bytes, so the replay is the screen as it is after the
// program's output so far, and a later write still joins a held base. It is
// reused until more output arrives. The caller holds tt.mu.
func (tt *Term[T]) replayLocked() *termemu.Snapshot {
	if tt.replay != nil && tt.replayAt == tt.raw.Len() {
		return tt.replay
	}
	s := tt.newScreen()
	defer func() { _ = s.Close() }()
	_, _ = s.Write(tt.raw.Bytes())
	s.Flush()
	tt.replay, tt.replayAt = s.Snapshot(), tt.raw.Len()
	return tt.replay
}

// newScreen returns a blank screen of the size the program is told about, with
// the harness's options and extra.
func (tt *Term[T]) newScreen(extra ...termemu.ScreenOption) *termemu.Screen {
	return termemu.NewScreen(cmdio.TestTerminalWidth, screenRows(tt.opts.ScreenRows), slices.Concat(tt.screenOpts, extra)...)
}

// SnapshotStyled returns the screen like [Term.Snapshot], with the cell
// styles as inline markers: `{fg=4 bold}text{/}`. `{attrs}` opens a styled
// span and `{/}` returns to the default style; a change between two styles
// emits just the new opening marker. Spans never cross a newline, and a
// literal `{` is written as `{{`. Attributes come in a fixed order (fg, bg,
// bold, faint, italic, underline, blink, reverse, strikethrough),
// and colors keep the form the program sent: `4` (16-color index, bright
// colors as 8-15), `@208` (256-color) or `#8fb3dc` (truecolor). A screen
// without styles renders the same as Snapshot.
func (tt *Term[T]) SnapshotStyled() string {
	return tt.normalize(styledString(tt.screenSnapshot()))
}

// SnapshotModes returns the terminal mode changes the program has written so
// far (DEC private modes, kitty keyboard protocol pushes and pops,
// modifyOtherKeys, tab-stop resets), followed by the modes still active
// relative to a terminal's default state.
func (tt *Term[T]) SnapshotModes() string {
	tt.drainPending()
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return strings.TrimSuffix(tt.obs.modesString(), "\n")
}

// SnapshotQueries returns the terminal queries the program has written, one
// per line: "DECRQM ?<mode>", "kitty-keyboard-flags", "OSC <n>" (e.g. OSC 11,
// the background color), "CPR" (cursor position), "DA1", "DA2", "XTVERSION".
func (tt *Term[T]) SnapshotQueries() string {
	tt.drainPending()
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return strings.TrimSuffix(tt.obs.queriesString(), "\n")
}

func (tt *Term[T]) normalize(s string) string {
	if tt.opts.Normalize == nil {
		return s
	}
	return tt.opts.Normalize(s)
}

// Raw returns the raw byte stream captured from the program, including all
// escape sequences. Useful for debugging when Snapshot output is unexpected.
func (tt *Term[T]) Raw() string {
	tt.drainPending()
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return tt.raw.String()
}

// LogRawOnFailure logs the raw output stream when the test fails, so a flake
// shows the exact escape sequences that produced the screen. The log is only
// printed on failure.
func (tt *Term[T]) LogRawOnFailure() {
	tt.t.Cleanup(func() {
		if tt.t.Failed() {
			tt.t.Logf("raw output:\n%q", tt.Raw())
		}
	})
}

// Golden waits for the rendered screen to match
// testdata/<TestName>/<step>.golden, then asserts they're equal. With
// the testdiff -update flag set ([testdiff.OverwriteMode]) the golden
// file is (re)written from the settled snapshot instead. Step names are
// used verbatim as filenames; prefer "01-", "02-", … to keep listings
// in checkpoint order.
func (tt *Term[T]) Golden(step string) {
	tt.t.Helper()
	tt.golden(step+".golden", tt.observeText, tt.Snapshot)
}

// GoldenStyled is [Term.Golden] for [Term.SnapshotStyled], stored as
// <step>.styled.golden.
func (tt *Term[T]) GoldenStyled(step string) {
	tt.t.Helper()
	tt.golden(step+".styled.golden", tt.observeStyled, tt.SnapshotStyled)
}

// GoldenModes is [Term.Golden] for [Term.SnapshotModes], stored as
// <step>.modes.golden.
func (tt *Term[T]) GoldenModes(step string) {
	tt.t.Helper()
	tt.golden(step+".modes.golden", tt.SnapshotModes, tt.SnapshotModes)
}

// GoldenQueries is [Term.Golden] for [Term.SnapshotQueries], stored as
// <step>.queries.golden.
func (tt *Term[T]) GoldenQueries(step string) {
	tt.t.Helper()
	tt.golden(step+".queries.golden", tt.SnapshotQueries, tt.SnapshotQueries)
}

// golden compares the screen with testdata/<TestName>/<file>, the file holding
// the screen followed by a newline. poll reads it without committing and
// capture takes the final screen. With -update it writes the file.
func (tt *Term[T]) golden(file string, poll, capture func() string) {
	tt.t.Helper()
	safeName := strings.ReplaceAll(tt.t.Name(), "/", "_")
	path := filepath.Join("testdata", safeName, file)

	if testdiff.OverwriteMode {
		time.Sleep(updateSettleWait)
		got := capture() + "\n"
		require.NoError(tt.t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(tt.t, os.WriteFile(path, []byte(got), 0o644))
		return
	}

	wantBytes, err := os.ReadFile(path)
	if err != nil {
		tt.t.Fatalf("read golden %s: %v\nrun with -update to create it\n--- current screen ---\n%s", path, err, capture())
	}
	want := string(wantBytes)
	got := tt.waitForMatch(want, poll, capture) + "\n"
	testdiff.AssertEqualTexts(tt.t, path, "actual", want, got)
}

// GoldenText compares text against testdata/<TestName>/<step>.golden, or
// writes it there with -update. Use it to pin values that are not a screen,
// such as a prompt's result or the input left unread.
func GoldenText(t *testing.T, step, text string) {
	t.Helper()
	safeName := strings.ReplaceAll(t.Name(), "/", "_")
	path := filepath.Join("testdata", safeName, step+".golden")
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if testdiff.OverwriteMode {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v\nrun with -update to create it\n--- actual ---\n%s", path, err, text)
	}
	testdiff.AssertEqualTexts(t, path, "actual", string(want), text)
}

// waitForMatch polls until the polled screen (with a trailing newline appended,
// matching how goldens are stored on disk) equals want, then returns the capture
// that equals it. The match is confirmed by a capture, the one call that commits
// the trailing run. At the deadline it returns the capture whether or not it
// matches, so the caller can produce a diff against it.
func (tt *Term[T]) waitForMatch(want string, poll, capture func() string) string {
	tt.t.Helper()
	deadline := time.Now().Add(defaultTimeout)
	for {
		if poll()+"\n" == want {
			if got := capture(); got+"\n" == want {
				return got
			}
		}
		if time.Now().After(deadline) {
			return capture()
		}
		time.Sleep(pollInterval)
	}
}

// Leftover returns the input bytes the program left unread when it
// returned, i.e. what a shell would read next. It requires
// [Options.CaptureLeftover] and waits for the program to finish. Replies
// the [Responder] still had scheduled are written before the read.
func (tt *Term[T]) Leftover() ([]byte, error) {
	tt.t.Helper()
	require.True(tt.t, tt.opts.CaptureLeftover, "Leftover requires Options.CaptureLeftover")
	select {
	case <-tt.finished:
	case <-time.After(defaultTimeout):
		tt.t.Fatalf("cmdio call did not finish in %s", defaultTimeout)
	}
	return tt.leftover, tt.leftoverErr
}

// captureLeftover runs on the program goroutine after the program returns
// and before the input pipe is closed.
func (tt *Term[T]) captureLeftover() {
	tt.drainPending()
	tt.scheduleReplies()
	tt.replies.Wait()
	// Closing the write end makes ReadAll stop at the end of the buffered
	// bytes instead of blocking on the still-open pipe.
	tt.inWMu.Lock()
	_ = tt.inW.Close()
	tt.inWMu.Unlock()
	tt.leftover, tt.leftoverErr = io.ReadAll(tt.inR)
}

// respondLoop answers queries while the program runs.
func (tt *Term[T]) respondLoop() {
	for {
		select {
		case <-tt.finished:
			return
		case <-time.After(pollInterval):
			tt.drainPending()
			tt.scheduleReplies()
		}
	}
}

// scheduleReplies queues the replies to every query not yet answered. They
// are written after the responder's delay, in the order the queries were
// written, as a terminal answers them.
func (tt *Term[T]) scheduleReplies() {
	r := tt.opts.Responder
	if r == nil {
		return
	}
	tt.replyMu.Lock()
	defer tt.replyMu.Unlock()
	tt.mu.Lock()
	queries := tt.obs.queries[tt.answered:]
	tt.answered = len(tt.obs.queries)
	tt.mu.Unlock()
	var batch strings.Builder
	for _, q := range queries {
		reply, ok := r.Replies[q]
		if !ok {
			reply = DefaultReply(q)
		}
		batch.WriteString(reply)
	}
	if batch.Len() == 0 {
		return
	}
	// Each batch waits for the one before it, so replies never overtake
	// each other even when their timers fire together.
	prev, done := tt.lastReply, make(chan struct{})
	tt.lastReply = done
	tt.replies.Add(1)
	time.AfterFunc(r.Delay, func() {
		defer tt.replies.Done()
		defer close(done)
		if prev != nil {
			<-prev
		}
		tt.inWMu.Lock()
		defer tt.inWMu.Unlock()
		_, _ = tt.inW.Write([]byte(batch.String()))
	})
}

// Close releases the input pipe and waits for the goroutine running the
// cmdio entry point to finish. Safe to call after Result has already drained
// the return value, and safe to call repeatedly.
func (tt *Term[T]) Close() {
	_ = tt.inW.Close()
	select {
	case <-tt.finished:
	case <-time.After(defaultTimeout):
		tt.t.Logf("Close: cmdio call did not finish in %s; raw output:\n%s", defaultTimeout, tt.Raw())
	}
	// Output written just before the command returned has not been fed to the
	// screen yet, and the screen cannot take it once closed. The drain, the
	// bytes of an incomplete rune and the close share one lock, so a write
	// that lands after a timeout cannot slip in between.
	tt.mu.Lock()
	defer tt.mu.Unlock()
	tt.drainLocked()
	_ = tt.term.Close()
	tt.closed = true
}

// Result waits for the goroutine running the cmdio entry point to finish and
// returns the (value, error) it produced. For NewPrompt / NewSecret /
// NewSelectOrdered T is string; for NewSelect T is int.
func (tt *Term[T]) Result() (T, error) {
	tt.t.Helper()
	select {
	case r := <-tt.done:
		return r.value, r.err
	case <-time.After(defaultTimeout):
		tt.t.Fatalf("cmdio call did not finish in %s; raw output:\n%s", defaultTimeout, tt.Raw())
		var zero T
		return zero, nil
	}
}

// drainPending moves whatever bytes the program has written since the last
// drain into the screen, which logs them to raw, and into the observer.
func (tt *Term[T]) drainPending() {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	tt.drainLocked()
}

// drainLocked is drainPending with tt.mu held.
func (tt *Term[T]) drainLocked() {
	if tt.out.Len() > 0 {
		b := make([]byte, tt.out.Len())
		_, _ = tt.out.Read(b)
		tt.obs.Write(b)
		// A write after Close fails, but the screen still logs the bytes to raw.
		// The screen holds an incomplete rune until its next write.
		_, _ = tt.term.Write(b)
	}
	// The live screen keeps its trailing run held until Close: no read commits
	// it, see observe. A commit between the writes of one grapheme would start a
	// new cell for the mark that follows, such as a variation selector.
}

// colorEnviron returns the environment cmdio decides color from: nil keeps the
// test helpers' pinned color terminal, otherwise rows alone decide, as the
// environment would for a real command. The process environment is left out
// so the goldens don't depend on the machine (see [Options.ColorFromEnv]).
func colorEnviron(rows map[string]string, fromEnv bool) map[string]string {
	if !fromEnv {
		return nil
	}
	// Non-nil even for an empty Env, so cmdio reads the rows rather than the
	// pinned terminal.
	m := make(map[string]string, len(rows))
	maps.Copy(m, rows)
	return m
}

// terminalWriter returns w as cmdio sees a terminal when tty is set, and as it
// is otherwise.
func terminalWriter(w io.Writer, tty bool) io.Writer {
	if tty {
		return cmdio.FakeTTY(w)
	}
	return w
}

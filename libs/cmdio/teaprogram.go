package cmdio

import (
	"bytes"
	"context"
	"io"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/databricks/cli/libs/env"
	"github.com/mattn/go-isatty"
	"golang.org/x/term"
)

// Bubble Tea sizes a program only from a real terminal output. Anywhere else
// it draws at width zero, so cmdio supplies these.
const (
	fallbackColumns = 80
	fallbackLines   = 24
)

// replyWait bounds how long a quitting program waits for the terminal to
// answer. The wait is normally one round trip: milliseconds locally, longer
// over SSH. Practically every terminal answers a cursor position request (see
// replyGuard), so the bound only applies to one that doesn't; it is long
// enough to cover a slow link, where a short bound would let the answers leak
// after all.
const replyWait = 2 * time.Second

// cursorCheckInterval is the spacing of the guard's checks for the kitty
// request. It is Bubble Tea's default frame interval (renderer.go defaultFPS).
const cursorCheckInterval = time.Second / 60

// maxCursorChecks bounds how long the guard waits for the kitty request. The
// renderer writes it with the first frame, so this bound only matters while
// that frame has not been flushed, roughly 10 frame intervals. Past it the
// guard gives up waiting, and the kitty answer can then leak.
const maxCursorChecks = 10

// kittyRequest is the kitty keyboard query the renderer writes with a frame
// (ansi.RequestKittyKeyboard in charm.land/x/ansi).
const kittyRequest = "\x1b[?u"

// NewTeaProgram returns a Bubble Tea program that draws to out and reads
// keystrokes from in (os.Stdin when nil). When in and out are both terminals,
// quitting is deferred until the terminal has answered the queries Bubble Tea
// sent at startup. With out redirected the queries go into the file and no
// answer can come back, so the program quits at once.
//
// NewTeaProgram owns the program filter: the quit guard is one, and Bubble Tea
// keeps only the last tea.WithFilter, so a filter in opts would either replace
// the guard or be replaced by it, depending on the stream. A program that
// filters its messages passes filter (nil for none) instead, and the guard
// calls it first and acts on what it returns.
//
// Bubble Tea v2 queries terminals that read input for synchronized output and
// unicode support (DECRQM 2026 and 2027, tea.go:1141) and for kitty keyboard
// flags (cursed_renderer.go:447). It doesn't wait for the answers, so when a
// program quits first (Enter or Ctrl+C right away, or a slow SSH link) they
// arrive after the terminal is handed back and land at the shell prompt as
// text like ^[[?2026;2$y.
func NewTeaProgram(m tea.Model, in io.Reader, out io.Writer, filter func(tea.Model, tea.Msg) tea.Msg, opts ...tea.ProgramOption) *tea.Program {
	// Bubble Tea needs the *os.File behind a Stdout or Stderr wrapper, and must
	// not have its own escapes rewritten.
	out = unwrapWriter(out)
	if in == nil {
		in = os.Stdin
	}
	// The guard reads the terminal's answers from in, so the program must read
	// the same stream. An explicit tea.WithInput in opts still wins.
	opts = append([]tea.ProgramOption{tea.WithInput(in)}, opts...)
	if !isTTY(in) || !isTTY(out) {
		return tea.NewProgram(m, append(opts, tea.WithOutput(out), tea.WithFilter(filter))...)
	}
	return newGuardedProgram(m, out, filter, opts...)
}

// newGuardedProgram installs the reply guard behind filter (nil for none): the
// guard sees what filter returns, so a filter that turns a key into a quit is
// still guarded.
func newGuardedProgram(m tea.Model, out io.Writer, filter func(tea.Model, tea.Msg) tea.Msg, opts ...tea.ProgramOption) *tea.Program {
	w, kitty := watchKittyRequest(out)
	g := &replyGuard{wait: replyWait, checkEvery: cursorCheckInterval, kittySent: kitty.sent, next: filter}
	p := tea.NewProgram(m, append(opts, tea.WithOutput(w), tea.WithFilter(g.filter))...)
	g.send = p.Send
	return p
}

// kittyWatch records whether the kitty keyboard request has been written to
// the terminal. Writes can split the request, so it keeps the last bytes of
// each write for the next one.
type kittyWatch struct {
	mu   sync.Mutex
	tail []byte
	seen atomic.Bool
}

func (k *kittyWatch) sent() bool { return k.seen.Load() }

func (k *kittyWatch) observe(p []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	buf := append(append([]byte(nil), k.tail...), p...)
	if bytes.Contains(buf, []byte(kittyRequest)) {
		k.seen.Store(true)
	}
	keep := min(len(buf), len(kittyRequest)-1)
	k.tail = append([]byte(nil), buf[len(buf)-keep:]...)
}

// kittyWatchWriter and kittyWatchFile pass writes through to the terminal.
// Bubble Tea sizes and puts into raw mode only an output that is a term.File,
// so an *os.File output must stay one: kittyWatchFile embeds it.
type kittyWatchWriter struct {
	w io.Writer
	k *kittyWatch
}

func (w kittyWatchWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.k.observe(p[:n])
	return n, err
}

type kittyWatchFile struct {
	*os.File
	k *kittyWatch
}

func (f kittyWatchFile) Write(p []byte) (int, error) {
	n, err := f.File.Write(p)
	f.k.observe(p[:n])
	return n, err
}

func watchKittyRequest(out io.Writer) (io.Writer, *kittyWatch) {
	k := &kittyWatch{}
	if f, ok := out.(*os.File); ok {
		return kittyWatchFile{File: f, k: k}, k
	}
	return kittyWatchWriter{w: out, k: k}, k
}

// replyGuard defers a program's quit until the terminal has answered a
// cursor position request, which is sent once the renderer has written its
// kitty keyboard request. Terminals answer in order, so that answer arriving
// means every earlier query has been answered and read by the program too.
// Practically every terminal answers a cursor position request (CPR), unlike
// the startup queries themselves; replyWait bounds the wait for one that
// doesn't.
//
// The kitty request goes out with the first frame, and a quit that lands
// before that frame would otherwise get the cursor answer first. Once the
// kitty request has been written, the CPR written after it is after it in the
// byte stream, so the kitty answer always arrives before the CPR answer. That
// is the guaranteed case. If the first frame has not been flushed within
// maxCursorChecks checks, the CPR goes out anyway. That fallback is best
// effort: the kitty answer may still be pending then.
//
// Keystrokes typed while waiting are discarded: the model has already quit.
type replyGuard struct {
	wait       time.Duration
	checkEvery time.Duration
	kittySent  func() bool
	send       func(tea.Msg)
	// next is the caller's filter, run ahead of the guard's (nil for none).
	next func(tea.Model, tea.Msg) tea.Msg

	// Only the program's event loop calls filter, so these need no lock.
	waiting  bool
	released bool
	quit     tea.Msg
	timeout  *time.Timer
	check    *time.Timer
	checks   int
}

// replyGuardTimeout ends the wait when the terminal doesn't answer.
type replyGuardTimeout struct{}

// replyGuardCheck asks the guard whether it can send the cursor request yet.
type replyGuardCheck struct{}

func (g *replyGuard) filter(m tea.Model, msg tea.Msg) tea.Msg {
	if g.next != nil {
		if msg = g.next(m, msg); msg == nil {
			return nil
		}
	}
	switch msg.(type) {
	case tea.QuitMsg, tea.InterruptMsg:
		if g.released {
			return msg
		}
		if !g.waiting {
			g.waiting = true
			g.quit = msg
			g.timeout = time.AfterFunc(g.wait, func() { g.send(replyGuardTimeout{}) })
			g.requestCursorWhenReady()
		}
		return nil
	case replyGuardCheck:
		if g.waiting && !g.released {
			g.requestCursorWhenReady()
		}
		return nil
	case tea.CursorPositionMsg, replyGuardTimeout:
		if g.waiting && !g.released {
			g.released = true
			g.timeout.Stop()
			if g.check != nil {
				g.check.Stop()
			}
			go g.send(g.quit)
			return nil
		}
		if _, ok := msg.(replyGuardTimeout); ok {
			return nil
		}
	case tea.KeyPressMsg, tea.KeyReleaseMsg, tea.PasteMsg:
		if g.waiting {
			return nil
		}
	}
	return msg
}

// requestCursorWhenReady sends the cursor request if the kitty request is out
// or the checks are used up, and otherwise schedules the next check.
//
// The checks run out after maxCursorChecks, about 10 frame intervals, so a
// program that never renders a frame (and so never writes the kitty request)
// still quits. The cursor request then goes out without the kitty request
// ahead of it, and the kitty answer, if the terminal sends one, can leak to the
// shell. That bound is deliberate: without it such a program would wait the
// full replyWait on every quit.
func (g *replyGuard) requestCursorWhenReady() {
	if g.kittySent() || g.checks >= maxCursorChecks {
		go g.send(tea.RequestCursorPosition())
		return
	}
	g.checks++
	g.check = time.AfterFunc(g.checkEvery, func() { g.send(replyGuardCheck{}) })
}

// TeaContextOptions returns the program options that come from ctx, for a
// program drawing to w: the environment Bubble Tea decides its terminal
// queries from (otherwise it reads the process's), and a window size when w is
// a terminal Bubble Tea cannot size (see fallbackWindowSize). Programs built
// outside cmdio pass them to NewTeaProgram, ahead of their own options, so
// they see the same terminal as cmdio's programs.
func TeaContextOptions(ctx context.Context, w io.Writer) []tea.ProgramOption {
	return teaContextOptions(ctx, w, nil)
}

// teaContextOptions is TeaContextOptions with size, the test override (nil in
// production), which wins over the fallback size.
func teaContextOptions(ctx context.Context, w io.Writer, size *tea.WindowSizeMsg) []tea.ProgramOption {
	opts := []tea.ProgramOption{tea.WithEnvironment(teaEnviron(ctx))}
	if size == nil {
		size = fallbackWindowSize(ctx, w)
	}
	if size != nil {
		opts = append(opts, tea.WithWindowSize(size.Width, size.Height))
	}
	return opts
}

// teaEnviron returns ctx's environment as KEY=VALUE. An empty value is unset,
// as in cmdio's other checks, so ctx can unset a variable the process sets.
func teaEnviron(ctx context.Context) []string {
	var environ []string
	for k, v := range env.All(ctx) {
		if v != "" {
			environ = append(environ, k+"="+v)
		}
	}
	return environ
}

// fallbackWindowSize returns the size for a program drawing to w when w is a
// terminal that Bubble Tea cannot size: an MSYS2 pty pipe without ConPTY, or a
// FakeTTY. It is COLUMNS and LINES from ctx's environment, or 80x24. It returns
// nil when Bubble Tea sizes the output itself, or when w is not a terminal.
func fallbackWindowSize(ctx context.Context, w io.Writer) *tea.WindowSizeMsg {
	if !isTTY(w) || isBubbleTeaTerminal(w) {
		return nil
	}
	width, height := orFallbackSize(ctx, 0, 0)
	return &tea.WindowSizeMsg{Width: width, Height: height}
}

// orFallbackSize replaces a width or height that is not positive with COLUMNS
// or LINES from ctx's environment, or 80x24, as Bubble Tea does for a terminal
// that reports no size.
func orFallbackSize(ctx context.Context, width, height int) (int, int) {
	if width <= 0 {
		width = fallbackColumns
		if n, err := strconv.Atoi(env.Get(ctx, "COLUMNS")); err == nil && n > 0 {
			width = n
		}
	}
	if height <= 0 {
		height = fallbackLines
		if n, err := strconv.Atoi(env.Get(ctx, "LINES")); err == nil && n > 0 {
			height = n
		}
	}
	return width, height
}

// teaStartSize returns the window size a program drawing to w starts with. The
// caller resolves size as teaContextOptions does, with fallbackWindowSize applied,
// and passes the same value to both. A set size is the start size. Without one it
// is the terminal's size as Bubble Tea reads it, with a dimension the terminal
// reports as zero filled in as Bubble Tea does, and 0, 0 when w is not a terminal.
func teaStartSize(ctx context.Context, w io.Writer, size *tea.WindowSizeMsg) (width, height int) {
	if size != nil {
		return size.Width, size.Height
	}
	if !isBubbleTeaTerminal(w) {
		return 0, 0
	}
	width, height, err := term.GetSize(int(w.(*os.File).Fd()))
	if err != nil {
		return 0, 0
	}
	return orFallbackSize(ctx, width, height)
}

// isBubbleTeaTerminal reports whether Bubble Tea can size w: it must be an
// *os.File that is a real console or tty. isTTY accepts more than that, MSYS2
// pipes and FakeTTY.
func isBubbleTeaTerminal(w io.Writer) bool {
	f, ok := unwrapWriter(w).(*os.File)
	return ok && isatty.IsTerminal(f.Fd()) //nolint:forbidigo
}

// teaColorProfile returns the color profile for a program whose output is
// colored when color is true: the one cmdio decided for terminal streams. Without
// color it is Ascii, not NoTTY, so bold, faint, italic and underline still apply.
func teaColorProfile(c Capabilities, color bool) colorprofile.Profile {
	if !color {
		return colorprofile.Ascii
	}
	return colorprofileFromTermenv(c.termProfile)
}

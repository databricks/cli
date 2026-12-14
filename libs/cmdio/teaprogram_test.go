package cmdio

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// msgRecorder stands in for a program's Send and records what the guard
// sends, from the goroutines it starts.
type msgRecorder struct {
	mu   sync.Mutex
	msgs []tea.Msg
}

func (r *msgRecorder) send(m tea.Msg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
}

func (r *msgRecorder) sent() []tea.Msg {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]tea.Msg(nil), r.msgs...)
}

// The checks are driven by hand here, so the interval is never reached.
func newTestGuard(send func(tea.Msg), kitty *kittyWatch) *replyGuard {
	return &replyGuard{wait: time.Hour, checkEvery: time.Hour, kittySent: kitty.sent, send: send}
}

func TestReplyGuardHoldsCursorRequestUntilKittyRequestIsWritten(t *testing.T) {
	rec := &msgRecorder{}
	kitty := &kittyWatch{}
	g := newTestGuard(rec.send, kitty)

	assert.Nil(t, g.filter(nil, tea.QuitMsg{}), "the first quit is held")
	// Frames pass without the kitty request. Nothing may be sent until it is
	// written, short of the fallback at maxCursorChecks.
	for range maxCursorChecks - 1 {
		assert.Nil(t, g.filter(nil, replyGuardCheck{}))
	}
	assert.Empty(t, rec.sent(), "the cursor request waits for the kitty request")

	// The request is split across two writes. Checking between them would be
	// the last check before the fallback, so the request is completed first.
	kitty.observe([]byte("\x1b[?"))
	assert.False(t, kitty.sent(), "a partial request is not the request")
	kitty.observe([]byte("u"))
	assert.Nil(t, g.filter(nil, replyGuardCheck{}))
	require.Eventually(t, func() bool { return len(rec.sent()) == 1 }, time.Second, time.Millisecond)
	assert.Equal(t, tea.RequestCursorPosition(), rec.sent()[0])
}

// TestReplyGuardGivesUpOnStalledFirstFrame models a first frame that is not
// flushed for maxCursorChecks checks. The fallback then sends the cursor
// request anyway, which is best effort: the kitty answer may still be pending.
func TestReplyGuardGivesUpOnStalledFirstFrame(t *testing.T) {
	rec := &msgRecorder{}
	g := newTestGuard(rec.send, &kittyWatch{})

	assert.Nil(t, g.filter(nil, tea.QuitMsg{}))
	for range maxCursorChecks - 1 {
		assert.Nil(t, g.filter(nil, replyGuardCheck{}))
	}
	assert.Empty(t, rec.sent(), "the cursor request waits for the frames")

	assert.Nil(t, g.filter(nil, replyGuardCheck{}))
	require.Eventually(t, func() bool { return len(rec.sent()) == 1 }, time.Second, time.Millisecond)
	assert.Equal(t, tea.RequestCursorPosition(), rec.sent()[0])
}

func TestReplyGuardDefersQuitUntilCursorReport(t *testing.T) {
	rec := &msgRecorder{}
	kitty := &kittyWatch{}
	kitty.observe([]byte(kittyRequest))
	g := newTestGuard(rec.send, kitty)

	assert.Nil(t, g.filter(nil, tea.QuitMsg{}), "the first quit is held")
	require.Eventually(t, func() bool { return len(rec.sent()) == 1 }, time.Second, time.Millisecond)
	assert.Equal(t, tea.RequestCursorPosition(), rec.sent()[0])

	assert.Nil(t, g.filter(nil, tea.QuitMsg{}), "a second quit while waiting is dropped")
	assert.Nil(t, g.filter(nil, tea.KeyPressMsg{Code: 'a', Text: "a"}), "keys typed after quitting are dropped")
	assert.NotNil(t, g.filter(nil, tea.WindowSizeMsg{}), "other messages still reach the program")

	assert.Nil(t, g.filter(nil, tea.CursorPositionMsg{}), "the report is consumed")
	assert.False(t, g.timeout.Stop(), "the report stops the timeout")
	require.Eventually(t, func() bool { return len(rec.sent()) == 2 }, time.Second, time.Millisecond)
	assert.Equal(t, tea.QuitMsg{}, rec.sent()[1])
	assert.Equal(t, tea.QuitMsg{}, g.filter(nil, tea.QuitMsg{}), "the resent quit goes through")
}

func TestKittyWatchSeesSplitRequestThroughWriter(t *testing.T) {
	var out bytes.Buffer
	w, kitty := watchKittyRequest(&out)
	_, _ = w.Write([]byte("\x1b[?2026$p\x1b[?"))
	assert.False(t, kitty.sent())
	_, _ = w.Write([]byte("u"))
	assert.True(t, kitty.sent())
	assert.Equal(t, "\x1b[?2026$p\x1b[?u", out.String(), "writes pass through unchanged")
}

// Bubble Tea sizes and raw-modes only an output that is a term.File, so a
// file must still be one after it is wrapped.
func TestKittyWatchKeepsFileOutputATerminalFile(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	require.NoError(t, err)
	defer f.Close()
	w, _ := watchKittyRequest(f)
	// The method set of charm.land/x/term's File, which Bubble Tea asserts.
	_, ok := w.(interface {
		io.ReadWriteCloser
		Fd() uintptr
	})
	assert.True(t, ok)
}

func TestReplyGuardQuitsWhenTerminalDoesNotAnswer(t *testing.T) {
	// sent stands in for the program's event loop, the only caller of filter.
	sent := make(chan tea.Msg, 4)
	g := &replyGuard{wait: time.Millisecond, kittySent: func() bool { return true }, send: func(m tea.Msg) { sent <- m }}
	assert.Nil(t, g.filter(nil, tea.InterruptMsg{}))

	// The cursor position request and the timeout race each other.
	got := []tea.Msg{<-sent, <-sent}
	assert.ElementsMatch(t, []tea.Msg{tea.RequestCursorPosition(), replyGuardTimeout{}}, got)

	assert.Nil(t, g.filter(nil, replyGuardTimeout{}), "the timeout is consumed")
	assert.Equal(t, tea.InterruptMsg{}, <-sent, "the held interrupt is resent")
}

type quitOnKeyModel struct{}

func (quitOnKeyModel) Init() tea.Cmd { return nil }

func (m quitOnKeyModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return m, tea.Quit
	}
	return m, nil
}

func (quitOnKeyModel) View() tea.View { return tea.NewView("x") }

// fakeTerminal answers the queries a program writes to it, in order, starting
// only after delay, like a terminal at the end of a slow link. A reply
// waits for its entry's lag before it is written.
type fakeTerminal struct {
	mu      sync.Mutex
	seen    string
	queries int
	order   []string // the recognized queries, in the order they arrived
	replies chan fakeReply
	wrote   chan struct{}
}

type fakeReply struct {
	text string
	lag  time.Duration
}

var fakeTerminalReplies = []struct {
	query string
	reply string
	lag   time.Duration
}{
	{
		query: "\x1b[?2026$p",
		reply: "\x1b[?2026;2$y",
	},
	{
		query: "\x1b[?2027$p",
		reply: "\x1b[?2027;2$y",
	},
	{
		// The kitty answer trails the cursor report, so a program that quits
		// on the report leaves it unread.
		query: "\x1b[?u",
		reply: "\x1b[?0u",
		lag:   300 * time.Millisecond,
	},
	{
		query: "\x1b[6n",
		reply: "\x1b[1;1R",
	},
}

func newFakeTerminal(in *os.File, delay time.Duration) *fakeTerminal {
	f := &fakeTerminal{replies: make(chan fakeReply, 16), wrote: make(chan struct{}, 16)}
	go func() {
		time.Sleep(delay)
		for r := range f.replies {
			time.Sleep(r.lag)
			_, _ = in.WriteString(r.text)
			f.wrote <- struct{}{}
		}
	}()
	return f
}

// Write answers queries in the order the program wrote them, including one
// split across two writes.
func (f *fakeTerminal) Write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen += string(b)
	for {
		var reply fakeReply
		var query string
		end := -1
		for _, q := range fakeTerminalReplies {
			if i := strings.Index(f.seen, q.query); i >= 0 && (end < 0 || i+len(q.query) < end) {
				reply, query, end = fakeReply{q.reply, q.lag}, q.query, i+len(q.query)
			}
		}
		if end < 0 {
			return len(b), nil
		}
		f.seen = f.seen[end:]
		f.queries++
		f.order = append(f.order, query)
		f.replies <- reply
	}
}

func (f *fakeTerminal) queryOrder() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.order...)
}

func (f *fakeTerminal) queriesSeen() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queries
}

// stallFirstWrite holds back the first write carrying the kitty request, by
// delay, so the first frame reaches the terminal late.
type stallFirstWrite struct {
	io.Writer
	delay   time.Duration
	stalled atomic.Bool
}

func (w *stallFirstWrite) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(kittyRequest)) && !w.stalled.Swap(true) {
		time.Sleep(w.delay)
	}
	return w.Writer.Write(b)
}

// runQuitImmediately runs a program that quits on the first key, typed right
// away, against a terminal that answers queries late. build makes the program
// from the input, the output and the options. It returns what was left unread
// on the program's input. stall, when set, delays the first write.
// It also returns the queries the terminal recognized, in arrival order.
func runQuitImmediately(t *testing.T, stall time.Duration, build func(in *os.File, out io.Writer, opts ...tea.ProgramOption) *tea.Program) (string, []string) {
	if runtime.GOOS == "windows" {
		t.Skip("on Windows bubbletea's input reader can outlive the program and take the bytes this reads")
	}
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { inR.Close(); inW.Close() })
	term := newFakeTerminal(inW, 100*time.Millisecond)
	var out io.Writer = term
	if stall > 0 {
		out = &stallFirstWrite{Writer: term, delay: stall}
	}

	opts := []tea.ProgramOption{
		tea.WithInput(inR),
		tea.WithEnvironment([]string{"TERM=xterm-256color"}),
		tea.WithWindowSize(80, 24),
		tea.WithoutSignalHandler(),
	}
	p := build(inR, out, opts...)
	go func() { _, _ = inW.WriteString("q") }()
	_, err = p.Run()
	require.NoError(t, err)

	// Wait for the terminal to have answered every query it saw.
	queries := term.queriesSeen()
	require.Positive(t, queries, "the program sent no queries")
	for range queries {
		select {
		case <-term.wrote:
		case <-time.After(5 * time.Second):
			t.Fatal("fake terminal did not answer")
		}
	}

	// Bubble Tea puts the pipe in blocking mode, so read deadlines don't
	// work: read up to a marker written after everything else instead.
	_, err = inW.WriteString("\x00")
	require.NoError(t, err)
	var left []byte
	buf := make([]byte, 64)
	for !bytes.HasSuffix(left, []byte{0}) {
		n, err := inR.Read(buf)
		require.NoError(t, err)
		left = append(left, buf[:n]...)
	}
	return string(bytes.TrimSuffix(left, []byte{0})), term.queryOrder()
}

func TestGuardedProgramConsumesLateReplies(t *testing.T) {
	// Without the guard the late answers are left for whoever reads next,
	// which is the user's shell.
	// Whether the kitty query went out depends on whether the first frame
	// was rendered before quitting.
	unguarded := func(in *os.File, out io.Writer, opts ...tea.ProgramOption) *tea.Program {
		return tea.NewProgram(quitOnKeyModel{}, append(opts, tea.WithOutput(out))...)
	}
	left, _ := runQuitImmediately(t, 0, unguarded)
	assert.Contains(t, left, "\x1b[?2026;2$y\x1b[?2027;2$y")
	guarded := func(_ *os.File, out io.Writer, opts ...tea.ProgramOption) *tea.Program {
		return newGuardedProgram(quitOnKeyModel{}, out, nil, opts...)
	}
	left, order := runQuitImmediately(t, 0, guarded)
	assert.Empty(t, left)
	assertKittyBeforeCursor(t, order)
}

// assertKittyBeforeCursor checks the order the terminal received the queries
// in, not when the answers came back, so it does not depend on scheduling.
// The guard may release only after the kitty answer is read, which needs the
// kitty request to have been written first.
func assertKittyBeforeCursor(t *testing.T, order []string) {
	t.Helper()
	require.Contains(t, order, "\x1b[?u", "the renderer wrote no kitty request")
	require.Contains(t, order, "\x1b[6n", "the guard sent no cursor request")
	assert.Less(t, slices.Index(order, "\x1b[?u"), slices.Index(order, "\x1b[6n"), "queries: %q", order)
}

// TestGuardedProgramWaitsForLateFirstFrame delays the first frame well past
// any fixed margin after the quit. The guard must still wait for the kitty
// request, so the cursor answer cannot come first.
func TestGuardedProgramWaitsForLateFirstFrame(t *testing.T) {
	guarded := func(_ *os.File, out io.Writer, opts ...tea.ProgramOption) *tea.Program {
		return newGuardedProgram(quitOnKeyModel{}, out, nil, opts...)
	}
	left, order := runQuitImmediately(t, 150*time.Millisecond, guarded)
	assert.Empty(t, left)
	assertKittyBeforeCursor(t, order)
}

// TestNewTeaProgramGuardsTerminalInput runs the constructor the prompts use,
// with stdin and the output posing as terminals, so NewTeaProgram installs the
// guard. The quit waits for the terminal's cursor report, which arrives about
// 100 ms in, well inside replyWait, so the bound is not what ends the wait.
func TestNewTeaProgramGuardsTerminalInput(t *testing.T) {
	start := time.Now()
	left, _ := runQuitImmediately(t, 0, func(in *os.File, out io.Writer, opts ...tea.ProgramOption) *tea.Program {
		return NewTeaProgram(quitOnKeyModel{}, FakeTTYReader(in), FakeTTY(out), nil, opts...)
	})
	assert.Empty(t, left)
	assert.Less(t, time.Since(start), replyWait)
}

// TestNewTeaProgramRunsCallerFilterUnderGuard: Bubble Tea keeps only the last
// tea.WithFilter, so with the guard installed the caller's filter runs only if
// the guard calls it. The quit the filter lets through is still guarded.
func TestNewTeaProgramRunsCallerFilterUnderGuard(t *testing.T) {
	rec := &msgRecorder{}
	recordKeys := func(_ tea.Model, msg tea.Msg) tea.Msg {
		if _, ok := msg.(tea.KeyPressMsg); ok {
			rec.send(msg)
		}
		return msg
	}
	left, order := runQuitImmediately(t, 0, func(in *os.File, out io.Writer, opts ...tea.ProgramOption) *tea.Program {
		return NewTeaProgram(quitOnKeyModel{}, FakeTTYReader(in), FakeTTY(out), recordKeys, opts...)
	})
	var keys []string
	for _, m := range rec.sent() {
		keys = append(keys, m.(tea.KeyPressMsg).Keystroke())
	}
	// Contains, not Equal: the cursor report CSI 1;1R also decodes as an F3
	// press, which the filter sees before the guard drops it.
	assert.Contains(t, keys, "q", "the caller's filter saw the key")
	assert.Empty(t, left)
	assertKittyBeforeCursor(t, order)
}

// TestNewTeaProgramDoesNotGuardRedirectedOutput covers `databricks selftest
// tui table > file`: the queries go into the file and nothing answers them,
// so the quit must not wait out replyWait for an answer that cannot come.
func TestNewTeaProgramDoesNotGuardRedirectedOutput(t *testing.T) {
	inR, inW, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { inR.Close(); inW.Close() })

	p := NewTeaProgram(quitOnKeyModel{}, FakeTTYReader(inR), &bytes.Buffer{}, nil,
		tea.WithInput(inR),
		tea.WithEnvironment([]string{"TERM=xterm-256color"}),
		tea.WithWindowSize(80, 24),
		tea.WithoutSignalHandler(),
	)
	go func() { _, _ = inW.WriteString("q") }()
	start := time.Now()
	_, err = p.Run()
	require.NoError(t, err)
	assert.Less(t, time.Since(start), replyWait/2)
}

func TestFallbackWindowSize(t *testing.T) {
	// Empty values read as unset, so the process environment doesn't leak in.
	ctx := env.Set(env.Set(t.Context(), "COLUMNS", ""), "LINES", "")
	assert.Nil(t, fallbackWindowSize(ctx, &bytes.Buffer{}), "a buffer is not a terminal")
	assert.Equal(t, &tea.WindowSizeMsg{Width: 80, Height: 24}, fallbackWindowSize(ctx, FakeTTY(&bytes.Buffer{})))

	sized := env.Set(env.Set(ctx, "COLUMNS", "132"), "LINES", "50")
	assert.Equal(t, &tea.WindowSizeMsg{Width: 132, Height: 50}, fallbackWindowSize(sized, FakeTTY(&bytes.Buffer{})))

	invalid := env.Set(env.Set(ctx, "COLUMNS", "0"), "LINES", "wide")
	assert.Equal(t, &tea.WindowSizeMsg{Width: 80, Height: 24}, fallbackWindowSize(invalid, FakeTTY(&bytes.Buffer{})))
}

func TestTeaStartSize(t *testing.T) {
	ctx := t.Context()
	w, h := teaStartSize(ctx, io.Discard, &tea.WindowSizeMsg{Width: 70, Height: 25})
	assert.Equal(t, []int{70, 25}, []int{w, h}, "an explicit size wins")

	w, h = teaStartSize(env.Set(env.Set(ctx, "COLUMNS", "90"), "LINES", "30"), FakeTTY(io.Discard), nil)
	assert.Equal(t, []int{90, 30}, []int{w, h}, "a terminal Bubble Tea cannot size takes the fallback")

	w, h = teaStartSize(ctx, io.Discard, nil)
	assert.Equal(t, []int{0, 0}, []int{w, h}, "a writer that is not a terminal has no size")
}

// A dimension the terminal reports as zero is filled in as Bubble Tea does.
func TestOrFallbackSize(t *testing.T) {
	ctx := env.Set(t.Context(), "LINES", "30")
	w, h := orFallbackSize(ctx, 100, 0)
	assert.Equal(t, []int{100, 30}, []int{w, h})
	w, h = orFallbackSize(t.Context(), 0, 0)
	assert.Equal(t, []int{fallbackColumns, fallbackLines}, []int{w, h})
}

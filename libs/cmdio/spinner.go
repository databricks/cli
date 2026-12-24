package cmdio

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bubblespinner "charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// spinnerModel is the Bubble Tea model for the spinner.
type spinnerModel struct {
	spinner bubblespinner.Model
	// glyph renders the spinner's own style to the profile lipgloss v1 used,
	// which the program's profile (see teaColorProfile) may exceed.
	glyph     *Renderer
	suffix    string
	quitting  bool
	startTime time.Time // non-zero when elapsed time display is enabled
	// screen is the program's screen size, kept for Println, which runs
	// outside the program.
	screen *screenSize
}

// screenSize is a program's screen size, zero when not known.
type screenSize struct {
	width, height atomic.Int64
}

// Message types for spinner updates.
type (
	suffixMsg string
	quitMsg   struct{}
)

// SpinnerOption configures spinner behavior.
type SpinnerOption func(*spinnerModel)

// WithElapsedTime enables an elapsed time prefix (MM:SS) on the spinner.
func WithElapsedTime() SpinnerOption {
	return func(m *spinnerModel) {
		m.startTime = time.Now()
	}
}

// newSpinnerModel creates a new spinner model. The style is minted from a
// renderer targeting w so color handling stays centralized in NewRenderer.
func newSpinnerModel(ctx context.Context, w io.Writer, opts ...SpinnerOption) spinnerModel {
	s := bubblespinner.New()
	// Braille spinner frames with 200ms timing
	s.Spinner = bubblespinner.Spinner{
		Frames: []string{"⣾", "⣽", "⣻", "⢿", "⡿", "⣟", "⣯", "⣷"},
		FPS:    time.Second / 5, // 200ms = 5 FPS
	}
	r, _ := NewRenderer(ctx, w)
	s.Style = r.NewStyle().Foreground(lipgloss.Color("10")) // Green

	m := spinnerModel{
		spinner: s,
		glyph:   r,
		screen:  &screenSize{},
	}
	for _, opt := range opts {
		opt(&m)
	}
	return m
}

func (m spinnerModel) Init() tea.Cmd {
	return m.spinner.Tick
}

func (m spinnerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case suffixMsg:
		m.suffix = string(msg)
		return m, nil

	case tea.WindowSizeMsg:
		m.screen.width.Store(int64(msg.Width))
		m.screen.height.Store(int64(msg.Height))
		return m, nil

	case quitMsg:
		m.quitting = true
		return m, tea.Quit

	case bubblespinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	default:
		return m, nil
	}
}

func (m spinnerModel) View() tea.View { return tea.NewView(m.render()) }

func (m spinnerModel) render() string {
	if m.quitting {
		return ""
	}

	var result string
	if !m.startTime.IsZero() {
		elapsed := time.Since(m.startTime)
		result += fmt.Sprintf("%02d:%02d ", int(elapsed.Minutes()), int(elapsed.Seconds())%60)
	}
	result += m.glyph.Render(m.spinner.View())
	if m.suffix != "" {
		result += " " + m.suffix
	}
	return result
}

// spinner provides a structured interface for displaying progress indicators.
// Use NewSpinner to create an instance, Update to send status messages,
// and Close to stop the spinner and clean up resources.
//
// The spinner automatically degrades in non-interactive terminals.
// Context cancellation will automatically close the spinner.
type spinner struct {
	p        *tea.Program // nil in non-interactive mode
	c        *cmdIO
	ctx      context.Context
	sendQuit func()
	done     chan struct{} // Closed when tea.Program finishes
	screen   *screenSize   // The program's screen size; see spinnerModel.

	// mu orders Println against Close: a line sent before the quit is printed
	// before the program ends, and a line after it waits for the program to end.
	mu      sync.Mutex
	closing bool
}

// Update sends a status message to the spinner.
// This operation sends directly to the tea.Program.
func (sp *spinner) Update(msg string) {
	if sp.p != nil {
		sp.p.Send(suffixMsg(msg))
	}
}

// Println writes line to stderr, followed by a newline, above the spinner. A
// line written to stderr directly while the spinner runs lands wherever the
// spinner left the cursor, and the next frame draws over it. While the spinner
// runs, its program writes line as is, so line is plain text or styled for
// stderr. Without a running spinner, Println writes line as [LogString] does.
func (sp *spinner) Println(line string) {
	sp.mu.Lock()
	if sp.p != nil && !sp.closing && !sp.ended() {
		defer sp.mu.Unlock()
		// The program reads its messages in order and writes a printed line at
		// once, so the line is out before the quit that Close sends.
		for _, row := range screenRows(line, int(sp.screen.width.Load()), int(sp.screen.height.Load())) {
			sp.p.Println(row)
		}
		return
	}
	sp.mu.Unlock()
	if sp.p != nil {
		<-sp.done
	}
	LogString(sp.ctx, line)
}

// screenRows splits line into the prints the program makes of it, one by one,
// on a screen width columns wide and height rows high. The program counts the
// rows a print takes to make room for it. Counted short, the spinner is drawn
// over the print and its text is left in part: the program counts a tab as no
// columns and a wide character pushed to the next row as fitting, and it can't
// make room for more rows than the screen has. Such a line goes as one print
// per row, with tabs expanded and wrapped to the width. Any other line goes as
// is, so the terminal wraps it softly and a long command or URL copies whole.
// Widths are counted per rune, as the program does unless the terminal counts
// graphemes. A size of 0 is not known and leaves lines as they are.
func screenRows(line string, width, height int) []string {
	var rows []string
	for l := range strings.SplitSeq(line, "\n") {
		// A CRLF line ending would wrap to a row of its own.
		l = strings.TrimSuffix(l, "\r")
		if width > 0 {
			wrapped := ansi.HardwrapWc(expandTabs(l), width, true)
			taken := strings.Count(wrapped, "\n") + 1
			counted := 1
			if w := ansi.StringWidthWc(l); w > width {
				counted += (w - 1) / width
			}
			if taken != counted || (height > 0 && taken >= height) {
				l = wrapped
			}
		}
		for row := range strings.SplitSeq(l, "\n") {
			if row == "" {
				// The program prints nothing for an empty string. A zero-width
				// reset gives the empty line LogString would write.
				row = "\x1b[m"
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// expandTabs replaces each tab in line with the spaces to the next tab stop,
// every 8 columns, as a terminal moves the cursor. The program counts a tab
// as no columns.
func expandTabs(line string) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	col := 0
	for i, part := range strings.Split(line, "\t") {
		if i > 0 {
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
		}
		b.WriteString(part)
		col += ansi.StringWidthWc(part)
	}
	return b.String()
}

// ended reports whether the program has stopped, as it does on its own after a
// panic, before Close. Its messages are dropped from then on.
func (sp *spinner) ended() bool {
	select {
	case <-sp.done:
		return true
	default:
		return false
	}
}

// Close stops the spinner and releases resources.
// It waits for the spinner to fully terminate before returning.
// It is safe to call Close multiple times and from multiple goroutines.
func (sp *spinner) Close() {
	sp.mu.Lock()
	sp.closing = true
	sp.mu.Unlock()
	sp.sendQuit()
	// Always wait for termination, even if we weren't the first caller
	if sp.p != nil {
		<-sp.done
	}
}

// NewSpinner creates a new spinner for displaying progress.
// The spinner should be closed when done to clean up resources.
//
// Example:
//
//	sp := cmdio.NewSpinner(ctx)
//	defer sp.Close()
//	sp.Update("processing files")
//
// Use WithElapsedTime() to show a running MM:SS prefix:
//
//	sp := cmdio.NewSpinner(ctx, cmdio.WithElapsedTime())
func (c *cmdIO) NewSpinner(ctx context.Context, opts ...SpinnerOption) *spinner {
	// Don't show spinner if not interactive
	if !c.capabilities.SupportsInteractive() {
		return &spinner{p: nil, c: c, ctx: ctx, sendQuit: func() {}}
	}

	// Create model and program
	m := newSpinnerModel(ctx, c.err, opts...)
	teaOpts := []tea.ProgramOption{
		tea.WithInput(nil),
		tea.WithOutput(c.err),
		tea.WithColorProfile(teaColorProfile(c.capabilities, c.capabilities.termColor && c.capabilities.stderrIsTTY)),

		// Note: We don't let tea capture signals to match current behavior.
		// This allows Ctrl-C to immediately terminate instead of being captured by Bubble Tea.
		tea.WithoutSignalHandler(),
	}
	// The window size is set up front because Run renders the first frame
	// before a sent message lands.
	size := c.teaWindowSize
	if size == nil {
		size = fallbackWindowSize(ctx, c.err)
	}
	teaOpts = append(teaOpts, teaContextOptions(ctx, c.err, size)...)
	// Bubble Tea's first WindowSizeMsg can arrive after the first frame, so
	// Println starts with the size the program starts with.
	width, height := teaStartSize(ctx, c.err, size)
	m.screen.width.Store(int64(width))
	m.screen.height.Store(int64(height))
	p := tea.NewProgram(m, teaOpts...)

	// Acquire program slot (queues if another program is running)
	c.acquireTeaProgram(p)

	done := make(chan struct{})
	sp := &spinner{
		p:        p,
		c:        c,
		ctx:      ctx,
		sendQuit: sync.OnceFunc(func() { p.Send(quitMsg{}) }),
		done:     done,
		screen:   m.screen,
	}

	// Start program in background
	go func() {
		_, _ = p.Run()
		c.releaseTeaProgram()
		close(done)
	}()

	// Handle context cancellation
	go func() {
		<-ctx.Done()
		sp.Close()
	}()

	return sp
}

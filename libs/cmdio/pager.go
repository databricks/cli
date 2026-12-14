package cmdio

import (
	"context"
	"io"
	"strings"
	"time"

	bubblespinner "charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/databricks/databricks-sdk-go/listing"
)

// pagerFallbackPageSize is used before the first WindowSizeMsg arrives,
// and when the terminal height is too small to size a page by itself.
const pagerFallbackPageSize = 50

// pagerMinPageSize is the floor: one line of header plus a few rows so
// the prompt still has something to sit under.
const pagerMinPageSize = 5

// pagerViewOverhead is the number of lines we keep below the printed
// rows for the prompt (or spinner).
const pagerViewOverhead = 1

// pagerPromptText is shown between pages.
const pagerPromptText = "[space] more  [enter] all  [q|esc] quit"

// pagerLoadingText is appended to the spinner while a fetch is in flight.
const pagerLoadingText = "loading..."

// pagerModel is the tea.Model that drives the paged render loop: one
// fetch produces a batchMsg, Update prints it via tea.Println, and
// View shows the prompt between pages.
type pagerModel[T any] struct {
	iter    listing.Iterator[T]
	pager   *templatePager
	spinner bubblespinner.Model
	// spinnerRenderer renders the spinner's style to the profile lipgloss v1
	// used, which the program's profile (see teaColorProfile) may exceed.
	spinnerRenderer *Renderer
	// fetch is bound at construction with the caller's context captured
	// so we don't have to stash ctx on the struct (tea.Cmd has no ctx
	// parameter of its own). It takes the paging state as arguments and
	// returns a pure Cmd: bubbletea runs Cmds on their own goroutine
	// concurrently with Update, so the returned closure must not read or
	// write the model.
	fetch    func(pageSize, limit, total int) tea.Cmd
	pageSize int
	limit    int
	total    int

	// Keep only one fetch in flight at a time: the iterator is not safe
	// to read from two goroutines. If ENTER arrives while fetching,
	// drainAll is recorded and the pagePrintedMsg that follows the
	// fetched page chains the next fetch.
	fetching bool
	// printing is set from a batchMsg until its pagePrintedMsg: tea runs
	// every returned Cmd on its own goroutine, so a fetch or Quit issued
	// before the page's print reaches the event loop can overtake it and
	// the page's rows are lost or reordered. Keys wait for it.
	printing    bool
	quitPending bool
	// quitting is set once Quit is returned. Quitting waits for the
	// terminal's answer (see NewTeaProgram), so a fetch still in flight can
	// land in the meantime; its page is dropped and no further fetch starts,
	// as it was when Quit ended the program at once.
	quitting   bool
	drainAll   bool
	hasPrinted bool
	iterDone   bool
	err        error

	// width and height are the terminal's size, zero when unknown. A page is
	// printed in pieces that fit above the view (see printPage).
	width, height int
}

// newPagerModel wires ctx into the fetch closure so nothing on the
// struct has to hold onto a context.
func newPagerModel[T any](
	ctx context.Context,
	out io.Writer,
	iter listing.Iterator[T],
	pager *templatePager,
	pageSize, limit int,
) *pagerModel[T] {
	m := &pagerModel[T]{
		iter:     iter,
		pager:    pager,
		spinner:  newPagerSpinner(),
		pageSize: pageSize,
		limit:    limit,
	}
	m.spinnerRenderer, _ = NewRenderer(ctx, out)
	m.fetch = func(pageSize, limit, total int) tea.Cmd {
		return func() tea.Msg { return m.doFetch(ctx, pageSize, limit, total) }
	}
	return m
}

// newPagerSpinner builds a spinner matching the one the cmdio package's
// NewSpinner uses, so interactive feedback looks the same everywhere.
func newPagerSpinner() bubblespinner.Model {
	s := bubblespinner.New()
	s.Spinner = bubblespinner.Spinner{
		Frames: []string{"⣾", "⣽", "⣻", "⢿", "⡿", "⣟", "⣯", "⣷"},
		FPS:    time.Second / 5,
	}
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	return s
}

// batchMsg carries the rendered lines from one fetch. count is the number
// of rows fetched, added to m.total in Update. done is true when the
// iterator is exhausted or the limit is reached.
type batchMsg struct {
	lines []string
	count int
	done  bool
	err   error
}

// pagePrintedMsg follows a page's print in the same tea.Sequence, so
// when Update sees it the page's lines are already queued for output.
type pagePrintedMsg struct{}

func (m *pagerModel[T]) Init() tea.Cmd {
	m.fetching = true
	return tea.Batch(m.fetch(m.pageSize, m.limit, m.total), m.spinner.Tick)
}

// doFetch reads one page from the iterator and renders it into lines.
// It runs off the update loop so a slow network fetch doesn't stall
// key handling. The paging state is passed in rather than read off the
// model: bubbletea runs this on its own goroutine concurrently with
// Update, so it must not touch shared model fields. m.iter and m.pager
// are exempt because only one fetch is ever in flight at a time.
func (m *pagerModel[T]) doFetch(ctx context.Context, pageSize, limit, total int) tea.Msg {
	buf := make([]any, 0, pageSize)
	done := false
	for len(buf) < pageSize {
		if limit > 0 && total+len(buf) >= limit {
			done = true
			break
		}
		if !m.iter.HasNext(ctx) {
			done = true
			break
		}
		n, err := m.iter.Next(ctx)
		if err != nil {
			return batchMsg{err: err}
		}
		buf = append(buf, n)
	}
	lines, err := m.pager.flushLines(buf)
	if err != nil {
		return batchMsg{err: err}
	}
	// The loop exits on len(buf) == pageSize before re-checking the limit,
	// so a page that lands exactly on the limit leaves done false. Re-check
	// here to avoid scheduling one more (empty) fetch on drain/advance.
	done = done || (limit > 0 && total+len(buf) >= limit)
	return batchMsg{lines: lines, count: len(buf), done: done}
}

func (m *pagerModel[T]) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.pageSize = max(msg.Height-pagerViewOverhead, pagerMinPageSize)
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case bubblespinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case batchMsg:
		m.fetching = false
		if m.quitting {
			return m, nil
		}
		if msg.err != nil {
			m.err = msg.err
			return m, tea.Quit
		}
		m.total += msg.count
		m.hasPrinted = true
		// tea.Sequence delivers each cmd's message before running the next,
		// so what follows the prints in the same Sequence lands after the
		// page is queued for output.
		cmds := m.printPage(msg.lines)
		if msg.done {
			m.iterDone = true
			return m, tea.Sequence(append(cmds, tea.Quit)...)
		}
		m.printing = true
		return m, tea.Sequence(append(cmds, func() tea.Msg { return pagePrintedMsg{} })...)

	case pagePrintedMsg:
		m.printing = false
		switch {
		case m.quitPending:
			m.quitting = true
			return m, tea.Quit
		case m.drainAll && !m.iterDone && m.err == nil:
			m.fetching = true
			return m, m.fetch(m.pageSize, m.limit, m.total)
		}
		return m, nil

	}

	if in, ok := teainput.Decode(msg); ok && !in.Paste {
		if m.iterDone {
			return m, nil
		}
		return m.handleKey(in.Key)
	}
	return m, nil
}

// printPage returns the prints for a page's lines, split so that none is
// taller than the screen above the view. Bubble Tea makes room for a print by
// scrolling it in and then inserting lines above the view, so a print taller
// than that pushes the view off the screen, where it is not drawn again. The
// first page is fetched before the terminal's height is known and can be
// taller. With the height unknown, the page is one print.
//
// Bubble Tea 2.3.0 keeps the view whole itself (charmbracelet/bubbletea#1920),
// so the split and the start size (teaStartSize) can go once the module is on
// 2.3.0 or later.
func (m *pagerModel[T]) printPage(lines []string) []tea.Cmd {
	if len(lines) == 0 {
		return nil
	}
	// The view is the prompt while a page prints, and it wraps on a narrow terminal.
	room := max(m.height-max(m.screenRows(pagerPromptText), pagerViewOverhead), 1)
	var cmds []tea.Cmd
	start, rows := 0, 0
	for i, line := range lines {
		n := m.screenRows(line)
		if m.height > 0 && i > start && rows+n > room {
			cmds = append(cmds, tea.Println(strings.Join(lines[start:i], "\n")))
			start, rows = i, 0
		}
		rows += n
	}
	return append(cmds, tea.Println(strings.Join(lines[start:], "\n")))
}

// screenRows is the number of screen rows line takes once it wraps. Bubble
// Tea measures with grapheme widths only once the terminal enables Unicode core
// mode, and with wcwidth before, so this takes the wider of the two: counting a
// row too many only splits the page once more.
func (m *pagerModel[T]) screenRows(line string) int {
	if m.width <= 0 {
		return 1
	}
	width := max(ansi.StringWidth(line), ansi.StringWidthWc(line))
	return max((width+m.width-1)/m.width, 1)
}

func (m *pagerModel[T]) handleKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "enter":
		return m, m.startDrain()
	case "esc", "alt+esc", "ctrl+c", "q", "Q": // two quick Esc presses arrive as Alt+Esc
		return m, m.quit()
	case "space":
		return m, m.startAdvance()
	}
	return m, nil
}

// quit waits for a pending page print so its rows are not dropped.
func (m *pagerModel[T]) quit() tea.Cmd {
	if m.printing {
		m.quitPending = true
		return nil
	}
	m.quitting = true
	return tea.Quit
}

func (m *pagerModel[T]) startAdvance() tea.Cmd {
	if m.drainAll || m.fetching || m.printing {
		return nil
	}
	m.fetching = true
	return m.fetch(m.pageSize, m.limit, m.total)
}

func (m *pagerModel[T]) startDrain() tea.Cmd {
	if m.drainAll {
		return nil
	}
	m.drainAll = true
	// If a fetch or a page print is pending, its pagePrintedMsg will see
	// drainAll and chain the next fetch. Otherwise kick one off here.
	if m.fetching || m.printing {
		return nil
	}
	m.fetching = true
	return m.fetch(m.pageSize, m.limit, m.total)
}

func (m *pagerModel[T]) View() tea.View { return tea.NewView(m.render()) }

func (m *pagerModel[T]) render() string {
	switch {
	case m.iterDone || m.err != nil:
		return ""
	case m.fetching:
		return m.spinnerRenderer.Render(m.spinner.View()) + " " + pagerLoadingText
	case m.drainAll || !m.hasPrinted:
		return ""
	default:
		return pagerPromptText
	}
}

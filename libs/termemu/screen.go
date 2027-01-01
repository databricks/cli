package termemu

import (
	"bytes"
	"image/color"
	"io"
	"os"
	"strconv"
	"sync"
	"unicode/utf8"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

// maxScrollback bounds the scrollback kept per screen. Test programs produce
// far less output than this; the bound only keeps a runaway program from
// growing memory without limit.
const maxScrollback = 10000

// Screen is a concurrency-safe terminal screen. Bytes the program writes go in
// through Write; the answers the terminal owes the program (cursor position,
// color queries) come out through the writer given to WithReplies.
//
// A Screen holds two goroutines for replies and one for subscribers until it is
// closed, so every Screen must be closed when the program is done with it.
type Screen struct {
	// writeMu orders Writes across the raw log and the grid, so two writers reach
	// both in the same order. It is held across the log write, which may block, and
	// mu is taken only after it, so Snapshot and Resize never wait on the log.
	writeMu sync.Mutex
	mu      sync.Mutex

	emu        *cvt.Emulator
	cols, rows int
	gen        uint64
	// tok is the escape decoder state after the bytes already handed to emu.
	tok escState
	// repeatChar is the last ASCII character printed, which REP repeats. It is the
	// one cvt keeps, and RIS clears it.
	repeatChar byte
	// esc is an escape or CSI sequence whose final byte has not arrived. It is held
	// rather than handed to the emulator, so that the sequence is classified whole
	// however the reads split it, as an escape that started in an earlier read is not.
	esc []byte
	// last is the grapheme most recently committed to emu, while nothing else
	// has been written since. A mark that arrives next still joins it.
	last lastCell
	// held is a trailing printable grapheme that waits for the next write, see
	// Write.
	held   []byte
	closed bool
	// boundary is the generation at the last frame boundary, see markBoundary.
	boundary uint64

	// insert, autoWrap and wrapPending mirror the cvt state that commitCluster
	// needs to place a grapheme, see modeChanged and commitCluster.
	// leftRightMargins mirrors the mode that makes CSI s set the margins, see
	// registerWrapHandlers.
	insert           bool
	autoWrap         bool
	wrapPending      bool
	leftRightMargins bool

	subs    map[int]func()
	nextSub int
	// wake holds at most one pending notification; a full channel means one is
	// already queued, which is what coalesces bursts of writes.
	wake chan struct{}
	done chan struct{}

	replies *replyPump

	// rawLog receives every byte handed to Write, see WithRawLog.
	rawLog io.Writer
	// lfMapping makes a line feed outside a control string reach the emulator as
	// CR LF, see WithLFMapping.
	lfMapping bool
	// scratch is the emulator Preview projects the held run on. It is built on
	// first use and reused, so a preview costs a copy of the grid, not an
	// emulator.
	scratch *cvt.Emulator
}

// ScreenOption configures a Screen in NewScreen.
type ScreenOption func(*screenOptions)

type screenOptions struct {
	replies   io.Writer
	rawLog    io.Writer
	lfMapping bool
	// fg and bg are nil unless WithDefaultColors set them, so the emulator keeps its own defaults.
	fg, bg color.Color
}

// WithDefaultColors sets the foreground and background that the screen reports
// for OSC 10 and 11 queries, and the colors of cells that have none of their own.
// Without it the screen is a dark terminal, white on black, so a program that asks
// sees a dark background.
func WithDefaultColors(fg, bg color.Color) ScreenOption {
	return func(o *screenOptions) { o.fg, o.bg = fg, bg }
}

// WithReplies sets where the terminal's answers to queries go, such as DSR 6
// cursor position reports and OSC 10/11 color reports. The default is
// io.Discard. Screen drains the answers itself, so Write never blocks on w.
func WithReplies(w io.Writer) ScreenOption {
	return func(o *screenOptions) { o.replies = w }
}

// WithRawLog sets a writer that receives a copy of every byte passed to Write,
// before the screen reads it, so it holds the program's output as the program
// wrote it, escape sequences included. The copy is made on the caller's goroutine,
// outside the screen's lock, so a slow log delays the caller of Write but not
// Snapshot or Resize. The log keeps receiving bytes after Close, so a caller that
// closes the screen early still has every byte.
//
// The log's write error is ignored, so a failing log cannot stop the screen.
// The only log in this repo is a termemu.Tail or a buffer, which never fail. The
// log must not retain the slice it is given, as io.Writer requires.
func WithRawLog(w io.Writer) ScreenOption {
	return func(o *screenOptions) { o.rawLog = w }
}

// WithLFMapping makes a line feed reach the emulator as CR LF, so the column
// returns to 0 as it does on a terminal in cooked mode. The mapping belongs to
// the screen rather than to a mode the program sets, so a program that resets
// LNM (CSI 20 l) or does a full reset (ESC c) keeps it. A line feed inside a
// control string is passed as it arrives, since its payload is not text the
// terminal draws. The raw log still records the bytes the program wrote.
func WithLFMapping() ScreenOption {
	return func(o *screenOptions) { o.lfMapping = true }
}

// NewScreen returns a blank screen of cols by rows cells.
func NewScreen(cols, rows int, opts ...ScreenOption) *Screen {
	o := screenOptions{replies: io.Discard}
	for _, opt := range opts {
		opt(&o)
	}
	emu := cvt.NewEmulator(cols, rows)
	emu.SetScrollbackSize(maxScrollback)
	if o.fg != nil {
		emu.SetDefaultForegroundColor(o.fg)
	}
	if o.bg != nil {
		emu.SetDefaultBackgroundColor(o.bg)
	}
	s := &Screen{
		emu:       emu,
		cols:      cols,
		rows:      rows,
		subs:      make(map[int]func()),
		wake:      make(chan struct{}, 1),
		done:      make(chan struct{}),
		replies:   newReplyPump(emu, o.replies),
		rawLog:    o.rawLog,
		lfMapping: o.lfMapping,
	}
	// cvt reports each mode a program sets or resets, and RIS reports autowrap and
	// left-right margin mode, so the screen follows those and insert mode through
	// the callbacks rather than parsing the mode parameters.
	s.autoWrap = true
	emu.SetCallbacks(cvt.Callbacks{
		EnableMode:  func(m ansi.Mode) { s.modeChanged(m, true) },
		DisableMode: func(m ansi.Mode) { s.modeChanged(m, false) },
		// Entering the alternate screen moves the cursor to the origin, which cvt
		// does by way of a cursor move, so it clears a pending wrap. Leaving it
		// does not move the cursor.
		AltScreen: func(on bool) {
			if on {
				s.wrapPending = false
			}
		},
	})
	// RIS resets cvt's modes without reporting IRM, so the screen clears its copy
	// here. The handler returns false, so cvt still runs its own reset.
	emu.RegisterEscHandler('c', func() bool {
		s.insert, s.wrapPending, s.repeatChar = false, false, 0
		return false
	})
	s.registerWrapHandlers()
	go s.dispatch()
	return s
}

// modeChanged records a mode that cvt has set or reset. cvt calls it from
// inside Write, under s.mu, so it only stores the flag.
func (s *Screen) modeChanged(m ansi.Mode, on bool) {
	switch m {
	case ansi.ModeInsertReplace:
		s.insert = on
	case ansi.ModeAutoWrap:
		s.autoWrap = on
	case ansi.ModeLeftRightMargin:
		s.leftRightMargins = on
	}
}

// Write feeds program output to the screen. It always consumes all of p and
// never waits for a reply to be read. Write returns an error after Close.
// Bytes given to a Write after Close still reach the raw log, see WithRawLog.
//
// A trailing printable grapheme is held back until the next Write, Flush,
// Resize or Close, and Snapshot does not commit it. The emulator ends each of
// its own writes by flushing the grapheme it is building, so without the
// hold-back a combining mark in the next chunk would start a new cell. Escape
// sequences are never held, because a query must be answered as soon as its
// final byte arrives.
func (s *Screen) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.rawLog != nil && len(p) > 0 {
		// The error is ignored: see WithRawLog for why the log cannot fail here.
		_, _ = s.rawLog.Write(p)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, os.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	s.writeLocked(p)
	s.gen++
	s.markBoundary()
	// Queued under the lock, so Close cannot close done between the change and
	// its notification, which would drop the notification.
	s.notify()
	return len(p), nil
}

// markBoundary makes the current generation a frame boundary when the stream ends
// outside every escape sequence, control string and UTF-8 sequence. A held run is
// complete text there, so it is a whole frame. It stays held: committing it here
// would split a grapheme that the program's next write completes. The caller holds
// s.mu.
func (s *Screen) markBoundary() {
	if len(s.esc) == 0 && s.tok.state == ansi.NormalState && completeUTF8Len(s.held) == len(s.held) {
		s.boundary = s.gen
	}
}

// escState is the escape decoder's state between writes. ansi.DecodeSequence
// ends an OSC at BEL only when the OSC's introducer is among the bytes it is
// given, so a write that starts inside an OSC reads the BEL as text. osc records
// that the state is inside an OSC, so BEL still ends it.
type escState struct {
	state byte
	osc   bool
}

// decodeEsc returns the first token of b, read from state e, with the state
// after it. A token is one escape or control sequence, or one printable grapheme,
// as ansi.DecodeSequence reads it.
func decodeEsc(b []byte, e escState) (seq []byte, n int, next escState) {
	// A token that is or starts an OSC ends at its first BEL. The decoder would
	// read past that BEL, so the slice is cut there and the BEL is a token of its own.
	inOSC := e.state == ansi.StringState && e.osc
	if inOSC || oscIntroduced(e.state, b) {
		if i := bytes.IndexByte(b, ansi.BEL); inOSC && i == 0 {
			return b[:1], 1, escState{}
		} else if i > 0 {
			b = b[:i]
		}
	}
	seq, _, n, st := ansi.DecodeSequence(b, e.state, nil)
	next = escState{state: st}
	if st == ansi.StringState && (inOSC || oscIntroduced(e.state, b)) {
		next.osc = true
	}
	return seq, n, next
}

// oscIntroduced reports whether b, read from state, completes the introducer of
// an OSC: ESC ] or the C1 byte in ground state, or the ] that follows an ESC a
// write ended with.
func oscIntroduced(state byte, b []byte) bool {
	switch state {
	case ansi.NormalState:
		return len(b) > 0 && (b[0] == 0x9d || len(b) > 1 && b[0] == ansi.ESC && b[1] == ']')
	case ansi.EscapeState:
		return len(b) > 0 && b[0] == ']'
	}
	return false
}

// holdBack splits buf into the part the emulator can take now and a trailing
// printable grapheme to keep until more input arrives. It also returns the
// escape decoder state at the split point.
//
// An incomplete UTF-8 rune at the end is tokenized as nothing: it may complete
// into a combining mark for the grapheme before it, so that grapheme is held
// together with it.
func holdBack(buf []byte, tok escState) (int, escState) {
	complete := completeUTF8Len(buf)
	last, lastTok := 0, tok
	lastPrintable := false
	for i := 0; i < complete; {
		before := tok
		seq, n, next := decodeEsc(buf[i:complete], tok)
		// Bytes that finish an escape sequence look like text to the decoder
		// but are not; only text read in ground state may be held.
		lastPrintable = before.state == ansi.NormalState && printable(seq)
		if lastPrintable {
			// DecodeSequence returns a lone ASCII byte even when a combining mark
			// follows, so the cluster is asked for directly.
			cluster, _ := ansi.FirstGraphemeCluster(buf[i:complete], ansi.GraphemeWidth)
			n = len(cluster)
		}
		last, lastTok = i, before
		tok = next
		i += n
	}
	if lastPrintable {
		return last, lastTok
	}
	return complete, tok
}

// maxHeldEscape bounds an escape sequence that waits for its final byte. A longer
// one goes to the emulator as it arrives, as it did before sequences were held.
const maxHeldEscape = 4 << 10

// writeLocked is Write under s.mu, for a non-empty p. The bytes the screen does
// not commit yet are, in order, an escape sequence still waiting for its final
// byte (esc) or a trailing printable grapheme (held), never both: a grapheme is
// text, and text followed by an escape is committed before the escape starts.
func (s *Screen) writeLocked(p []byte) {
	buf := append(append(s.esc, s.held...), p...)
	s.esc, s.held = nil, nil
	if start := escStart(buf, s.tok); start < len(buf) && len(buf)-start <= maxHeldEscape {
		s.tok = s.commitTokens(buf[:start], s.tok)
		s.esc = append([]byte(nil), buf[start:]...)
		return
	}
	buf = s.extendLast(buf)
	cut, tok := holdBack(buf, s.tok)
	if cut > 0 {
		s.last = lastCell{}
	}
	s.commitTokens(buf[:cut], s.tok)
	s.held = append([]byte(nil), buf[cut:]...)
	s.tok = tok
}

// escStart returns the offset in buf where the escape sequence that buf ends in
// starts, or len(buf) when buf does not end in one. A control string is not an
// escape sequence here: its payload is never classified, so it is passed on
// as it arrives, and only the ESC that may end it is held.
func escStart(buf []byte, tok escState) int {
	complete := completeUTF8Len(buf)
	start := len(buf)
	for i := 0; i < complete; {
		before := tok
		_, n, next := decodeEsc(buf[i:complete], tok)
		if midEscape(next.state) {
			if !midEscape(before.state) {
				start = i
			}
		} else {
			start = len(buf)
		}
		tok = next
		i += n
	}
	return start
}

// midEscape reports whether the decoder state is inside an escape or CSI
// sequence whose final byte has not arrived. A control string is StringState.
func midEscape(state byte) bool {
	return state != ansi.NormalState && state != ansi.StringState
}

// lastClusterStart returns the offset of the last grapheme cluster of b, or 0
// when b holds one cluster.
func lastClusterStart(b []byte) int {
	last := 0
	for i := 0; i < len(b); {
		cluster, _ := ansi.FirstGraphemeCluster(b[i:], ansi.GraphemeWidth)
		if len(cluster) == 0 {
			break
		}
		last = i
		i += len(cluster)
	}
	return last
}

// commitTokens writes buf, which the decoder reads from state tok, to the
// emulator. Each printable run is written as one piece, and each escape or
// control is written as it arrives. It returns the decoder state at the end of
// buf.
func (s *Screen) commitTokens(buf []byte, tok escState) escState {
	var run []byte
	for i := 0; i < len(buf); {
		before := tok
		seq, n, next := decodeEsc(buf[i:], tok)
		tokBytes := buf[i : i+n]
		if before.state == ansi.NormalState && printable(seq) {
			run = append(run, tokBytes...)
		} else {
			s.commitRun(run)
			run = run[:0]
			if n, ok := repeatCount(tokBytes); ok {
				s.repeatLast(n)
			} else {
				// Output after an escape or control does not continue the last grapheme.
				s.last = lastCell{}
				if s.isMappedLineFeed(before, tokBytes) {
					// CR clears a pending wrap, as the line feed it replaces does.
					s.wrapPending = false
					_, _ = s.emu.Write([]byte("\r\n"))
				} else {
					if clearsWrapPending(before, tokBytes) {
						s.wrapPending = false
					}
					_, _ = s.emu.Write(tokBytes)
				}
			}
		}
		tok = next
		i += n
	}
	s.commitRun(run)
	return tok
}

// isMappedLineFeed reports whether tok, read from state before, is a line feed
// that WithLFMapping turns into CR LF. The state decides, not the token alone:
// a line feed inside a control string is payload, not a control.
func (s *Screen) isMappedLineFeed(before escState, tok []byte) bool {
	return s.lfMapping && before.state != ansi.StringState && len(tok) == 1 && tok[0] == ansi.LF
}

// repeatCount returns the count of tok when it is a REP sequence, CSI Pn b, and
// reports whether it is one. A missing count is 1 and an explicit 0 repeats
// nothing, as cvt reads the parameter. A private or intermediate byte in the
// parameter makes the sequence something else.
func repeatCount(tok []byte) (int, bool) {
	var body []byte
	switch {
	case len(tok) >= 3 && tok[0] == ansi.ESC && tok[1] == '[':
		body = tok[2:]
	case len(tok) >= 2 && tok[0] == 0x9b:
		body = tok[1:]
	default:
		return 0, false
	}
	if len(body) == 0 || body[len(body)-1] != 'b' {
		return 0, false
	}
	first := body[:len(body)-1]
	if i := bytes.IndexByte(first, ';'); i >= 0 {
		first = first[:i]
	}
	if len(first) == 0 {
		return 1, true
	}
	for _, c := range first {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(string(first))
	if err != nil {
		return 0, false
	}
	return n, true
}

// repeatLast prints the last ASCII character n more times, as REP does. Each
// repeat goes through commitCluster, so insert mode and the wrap treat it as a
// typed character. cvt would print the repeats by overwriting, which is wrong in
// insert mode.
func (s *Screen) repeatLast(n int) {
	if s.repeatChar == 0 {
		return
	}
	for range n {
		s.last = s.commitCluster([]byte{s.repeatChar})
	}
}

// commitRun writes one printable run. The run's last grapheme is remembered, as
// flushHeld does, so a combining mark that arrives after a flush joins it. A run
// that continues the last committed grapheme joins it first.
func (s *Screen) commitRun(run []byte) {
	if len(run) == 0 {
		return
	}
	out := s.extendLast(run)
	if len(out) == 0 {
		return
	}
	cut := lastClusterStart(out)
	s.writeClusters(out[:cut])
	s.last = s.commitCluster(out[cut:])
}

// writeClusters writes all but the last grapheme of a run. Each grapheme goes
// through commitCluster, so the wrap mirror sees every cell that is printed.
func (s *Screen) writeClusters(p []byte) {
	for len(p) > 0 {
		cluster, _ := ansi.FirstGraphemeCluster(p, ansi.GraphemeWidth)
		if len(cluster) == 0 {
			_, _ = s.emu.Write(p)
			return
		}
		s.commitCluster(cluster)
		p = p[len(cluster):]
	}
}

// Flush commits the held grapheme, so that Snapshot shows it. A caller calls it
// once the program's output has been idle, because nothing else commits a
// trailing grapheme that no later byte ends. Committing it is what makes it
// visible; a combining mark that arrives after a Flush still joins its base
// (extendLast).
// A Flush that commits something bumps the generation and notifies subscribers.
// Flush after Close does nothing.
func (s *Screen) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flushLocked() {
		s.notify()
	}
}

// FlushSnapshot is Flush followed by Snapshot, done under one lock. A write that
// lands between the two would otherwise be missing from the snapshot, or the
// snapshot would show a frame that no caller saw committed.
//
// The scrollback is a bool here, unlike the Observe pair, because the tape runner
// passes its --all flag straight through. Both spellings stay so that caller does
// not branch.
func (s *Screen) FlushSnapshot(withScrollback bool) *Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flushLocked() {
		s.notify()
	}
	return s.snapshotLocked(withScrollback)
}

// flushLocked commits the held grapheme and reports whether it committed
// anything. The caller holds s.mu. A flush keeps an incomplete UTF-8 sequence
// held, so it can consume nothing; that is not a change, and bumping the
// generation for it would make the observer see changes that never arrive.
func (s *Screen) flushLocked() bool {
	if s.closed || len(s.held) == 0 {
		return false
	}
	held := len(s.held)
	s.flushHeld()
	if len(s.held) == held {
		return false
	}
	s.gen++
	s.markBoundary()
	return true
}

// Observe returns the committed frame and whether a Flush would commit text that
// the frame does not show yet. Both are read under one lock, so the pending flag
// describes the generation of the frame. Reading Snapshot and pending separately
// lets a Write, Flush or Resize land between the two, and a caller that compares
// frames cannot then tell whether the screen changed in between.
func (s *Screen) Observe() (snap *Snapshot, pending bool) {
	return s.observe(false)
}

// ObserveWithScrollback is Observe with the scrollback, as SnapshotWithScrollback
// is to Snapshot.
func (s *Screen) ObserveWithScrollback() (snap *Snapshot, pending bool) {
	return s.observe(true)
}

func (s *Screen) observe(withScrollback bool) (*Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(withScrollback), s.pendingLocked()
}

// pending reports whether a Flush would commit text that Snapshot does not show
// yet. A frame observed while pending lacks part of what the program has written,
// so the caller waits for the flush rather than reading that frame. An incomplete
// UTF-8 sequence is not pending: a flush leaves it held until its bytes arrive.
// Observe returns the same flag together with a frame read under one lock.
func (s *Screen) pending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingLocked()
}

// pendingLocked is pending for a caller that holds s.mu. A Flush commits the
// complete part of the held bytes, so the bytes are pending only if that part is
// not empty; an incomplete sequence waits for its remaining bytes on either path.
func (s *Screen) pendingLocked() bool {
	if s.closed || len(s.held) == 0 {
		return false
	}
	return completeUTF8Len(s.held) > 0
}

// printable reports whether seq is text rather than a control or escape
// sequence. Bytes 0x80 to 0x9f are C1 controls in the byte form x/ansi uses.
func printable(seq []byte) bool {
	if len(seq) == 0 {
		return false
	}
	c := seq[0]
	return c >= 0x20 && c != 0x7f && (c < 0x80 || c >= 0xa0)
}

// lastCell locates a committed grapheme so that combining marks arriving after
// it can be appended to its cell.
type lastCell struct {
	ok      bool
	x, y    int
	width   int
	content string
}

// flushHeld commits the held grapheme to the emulator. A trailing incomplete
// UTF-8 sequence stays held until its remaining bytes arrive.
func (s *Screen) flushHeld() {
	n := completeUTF8Len(s.held)
	if n == 0 {
		return
	}
	s.last = s.commitCluster(s.held[:n])
	s.held = append([]byte(nil), s.held[n:]...)
}

// commitCluster writes cluster to the emulator and returns the cell it landed
// in, so a mark that arrives next can join it. The cluster lands where the cursor
// is after the wrap the screen owes, or with autowrap off where cvt moves a wide
// glyph that does not fit, so the cell is known without searching the row: a
// search by content would match an earlier cell with the same text.
func (s *Screen) commitCluster(cluster []byte) lastCell {
	_, width := ansi.FirstGraphemeCluster(cluster, ansi.GraphemeWidth)
	if len(cluster) == 1 && cluster[0] >= 0x20 && cluster[0] < 0x7f {
		// cvt repeats the last ASCII character it printed, which is what REP uses.
		s.repeatChar = cluster[0]
	}
	if s.autoWrap && s.wrapPending {
		s.wrapLine()
	}
	s.wrapForWidth(width)
	if s.insert {
		s.openCells(width)
	}
	at := s.emu.CursorPosition()
	if !s.autoWrap && at.X < s.cols && at.X+width > s.cols {
		// cvt puts the glyph in the last cells of the row instead.
		at.X = max(0, s.cols-width)
	}
	_, _ = s.emu.Write(cluster)
	// A wrap is pending when the cluster's last column is the right margin, so a
	// wide glyph that fills the last two columns leaves one too, and cvt counts a
	// cluster of zero width as one column. cvt does not expose its pending wrap,
	// so the screen keeps its own copy.
	s.wrapPending = s.autoWrap && at.X+max(width, 1) >= s.cols
	cell := s.emu.CellAt(at.X, at.Y)
	if cell == nil || cell.Content != string(cluster) || cell.Width != width {
		return lastCell{}
	}
	return lastCell{ok: true, x: at.X, y: at.Y, width: cell.Width, content: cell.Content}
}

// wrapForWidth moves a grapheme of the given width to the next row when it does
// not fit in the columns left, as xterm does. cvt wraps it only as it prints it,
// so the screen wraps first, with or without insert mode: an insert then shifts
// the row the grapheme lands on, and commitCluster knows the cell it lands in.
func (s *Screen) wrapForWidth(width int) {
	if s.autoWrap && width > 0 && s.emu.CursorPosition().X+width > s.cols {
		s.wrapLine()
	}
}

// openCells makes room for a grapheme of the given width before it is written,
// as insert mode asks: the cells at the cursor move right. The move is done by
// cvt, which handles ICH; the screen only sends it. The wrap for a grapheme that
// does not fit is done by wrapForWidth before this.
func (s *Screen) openCells(width int) {
	if width <= 0 {
		return
	}
	pos := s.emu.CursorPosition()
	glyphs := s.wideGlyphsFrom(pos.X, pos.Y)
	_, _ = s.emu.Write([]byte(ansi.InsertCharacter(width)))
	s.restoreWideGlyphs(pos.X, pos.Y, width, glyphs)
}

// wideGlyph is a double-width glyph and the column of its first cell.
type wideGlyph struct {
	x       int
	content string
}

// wideGlyphsFrom returns the double-width glyphs that start at or after column x
// of row y. An insert moves them, and cvt's clean-up can lose one of them.
func (s *Screen) wideGlyphsFrom(x, y int) []wideGlyph {
	var glyphs []wideGlyph
	for c := x; c < s.cols; c++ {
		if cell := s.emu.CellAt(c, y); cell != nil && cell.Width == 2 {
			glyphs = append(glyphs, wideGlyph{x: c, content: cell.Content})
		}
	}
	return glyphs
}

// restoreWideGlyphs prints again each glyph that an insert of the given width
// moved and that cvt's clean-up left without its lead. cvt clears the cell a
// lead is moved into when the insert overwrites the cell the lead came from, so
// the glyph is restored at its new column. The cursor then goes back to column x,
// where the inserted grapheme is written. Cursor addressing is absolute, so the
// rows of a margin or origin mode are not applied to it.
func (s *Screen) restoreWideGlyphs(x, y, width int, glyphs []wideGlyph) {
	for _, g := range glyphs {
		moved := g.x + width
		if moved+2 > s.cols {
			// The glyph is pushed off the right margin and is lost, as in xterm.
			continue
		}
		if cell := s.emu.CellAt(moved, y); cell != nil && cell.Width == 2 && cell.Content == g.content {
			continue
		}
		_, _ = s.emu.Write([]byte(ansi.CursorHorizontalAbsolute(moved + 1)))
		_, _ = s.emu.Write([]byte(g.content))
	}
	if len(glyphs) > 0 {
		_, _ = s.emu.Write([]byte(ansi.CursorHorizontalAbsolute(x + 1)))
	}
}

// wrapLine moves the cursor to column 0 of the next row, as cvt does when a
// grapheme is printed with a pending wrap. It is the index, which scrolls at the
// bottom margin, and then an absolute column. CR is not used: under origin mode
// it moves the cursor to the top margin again, and the row here is already
// absolute, so the wrap would land a row too low.
func (s *Screen) wrapLine() {
	_, _ = s.emu.Write([]byte("\x1bD" + ansi.CursorHorizontalAbsolute(1)))
	s.wrapPending = false
}

// clearsWrapPending reports whether tok, which the decoder reads from before, is
// one of the controls cvt clears a pending wrap on: BS, LF, VT, FF, CR and IND.
// cvt takes no handler for a control, so the screen reads them here. The escape
// sequences that clear it are the handlers registerWrapHandlers adds.
func clearsWrapPending(before escState, tok []byte) bool {
	if before.state != ansi.NormalState || len(tok) != 1 {
		return false
	}
	switch tok[0] {
	case ansi.BS, ansi.LF, ansi.VT, ansi.FF, ansi.CR, ansi.IND:
		return true
	}
	return false
}

// registerWrapHandlers makes the screen clear its copy of the pending wrap on
// the escape sequences cvt clears its own on: IND, and the CSI cursor moves,
// ECH, EL 0, DECSTBM and DECSLRM. Every other sequence keeps it, one cvt does not
// handle included. cvt finds a handler by the command's prefix, intermediate and
// final byte, so DECSCUSR (CSI 2 SP q) runs none of these, and the EL handler
// reads its parameter, so EL 1 and EL 2 keep the wrap. Each handler returns false,
// so cvt still runs its own. RIS and entering the alternate screen clear the copy
// in NewScreen.
func (s *Screen) registerWrapHandlers() {
	s.emu.RegisterEscHandler('D', s.clearWrap)
	// The tabs CHT and CBT move the cursor too, but cvt keeps the wrap for them.
	for _, final := range "ABCDEFGHX`adef" {
		s.emu.RegisterCsiHandler(int(final), func(ansi.Params) bool { return s.clearWrap() })
	}
	s.emu.RegisterCsiHandler('K', func(params ansi.Params) bool {
		// EL 0 erases with ECH, which clears the wrap; EL 1 and EL 2 keep it.
		if n, _, _ := params.Param(0, 0); n == 0 {
			s.clearWrap()
		}
		return false
	})
	// DECSTBM and DECSLRM home the cursor, unless cvt rejects their margins.
	s.emu.RegisterCsiHandler('r', func(params ansi.Params) bool {
		if top, bottom := marginParams(params, s.rows); top < bottom {
			s.clearWrap()
		}
		return false
	})
	s.emu.RegisterCsiHandler('s', func(params ansi.Params) bool {
		// CSI s is DECSLRM only in left-right margin mode; otherwise it saves the
		// cursor and keeps the wrap.
		if left, right := marginParams(params, s.cols); s.leftRightMargins && left < right {
			s.clearWrap()
		}
		return false
	})
}

// clearWrap clears the screen's copy of the pending wrap. It returns false, so
// cvt still runs its own handler.
func (s *Screen) clearWrap() bool {
	s.wrapPending = false
	return false
}

// marginParams reads the two margins of DECSTBM or DECSLRM as cvt does: the
// first is at least 1, and a second that is missing or outside 1 to size is size.
func marginParams(params ansi.Params, size int) (first, second int) {
	first, _, _ = params.Param(0, 1)
	second, _, _ = params.Param(1, size)
	if second < 1 || second > size {
		second = size
	}
	return max(first, 1), second
}

// extendLast appends to the last committed grapheme any leading bytes of buf
// that continue it, and returns the bytes that are left. Bytes that cannot yet
// be classified (an incomplete UTF-8 rune at the end) keep the grapheme open.
//
// Each mark re-derives the whole cluster from its base, so n marks on one base
// cost O(n^2) bytes. Terminal output does not stack marks that deep, so the
// cost is not capped.
//
// A change of width is not applied. A wider grapheme needs a continuation cell
// that cannot be placed without moving the cursor, so the grapheme is closed and
// the bytes go to the emulator as they are. A mark that arrives alone then, such
// as U+FE0F after a flush of its base, is zero width on its own, and the emulator
// drops it. A mark in the same write as its base joins the base, so the split and
// unsplit results differ. TestScreenWidthChangingMarkAfterFlush pins both.
func (s *Screen) extendLast(buf []byte) []byte {
	if !s.last.ok {
		return buf
	}
	cut := completeUTF8Len(buf)
	if cut == 0 {
		return buf
	}
	base := []byte(s.last.content)
	cluster, width := ansi.FirstGraphemeCluster(append(append([]byte(nil), base...), buf[:cut]...), ansi.GraphemeWidth)
	m := len(cluster) - len(base)
	if m <= 0 || string(cluster[:len(base)]) != s.last.content || width != s.last.width {
		s.last = lastCell{}
		return buf
	}
	cell := s.emu.CellAt(s.last.x, s.last.y)
	cell.Content = string(cluster)
	s.last.content = cell.Content
	if m < cut {
		// The next cluster starts inside buf, so this one is final.
		s.last = lastCell{}
	}
	return buf[m:]
}

// completeUTF8Len returns the length of the prefix of p that does not end in
// an incomplete UTF-8 sequence.
func completeUTF8Len(p []byte) int {
	for i := 1; i <= utf8.UTFMax && i <= len(p); i++ {
		if utf8.RuneStart(p[len(p)-i]) {
			if utf8.FullRune(p[len(p)-i:]) {
				return len(p)
			}
			return len(p) - i
		}
	}
	return len(p)
}

// Resize changes the screen size. Content is kept where it fits, as the
// emulator does on a terminal resize.
//
// Resize does nothing after Close.
func (s *Screen) Resize(cols, rows int) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// The held text was written before the resize in program order, so it
	// must land on the old screen.
	s.flushHeld()
	// The anchor holds coordinates on the old screen, which a shrink can move
	// or remove. A mark after the resize must not reach for them, so the
	// anchor is cleared on both paths, after any commit above has set it.
	s.last = lastCell{}
	s.wrapPending = false
	s.emu.Resize(cols, rows)
	s.cols, s.rows = cols, rows
	s.gen++
	s.markBoundary()
	s.notify()
	s.mu.Unlock()
}

// Size returns the current number of columns and rows.
func (s *Screen) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

// Generation counts the writes and resizes applied so far. It increases on
// every non-empty Write and every Resize, so it can be used to tell whether a
// Snapshot is newer than the last one a waiter looked at.
func (s *Screen) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// Boundary returns the generation at the last frame boundary: the state after the
// last change that left the stream outside every escape sequence, control string and
// UTF-8 sequence. A boundary can hold text that is not committed, so a reader that
// shows a boundary commits it on a copy (see pipeterm.Session.BoundaryFrame). The
// screen is at a boundary now when Generation equals Boundary.
func (s *Screen) Boundary() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.boundary
}

// Progress returns the generation and the pending flag that Observe returns,
// read under one lock, without copying the grid. A watcher that checks for
// changes on every write uses it, and takes Observe for the frame it judges.
func (s *Screen) Progress() (gen uint64, pending bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen, s.pendingLocked()
}

// Subscribe registers fn to be called after the screen changes, including on
// Resize. The callback contract is described in the package documentation.
// Callbacks run one after another on one goroutine, in no particular order.
// The returned cancel function removes fn; a call that was already in flight
// may still run after cancel returns. On a closed screen nothing will change,
// so fn is not registered and cancel does nothing.
func (s *Screen) Subscribe(fn func()) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return func() {}
	}
	id := s.nextSub
	s.nextSub++
	s.subs[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, id)
	}
}

func (s *Screen) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// dispatch runs the subscribers on one goroutine, outside the screen lock.
// A subscriber that blocks delays later notifications but cannot block Write.
func (s *Screen) dispatch() {
	for {
		select {
		case <-s.wake:
		case <-s.done:
			// Close notifies before it closes done, so a commit it made is still
			// pending here. Deliver it before exiting.
			select {
			case <-s.wake:
			default:
				return
			}
		}
		s.mu.Lock()
		fns := make([]func(), 0, len(s.subs))
		for _, fn := range s.subs {
			fns = append(fns, fn)
		}
		s.mu.Unlock()
		for _, fn := range fns {
			fn()
		}
	}
}

// Snapshot returns a deep copy of the visible grid together with the
// generation it was taken at. It shows the committed screen only and does not
// change it: a grapheme still held shows after Flush.
//
// Flush rule: Snapshot never commits held text. A caller that feeds the screen
// from a byte stream flushes once the stream has been idle, so a trailing prompt
// shows. A caller that writes in-process and then reads calls Flush before
// Snapshot.
func (s *Screen) Snapshot() *Snapshot {
	return s.snapshot(false)
}

// SnapshotWithScrollback is Snapshot plus the scrollback, oldest line first.
func (s *Screen) SnapshotWithScrollback() *Snapshot {
	return s.snapshot(true)
}

// snapshot renders the committed screen only. It never commits the held
// grapheme: committing at an observation would change how a following byte lands
// (a wide grapheme that ends at the margin would be placed differently), so a
// snapshot taken between writes would differ from one taken at the end. The held
// grapheme shows once Flush, a following byte, a Resize or Close commits it.
func (s *Screen) snapshot(withScrollback bool) *Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(withScrollback)
}

// snapshotLocked is snapshot for a caller that holds s.mu.
func (s *Screen) snapshotLocked(withScrollback bool) *Snapshot {
	snap := s.gridSnapshot(s.emu)
	snap.Generation = s.gen
	snap.CursorVisible = !s.emu.CursorHidden()
	snap.AltScreen = s.emu.IsAltScreen()
	if withScrollback {
		snap.Scrollback = scrollbackOf(s.emu)
	}
	return snap
}

// gridSnapshot copies the visible grid and cursor of emu, which has the screen's
// size. The caller sets the generation and the mode flags.
func (s *Screen) gridSnapshot(emu *cvt.Emulator) *Snapshot {
	snap := &Snapshot{
		Cols:  s.cols,
		Rows:  s.rows,
		Cells: make([][]Cell, s.rows),
	}
	for y := range s.rows {
		snap.Cells[y] = make([]Cell, s.cols)
		for x := range s.cols {
			snap.Cells[y][x] = convertCell(emu.CellAt(x, y))
		}
	}
	pos := emu.CursorPosition()
	snap.Cursor = Position{Col: pos.X, Row: pos.Y}
	return snap
}

// scrollbackOf copies the scrollback of emu, oldest line first.
func scrollbackOf(emu *cvt.Emulator) [][]Cell {
	sb := emu.Scrollback()
	if sb == nil {
		return nil
	}
	var lines [][]Cell
	for _, line := range sb.Lines() {
		lines = append(lines, convertLine(line))
	}
	return lines
}

// Preview returns the screen as a commit of its held run would show it, and
// whether the screen is at a frame boundary, read under the same lock. The run
// is drawn on a copy, so the live screen keeps holding it: committing it here
// would split a grapheme that the program's next write completes, such as a
// base and the variation selector that follows it. The copy is taken as Flush
// would commit it, with the same insert and wrap rules, so a reader sees one
// result whichever it asks for.
//
// Preview changes nothing: it does not commit, notify subscribers, write the raw
// log or the replies, or move the generation, which the snapshot reports as the
// live generation. The held run is drawn with the default pen and the default
// character set, since cvt exposes neither to the screen; it commits with the
// live ones. A held character in DEC line drawing (ESC ( 0) therefore shows as
// its ASCII letter until it commits; nothing the CLI draws uses line drawing.
// Scrolling inside a scroll region is not mirrored, so a run held at the bottom
// of a region shows as if it had the whole screen.
func (s *Screen) Preview(withScrollback bool) (*Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	atBoundary := s.gen == s.boundary
	if s.pendingLocked() {
		return s.projectLocked(withScrollback), atBoundary
	}
	return s.snapshotLocked(withScrollback), atBoundary
}

// projectLocked is Preview for a run that is pending. The run goes through
// commitCluster, the code Flush uses, on a Screen value that has no goroutines
// and shares the emulator only for the duration of the call. The caller holds s.mu.
func (s *Screen) projectLocked(withScrollback bool) *Snapshot {
	emu := s.scratchLocked()
	// The grid is copied onto a cleared screen, lead cells only. Setting a wide
	// glyph's lead fills its placeholder cells, and setting a placeholder clears the
	// lead it belongs to, so a placeholder copied after its lead would drop the glyph.
	_, _ = emu.Write([]byte("\x1b[H\x1b[2J"))
	for y := range s.rows {
		for x := range s.cols {
			if c := s.emu.CellAt(x, y); c != nil && c.Width != 0 {
				emu.SetCell(x, y, c)
			}
		}
	}
	emu.ClearScrollback()
	pos := s.emu.CursorPosition()
	modes := ansi.ResetMode(ansi.ModeInsertReplace) + ansi.DECSET(ansi.ModeAutoWrap)
	if s.insert {
		modes += ansi.SetMode(ansi.ModeInsertReplace)
	}
	if !s.autoWrap {
		modes += ansi.DECRST(ansi.ModeAutoWrap)
	}
	_, _ = emu.Write([]byte(modes + ansi.CursorPosition(pos.X+1, pos.Y+1)))

	p := &Screen{
		emu:         emu,
		cols:        s.cols,
		rows:        s.rows,
		autoWrap:    s.autoWrap,
		insert:      s.insert,
		wrapPending: s.wrapPending,
		repeatChar:  s.repeatChar,
		held:        append([]byte(nil), s.held[:completeUTF8Len(s.held)]...),
	}
	p.flushHeld()

	snap := p.gridSnapshot(emu)
	snap.Generation = s.gen
	snap.CursorVisible = !s.emu.CursorHidden()
	snap.AltScreen = s.emu.IsAltScreen()
	if withScrollback {
		snap.Scrollback = scrollbackOf(s.emu)
		// Scrolling on the alternate screen keeps no scrollback, so the projected
		// lines count only when the live screen is the main one.
		if !s.emu.IsAltScreen() {
			snap.Scrollback = append(snap.Scrollback, scrollbackOf(emu)...)
			// The live screen would evict the oldest rows to make room for the new ones.
			if n := len(snap.Scrollback) - maxScrollback; n > 0 {
				snap.Scrollback = snap.Scrollback[n:]
			}
		}
	}
	return snap
}

// scratchLocked returns the emulator projectLocked draws on, sized as the
// screen and built on first use. The caller holds s.mu.
func (s *Screen) scratchLocked() *cvt.Emulator {
	if s.scratch == nil || s.scratch.Width() != s.cols || s.scratch.Height() != s.rows {
		if s.scratch != nil {
			_ = s.scratch.Close()
		}
		s.scratch = cvt.NewEmulator(s.cols, s.rows)
		s.scratch.SetScrollbackSize(maxScrollback)
	}
	return s.scratch
}

// Close makes later Writes fail and writes out any held grapheme, so Snapshot
// still shows the final character. Replies not yet delivered are discarded, and
// a Write already in progress on the reply sink is not interrupted. Close is
// idempotent.
func (s *Screen) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	// Close is the last observation point, so the held grapheme is written out
	// rather than dropped; the emulator stays readable for Snapshot. Nothing more
	// will arrive to complete an incomplete rune, so it is written as it is.
	committed := false
	if len(s.held) > 0 {
		// Committed through the same path as Flush, so insert mode opens its cells.
		// What is left is an incomplete UTF-8 sequence, which is written as it is.
		s.flushHeld()
		_, _ = s.emu.Write(s.held)
		s.held = nil
		s.gen++
		s.markBoundary()
		committed = true
	}
	// An escape sequence the program never finished changes nothing on the screen,
	// so it is dropped with the rest of the stream.
	s.esc = nil
	s.closed = true
	if s.scratch != nil {
		_ = s.scratch.Close()
		s.scratch = nil
	}
	if committed {
		s.notify()
	}
	close(s.done)
	s.replies.close()
	return nil
}

// maxReplyQueue bounds the replies waiting for a slow sink. A program that
// queries faster than its sink reads gets the oldest whole replies dropped
// instead of growing memory without limit.
const maxReplyQueue = 64 << 10

// maxReplyLen is the read buffer for the emulator's answers. The emulator writes
// each answer in one write, so a read returns one whole answer as long as the
// answer fits; every answer cvt writes is a few dozen bytes.
const maxReplyLen = 4 << 10

// replyPump moves the emulator's answers to queries out of cvt's internal
// pipe, which blocks the emulator until it is read. Reading and writing run on
// separate goroutines with a bounded queue between them, so a slow reply sink
// never stalls the program's output. The queue holds whole replies, so a
// dropped reply never leaves the sink with the tail of another.
type replyPump struct {
	emu  *cvt.Emulator
	w    io.Writer
	mu   sync.Mutex
	cond *sync.Cond
	// queue holds one entry per reply, oldest first. queued is its total size,
	// and queue, queued, eof, closed and dropped are guarded by mu.
	queue   [][]byte
	queued  int
	eof     bool
	closed  bool
	dropped int
	// writeDone is closed when the write goroutine exits, so Close's callers and
	// tests can wait for the last delivery without sleeping.
	writeDone chan struct{}
}

func newReplyPump(emu *cvt.Emulator, w io.Writer) *replyPump {
	p := &replyPump{emu: emu, w: w, writeDone: make(chan struct{})}
	p.cond = sync.NewCond(&p.mu)
	go p.read()
	go p.write()
	return p
}

func (p *replyPump) read() {
	buf := make([]byte, maxReplyLen)
	for {
		n, err := p.emu.Read(buf)
		p.mu.Lock()
		if !p.closed && n > 0 {
			p.push(append([]byte(nil), buf[:n]...))
		}
		p.eof = p.eof || err != nil
		p.cond.Signal()
		p.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// push queues one reply. When the queue is over its cap, the oldest replies go
// whole, and the newest is always kept: a reply is far smaller than the cap, so
// the queue never ends up empty.
func (p *replyPump) push(reply []byte) {
	p.queue = append(p.queue, reply)
	p.queued += len(reply)
	for p.queued > maxReplyQueue && len(p.queue) > 1 {
		old := p.queue[0]
		p.queue[0] = nil
		p.queue = p.queue[1:]
		p.queued -= len(old)
		p.dropped += len(old)
	}
}

func (p *replyPump) write() {
	defer close(p.writeDone)
	for {
		p.mu.Lock()
		for len(p.queue) == 0 && !p.eof && !p.closed {
			p.cond.Wait()
		}
		if p.closed {
			p.mu.Unlock()
			return
		}
		replies, eof := p.queue, p.eof
		p.queue, p.queued = nil, 0
		p.mu.Unlock()
		if len(replies) == 0 && eof {
			return
		}
		var b []byte
		for _, r := range replies {
			b = append(b, r...)
		}
		// A failing reply sink must not fail the program's output, so the
		// error is dropped.
		_, _ = p.w.Write(b)
	}
}

// close discards queued replies and stops the write goroutine once any Write
// already in progress returns. It does not wait for that Write: the sink is an
// arbitrary io.Writer that may never return, and Close must not hang on it.
// Closing the emulator's input pipe ends the read goroutine.
func (p *replyPump) close() {
	p.mu.Lock()
	p.closed = true
	p.queue, p.queued = nil, 0
	p.cond.Broadcast()
	p.mu.Unlock()
	// cvt's InputPipe is an *io.PipeWriter, so the check never fails today; it keeps
	// a change to the emulator from panicking here.
	if c, ok := p.emu.InputPipe().(io.Closer); ok {
		_ = c.Close()
	}
}

func (p *replyPump) queuedBytes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queued
}

func (p *replyPump) droppedBytes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dropped
}

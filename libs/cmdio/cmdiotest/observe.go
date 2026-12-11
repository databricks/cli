package cmdiotest

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/termemu"
)

// cellStyle is the rendition of one screen cell, in the form the styled
// goldens write it. The zero value is the terminal's default style. Colors
// keep the form they were sent in: a 16-color index as a number, a 256-color
// index with an `@` prefix, or truecolor as `#rrggbb`. The color depth a
// program picks is part of what the styled goldens pin.
type cellStyle struct {
	fg, bg        string
	bold          bool
	faint         bool
	italic        bool
	underline     string // "", "single", "double", "curly", "dotted" or "dashed"
	blink         bool
	reverse       bool
	strikethrough bool
}

// marker renders the style as the space-separated attribute list used inside
// a `{...}` marker, in a fixed order.
func (s cellStyle) marker() string {
	var parts []string
	if s.fg != "" {
		parts = append(parts, "fg="+s.fg)
	}
	if s.bg != "" {
		parts = append(parts, "bg="+s.bg)
	}
	for _, a := range []struct {
		on   bool
		name string
	}{
		{s.bold, "bold"},
		{s.faint, "faint"},
		{s.italic, "italic"},
		{s.underline != "" && s.underline != "single", s.underline + "-underline"},
		{s.underline == "single", "underline"},
		{s.blink, "blink"},
		{s.reverse, "reverse"},
		{s.strikethrough, "strikethrough"},
	} {
		if a.on {
			parts = append(parts, a.name)
		}
	}
	return strings.Join(parts, " ")
}

// styleOf converts the rendition termemu keeps for a cell.
func styleOf(st termemu.Style) cellStyle {
	return cellStyle{
		fg:            colorOf(st.Fg),
		bg:            colorOf(st.Bg),
		bold:          st.Bold,
		faint:         st.Faint,
		italic:        st.Italic,
		underline:     underlineOf(st.Underline),
		blink:         st.Blink,
		reverse:       st.Reverse,
		strikethrough: st.Strike,
	}
}

func colorOf(c termemu.Color) string {
	switch c.Kind {
	case termemu.ColorDefault:
		return ""
	case termemu.ColorANSI:
		return strconv.Itoa(int(c.Index))
	case termemu.ColorIndexed:
		return "@" + strconv.Itoa(int(c.Index))
	case termemu.ColorRGB:
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return ""
}

func underlineOf(u termemu.Underline) string {
	switch u {
	case termemu.UnderlineNone:
		return ""
	case termemu.UnderlineSingle:
		return "single"
	case termemu.UnderlineDouble:
		return "double"
	case termemu.UnderlineCurly:
		return "curly"
	case termemu.UnderlineDotted:
		return "dotted"
	case termemu.UnderlineDashed:
		return "dashed"
	}
	return ""
}

// modeEvent is one terminal mode change seen in the output stream.
type modeEvent struct {
	name  string
	value string
}

func (m modeEvent) String() string {
	if m.value == "" {
		return m.name
	}
	return m.name + " " + m.value
}

// observer records what the cmdio goldens pin beyond the screen text: the
// mode changes, the queries, and the styles of the cells on the screen. It
// parses the output stream on its own, so the modes and queries it records
// are the ones the program wrote, not what the screen shows. Styles come from
// the screen snapshot passed to styledString.
type observer struct {
	privateModes    map[int]bool
	modeEvents      []modeEvent
	kittyStack      []int
	modifyOtherKeys int
	queries         []string

	parser *ansi.Parser
}

func newObserver() *observer {
	o := &observer{privateModes: map[int]bool{}}
	o.parser = ansi.NewParser()
	o.parser.SetHandler(ansi.Handler{
		HandleCsi: o.observeCsi,
		HandleEsc: o.handleEsc,
		HandleOsc: o.handleOsc,
	})
	return o
}

// Write feeds output bytes to the observer.
func (o *observer) Write(p []byte) {
	o.parser.Parse(p)
}

// observeCsi records the CSI sequences that do not move the cursor but that
// the modes and queries goldens pin.
func (o *observer) observeCsi(cmd ansi.Cmd, params ansi.Params) {
	prefix, inter, final := cmd.Prefix(), cmd.Intermediate(), cmd.Final()
	first, _, _ := params.Param(0, 0)
	switch {
	case prefix == '?' && inter == 0 && (final == 'h' || final == 'l'):
		for _, p := range params {
			n := p.Param(0)
			set := final == 'h'
			o.privateModes[n] = set
			o.recordMode(modeEvent{name: "?" + strconv.Itoa(n), value: setWord(set)})
		}
	case prefix == '?' && inter == '$' && final == 'p':
		o.recordQuery("DECRQM ?" + strconv.Itoa(first))
	case prefix == '?' && inter == 0 && final == 'u':
		o.recordQuery("kitty-keyboard-flags")
	case prefix == '>' && inter == 0 && final == 'u':
		o.kittyStack = append(o.kittyStack, first)
		o.recordMode(modeEvent{name: "kitty-keyboard", value: "push " + strconv.Itoa(first)})
	case prefix == '<' && inter == 0 && final == 'u':
		n := max(first, 1)
		o.kittyStack = o.kittyStack[:max(len(o.kittyStack)-n, 0)]
		o.recordMode(modeEvent{name: "kitty-keyboard", value: "pop " + strconv.Itoa(n)})
	// The mode parameter says how the flags combine with the active ones:
	// 1 replaces them (the default), 2 ORs them in, 3 clears them.
	case prefix == '=' && inter == 0 && final == 'u':
		mode, _, _ := params.Param(1, 1)
		if len(o.kittyStack) == 0 {
			o.kittyStack = append(o.kittyStack, 0)
		}
		top := &o.kittyStack[len(o.kittyStack)-1]
		var op string
		switch mode {
		case 2:
			*top |= first
			op = "or"
		case 3:
			*top &^= first
			op = "andnot"
		default:
			*top = first
			op = "set"
		}
		o.recordMode(modeEvent{name: "kitty-keyboard", value: op + " " + strconv.Itoa(first)})
	case prefix == '>' && inter == 0 && final == 'm':
		if first == 4 {
			level, _, _ := params.Param(1, 0)
			o.modifyOtherKeys = level
			o.recordMode(modeEvent{name: "modifyOtherKeys", value: strconv.Itoa(level)})
		}
	case prefix == '?' && inter == 0 && final == 'W' && first == 5:
		o.recordMode(modeEvent{name: "DECST8C"})
	case prefix == 0 && inter == 0 && final == 'n' && first == 6:
		o.recordQuery("CPR")
	case prefix == 0 && inter == 0 && final == 'c':
		o.recordQuery("DA1")
	case prefix == '>' && inter == 0 && final == 'c':
		o.recordQuery("DA2")
	case prefix == '>' && inter == 0 && final == 'q':
		o.recordQuery("XTVERSION")
	}
}

// handleEsc resets the observed modes on RIS (ESC c), as the terminal does.
func (o *observer) handleEsc(cmd ansi.Cmd) {
	if cmd.Final() == 'c' && cmd.Intermediate() == 0 {
		o.privateModes = map[int]bool{}
		o.kittyStack = nil
		o.modifyOtherKeys = 0
		o.recordMode(modeEvent{name: "RIS"})
	}
}

// handleOsc records OSC queries (a "?" argument) such as OSC 11, the
// background color query.
func (o *observer) handleOsc(cmd int, data []byte) {
	if strings.HasSuffix(string(data), ";?") {
		o.recordQuery("OSC " + strconv.Itoa(cmd))
	}
}

// recordMode keeps every change, including an immediate repeat, so a program
// that writes the same mode twice shows up in the golden.
func (o *observer) recordMode(ev modeEvent) {
	o.modeEvents = append(o.modeEvents, ev)
}

func (o *observer) recordQuery(q string) {
	o.queries = append(o.queries, q)
}

// styledString renders the snapshot like its text with inline style markers:
// `{attrs}` opens a styled span, `{/}` returns to the default style, and a
// change between two non-default styles emits a single new opening marker.
// Every line closes its span before the newline. A literal `{` is written as
// `{{`. Trailing default-styled blanks are trimmed and trailing empty lines
// dropped, matching the snapshot text.
func styledString(snap *termemu.Snapshot) string {
	lines := make([]string, len(snap.Cells))
	for r, row := range snap.Cells {
		end := len(row)
		for end > 0 && (row[end-1].Width == 0 || strings.Trim(row[end-1].Content, " \t") == "") && styleOf(row[end-1].Style) == (cellStyle{}) {
			end--
		}
		var b strings.Builder
		cur := cellStyle{}
		for c := range end {
			cell := row[c]
			if cell.Width == 0 {
				// The continuation of a wide grapheme; its text is in the cell to its left.
				continue
			}
			st := styleOf(cell.Style)
			if st != cur {
				if st == (cellStyle{}) {
					b.WriteString("{/}")
				} else {
					b.WriteString("{" + st.marker() + "}")
				}
				cur = st
			}
			text := cell.Content
			if text == "" {
				text = " "
			}
			b.WriteString(strings.ReplaceAll(text, "{", "{{"))
		}
		if cur != (cellStyle{}) {
			b.WriteString("{/}")
		}
		lines[r] = b.String()
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// modesString renders the mode-change log and the modes still active, i.e.
// differing from a terminal's power-on state (cursor visible, everything else
// off).
func (o *observer) modesString() string {
	var b strings.Builder
	b.WriteString("-- changes --\n")
	for _, ev := range o.modeEvents {
		b.WriteString(ev.String() + "\n")
	}
	b.WriteString("-- active at end --\n")
	keys := make([]int, 0, len(o.privateModes))
	for k := range o.privateModes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		set := o.privateModes[k]
		// The cursor (?25) and autowrap (?7) are on by default; every other mode
		// is off.
		defaultOn := k == 25 || k == 7
		if defaultOn != set {
			fmt.Fprintf(&b, "?%d %s\n", k, setWord(set))
		}
	}
	if len(o.kittyStack) > 0 {
		fmt.Fprintf(&b, "kitty-keyboard stack %v\n", o.kittyStack)
	}
	if o.modifyOtherKeys != 0 {
		fmt.Fprintf(&b, "modifyOtherKeys %d\n", o.modifyOtherKeys)
	}
	return b.String()
}

// queriesString renders the queries seen in the output stream, one per line.
func (o *observer) queriesString() string {
	var b strings.Builder
	for _, q := range o.queries {
		b.WriteString(q + "\n")
	}
	return b.String()
}

// setWord is how a mode change is written in the mode log.
func setWord(set bool) string {
	if set {
		return "set"
	}
	return "reset"
}

// queriesOf returns the terminal queries written in raw, in order.
func queriesOf(raw []byte) []string {
	o := newObserver()
	o.Write(raw)
	return o.queries
}

// SnapshotStyled returns the screen as text with the cell styles as inline
// markers: `{fg=4 bold}text{/}`. `{attrs}` opens a styled span and `{/}` returns
// to the default style; a change between two styles emits just the new opening
// marker. Spans never cross a newline, and a literal `{` is written as `{{`.
// Attributes come in a fixed order (fg, bg, bold, faint, italic, underline, blink,
// reverse, strikethrough), and colors keep the form the program sent: `4` (16-color
// index, bright colors as 8-15), `@208` (256-color) or `#8fb3dc` (truecolor). A
// screen without styles renders the same as its text.
//
// The screen is a copy built from the raw output and flushed, not the live screen's
// preview: a preview draws a held trailing character with the default pen, so the
// last character of a run whose style is still open would show unstyled.
func (p *Program[T]) SnapshotStyled() string {
	cols, rows := p.pt.Screen().Size()
	screen := termemu.NewScreen(cols, rows, p.screenOpts...)
	defer func() { _ = screen.Close() }()
	_, _ = screen.Write([]byte(p.Raw()))
	screen.Flush()
	return styledString(screen.Snapshot())
}

// SnapshotModes returns the terminal mode changes the program has written so far
// (DEC private modes, kitty keyboard protocol pushes and pops, modifyOtherKeys,
// tab-stop resets), followed by the modes still active relative to a terminal's
// default state.
func (p *Program[T]) SnapshotModes() string {
	o := newObserver()
	o.Write([]byte(p.Raw()))
	return strings.TrimSuffix(o.modesString(), "\n")
}

// SnapshotQueries returns the terminal queries the program has written, one per
// line: "DECRQM ?<mode>", "kitty-keyboard-flags", "OSC <n>" (e.g. OSC 11, the
// background color), "CPR" (cursor position), "DA1", "DA2", "XTVERSION".
func (p *Program[T]) SnapshotQueries() string {
	o := newObserver()
	o.Write([]byte(p.Raw()))
	return strings.TrimSuffix(o.queriesString(), "\n")
}

package svg

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
)

// replayHold is how long the last frame stays on screen before the loop starts
// again, so its end state can be read. It is presentation, not a measurement.
const replayHold = 2 * time.Second

// replayMinColumns is the narrowest window of a replay, in cells, so the title and
// the status bar have room. A wider screen widens the window.
const replayMinColumns = 60

// The replay is drawn as a terminal window: a title bar over the screen, a status bar
// under it, rounded corners, an edge and a shadow in a margin around the window. The
// status bar names the frame on the left and the run's end on the right.
const (
	svgLineH     = 18 * svgUnit
	svgBaseline  = 12 * svgUnit
	replayMargin = 48 * svgUnit
	replayTitleH = 28 * svgUnit
	replayBarPad = 3 * svgUnit
	replayRadius = 12 * svgUnit
	// svgStroke is the width of the cursor outline and the window's edges, 1 px.
	svgStroke = 1 * svgUnit
)

// windowColors are the bars, their title, the lines between the bars and the screen,
// the window's outer edge and inner rim (none on a light window), and the status
// texts, as a window looks in each appearance.
type windowColors struct {
	bar, title, divider, edge, rim string
	muted, exit, fail              uint32
}

var themeWindows = [...]windowColors{
	ThemeDark: {
		bar: "#2b2b2b", title: "#bdbdbd", divider: "#000", edge: "#000000b3", rim: "#ffffff26",
		muted: 0x9d9d9d, exit: 0x4ec9b0, fail: 0xf48771,
	},
	ThemeLight: {
		bar: "#ececec", title: "#4d4d4d", divider: "#d1d1d1", edge: "#0000003d",
		muted: 0x6e6e6e, exit: 0x1a7f37, fail: 0xcf222e,
	},
}

// windowButtons are the close, minimize and zoom buttons' fills and rims.
var windowButtons = [...][2]string{{"#ff5f57", "#e0443e"}, {"#febc2e", "#dea123"}, {"#28c840", "#1aab29"}}

// ReplayOptions are the parts of a replay that are not in the recording.
type ReplayOptions struct {
	Theme Theme
	// Title names the run in the title bar, such as the test's directory. The
	// terminal size follows it.
	Title string
	// Failure, when set, is the message of the error that ended the run.
	Failure string
}

// Replay draws a recording as one animated image of a terminal window. Each frame is
// drawn at the same place, in its own group that a discrete SMIL animation of its
// opacity shows during its time. A viewer that runs animations plays the run, and one
// that does not shows the first frame. The window is as wide as the widest screen, and
// a cell is the same size in every frame, so frames of different widths start at the
// same left edge.
//
// The image shows the program's output raw, with no replacement applied, so it is for
// a person to watch and is never compared or committed.
func Replay(rec *driver.Recording, opts ReplayOptions) (string, error) {
	th := opts.Theme
	if th < 0 || int(th) >= len(themePalettes) {
		return "", fmt.Errorf("unknown theme %d", int(th))
	}
	tl := replayTimeline(rec)
	frames := tl.frames
	// The title names the terminal's size, and the window may be wider than the
	// terminal so the title fits.
	termCols, rows := 0, 0
	for _, f := range frames {
		termCols, rows = max(termCols, f.snap.Cols), max(rows, f.snap.Rows)
	}
	cols := max(termCols, replayMinColumns)
	p := &themePalettes[th]
	c := &themeWindows[th]
	statusLines := 1
	if len(tl.actions) > 0 {
		statusLines++
	}
	if opts.Failure != "" {
		statusLines++
	}
	screenTop := replayMargin + replayTitleH + svgPad
	status := screenTop + rows*svgRowH + svgPad + replayBarPad
	w := 2*svgPad + cols*svgCellW
	h := status + statusLines*svgLineH + replayBarPad - replayMargin
	var body strings.Builder
	writeReplayWindow(&body, p, c, w, h, status-replayBarPad, replayTitle(opts.Title, termCols, rows))

	// The exit is shown from the moment the replay reaches it, so a frame is never
	// shown with an end that is still to come. A run without an exit shows its length
	// throughout. The lengths are real; a paced replay says how long it plays.
	loop := replayLoopMs(tl.paced, frames)
	right := replayMargin + w - svgPad
	pacing := ""
	if tl.paced != tl.duration {
		pacing = ", replay paced to " + formatSeconds(tl.paced)
	}
	if tl.exit != nil {
		body.WriteString(`<g opacity="0">`)
		writeReplayText(&body, right, status, "end", c.exit, tl.exit.String()+" after "+formatSeconds(tl.duration)+pacing)
		body.WriteString(spanAnimate(tl.paced.Milliseconds(), loop, loop) + "</g>\n")
	} else {
		writeReplayText(&body, right, status, "end", c.muted, "no exit in "+formatSeconds(tl.duration)+pacing)
	}
	left := replayMargin + svgPad
	line := status + svgLineH
	if len(tl.actions) > 0 {
		// The actions have a line of their own, so a frame's caption stays in place
		// while they show.
		for _, a := range actionCaptions(tl.actions, loop) {
			writeReplayCaption(&body, left, line, c.muted, a, loop)
		}
		line += svgLineH
	}
	if opts.Failure != "" {
		writeReplayText(&body, left, line, "", c.fail, "FAILED: "+opts.Failure)
	}

	shown := firstShown(frames, loop)
	for i := range frames {
		writeReplayFrame(&body, p, c, screenTop, status, frames, i, shown, loop)
	}
	width := 2*replayMargin + w
	height := 2*replayMargin + h
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %d %d" font-family='%s' font-size="%s" fill="%s">`+"\n",
		px(width/svgUnit), px(height/svgUnit), width, height, svgFontStack, px(svgFontSize), hexColor(p.fg))
	b.WriteString(body.String())
	b.WriteString("</svg>\n")
	return b.String(), nil
}

// replayTitle is the title bar's text: the run's title and the terminal's size.
func replayTitle(title string, cols, rows int) string {
	size := fmt.Sprintf("%d×%d", cols, rows)
	if title == "" {
		return size
	}
	return title + " · " + size
}

// writeReplayWindow draws the window, w by h at the margin, with its status bar from
// statusTop: the shadow, the bars, the screen's page between them, the buttons and
// the title, and the edges. The shadow's filter region is three times the window,
// since the default, a tenth of the window around it, cuts off the blur of a short
// window.
func writeReplayWindow(b *strings.Builder, p *palette, c *windowColors, w, h, statusTop int, title string) {
	x, y := replayMargin, replayMargin
	b.WriteString(`<filter id="shadow" x="-1" y="-1" width="3" height="3"><feDropShadow dy="120" stdDeviation="140" flood-opacity=".4"/></filter>` + "\n")
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="%s" filter="url(#shadow)"/>`+"\n", x, y, w, h, replayRadius, c.bar)
	top := y + replayTitleH
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s"/>`+"\n", x, top, w, statusTop-top, hexColor(p.bg))
	fmt.Fprintf(b, `<path d="M%d %dh%dM%d %dh%d" stroke="%s" stroke-width="%d"/>`+"\n", x, top, w, x, statusTop, w, c.divider, svgStroke)
	b.WriteString(`<g stroke-width="5">`)
	for i, btn := range windowButtons {
		fmt.Fprintf(b, `<circle cx="%d" cy="%d" r="58" fill="%s" stroke="%s"/>`, x+(20+20*i)*svgUnit, y+replayTitleH/2, btn[0], btn[1])
	}
	b.WriteString("</g>\n")
	fmt.Fprintf(b, `<text x="%d" y="%d" text-anchor="middle" font-family="system-ui, sans-serif" font-size="130" font-weight="500" fill="%s">%s</text>`+"\n",
		x+w/2, y+replayTitleH/2+45, c.title, svgText(title))
	// The edge is just outside the window and the rim just inside it.
	fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="none" stroke="%s"/>`+"\n",
		x-svgStroke/2, y-svgStroke/2, w+svgStroke, h+svgStroke, replayRadius+svgStroke/2, c.edge)
	if c.rim != "" {
		fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="%d" fill="none" stroke="%s"/>`+"\n",
			x+svgStroke/2, y+svgStroke/2, w-svgStroke, h-svgStroke, replayRadius-svgStroke/2, c.rim)
	}
}

// writeReplayText writes one line of text at x and y in color, aligned by anchor,
// "" for the start.
func writeReplayText(b *strings.Builder, x, y int, anchor string, color uint32, text string) {
	if anchor != "" {
		anchor = ` text-anchor="` + anchor + `"`
	}
	fmt.Fprintf(b, `<text x="%d" y="%d"%s xml:space="preserve" fill="%s">%s</text>`+"\n",
		x, y+svgBaseline, anchor, hexColor(color), svgText(text))
}

// replayFrame is one frame of the timeline: the screen, when it appeared, when the
// replay shows it, and the snapshot names the run gave it.
type replayFrame struct {
	at    time.Duration
	show  time.Duration
	names []string
	snap  *termemu.Snapshot
}

// replayAction is an action of the run: when the replay shows it, its caption, and
// the burst it belongs to. A burst is the actions between two frames.
type replayAction struct {
	show  time.Duration
	label string
	burst int
}

// timeline is what a replay draws of a recording. duration is the run's real length:
// the exit when there was one, and the end of the recording otherwise. paced is the
// same point on the replay's clock (pacedTimes).
type timeline struct {
	frames   []replayFrame
	actions  []replayAction
	exit     *termemu.ExitStatus
	duration time.Duration
	paced    time.Duration
}

// replayTimeline returns the timeline of rec. A mark names the frame the run showed
// before it.
func replayTimeline(rec *driver.Recording) timeline {
	paced := pacedTimes(rec.Events)
	tl := timeline{duration: rec.Duration, paced: rec.Duration}
	if n := len(rec.Events); n > 0 {
		last := rec.Events[n-1].At
		tl.paced = paced[n-1] + min(max(rec.Duration-last, 0), paceMaxIdle)
	}
	burst := 0
	for i, ev := range rec.Events {
		switch ev.Kind {
		case driver.EventFrame:
			tl.frames = append(tl.frames, replayFrame{at: ev.At, show: paced[i], snap: ev.Frame})
			burst++
		case driver.EventMark:
			if n := len(tl.frames); n > 0 {
				tl.frames[n-1].names = append(tl.frames[n-1].names, ev.Label)
			}
		case driver.EventInput, driver.EventResize, driver.EventSignal:
			tl.actions = append(tl.actions, replayAction{show: paced[i], label: actionLabel(ev), burst: burst})
		case driver.EventExit:
			if tl.exit == nil {
				status := ev.Exit
				tl.exit = &status
				tl.duration, tl.paced = ev.At, paced[i]
			}
		}
	}
	return tl
}

// actionLabel names an action as the tape would: a key by its name, typed text
// quoted, and a resize or signal by what it gave the program.
func actionLabel(ev driver.Event) string {
	switch {
	case ev.Kind == driver.EventResize:
		return fmt.Sprintf("resize %dx%d", ev.Cols, ev.Rows)
	case ev.Kind == driver.EventSignal:
		return fmt.Sprintf("signal %v", ev.Signal)
	case ev.Key != "":
		return ev.Key
	default:
		return strconv.Quote(string(ev.Input))
	}
}

// paceActionLinger is how long the actions of a burst stay on screen after its last
// action, so the screen that answers them is seen beside them.
const paceActionLinger = 1500 * time.Millisecond

// replayCaption is a line of text the replay shows from start to end, in milliseconds
// of the loop.
type replayCaption struct {
	start, end int64
	text       string
}

// actionCaptions returns the caption line of the actions. Each action adds its label to
// the line of its burst, so a burst is read one action at a time. The line is shown
// until the next action, and after the last action of a burst for paceActionLinger at
// most.
func actionCaptions(actions []replayAction, loop int64) []replayCaption {
	var captions []replayCaption
	var line strings.Builder
	for i, a := range actions {
		if i > 0 && actions[i-1].burst != a.burst {
			line.Reset()
		}
		if line.Len() > 0 {
			line.WriteString("  ")
		}
		line.WriteString(a.label)
		end := a.show + paceActionLinger
		if i+1 < len(actions) && (actions[i+1].burst == a.burst || actions[i+1].show < end) {
			end = actions[i+1].show
		}
		c := replayCaption{start: a.show.Milliseconds(), end: min(end.Milliseconds(), loop), text: "input  " + line.String()}
		if c.end > c.start {
			captions = append(captions, c)
		}
	}
	return captions
}

// writeReplayCaption writes c at x and y, hidden except during its span.
func writeReplayCaption(b *strings.Builder, x, y int, color uint32, c replayCaption, loop int64) {
	opacity := "0"
	if c.start == 0 {
		opacity = "1"
	}
	fmt.Fprintf(b, `<g opacity="%s">`, opacity)
	writeReplayText(b, x, y, "", color, c.text)
	b.WriteString(spanAnimate(c.start, c.end, loop) + "</g>\n")
}

// replayLoopMs is the length of the loop in milliseconds: the run, then the hold on
// its last frame. Animation timing is in milliseconds, so the sub-millisecond part of
// a time is dropped everywhere.
func replayLoopMs(duration time.Duration, frames []replayFrame) int64 {
	end := duration
	if n := len(frames); n > 0 {
		end = max(end, frames[n-1].show)
	}
	return (end + replayHold).Milliseconds()
}

// writeReplayFrame writes frames[i], its screen at screenTop and its caption in the
// status bar at status. The frame's group is hidden except during its own span.
func writeReplayFrame(b *strings.Builder, p *palette, c *windowColors, screenTop, status int, frames []replayFrame, i, shown int, loop int64) {
	f := frames[i]
	opacity := "0"
	if i == shown {
		opacity = "1"
	}
	fmt.Fprintf(b, `<g opacity="%s">`+"\n", opacity)

	var caption strings.Builder
	caption.WriteString("+" + formatSeconds(f.at))
	for _, name := range f.names {
		caption.WriteString("  snapshot " + name)
	}
	writeReplayText(b, replayMargin+svgPad, status, "", c.muted, caption.String())

	// The screen is drawn in a group moved to its corner, so its rows keep the same
	// positions in every frame.
	fmt.Fprintf(b, `<g transform="translate(%d,%d)">`+"\n", replayMargin, screenTop)
	writeReplayScreen(b, p, f.snap)
	b.WriteString("</g>\n")

	if start, end, ok := frameSpan(frames, i, loop); ok {
		b.WriteString(spanAnimate(start, end, loop) + "\n")
	}
	b.WriteString("</g>\n")
}

// frameSpan returns the span of the loop in which frame i is on screen, in
// milliseconds: from its paced time to the next frame's, and for the last frame to the
// loop's end. ok is false for an empty span, a frame replaced in the millisecond it
// appeared, which is never on screen at this resolution.
func frameSpan(frames []replayFrame, i int, loop int64) (start, end int64, ok bool) {
	start = frames[i].show.Milliseconds()
	end = loop
	if i+1 < len(frames) {
		end = frames[i+1].show.Milliseconds()
	}
	return start, end, end > start
}

// firstShown returns the frame that is visible before any animation runs: the first
// one with a span. It returns -1 when no frame has a span.
func firstShown(frames []replayFrame, loop int64) int {
	for i := range frames {
		if _, _, ok := frameSpan(frames, i, loop); ok {
			return i
		}
	}
	return -1
}

// spanAnimate returns the discrete opacity animation that shows an element from start
// to end of the loop, a non-empty span. Its keyTimes are only the span's own start and
// end, so the size of the file grows with the number of elements, not with their
// square. The last key closes the loop with the value the loop starts with, so the
// loop restarts without a jump.
func spanAnimate(start, end, loop int64) string {
	var keys, values []string
	if start > 0 {
		keys = append(keys, replayKeyTime(0, loop))
		values = append(values, "0")
	}
	keys = append(keys, replayKeyTime(start, loop))
	values = append(values, "1")
	if end < loop {
		keys = append(keys, replayKeyTime(end, loop))
		values = append(values, "0")
	}
	keys = append(keys, "1")
	values = append(values, values[0])
	return fmt.Sprintf(`<animate attributeName="opacity" calcMode="discrete" dur="%dms" repeatCount="indefinite" keyTimes="%s" values="%s"/>`,
		loop, strings.Join(keys, ";"), strings.Join(values, ";"))
}

// replayKeyTime is the fraction of the loop at which t falls, as an animation keyTime.
func replayKeyTime(t, loop int64) string {
	return strconv.FormatFloat(float64(t)/float64(loop), 'f', -1, 64)
}

// formatSeconds writes a duration in seconds to the millisecond.
func formatSeconds(d time.Duration) string {
	return fmt.Sprintf("%.3f s", d.Seconds())
}

// writeReplayScreen draws the screen of snap, from the group's origin at exact cell
// positions. Each row's text is one <text> whose x
// list places every character on its cell, so a wide glyph takes two cells and the
// text after it stays on the grid. Backgrounds are rectangles over their cells, and
// the cursor is an outline over its cell or, for a wide glyph, over both. It is
// separate from writeScreen because the cursor outline needs exact cell positions,
// and the replay is never compared, so it does not need writeScreen's
// replacement-friendly runs.
func writeReplayScreen(b *strings.Builder, p *palette, snap *termemu.Snapshot) {
	for i, row := range snap.Cells {
		cursorCol := -1
		if snap.CursorVisible && i == snap.Cursor.Row {
			cursorCol = snap.Cursor.Col
		}
		writeReplayRow(b, p, i*svgRowH, row, cursorCol)
	}
}

// writeReplayRow draws one row at y: the backgrounds, then the text, then the cells
// whose text is more than one code point, then the cursor.
func writeReplayRow(b *strings.Builder, p *palette, y int, row []termemu.Cell, cursorCol int) {
	var xs []string
	var spans strings.Builder
	var cur svgStyle
	open := false
	// An x list gives one entry per character, and a code point is a character. A cell
	// of several code points (a combining mark, a variation selector, a joined emoji)
	// would take one entry for more than one character and shift the rest of the row,
	// so such a cell is drawn in an element of its own at its position.
	var alone strings.Builder
	// The cursor's cell is kept, so the outline has a cell to sit on.
	n := max(keepWidth(row), cursorCol+1)
	for i, c := range row[:n] {
		if c.Width == 0 {
			continue
		}
		st := resolveStyle(p, c.Style)
		if st.hasBG {
			fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s"/>`+"\n",
				svgPad+i*svgCellW, y, c.Width*svgCellW, svgRowH, hexColor(st.bg))
		}
		text := c.Content
		if text == "" {
			text = " "
		}
		if utf8.RuneCountInString(text) > 1 {
			fmt.Fprintf(&alone, `<text x="%d" y="%d" xml:space="preserve"><tspan%s>%s</tspan></text>`+"\n",
				svgPad+i*svgCellW, y+svgBaseline, presentationAttrs(p, st), svgText(text))
			continue
		}
		if !open || st != cur {
			if open {
				spans.WriteString("</tspan>")
			}
			fmt.Fprintf(&spans, "<tspan%s>", presentationAttrs(p, st))
			cur, open = st, true
		}
		spans.WriteString(svgText(text))
		xs = append(xs, strconv.Itoa(svgPad+i*svgCellW))
	}
	if open {
		spans.WriteString("</tspan>")
	}
	if len(xs) > 0 {
		fmt.Fprintf(b, `<text x="%s" y="%d" xml:space="preserve">%s</text>`+"\n",
			strings.Join(xs, " "), y+svgBaseline, spans.String())
	}
	b.WriteString(alone.String())
	if cursorCol >= 0 {
		i := cursorCol
		width := svgCellW
		for j, c := range row {
			if j <= cursorCol && j+c.Width > cursorCol && c.Width == 2 {
				i, width = j, 2*svgCellW
			}
		}
		fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" fill="none" stroke="%s" stroke-width="%d"/>`+"\n",
			svgPad+i*svgCellW+svgStroke/2, y+svgStroke/2, width-svgStroke, svgRowH-svgStroke, hexColor(p.fg), svgStroke)
	}
}

// presentationAttrs returns the SVG attributes that draw st's text, each with a
// leading space. The default color is left to the root.
func presentationAttrs(p *palette, st svgStyle) string {
	var b strings.Builder
	if st.fg != p.fg {
		fmt.Fprintf(&b, ` fill="%s"`, hexColor(st.fg))
	}
	if st.bold {
		b.WriteString(` font-weight="bold"`)
	}
	if st.italic {
		b.WriteString(` font-style="italic"`)
	}
	if deco := decorations(st); deco != "" {
		fmt.Fprintf(&b, ` text-decoration="%s"`, deco)
	}
	if style := underlineStyle(st.underline); style != "" {
		fmt.Fprintf(&b, ` style="text-decoration-style:%s"`, style)
	}
	return b.String()
}

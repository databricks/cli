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

// replayMinColumns is the narrowest canvas of a replay, in cells, so the header lines
// and a short screen have room. A wider screen widens the canvas.
const replayMinColumns = 80

// svgLineH is the height of a caption or header line, and svgScreenGap is the space
// between a caption and the screen below it.
const (
	svgLineH      = 18 * svgUnit
	svgBaseline   = 12 * svgUnit
	svgScreenGap  = 4 * svgUnit
	svgSectionGap = 24 * svgUnit
	// svgStroke is the width of the cursor outline, 1 px.
	svgStroke = 1 * svgUnit
)

// Colors for the header lines. They are the same on both themes, since they name
// a status rather than text the program drew.
const (
	svgExitFill = 0x4ec9b0
	svgFailFill = 0xf48771
	svgMutedFg  = 0x9d9d9d
)

// Replay draws a recording in theme th as one animated image. Each frame is drawn at
// the same place, in its own group that a discrete SMIL animation of its opacity shows
// during its time. A viewer that runs animations plays the run, and one that does not
// shows the first frame. The canvas is as wide as the widest screen, and a cell is the
// same size in every frame, so frames of different widths start at the same left edge.
//
// failure, when set, is the message of the error that ended the run. The image shows
// the program's output raw, with no replacement applied, so it is for a person to watch
// and is never compared or committed.
func Replay(rec *driver.Recording, th Theme, failure string) (string, error) {
	if th < 0 || int(th) >= len(themePalettes) {
		return "", fmt.Errorf("unknown theme %d", int(th))
	}
	tl := replayTimeline(rec)
	frames := tl.frames
	cols := replayMinColumns
	for _, f := range frames {
		cols = max(cols, f.snap.Cols)
	}
	p := &themePalettes[th]
	var body strings.Builder
	y := svgPad
	header := "total duration " + formatSeconds(tl.duration)
	if tl.paced != tl.duration {
		// The viewer is told the clock is not the run's, and the captions keep the real one.
		header += ", replay paced to " + formatSeconds(tl.paced) + "; captions show real times"
	}
	y = writeReplayLine(&body, y, p.fg, header)
	if tl.exit != nil {
		y = writeReplayLine(&body, y, svgExitFill, tl.exit.String())
	}
	if failure != "" {
		y = writeReplayLine(&body, y, svgFailFill, "FAILED: "+failure)
	}

	loop := replayLoopMs(tl.paced, frames)
	shown := firstShown(frames, loop)
	top := y + svgSectionGap
	if len(tl.actions) > 0 {
		// The actions have a line of their own above the frames, so a frame's caption
		// and screen are at the same place with or without them.
		for _, c := range actionCaptions(tl.actions, loop) {
			writeReplayCaption(&body, top, p.fg, c, loop)
		}
		top += svgLineH
	}
	bottom := top
	for i := range frames {
		bottom = max(bottom, writeReplayFrame(&body, p, top, frames, i, shown, loop))
	}
	return svgDocument(p, cols, bottom+svgSectionGap, body.String()), nil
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

// writeReplayCaption writes c at y, hidden except during its span.
func writeReplayCaption(b *strings.Builder, y int, color uint32, c replayCaption, loop int64) {
	opacity := "0"
	if c.start == 0 {
		opacity = "1"
	}
	fmt.Fprintf(b, `<g opacity="%s">`+"\n", opacity)
	writeReplayLine(b, y, color, c.text)
	b.WriteString(spanAnimate(c.start, c.end, loop) + "\n")
	b.WriteString("</g>\n")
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

// writeReplayLine writes one line of text at y in color and returns the y below it.
func writeReplayLine(b *strings.Builder, y int, color uint32, text string) int {
	fmt.Fprintf(b, `<text x="%s" y="%s" xml:space="preserve" fill="%s">%s</text>`+"\n",
		px(svgPad), px(y+svgBaseline), hexColor(color), svgText(text))
	return y + svgLineH
}

// writeReplayFrame writes frames[i] at top, with its caption, and returns the y below
// its screen. The frame's group is hidden except during its own span.
func writeReplayFrame(b *strings.Builder, p *palette, top int, frames []replayFrame, i, shown int, loop int64) int {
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
	screenTop := writeReplayLine(b, top, svgMutedFg, caption.String()) + svgScreenGap

	// The screen is drawn in a group moved to its top, so its rows keep the same
	// positions in every frame.
	fmt.Fprintf(b, `<g transform="translate(0,%d)">`+"\n", screenTop)
	bottom := writeReplayScreen(b, p, f.snap)
	b.WriteString("</g>\n")

	if start, end, ok := frameSpan(frames, i, loop); ok {
		b.WriteString(spanAnimate(start, end, loop) + "\n")
	}
	b.WriteString("</g>\n")
	return screenTop + bottom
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
// positions, and returns the y below its rows. Each row's text is one <text> whose x
// list places every character on its cell, so a wide glyph takes two cells and the
// text after it stays on the grid. Backgrounds are rectangles over their cells, and
// the cursor is an outline over its cell or, for a wide glyph, over both. It is
// separate from writeScreen because the cursor outline needs exact cell positions,
// and the replay is never compared, so it does not need writeScreen's
// replacement-friendly runs.
func writeReplayScreen(b *strings.Builder, p *palette, snap *termemu.Snapshot) int {
	// Every row is drawn, blank ones too, so a frame is the terminal's size.
	end := len(snap.Cells)
	for i, row := range snap.Cells {
		cursorCol := -1
		if snap.CursorVisible && i == snap.Cursor.Row {
			cursorCol = snap.Cursor.Col
		}
		writeReplayRow(b, p, i*svgRowH, row, cursorCol)
	}
	return end * svgRowH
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

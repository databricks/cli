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
	frames, exit, duration := replayTimeline(rec)
	cols := replayMinColumns
	for _, f := range frames {
		cols = max(cols, f.snap.Cols)
	}
	p := &themePalettes[th]
	var body strings.Builder
	y := svgPad
	y = writeReplayLine(&body, y, p.fg, "total duration "+formatSeconds(duration))
	if exit != nil {
		y = writeReplayLine(&body, y, svgExitFill, exit.String())
	}
	if failure != "" {
		y = writeReplayLine(&body, y, svgFailFill, "FAILED: "+failure)
	}

	loop := replayLoopMs(duration, frames)
	shown := firstShown(frames, loop)
	top := y + svgSectionGap
	bottom := top
	for i := range frames {
		bottom = max(bottom, writeReplayFrame(&body, p, top, frames, i, shown, loop))
	}
	return svgDocument(p, cols, bottom+svgSectionGap, body.String()), nil
}

// replayFrame is one frame of the timeline: the screen, when it appeared, and the
// snapshot names the run gave it.
type replayFrame struct {
	at    time.Duration
	names []string
	snap  *termemu.Snapshot
}

// replayTimeline returns the frames of rec, the program's exit if it exited, and the
// run's length: the exit when there was one, and the end of the recording otherwise.
// A mark names the frame the run showed before it.
func replayTimeline(rec *driver.Recording) (frames []replayFrame, exit *termemu.ExitStatus, duration time.Duration) {
	duration = rec.Duration
	for _, ev := range rec.Events {
		switch ev.Kind {
		case driver.EventFrame:
			frames = append(frames, replayFrame{at: ev.At, snap: ev.Frame})
		case driver.EventMark:
			if n := len(frames); n > 0 {
				frames[n-1].names = append(frames[n-1].names, ev.Label)
			}
		case driver.EventInput, driver.EventResize, driver.EventSignal:
			// The replay shows the screen the run drew, not what was sent to it.
		case driver.EventExit:
			if exit == nil {
				status := ev.Exit
				exit = &status
				duration = ev.At
			}
		}
	}
	return frames, exit, duration
}

// replayLoopMs is the length of the loop in milliseconds: the run, then the hold on
// its last frame. Animation timing is in milliseconds, so the sub-millisecond part of
// a time is dropped everywhere.
func replayLoopMs(duration time.Duration, frames []replayFrame) int64 {
	end := duration
	if n := len(frames); n > 0 {
		end = max(end, frames[n-1].at)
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

	if anim := replayAnimate(frames, i, loop); anim != "" {
		b.WriteString(anim + "\n")
	}
	b.WriteString("</g>\n")
	return screenTop + bottom
}

// frameSpan returns the span of the loop in which frame i is on screen, in
// milliseconds: from its time to the next frame's, and for the last frame to the
// loop's end. ok is false for an empty span, a frame replaced in the millisecond it
// appeared, which is never on screen at this resolution.
func frameSpan(frames []replayFrame, i int, loop int64) (start, end int64, ok bool) {
	start = frames[i].at.Milliseconds()
	end = loop
	if i+1 < len(frames) {
		end = frames[i+1].at.Milliseconds()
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

// replayAnimate returns the discrete opacity animation of frame i, or "" when the
// frame has no span. Its keyTimes are only the frame's own start and end, so the size
// of the file grows with the number of frames, not with their square. The last key
// closes the loop with the value the loop starts with, so the loop restarts without
// a jump.
func replayAnimate(frames []replayFrame, i int, loop int64) string {
	start, end, ok := frameSpan(frames, i, loop)
	if !ok {
		return ""
	}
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
	// The cursor's row is kept even when it is blank, so the outline has a row to sit on.
	end := len(snap.Cells)
	for end > 0 && keepWidth(snap.Cells[end-1]) == 0 && (!snap.CursorVisible || end-1 != snap.Cursor.Row) {
		end--
	}
	for i, row := range snap.Cells[:end] {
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

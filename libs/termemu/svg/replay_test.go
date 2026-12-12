package svg

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// timedFrame is a frame of a test recording: the screen, when it appeared, and the
// name a snapshot gave it.
type timedFrame struct {
	at   time.Duration
	name string
	snap *termemu.Snapshot
}

// recordingOf returns a recording of frames that lasts for duration. A frame's name is
// a mark right after the frame, as the run records a snapshot.
func recordingOf(duration time.Duration, frames ...timedFrame) *driver.Recording {
	rec := &driver.Recording{Duration: duration}
	for _, f := range frames {
		rec.Events = append(rec.Events, driver.Event{At: f.at, Kind: driver.EventFrame, Frame: f.snap})
		if f.name != "" {
			rec.Events = append(rec.Events, driver.Event{At: f.at, Kind: driver.EventMark, Label: f.name})
		}
	}
	return rec
}

// The replay shows the program's output raw: a machine path is in the file as it was
// drawn, and the wide glyph and the text after it sit on their cells.
func TestReplayIsRawAndOnCells(t *testing.T) {
	const path = "/tmp/acc/TestReplay/001/config"
	first := svgScreen(t, 60, 3, "dir "+path+"\r\n世a")
	second := svgScreen(t, 60, 3, "dir "+path+"\r\n\x1b[1mdone")
	rec := recordingOf(time.Second,
		timedFrame{at: 0, snap: first},
		timedFrame{at: 500 * time.Millisecond, name: "done", snap: second},
	)
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)

	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
	}
	assert.Contains(t, doc, "dir "+path)
	assert.Contains(t, doc, `x="120 260 330"`, "the wide glyph takes two cells, so the next character starts two cells on")
	assert.Contains(t, doc, `<animate attributeName="opacity" calcMode="discrete"`)
	assert.Contains(t, doc, "snapshot done")
}

// The exit and the failure are in the status bar, and the run's duration ends at the
// exit. The exit is shown only from its time, so an earlier frame does not show it.
func TestReplayShowsExitAndFailure(t *testing.T) {
	rec := recordingOf(2*time.Second, timedFrame{at: 0, snap: svgScreen(t, 20, 2, "a")})
	rec.Events = append(rec.Events, driver.Event{At: 300 * time.Millisecond, Kind: driver.EventExit, Exit: termemu.ExitStatus{Code: 0}})
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark, Failure: "wait timed out"})
	require.NoError(t, err)
	exit := termemu.ExitStatus{Code: 0}.String() + " after 0.300 s"
	assert.Regexp(t, `<g opacity="0"><text [^>]*>`+regexp.QuoteMeta(exit)+`</text>\n<animate [^>]*dur="2300ms"[^>]*keyTimes="0;`+regexp.QuoteMeta(replayKeyTime(300, 2300))+`;1" values="0;1;0"/></g>`, doc)
	assert.Contains(t, doc, "FAILED: wait timed out")

	doc, err = Replay(recordingOf(2*time.Second, timedFrame{at: 0, snap: svgScreen(t, 20, 2, "a")}), ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	assert.Contains(t, doc, ">no exit in 2.000 s</text>", "a run that did not exit shows its length")
}

// The title bar names the run and the terminal's size, between the three window
// buttons and the window's edge.
func TestReplayTitleBarNamesRunAndSize(t *testing.T) {
	rec := recordingOf(0, timedFrame{snap: svgScreen(t, 20, 2, "a")})
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark, Title: "cmd/selftest/tui/spinner"})
	require.NoError(t, err)
	assert.Contains(t, doc, ">cmd/selftest/tui/spinner · 20×2</text>")
	assert.Equal(t, 3, strings.Count(doc, "<circle "))

	doc, err = Replay(rec, ReplayOptions{Theme: ThemeLight})
	require.NoError(t, err)
	assert.Contains(t, doc, ">20×2</text>", "without a title the bar shows the size alone")
}

// The window costs about a kilobyte, whatever the run: a replay of no frames is the
// window alone, with the root element and an exit.
func TestReplayWindowIsSmall(t *testing.T) {
	for _, th := range []Theme{ThemeDark, ThemeLight} {
		rec := &driver.Recording{Events: []driver.Event{{At: time.Second, Kind: driver.EventExit}}}
		doc, err := Replay(rec, ReplayOptions{Theme: th, Title: "cmd/selftest/tui/spinner"})
		require.NoError(t, err)
		root := doc[:strings.Index(doc, "\n")+1]
		assert.Less(t, len(doc)-len(root), 1300, "theme %d", th)
	}
}

// The cursor is drawn in the replay as an outline over its cell.
func TestReplayDrawsCursor(t *testing.T) {
	rec := recordingOf(0, timedFrame{snap: svgScreen(t, 20, 2, "ab")})
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeLight})
	require.NoError(t, err)
	// Rows are drawn in the frame's group, so the first row starts at y 0.
	assert.Contains(t, doc, `<rect x="265" y="5" width="60" height="140" fill="none" stroke="#000000" stroke-width="10"/>`)
}

// A replay is as wide as its widest screen, so every frame fits.
func TestReplayWidensToWidestScreen(t *testing.T) {
	rec := recordingOf(0, timedFrame{snap: svgScreen(t, 200, 1, "x")})
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	assert.Contains(t, doc, `width="1520px"`, "2 margins of 48 pixels, 2 paddings of 12 and 200 cells of 7")
}

// Every frame is drawn at the same top, so the screen stays in one place as the run
// plays, and the image is as tall as one frame, not as the frames stacked.
func TestReplayFramesShareOneTop(t *testing.T) {
	rec := recordingOf(2*time.Second,
		timedFrame{at: 0, snap: svgScreen(t, 20, 2, "a")},
		timedFrame{at: time.Second, snap: svgScreen(t, 20, 2, "b")},
		timedFrame{at: 2 * time.Second, snap: svgScreen(t, 20, 2, "c")},
	)
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	tops := regexp.MustCompile(`translate\((\d+,\d+)\)`).FindAllStringSubmatch(doc, -1)
	require.Len(t, tops, 3)
	for _, m := range tops {
		assert.Equal(t, tops[0][1], m[1])
	}
}

// Each frame's animation names only its own start and end, so the file grows with the
// frame count, not with its square.
func TestReplayAnimationIsLinearInFrames(t *testing.T) {
	const n = 400
	frames := make([]timedFrame, n)
	for i := range frames {
		frames[i] = timedFrame{at: time.Duration(i) * 10 * time.Millisecond, snap: svgScreen(t, 4, 1, "x")}
	}
	doc, err := Replay(recordingOf(n*10*time.Millisecond, frames...), ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	keys := regexp.MustCompile(`keyTimes="([^"]*)"`).FindAllStringSubmatch(doc, -1)
	require.Len(t, keys, n)
	for _, m := range keys {
		assert.LessOrEqual(t, len(strings.Split(m[1], ";")), 4)
	}
}

// A cell of several code points is drawn in an element of its own, since an x list
// gives one position per character and such a cell would take two. The row's other
// characters keep their cells.
func TestReplayCellOfSeveralCodePointsGetsOwnElement(t *testing.T) {
	// The cursor is hidden, so its blank cell does not join the row's text.
	doc, err := Replay(recordingOf(0, timedFrame{snap: svgScreen(t, 20, 1, "éa\x1b[?25l")}), ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	assert.Contains(t, doc, `<text x="120" y="120" xml:space="preserve"><tspan>e`+"́"+`</tspan></text>`)
	assert.Contains(t, doc, `<text x="190" y="120" xml:space="preserve"><tspan>a</tspan></text>`)
}

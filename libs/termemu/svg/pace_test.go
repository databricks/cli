package svg

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/termemu/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ms = time.Millisecond

func frameAt(at time.Duration) driver.Event { return driver.Event{At: at, Kind: driver.EventFrame} }

func keyAt(at time.Duration, key string) driver.Event {
	return driver.Event{At: at, Kind: driver.EventInput, Key: key}
}

// A burst of keys written at one instant, as the multiselect tape does, is spread out
// so each key is shown on its own, after the screen it answers has been readable. The
// answer keeps its real delay after the last key.
func TestPacedTimesSpreadsABurst(t *testing.T) {
	events := []driver.Event{
		frameAt(70 * ms),
		keyAt(371*ms, "Space"),
		keyAt(371*ms, "Down"),
		keyAt(371*ms, "Down"),
		keyAt(371*ms, "Space"),
		frameAt(396 * ms),
	}
	want := []time.Duration{
		70 * ms,
		70*ms + paceBeforeAction,
		70*ms + paceBeforeAction + paceBetweenActions,
		70*ms + paceBeforeAction + 2*paceBetweenActions,
		70*ms + paceBeforeAction + 3*paceBetweenActions,
		70*ms + paceBeforeAction + 3*paceBetweenActions + 25*ms,
	}
	assert.Equal(t, want, pacedTimes(events))
}

// Frames with no action between them keep their real times, so a time-driven
// animation plays at its real rate.
func TestPacedTimesKeepsAnimation(t *testing.T) {
	events := []driver.Event{frameAt(0), frameAt(200 * ms), frameAt(400 * ms), {At: 450 * ms, Kind: driver.EventExit}}
	assert.Equal(t, []time.Duration{0, 200 * ms, 400 * ms, 450 * ms}, pacedTimes(events))
}

// An action that already came late enough keeps its real gap, and the frames after an
// inserted pause keep their spacing, moved by the pause.
func TestPacedTimesOnlyInsertsPauses(t *testing.T) {
	events := []driver.Event{
		frameAt(0),
		keyAt(2*time.Second, "Enter"),
		frameAt(2*time.Second + 30*ms),
		keyAt(2*time.Second+100*ms, "q"),
		frameAt(2*time.Second + 150*ms),
		frameAt(2*time.Second + 350*ms),
	}
	reacted := 2*time.Second + 30*ms
	want := []time.Duration{
		0,
		2 * time.Second,
		reacted,
		reacted + paceBeforeAction,
		reacted + paceBeforeAction + 50*ms,
		reacted + paceBeforeAction + 250*ms,
	}
	assert.Equal(t, want, pacedTimes(events))
}

// A long unchanged screen is shortened, since only its length would be lost.
func TestPacedTimesCompressesIdle(t *testing.T) {
	events := []driver.Event{frameAt(0), frameAt(time.Minute), frameAt(time.Minute + 100*ms)}
	assert.Equal(t, []time.Duration{0, paceMaxIdle, paceMaxIdle + 100*ms}, pacedTimes(events))
}

// The replay of a burst shows the keys one at a time on the input line, keeps the real
// times in the frame captions, and says the replay is paced.
func TestReplayPacesInput(t *testing.T) {
	rec := recordingOf(500*ms,
		timedFrame{at: 70 * ms, snap: svgScreen(t, 20, 2, "pick")},
	)
	rec.Events = append(rec.Events,
		keyAt(371*ms, "Space"),
		keyAt(371*ms, "Down"),
		driver.Event{At: 396 * ms, Kind: driver.EventFrame, Frame: svgScreen(t, 20, 2, "picked")},
	)
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)

	assert.Contains(t, doc, ">input  Space</text>")
	assert.Contains(t, doc, ">input  Space  Down</text>")
	assert.Contains(t, doc, ">+0.396 s</text>", "a frame's caption is its real time")
	assert.Contains(t, doc, ">no exit in 0.500 s, replay paced to 1.599 s</text>")
	// The loop is the paced run, then the hold on the last frame.
	assert.Contains(t, doc, `dur="3599ms"`)
}

// A run with no action and no long pause is drawn on its real clock.
func TestReplayWithoutActionsIsRealTime(t *testing.T) {
	rec := recordingOf(time.Second,
		timedFrame{at: 0, snap: svgScreen(t, 20, 2, "a")},
		timedFrame{at: 200 * ms, snap: svgScreen(t, 20, 2, "b")},
	)
	doc, err := Replay(rec, ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	assert.Contains(t, doc, ">no exit in 1.000 s</text>")
	assert.NotContains(t, doc, ">input")
}

// The input line has a status bar line of its own, under the frame's caption and
// above a failure, and the window grows by a line for each.
func TestReplayStatusBarHoldsInputAboveFailure(t *testing.T) {
	rec := recordingOf(500*ms, timedFrame{at: 0, snap: svgScreen(t, 20, 2, "pick")})
	rec.Events = append(rec.Events, keyAt(100*ms, "Enter"))
	textY := func(doc, text string) int {
		i := strings.Index(doc, ">"+text)
		require.GreaterOrEqual(t, i, 0, text)
		_, tag, ok := strings.Cut(doc[strings.LastIndex(doc[:i], "<text "):i], ` y="`)
		require.True(t, ok, text)
		var y int
		_, err := fmt.Sscanf(tag, `%d"`, &y)
		require.NoError(t, err)
		return y
	}

	plain, err := Replay(rec, ReplayOptions{Theme: ThemeDark})
	require.NoError(t, err)
	failed, err := Replay(rec, ReplayOptions{Theme: ThemeDark, Failure: "wait timed out"})
	require.NoError(t, err)

	caption := textY(failed, "+0.000 s")
	input := textY(failed, "input  Enter")
	failure := textY(failed, "FAILED: wait timed out")
	assert.Equal(t, caption+svgLineH, input)
	assert.Equal(t, input+svgLineH, failure)
	assert.Equal(t, caption+svgLineH, textY(plain, "input  Enter"))
	assert.NotEqual(t, plain, failed)
}

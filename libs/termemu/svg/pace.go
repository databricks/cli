package svg

import (
	"time"

	"github.com/databricks/cli/libs/termemu/driver"
)

// A run is driven as fast as its waits allow, so its keys arrive within a few
// milliseconds of the screen they answer, and a burst of keys can arrive in one
// write with no frame between them. The replay is for a person, so it is shown on
// a paced clock: pauses are inserted before and between the run's actions, and the
// real clock is kept for the captions. Pauses are only inserted, never scaled, so the
// frames between two actions keep their real spacing, and a time-driven animation,
// such as a spinner, plays at its real rate.
const (
	// paceBeforeAction is the least time the screen an action answers is on screen
	// before the action, so a viewer can read what the user reacted to.
	paceBeforeAction = time.Second
	// paceBetweenActions is the least time between two actions with no frame between
	// them, so each key of a burst is shown on its own.
	paceBetweenActions = 400 * time.Millisecond
	// paceMaxIdle is the longest a gap between two events is shown. A longer gap shows
	// one unchanged screen, so only its length is lost.
	paceMaxIdle = 3 * time.Second
)

// isAction reports whether ev is something the run did to the program, as opposed to
// what the program showed or did.
func isAction(ev driver.Event) bool {
	switch ev.Kind {
	case driver.EventInput, driver.EventResize, driver.EventSignal:
		return true
	default:
		return false
	}
}

// pacedTimes returns the time at which each of events is shown in the replay. The
// order of the events is kept, and so is every gap between them, except that a gap
// longer than paceMaxIdle is shortened to it, and an action is moved later so it
// comes at least paceBeforeAction after the frame before it, or paceBetweenActions
// after the action before it when no frame came between. The times never decrease.
func pacedTimes(events []driver.Event) []time.Duration {
	paced := make([]time.Duration, len(events))
	var prevReal, prev, lastFrame, lastAction time.Duration
	// actionSinceFrame is set from an action to the next frame, while the actions
	// form one burst against one screen.
	actionSinceFrame := false
	for i, ev := range events {
		t := prev + min(max(ev.At-prevReal, 0), paceMaxIdle)
		switch {
		case isAction(ev) && actionSinceFrame:
			t = max(t, lastAction+paceBetweenActions)
		case isAction(ev):
			t = max(t, lastFrame+paceBeforeAction)
		}
		switch {
		case isAction(ev):
			lastAction = t
			actionSinceFrame = true
		case ev.Kind == driver.EventFrame:
			lastFrame = t
			actionSinceFrame = false
		}
		paced[i] = t
		prevReal, prev = ev.At, t
	}
	return paced
}

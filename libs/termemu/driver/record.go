package driver

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// Recording is the timeline of one run, as a Recorder collects it. Frames are
// sampled at the points a wait would accept them; the input, resizes, signals,
// exit and marks of the run are kept in full.
type Recording struct {
	// Duration is the time from Record to the Stop that returned the recording.
	Duration time.Duration
	// Events are in the order they were recorded, and their times never decrease.
	Events []Event
}

// EventKind says which fields of an Event are set.
type EventKind uint8

const (
	// EventFrame is a screen the run showed at an accepted point. Frame is set.
	EventFrame EventKind = iota + 1
	// EventInput is bytes the run wrote to the program. Input is set, and Key names
	// the key when the bytes came from a key press.
	EventInput
	// EventResize is a size the program was given. Cols and Rows are set.
	EventResize
	// EventSignal is a signal the run sent to the program. Signal is set.
	EventSignal
	// EventExit is the program's own exit. Exit is set. A status the harness caused
	// is not an exit of the program, so it is not recorded.
	EventExit
	// EventMark names the frame the run showed last. Label is set.
	EventMark
)

// Event is one step of a Recording. At is the time from Record.
type Event struct {
	At   time.Duration
	Kind EventKind

	Frame *termemu.Snapshot
	Input []byte
	Key   string
	Cols  int
	Rows  int
	// Signal is the signal of an EventSignal.
	Signal os.Signal
	Exit   termemu.ExitStatus
	Label  string
}

// Recorder collects the Recording of one run. Record starts it, and Stop ends it.
// The Driver writes the input, resizes, signals and exit it performs to the
// Recorder named by Options.Recorder, so a recording of a run that a Go test
// drives through Driver and one that a tape drives are the same.
//
// The recorder subscribes to the terminal's screen once, for the whole run, rather
// than during each wait. Frames are sampled: a frame is recorded where a wait
// would accept one at the default FrameGap (20ms), whatever the Driver's
// Options.FrameGap is, so a screen that keeps changing without a 20ms pause has
// no frame until it pauses, and a frame that repeats the last one is dropped. A
// copy that is older than the last frame recorded is dropped too, since the
// driver and the sampler read the screen on their own. A wait, a settle and a
// snapshot also record the frame they return, so the action that follows comes
// after the screen it answered, even when the sampler sees that screen late. The
// frame is copied from the screen (Preview) under its lock and is never rendered
// there, so a slow consumer of the Recording does not hold up the program.
//
// Start. A pipeterm program is recorded from its first write when Record is called
// before Run. A ptyterm child is started by ptyterm.Start, which begins reading its
// output before it returns, so Record subscribes after the child's first output may
// have reached the screen. The first frame is the screen at Record, which holds that
// output, so frames the program drew before Record are not in the recording, and the
// timeline starts at Record rather than at the program's start.
type Recorder struct {
	term   Terminal
	screen *termemu.Screen
	start  time.Time

	cancel    context.CancelFunc
	cancelSub func()
	observing chan struct{}
	// finish is stop, run once: every call returns the recording of the first.
	finish func() *Recording

	mu      sync.Mutex
	stopped bool
	events  []Event
	// last is the frame the recording ends on, so a frame that repeats it is dropped.
	last *termemu.Snapshot
	// exited is set once the program's exit is recorded, so an exit seen by the
	// Driver and by Stop is recorded once.
	exited bool
}

// Record starts a recording of term. It subscribes to the screen before it returns.
// ctx ends the sampling of frames, as the run's context does; the recording is still
// taken by Stop, which must be called after the run's output has drained, since
// output that arrives later is not recorded.
func Record(ctx context.Context, term Terminal) *Recorder {
	screen := term.Screen()
	changed, cancelSub := subscribeChanges(screen)
	// Without a no-frame limit the observer never fails: a screen that keeps changing
	// has no frame, which the recording simply does not show.
	obs := newFrameObserver(newFrameWatch(term, screen, changed, false, defaultFrameGap, 0))
	ctx, cancel := context.WithCancel(ctx)
	r := &Recorder{
		term:      term,
		screen:    screen,
		start:     time.Now(),
		cancel:    cancel,
		cancelSub: cancelSub,
		observing: make(chan struct{}),
	}
	r.finish = sync.OnceValue(r.stop)
	// The screen as it stands at Record is the first frame, so a recording starts from
	// what the run showed, not from the first frame the observer happens to judge.
	snap, _ := screen.Preview(false)
	r.frame(snap)
	go r.observe(ctx, obs)
	return r
}

func (r *Recorder) observe(ctx context.Context, obs *frameObserver) {
	defer close(r.observing)
	defer obs.stop()
	for {
		frame, err := obs.next(ctx, nil)
		if err != nil {
			return
		}
		r.frame(frame)
	}
}

// Stop ends the recording and returns it. The screen's final state is recorded, and
// so is the exit when the program has been reaped and the run did not record it. Stop
// may be called more than once; every call returns the same Recording.
func (r *Recorder) Stop() *Recording {
	return r.finish()
}

func (r *Recorder) stop() *Recording {
	r.cancel()
	<-r.observing
	r.cancelSub()
	snap, _ := r.screen.Preview(false)
	r.frame(snap)
	if status, ok, _ := r.term.Exited(); ok {
		r.exit(status)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	return &Recording{Duration: time.Since(r.start), Events: r.events}
}

// Mark names snap, the screen a capture showed, as a snapshot's name does in a
// tape. The screen is recorded as a frame first unless it is the last frame, under
// the same lock, so the label is on the screen the capture showed even when the
// sampler has recorded a newer one since. A nil snap names the last frame.
func (r *Recorder) Mark(label string, snap *termemu.Snapshot) {
	if r == nil {
		return
	}
	snap = withoutScrollback(snap)
	r.mu.Lock()
	defer r.mu.Unlock()
	if snap != nil && (r.last == nil || !sameFrame(r.last, snap)) {
		r.last = snap
		r.appendLocked(Event{Kind: EventFrame, Frame: snap})
	}
	r.appendLocked(Event{Kind: EventMark, Label: label})
}

// withoutScrollback returns snap without its scrollback, since a frame is what the
// screen shows.
func withoutScrollback(snap *termemu.Snapshot) *termemu.Snapshot {
	if snap == nil || snap.Scrollback == nil {
		return snap
	}
	visible := *snap
	visible.Scrollback = nil
	return &visible
}

// frame records snap as a frame, unless it shows what the last frame showed or is
// older than it: the sampler and the driver read the screen before taking the lock,
// so an older copy can arrive after a newer one. The scrollback is left out.
func (r *Recorder) frame(snap *termemu.Snapshot) {
	if r == nil {
		return
	}
	snap = withoutScrollback(snap)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped || (r.last != nil && (sameFrame(r.last, snap) || snap.Generation < r.last.Generation)) {
		return
	}
	r.last = snap
	r.appendLocked(Event{Kind: EventFrame, Frame: snap})
}

func (r *Recorder) input(key string, data []byte) {
	if r == nil {
		return
	}
	r.append(Event{Kind: EventInput, Input: append([]byte(nil), data...), Key: key})
}

func (r *Recorder) resize(cols, rows int) {
	if r == nil {
		return
	}
	r.append(Event{Kind: EventResize, Cols: cols, Rows: rows})
}

func (r *Recorder) signal(sig os.Signal) {
	if r == nil {
		return
	}
	r.append(Event{Kind: EventSignal, Signal: sig})
}

// exit records the program's status once. A status the harness caused is skipped,
// since the program did not exit on its own.
func (r *Recorder) exit(status termemu.ExitStatus) {
	if r == nil || status.Killed {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.exited {
		return
	}
	r.exited = true
	r.appendLocked(Event{Kind: EventExit, Exit: status})
}

func (r *Recorder) append(ev Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appendLocked(ev)
}

// appendLocked adds ev at the current time. The caller holds r.mu, so the times of
// the events are in the order they were added.
func (r *Recorder) appendLocked(ev Event) {
	if r.stopped {
		return
	}
	ev.At = time.Since(r.start)
	r.events = append(r.events, ev)
}

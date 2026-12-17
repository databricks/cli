package driver

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/cli/libs/termemu/internal/termfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A change that the quiet timer sees before its gap has ended is not quiet yet:
// its notification is on its way, and the gap after it is the first boundary that
// can show it. Here the change is notified at 50ms, so the frame "b" is a boundary
// at 150ms, the window runs from there, and settle returns at 250ms. The timer at
// 100ms does not accept "b" on its own.
func TestAwaitQuietRestartsWhenChangeIsPendingAtTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const window = 100 * time.Millisecond
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		go func() {
			time.Sleep(50 * time.Millisecond)
			src.set("b", false)
			changed <- struct{}{}
		}()

		start := time.Now()
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: window})
		_, err := awaitQuiet(t.Context(), w, window, time.Now().Add(time.Second))
		require.NoError(t, err)
		assert.Equal(t, 250*time.Millisecond, time.Since(start))
	})
}

// A change whose notification is late must not count as quiet within a FrameGap of
// the change. "b" is notified at 288ms, "c" changes at 307ms, and its notification
// arrives at 310ms. The gap read at 308ms finds "c", so the first boundary that
// can show it is at 328ms, and the window runs from there: settle returns at
// 628ms, not at 608ms. The notification at 310ms reports that change, so it does
// not move the boundary.
func TestAwaitQuietWaitsOneGapAfterLateNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const window, gap = 300 * time.Millisecond, 20 * time.Millisecond
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		notify := func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		}
		time.AfterFunc(288*time.Millisecond, func() {
			src.set("b", false)
			notify()
		})
		time.AfterFunc(307*time.Millisecond, func() { src.set("c", false) })
		time.AfterFunc(310*time.Millisecond, notify)

		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: gap})
		start := time.Now()
		got, err := awaitQuiet(t.Context(), w, window, time.Now().Add(2*time.Second))
		require.NoError(t, err)
		assert.Equal(t, "c", got.Text())
		assert.Equal(t, 628*time.Millisecond, time.Since(start))
	})
}

// frameOf returns a one-cell snapshot showing text.
func frameOf(text string) *termemu.Snapshot {
	return &termemu.Snapshot{Cols: 1, Rows: 1, Cells: [][]termemu.Cell{{{Content: text, Width: 1}}}}
}

// frameSource stands in for a Screen in the observer tests. Each set is a change,
// so it advances the generation as a Write or Flush does on a Screen. The test
// decides when the change is notified, which is what the observer must not rely
// on for its judgment.
type frameSource struct {
	mu      sync.Mutex
	snap    *termemu.Snapshot
	pending bool
}

func newFrameSource(text string, pending bool) *frameSource {
	return &frameSource{snap: frameOf(text), pending: pending}
}

func (f *frameSource) set(text string, pending bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snap := frameOf(text)
	snap.Generation = f.snap.Generation + 1
	f.snap, f.pending = snap, pending
}

func (f *frameSource) observe() (*termemu.Snapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap, f.pending
}

func TestOptionsDefaults(t *testing.T) {
	got := Options{}.withDefaults()
	assert.Equal(t, Options{
		WaitTimeout:    10 * time.Second,
		SettleWindow:   300 * time.Millisecond,
		SettleMax:      5 * time.Second,
		ExitTimeout:    10 * time.Second,
		FrameGap:       20 * time.Millisecond,
		NoFrameTimeout: 2 * time.Second,
	}, got)
}

// A flush can commit text at the instant the gap timer fires, and the gap then
// fires before the flush's change notification arrives. The frame the observer
// reads at the gap differs from the one it last observed, so the gap must not
// accept it: the change is not quiet yet. Here the flush comes at 19ms and the
// gap at 20ms reads it, which starts a fresh gap ending at 40ms. The notification
// at 25ms reports that same change, so it does not restart the gap, and the
// boundary is at 40ms.
func TestFrameObserverDoesNotAcceptUnnotifiedFlushAtGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("read", true)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond})
		obs := newFrameObserver(w)
		defer obs.stop()
		changed <- struct{}{}
		start := time.Now()

		go func() {
			time.Sleep(19 * time.Millisecond)
			src.set("ready", false)
			time.Sleep(6 * time.Millisecond)
			changed <- struct{}{}
		}()
		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "ready", got.Text())
		assert.Equal(t, 40*time.Millisecond, time.Since(start))
	})
}

// The flush at 19ms redraws the X the screen already shows, so its frame equals
// the one the observer saw at the write. Its notification arrives at 25ms. The
// gap at 20ms must not accept the frame, since the read that finds the flush
// starts a fresh gap, and the boundary is at 40ms. The notification at 25ms
// reports that change, so it does not move the boundary (see
// TestFrameObserverRedundantNotificationDoesNotDelayBoundary).
func TestFrameObserverDoesNotAcceptUnnotifiedIdenticalFlushAtGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := termemu.NewScreen(40, 1)
		t.Cleanup(func() { _ = screen.Close() })
		_, _ = screen.Write([]byte("\x1b[1;40HX\x1b[1;40HX"))
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: screen.Observe, changed: changed, gap: 20 * time.Millisecond})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()

		go func() {
			time.Sleep(19 * time.Millisecond)
			screen.Flush()
			time.Sleep(6 * time.Millisecond)
			changed <- struct{}{}
		}()
		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "X", strings.TrimSpace(got.Text()))
		assert.Equal(t, 40*time.Millisecond, time.Since(start))
	})
}

// A change notification can wait for the screen lock before the observer reads
// the screen. Here the notification for "A" arrives at 1ms, but the read waits
// until 19ms, when READY (written at 18ms) is already on the screen. The gap must
// run from that read, not from the notification, so READY is not a boundary
// before 38ms, twenty milliseconds after it was written.
func TestFrameObserverGapStartsAtObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := termemu.NewScreen(40, 2)
		t.Cleanup(func() { _ = screen.Close() })
		changed := make(chan struct{}, 1)
		reads := 0
		observe := func() (*termemu.Snapshot, bool) {
			reads++
			if reads == 2 {
				time.Sleep(18 * time.Millisecond)
			}
			return screen.Observe()
		}
		obs := newFrameObserver(withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond}))
		defer obs.stop()
		start := time.Now()
		time.AfterFunc(time.Millisecond, func() {
			_, _ = screen.Write([]byte("A\r"))
			changed <- struct{}{}
		})
		time.AfterFunc(18*time.Millisecond, func() { _, _ = screen.Write([]byte("READY\r")) })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "READY", strings.TrimSpace(got.Text()))
		assert.GreaterOrEqual(t, time.Since(start), 38*time.Millisecond)
	})
}

// The same race, with READY erased 10ms after it was written. The erasure is
// notified at 29ms, so the observer must not accept READY: the first boundary is
// GONE!, twenty milliseconds after its notification.
func TestFrameObserverNeverAcceptsFrameThatErasureFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := termemu.NewScreen(40, 2)
		t.Cleanup(func() { _ = screen.Close() })
		changed := make(chan struct{}, 1)
		reads := 0
		observe := func() (*termemu.Snapshot, bool) {
			reads++
			if reads == 2 {
				time.Sleep(18 * time.Millisecond)
			}
			return screen.Observe()
		}
		obs := newFrameObserver(withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond}))
		defer obs.stop()
		start := time.Now()
		time.AfterFunc(time.Millisecond, func() {
			_, _ = screen.Write([]byte("A\r"))
			changed <- struct{}{}
		})
		time.AfterFunc(18*time.Millisecond, func() { _, _ = screen.Write([]byte("READY\r")) })
		time.AfterFunc(28*time.Millisecond, func() { _, _ = screen.Write([]byte("GONE!\r")) })
		time.AfterFunc(29*time.Millisecond, func() { changed <- struct{}{} })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "GONE!", strings.TrimSpace(got.Text()))
		assert.Equal(t, 49*time.Millisecond, time.Since(start))
	})
}

// The no-frame clock runs from the first change the observer reads, even when
// no notification has announced it. The program changes every 20ms, offset from
// the observer's reads, so each gap read finds a change and no boundary is
// accepted. The clock started at the first read, at 20ms, so next fails at about
// 2s from there, on a gap read. The notification at 2115ms is sent only if the
// channel has room, since the observer may already have returned. A clock that
// started at the notification would not fail before 4s.
func TestFrameObserverNoFrameClockStartsAtFirstReadChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond, noFrame: 2 * time.Second})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()
		// The program stops when the observer does, so the bubble can end.
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
			}
			for range 105 {
				src.set("x", false)
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
			src.set("last", false)
			select {
			case changed <- struct{}{}:
			default:
			}
		}()

		got, err := obs.next(t.Context(), nil)
		require.ErrorIs(t, err, ErrNoFrame, "got frame %v", got)
		assert.Less(t, time.Since(start), 2100*time.Millisecond)
	})
}

// The no-frame clock is checked when a gap read finds a change, not only when a
// notification arrives. The program changes every 20ms and no notification is
// sent, so every change is found by a gap read. The first such read starts the
// clock, and after 2s next must fail with ErrNoFrame. A check that runs only on
// notifications would never fire here and would wait for the caller's own bound.
func TestFrameObserverNoFrameClockCheckedOnGapReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond, noFrame: 2 * time.Second})
		obs := newFrameObserver(w)
		defer obs.stop()
		// The program stops when the observer does, so the bubble can end.
		stop := make(chan struct{})
		defer close(stop)
		// Each change lands between two gap reads, 15ms into a 20ms gap, so every
		// read finds one and none is notified.
		go func() {
			select {
			case <-stop:
				return
			case <-time.After(15 * time.Millisecond):
			}
			for range 150 {
				src.set("x", false)
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}()

		got, err := obs.next(t.Context(), nil)
		require.ErrorIs(t, err, ErrNoFrame, "got frame %v", got)
	})
}

// A notification for a change the observer already read does not restart the
// gap. "b" is notified at 0ms and its read starts the gap, which ends at 20ms. A
// second notification at 10ms carries no change, so it must not move the boundary
// to 30ms: the frame is a boundary at 20ms, a gap after the read that found it.
func TestFrameObserverRedundantNotificationDoesNotDelayBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()
		src.set("b", false)
		changed <- struct{}{}
		time.AfterFunc(10*time.Millisecond, func() { changed <- struct{}{} })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "b", got.Text())
		assert.Equal(t, 20*time.Millisecond, time.Since(start))
	})
}

// A run held back by printable text keeps the gap armed, so the flush that
// commits it is found by a read even when its notification is delayed. "prompt"
// is held from 0ms, and its flush at 25ms is notified only at 2.5s. Without a
// running gap the observer would wait for that notification, and the no-frame
// clock, which started at the first notification, would fail the wait with
// ErrNoFrame on a frame that has been stable since 40ms. Here the gap read at 40ms
// finds the flush and the frame is accepted at 60ms, before the late notification.
func TestFrameObserverHeldRunFlushFoundWithoutNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("", false)
		changed := make(chan struct{}, 1)
		w := withProgress(frameWatch{observe: src.observe, changed: changed, gap: 20 * time.Millisecond, noFrame: 2 * time.Second})
		obs := newFrameObserver(w)
		defer obs.stop()
		start := time.Now()
		src.set("prompt", true)
		changed <- struct{}{}
		time.AfterFunc(25*time.Millisecond, func() { src.set("prompt", false) })
		time.AfterFunc(2500*time.Millisecond, func() { changed <- struct{}{} })

		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "prompt", got.Text())
		assert.Equal(t, 60*time.Millisecond, time.Since(start))
	})
}

// A read that finishes after the caller's deadline does not yield a frame. The
// gap at 20ms reads the screen, which takes 30ms, so it finishes at 50ms with the
// frame unchanged and quiet. The deadline is 40ms, so the frame must not be
// accepted: a wait or settle that ends at its deadline cannot pass on a read that
// landed after it.
func TestFrameObserverDoesNotAcceptFrameReadAfterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("READY", false)
		changed := make(chan struct{}, 1)
		epoch := time.Now()
		observe := func() (*termemu.Snapshot, bool) {
			// Reads before 15ms are quick; the gap's read is slow.
			if time.Since(epoch) >= 15*time.Millisecond {
				time.Sleep(30 * time.Millisecond)
			}
			return src.observe()
		}
		obs := newFrameObserver(withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond}))
		defer obs.stop()
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		defer cancel()

		got, err := obs.next(ctx, nil)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Nil(t, got)
	})
}

// The settle's --max is checked the same way: the window of 20ms would have
// ended with the frame accepted at 50ms, but the read of the frame ends after the
// 40ms max, so settle reports that the screen kept changing rather than accepting
// it.
func TestAwaitQuietDoesNotAcceptFrameReadAfterMax(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("READY", false)
		changed := make(chan struct{}, 1)
		epoch := time.Now()
		observe := func() (*termemu.Snapshot, bool) {
			if time.Since(epoch) >= 15*time.Millisecond {
				time.Sleep(30 * time.Millisecond)
			}
			return src.observe()
		}
		w := withProgress(frameWatch{observe: observe, changed: changed, gap: 20 * time.Millisecond})
		got, err := awaitQuiet(t.Context(), w, 20*time.Millisecond, time.Now().Add(40*time.Millisecond))
		require.ErrorIs(t, err, ErrStillChanging)
		assert.Nil(t, got)
	})
}

// settle returns the frame it accepted, so a snapshot after it shows that frame
// and not a later reading of the screen.
func TestAwaitQuietReturnsTheFrameItAccepted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := newFrameSource("a", false)
		w := withProgress(frameWatch{observe: src.observe, changed: make(chan struct{}), gap: 20 * time.Millisecond})

		got, err := awaitQuiet(t.Context(), w, 100*time.Millisecond, time.Now().Add(time.Second))
		require.NoError(t, err)
		src.set("b", false)
		assert.Equal(t, "a", got.Text())
	})
}

// A change whose notification arrives more than a FrameGap late must not cost the
// wait its match. The first notification, at 0, starts the no-frame clock. "ready"
// is written at 19ms, and the gap at 20ms reads it as a change it has not been
// told about, so the observer must take that read as the baseline and judge the
// frame a gap later, at 40ms. The notification comes at 2.1s, past the no-frame
// timeout, so without the baseline the wait would fail with ErrNoFrame or return
// only when that late notification arrives.
func TestFrameObserverAcceptsStableFrameWhoseNotificationIsLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const gap = 20 * time.Millisecond
		src := newFrameSource("read", false)
		changed := make(chan struct{}, 1)
		obs := newFrameObserver(withProgress(frameWatch{observe: src.observe, changed: changed, gap: gap, noFrame: 2 * time.Second}))
		defer obs.stop()
		changed <- struct{}{}
		start := time.Now()

		time.AfterFunc(19*time.Millisecond, func() { src.set("ready", false) })
		time.AfterFunc(2100*time.Millisecond, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
		got, err := obs.next(t.Context(), nil)
		require.NoError(t, err)
		assert.Equal(t, "ready", got.Text())
		assert.LessOrEqual(t, time.Since(start), 19*time.Millisecond+2*gap)
	})
}

// withProgress fills in progress from observe for a watch built without a
// Screen. A fake source has no lock to read the generation under, so the frame
// read stands in for it. The production watch uses Screen.Progress.
func withProgress(w frameWatch) frameWatch {
	if w.progress == nil {
		w.progress = func() (uint64, bool) {
			snap, pending := w.observe()
			return snap.Generation, pending
		}
	}
	return w
}

// The predicate runs after the frame is read, so a match can end after the
// wait's deadline even though the frame was read in time. READY is read at 20ms,
// the match takes 30ms, and the timeout is 40ms, so the match ends at 50ms. The
// wait must fail there rather than report the match.
func TestDriverWaitDoesNotPassWhenMatchEndsAfterDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		d := mustDriver(t, term, Options{})
		slowMatch := func(*termemu.Snapshot) bool {
			time.Sleep(30 * time.Millisecond)
			return true
		}

		_, err := d.untilFrame(t.Context(), 40*time.Millisecond, false, false, slowMatch)
		require.EqualError(t, err, "timed out after 40ms")
	})
}

// The wait's timeout starts at entry. Reaching the screen can take time, since
// subscribing waits for the screen's lock, and that time is part of the timeout.
// Here the screen is slow to arrive, and the text is already on it, so the wait
// must still fail at its timeout rather than match after it.
func TestDriverWaitTimeoutCountsTimeBeforeSubscribe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		term.OnScreen = func() { time.Sleep(50 * time.Millisecond) }
		d := mustDriver(t, term, Options{})

		_, err := d.untilFrame(t.Context(), 40*time.Millisecond, false, false, func(s *termemu.Snapshot) bool {
			return s.Contains("READY")
		})
		require.EqualError(t, err, "timed out after 40ms")
	})
}

// settle's maximum has the same start as the wait's timeout. The screen is quiet
// and was quiet before settle began, but reaching it takes longer than the maximum,
// so settle must not report a quiet screen after its bound has passed.
func TestDriverSettleMaxCountsTimeBeforeSubscribe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		term := termfake.New(t, 20, 5)
		term.Emit("READY")
		term.OnScreen = func() { time.Sleep(50 * time.Millisecond) }
		d := mustDriver(t, term, Options{})

		_, err := d.settle(t.Context(), 20*time.Millisecond, 40*time.Millisecond, false)
		require.ErrorContains(t, err, "kept changing for 40ms")
	})
}

// The bound is the explicit maximum when one is given. Without one it is the
// default or twice the window, whichever is larger, so a long window is not cut
// short by a default that it can never fit under.
func TestSettleMax(t *testing.T) {
	cases := []struct {
		name     string
		window   time.Duration
		explicit time.Duration
		def      time.Duration
		want     time.Duration
	}{
		{name: "explicit wins", window: 150 * time.Millisecond, explicit: 300 * time.Millisecond, def: 5 * time.Second, want: 300 * time.Millisecond},
		{name: "default for a short window", window: 300 * time.Millisecond, def: 5 * time.Second, want: 5 * time.Second},
		{name: "twice a long window", window: 10 * time.Second, def: 5 * time.Second, want: 20 * time.Second},
		{name: "window at the default", window: 2500 * time.Millisecond, def: 5 * time.Second, want: 5 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, settleMax(tc.window, tc.explicit, tc.def))
		})
	}
}

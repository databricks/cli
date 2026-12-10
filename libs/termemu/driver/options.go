package driver

import (
	"context"
	"time"
)

// Options tunes a Driver. A zero duration selects the default shown on the field.
type Options struct {
	// WaitTimeout bounds Wait, WaitNot and WaitRegex. Default 10s.
	WaitTimeout time.Duration
	// SettleWindow is how long the screen must stay unchanged for Settle and
	// Snapshot. It must exceed the interval between the frames of any animation
	// the program draws, or a settle can return between two frames. Default 300ms.
	SettleWindow time.Duration
	// SettleMax bounds how long a settle may wait for a quiet screen. Default 5s,
	// or twice SettleWindow when that is longer, so a long window can end.
	SettleMax time.Duration
	// ExitTimeout bounds WaitExit and ExpectExit. Default 10s.
	ExitTimeout time.Duration
	// FrameGap is how long the screen must stay unchanged before its frame is a
	// boundary, which is what waits and settles judge. A program draws a frame in
	// several writes, so a frame read before the gap can be half drawn. The gap
	// must stay below the spinner period, or a wait would sit out a spinner
	// frame. Default 20ms. A terminal that reports its own boundaries (see
	// BoundaryReporter) is not gapped, so FrameGap does not apply to it.
	FrameGap time.Duration
	// NoFrameTimeout is how long a wait or settle may run without a frame
	// boundary while the program keeps writing. Then it fails with a message
	// that names the cause, rather than waiting out its own timeout. Default 2s.
	NoFrameTimeout time.Duration
	// RawTail returns the last bytes the program wrote, for failure views. It
	// may be nil. It is an option rather than a Terminal method, which keeps the
	// interface minimal: only failure reports use the bytes.
	RawTail func() []byte
}

func (o Options) withDefaults() Options {
	o.WaitTimeout = orDefault(o.WaitTimeout, 10*time.Second)
	o.SettleWindow = orDefault(o.SettleWindow, 300*time.Millisecond)
	o.SettleMax = orDefault(o.SettleMax, 5*time.Second)
	o.ExitTimeout = orDefault(o.ExitTimeout, 10*time.Second)
	o.FrameGap = orDefault(o.FrameGap, 20*time.Millisecond)
	o.NoFrameTimeout = orDefault(o.NoFrameTimeout, 2*time.Second)
	return o
}

// teardownWait bounds how long a killed program's output is drained before the
// failure is reported. It keeps a program that ignores KILL, or a grandchild
// holding the terminal, from holding the run open.
const teardownWait = 2 * time.Second

func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

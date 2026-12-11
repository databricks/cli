package driver

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// defaultFrameGap is FrameGap when it is unset, and the gap a Recorder judges
// frames by, so a recording keeps the frames a wait would accept.
const defaultFrameGap = 20 * time.Millisecond

// Options tunes a Driver. A zero duration selects the default shown on the field.
// A negative duration is refused by New.
type Options struct {
	// WaitTimeout bounds Wait, WaitNot and WaitRegex. Default 10s.
	WaitTimeout time.Duration
	// SettleWindow is how long the screen must stay unchanged for Settle and
	// SettleSnapshot. It must exceed the interval between the frames of any
	// animation the program draws, or a settle can return between two frames.
	// Default 300ms.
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
	// boundary while the program keeps writing. Then it fails with ErrNoFrame,
	// rather than waiting out its own timeout. Default 2s.
	NoFrameTimeout time.Duration
	// RawTail returns the last bytes the program wrote, for failure views. It
	// may be nil. It is an option rather than a Terminal method, which keeps the
	// interface minimal: only failure reports use the bytes.
	RawTail func() []byte
	// Recorder, if set, receives the input, resizes, signals and exit this Driver
	// performs, and the frames its captures return. The caller starts it with
	// Record and stops it after the run's output has drained. It may be nil.
	Recorder *Recorder
}

// validate refuses a negative duration. Zero is not refused: it selects the
// default, so the check comes before withDefaults.
func (o Options) validate() error {
	for _, f := range []struct {
		name string
		d    time.Duration
	}{
		{"WaitTimeout", o.WaitTimeout},
		{"SettleWindow", o.SettleWindow},
		{"SettleMax", o.SettleMax},
		{"ExitTimeout", o.ExitTimeout},
		{"FrameGap", o.FrameGap},
		{"NoFrameTimeout", o.NoFrameTimeout},
	} {
		if f.d < 0 {
			return fmt.Errorf("driver.Options.%s is negative (%v): zero selects the default, and a duration cannot be negative", f.name, f.d)
		}
	}
	return nil
}

func (o Options) withDefaults() Options {
	o.WaitTimeout = orDefault(o.WaitTimeout, 10*time.Second)
	o.SettleWindow = orDefault(o.SettleWindow, 300*time.Millisecond)
	o.SettleMax = orDefault(o.SettleMax, 5*time.Second)
	o.ExitTimeout = orDefault(o.ExitTimeout, 10*time.Second)
	o.FrameGap = orDefault(o.FrameGap, defaultFrameGap)
	o.NoFrameTimeout = orDefault(o.NoFrameTimeout, 2*time.Second)
	return o
}

func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}

// checkDuration refuses a negative duration passed to a call. Zero is passed on,
// since each call says whether zero selects a default or means no time.
func checkDuration(name string, d time.Duration) error {
	if d < 0 {
		return fmt.Errorf("negative %s %v", name, d)
	}
	return nil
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

var errNilPredicate = errors.New("nil predicate: nothing to test a frame with")

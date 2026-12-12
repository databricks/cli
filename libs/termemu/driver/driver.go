package driver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/databricks/cli/libs/termemu"
)

// MaxRepeat bounds the repeat count of Key. Nothing a terminal test types needs
// more.
const MaxRepeat = 10000

// Driver runs a program on a Terminal one call at a time. Each method is the step
// a tape command names, so the frame, settle and exit rules live in one place and
// a Go test sees what a tape would see.
//
// A method returns what it read and any failure as an error. It never reports a
// test failure and never writes to a Sink, so the caller decides how to show a
// failure; View gives it the screen and the raw tail to show. A Driver is for one
// goroutine at a time. It does not kill the program: whoever started the program
// closes it.
type Driver struct {
	term Terminal
	opts Options
	rec  *Recorder
}

// New returns a Driver for term, run under opts. A zero option is its default. It
// fails on a negative duration in opts.
func New(term Terminal, opts Options) (*Driver, error) {
	if err := opts.validate(); err != nil {
		return nil, err
	}
	return &Driver{term: term, opts: opts.withDefaults(), rec: opts.Recorder}, nil
}

// WaitOptions are the flags of Wait, WaitRegex and WaitFunc. A zero Timeout is
// Options.WaitTimeout.
type WaitOptions struct {
	// History also searches the scrollback.
	History bool
	Timeout time.Duration
}

// Type writes text to the program verbatim, as the type command does. No newline
// is added.
func (d *Driver) Type(ctx context.Context, text string) error {
	return d.write(ctx, []byte(text), 1, "")
}

// Key presses the key called name n times, as the key command does. Names are
// termemu's, see termemu.Key.
func (d *Driver) Key(ctx context.Context, name string, n int) error {
	data, ok := termemu.Key(name)
	if !ok {
		return fmt.Errorf("unknown key %q", name)
	}
	if n < 1 || n > MaxRepeat {
		return fmt.Errorf("invalid repeat count %d: want a whole number from 1 to %d", n, MaxRepeat)
	}
	return d.write(ctx, data, n, name)
}

// EOF writes the VEOF byte, Ctrl-D, as the eof command does.
func (d *Driver) EOF(ctx context.Context) error {
	return d.write(ctx, []byte{0x04}, 1, "")
}

// Wait returns the first boundary frame whose visible text contains text, as the
// wait command does. The text is checked with Needle.
func (d *Driver) Wait(ctx context.Context, text string, o WaitOptions) (*termemu.Snapshot, error) {
	if err := checkDuration("timeout", o.Timeout); err != nil {
		return nil, err
	}
	n, err := Needle(text)
	if err != nil {
		return nil, err
	}
	return d.wait(ctx, matcher{text: n, history: o.History}, false, o.Timeout)
}

// WaitNot returns the first boundary frame whose visible text no longer contains
// text, as the wait-not command does. A zero timeout is Options.WaitTimeout.
func (d *Driver) WaitNot(ctx context.Context, text string, timeout time.Duration) (*termemu.Snapshot, error) {
	if err := checkDuration("timeout", timeout); err != nil {
		return nil, err
	}
	n, err := Needle(text)
	if err != nil {
		return nil, err
	}
	return d.wait(ctx, matcher{text: n}, true, timeout)
}

// WaitRegex returns the first boundary frame whose text matches re, as the
// wait-regex command does. An empty pattern is refused, since it would match at
// once.
func (d *Driver) WaitRegex(ctx context.Context, re *regexp.Regexp, o WaitOptions) (*termemu.Snapshot, error) {
	if err := checkDuration("timeout", o.Timeout); err != nil {
		return nil, err
	}
	if re == nil || re.String() == "" {
		return nil, errors.New("empty pattern: nothing to wait for")
	}
	return d.wait(ctx, matcher{re: re, history: o.History}, false, o.Timeout)
}

// WaitFunc returns the first boundary frame that pred accepts. It is the wait for
// a condition a Go function can test, which a tape cannot express. pred sees only
// boundary frames: on a gapped terminal it never sees a frame that is still
// changing, and on a BoundaryReporter terminal it sees the screen after each
// write. A zero Timeout is Options.WaitTimeout.
func (d *Driver) WaitFunc(ctx context.Context, pred func(*termemu.Snapshot) bool, o WaitOptions) (*termemu.Snapshot, error) {
	if pred == nil {
		return nil, errNilPredicate
	}
	if err := checkDuration("timeout", o.Timeout); err != nil {
		return nil, err
	}
	return d.recorded(d.untilFrame(ctx, orDefault(o.Timeout, d.opts.WaitTimeout), o.History, false, pred))
}

// recorded records the frame a wait matched before the wait returns. The recorder
// samples the screen on its own, so it can see that frame only after the caller's
// next key, which would put the key before the screen it answered.
func (d *Driver) recorded(snap *termemu.Snapshot, err error) (*termemu.Snapshot, error) {
	if err == nil {
		d.rec.frame(snap)
	}
	return snap, err
}

// Settle returns the frame once the screen has stayed unchanged for window, as the
// settle command does. A zero window is Options.SettleWindow, and a zero max is
// Options.SettleMax, or twice the window when that is longer.
func (d *Driver) Settle(ctx context.Context, window, max time.Duration) (*termemu.Snapshot, error) {
	if err := checkDuration("settle window", window); err != nil {
		return nil, err
	}
	if err := checkDuration("settle maximum", max); err != nil {
		return nil, err
	}
	window = orDefault(window, d.opts.SettleWindow)
	if err := SettleBounds(window, max); err != nil {
		return nil, err
	}
	return d.settle(ctx, window, settleMax(window, max, d.opts.SettleMax), false)
}

// SettleSnapshot settles with the default window and returns the frame, as the
// snapshot command does without --now. all includes the scrollback.
func (d *Driver) SettleSnapshot(ctx context.Context, all bool) (*termemu.Snapshot, error) {
	snap, err := d.settle(ctx, d.opts.SettleWindow, settleMax(d.opts.SettleWindow, 0, d.opts.SettleMax), all)
	if err != nil {
		return nil, err
	}
	d.rec.frame(snap)
	return snap, nil
}

// Snapshot returns the screen with its held run committed, without waiting for a
// boundary, as the snapshot --now command does. The commit and the capture share
// one lock, so no write falls between them. Committing changes how a following
// mark lands, so a Go caller that only reads uses Preview.
func (d *Driver) Snapshot(all bool) *termemu.Snapshot {
	snap := d.term.Screen().FlushSnapshot(all)
	d.rec.frame(snap)
	return snap
}

// Preview returns the screen as a commit would show it, and changes nothing: the
// held run is drawn on a copy (see termemu.Screen.Preview). It is the capture a Go
// caller reads with, since a commit between two writes of one grapheme can split it.
func (d *Driver) Preview(all bool) *termemu.Snapshot {
	snap, _ := d.term.Screen().Preview(all)
	return snap
}

// Resize changes the terminal's size, as the resize command does.
func (d *Driver) Resize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > math.MaxUint16 || rows > math.MaxUint16 {
		return fmt.Errorf("invalid size %dx%d: want 1 to %d columns and rows", cols, rows, math.MaxUint16)
	}
	if err := d.term.Resize(cols, rows); err != nil {
		return err
	}
	d.rec.resize(cols, rows)
	return nil
}

// Signal sends sig to the program, as the signal command does.
func (d *Driver) Signal(sig os.Signal) error {
	if err := d.term.Signal(sig); err != nil {
		return err
	}
	d.rec.signal(sig)
	return nil
}

// Sleep returns after dur, or with ctx's error when ctx ends first. A tape uses it
// for the sleep command, which a test should avoid in favor of a wait.
func (d *Driver) Sleep(ctx context.Context, dur time.Duration) error {
	if err := checkDuration("sleep", dur); err != nil {
		return err
	}
	return sleepCtx(ctx, dur)
}

// View is what a failure shows of the program: the screen and the raw tail at the
// moment of the call. The screen includes the held run, as a commit would show it.
type View struct {
	Screen *termemu.Snapshot
	// Tail is the last bytes the program wrote, as Options.RawTail returns them.
	Tail []byte
}

// View captures the failure view now. A caller that needs the screen as it was at
// an earlier failure keeps the View it took then.
func (d *Driver) View() View {
	v := View{Screen: d.Preview(false)}
	if d.opts.RawTail != nil {
		v.Tail = d.opts.RawTail()
	}
	return v
}

// Drain reads the output that follows an exit, until the Terminal's own bound ends
// it or ctx does. A truncation is returned as truncated, since a caller shows it as a
// note; any other drain error is returned as err. ctx is honored: a caller that
// needs the drain to finish regardless must detach it itself.
func (d *Driver) Drain(ctx context.Context) (truncated bool, err error) {
	return splitDrain(d.term.Drain(ctx))
}

// write sends data to the program repeat times. A lone Esc is followed by the
// disambiguation delay, so a program is less likely to read the next bytes in the
// same read and take them for an Alt-modified key.
func (d *Driver) write(ctx context.Context, data []byte, repeat int, key string) error {
	for range repeat {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := d.term.WriteContext(ctx, data); err != nil {
			// A write waits only when the program's input queue is full, so an
			// interrupted write names that queue as the reason.
			if ctx.Err() != nil {
				return fmt.Errorf("the program's input queue is full and did not drain before the run ended: %w", ctx.Err())
			}
			return err
		}
		d.rec.input(key, data)
		if string(data) == "\x1b" {
			if err := sleepCtx(ctx, termemu.EscDisambiguationDelay); err != nil {
				return err
			}
		}
	}
	return nil
}

// matcher is what Wait, WaitNot and WaitRegex look for.
type matcher struct {
	text    string
	re      *regexp.Regexp
	history bool
}

func (m matcher) match(s *termemu.Snapshot) bool {
	hay := s.Text()
	if m.history {
		hay = s.TextWithScrollback()
	}
	if m.re != nil {
		return m.re.MatchString(hay)
	}
	return strings.Contains(hay, m.text)
}

// wait is untilFrame for a matcher, the form Wait, WaitNot and WaitRegex share.
func (d *Driver) wait(ctx context.Context, m matcher, negate bool, timeout time.Duration) (*termemu.Snapshot, error) {
	return d.recorded(d.untilFrame(ctx, orDefault(timeout, d.opts.WaitTimeout), m.history, negate, func(s *termemu.Snapshot) bool {
		return m.match(s) != negate
	}))
}

// Needle returns the text a wait looks for. Rows are read without trailing spaces,
// so a needle that kept them could never match the end of a row.
func Needle(s string) (string, error) {
	n := strings.TrimRight(s, " ")
	if n == "" {
		return "", errors.New("empty text: nothing to wait for")
	}
	return n, nil
}

// SettleBounds refuses a window that leaves no time before an explicit maximum.
// The settle could not pass even on a static screen, so the failure would blame the
// screen. A window equal to the maximum is refused as well, because the maximum's
// deadline is set before the quiet timer starts, so the deadline always ends the
// settle first. A zero max means the default and is never refused here, since the
// default is not known until the Driver is built.
func SettleBounds(window, max time.Duration) error {
	if max > 0 && window >= max {
		return fmt.Errorf("settle window %v leaves no time before the maximum %v; "+
			"the screen cannot stay unchanged for the whole window before its maximum wait ends", window, max)
	}
	return nil
}

// settleMax returns the bound a settle runs under. An explicit maximum is used as
// given. Without one the bound is the default or twice the window, whichever is
// larger, so a window longer than the default still has room to end on a screen
// that is quiet.
func settleMax(window, explicit, def time.Duration) time.Duration {
	if explicit > 0 {
		return explicit
	}
	return max(def, 2*window)
}

// splitDrain separates the truncation from the other outcomes a drain reports.
// Drain joins them, so both can be present, and the caller reports each one.
func splitDrain(err error) (truncated bool, rest error) {
	if err == nil {
		return false, nil
	}
	parts := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		parts = joined.Unwrap()
	}
	var keep []error
	for _, e := range parts {
		if errors.Is(e, termemu.ErrOutputTruncated) {
			truncated = true
			continue
		}
		keep = append(keep, e)
	}
	return truncated, errors.Join(keep...)
}

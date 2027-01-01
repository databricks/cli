package retry

import (
	"context"
	"sync"
	"time"

	"github.com/databricks/cli/libs/env"
)

// FakeClockVariable names the environment variable that puts the waits of Sleep, WithTimeout and
// Poll on a fake clock. Tests against the fake server set it: the server answers at once, so a
// pause between two reads only costs wall time. With it set, Sleep returns at once and a timeout
// expires once the sleeps under it add up to it, so a wait that runs out of time still makes the
// same reads.
const FakeClockVariable = "DATABRICKS_TEST_FAKE_CLOCK"

// OnFakeClock reports whether FakeClockVariable is set, for a wait that has to take another path
// to be on the fake clock, such as one that replaces an SDK waiter.
func OnFakeClock(ctx context.Context) bool {
	on, _ := env.GetBool(ctx, FakeClockVariable)
	return on
}

// Sleep waits for d, or until ctx is done, and then returns ctx.Err(). On the fake clock it returns
// at once, counting d toward the timeouts that WithTimeout attached to ctx.
func Sleep(ctx context.Context, d time.Duration) error {
	if !OnFakeClock(ctx) {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	// A real sleep ends at the first timeout that ends ctx, so it charges no budget past that.
	// A StartDeadline budget has no cancel: its context doesn't end at the limit. A pause of zero
	// or less takes no time.
	charge := max(d, 0)
	for b := budgetFrom(ctx); b != nil; b = b.parent {
		if b.cancel != nil {
			charge = min(charge, max(b.remaining(), 0))
		}
	}
	// A context derived from a timeout learns that it ended from a goroutine, so report the
	// timeouts this sleep ran out without waiting for ctx to end.
	expired := false
	for b := budgetFrom(ctx); b != nil; b = b.parent {
		if b.spend(charge) && b.cancel != nil {
			expired = true
		}
		if b.alsoSpends != nil {
			b.alsoSpends.spend(charge)
		}
	}
	if expired {
		if err := ctx.Err(); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}
	return ctx.Err()
}

// WithSleepLimit calls onExpire once the Sleep calls under the returned context have slept for
// timeout on the fake clock, and returns ctx unchanged on the real one. It is for a caller that
// keeps a real timer for the timeout because it ends its context in its own way, such as with a
// cancel cause.
func WithSleepLimit(ctx context.Context, timeout time.Duration, onExpire func()) context.Context {
	if !OnFakeClock(ctx) {
		return ctx
	}
	b := newBudget(ctx, timeout, onExpire)
	return context.WithValue(ctx, budgetKey{}, b)
}

// WithTimeout is context.WithTimeout. On the fake clock the context also ends, with
// context.DeadlineExceeded, once the Sleep calls under it have slept for timeout. The real timeout
// stays, for the waits that don't go through Sleep, such as the SDK's waiters.
func WithTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if !OnFakeClock(ctx) {
		return context.WithTimeout(ctx, timeout)
	}
	realCtx, cancelReal := context.WithTimeout(ctx, timeout)
	fake := &fakeTimeoutContext{Context: nil, done: make(chan struct{}), mu: sync.Mutex{}, err: nil}
	b := newBudget(ctx, timeout, func() { fake.end(context.DeadlineExceeded) })
	b.endsContextDeadline = true
	fake.Context = context.WithValue(realCtx, budgetKey{}, b)
	stop := context.AfterFunc(realCtx, func() { fake.end(realCtx.Err()) })
	return fake, func() {
		stop()
		fake.end(context.Canceled)
		cancelReal()
	}
}

// fakeTimeoutContext ends when its budget runs out, as well as when the real timeout or the parent
// ends it. It has its own Done and Err: contexts derived from a context.WithCancel would take that
// one's context.Canceled, where a timeout reports context.DeadlineExceeded.
type fakeTimeoutContext struct {
	context.Context
	done chan struct{}
	mu   sync.Mutex
	err  error
}

func (c *fakeTimeoutContext) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
		close(c.done)
	}
}

func (c *fakeTimeoutContext) Done() <-chan struct{} {
	return c.done
}

// Err ends c when the parent or the real timeout has, without waiting for the AfterFunc goroutine.
func (c *fakeTimeoutContext) Err() error {
	if err := c.Context.Err(); err != nil {
		c.end(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// TimeLeft is ctx.Deadline as time left. On the fake clock it is the least of that and the fake time
// left on the WithTimeout timeouts of ctx, the ones that are context deadlines on the real clock.
func TimeLeft(ctx context.Context) (time.Duration, bool) {
	deadline, ok := ctx.Deadline()
	left := time.Until(deadline)
	for b := budgetFrom(ctx); b != nil; b = b.parent {
		if b.endsContextDeadline && (!ok || b.remaining() < left) {
			left, ok = b.remaining(), true
		}
	}
	return left, ok
}

// HasFakeLimit reports whether a time limit of this package is on ctx, on the fake clock. A pause
// outside all of them may be under a real timer, such as an SDK waiter's, that Sleep can't advance.
func HasFakeLimit(ctx context.Context) bool {
	return budgetFrom(ctx) != nil
}

// InPoll reports whether ctx is that of a Poll callback on the fake clock, whose pauses count
// toward the poll's timeout.
func InPoll(ctx context.Context) bool {
	for b := budgetFrom(ctx); b != nil; b = b.parent {
		if b.alsoSpends != nil {
			return true
		}
	}
	return false
}

// WithRealClock returns ctx with Sleep and the time limits under it back on the real clock.
func WithRealClock(ctx context.Context) context.Context {
	return env.Set(ctx, FakeClockVariable, "false")
}

// Deadline is a time limit that a loop checks between its Sleep calls.
type Deadline struct {
	end    time.Time
	budget *budget
}

// StartDeadline starts a time limit of d for a loop that pauses with Sleep on the returned
// context. Unlike WithTimeout, the context doesn't end at the limit: requests made on it run to
// completion, and the loop decides what to do once the limit has passed. On the fake clock the
// limit passes once the sleeps on the context add up to d, or once d of real time has passed, for
// a loop whose pauses are too short to spend it.
func StartDeadline(ctx context.Context, d time.Duration) (context.Context, *Deadline) {
	dl := &Deadline{end: time.Now().Add(d), budget: nil}
	if !OnFakeClock(ctx) {
		return ctx, dl
	}
	dl.budget = newBudget(ctx, d, nil)
	return context.WithValue(ctx, budgetKey{}, dl.budget), dl
}

// Remaining is the time left until the limit, zero or negative once it has passed.
func (dl *Deadline) Remaining() time.Duration {
	left := time.Until(dl.end)
	if dl.budget != nil {
		left = min(left, dl.budget.remaining())
	}
	return left
}

// Passed reports whether the limit has passed.
func (dl *Deadline) Passed() bool {
	return dl.Remaining() <= 0 || (dl.budget != nil && dl.budget.isExpired())
}

type budgetKey struct{}

func budgetFrom(ctx context.Context) *budget {
	b, _ := ctx.Value(budgetKey{}).(*budget)
	return b
}

// budget is the fake time left until a WithTimeout context ends. Sleeps that run at once under one
// context each spend it in full, where real ones would overlap, so a timeout bounds one wait.
type budget struct {
	parent *budget
	cancel func()
	// endsContextDeadline marks a WithTimeout budget, which is a context deadline on the real clock.
	endsContextDeadline bool
	// alsoSpends is a timeout that the sleeps under this budget count toward without being cut
	// short by it: a Poll's, for the context its callback gets.
	alsoSpends *budget

	mu      sync.Mutex
	left    time.Duration
	expired bool
}

// newBudget starts a budget of left under the budgets of ctx. A budget of zero or less has run out:
// a real timer of that length has already fired.
func newBudget(ctx context.Context, left time.Duration, cancel func()) *budget {
	b := &budget{parent: budgetFrom(ctx), cancel: cancel, endsContextDeadline: false, alsoSpends: nil, mu: sync.Mutex{}, left: left, expired: left <= 0}
	if b.expired && cancel != nil {
		cancel()
	}
	return b
}

// spend counts d toward the budget and reports whether it has run out.
func (b *budget) spend(d time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.expired {
		return true
	}
	b.left -= d
	if b.left <= 0 {
		b.expired = true
		if b.cancel != nil {
			b.cancel()
		}
	}
	return b.expired
}

func (b *budget) remaining() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.left
}

func (b *budget) isExpired() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.expired
}

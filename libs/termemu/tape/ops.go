package tape

import (
	"os"
	"regexp"
	"time"
)

// op is one parsed command. The runner switches on the concrete type.
type op interface {
	source() base
}

// base records where an op came from. The raw text is kept for error messages
// and for the steps shown with each snapshot.
type base struct {
	// line is 1-based. It is 0 for the implicit wait-exit at the end of a tape.
	line int
	raw  string
}

func (b base) source() base { return b }

// typeOp writes text to the program verbatim.
type typeOp struct {
	base
	text string
}

// keyOp presses a named key repeat times.
type keyOp struct {
	base
	name   string
	repeat int
}

type eofOp struct {
	base
}

// waitOp waits until the screen contains text, or matches re when re is set, or
// stops containing text when negate is set.
type waitOp struct {
	base
	text    string
	re      *regexp.Regexp
	history bool // search the scrollback too
	negate  bool
	timeout time.Duration // zero means the default
}

type settleOp struct {
	base
	window time.Duration // zero means the default
	max    time.Duration // zero means the default
}

type snapshotOp struct {
	base
	name string
	now  bool
	all  bool
}

type resizeOp struct {
	base
	cols, rows int
}

type signalOp struct {
	base
	sig os.Signal
}

type sleepOp struct {
	base
	d time.Duration
}

type waitExitOp struct {
	base
	timeout time.Duration // zero means the default
}

type expectExitOp struct {
	base
	code    int
	timeout time.Duration // zero means the default
}

type expectSignalOp struct {
	base
	sig     os.Signal
	name    string
	timeout time.Duration // zero means the default
}

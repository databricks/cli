package tape

import (
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/databricks/cli/libs/termemu"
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

// writeOp sends data to the program repeat times. type and key both use it.
type writeOp struct {
	base
	data   []byte
	repeat int
}

// waitOp waits until the screen matches m, or stops matching when negate is set.
type waitOp struct {
	base
	m       matcher
	negate  bool
	timeout time.Duration // zero means Options.WaitTimeout
}

type settleOp struct {
	base
	window time.Duration // zero means Options.SettleWindow
	max    time.Duration // zero means Options.SettleMax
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
	timeout time.Duration // zero means Options.ExitTimeout
}

type expectExitOp struct {
	base
	code    int
	timeout time.Duration // zero means Options.ExitTimeout
}

type expectSignalOp struct {
	base
	sig     os.Signal
	name    string
	timeout time.Duration // zero means Options.ExitTimeout
}

// matcher is what wait, wait-not and wait-regex look for. Exactly one of text
// and re is used; re is set for wait-regex.
type matcher struct {
	text    string
	re      *regexp.Regexp
	history bool // search the scrollback too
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

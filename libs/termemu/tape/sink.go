package tape

import (
	"errors"

	"github.com/databricks/cli/libs/termemu"
)

// Frame is one captured screen and the tape lines that led to it.
type Frame struct {
	Name string
	// Steps are the tape lines run since the previous frame, in order.
	Steps []string
	// Scrollback renders the scrollback above the visible rows, as --all does
	// in the text report.
	Scrollback bool
	Snapshot   *termemu.Snapshot
}

// Sink receives what a run produces. An error from any method stops the run and
// is returned from Runner.Run. Failure is called at most once, for the error
// that ended the run.
type Sink interface {
	// Snapshot receives each capture, in tape order.
	Snapshot(f Frame) error
	// Exit receives the exit status, from wait-exit, expect-exit or expect-signal
	// or the implicit wait at the end of the tape.
	Exit(status termemu.ExitStatus) error
	// Note receives a remark about the run that does not fail it, such as output
	// cut off after the exit. The runner calls it after Exit.
	Note(text string) error
	// Failure receives the error, the screen as it was when the run failed, and
	// the last bytes the program wrote, if Options.RawTail was set. truncated
	// reports that the terminal stayed open after the exit and the drain gave up.
	// It comes from the drain, not from rawTail: the tail is read at the failure,
	// before that drain, so it may not carry the marker the PTY adds.
	Failure(err error, screen *termemu.Snapshot, rawTail []byte, truncated bool) error
}

// MultiSink sends every call to each sink, in order. A sink that fails does not
// keep the others from receiving the call: the failure report of a run is what a
// reviewer reads, so it must reach every sink that can still write it. The errors
// are joined.
func MultiSink(sinks ...Sink) Sink {
	return multiSink(sinks)
}

type multiSink []Sink

func (m multiSink) Snapshot(f Frame) error {
	var errs []error
	for _, s := range m {
		errs = append(errs, s.Snapshot(f))
	}
	return errors.Join(errs...)
}

func (m multiSink) Exit(status termemu.ExitStatus) error {
	var errs []error
	for _, s := range m {
		errs = append(errs, s.Exit(status))
	}
	return errors.Join(errs...)
}

func (m multiSink) Note(text string) error {
	var errs []error
	for _, s := range m {
		errs = append(errs, s.Note(text))
	}
	return errors.Join(errs...)
}

func (m multiSink) Failure(err error, screen *termemu.Snapshot, rawTail []byte, truncated bool) error {
	var errs []error
	for _, s := range m {
		errs = append(errs, s.Failure(err, screen, rawTail, truncated))
	}
	return errors.Join(errs...)
}

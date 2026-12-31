package termemu

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ErrOutputTruncated reports that the terminal stayed open after a program
// exited, and the drain gave up on it. The screen then lacks the tail of the
// output, usually because a grandchild inherited the terminal and kept it open.
// ptyterm.Session.Drain returns it, and tape reports it as a note.
var ErrOutputTruncated = errors.New("output truncated: the terminal stayed open after the process exited")

// ExitStatus is how a driven process ended.
//
// It lives in this package, the lowest layer, so that the PTY and tape layers
// can share it without depending on each other.
type ExitStatus struct {
	// Code is the exit code. It is meaningless when Signal is set.
	Code int
	// Signal is the signal that killed the process, or nil if it exited.
	Signal os.Signal
	// Killed reports that the harness sent the signal that ended the process: the
	// run's context ended, or Close escalated. The status then describes the
	// harness's action, not the program's own exit, so it is not reported as one.
	Killed bool
}

// String formats the status as "exit code: 0" or "exit signal: SIGINT".
func (e ExitStatus) String() string {
	if e.Signal == nil {
		return fmt.Sprintf("exit code: %d", e.Code)
	}
	return "exit signal: " + signalName(e.Signal)
}

// signalName uses the POSIX names. syscall.Signal.String reports SIGINT as
// "interrupt", which would not match what the user typed or sent.
func signalName(s os.Signal) string {
	switch s {
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	}
	return s.String()
}

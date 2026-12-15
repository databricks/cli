//go:build unix

package ptyterm

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/databricks/cli/libs/termemu"
	"github.com/stretchr/testify/assert"
)

// ECHILD, which the wait reports when SIGCHLD is ignored, leaves no status. Exited
// must not report a zero status for it.
func TestExitedReportsWaitErrorWithoutStatus(t *testing.T) {
	waitErr := errors.New("wait: no child processes")
	s := &Session{exited: make(chan struct{}), waitErr: waitErr}
	close(s.exited)
	status, ok, err := s.Exited()
	assert.False(t, ok)
	assert.Equal(t, termemu.ExitStatus{}, status)
	assert.ErrorIs(t, err, waitErr)
}

// The harness marks a status Killed only when the leader died of a signal the
// harness sent. The race between the leader exiting on its own and the group
// kill cannot be forced reliably on a real PTY, so these cases give each outcome
// of that race directly. Attribution is per signal: a leader that died of TERM
// after the harness only sent KILL did not die of the harness's kill.
func TestHarnessStatus(t *testing.T) {
	cases := []struct {
		name   string
		status termemu.ExitStatus
		sent   harnessSent
		want   termemu.ExitStatus
	}{
		{
			name:   "cancel sent KILL and leader died of it",
			status: termemu.ExitStatus{Signal: os.Kill},
			sent:   harnessSent{kill: true},
			want:   termemu.ExitStatus{Signal: os.Kill, Killed: true},
		},
		{
			name:   "teardown sent TERM and leader died of it",
			status: termemu.ExitStatus{Signal: syscall.SIGTERM},
			sent:   harnessSent{term: true},
			want:   termemu.ExitStatus{Signal: syscall.SIGTERM, Killed: true},
		},
		{
			name:   "teardown sent TERM then KILL and leader died of KILL",
			status: termemu.ExitStatus{Signal: os.Kill},
			sent:   harnessSent{term: true, kill: true},
			want:   termemu.ExitStatus{Signal: os.Kill, Killed: true},
		},
		{
			name:   "cancel sent only KILL and leader died of TERM on its own",
			status: termemu.ExitStatus{Signal: syscall.SIGTERM},
			sent:   harnessSent{kill: true},
			want:   termemu.ExitStatus{Signal: syscall.SIGTERM},
		},
		{
			name:   "teardown sent only TERM and leader died of KILL on its own",
			status: termemu.ExitStatus{Signal: os.Kill},
			sent:   harnessSent{term: true},
			want:   termemu.ExitStatus{Signal: os.Kill},
		},
		{
			name:   "kill sent but leader exited on its own first",
			status: termemu.ExitStatus{Code: 5},
			sent:   harnessSent{kill: true},
			want:   termemu.ExitStatus{Code: 5},
		},
		{
			name:   "kill sent but leader died of another signal first",
			status: termemu.ExitStatus{Signal: syscall.SIGSEGV},
			sent:   harnessSent{kill: true},
			want:   termemu.ExitStatus{Signal: syscall.SIGSEGV},
		},
		{
			name:   "no signal sent",
			status: termemu.ExitStatus{Signal: os.Kill},
			sent:   harnessSent{},
			want:   termemu.ExitStatus{Signal: os.Kill},
		},
		{
			name:   "caller sent TERM and harness sent TERM too, leader died of TERM",
			status: termemu.ExitStatus{Signal: syscall.SIGTERM},
			sent:   harnessSent{term: true, callerTerm: true},
			want:   termemu.ExitStatus{Signal: syscall.SIGTERM},
		},
		{
			name:   "caller sent TERM and harness then sent KILL, leader died of KILL",
			status: termemu.ExitStatus{Signal: os.Kill},
			sent:   harnessSent{kill: true, callerTerm: true},
			want:   termemu.ExitStatus{Signal: os.Kill, Killed: true},
		},
		{
			name:   "caller sent KILL and harness sent KILL too, leader died of KILL",
			status: termemu.ExitStatus{Signal: os.Kill},
			sent:   harnessSent{kill: true, callerKill: true},
			want:   termemu.ExitStatus{Signal: os.Kill},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, harnessStatus(c.status, c.sent))
		})
	}
}

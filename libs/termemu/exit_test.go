package termemu

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExitStatusString(t *testing.T) {
	tests := []struct {
		name   string
		status ExitStatus
		want   string
	}{
		{name: "exit zero", status: ExitStatus{Code: 0}, want: "exit code: 0"},
		{name: "exit nonzero", status: ExitStatus{Code: 3}, want: "exit code: 3"},
		{name: "interrupt", status: ExitStatus{Signal: os.Interrupt}, want: "exit signal: SIGINT"},
		{name: "kill", status: ExitStatus{Signal: os.Kill}, want: "exit signal: SIGKILL"},
		{name: "term", status: ExitStatus{Signal: syscall.SIGTERM}, want: "exit signal: SIGTERM"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.status.String())
		})
	}
}

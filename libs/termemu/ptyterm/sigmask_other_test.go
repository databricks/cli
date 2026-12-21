//go:build unix && !linux

package ptyterm_test

import (
	"os"
	"os/exec"
)

// startBlocked starts cmd as is: outside Linux, ptyterm does not unblock an
// inherited mask (see clearThreadMask), so the helper starts unblocked.
func startBlocked(cmd *exec.Cmd, _ []os.Signal) error {
	return cmd.Start()
}

//go:build unix && !linux

package ptyterm_test

import (
	"os"
	"os/exec"
	"testing"
)

// startBlocked starts cmd as is: outside Linux, ptyterm does not clear an
// inherited mask (see clearThreadMask), so the helper starts unblocked.
func startBlocked(_ *testing.T, cmd *exec.Cmd, _ []os.Signal) error {
	return cmd.Start()
}

func requireInheritedBlock(*testing.T, os.Signal) {}

//go:build linux

package ptyterm_test

import (
	"os"
	"os/exec"
	"runtime"

	"github.com/databricks/cli/libs/termemu/ptyterm"
)

// startBlocked starts cmd with sigs blocked, as a runner whose own mask blocks
// them would. The child gets the mask of the thread that forks it.
func startBlocked(cmd *exec.Cmd, sigs []os.Signal) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restore, err := ptyterm.BlockOnThread(sigs)
	if err != nil {
		return err
	}
	defer restore()
	return cmd.Start()
}

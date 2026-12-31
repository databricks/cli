//go:build !windows

package invariant

import (
	"os/exec"
	"syscall"
)

const canKillProcessGroup = true

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessGroup kills the group that setProcessGroup made pid the leader of.
func killProcessGroup(pid int) error {
	return syscall.Kill(-pid, syscall.SIGKILL)
}

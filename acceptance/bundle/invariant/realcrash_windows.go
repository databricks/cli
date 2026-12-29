package invariant

import (
	"errors"
	"os/exec"
)

// Windows has no process groups to kill with one signal; RealCrash skips.
const canKillProcessGroup = false

func setProcessGroup(*exec.Cmd) {}

func killProcessGroup(int) error {
	return errors.New("process groups need Unix")
}

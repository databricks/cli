//go:build !unix

package acceptance_test

import "os/exec"

// Only the script itself is killed on timeout; killing its whole process tree
// would need a Windows Job Object.
func startScript(cmd *exec.Cmd) error {
	return cmd.Start()
}

func scriptExited(*exec.Cmd) {}

func killScript(cmd *exec.Cmd) error {
	return cmd.Process.Kill()
}

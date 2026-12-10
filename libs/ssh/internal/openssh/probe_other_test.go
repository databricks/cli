//go:build !unix

package openssh

import "testing"

// assertDescendantStopped does nothing here: off Unix, libs/process stops only the probed
// command itself, not its descendants.
func assertDescendantStopped(t *testing.T, pid int) {}

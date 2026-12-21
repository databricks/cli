//go:build unix && !linux

package ptyterm

// clearThreadMask does nothing here: x/sys has no thread signal mask call
// outside Linux, so a child on these systems keeps a mask its parent inherited.
func clearThreadMask() (restore func(), err error) {
	return func() {}, nil
}

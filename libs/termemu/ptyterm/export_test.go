//go:build unix

package ptyterm

import "time"

// RawTailSize is how many bytes RawTail keeps.
const RawTailSize = rawTailSize

// SetDrainLimit sets the drain cap for the sessions Start creates from now on,
// and returns a function that restores the previous cap. A test that waits for
// the cap uses it to keep the run short. Tests that use it must not run in
// parallel, since the cap is package state.
func SetDrainLimit(limit time.Duration) (restore func()) {
	old := drainLimit
	drainLimit = limit
	return func() { drainLimit = old }
}

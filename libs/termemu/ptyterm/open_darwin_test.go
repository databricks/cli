//go:build darwin

package ptyterm

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// The race behind errRedriveOpen needs concurrent opens at the right moment, so
// the test makes the first opens lose it instead of waiting for the kernel to.
func TestOpenMasterRetriesLostPtmxRace(t *testing.T) {
	calls := 0
	master, err := openMaster(func() (*os.File, error) {
		calls++
		if calls <= 2 {
			return nil, &os.PathError{Op: "open", Path: "/dev/ptmx", Err: errRedriveOpen}
		}
		return openPtmx()
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = master.Close() })
	assert.Equal(t, 3, calls)
}

func TestOpenMasterGivesUpAfterAttempts(t *testing.T) {
	calls := 0
	_, err := openMaster(func() (*os.File, error) {
		calls++
		return nil, &os.PathError{Op: "open", Path: "/dev/ptmx", Err: errRedriveOpen}
	})
	assert.ErrorIs(t, err, errRedriveOpen)
	assert.Equal(t, ptmxOpenAttempts, calls)
}

// Other errors are not a lost race, so they come back from the first open.
func TestOpenMasterReturnsOtherErrors(t *testing.T) {
	calls := 0
	_, err := openMaster(func() (*os.File, error) {
		calls++
		return nil, &os.PathError{Op: "open", Path: "/dev/ptmx", Err: unix.ENXIO}
	})
	assert.ErrorIs(t, err, unix.ENXIO)
	assert.Equal(t, 1, calls)
}

// The message the race produced in CI, so the constant matches the errno a
// darwin open returns.
func TestErrRedriveOpenIsErrnoMinusSix(t *testing.T) {
	assert.Equal(t, "errno -6", errRedriveOpen.Error())
}

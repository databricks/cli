package installer

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errLocked = errors.New("locked")

func isErrLocked(err error) bool { return errors.Is(err, errLocked) }

func TestRetryWhileRetriesUntilSuccess(t *testing.T) {
	calls := 0
	err := retryWhile(t.Context(), func() error {
		calls++
		if calls < 3 {
			return errLocked
		}
		return nil
	}, isErrLocked, 200*time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 3, calls)
}

func TestRetryWhileStopsOnPermanentError(t *testing.T) {
	permanent := errors.New("permanent")
	calls := 0
	err := retryWhile(t.Context(), func() error {
		calls++
		return permanent
	}, isErrLocked, 200*time.Millisecond)
	require.ErrorIs(t, err, permanent)
	assert.Equal(t, 1, calls)
}

func TestRetryWhileGivesUpAfterBudget(t *testing.T) {
	budget := 200 * time.Millisecond
	calls := 0
	start := time.Now()
	err := retryWhile(t.Context(), func() error {
		calls++
		return errLocked
	}, isErrLocked, budget)
	elapsed := time.Since(start)
	require.ErrorIs(t, err, errLocked)
	assert.Greater(t, calls, 1)
	assert.Less(t, elapsed, budget+fileLockRetryMaxWait)
}

func TestIsFileLockErrorOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses renames of open files")
	}
	assert.False(t, isFileLockError(&os.LinkError{Op: "rename", Old: "/a", New: "/b", Err: syscall.EACCES}))
}

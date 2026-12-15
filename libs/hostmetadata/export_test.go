package hostmetadata

import (
	"testing"
	"time"
)

// SetRetryFetchWithin overrides retryFetchWithin for the duration of the test.
func SetRetryFetchWithin(t *testing.T, d time.Duration) {
	old := retryFetchWithin
	retryFetchWithin = d
	t.Cleanup(func() { retryFetchWithin = old })
}

// SetRetryFetchTimeout overrides retryFetchTimeout for the duration of the test.
func SetRetryFetchTimeout(t *testing.T, d time.Duration) {
	old := retryFetchTimeout
	retryFetchTimeout = d
	t.Cleanup(func() { retryFetchTimeout = old })
}

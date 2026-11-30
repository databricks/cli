package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeFetch returns errServerMetadata for the first notReady calls, then meta.
func fakeFetch(notReady int, meta serverMetadata) (func(context.Context) (serverMetadata, error), *int) {
	calls := 0
	return func(context.Context) (serverMetadata, error) {
		calls++
		if calls <= notReady {
			return serverMetadata{}, errors.Join(errServerMetadata, errors.New("metadata.json not found"))
		}
		return meta, nil
	}, &calls
}

func alive(context.Context) error { return nil }

func TestWaitForExternalServerWaitsUntilReady(t *testing.T) {
	want := serverMetadata{UserName: "root", Port: 7772, ClusterID: "1130-215626-abcd1234-cnx"}
	fetch, calls := fakeFetch(2, want)

	got, err := waitForExternalServer(t.Context(), fetch, alive, time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.Equal(t, 3, *calls)
}

func TestWaitForExternalServerStopsWhenRunEnds(t *testing.T) {
	fetch, calls := fakeFetch(100, serverMetadata{})
	runEnded := errors.New("run 123 ended: FAILED")

	_, err := waitForExternalServer(t.Context(), fetch, func(context.Context) error { return runEnded }, time.Second, time.Millisecond)

	require.ErrorIs(t, err, runEnded)
	assert.Equal(t, 1, *calls)
}

func TestWaitForExternalServerFinalFetchError(t *testing.T) {
	checked := false
	fetch := func(context.Context) (serverMetadata, error) { return serverMetadata{}, errDriverProxyForbidden }

	_, err := waitForExternalServer(t.Context(), fetch, func(context.Context) error { checked = true; return nil }, time.Second, time.Millisecond)

	require.ErrorIs(t, err, errDriverProxyForbidden)
	assert.False(t, checked, "a final error must not wait on the run")
}

func TestWaitForExternalServerTimesOut(t *testing.T) {
	fetch, _ := fakeFetch(1000, serverMetadata{})

	_, err := waitForExternalServer(t.Context(), fetch, alive, 20*time.Millisecond, 5*time.Millisecond)

	require.ErrorIs(t, err, errServerMetadata)
	assert.Contains(t, err.Error(), "did not start within 20ms")
}

func TestWaitForExternalServerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	fetch, _ := fakeFetch(1000, serverMetadata{})
	check := func(context.Context) error { cancel(); return nil }

	_, err := waitForExternalServer(ctx, fetch, check, time.Hour, time.Minute)

	require.ErrorIs(t, err, context.Canceled)
}

func TestValidateExternalServerNeedsConnectionName(t *testing.T) {
	opts := ClientOptions{ClusterID: "0123-456789-abcdefgh", ExternalServerCheck: alive}
	assert.ErrorContains(t, opts.Validate(), "requires a connection name")

	// The other fields are what Validate requires of any connection.
	opts = ClientOptions{ConnectionName: "air-run-1", ExternalServerCheck: alive, MaxClients: 1, ShutdownDelay: time.Minute, HandoverTimeout: time.Minute, ServerTimeout: time.Hour}
	assert.NoError(t, opts.Validate())
}

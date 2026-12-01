package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const runComputeID = "1130-215626-abcd1234-cnx"

// fetchSequence returns each result in turn and repeats the last one.
func fetchSequence(results ...error) (func(context.Context) (serverMetadata, error), *int) {
	calls := 0
	return func(context.Context) (serverMetadata, error) {
		r := results[min(calls, len(results)-1)]
		calls++
		if r != nil {
			return serverMetadata{}, r
		}
		return serverMetadata{UserName: "root", Port: 7772, ClusterID: runComputeID}, nil
	}, &calls
}

func runStarted(context.Context) (string, error) { return runComputeID, nil }

var notRunningYet = errors.Join(errServerMetadata, errors.New("metadata.json not found"))

func TestWaitForExternalServerRetriesUntilReady(t *testing.T) {
	// A transient network error is retried like "not running yet": it says nothing about the server.
	fetch, calls := fetchSequence(notRunningYet, errors.New("connection reset by peer"), nil)

	got, err := waitForExternalServer(t.Context(), fetch, runStarted, time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Equal(t, runComputeID, got.ClusterID)
	assert.Equal(t, 3, *calls)
}

func TestWaitForExternalServerFetchesOnlyOnceIDIsKnown(t *testing.T) {
	fetch, calls := fetchSequence(nil)
	checks := 0
	check := func(context.Context) (string, error) {
		checks++
		if checks < 3 {
			return "", nil
		}
		return runComputeID, nil
	}

	_, err := waitForExternalServer(t.Context(), fetch, check, time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Equal(t, 1, *calls)
}

func TestWaitForExternalServerIgnoresAnotherServer(t *testing.T) {
	// Metadata left under the same connection name by an earlier server must not be picked up.
	fetch, _ := fetchSequence(nil)
	check := func(context.Context) (string, error) { return "1201-000000-ffff-cnx", nil }

	_, err := waitForExternalServer(t.Context(), fetch, check, 20*time.Millisecond, 5*time.Millisecond)

	assert.ErrorContains(t, err, "found the metadata of another SSH server (compute "+runComputeID+")")
}

func TestWaitForExternalServerStopsWhenRunEnds(t *testing.T) {
	fetch, calls := fetchSequence(notRunningYet)
	runEnded := errors.New("run 123 ended: FAILED")

	_, err := waitForExternalServer(t.Context(), fetch, func(context.Context) (string, error) { return "", runEnded }, time.Second, time.Millisecond)

	require.ErrorIs(t, err, runEnded)
	assert.Equal(t, 0, *calls)
}

func TestWaitForExternalServerForbiddenIsFinal(t *testing.T) {
	fetch, calls := fetchSequence(errDriverProxyForbidden)

	_, err := waitForExternalServer(t.Context(), fetch, runStarted, time.Second, time.Millisecond)

	require.ErrorIs(t, err, errDriverProxyForbidden)
	assert.Equal(t, 1, *calls)
}

func TestWaitForExternalServerTimesOut(t *testing.T) {
	fetch, _ := fetchSequence(notRunningYet)

	_, err := waitForExternalServer(t.Context(), fetch, runStarted, 20*time.Millisecond, 5*time.Millisecond)

	require.ErrorIs(t, err, errServerMetadata)
	assert.Contains(t, err.Error(), "did not start within 20ms")
}

func TestWaitForExternalServerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	fetch, _ := fetchSequence(notRunningYet)
	check := func(context.Context) (string, error) { cancel(); return runComputeID, nil }

	_, err := waitForExternalServer(ctx, fetch, check, time.Hour, time.Minute)

	require.ErrorIs(t, err, context.Canceled)
}

func TestValidateExternalServer(t *testing.T) {
	// The fields every connection needs, so only the external-server rules can fail.
	valid := func() ClientOptions {
		return ClientOptions{
			ConnectionName: "air-run-1", ExternalServerCheck: runStarted, ExternalServerTimeout: time.Hour,
			MaxClients: 1, ShutdownDelay: time.Minute, HandoverTimeout: time.Minute, ServerTimeout: time.Hour,
		}
	}
	opts := valid()
	require.NoError(t, opts.Validate())

	tests := []struct {
		name    string
		modify  func(*ClientOptions)
		wantErr string
	}{
		{"cluster", func(o *ClientOptions) { o.ConnectionName = ""; o.ClusterID = "0123-456789-abcdefgh" }, "--cluster cannot be used with an externally started SSH server, use --name"},
		{"no timeout", func(o *ClientOptions) { o.ExternalServerTimeout = 0 }, "needs a positive wait timeout"},
		{"accelerator", func(o *ClientOptions) { o.Accelerator = "GPU_1xA10" }, "--accelerator cannot be used"},
		{"usage policy", func(o *ClientOptions) { o.UsagePolicyID = "pol-1" }, "--usage-policy-id cannot be used"},
		{"keep detached", func(o *ClientOptions) { o.KeepDetachedProcesses = true }, "--keep-detached-processes cannot be used"},
		{"environment version", func(o *ClientOptions) { o.EnvironmentVersion = 4 }, "--environment-version cannot be used"},
		{"base environment", func(o *ClientOptions) { o.BaseEnvironment = "/env.yaml" }, "--base-environment cannot be used"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := valid()
			tt.modify(&opts)
			assert.ErrorContains(t, opts.Validate(), tt.wantErr)
		})
	}
}

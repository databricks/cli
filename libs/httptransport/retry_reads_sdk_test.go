package httptransport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newSDKClient returns an SDK client for a server whose handler fails the first failures requests
// with 500, each after delay, and records how many requests it received.
func newSDKClient(t *testing.T, failures int, delay time.Duration, httpTimeoutSeconds int) (*client.DatabricksClient, *atomic.Int32) {
	var received atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := received.Add(1)
		time.Sleep(delay)
		if int(n) <= failures {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "boom"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	// A profile or other auth settings in the environment would add requests the tests count.
	// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
	testutil.CleanupEnvironment(t)
	cfg := &config.Config{
		Host:               srv.URL,
		Token:              "token",
		HTTPTimeoutSeconds: httpTimeoutSeconds,
		// A transport of its own, so the test leaves the shared HealthChecked one untouched.
		HTTPTransport: http.DefaultTransport.(*http.Transport).Clone(),
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}
	RetryReads(cfg)
	c, err := client.New(cfg)
	require.NoError(t, err)
	return c, &received
}

func get(ctx context.Context, c *client.DatabricksClient) error {
	var out map[string]any
	return c.Do(ctx, http.MethodGet, "/api/2.0/x", nil, nil, nil, &out)
}

func TestRetryReadsLeavesReadsInsideRetryWithToIt(t *testing.T) {
	// retry.With retries the read itself, on its longer schedule, so each of its attempts is one
	// request: 3 in all, not 3 per attempt.
	for _, tc := range []struct {
		name     string
		failures int
		wantErr  bool
	}{
		{
			name:     "recovers on the last attempt",
			failures: 2,
		},
		{
			name:     "persistent failure",
			failures: 100,
			wantErr:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			c, received := newSDKClient(t, tc.failures, 0, 0)

			_, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (struct{}, error) {
				return struct{}{}, get(ctx, c)
			})
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, int32(retry.MaxRetries+1), received.Load())
		})
	}
}

func TestRetryReadsGivesUpBeforeHTTPTimeout(t *testing.T) {
	// Each 500 takes 400ms and the SDK times out after 1s, so a retry would end in "request timed
	// out after 1s of inactivity": the 500 is returned instead.
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "300")
	c, received := newSDKClient(t, 3, 400*time.Millisecond, 1)

	err := get(ctx, c)
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok, "want an API error, got %v", err)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Equal(t, int32(1), received.Load())
}

func TestRetryReadsHTTPTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seconds int
		want    time.Duration
	}{
		{
			name: "unset is the SDK default",
			want: 60 * time.Second,
		},
		{
			name:    "explicit",
			seconds: 5,
			want:    5 * time.Second,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{HTTPTimeoutSeconds: tc.seconds}
			RetryReads(cfg)
			assert.Equal(t, tc.want, cfg.HTTPTransport.(*readRetrier).httpTimeout())
		})
	}
}

func TestRetryReadsGivesUpBeforeContextDeadline(t *testing.T) {
	// The 300ms pause fits before the 1s deadline, but the 400ms retry after it would not.
	ctx, cancel := context.WithTimeout(env.Set(t.Context(), retry.IntervalMsVariable, "300"), time.Second)
	defer cancel()
	c, received := newSDKClient(t, 3, 400*time.Millisecond, 0)

	err := get(ctx, c)
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok, "want an API error, got %v", err)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Equal(t, int32(1), received.Load())
}

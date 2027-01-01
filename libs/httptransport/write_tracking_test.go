package httptransport

import (
	"cmp"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"

	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withReadRetries returns base wrapped by RetryReads, which tracks the writes.
func withReadRetries(base http.RoundTripper) http.RoundTripper {
	cfg := &config.Config{HTTPTransport: base}
	RetryReads(cfg)
	return cfg.HTTPTransport
}

func TestWriteMayHaveApplied(t *testing.T) {
	for _, tc := range []struct {
		name     string
		method   string
		path     string
		statuses []int
		want     bool
	}{
		{
			name:     "succeeded",
			method:   http.MethodPost,
			statuses: []int{http.StatusOK},
		},
		{
			name:     "reset while waiting for the response",
			method:   http.MethodPost,
			statuses: []int{statusReset},
			want:     true,
		},
		{
			name:     "504",
			method:   http.MethodPost,
			statuses: []int{http.StatusGatewayTimeout},
			want:     true,
		},
		{
			name:     "an earlier attempt failed, a later one was answered",
			method:   http.MethodPost,
			statuses: []int{statusReset, http.StatusConflict},
			want:     true,
		},
		{
			name:     "refused connection",
			method:   http.MethodPost,
			statuses: []int{statusRefused},
		},
		{
			name:     "throttled",
			method:   http.MethodPost,
			statuses: []int{http.StatusTooManyRequests},
		},
		{
			name:     "rejected",
			method:   http.MethodPost,
			statuses: []int{http.StatusConflict},
		},
		{
			// The SDK retries it; the timeout may have come after the backend applied it.
			name:     "a 400 that says it timed out",
			method:   http.MethodPost,
			statuses: []int{statusTimedOutBadRequest, http.StatusConflict},
			want:     true,
		},
		{
			// The SDK retries it too, but the backend was not ready to apply it.
			name:     "a 400 for a workspace without worker environments",
			method:   http.MethodPost,
			statuses: []int{statusTransientBadRequest, http.StatusConflict},
		},
		{
			name:     "read RetryReads leaves to the SDK",
			method:   http.MethodGet,
			path:     "/.well-known/databricks-config",
			statuses: []int{http.StatusGatewayTimeout},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithWriteTracking(t.Context())
			rt := withReadRetries(&scriptedDeleteTransport{statuses: tc.statuses})
			for range tc.statuses {
				req, err := http.NewRequestWithContext(ctx, tc.method, "https://example.test"+cmp.Or(tc.path, "/api/2.0/x"), nil)
				require.NoError(t, err)
				resp, err := rt.RoundTrip(req)
				if err == nil {
					resp.Body.Close()
				}
			}
			assert.Equal(t, tc.want, WriteMayHaveApplied(ctx))
		})
	}
}

func TestWriteMayHaveAppliedCountsOnlyTheLatestWrite(t *testing.T) {
	type step struct {
		path   string
		status int
	}
	for _, tc := range []struct {
		name  string
		steps []step
		want  bool
	}{
		{
			name:  "another write failed before this one was rejected",
			steps: []step{{"/api/2.0/workspace/mkdirs", http.StatusServiceUnavailable}, {"/api/2.0/x", http.StatusConflict}},
		},
		{
			name:  "another write in between the attempts of this one",
			steps: []step{{"/api/2.0/x", statusReset}, {"/oidc/v1/token", http.StatusOK}, {"/api/2.0/x", http.StatusConflict}},
			want:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithWriteTracking(t.Context())
			var statuses []int
			for _, s := range tc.steps {
				statuses = append(statuses, s.status)
			}
			rt := withReadRetries(&scriptedDeleteTransport{statuses: statuses})
			for _, s := range tc.steps {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.test"+s.path, nil)
				require.NoError(t, err)
				resp, err := rt.RoundTrip(req)
				if err == nil {
					resp.Body.Close()
				}
			}
			assert.Equal(t, tc.want, WriteMayHaveApplied(ctx))
		})
	}
}

func TestWriteMayHaveAppliedWithoutTracking(t *testing.T) {
	rt := withReadRetries(&scriptedDeleteTransport{statuses: []int{statusReset}})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.test/api/2.0/x", nil)
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	if err == nil {
		resp.Body.Close()
	}
	require.Error(t, err)
	assert.False(t, WriteMayHaveApplied(req.Context()))
}

func TestWriteMayHaveAppliedCountsTheAttemptsRetryReadsRepeats(t *testing.T) {
	// A mkdirs is a write RetryReads repeats itself: its 500 may have been applied, so the write
	// stays uncertain even though the repeat succeeds.
	ctx := WithWriteTracking(env.Set(t.Context(), retry.IntervalMsVariable, "1"))
	base := &scriptedDeleteTransport{statuses: []int{http.StatusInternalServerError, http.StatusOK}}
	rt := withReadRetries(base)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.test/api/2.0/workspace/mkdirs", strings.NewReader("{}"))
	require.NoError(t, err)
	resp, err := rt.RoundTrip(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, base.statuses, "the write is repeated")
	assert.True(t, WriteMayHaveApplied(ctx))
}

package httptransport

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestRetryReadsLeavesTheSDKItsRetries(t *testing.T) {
	// The transport passes these errors through because the SDK retries them itself
	// (sdkRetries). If the SDK stops retrying one, the read fails here instead of passing.
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{
			name:   "504 deadline exceeded",
			status: http.StatusGatewayTimeout,
			body:   `{"error_code": "DEADLINE_EXCEEDED", "message": "deadline exceeded"}`,
		},
		{
			name:   "500 REQUEST_LIMIT_EXCEEDED",
			status: http.StatusInternalServerError,
			body:   `{"error_code": "REQUEST_LIMIT_EXCEEDED", "message": "REQUEST_LIMIT_EXCEEDED: too many requests"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "3600000")
			var received atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if received.Add(1) == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
			testutil.CleanupEnvironment(t)
			cfg := &config.Config{
				Host:          srv.URL,
				Token:         "token",
				HTTPTransport: http.DefaultTransport.(*http.Transport).Clone(),
				HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
					return nil, nil
				},
			}
			RetryReads(cfg)
			c, err := client.New(cfg)
			require.NoError(t, err)

			// The transport's pause is an hour, so only the SDK's retry can make this pass in time.
			require.NoError(t, get(ctx, c))
			assert.Equal(t, int32(2), received.Load())
		})
	}
}

func TestRetryReadsHandsOverASlowBodyToTheSDK(t *testing.T) {
	// The JSON body trickles in over 2s, past the SDK's 1s inactivity timeout, though every byte
	// comes quickly. The SDK extends the timeout only while it reads the body itself, so reading
	// ahead for too long ends in "context canceled" instead of the response.
	body := `{"v": "` + strings.Repeat("x", 12) + `"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for i := range len(body) {
			time.Sleep(2 * time.Second / time.Duration(len(body)))
			_, _ = w.Write([]byte{body[i]})
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
	testutil.CleanupEnvironment(t)
	cfg := &config.Config{
		Host:               srv.URL,
		Token:              "token",
		HTTPTimeoutSeconds: 1,
		HTTPTransport:      http.DefaultTransport.(*http.Transport).Clone(),
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}
	RetryReads(cfg)
	c, err := client.New(cfg)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, c.Do(t.Context(), http.MethodGet, "/api/2.0/x", nil, nil, nil, &out))
	assert.Equal(t, strings.Repeat("x", 12), out["v"])
}

func TestRetryReadsLeavesACutOffBodyInsideRetryWithToIt(t *testing.T) {
	// The transport skips its retries inside retry.With, so retry.With must see the cut-off body
	// as transient and retry it itself.
	for _, tc := range []struct {
		name  string
		reset bool
	}{
		{
			name: "connection closed",
		},
		{
			name:  "connection reset",
			reset: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
			var received atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if received.Add(1) == 1 {
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Content-Length", "100")
					_, _ = w.Write([]byte(`{"a": `))
					// Close the connection with the body unfinished.
					conn, _, err := http.NewResponseController(w).Hijack()
					if err == nil {
						if tc.reset {
							// Send a TCP reset instead of a FIN.
							_ = conn.(*net.TCPConn).SetLinger(0)
						}
						conn.Close()
					}
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			// Cleared after the server listens: on Windows, opening the first socket needs SystemRoot.
			testutil.CleanupEnvironment(t)
			cfg := &config.Config{
				Host:          srv.URL,
				Token:         "token",
				HTTPTransport: http.DefaultTransport.(*http.Transport).Clone(),
				HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
					return nil, nil
				},
			}
			RetryReads(cfg)
			c, err := client.New(cfg)
			require.NoError(t, err)

			_, err = retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (struct{}, error) {
				return struct{}{}, get(ctx, c)
			})
			require.NoError(t, err)
			assert.Equal(t, int32(2), received.Load())
		})
	}
}

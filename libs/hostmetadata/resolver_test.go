package hostmetadata_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/libs/hostmetadata"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewResolver_CacheHit_SkipsFetch(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	var calls atomic.Int32
	fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
		calls.Add(1)
		return &config.HostMetadata{AccountID: "acct-1"}, nil
	}
	r := hostmetadata.NewResolver(fetch)

	m1, err := r(t.Context(), "https://example")
	require.NoError(t, err)
	assert.Equal(t, "acct-1", m1.AccountID)

	m2, err := r(t.Context(), "https://example")
	require.NoError(t, err)
	assert.Equal(t, "acct-1", m2.AccountID)

	assert.Equal(t, int32(1), calls.Load(), "second call must be served from cache")
}

func TestNewResolver_FetchError_CachesNegative(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	var calls atomic.Int32
	fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
		calls.Add(1)
		return nil, errors.New("boom")
	}
	r := hostmetadata.NewResolver(fetch)

	m, err := r(t.Context(), "https://example")
	require.NoError(t, err, "fetch errors must be swallowed (SDK sees (nil, nil) = no metadata)")
	assert.Nil(t, m)

	first := calls.Load()
	require.GreaterOrEqual(t, first, int32(1))

	_, err = r(t.Context(), "https://example")
	require.NoError(t, err)
	assert.Equal(t, first, calls.Load(), "negative cache must skip the fetch")
}

func TestNewResolver_CancellationNotCached(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	var calls atomic.Int32
	fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
		calls.Add(1)
		return nil, context.Canceled
	}
	r := hostmetadata.NewResolver(fetch)

	m1, err := r(t.Context(), "https://example")
	require.NoError(t, err)
	assert.Nil(t, m1)

	m2, err := r(t.Context(), "https://example")
	require.NoError(t, err)
	assert.Nil(t, m2)

	assert.Equal(t, int32(2), calls.Load(), "cancellation must not be negatively cached")
}

// TestFactory_EndToEnd_CacheHitSkipsSDKFetch is an integration sanity check
// that importing hostmetadata installs a factory which back-fills every
// *config.Config with a cached resolver. Two independent configs sharing
// DATABRICKS_CACHE_DIR must hit the well-known endpoint once, not twice.
func TestFactory_EndToEnd_CacheHitSkipsSDKFetch(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/databricks-config" {
			hits.Add(1)
			_, _ = w.Write([]byte(`{"oidc_endpoint":"https://example.com/oidc","account_id":"acct-1","cloud":"aws"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	cfg1 := &config.Config{Host: server.URL, Token: "x", Credentials: config.PatCredentials{}}
	require.NoError(t, cfg1.EnsureResolved())
	require.Equal(t, int32(1), hits.Load())

	cfg2 := &config.Config{Host: server.URL, Token: "x", Credentials: config.PatCredentials{}}
	require.NoError(t, cfg2.EnsureResolved())

	assert.Equal(t, "acct-1", cfg2.AccountID)
	assert.Equal(t, int32(1), hits.Load(), "second EnsureResolved must not hit the server")
}

// sdkFetch returns the SDK's real well-known fetch for host, using the SDK
// HTTP client with a short timeout.
func sdkFetch(t *testing.T, host string) config.HostMetadataResolver {
	cfg := &config.Config{
		Host:                 host,
		Token:                "x",
		Credentials:          config.PatCredentials{},
		HTTPTimeoutSeconds:   1,
		RetryTimeoutSeconds:  1,
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) { return nil, nil },
	}
	require.NoError(t, cfg.EnsureResolved())
	return cfg.DefaultHostMetadataResolver()
}

func captureLog(t *testing.T) (context.Context, *bytes.Buffer) {
	var buf bytes.Buffer
	logger := slog.New(handler.NewFriendlyHandler(&buf, &handler.Options{Level: log.LevelDebug}))
	return log.NewContext(t.Context(), logger), &buf
}

func TestNewResolver_Timeout_LogsAtDebugAndCachesNegative(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	var hits atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	r := hostmetadata.NewResolver(sdkFetch(t, server.URL))

	ctx, buf := captureLog(t)
	m, err := r(ctx, server.URL)
	require.NoError(t, err)
	assert.Nil(t, m)
	assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+server.URL)
	assert.NotContains(t, buf.String(), "Warn:")

	assert.Equal(t, int32(1), hits.Load(), "a timeout must not be retried")
	_, err = r(ctx, server.URL)
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load(), "a timeout must be negatively cached")
}

func TestNewResolver_TransientStatus_LogsAtDebugAndCachesNegative(t *testing.T) {
	for _, status := range []int{
		http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(status)
			}))
			t.Cleanup(server.Close)

			r := hostmetadata.NewResolver(sdkFetch(t, server.URL))

			ctx, buf := captureLog(t)
			m, err := r(ctx, server.URL)
			require.NoError(t, err)
			assert.Nil(t, m)
			assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+server.URL)
			assert.NotContains(t, buf.String(), "Warn:")

			first := hits.Load()
			_, err = r(ctx, server.URL)
			require.NoError(t, err)
			assert.Equal(t, first, hits.Load(), "a transient status must be negatively cached")
		})
	}
}

func TestNewResolver_NonTransientStatus_LogsWarn(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusNotImplemented} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			t.Cleanup(server.Close)

			r := hostmetadata.NewResolver(sdkFetch(t, server.URL))

			ctx, buf := captureLog(t)
			_, err := r(ctx, server.URL)
			require.NoError(t, err)
			assert.Contains(t, buf.String(), "Warn: [hostmetadata] failed to fetch host metadata for "+server.URL)
		})
	}
}

func TestNewResolver_OtherFetchError_LogsWarn(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
		return nil, &url.Error{Op: "Get", URL: host, Err: errors.New("dial tcp: lookup example: no such host")}
	}
	r := hostmetadata.NewResolver(fetch)

	ctx, buf := captureLog(t)
	_, err := r(ctx, "https://example")
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "Warn: [hostmetadata] failed to fetch host metadata for https://example")
}

func TestNewResolver_RetriesTransientFetchErrorOnce(t *testing.T) {
	truncated := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte(`{"workspace_id":`))
	}
	closedBeforeResponse := func(w http.ResponseWriter) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}
	internalError := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusInternalServerError)
	}
	// Without a body naming the rate limit, the SDK client does not retry the
	// 429 itself, so the test sees only the resolver's own decision.
	rateLimited := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusTooManyRequests)
	}
	notFound := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
	}
	tests := []struct {
		name      string
		failures  []func(http.ResponseWriter)
		wantHits  int32
		wantFound bool
		wantWarn  bool
	}{
		{
			name:      "truncated body",
			failures:  []func(http.ResponseWriter){truncated},
			wantHits:  2,
			wantFound: true,
		},
		{
			name:      "connection closed before response",
			failures:  []func(http.ResponseWriter){closedBeforeResponse},
			wantHits:  2,
			wantFound: true,
		},
		{
			name:      "500",
			failures:  []func(http.ResponseWriter){internalError},
			wantHits:  2,
			wantFound: true,
		},
		{
			name:     "truncated body twice warns once",
			failures: []func(http.ResponseWriter){truncated, truncated},
			wantHits: 2,
			wantWarn: true,
		},
		{
			name:     "429 is not retried",
			failures: []func(http.ResponseWriter){rateLimited},
			wantHits: 1,
		},
		{
			name:     "404 is not retried",
			failures: []func(http.ResponseWriter){notFound},
			wantHits: 1,
			wantWarn: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := int(hits.Add(1))
				if n <= len(tc.failures) {
					tc.failures[n-1](w)
					return
				}
				_, _ = w.Write([]byte(`{"workspace_id":"123"}`))
			}))
			t.Cleanup(server.Close)

			r := hostmetadata.NewResolver(sdkFetch(t, server.URL))

			ctx, buf := captureLog(t)
			m, err := r(ctx, server.URL)
			require.NoError(t, err)
			assert.Equal(t, tc.wantHits, hits.Load())
			if tc.wantFound {
				require.NotNil(t, m)
				assert.Equal(t, "123", m.WorkspaceID)
				assert.NotContains(t, buf.String(), "failed to fetch host metadata")
			} else {
				assert.Nil(t, m)
				assert.Equal(t, 1, strings.Count(buf.String(), "failed to fetch host metadata for"))
			}
			assert.Equal(t, tc.wantWarn, strings.Contains(buf.String(), "Warn:"))

			// A second command within the TTL is served from the cache it wrote.
			_, err = r(ctx, server.URL)
			require.NoError(t, err)
			assert.Equal(t, tc.wantHits, hits.Load())
			if !tc.wantFound {
				assert.Equal(t, 1, strings.Count(buf.String(), "failed to fetch host metadata for"))
			}
		})
	}
}

func TestNewResolver_RetriesFetchErrorOnlyWhenFast(t *testing.T) {
	// This is how the SDK client returns a connection reset while it reads
	// the body (common.NewResponseWrapper); it does not retry that itself.
	bodyReset := fmt.Errorf("response body: %w", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET})
	tests := []struct {
		name         string
		err          error
		retryWithin  time.Duration
		wantAttempts int32
	}{
		{
			name:         "reset while reading the body",
			err:          bodyReset,
			retryWithin:  time.Hour,
			wantAttempts: 2,
		},
		{
			name:         "500",
			err:          apierr.ErrInternalError,
			retryWithin:  time.Hour,
			wantAttempts: 2,
		},
		{
			// A failure slower than the SDK's first backoff may already have
			// been retried by the SDK for its whole RetryTimeout.
			name:         "slow 500",
			err:          apierr.ErrInternalError,
			wantAttempts: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
			hostmetadata.SetRetryFetchWithin(t, tc.retryWithin)

			var attempts atomic.Int32
			fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
				attempts.Add(1)
				return nil, tc.err
			}
			r := hostmetadata.NewResolver(fetch)

			m, err := r(t.Context(), "https://example.test")
			require.NoError(t, err)
			assert.Nil(t, m)
			assert.Equal(t, tc.wantAttempts, attempts.Load())
		})
	}
}

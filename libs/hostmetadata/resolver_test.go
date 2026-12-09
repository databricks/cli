package hostmetadata_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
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

// sdkFetch returns the SDK's real well-known fetch, using the SDK HTTP client
// with a short timeout, and the host to resolve. The host is a fixed .test name
// whose connections go to server, so the random port stays out of the errors:
// the SDK's refresh client retries any error whose text contains "429".
func sdkFetch(t *testing.T, server *httptest.Server) (config.HostMetadataResolver, string) {
	transport := server.Client().Transport.(*http.Transport).Clone()
	addr := server.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	host := "http://hostmetadata.test"
	if server.TLS != nil {
		host = "https://hostmetadata.test"
		// The httptest certificate is issued for example.com.
		transport.TLSClientConfig.ServerName = "example.com"
	}
	cfg := &config.Config{
		Host:                 host,
		Token:                "x",
		Credentials:          config.PatCredentials{},
		HTTPTimeoutSeconds:   1,
		RetryTimeoutSeconds:  1,
		HTTPTransport:        transport,
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) { return nil, nil },
	}
	require.NoError(t, cfg.EnsureResolved())
	return cfg.DefaultHostMetadataResolver(), host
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

	fetch, host := sdkFetch(t, server)
	r := hostmetadata.NewResolver(fetch)

	ctx, buf := captureLog(t)
	m, err := r(ctx, host)
	require.NoError(t, err)
	assert.Nil(t, m)
	assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+host)
	assert.NotContains(t, buf.String(), "Warn:")

	assert.Equal(t, int32(1), hits.Load(), "a timeout must not be retried")
	_, err = r(ctx, host)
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

			fetch, host := sdkFetch(t, server)
			r := hostmetadata.NewResolver(fetch)

			ctx, buf := captureLog(t)
			m, err := r(ctx, host)
			require.NoError(t, err)
			assert.Nil(t, m)
			assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+host)
			assert.NotContains(t, buf.String(), "Warn:")

			first := hits.Load()
			_, err = r(ctx, host)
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

			fetch, host := sdkFetch(t, server)
			r := hostmetadata.NewResolver(fetch)

			ctx, buf := captureLog(t)
			_, err := r(ctx, host)
			require.NoError(t, err)
			assert.Contains(t, buf.String(), "Warn: [hostmetadata] failed to fetch host metadata for "+host)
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
	// Over HTTP/2 this resets the stream with INTERNAL_ERROR, as a proxy that
	// aborts the response does.
	streamResetBeforeResponse := func(w http.ResponseWriter) {
		panic(http.ErrAbortHandler)
	}
	streamResetMidBody := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte(`{"workspace_id":`))
		http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}
	tests := []struct {
		name      string
		http2     bool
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
			name:      "HTTP/2 stream reset before response",
			http2:     true,
			failures:  []func(http.ResponseWriter){streamResetBeforeResponse},
			wantHits:  2,
			wantFound: true,
		},
		{
			name:      "HTTP/2 stream reset mid-body",
			http2:     true,
			failures:  []func(http.ResponseWriter){streamResetMidBody},
			wantHits:  2,
			wantFound: true,
		},
		{
			// A dropped connection says nothing about the host's config, so
			// it stays at Debug even when the retry drops too.
			name:     "truncated body twice logs once at debug",
			failures: []func(http.ResponseWriter){truncated, truncated},
			wantHits: 2,
		},
		{
			name:     "connection closed twice logs once at debug",
			failures: []func(http.ResponseWriter){closedBeforeResponse, closedBeforeResponse},
			wantHits: 2,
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
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := int(hits.Add(1))
				if n <= len(tc.failures) {
					tc.failures[n-1](w)
					return
				}
				_, _ = w.Write([]byte(`{"workspace_id":"123"}`))
			}))
			if tc.http2 {
				server.EnableHTTP2 = true
				server.StartTLS()
			} else {
				server.Start()
			}
			t.Cleanup(server.Close)

			fetch, host := sdkFetch(t, server)
			r := hostmetadata.NewResolver(fetch)

			ctx, buf := captureLog(t)
			m, err := r(ctx, host)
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
			_, err = r(ctx, host)
			require.NoError(t, err)
			assert.Equal(t, tc.wantHits, hits.Load())
			if !tc.wantFound {
				assert.Equal(t, 1, strings.Count(buf.String(), "failed to fetch host metadata for"))
			}
		})
	}
}

func TestNewResolver_RetryIsBounded(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	hostmetadata.SetRetryFetchTimeout(t, 50*time.Millisecond)

	// The SDK client retries a 429 whose body names the rate limit, after a
	// backoff of at least a second, until its RetryTimeout.
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error_code":"TOO_MANY_REQUESTS","message":"rate limit exceeded"}`))
	}))
	t.Cleanup(server.Close)

	fetch, host := sdkFetch(t, server)
	r := hostmetadata.NewResolver(fetch)

	ctx, buf := captureLog(t)
	start := time.Now()
	m, err := r(ctx, host)
	require.NoError(t, err)
	assert.Nil(t, m)
	assert.Less(t, time.Since(start), 500*time.Millisecond, "the retry must stop at retryFetchTimeout, not at the SDK's RetryTimeout")
	assert.Equal(t, int32(2), hits.Load())
	assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+host)
	assert.NotContains(t, buf.String(), "Warn:")

	// The retry's deadline is not the caller's cancellation, so the failure
	// is cached.
	_, err = r(ctx, host)
	require.NoError(t, err)
	assert.Equal(t, int32(2), hits.Load())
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

func TestNewResolver_ConnectionReset_LogsAtDebug(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if !assert.NoError(t, err) {
			return
		}
		assert.NoError(t, conn.(*net.TCPConn).SetLinger(0))
		_ = conn.Close()
	}))
	t.Cleanup(server.Close)

	// A plain client, because the SDK retries a reset on Unix until its
	// deadline. The reset errno is the platform's own (WSAECONNRESET on Windows).
	fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+"/.well-known/databricks-config", nil)
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			t.Fatal("expected a reset")
		}
		assert.NotErrorIs(t, err, io.EOF)
		return nil, err
	}
	r := hostmetadata.NewResolver(fetch)

	ctx, buf := captureLog(t)
	_, err := r(ctx, server.URL)
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+server.URL)
	assert.NotContains(t, buf.String(), "Warn:")
}

func TestNewResolver_HTTP2ConnectionError_LogsAtDebug(t *testing.T) {
	// net/http reports these only as text; retry.IsTransientRead matches them.
	for _, msg := range []string{
		"http2: client connection lost",
		"stream error: stream ID 1; REFUSED_STREAM",
	} {
		t.Run(msg, func(t *testing.T) {
			t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

			fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
				return nil, &url.Error{Op: "Get", URL: host, Err: errors.New(msg)}
			}
			r := hostmetadata.NewResolver(fetch)

			ctx, buf := captureLog(t)
			_, err := r(ctx, "https://example.test")
			require.NoError(t, err)
			assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for https://example.test")
			assert.NotContains(t, buf.String(), "Warn:")
		})
	}
}

func TestNewResolver_ConnectionRefused_LogsWarn(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	// Synthetic, because a refused dial to localhost takes seconds on Windows.
	fetch := func(ctx context.Context, host string) (*config.HostMetadata, error) {
		return nil, &url.Error{Op: "Get", URL: host, Err: &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}}
	}
	r := hostmetadata.NewResolver(fetch)

	ctx, buf := captureLog(t)
	_, err := r(ctx, "https://example.test")
	require.NoError(t, err)
	assert.Contains(t, buf.String(), "Warn: [hostmetadata] failed to fetch host metadata for https://example.test")
}

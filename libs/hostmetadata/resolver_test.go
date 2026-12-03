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
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/databricks/cli/libs/hostmetadata"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/log/handler"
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

	first := hits.Load()
	_, err = r(ctx, server.URL)
	require.NoError(t, err)
	assert.Equal(t, first, hits.Load(), "a timeout must be negatively cached")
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

// hijack takes over the server side of the connection behind w.
func hijack(t *testing.T, w http.ResponseWriter) net.Conn {
	conn, _, err := w.(http.Hijacker).Hijack()
	assert.NoError(t, err)
	return conn
}

func TestNewResolver_ConnectionDropped_LogsAtDebugAndCachesNegative(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drop    func(t *testing.T, w http.ResponseWriter)
		wantErr error
	}{
		{
			name: "closed before response",
			drop: func(t *testing.T, w http.ResponseWriter) {
				hijack(t, w).Close()
			},
			wantErr: io.EOF,
		},
		{
			name: "truncated body",
			drop: func(t *testing.T, w http.ResponseWriter) {
				conn := hijack(t, w)
				_, _ = fmt.Fprint(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{")
				conn.Close()
			},
			wantErr: io.ErrUnexpectedEOF,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				tc.drop(t, w)
			}))
			t.Cleanup(server.Close)

			// Check the SDK saw the dropped connection, not e.g. its timeout.
			fetch := sdkFetch(t, server.URL)
			var fetchErr error
			r := hostmetadata.NewResolver(func(ctx context.Context, host string) (*config.HostMetadata, error) {
				m, err := fetch(ctx, host)
				fetchErr = err
				return m, err
			})

			ctx, buf := captureLog(t)
			m, err := r(ctx, server.URL)
			require.NoError(t, err)
			assert.Nil(t, m)
			assert.Contains(t, buf.String(), "Debug: [hostmetadata] failed to fetch host metadata for "+server.URL)
			assert.NotContains(t, buf.String(), "Warn:")
			assert.ErrorIs(t, fetchErr, tc.wantErr)

			first := hits.Load()
			_, err = r(ctx, server.URL)
			require.NoError(t, err)
			assert.Equal(t, first, hits.Load(), "a dropped connection must be negatively cached")
		})
	}
}

func TestNewResolver_ConnectionReset_LogsAtDebug(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn := hijack(t, w)
		assert.NoError(t, conn.(*net.TCPConn).SetLinger(0))
		conn.Close()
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

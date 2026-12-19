package iamutil

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

func TestGetCurrentUserRetriesOn500(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockCurrentUserAPI()
	// Separate expectations: a second Return on the same call would replace the first.
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(nil, &apierr.APIError{StatusCode: http.StatusInternalServerError, ErrorCode: "TEMPORARILY_UNAVAILABLE"}).Once()
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(&iam.User{UserName: "test-user"}, nil).Once()

	user, err := GetCurrentUser(testContext(t), m.WorkspaceClient)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
}

// An attempt that outlasts meRetryBudget is not repeated, such as the SDK retrying SCIM's 500
// REQUEST_LIMIT_EXCEEDED for its whole RetryTimeout or an inactivity timeout (Once enforces it).
func TestGetCurrentUserDoesNotRetryAfterTheBudget(t *testing.T) {
	budget := meRetryBudget
	meRetryBudget = time.Millisecond
	t.Cleanup(func() { meRetryBudget = budget })

	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().
		Me(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, iam.MeRequest) (*iam.User, error) {
			time.Sleep(20 * time.Millisecond)
			return nil, &apierr.APIError{StatusCode: http.StatusInternalServerError, ErrorCode: "SCIM_500", Message: "REQUEST_LIMIT_EXCEEDED"}
		}).
		Once()

	_, err := GetCurrentUser(testContext(t), m.WorkspaceClient)
	var apiErr *apierr.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
}

// The SDK retries a 500 whose message matches its transient errors itself; its last answer is final.
func TestGetCurrentUserDoesNotRetryA500TheSDKRetries(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().
		Me(mock.Anything, mock.Anything).
		Return(nil, &apierr.APIError{StatusCode: http.StatusInternalServerError, Message: "deadline exceeded"}).
		Once()

	_, err := GetCurrentUser(testContext(t), m.WorkspaceClient)
	var apiErr *apierr.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
}

func TestGetCurrentUserRetriesOnEOF(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockCurrentUserAPI()
	// Separate expectations: a second Return on the same call would replace the first.
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(nil, &url.Error{Op: "Get", URL: "https://example.test/api/2.0/preview/scim/v2/Me", Err: io.EOF}).Once()
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(&iam.User{UserName: "test-user"}, nil).Once()

	user, err := GetCurrentUser(testContext(t), m.WorkspaceClient)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
}

func TestGetCurrentUserDoesNotRetryOn403(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	// A non-transient error such as 403 must fail immediately, without a retry (Once enforces it).
	m.GetMockCurrentUserAPI().EXPECT().
		Me(mock.Anything, mock.Anything).
		Return(nil, &apierr.APIError{StatusCode: http.StatusForbidden, Message: "denied"}).
		Once()

	_, err := GetCurrentUser(testContext(t), m.WorkspaceClient)
	require.Error(t, err)
	var apiErr *apierr.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
}

// testContext shortens the pause between attempts.
func testContext(t *testing.T) context.Context {
	return env.Set(t.Context(), retry.IntervalMsVariable, "1")
}

func TestGetCurrentUserStopsAfterMaxRetries(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	eof := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/preview/scim/v2/Me", Err: io.EOF}
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, mock.Anything).Return(nil, eof).Times(retry.MaxRetries + 1)

	_, err := GetCurrentUser(testContext(t), m.WorkspaceClient)
	assert.ErrorIs(t, err, io.EOF)
}

// newRetryReadsClient returns a client with the transport retries bundle clients have
// (libs/httptransport.RetryReads), against a server that answers /Me with respond.
func newRetryReadsClient(t *testing.T, respond func(w http.ResponseWriter, n int32)) (*databricks.WorkspaceClient, *atomic.Int32) {
	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.0/preview/scim/v2/Me" {
			http.NotFound(w, r)
			return
		}
		respond(w, received.Add(1))
	}))
	t.Cleanup(server.Close)

	// noEnvLoader keeps ambient DATABRICKS_* variables and ~/.databrickscfg out of the config
	// without clearing the process environment, which Windows needs to open sockets.
	cfg := &config.Config{
		Host:     server.URL,
		Token:    "token",
		AuthType: "pat",
		Loaders:  []config.Loader{noEnvLoader{}},
		// A transport of its own, so the test leaves the shared HealthChecked one untouched.
		HTTPTransport: http.DefaultTransport.(*http.Transport).Clone(),
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	return w, &received
}

func write500(w http.ResponseWriter) {
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte(`{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "boom"}`))
}

func writeUser(w http.ResponseWriter) {
	_, _ = w.Write([]byte(`{"userName": "test-user"}`))
}

func TestGetCurrentUserRecoversFromA500InTheTransport(t *testing.T) {
	w, received := newRetryReadsClient(t, func(w http.ResponseWriter, n int32) {
		if n == 1 {
			write500(w)
			return
		}
		writeUser(w)
	})

	user, err := GetCurrentUser(testContext(t), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
	assert.Equal(t, int32(2), received.Load())
}

// The SDK cannot parse a 500 whose body was cut short; the transport, which sees the status,
// retries it after 1s.
func TestGetCurrentUserRecoversFromATruncated500InTheTransport(t *testing.T) {
	w, received := newRetryReadsClient(t, func(w http.ResponseWriter, n int32) {
		if n == 1 {
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code": "TEMPO`))
			return
		}
		writeUser(w)
	})

	user, err := GetCurrentUser(testContext(t), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
	assert.Equal(t, int32(2), received.Load())
}

// A 500 that outlasts the transport's retries (3 sends, 1s and 2s apart) gets another round of
// them after a pause, as a SCIM 500 TEMPORARILY_UNAVAILABLE can last for several seconds.
func TestGetCurrentUserRecoversFromA500OutlastingTheTransportRetries(t *testing.T) {
	w, received := newRetryReadsClient(t, func(w http.ResponseWriter, n int32) {
		if n <= 4 {
			write500(w)
			return
		}
		writeUser(w)
	})

	user, err := GetCurrentUser(testContext(t), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
	assert.Equal(t, int32(5), received.Load())
}

// A /Me that keeps answering 500 gets MaxRetries+1 rounds of the transport's 3 sends.
func TestGetCurrentUserStopsAfterMaxRetries500(t *testing.T) {
	w, received := newRetryReadsClient(t, func(w http.ResponseWriter, n int32) {
		write500(w)
	})

	_, err := GetCurrentUser(testContext(t), w)
	var apiErr *apierr.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Equal(t, int32((retry.MaxRetries+1)*(retry.MaxRetries+1)), received.Load())
}

type noEnvLoader struct{}

func (noEnvLoader) Name() string                   { return "none" }
func (noEnvLoader) Configure(*config.Config) error { return nil }

// newDeadHTTP2Client returns a client whose server negotiates HTTP/2 and, on its first deadConns
// connections, sends its SETTINGS and then answers nothing, pings included, so the HTTP/2 health
// check reports the connection lost; it serves later connections. The health check runs on a short
// schedule; the counter is the number of connections accepted.
func newDeadHTTP2Client(t *testing.T, deadConns int32) (*databricks.WorkspaceClient, *atomic.Int32) {
	var accepted atomic.Int32
	done := make(chan struct{})
	srv := httptest.NewUnstartedServer(nil)
	srv.TLS = &tls.Config{NextProtos: []string{"h2"}}
	srv.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(base *http.Server, conn *tls.Conn, _ http.Handler) {
			if accepted.Add(1) > deadConns {
				// http.Server has no API to hand it one accepted connection.
				(&http2.Server{}).ServeConn(conn, &http2.ServeConnOpts{ //nolint:staticcheck // SA1019: see above
					BaseConfig: base,
					Handler:    http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeUser(w) }),
				})
				return
			}
			go func() {
				<-done
				conn.Close()
			}()
			// An empty SETTINGS frame: length 0, type 4, no flags, stream 0.
			_, _ = conn.Write([]byte{0, 0, 0, 4, 0, 0, 0, 0, 0})
			_, _ = io.Copy(io.Discard, conn)
		},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(done) })

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	transport := httptransport.NewHealthChecked(false)
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	transport.HTTP2.SendPingTimeout = 500 * time.Millisecond
	transport.HTTP2.PingTimeout = 500 * time.Millisecond

	cfg := &config.Config{
		Host:          srv.URL,
		Token:         "token",
		AuthType:      "pat",
		Loaders:       []config.Loader{noEnvLoader{}},
		HTTPTransport: transport,
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	return w, &accepted
}

// shortBudget scales meRetryBudget and lostConnectionGrace down to the test health check, which
// reports a dead connection after SendPingTimeout + PingTimeout from newDeadHTTP2Client (about 1s)
// instead of 45s. Each cutoff is at least 200ms away from the time it is compared with, so that a
// stalled runner does not cross it.
func shortBudget(t *testing.T) {
	budget, grace := meRetryBudget, lostConnectionGrace
	meRetryBudget, lostConnectionGrace = 200*time.Millisecond, 1500*time.Millisecond
	t.Cleanup(func() { meRetryBudget, lostConnectionGrace = budget, grace })
}

// meContext is testContext with a deadline, so that a health check that stops firing fails the
// test instead of waiting for the SDK's inactivity timeout.
func meContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(testContext(t), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

var errConnectionLost = &url.Error{Op: "Get", URL: "https://example.test/api/2.0/preview/scim/v2/Me", Err: errors.New("http2: client connection lost")}

// sleepThen returns a Me that takes d and then fails with err, as a connection the health check
// finds dead takes a while to fail.
func sleepThen(d time.Duration, err error) func(context.Context, iam.MeRequest) (*iam.User, error) {
	return func(context.Context, iam.MeRequest) (*iam.User, error) {
		time.Sleep(d)
		return nil, err
	}
}

// The health check reports a dead connection past meRetryBudget; it is retried, and a connection
// found dead on that retry, past the grace, is not.
func TestGetCurrentUserRetriesALostConnectionOncePastTheBudget(t *testing.T) {
	shortBudget(t)
	w, accepted := newDeadHTTP2Client(t, 3)
	_, err := GetCurrentUser(meContext(t), w)
	assert.True(t, retry.IsConnectionLost(err), "got %v", err)
	assert.Equal(t, int32(2), accepted.Load())
}

func TestGetCurrentUserRecoversFromALostConnection(t *testing.T) {
	shortBudget(t)
	w, accepted := newDeadHTTP2Client(t, 1)
	user, err := GetCurrentUser(meContext(t), w)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
	assert.Equal(t, int32(2), accepted.Load())
}

// The SDK returns a connection lost while the body was read as "response body: ...".
func TestGetCurrentUserRetriesAConnectionLostReadingTheBody(t *testing.T) {
	shortBudget(t)
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockCurrentUserAPI()
	api.EXPECT().Me(mock.Anything, mock.Anything).RunAndReturn(sleepThen(500*time.Millisecond, fmt.Errorf("response body: %w", errors.New("http2: client connection lost")))).Once()
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(&iam.User{UserName: "test-user"}, nil).Once()

	user, err := GetCurrentUser(meContext(t), m.WorkspaceClient)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
}

// A connection lost on a later attempt that started within the budget is retried too.
func TestGetCurrentUserRetriesALostConnectionAfterAnEOF(t *testing.T) {
	shortBudget(t)
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockCurrentUserAPI()
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(nil, &url.Error{Op: "Get", URL: "https://example.test/api/2.0/preview/scim/v2/Me", Err: io.EOF}).Once()
	api.EXPECT().Me(mock.Anything, mock.Anything).RunAndReturn(sleepThen(500*time.Millisecond, errConnectionLost)).Once()
	api.EXPECT().Me(mock.Anything, mock.Anything).Return(&iam.User{UserName: "test-user"}, nil).Once()

	user, err := GetCurrentUser(meContext(t), m.WorkspaceClient)
	require.NoError(t, err)
	assert.Equal(t, "test-user", user.UserName)
}

// An attempt that ends in a lost connection after the SDK retried for longer than the grace, such
// as minutes of 503s, is not repeated (Once enforces it).
func TestGetCurrentUserDoesNotRetryALostConnectionAfterTheGrace(t *testing.T) {
	shortBudget(t)
	lostConnectionGrace = 10 * time.Millisecond
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, mock.Anything).RunAndReturn(sleepThen(500*time.Millisecond, errConnectionLost)).Once()

	_, err := GetCurrentUser(meContext(t), m.WorkspaceClient)
	assert.True(t, retry.IsConnectionLost(err), "got %v", err)
}

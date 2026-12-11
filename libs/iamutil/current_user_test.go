package iamutil

import (
	"context"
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

// The SDK cannot parse a 500 whose body was cut short, and returns an error that is not a
// *url.Error, so only the transport, which sees the status, can retry it.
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

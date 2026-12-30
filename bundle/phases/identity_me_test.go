package phases

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	identityMeTestPath = "/api/2.0/identity/me"
)

// newIdentityMeTestClient builds a workspace client the way the bundle's
// workspace client is built, with the health-checked transport that repeats a
// failing read, so the tests reach both retry layers the shadow call disables.
func newIdentityMeTestClient(t *testing.T, host string) *databricks.WorkspaceClient {
	cfg := &sdkconfig.Config{
		Host:  host,
		Token: testserver.UserNameTokenPrefix + "test",
	}
	cfg.HTTPTransport = httptransport.HealthChecked(cfg.InsecureSkipVerify)
	httptransport.RetryReads(cfg)

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	return w
}

func TestIdentityMeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{
			status: http.StatusOK,
			want:   "identity_me.ok",
		},
		{
			status: http.StatusForbidden,
			want:   "identity_me.status_403",
		},
		{
			status: http.StatusNotFound,
			want:   "identity_me.status_404",
		},
		{
			status: http.StatusServiceUnavailable,
			want:   "identity_me.status_503",
		},
		{
			status: http.StatusInternalServerError,
			want:   "identity_me.status_500",
		},
		{
			status: http.StatusBadGateway,
			want:   "identity_me.status_502",
		},
		{
			status: http.StatusGatewayTimeout,
			want:   "identity_me.status_504",
		},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := testserver.New(t)
			w := newIdentityMeTestClient(t, server.URL)

			// Registered ahead of the defaults, so it wins.
			var identityMeRequests atomic.Int64
			server.Handle("GET", identityMeTestPath, func(req testserver.Request) any {
				identityMeRequests.Add(1)
				return testserver.Response{StatusCode: tc.status}
			})

			testserver.AddDefaultHandlers(server)

			outcome := StartIdentityMeShadow(t.Context(), w)
			require.NotNil(t, outcome)

			// One request and the first answer, whatever the status.
			assert.Equal(t, tc.want, <-outcome)
			assert.Equal(t, int64(1), identityMeRequests.Load())
		})
	}
}

func TestStartIdentityMeShadowTimeout(t *testing.T) {
	oldTimeout := identityMeTimeout
	identityMeTimeout = time.Second
	t.Cleanup(func() { identityMeTimeout = oldTimeout })

	server := testserver.New(t)
	w := newIdentityMeTestClient(t, server.URL)

	// The handler blocks until the client gives up, and signals when it is
	// done, so that the test waits for it and leaves no goroutine behind for
	// the testserver's cleanup to race with.
	handlerDone := make(chan struct{})
	server.Handle("GET", identityMeTestPath, func(req testserver.Request) any {
		<-req.Context.Done()
		close(handlerDone)
		return testserver.Response{StatusCode: http.StatusOK}
	})

	testserver.AddDefaultHandlers(server)

	// A hung server must end the call at about the timeout: the goroutine sends
	// its key within its own five-second context, so a plain receive is bounded
	// by it.
	start := time.Now()
	outcome := StartIdentityMeShadow(t.Context(), w)
	assert.Equal(t, "identity_me.timeout", <-outcome)
	assert.Less(t, time.Since(start), identityMeTimeout+2*time.Second)
	select {
	case <-handlerDone:
	case <-time.After(5 * time.Second):
		t.Error("the shadow handler did not finish")
	}
}

func TestIdentityMeOutcomeTransportError(t *testing.T) {
	// Closing the server makes every address it served refuse the connection,
	// so the outcome is a plain transport error. It is recorded as error, not
	// timeout, so the transport error is classified without retrying into the cap.
	server := testserver.New(t)
	w := newIdentityMeTestClient(t, server.URL)
	server.Close()

	assert.Equal(t, "identity_me.error", identityMeOutcome(t.Context(), w))
}

func TestIdentityMeOutcomeCanceledContext(t *testing.T) {
	server := testserver.New(t)
	w := newIdentityMeTestClient(t, server.URL)
	server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	assert.Empty(t, identityMeOutcome(ctx, w))
}

func TestStartIdentityMeShadowSkipsWhenTelemetryDisabled(t *testing.T) {
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")

	server := testserver.New(t)
	w := newIdentityMeTestClient(t, server.URL)
	testserver.AddDefaultHandlers(server)

	var identityMeRequests atomic.Int64
	server.RequestCallback = func(request *testserver.Request) {
		if request.URL.Path == identityMeTestPath {
			identityMeRequests.Add(1)
		}
	}

	outcome := StartIdentityMeShadow(t.Context(), w)

	// With telemetry off the outcome would never be reported, so no call is made.
	assert.Nil(t, outcome)
	assert.Equal(t, int64(0), identityMeRequests.Load())
}

package mutator

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	identityMeTestPath = "/api/2.0/identity/me"
	meTestPath         = "/api/2.0/preview/scim/v2/Me"
)

// newCurrentUserTestClient builds a workspace client the way the bundle's
// workspace client is built, with the health-checked transport that repeats a
// failing read, so the tests reach both retry layers the shadow call disables.
func newCurrentUserTestClient(t *testing.T, host string) *databricks.WorkspaceClient {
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

// setupCurrentUserTest returns a bundle wired to a fresh test server and the
// server, with the user cache writing to a temporary directory. The bundle
// measures the identity/me call, as a deploy does; the test that covers the
// field left unset turns it off again.
func setupCurrentUserTest(t *testing.T) (*bundle.Bundle, *testserver.Server) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)

	b := &bundle.Bundle{}
	b.Config.Workspace.Host = server.URL
	b.SetWorkpaceClient(w)
	b.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b.Metrics)
	b.MeasureIdentityMe = true
	return b, server
}

func applyCurrentUserWithoutWaiting(t *testing.T, ctx context.Context, cancel context.CancelFunc, b *bundle.Bundle) error {
	t.Helper()

	done := make(chan error, 1)
	go func() {
		done <- bundle.Apply(ctx, b, PopulateCurrentUser()).Error()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(time.Second):
		cancel()
		<-done
		t.Fatal("PopulateCurrentUser waited for identity/me")
		return nil
	}
}

func TestPopulateCurrentUserIdentityMeOutcomes(t *testing.T) {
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
			b, server := setupCurrentUserTest(t)

			// Registered ahead of the defaults, so it wins.
			var identityMeRequests atomic.Int64
			server.Handle("GET", identityMeTestPath, func(req testserver.Request) any {
				identityMeRequests.Add(1)
				return testserver.Response{StatusCode: tc.status}
			})

			testserver.AddDefaultHandlers(server)

			diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())

			// The shadow call never fails or changes the command: the SCIM /Me
			// result is the same whatever identity/me answered.
			require.NoError(t, diags.Error())
			require.NotNil(t, b.Config.Workspace.CurrentUser)
			assert.Equal(t, "tester@databricks.com", b.Config.Workspace.CurrentUser.UserName)

			// One request and the first answer, whatever the status.
			require.NotNil(t, b.IdentityMeOutcome)
			assert.Equal(t, tc.want, <-b.IdentityMeOutcome)
			assert.Equal(t, int64(1), identityMeRequests.Load())
		})
	}
}

func TestPopulateCurrentUserShadowDoesNotChangeScimError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	b, server := setupCurrentUserTest(t)
	identityMeStarted := make(chan struct{})
	identityMeDone := make(chan struct{})
	server.Handle("GET", identityMeTestPath, func(req testserver.Request) any {
		close(identityMeStarted)
		<-req.Context.Done()
		close(identityMeDone)
		return testserver.Response{StatusCode: http.StatusOK}
	})
	server.Handle("GET", meTestPath, func(req testserver.Request) any {
		select {
		case <-identityMeStarted:
		case <-time.After(time.Second):
			t.Error("identity/me was not requested before SCIM /Me failed")
		}
		return testserver.Response{StatusCode: http.StatusForbidden}
	})
	testserver.AddDefaultHandlers(server)

	err := applyCurrentUserWithoutWaiting(t, ctx, cancel, b)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP Status: 403 Forbidden")
	assert.Nil(t, b.Config.Workspace.CurrentUser)

	select {
	case <-identityMeStarted:
	case <-time.After(time.Second):
		t.Fatal("identity/me was not requested")
	}
	cancel()
	select {
	case <-identityMeDone:
	case <-time.After(time.Second):
		t.Fatal("identity/me handler did not stop after cancellation")
	}
	assert.Nil(t, b.IdentityMeOutcome)
}

func TestPopulateCurrentUserDoesNotWaitForShadow(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	b, server := setupCurrentUserTest(t)
	identityMeStarted := make(chan struct{})
	identityMeDone := make(chan struct{})
	server.Handle("GET", identityMeTestPath, func(req testserver.Request) any {
		close(identityMeStarted)
		<-req.Context.Done()
		close(identityMeDone)
		return testserver.Response{StatusCode: http.StatusOK}
	})
	testserver.AddDefaultHandlers(server)

	require.NoError(t, applyCurrentUserWithoutWaiting(t, ctx, cancel, b))
	require.NotNil(t, b.Config.Workspace.CurrentUser)
	select {
	case <-identityMeStarted:
	case <-time.After(time.Second):
		t.Fatal("identity/me was not requested")
	}
	cancel()
	select {
	case <-identityMeDone:
	case <-time.After(time.Second):
		t.Fatal("identity/me handler did not stop after cancellation")
	}
	require.NotNil(t, b.IdentityMeOutcome)
	assert.Empty(t, <-b.IdentityMeOutcome)
}

func TestPopulateCurrentUserCacheHitRecordsNothing(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_ENABLED", "true")
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	var identityMeRequests atomic.Int64
	server.RequestCallback = func(request *testserver.Request) {
		if request.URL.Path == identityMeTestPath {
			identityMeRequests.Add(1)
		}
	}

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	// The outcome is only sent once the call has completed, so reading it first
	// settles the request count asserted below.
	require.NotNil(t, b.IdentityMeOutcome)
	assert.Equal(t, "identity_me.ok", <-b.IdentityMeOutcome)
	assert.Equal(t, int64(1), identityMeRequests.Load())

	// A second bundle with the same fingerprint hits the cache: no identity/me
	// request is made and nothing is recorded, even with the measurement on.
	b2 := &bundle.Bundle{}
	b2.Config.Workspace.Host = b.Config.Workspace.Host
	b2.SetWorkpaceClient(b.WorkspaceClient(t.Context()))
	b2.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b2.Metrics)
	b2.MeasureIdentityMe = true

	diags = bundle.Apply(t.Context(), b2, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b2.Config.Workspace.CurrentUser)

	assert.Equal(t, int64(1), identityMeRequests.Load())
	assert.Nil(t, b2.IdentityMeOutcome)
}

func TestPopulateCurrentUserRunsCallsInParallel(t *testing.T) {
	b, server := setupCurrentUserTest(t)

	// Each handler waits until the other has been hit, so the test only passes
	// when the two calls are in flight at the same time. The timeouts keep the
	// test from hanging if the calls do not overlap.
	identityMeHit := make(chan struct{}, 1)
	meHit := make(chan struct{}, 1)
	server.Handle("GET", identityMeTestPath, func(req testserver.Request) any {
		select {
		case identityMeHit <- struct{}{}:
		default:
		}
		select {
		case <-meHit:
		case <-time.After(5 * time.Second):
			t.Error("identity/me was requested before SCIM /Me was")
		}
		return testserver.Response{StatusCode: http.StatusOK}
	})
	server.Handle("GET", meTestPath, func(req testserver.Request) any {
		select {
		case meHit <- struct{}{}:
		default:
		}
		select {
		case <-identityMeHit:
		case <-time.After(5 * time.Second):
			t.Error("SCIM /Me was requested before identity/me was")
		}
		return req.Workspace.MeUser(req.Token)
	})

	testserver.AddDefaultHandlers(server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Config.Workspace.CurrentUser)
	require.NotNil(t, b.IdentityMeOutcome)
	assert.Equal(t, "identity_me.ok", <-b.IdentityMeOutcome)
}

func TestPopulateCurrentUserShadowTimeout(t *testing.T) {
	oldTimeout := identityMeTimeout
	identityMeTimeout = time.Second
	t.Cleanup(func() { identityMeTimeout = oldTimeout })

	b, server := setupCurrentUserTest(t)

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

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Config.Workspace.CurrentUser)
	require.NotNil(t, b.IdentityMeOutcome)
	assert.Equal(t, "identity_me.timeout", <-b.IdentityMeOutcome)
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
	w := newCurrentUserTestClient(t, server.URL)
	server.Close()

	assert.Equal(t, "identity_me.error", identityMeOutcome(t.Context(), t.Context(), w))
}

func TestIdentityMeOutcomeCanceledContext(t *testing.T) {
	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)
	server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	assert.Empty(t, identityMeOutcome(ctx, ctx, w))
}

func TestPopulateCurrentUserSkipsShadowWhenTelemetryDisabled(t *testing.T) {
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
	b, server := setupCurrentUserTest(t)
	testserver.AddDefaultHandlers(server)

	var identityMeRequests atomic.Int64
	server.RequestCallback = func(request *testserver.Request) {
		if request.URL.Path == identityMeTestPath {
			identityMeRequests.Add(1)
		}
	}

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Config.Workspace.CurrentUser)

	// With telemetry off the outcome would never be reported, so no call is made.
	assert.Nil(t, b.IdentityMeOutcome)
	assert.Equal(t, int64(0), identityMeRequests.Load())
}

func TestPopulateCurrentUserWithoutMeasureMakesNoShadowCall(t *testing.T) {
	// Commands other than deploy never read the outcome, so their current-user
	// read starts no shadow call and records nothing.
	b, server := setupCurrentUserTest(t)
	b.MeasureIdentityMe = false
	testserver.AddDefaultHandlers(server)

	var identityMeRequests atomic.Int64
	server.RequestCallback = func(request *testserver.Request) {
		if request.URL.Path == identityMeTestPath {
			identityMeRequests.Add(1)
		}
	}

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b.Config.Workspace.CurrentUser)

	assert.Nil(t, b.IdentityMeOutcome)
	assert.Equal(t, int64(0), identityMeRequests.Load())
	assert.True(t, b.IdentityMeDeadline.IsZero())
}

package mutator

import (
	"context"
	"net/http"
	"strings"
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
// server, with the user cache writing to a temporary directory.
func setupCurrentUserTest(t *testing.T) (*bundle.Bundle, *testserver.Server) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)

	b := &bundle.Bundle{}
	b.Config.Workspace.Host = server.URL
	b.SetWorkpaceClient(w)
	b.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b.Metrics)
	return b, server
}

// identityMeKeys returns the identity_me.* keys recorded on the bundle, without
// the local.cache.* keys the cache itself writes to the same map.
func identityMeKeys(b *bundle.Bundle) []string {
	var keys []string
	for _, v := range b.Metrics.BoolValues {
		if strings.HasPrefix(v.Key, "identity_me.") {
			keys = append(keys, v.Key)
		}
	}
	return keys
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
			assert.Equal(t, int64(1), identityMeRequests.Load())
			assert.Equal(t, []string{tc.want}, identityMeKeys(b))
		})
	}
}

func TestPopulateCurrentUserShadowDoesNotChangeScimError(t *testing.T) {
	b, server := setupCurrentUserTest(t)

	// The SCIM /Me read fails; identity/me answers 200.
	server.Handle("GET", meTestPath, func(req testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusForbidden}
	})
	testserver.AddDefaultHandlers(server)

	diags := bundle.Apply(t.Context(), b, PopulateCurrentUser())

	// The SCIM error is unchanged, and the shadow outcome is still recorded.
	require.Error(t, diags.Error())
	assert.Contains(t, diags.Error().Error(), "HTTP Status: 403 Forbidden")
	assert.Nil(t, b.Config.Workspace.CurrentUser)
	assert.Equal(t, []string{"identity_me.ok"}, identityMeKeys(b))
}

func TestPopulateCurrentUserCacheHitRecordsNothing(t *testing.T) {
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
	assert.Equal(t, int64(1), identityMeRequests.Load())
	assert.Contains(t, identityMeKeys(b), "identity_me.ok")

	// A second bundle with the same fingerprint hits the cache: no identity/me
	// request is made and nothing is recorded.
	b2 := &bundle.Bundle{}
	b2.Config.Workspace.Host = b.Config.Workspace.Host
	b2.SetWorkpaceClient(b.WorkspaceClient(t.Context()))
	b2.Cache = cache.NewCache(t.Context(), "user", 30*time.Minute, &b2.Metrics)

	diags = bundle.Apply(t.Context(), b2, PopulateCurrentUser())
	require.NoError(t, diags.Error())
	require.NotNil(t, b2.Config.Workspace.CurrentUser)

	assert.Equal(t, int64(1), identityMeRequests.Load())
	assert.Empty(t, identityMeKeys(b2))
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
	assert.Equal(t, []string{"identity_me.ok"}, identityMeKeys(b))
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
	assert.Equal(t, []string{"identity_me.timeout"}, identityMeKeys(b))
	select {
	case <-handlerDone:
	case <-time.After(5 * time.Second):
		t.Error("the shadow handler did not finish")
	}
}

func TestIdentityMeOutcomeTransportError(t *testing.T) {
	// Closing the server makes every address it served refuse the connection,
	// so the outcome is a plain transport error. It is recorded as error, not
	// timeout, so the call came back at once instead of retrying into the cap.
	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)
	server.Close()

	assert.Equal(t, "identity_me.error", identityMeOutcome(t.Context(), w))
}

func TestIdentityMeOutcomeCanceledContext(t *testing.T) {
	server := testserver.New(t)
	w := newCurrentUserTestClient(t, server.URL)
	server.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	assert.Empty(t, identityMeOutcome(ctx, w))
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
	assert.Equal(t, int64(0), identityMeRequests.Load())
	assert.Empty(t, identityMeKeys(b))
}

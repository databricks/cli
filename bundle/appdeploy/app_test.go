package appdeploy

import (
	"errors"
	"net/http"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	sdkapps "github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler testserver.HandlerFunc) *databricks.WorkspaceClient {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/apps/{name}/deployments/{deployment_id}", handler)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return w
}

func deploymentIn(state sdkapps.AppDeploymentState) testserver.HandlerFunc {
	return func(req testserver.Request) any {
		return sdkapps.AppDeployment{
			DeploymentId: req.Vars["deployment_id"],
			Status:       &sdkapps.AppDeploymentStatus{State: state, Message: "app exited unexpectedly"},
		}
	}
}

func inProgressApp() *sdkapps.App {
	return &sdkapps.App{
		Name: "myapp",
		ActiveDeployment: &sdkapps.AppDeployment{
			DeploymentId: "d1",
			Status:       &sdkapps.AppDeploymentStatus{State: sdkapps.AppDeploymentStateInProgress},
		},
	}
}

func TestWaitForDeploymentToCompleteIgnoresFailedDeployment(t *testing.T) {
	w := newTestClient(t, deploymentIn(sdkapps.AppDeploymentStateFailed))
	assert.NoError(t, WaitForDeploymentToComplete(cmdio.MockDiscard(t.Context()), w, inProgressApp()))
}

func TestWaitForDeploymentToCompleteSucceeded(t *testing.T) {
	w := newTestClient(t, deploymentIn(sdkapps.AppDeploymentStateSucceeded))
	assert.NoError(t, WaitForDeploymentToComplete(cmdio.MockDiscard(t.Context()), w, inProgressApp()))
}

func TestWaitForDeploymentToCompleteReturnsGetError(t *testing.T) {
	w := newTestClient(t, func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: 404,
			Body:       map[string]string{"error_code": "NOT_FOUND", "message": "deployment not found"},
		}
	})
	err := WaitForDeploymentToComplete(cmdio.MockDiscard(t.Context()), w, inProgressApp())
	assert.ErrorContains(t, err, "deployment not found")
}

const rejectedStartMessage = "Cannot start app test-app as its compute is in ACTIVE state. App compute needs to be STOPPED to start."

// newStartTestClient serves a start that is always rejected with 400 and GET /apps/{name} from get.
func newStartTestClient(t *testing.T, get testserver.HandlerFunc) (*databricks.WorkspaceClient, *int) {
	server := testserver.New(t)
	startCalls := 0
	server.Handle("POST", "/api/2.0/apps/{name}/start", func(req testserver.Request) any {
		startCalls++
		return testserver.Response{
			StatusCode: 400,
			Body:       map[string]string{"error_code": "BAD_REQUEST", "message": rejectedStartMessage},
		}
	})
	server.Handle("GET", "/api/2.0/apps/{name}", get)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return w, &startCalls
}

// A start sent after the caller last saw the compute stopped (a retried deploy, or a concurrent
// start) is rejected. An ACTIVE compute makes that rejection a success, and a STARTING one is
// waited for; any other state keeps the error.
func TestStart_RejectedStart(t *testing.T) {
	tests := []struct {
		state   sdkapps.ComputeState
		wantErr bool
	}{
		{state: sdkapps.ComputeStateActive, wantErr: false},
		{state: sdkapps.ComputeStateStarting, wantErr: false},
		{state: sdkapps.ComputeStateStopped, wantErr: true},
		{state: sdkapps.ComputeStateDeleting, wantErr: true},
		{state: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(string(tt.state), func(t *testing.T) {
			getCalls := 0
			w, startCalls := newStartTestClient(t, func(req testserver.Request) any {
				getCalls++
				app := sdkapps.App{Name: req.Vars["name"]}
				state := tt.state
				// A STARTING compute becomes ACTIVE on the next poll.
				if state == sdkapps.ComputeStateStarting && getCalls > 1 {
					state = sdkapps.ComputeStateActive
				}
				if state != "" {
					app.ComputeStatus = &sdkapps.ComputeStatus{State: state}
				}
				return app
			})

			app, err := Start(t.Context(), w, "test-app", nil)
			assert.Equal(t, 1, *startCalls)
			if tt.wantErr {
				require.ErrorContains(t, err, "Cannot start app test-app")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, sdkapps.ComputeStateActive, app.ComputeStatus.State)
		})
	}
}

// A failed read after a rejected start must stay retryable: the 400 alone is not transient.
func TestStart_RejectedStartReadFailureIsTransient(t *testing.T) {
	w, _ := newStartTestClient(t, func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: 500,
			Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": "boom"},
		}
	})

	_, err := Start(t.Context(), w, "test-app", nil)
	require.ErrorContains(t, err, "Cannot start app test-app")
	require.ErrorContains(t, err, "boom")
	assert.True(t, retry.IsTransient(t.Context(), err))
}

// dropOnce fails one GET of path, after letting skip of them through, the way a connection closed
// by the HTTP/2 health check fails, and sends every other request to the test server.
type dropOnce struct {
	path    string
	skip    int
	dropped bool
}

func (d *dropOnce) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Path == d.path && !d.dropped {
		if d.skip == 0 {
			d.dropped = true
			return nil, errors.New("http2: client connection lost")
		}
		d.skip--
	}
	return http.DefaultTransport.RoundTrip(r)
}

// One dropped connection while polling the app or its deployment must not fail the wait: the
// SDK waiters give up on the first failed GET.
// acceptance/bundle/run/app-wait-retried covers a cut-off body; this stages the
// "http2: client connection lost" error seen on cloud, which fault.py cannot.
func TestWaitsRetryLostConnection(t *testing.T) {
	ctx := env.Set(cmdio.MockDiscard(t.Context()), retry.IntervalMsVariable, "1")
	tests := []struct {
		name string
		path string
		// skip is the number of GETs of path that go through before one is dropped.
		skip int
		// rejectStart answers the start with a 400, as for a compute that is already starting.
		rejectStart bool
		// starting serves the app as STARTING until it was read this many times.
		starting int
		// wantGets is the number of GETs the server answered.
		wantGets int
		wait     func(w *databricks.WorkspaceClient) error
	}{
		{
			name: "start",
			path: "/api/2.0/apps/test-app",
			wait: func(w *databricks.WorkspaceClient) error {
				_, err := Start(ctx, w, "test-app", nil)
				return err
			},
		},
		{
			// The read after the rejection sees STARTING, so Start waits for ACTIVE instead.
			name:        "start rejected while starting",
			path:        "/api/2.0/apps/test-app",
			skip:        1,
			rejectStart: true,
			starting:    1,
			wantGets:    2,
			wait: func(w *databricks.WorkspaceClient) error {
				_, err := Start(ctx, w, "test-app", nil)
				return err
			},
		},
		{
			name: "deployment already in progress",
			path: "/api/2.0/apps/test-app/deployments/d1",
			wait: func(w *databricks.WorkspaceClient) error {
				return WaitForDeploymentToComplete(ctx, w, &sdkapps.App{
					Name: "test-app",
					ActiveDeployment: &sdkapps.AppDeployment{
						DeploymentId: "d1",
						Status:       &sdkapps.AppDeploymentStatus{State: sdkapps.AppDeploymentStateInProgress},
					},
				})
			},
		},
		{
			name: "deploy",
			path: "/api/2.0/apps/test-app/deployments/d1",
			wait: func(w *databricks.WorkspaceClient) error {
				return Deploy(ctx, w, "test-app", sdkapps.AppDeployment{})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := testserver.New(t)
			gets := 0
			server.Handle("POST", "/api/2.0/apps/{name}/start", func(req testserver.Request) any {
				if tt.rejectStart {
					return testserver.Response{
						StatusCode: 400,
						Body:       map[string]string{"error_code": "BAD_REQUEST", "message": "Cannot start app test-app as its compute is in STARTING state."},
					}
				}
				return sdkapps.App{Name: req.Vars["name"], ComputeStatus: &sdkapps.ComputeStatus{State: sdkapps.ComputeStateStarting}}
			})
			server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
				gets++
				state := sdkapps.ComputeStateActive
				if gets <= tt.starting {
					state = sdkapps.ComputeStateStarting
				}
				return sdkapps.App{Name: req.Vars["name"], ComputeStatus: &sdkapps.ComputeStatus{State: state}}
			})
			server.Handle("POST", "/api/2.0/apps/{name}/deployments", func(req testserver.Request) any {
				return sdkapps.AppDeployment{DeploymentId: "d1", Status: &sdkapps.AppDeploymentStatus{State: sdkapps.AppDeploymentStateInProgress}}
			})
			server.Handle("GET", "/api/2.0/apps/{name}/deployments/{deployment_id}", func(req testserver.Request) any {
				gets++
				return sdkapps.AppDeployment{DeploymentId: req.Vars["deployment_id"], Status: &sdkapps.AppDeploymentStatus{State: sdkapps.AppDeploymentStateSucceeded}}
			})
			transport := &dropOnce{path: tt.path, skip: tt.skip}
			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: transport})
			require.NoError(t, err)

			require.NoError(t, tt.wait(w))
			assert.True(t, transport.dropped)
			assert.Equal(t, max(tt.wantGets, 1), gets)
		})
	}
}

// scriptedDeployments answers the deployment requests of app myapp in order: a response from
// answers, or, once they run out, a deployment that succeeded. It counts the requests.
func scriptedDeployments(t *testing.T, answers ...testserver.Response) (*databricks.WorkspaceClient, *int) {
	server := testserver.New(t)
	posts := 0
	server.Handle("POST", "/api/2.0/apps/{name}/deployments", func(req testserver.Request) any {
		posts++
		if posts <= len(answers) {
			return answers[posts-1]
		}
		return sdkapps.AppDeployment{DeploymentId: "d2", Status: &sdkapps.AppDeploymentStatus{State: sdkapps.AppDeploymentStateSucceeded}}
	})
	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		return sdkapps.App{Name: "myapp"}
	})
	server.Handle("GET", "/api/2.0/apps/{name}/deployments/{deployment_id}", deploymentIn(sdkapps.AppDeploymentStateSucceeded))
	// As bundle clients are, so that Deploy sees the attempts the SDK repeats on its own.
	cfg := &databricks.Config{Host: server.URL, Token: "testtoken"}
	httptransport.RetryReads((*config.Config)(cfg))
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	return w, &posts
}

var (
	deploymentInProgress = testserver.Response{
		StatusCode: http.StatusBadRequest,
		Body:       map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": "Cannot deploy app myapp as there is an active deployment in progress."},
	}
	deploymentInternalError = testserver.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": "Injected fault"},
	}
	// The SDK repeats a request answered with this, and it may come after the request was applied.
	deploymentTimedOut = testserver.Response{
		StatusCode: http.StatusBadRequest,
		Body:       map[string]string{"error_code": "INVALID_STATE", "message": "Timed out after 30s"},
	}
	appNotFound = testserver.Response{
		StatusCode: http.StatusNotFound,
		Body:       map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "App myapp does not exist."},
	}
)

// Deploy sends the request again only after a confirmed rejection. Every other failure may have
// started a deployment, so it is marked as one the caller must not repeat, such as the update that
// apply repeats on a 500 (see retry.IsTransient).
func TestDeploy_SendsAgainOnlyAfterARejection(t *testing.T) {
	for _, tc := range []struct {
		name           string
		answers        []testserver.Response
		wantPosts      int
		wantErr        bool
		wantRepeatable bool
	}{
		{name: "rejected, then deployed", answers: []testserver.Response{deploymentInProgress}, wantPosts: 2},
		{name: "rejected, then a 500 on the resend", answers: []testserver.Response{deploymentInProgress, deploymentInternalError}, wantPosts: 2, wantErr: true},
		{name: "a 500", answers: []testserver.Response{deploymentInternalError}, wantPosts: 1, wantErr: true},
		{name: "timed out, then the SDK's repeat rejected", answers: []testserver.Response{deploymentTimedOut, deploymentInProgress}, wantPosts: 2, wantErr: true},
		{name: "rejected twice", answers: []testserver.Response{deploymentInProgress, deploymentInProgress}, wantPosts: 2, wantErr: true, wantRepeatable: true},
		{name: "rejected as missing twice", answers: []testserver.Response{appNotFound, appNotFound}, wantPosts: 2, wantErr: true, wantRepeatable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(cmdio.MockDiscard(t.Context()), retry.IntervalMsVariable, "1")
			w, posts := scriptedDeployments(t, tc.answers...)
			err := Deploy(ctx, w, "myapp", sdkapps.AppDeployment{SourceCodePath: "/Workspace/app"})
			assert.Equal(t, tc.wantPosts, *posts)
			if !tc.wantErr {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, !tc.wantRepeatable, errors.Is(err, retry.ErrNotRepeatable))
			if !tc.wantRepeatable {
				assert.False(t, retry.IsTransient(ctx, err))
			}
		})
	}
}

package run

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/appdeploy"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/vfs"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type testAppRunner struct {
	m   *mocks.MockWorkspaceClient
	b   *bundle.Bundle
	ctx context.Context
}

func (ta *testAppRunner) run(t *testing.T) {
	r := appRunner{
		key:    "my_app",
		bundle: ta.b,
		app:    ta.b.Config.Resources.Apps["my_app"],
	}

	_, err := r.Run(ta.ctx, &Options{})
	require.NoError(t, err)
}

func setupBundle(t *testing.T) (context.Context, *bundle.Bundle, *mocks.MockWorkspaceClient) {
	root := t.TempDir()
	err := os.MkdirAll(filepath.Join(root, "my_app"), 0o700)
	require.NoError(t, err)

	b := &bundle.Bundle{
		BundleRootPath: root,
		SyncRootPath:   root,
		SyncRoot:       vfs.MustNew(root),
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath: "/Workspace/Users/foo@bar.test/",
			},
			Resources: config.Resources{
				Apps: map[string]*resources.App{
					"my_app": {
						App: apps.App{
							Name:           "my_app",
							SourceCodePath: "./my_app",
						},
					},
				},
			},
		},
	}

	mwc := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(mwc.WorkspaceClient)
	bundletest.SetLocation(b, "resources.apps.my_app", []diag.Location{{File: filepath.Join(root, "./databricks.yml")}})

	ctx := cmdio.MockDiscard(t.Context())

	diags := bundle.ApplySeq(ctx, b,
		mutator.DefineDefaultWorkspacePaths(),
		mutator.NormalizePaths(),
		mutator.TranslatePaths(),
	)
	require.Empty(t, diags)

	return ctx, b, mwc
}

func setupTestApp(t *testing.T, initialAppState apps.ApplicationState, initialComputeState apps.ComputeState) *testAppRunner {
	ctx, b, mwc := setupBundle(t)

	appApi := mwc.GetMockAppsAPI()
	appApi.EXPECT().Get(mock.Anything, apps.GetAppRequest{
		Name: "my_app",
	}).Return(&apps.App{
		Name: "my_app",
		AppStatus: &apps.ApplicationStatus{
			State: initialAppState,
		},
		ComputeStatus: &apps.ComputeStatus{
			State: initialComputeState,
		},
	}, nil)

	wait := &apps.WaitGetDeploymentAppSucceeded[apps.AppDeployment]{
		Poll: func(_ time.Duration, _ func(*apps.AppDeployment)) (*apps.AppDeployment, error) {
			return nil, nil
		},
	}
	appApi.EXPECT().Deploy(mock.Anything, apps.CreateAppDeploymentRequest{
		AppName: "my_app",
		AppDeployment: apps.AppDeployment{
			Mode:           apps.AppDeploymentModeSnapshot,
			SourceCodePath: "/Workspace/Users/foo@bar.test/files/my_app",
		},
	}).Return(wait, nil)

	return &testAppRunner{
		m:   mwc,
		b:   b,
		ctx: ctx,
	}
}

func TestAppRunStartedApp(t *testing.T) {
	r := setupTestApp(t, apps.ApplicationStateRunning, apps.ComputeStateActive)
	r.run(t)
}

func TestAppRunStoppedApp(t *testing.T) {
	r := setupTestApp(t, apps.ApplicationStateCrashed, apps.ComputeStateStopped)

	appsApi := r.m.GetMockAppsAPI()
	appsApi.EXPECT().Start(mock.Anything, apps.StartAppRequest{
		Name: "my_app",
	}).Return(&apps.WaitGetAppActive[apps.App]{
		Poll: func(_ time.Duration, _ func(*apps.App)) (*apps.App, error) {
			return &apps.App{
				Name: "my_app",
				AppStatus: &apps.ApplicationStatus{
					State: apps.ApplicationStateRunning,
				},
				ComputeStatus: &apps.ComputeStatus{
					State: apps.ComputeStateActive,
				},
			}, nil
		},
	}, nil)

	r.run(t)
}

func TestAppRunWithAnActiveDeploymentInProgress(t *testing.T) {
	r := setupTestApp(t, apps.ApplicationStateCrashed, apps.ComputeStateStopped)

	appsApi := r.m.GetMockAppsAPI()
	appsApi.EXPECT().Start(mock.Anything, apps.StartAppRequest{
		Name: "my_app",
	}).Return(&apps.WaitGetAppActive[apps.App]{
		Poll: func(_ time.Duration, _ func(*apps.App)) (*apps.App, error) {
			return &apps.App{
				Name: "my_app",
				AppStatus: &apps.ApplicationStatus{
					State: apps.ApplicationStateRunning,
				},
				ComputeStatus: &apps.ComputeStatus{
					State: apps.ComputeStateActive,
				},
				ActiveDeployment: &apps.AppDeployment{
					DeploymentId: "active_deployment_id",
					Status: &apps.AppDeploymentStatus{
						State: apps.AppDeploymentStateInProgress,
					},
				},
				PendingDeployment: &apps.AppDeployment{
					DeploymentId: "pending_deployment_id",
					Status: &apps.AppDeploymentStatus{
						State: apps.AppDeploymentStateCancelled,
					},
				},
			}, nil
		},
	}, nil)

	appsApi.EXPECT().WaitGetDeploymentAppSucceeded(mock.Anything, "my_app", "active_deployment_id", mock.Anything, mock.Anything).Return(nil, nil)

	r.run(t)
}

func TestAppDeployWithDeploymentInProgress(t *testing.T) {
	ctx, b, mwc := setupBundle(t)

	appApi := mwc.GetMockAppsAPI()
	appApi.EXPECT().Get(mock.Anything, apps.GetAppRequest{
		Name: "my_app",
	}).Return(&apps.App{
		Name: "my_app",
		AppStatus: &apps.ApplicationStatus{
			State: apps.ApplicationStateRunning,
		},
		ComputeStatus: &apps.ComputeStatus{
			State: apps.ComputeStateActive,
		},
	}, nil).Once()

	wait := &apps.WaitGetDeploymentAppSucceeded[apps.AppDeployment]{
		Poll: func(_ time.Duration, _ func(*apps.AppDeployment)) (*apps.AppDeployment, error) {
			return nil, nil
		},
	}

	// The first deployment is rejected, as the API does while another one is in progress
	appApi.EXPECT().Deploy(mock.Anything, apps.CreateAppDeploymentRequest{
		AppName: "my_app",
		AppDeployment: apps.AppDeployment{
			Mode:           apps.AppDeploymentModeSnapshot,
			SourceCodePath: "/Workspace/Users/foo@bar.test/files/my_app",
		},
	}).Return(nil, &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Cannot deploy app my_app as there is an active deployment in progress."}).Once()

	// After first deployment fails, we should get the app and wait for the deployment to complete
	appApi.EXPECT().Get(mock.Anything, apps.GetAppRequest{
		Name: "my_app",
	}).Return(&apps.App{
		Name: "my_app",
		ActiveDeployment: &apps.AppDeployment{
			DeploymentId: "active_deployment_id",
			Status: &apps.AppDeploymentStatus{
				State: apps.AppDeploymentStateInProgress,
			},
		},
	}, nil).Once()

	appApi.EXPECT().WaitGetDeploymentAppSucceeded(mock.Anything, "my_app", "active_deployment_id", mock.Anything, mock.Anything).Return(nil, nil)

	// Second one should succeed
	appApi.EXPECT().Deploy(mock.Anything, apps.CreateAppDeploymentRequest{
		AppName: "my_app",
		AppDeployment: apps.AppDeployment{
			Mode:           apps.AppDeploymentModeSnapshot,
			SourceCodePath: "/Workspace/Users/foo@bar.test/files/my_app",
		},
	}).Return(wait, nil).Once()

	r := &testAppRunner{
		m:   mwc,
		b:   b,
		ctx: ctx,
	}
	r.run(t)
}

func TestStopApp(t *testing.T) {
	ctx, b, mwc := setupBundle(t)
	appsApi := mwc.GetMockAppsAPI()
	appsApi.EXPECT().Stop(mock.Anything, apps.StopAppRequest{
		Name: "my_app",
	}).Return(&apps.WaitGetAppStopped[apps.App]{
		Poll: func(_ time.Duration, _ func(*apps.App)) (*apps.App, error) {
			return &apps.App{
				Name: "my_app",
				AppStatus: &apps.ApplicationStatus{
					State: apps.ApplicationStateUnavailable,
				},
			}, nil
		},
	}, nil)

	r := appRunner{
		key:    "my_app",
		bundle: b,
		app:    b.Config.Resources.Apps["my_app"],
	}

	err := r.Cancel(ctx, CancelOptions{})
	require.NoError(t, err)
}

func TestBuildAppDeploymentWithValueFrom(t *testing.T) {
	app := &resources.App{
		SourceCodePath: "/path/to/app",
		Config: &resources.AppConfig{
			Command: []string{"python", "app.py"},
			Env: []resources.AppEnvVar{
				{
					Name:  "REGULAR_VAR",
					Value: "regular_value",
				},
				{
					Name:      "SECRET_VAR",
					ValueFrom: "secrets/my-secret",
				},
				{
					Name:      "COMBINED_VAR",
					Value:     "default_value",
					ValueFrom: "secrets/override",
				},
			},
		},
	}

	deployment := appdeploy.BuildDeployment(app.SourceCodePath, app.Config, app.GitSource)

	require.Equal(t, apps.AppDeploymentModeSnapshot, deployment.Mode)
	require.Equal(t, "/path/to/app", deployment.SourceCodePath)
	require.Len(t, deployment.Command, 2)
	require.Equal(t, "python", deployment.Command[0])
	require.Equal(t, "app.py", deployment.Command[1])

	require.Len(t, deployment.EnvVars, 3)

	// Regular env var with value
	require.Equal(t, "REGULAR_VAR", deployment.EnvVars[0].Name)
	require.Equal(t, "regular_value", deployment.EnvVars[0].Value)
	require.Empty(t, deployment.EnvVars[0].ValueFrom)

	// Env var with value_from
	require.Equal(t, "SECRET_VAR", deployment.EnvVars[1].Name)
	require.Empty(t, deployment.EnvVars[1].Value)
	require.Equal(t, "secrets/my-secret", deployment.EnvVars[1].ValueFrom)

	// Env var with both value and value_from
	require.Equal(t, "COMBINED_VAR", deployment.EnvVars[2].Name)
	require.Equal(t, "default_value", deployment.EnvVars[2].Value)
	require.Equal(t, "secrets/override", deployment.EnvVars[2].ValueFrom)
}

func TestStopAppTimeout(t *testing.T) {
	ctx, b, mwc := setupBundle(t)
	var got time.Duration
	mwc.GetMockAppsAPI().EXPECT().Stop(mock.Anything, apps.StopAppRequest{
		Name: "my_app",
	}).Return(&apps.WaitGetAppStopped[apps.App]{
		Poll: func(timeout time.Duration, _ func(*apps.App)) (*apps.App, error) {
			got = timeout
			return &apps.App{Name: "my_app"}, nil
		},
	}, nil)

	r := appRunner{
		key:    "my_app",
		bundle: b,
		app:    b.Config.Resources.Apps["my_app"],
	}

	err := r.Cancel(ctx, CancelOptions{Timeout: time.Hour})
	require.NoError(t, err)
	assert.Equal(t, time.Hour, got)
}

func TestStopAppRetriesLostConnection(t *testing.T) {
	ctx, b, mwc := setupBundle(t)
	ctx = env.Set(ctx, retry.IntervalMsVariable, "1")
	connLost := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/apps/my_app", Err: errors.New("http2: client connection lost")}
	polls := 0
	mwc.GetMockAppsAPI().EXPECT().Stop(mock.Anything, apps.StopAppRequest{
		Name: "my_app",
	}).Return(&apps.WaitGetAppStopped[apps.App]{
		Name: "my_app",
		Poll: func(_ time.Duration, _ func(*apps.App)) (*apps.App, error) {
			polls++
			if polls == 1 {
				return nil, connLost
			}
			return &apps.App{Name: "my_app"}, nil
		},
	}, nil)

	r := appRunner{
		key:    "my_app",
		bundle: b,
		app:    b.Config.Resources.Apps["my_app"],
	}

	require.NoError(t, r.Cancel(ctx, CancelOptions{}))
	assert.Equal(t, 2, polls)
}

// An app found STARTING is waited for before the deploy; a dropped poll of that wait must not
// fail the run.
func TestAppRunStartingAppRetriesLostConnection(t *testing.T) {
	r := setupTestApp(t, apps.ApplicationStateUnavailable, apps.ComputeStateStarting)
	r.ctx = env.Set(r.ctx, retry.IntervalMsVariable, "1")
	connLost := &url.Error{Op: "Get", URL: "https://example.test/api/2.0/apps/my_app", Err: errors.New("http2: client connection lost")}
	appsApi := r.m.GetMockAppsAPI()
	appsApi.EXPECT().WaitGetAppActive(mock.Anything, "my_app", mock.Anything, mock.Anything).Return(nil, connLost).Once()
	appsApi.EXPECT().WaitGetAppActive(mock.Anything, "my_app", mock.Anything, mock.Anything).Return(&apps.App{Name: "my_app"}, nil).Once()

	r.run(t)
}

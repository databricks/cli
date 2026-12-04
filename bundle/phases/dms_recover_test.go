package phases

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/locker"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRecoverCreatedVersionAdoptsOnlyTheVersionItSent checks that a version found after a failed
// create is taken over only when it is still in progress and continues the chain this run sent.
func TestRecoverCreatedVersionAdoptsOnlyTheVersionItSent(t *testing.T) {
	sent := bundledeployments.Version{
		PreviousVersionId: "1",
		VersionType:       bundledeployments.VersionTypeVersionTypeDeploy,
		CliVersion:        "0.300.0",
	}
	inProgress := bundledeployments.VersionStatusVersionStatusInProgress
	for _, tc := range []struct {
		name  string
		found bundledeployments.Version
		adopt bool
	}{
		{
			name:  "the version this run sent",
			found: bundledeployments.Version{Status: inProgress, PreviousVersionId: "1", VersionType: sent.VersionType, CliVersion: "0.300.0"},
			adopt: true,
		},
		{
			name:  "completed",
			found: bundledeployments.Version{Status: bundledeployments.VersionStatusVersionStatusCompleted, PreviousVersionId: "1", VersionType: sent.VersionType, CliVersion: "0.300.0"},
		},
		{
			name:  "another previous version",
			found: bundledeployments.Version{Status: inProgress, PreviousVersionId: "0", VersionType: sent.VersionType, CliVersion: "0.300.0"},
		},
		{
			name:  "another version type",
			found: bundledeployments.Version{Status: inProgress, PreviousVersionId: "1", VersionType: bundledeployments.VersionTypeVersionTypeDestroy, CliVersion: "0.300.0"},
		},
		{
			name:  "another CLI version",
			found: bundledeployments.Version{Status: inProgress, PreviousVersionId: "1", VersionType: sent.VersionType, CliVersion: "0.299.0"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle(http.MethodGet, "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}", func(req testserver.Request) any {
				return tc.found
			})
			w, err := databricks.NewWorkspaceClient((*databricks.Config)(&config.Config{
				Host:  server.URL,
				Token: "token",
				HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
					return nil, nil
				},
			}))
			require.NoError(t, err)

			got := recoverCreatedVersion(t.Context(), w, "d1", 2, sent, errors.New("version_id 2 must be greater"))
			if tc.adopt {
				require.NotNil(t, got)
				assert.Equal(t, inProgress, got.Status)
			} else {
				assert.Nil(t, got)
			}
		})
	}
}

func TestHoldsDeployLockReadsTheLockBack(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(&config.Config{
		Host:  server.URL,
		Token: "token",
		HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
			return nil, nil
		},
	}))
	require.NoError(t, err)
	ctx := t.Context()
	const dir = "/Workspace/Users/someone/.bundle/x/default/state"
	require.NoError(t, w.Workspace.MkdirsByPath(ctx, dir))

	ours, err := locker.CreateLocker("someone", dir, w)
	require.NoError(t, err)
	require.NoError(t, ours.Lock(ctx, false))
	b := &bundle.Bundle{Locker: ours}
	assert.True(t, holdsDeployLock(ctx, b))

	// Another run forces the lock away; this run's locker still says it is active.
	other, err := locker.CreateLocker("someone-else", dir, w)
	require.NoError(t, err)
	require.NoError(t, other.Lock(ctx, true))
	assert.True(t, ours.Active)
	assert.False(t, holdsDeployLock(ctx, b))
}

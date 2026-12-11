package phases

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/locker"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRecoverCreatedVersionAdoptsOnlyTheVersionItSent checks that a version found after a failed
// create is taken over only when it is still in progress, continues the chain this run sent, was
// created no earlier than this run's first attempt and stages the operations this run sent.
func TestRecoverCreatedVersionAdoptsOnlyTheVersionItSent(t *testing.T) {
	firstAttempt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	createdAfter := sdktime.New(firstAttempt.Add(time.Millisecond))
	sent := bundledeployments.Version{
		PreviousVersionId: "1",
		VersionType:       bundledeployments.VersionTypeVersionTypeDeploy,
		CliVersion:        "0.300.0",
		AutoDeployAttempt: "webhook-triggers/t/attempts/b",
		Operations: []bundledeployments.StagedOperation{
			{ResourceKey: "jobs.foo", ActionType: bundledeployments.OperationActionTypeOperationActionTypeCreate},
			{ResourceKey: "jobs.bar", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
		},
	}
	sentOperations := []bundledeployments.Operation{
		{ResourceKey: "jobs.bar", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
		{ResourceKey: "jobs.foo", ActionType: bundledeployments.OperationActionTypeOperationActionTypeCreate},
	}
	inProgress := bundledeployments.VersionStatusVersionStatusInProgress
	ours := bundledeployments.Version{
		Status:            inProgress,
		PreviousVersionId: "1",
		VersionType:       sent.VersionType,
		CliVersion:        "0.300.0",
		AutoDeployAttempt: sent.AutoDeployAttempt,
		CreateTime:        createdAfter,
	}
	earlierAttempt := ours
	earlierAttempt.AutoDeployAttempt = "webhook-triggers/t/attempts/a"
	for _, tc := range []struct {
		name       string
		found      bundledeployments.Version
		operations []bundledeployments.Operation
		adopt      bool
	}{
		{
			name:       "the version this run sent",
			found:      ours,
			operations: sentOperations,
			adopt:      true,
		},
		{
			name: "created at the first attempt",
			found: bundledeployments.Version{
				Status:            inProgress,
				PreviousVersionId: "1",
				VersionType:       sent.VersionType,
				CliVersion:        "0.300.0",
				AutoDeployAttempt: sent.AutoDeployAttempt,
				CreateTime:        sdktime.New(firstAttempt),
			},
			operations: sentOperations,
			adopt:      true,
		},
		{
			name: "completed",
			found: bundledeployments.Version{
				Status:            bundledeployments.VersionStatusVersionStatusCompleted,
				PreviousVersionId: "1",
				VersionType:       sent.VersionType,
				CliVersion:        "0.300.0",
				CreateTime:        createdAfter,
			},
			operations: sentOperations,
		},
		{
			name: "another previous version",
			found: bundledeployments.Version{
				Status:            inProgress,
				PreviousVersionId: "0",
				VersionType:       sent.VersionType,
				CliVersion:        "0.300.0",
				CreateTime:        createdAfter,
			},
			operations: sentOperations,
		},
		{
			name: "another version type",
			found: bundledeployments.Version{
				Status:            inProgress,
				PreviousVersionId: "1",
				VersionType:       bundledeployments.VersionTypeVersionTypeDestroy,
				CliVersion:        "0.300.0",
				CreateTime:        createdAfter,
			},
			operations: sentOperations,
		},
		{
			name: "another CLI version",
			found: bundledeployments.Version{
				Status:            inProgress,
				PreviousVersionId: "1",
				VersionType:       sent.VersionType,
				CliVersion:        "0.299.0",
				CreateTime:        createdAfter,
			},
			operations: sentOperations,
		},
		{
			name:       "another auto-deploy attempt",
			found:      earlierAttempt,
			operations: sentOperations,
		},
		{
			name: "created before the first attempt",
			found: bundledeployments.Version{
				Status:            inProgress,
				PreviousVersionId: "1",
				VersionType:       sent.VersionType,
				CliVersion:        "0.300.0",
				CreateTime:        sdktime.New(firstAttempt.Add(-time.Millisecond)),
			},
			operations: sentOperations,
		},
		{
			name: "no create time",
			found: bundledeployments.Version{
				Status:            inProgress,
				PreviousVersionId: "1",
				VersionType:       sent.VersionType,
				CliVersion:        "0.300.0",
			},
			operations: sentOperations,
		},
		{
			name:  "another action",
			found: ours,
			operations: []bundledeployments.Operation{
				{ResourceKey: "jobs.bar", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
				{ResourceKey: "jobs.foo", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
			},
		},
		{
			name:  "another resource",
			found: ours,
			operations: []bundledeployments.Operation{
				{ResourceKey: "jobs.bar", ActionType: bundledeployments.OperationActionTypeOperationActionTypeUpdate},
				{ResourceKey: "jobs.baz", ActionType: bundledeployments.OperationActionTypeOperationActionTypeCreate},
			},
		},
		{
			name:       "fewer operations",
			found:      ours,
			operations: sentOperations[:1],
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			server.Handle(http.MethodGet, "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}", func(req testserver.Request) any {
				return tc.found
			})
			server.Handle(http.MethodGet, "/api/2.0/bundle/deployments/{deployment_id}/versions/{version_id}/operations", func(req testserver.Request) any {
				return bundledeployments.ListOperationsResponse{Operations: tc.operations}
			})
			w, err := databricks.NewWorkspaceClient((*databricks.Config)(&config.Config{
				Host:  server.URL,
				Token: "token",
				HostMetadataResolver: func(context.Context, string) (*config.HostMetadata, error) {
					return nil, nil
				},
			}))
			require.NoError(t, err)

			got := recoverCreatedVersion(t.Context(), w, "d1", 2, sent, firstAttempt, errors.New("version_id 2 must be greater"))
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

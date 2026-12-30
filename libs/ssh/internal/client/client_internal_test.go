package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/ssh/internal/openssh"
	"github.com/databricks/cli/libs/ssh/internal/vscode"
	sshWorkspace "github.com/databricks/cli/libs/ssh/internal/workspace"
	"github.com/databricks/cli/libs/ssh/proxy"
	"github.com/databricks/cli/libs/ssh/sshconfig"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/environments"
	"github.com/databricks/databricks-sdk-go/service/files"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestValidateClusterAccessSingleUser(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockClustersAPI().EXPECT().Get(ctx, compute.GetClusterRequest{ClusterId: "cluster-123"}).Return(&compute.ClusterDetails{
		DataSecurityMode: compute.DataSecurityModeSingleUser,
		SingleUserName:   "me@example.com",
	}, nil)

	err := ValidateClusterAccess(ctx, m.WorkspaceClient, "cluster-123")
	assert.NoError(t, err)
}

// A dedicated cluster reporting the newer DATA_SECURITY_MODE_DEDICATED enum (rather than the
// legacy SINGLE_USER alias) must still pass validation.
func TestValidateClusterAccessDedicatedEnum(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockClustersAPI().EXPECT().Get(ctx, compute.GetClusterRequest{ClusterId: "cluster-123"}).Return(&compute.ClusterDetails{
		DataSecurityMode: compute.DataSecurityModeDataSecurityModeDedicated,
		SingleUserName:   "me@example.com",
	}, nil)

	err := ValidateClusterAccess(ctx, m.WorkspaceClient, "cluster-123")
	assert.NoError(t, err)
}

func TestValidateClusterAccessInvalidAccessMode(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockClustersAPI().EXPECT().Get(ctx, compute.GetClusterRequest{ClusterId: "cluster-123"}).Return(&compute.ClusterDetails{
		DataSecurityMode: compute.DataSecurityModeUserIsolation,
	}, nil)

	err := ValidateClusterAccess(ctx, m.WorkspaceClient, "cluster-123")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "must be a dedicated single-user cluster")
	// The error surfaces the UI label ("Standard"), not the raw API enum (USER_ISOLATION).
	assert.Contains(t, err.Error(), "Current access mode: Standard")
	assert.NotContains(t, err.Error(), "USER_ISOLATION")
}

// A Dedicated cluster assigned to a group (no single_user_name) is rejected, and the error
// reports the mode specifically as "Dedicated (group)".
func TestValidateClusterAccessDedicatedGroup(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockClustersAPI().EXPECT().Get(ctx, compute.GetClusterRequest{ClusterId: "cluster-123"}).Return(&compute.ClusterDetails{
		DataSecurityMode: compute.DataSecurityModeDataSecurityModeDedicated,
	}, nil)

	err := ValidateClusterAccess(ctx, m.WorkspaceClient, "cluster-123")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "must be a dedicated single-user cluster")
	assert.Contains(t, err.Error(), "Current access mode: Dedicated (group)")
}

func TestAccessModeUILabel(t *testing.T) {
	tests := []struct {
		mode           compute.DataSecurityMode
		singleUserName string
		want           string
	}{
		{compute.DataSecurityModeSingleUser, "me@example.com", "Dedicated (single user)"},
		{compute.DataSecurityModeDataSecurityModeDedicated, "me@example.com", "Dedicated (single user)"},
		{compute.DataSecurityModeDataSecurityModeDedicated, "", "Dedicated (group)"},
		{compute.DataSecurityModeUserIsolation, "", "Standard"},
		{compute.DataSecurityModeDataSecurityModeStandard, "", "Standard"},
		{compute.DataSecurityModeNone, "", "No isolation"},
		// Legacy/unknown modes fall back to the raw API value.
		{compute.DataSecurityModeLegacyTableAcl, "", "LEGACY_TABLE_ACL"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, accessModeUILabel(tt.mode, tt.singleUserName), "mode=%s", tt.mode)
	}
}

func TestValidateClusterAccessClusterNotFound(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockClustersAPI().EXPECT().Get(ctx, compute.GetClusterRequest{ClusterId: "nonexistent"}).Return(nil, errors.New("cluster not found"))

	err := ValidateClusterAccess(ctx, m.WorkspaceClient, "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get cluster information for cluster ID 'nonexistent'")
}

// assertServerStartFailure asserts that err is tagged with the server start step want.
func assertServerStartFailure(t *testing.T, err error, want protos.SshTunnelServerStartFailure) {
	t.Helper()
	startErr, ok := errors.AsType[*serverStartError](err)
	require.True(t, ok, "error is not a *serverStartError: %v", err)
	assert.Equal(t, want, startErr.reason)
}

// terminatedRun builds a job run whose SSH server task has terminated, for the failure-surfacing tests.
func terminatedRun(runID, taskRunID int64, message, pageURL string) *jobs.Run {
	return &jobs.Run{
		RunId:      runID,
		RunPageUrl: pageURL,
		Tasks: []jobs.RunTask{{
			TaskKey: sshServerTaskKey,
			RunId:   taskRunID,
			Status: &jobs.RunStatus{
				State:              jobs.RunLifecycleStateV2StateTerminated,
				TerminationDetails: &jobs.TerminationDetails{Message: message},
			},
		}},
	}
}

func TestResolveBaseEnvironment(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())

	listReturns := func(m *mocks.MockWorkspaceClient, envs []environments.WorkspaceBaseEnvironment) {
		m.GetMockEnvironmentsAPI().EXPECT().
			ListWorkspaceBaseEnvironmentsAll(mock.Anything, environments.ListWorkspaceBaseEnvironmentsRequest{}).
			Return(envs, nil)
	}

	t.Run("workspace env.yaml path exists", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, "/Workspace/path/to/env.yaml").
			Return(&workspace.ObjectInfo{Path: "/Workspace/path/to/env.yaml", ObjectType: workspace.ObjectTypeFile}, nil)

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Workspace/path/to/env.yaml", "")
		require.NoError(t, err)
		assert.Equal(t, "/Workspace/path/to/env.yaml", got)
	})

	t.Run("workspace path missing", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, "/Workspace/missing/env.yaml").
			Return(nil, apierr.ErrResourceDoesNotExist)

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Workspace/missing/env.yaml", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment file "/Workspace/missing/env.yaml" does not exist`)
	})

	t.Run("workspace path is a directory", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, "/Workspace/path/to").
			Return(&workspace.ObjectInfo{Path: "/Workspace/path/to", ObjectType: workspace.ObjectTypeDirectory}, nil)

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Workspace/path/to", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment path "/Workspace/path/to" is a directory, not an env.yaml file`)
	})

	t.Run("workspace path is a notebook", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, "/Workspace/path/to/env").
			Return(&workspace.ObjectInfo{Path: "/Workspace/path/to/env", ObjectType: workspace.ObjectTypeNotebook}, nil)

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Workspace/path/to/env", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment path "/Workspace/path/to/env" is a notebook, not an env.yaml file`)
	})

	t.Run("volume path exists", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockFilesAPI().EXPECT().GetMetadata(mock.Anything, files.GetMetadataRequest{FilePath: "/Volumes/c/s/v/env.yaml"}).
			Return(&files.GetMetadataResponse{}, nil)

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Volumes/c/s/v/env.yaml", "")
		require.NoError(t, err)
		assert.Equal(t, "/Volumes/c/s/v/env.yaml", got)
	})

	t.Run("volume path missing", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockFilesAPI().EXPECT().GetMetadata(mock.Anything, files.GetMetadataRequest{FilePath: "/Volumes/c/s/v/env.yaml"}).
			Return(nil, apierr.ErrNotFound)

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Volumes/c/s/v/env.yaml", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment file "/Volumes/c/s/v/env.yaml" does not exist`)
	})

	t.Run("path check other error", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, "/Workspace/path/to/env.yaml").
			Return(nil, errors.New("boom"))

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Workspace/path/to/env.yaml", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `failed to check base environment file "/Workspace/path/to/env.yaml"`)
		assert.Contains(t, err.Error(), "boom")
	})

	// The CPU/GPU type of an env.yaml file can't be determined, so paths aren't type-checked.
	t.Run("path skips type check", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		m.GetMockWorkspaceAPI().EXPECT().GetStatusByPath(mock.Anything, "/Workspace/path/to/env.yaml").
			Return(&workspace.ObjectInfo{Path: "/Workspace/path/to/env.yaml", ObjectType: workspace.ObjectTypeFile}, nil)

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "/Workspace/path/to/env.yaml", "GPU_1xA10")
		require.NoError(t, err)
		assert.Equal(t, "/Workspace/path/to/env.yaml", got)
	})

	t.Run("resource ID with CPU type and no accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "other", Name: "workspace-base-environments/dbe_other", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
			{DisplayName: "cpu-env", Name: "workspace-base-environments/dbe_123", BaseEnvironmentType: environments.BaseEnvironmentTypeCpu},
		})

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_123", "")
		require.NoError(t, err)
		assert.Equal(t, "workspace-base-environments/dbe_123", got)
	})

	t.Run("resource ID GPU without accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "other", Name: "workspace-base-environments/dbe_other", BaseEnvironmentType: environments.BaseEnvironmentTypeCpu},
			{DisplayName: "gpu-env", Name: "workspace-base-environments/dbe_gpu", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_gpu", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment "workspace-base-environments/dbe_gpu" is a GPU environment; pass --accelerator`)
	})

	t.Run("resource ID GPU with accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "other", Name: "workspace-base-environments/dbe_other", BaseEnvironmentType: environments.BaseEnvironmentTypeCpu},
			{DisplayName: "gpu-env", Name: "workspace-base-environments/dbe_gpu", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
		})

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_gpu", "GPU_1xA10")
		require.NoError(t, err)
		assert.Equal(t, "workspace-base-environments/dbe_gpu", got)
	})

	t.Run("resource ID CPU with accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "cpu-env", Name: "workspace-base-environments/dbe_cpu", BaseEnvironmentType: environments.BaseEnvironmentTypeCpu},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_cpu", "GPU_1xA10")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment "workspace-base-environments/dbe_cpu" is a CPU environment and cannot be used with --accelerator=GPU_1xA10`)
	})

	// Databricks-provided (system) environments appear in the listing but Get answers 404
	// for them. No Get expectation is set, so the mock fails the test if Get is called.
	t.Run("system resource ID found only in listing", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "system-gpu", Name: "workspace-base-environments/dbe_system_gpu", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
		})

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_system_gpu", "GPU_1xA10")
		require.NoError(t, err)
		assert.Equal(t, "workspace-base-environments/dbe_system_gpu", got)
	})

	t.Run("resource ID not found", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "other", Name: "workspace-base-environments/dbe_other"},
			{DisplayName: "another", Name: "workspace-base-environments/dbe_another"},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_missing", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no workspace base environment found with ID "workspace-base-environments/dbe_missing"; available IDs: "workspace-base-environments/dbe_another", "workspace-base-environments/dbe_other"`)
	})

	t.Run("resource ID not found in empty workspace", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, nil)

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/dbe_missing", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no workspace base environment found with ID "workspace-base-environments/dbe_missing"; the workspace has no base environments`)
	})

	// A resource ID is matched against Name only, never against a display name that happens
	// to look like one.
	t.Run("resource ID does not match by display name", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "workspace-base-environments/x", Name: "workspace-base-environments/other"},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "workspace-base-environments/x", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no workspace base environment found with ID "workspace-base-environments/x"; available IDs: "workspace-base-environments/other"`)
	})

	t.Run("display name resolves to resource ID", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "other", Name: "workspace-base-environments/dbe_other"},
			{DisplayName: "my-env", Name: "workspace-base-environments/dbe_mine"},
		})

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "my-env", "")
		require.NoError(t, err)
		assert.Equal(t, "workspace-base-environments/dbe_mine", got)
	})

	t.Run("display name GPU without accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "gpu-env", Name: "workspace-base-environments/dbe_gpu", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "gpu-env", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment "gpu-env" is a GPU environment; pass --accelerator`)
	})

	t.Run("display name CPU with accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "cpu-env", Name: "workspace-base-environments/dbe_cpu", BaseEnvironmentType: environments.BaseEnvironmentTypeCpu},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "cpu-env", "GPU_1xA10")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment "cpu-env" is a CPU environment and cannot be used with --accelerator=GPU_1xA10`)
	})

	// The API documents CPU as the default type, so an unset type is treated as CPU.
	t.Run("display name with empty type and accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "my-env", Name: "workspace-base-environments/dbe_mine"},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "my-env", "GPU_1xA10")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `base environment "my-env" is a CPU environment and cannot be used with --accelerator=GPU_1xA10`)
	})

	t.Run("display name GPU with accelerator", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "gpu-env", Name: "workspace-base-environments/dbe_gpu", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
		})

		got, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "gpu-env", "GPU_1xA10")
		require.NoError(t, err)
		assert.Equal(t, "workspace-base-environments/dbe_gpu", got)
	})

	t.Run("display name not found", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "other", Name: "workspace-base-environments/dbe_other"},
			{DisplayName: "another", Name: "workspace-base-environments/dbe_another"},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "my-env", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no workspace base environment found with display name "my-env"; available display names: "another", "other"`)
	})

	t.Run("display name not found in empty workspace", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, nil)

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "my-env", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `no workspace base environment found with display name "my-env"; the workspace has no base environments`)
	})

	t.Run("display name ambiguous", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		listReturns(m, []environments.WorkspaceBaseEnvironment{
			{DisplayName: "my-env", Name: "workspace-base-environments/dbe_1"},
			{DisplayName: "my-env", Name: "workspace-base-environments/dbe_2"},
		})

		_, err := resolveBaseEnvironment(ctx, m.WorkspaceClient, "my-env", "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), `multiple workspace base environments found with display name "my-env"`)
	})
}

// An invalid --base-environment is rejected before the running server is looked up, so it is
// rejected even when that server would be reused. The mock fails the test on any call other
// than the base environments listing, including the workspace metadata lookup.
func TestEnsureSSHServerIsRunningValidatesBaseEnvironmentFirst(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	opts := ClientOptions{ConnectionName: "my-conn", BaseEnvironment: "gpu-env"}

	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockEnvironmentsAPI().EXPECT().
		ListWorkspaceBaseEnvironmentsAll(mock.Anything, environments.ListWorkspaceBaseEnvironmentsRequest{}).
		Return([]environments.WorkspaceBaseEnvironment{
			{DisplayName: "gpu-env", Name: "workspace-base-environments/dbe_gpu", BaseEnvironmentType: environments.BaseEnvironmentTypeGpu},
		}, nil)

	_, _, _, err := ensureSSHServerIsRunning(ctx, m.WorkspaceClient, "1.0.0", "scope", opts)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `base environment "gpu-env" is a GPU environment; pass --accelerator`)
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureBaseEnvironmentFailed)
}

// A failure preparing the bootstrap job, before anything is submitted, is tagged SUBMIT_FAILED.
// Jobs.Submit has no mock expectation, so a submit fails the test.
func TestSubmitSSHTunnelJobReportsSubmitFailure(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil)
	m.GetMockWorkspaceAPI().EXPECT().MkdirsByPath(mock.Anything, mock.Anything).Return(errors.New("permission denied"))

	_, err := submitSSHTunnelJob(ctx, m.WorkspaceClient, "1.0.0", "scope", "", ClientOptions{ClusterID: "cluster-123"})
	require.Error(t, err)
	assert.Equal(t, "failed to create directory in the remote workspace: permission denied", err.Error())
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureSubmitFailed)
}

func TestDescribeRunFailureIncludesMessageTraceAndURL(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "Could not reach driver of cluster 0605-x.", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(
		&jobs.RunOutput{Error: "Run failed with error message", ErrorTrace: "Traceback (most recent call last): boom"}, nil)

	out := describeRunFailure(ctx, m.WorkspaceClient, 1)
	assert.Contains(t, out, "Could not reach driver of cluster 0605-x.")
	assert.Contains(t, out, "Run failed with error message")
	assert.Contains(t, out, "Traceback (most recent call last): boom")
	assert.Contains(t, out, "https://example.test/run/1")
}

func TestDescribeRunFailureTruncatesLongTrace(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	longTrace := strings.Repeat("x", maxRunFailureTraceBytes+500) + "TAIL_MARKER"
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(
		&jobs.RunOutput{ErrorTrace: longTrace}, nil)

	out := describeRunFailure(ctx, m.WorkspaceClient, 1)
	assert.Contains(t, out, "...")
	assert.Contains(t, out, "TAIL_MARKER")
	// The leading run of 'x' is dropped by truncation.
	assert.NotContains(t, out, strings.Repeat("x", maxRunFailureTraceBytes+1))
}

func TestDescribeRunFailureDeduplicatesErrorInTrace(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	errMsg := "SSH server exited with code 1. Last server logs:\nLOG_MARKER"
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(
		&jobs.RunOutput{Error: errMsg, ErrorTrace: "Traceback (most recent call last):\n  boom\nRuntimeError: " + errMsg}, nil)

	out := describeRunFailure(ctx, m.WorkspaceClient, 1)
	assert.Contains(t, out, "Traceback (most recent call last):")
	assert.Equal(t, 1, strings.Count(out, "LOG_MARKER"))
}

func TestDescribeRunFailureTruncatesLongError(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	longError := strings.Repeat("x", maxRunFailureTraceBytes+500) + "TAIL_MARKER"
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(
		&jobs.RunOutput{Error: longError}, nil)

	out := describeRunFailure(ctx, m.WorkspaceClient, 1)
	assert.Contains(t, out, "...")
	assert.Contains(t, out, "TAIL_MARKER")
	assert.NotContains(t, out, strings.Repeat("x", maxRunFailureTraceBytes+1))
}

func TestDescribeRunFailureNoRunID(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	out := describeRunFailure(ctx, m.WorkspaceClient, 0)
	assert.Contains(t, out, "no job run ID")
}

func TestRunFailureIfTerminated(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())

	t.Run("terminated", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		api := m.GetMockJobsAPI()
		api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
			terminatedRun(1, 99, "boom", "https://example.test/run/1"), nil)
		api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(
			&jobs.RunOutput{}, nil)

		desc, terminated := runFailureIfTerminated(ctx, m.WorkspaceClient, 1)
		assert.True(t, terminated)
		assert.Contains(t, desc, "boom")
	})

	t.Run("still running", func(t *testing.T) {
		m := mocks.NewMockWorkspaceClient(t)
		api := m.GetMockJobsAPI()
		api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(&jobs.Run{
			RunId: 1,
			Tasks: []jobs.RunTask{{
				TaskKey: sshServerTaskKey,
				Status:  &jobs.RunStatus{State: jobs.RunLifecycleStateV2StateRunning},
			}},
		}, nil)

		_, terminated := runFailureIfTerminated(ctx, m.WorkspaceClient, 1)
		assert.False(t, terminated)
	})
}

func TestWaitForJobToStartSurfacesFailure(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "Could not reach driver of cluster 0605-x.", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(
		&jobs.RunOutput{}, nil)

	err := waitForJobToStart(ctx, m.WorkspaceClient, 1, ClientOptions{TaskStartupTimeout: 30 * time.Second})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ssh server bootstrap job failed")
	assert.Contains(t, err.Error(), "Could not reach driver of cluster 0605-x.")
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureRunFailedBeforeStart)
}

func TestWaitForJobToStartReportsStatusFailure(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(nil, errors.New("boom"))

	err := waitForJobToStart(ctx, m.WorkspaceClient, 1, ClientOptions{TaskStartupTimeout: 30 * time.Second})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get job run status: boom")
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureRunStatusFailed)
}

// A task that never leaves PENDING is compute that is slow to start or has no capacity, which is
// what TASK_START_TIMEOUT separates from the other server start failures.
func TestWaitForJobToStartReportsStartTimeout(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(&jobs.Run{
		RunId: 1,
		Tasks: []jobs.RunTask{{
			TaskKey: sshServerTaskKey,
			Status:  &jobs.RunStatus{State: jobs.RunLifecycleStateV2StatePending},
		}},
	}, nil)

	err := waitForJobToStart(ctx, m.WorkspaceClient, 1, ClientOptions{TaskStartupTimeout: time.Millisecond})
	require.Error(t, err)
	_, timedOut := errors.AsType[*retries.ErrTimedOut](err)
	assert.True(t, timedOut)
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureTaskStartTimeout)
}

// A wait stopped with Ctrl+C reports the cancellation, which the SDK waiter would report as a timeout: the command
// exits 1, not with the code of a failure that a retry may fix.
func TestWaitForJobToStartReportsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).RunAndReturn(func(context.Context, jobs.GetRunRequest) (*jobs.Run, error) {
		cancel()
		return &jobs.Run{
			RunId: 1,
			Tasks: []jobs.RunTask{{TaskKey: sshServerTaskKey, Status: &jobs.RunStatus{State: jobs.RunLifecycleStateV2StatePending}}},
		}, nil
	})

	err := waitForJobToStart(ctx, m.WorkspaceClient, 1, ClientOptions{TaskStartupTimeout: time.Minute})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, exitcode.Failure, exitcode.FromError(err))
}

// Ctrl+C while fetching the output of a failed run keeps the failure and its log link: only an SDK waiter's timeout
// becomes the cancellation.
func TestWaitForJobToStartKeepsFailureOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "Could not reach driver of cluster 0605-x.", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).RunAndReturn(func(context.Context, jobs.GetRunOutputRequest) (*jobs.RunOutput, error) {
		cancel()
		return nil, context.Canceled
	})

	err := waitForJobToStart(ctx, m.WorkspaceClient, 1, ClientOptions{TaskStartupTimeout: time.Minute})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ssh server bootstrap job failed")
	assert.Contains(t, err.Error(), "Could not reach driver of cluster 0605-x.")
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureRunFailedBeforeStart)
}

// Ctrl+C while the cluster starts reports the cancellation, which the SDK waiter reports as a timeout.
func TestCheckClusterStateReportsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(cmdio.MockDiscard(t.Context()))
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockClustersAPI().EXPECT().EnsureClusterIsRunning(mock.Anything, "cluster-123").RunAndReturn(func(ctx context.Context, _ string) error {
		cancel()
		// What the SDK's waiter returns when its context ends while the cluster is still pending.
		_, err := retries.Poll(ctx, time.Minute, func() (*struct{}, *retries.Err) {
			return nil, retries.Continues("cluster cluster-123 is PENDING")
		})
		return err
	})

	err := checkClusterState(ctx, m.WorkspaceClient, "cluster-123", true)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, exitcode.Failure, exitcode.FromError(err))
}

// The bootstrap run died after its task reached RUNNING, before the server published metadata.
func TestWaitForSubmittedServerReportsRunFailedAfterStart(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockJobsAPI()
	api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(
		terminatedRun(1, 99, "Could not reach driver of cluster 0605-x.", "https://example.test/run/1"), nil)
	api.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 99}).Return(&jobs.RunOutput{}, nil)

	lookup := func() (serverMetadata, error) {
		return serverMetadata{}, errServerMetadata
	}
	_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 1, "", ClientOptions{ClusterID: "cluster-123"}, lookup)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ssh server bootstrap job failed")
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureRunFailedAfterStart)
}

// The task is running but the server never answers before the metadata timeout.
func TestWaitForSubmittedServerReportsServerNotReady(t *testing.T) {
	timeout, interval := serverMetadataTimeout, serverMetadataPollInterval
	serverMetadataTimeout, serverMetadataPollInterval = 3*time.Millisecond, time.Millisecond
	t.Cleanup(func() { serverMetadataTimeout, serverMetadataPollInterval = timeout, interval })

	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	calls := 0
	lookup := func() (serverMetadata, error) {
		calls++
		return serverMetadata{}, errServerMetadata
	}

	// Run ID 0 skips the run status checks, so the test needs no jobs API.
	_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 0, "", ClientOptions{ClusterID: "cluster-123"}, lookup)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to start the ssh server")
	assert.Equal(t, 3, calls)
	assertServerStartFailure(t, err, protos.SshTunnelServerStartFailureServerNotReady)
}

// When the last lookup after the submit could not read the server's state, the step is the
// lookup, not a server that never became ready. Only the lookup's own error counts: a server
// rejected for its usage policy was read fine and is still not ready.
func TestWaitForSubmittedServerReportsLookupFailure(t *testing.T) {
	timeout, interval := serverMetadataTimeout, serverMetadataPollInterval
	serverMetadataTimeout, serverMetadataPollInterval = 3*time.Millisecond, time.Millisecond
	t.Cleanup(func() { serverMetadataTimeout, serverMetadataPollInterval = timeout, interval })

	for _, tc := range []struct {
		name   string
		meta   serverMetadata
		err    error
		reason protos.SshTunnelServerStartFailure
	}{
		{"auth error", serverMetadata{}, &apierr.APIError{StatusCode: http.StatusUnauthorized, Message: "unauthorized"}, protos.SshTunnelServerStartFailureLookupFailed},
		{"offline", serverMetadata{}, errors.Join(errServerMetadata, refusedDialError(t)), protos.SshTunnelServerStartFailureLookupFailed},
		{"deadline", serverMetadata{}, errors.Join(errServerMetadata, context.DeadlineExceeded), protos.SshTunnelServerStartFailureLookupFailed},
		{"workspace auth error", serverMetadata{}, errors.Join(errServerMetadata, fmt.Errorf("failed to get current user: %w", &apierr.APIError{StatusCode: http.StatusUnauthorized, Message: "unauthorized"})), protos.SshTunnelServerStartFailureLookupFailed},
		{"workspace server error", serverMetadata{}, errors.Join(errServerMetadata, fmt.Errorf("failed to download metadata file: %w", &apierr.APIError{StatusCode: http.StatusInternalServerError, Message: "internal error"})), protos.SshTunnelServerStartFailureLookupFailed},
		{"metadata file missing", serverMetadata{}, errors.Join(errServerMetadata, &sshWorkspace.MetadataNotFoundError{Err: fmt.Errorf("failed to download metadata file: %w", &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST", Message: "not found"})}), protos.SshTunnelServerStartFailureServerNotReady},
		{"workspace not found error", serverMetadata{}, errors.Join(errServerMetadata, fmt.Errorf("failed to get current user: %w", &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "NOT_FOUND", Message: "not found"})), protos.SshTunnelServerStartFailureLookupFailed},
		{"server not ok", serverMetadata{}, metadataResponseError(http.StatusBadGateway, nil), protos.SshTunnelServerStartFailureServerNotReady},
		{"other usage policy", serverMetadata{UsagePolicyID: "other-policy"}, nil, protos.SshTunnelServerStartFailureServerNotReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			m := mocks.NewMockWorkspaceClient(t)
			lookup := func() (serverMetadata, error) {
				return tc.meta, tc.err
			}

			// Run ID 0 skips the run status checks, so the test needs no jobs API.
			opts := ClientOptions{ClusterID: "cluster-123", UsagePolicyID: "my-policy"}
			_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 0, "", opts, lookup)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "failed to start the ssh server")
			assertServerStartFailure(t, err, tc.reason)
		})
	}
}

// The same classification through getServerMetadata itself, which reports every workspace API
// error as errServerMetadata: a failed auth is a failed lookup, a missing metadata file is a
// server that is not up yet.
func TestWaitForSubmittedServerClassifiesGetServerMetadataErrors(t *testing.T) {
	timeout, interval := serverMetadataTimeout, serverMetadataPollInterval
	serverMetadataTimeout, serverMetadataPollInterval = 2*time.Millisecond, time.Millisecond
	t.Cleanup(func() { serverMetadataTimeout, serverMetadataPollInterval = timeout, interval })

	for _, tc := range []struct {
		name   string
		setup  func(m *mocks.MockWorkspaceClient)
		reason protos.SshTunnelServerStartFailure
	}{
		{
			name: "auth error",
			setup: func(m *mocks.MockWorkspaceClient) {
				m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).
					Return(nil, &apierr.APIError{StatusCode: http.StatusUnauthorized, ErrorCode: "UNAUTHENTICATED", Message: "unauthorized"})
			},
			reason: protos.SshTunnelServerStartFailureLookupFailed,
		},
		{
			// A not found current user is a failed lookup, even though a missing metadata
			// file is also a 404.
			name: "current user not found",
			setup: func(m *mocks.MockWorkspaceClient) {
				m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).
					Return(nil, &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "NOT_FOUND", Message: "not found"})
			},
			reason: protos.SshTunnelServerStartFailureLookupFailed,
		},
		{
			name: "metadata file missing",
			setup: func(m *mocks.MockWorkspaceClient) {
				m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).
					Return(&iam.User{UserName: "me@example.test"}, nil)
				m.GetMockWorkspaceAPI().EXPECT().Download(mock.Anything, mock.Anything).
					Return(nil, &apierr.APIError{StatusCode: http.StatusNotFound, ErrorCode: "RESOURCE_DOES_NOT_EXIST", Message: "not found"})
			},
			reason: protos.SshTunnelServerStartFailureServerNotReady,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			m := mocks.NewMockWorkspaceClient(t)
			tc.setup(m)
			lookup := func() (serverMetadata, error) {
				return getServerMetadata(ctx, m.WorkspaceClient, "cluster-123", "cluster-123", "0.1.0", "")
			}

			// Run ID 0 skips the run status checks, so the test needs no jobs API.
			_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 0, "", ClientOptions{ClusterID: "cluster-123"}, lookup)
			require.Error(t, err)
			require.ErrorIs(t, err, errServerMetadata)
			assertServerStartFailure(t, err, tc.reason)
		})
	}
}

// The connection runs out of time while the server is still not ready: the step is a server
// that never became ready. A cancellation instead is the user giving up and carries no step.
func TestWaitForSubmittedServerReportsOuterContextEnd(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ctx      func(t *testing.T) context.Context
		want     error
		reason   protos.SshTunnelServerStartFailure
		category protos.SshTunnelErrorCategory
	}{
		{
			name: "deadline",
			ctx: func(t *testing.T) context.Context {
				ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
				t.Cleanup(cancel)
				return ctx
			},
			want:     context.DeadlineExceeded,
			reason:   protos.SshTunnelServerStartFailureServerNotReady,
			category: protos.SshTunnelErrorCategoryServerStartTimeout,
		},
		{
			name: "canceled",
			ctx: func(t *testing.T) context.Context {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				return ctx
			},
			want:     context.Canceled,
			category: protos.SshTunnelErrorCategoryUserAborted,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(tc.ctx(t))
			m := mocks.NewMockWorkspaceClient(t)
			lookup := func() (serverMetadata, error) {
				t.Fatal("lookup must not run after the context ended")
				return serverMetadata{}, nil
			}

			_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 0, "", ClientOptions{ClusterID: "cluster-123"}, lookup)
			require.ErrorIs(t, err, tc.want)
			assert.Equal(t, tc.want.Error(), err.Error())
			var reason protos.SshTunnelServerStartFailure
			if startErr, ok := errors.AsType[*serverStartError](err); ok {
				reason = startErr.reason
			}
			assert.Equal(t, tc.reason, reason)

			// Run sets this category for any error from starting the server.
			outcome := connectOutcome{err: err, ctxErr: ctx.Err(), errorCategory: protos.SshTunnelErrorCategoryServerStartTimeout}
			assert.Equal(t, tc.category, outcome.category())
		})
	}
}

// A 403 from the driver proxy has its own category, so it carries no server start step.
func TestWaitForSubmittedServerForbiddenIsNotTagged(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 1}).Return(nil, nil)

	lookup := func() (serverMetadata, error) {
		return serverMetadata{}, errDriverProxyForbidden
	}
	_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 1, "", ClientOptions{ClusterID: "cluster-123"}, lookup)
	require.ErrorIs(t, err, errDriverProxyForbidden)
	_, tagged := errors.AsType[*serverStartError](err)
	assert.False(t, tagged)
}

// No server was running, so a new one was submitted. Until it overwrites metadata.json, the
// lookup can still return a healthy server another connection started with a different
// environment: the wait must skip it rather than connect to it or fail.
func TestWaitForSubmittedServerSkipsServerWithDifferentEnvironment(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	opts := ClientOptions{ConnectionName: "conn", EnvironmentVersion: 4, Accelerator: "GPU_1xA10"}

	stale := serverMetadata{Port: 1, ClusterID: "stale", EnvironmentVersion: 5, Accelerator: "GPU_1xA10", EnvironmentRecorded: true}
	submitted := serverMetadata{Port: 2, ClusterID: "submitted", EnvironmentVersion: 4, Accelerator: "GPU_1xA10", EnvironmentRecorded: true}
	results := []serverMetadata{stale, submitted}
	calls := 0
	lookup := func() (serverMetadata, error) {
		meta := results[calls]
		calls++
		return meta, nil
	}

	// Run ID 0 skips the run status checks, so the test needs no jobs API.
	meta, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 0, "", opts, lookup)
	require.NoError(t, err)
	assert.Equal(t, submitted, meta)
	assert.Equal(t, 2, calls)
}

// The server this connect submitted could not confirm the requested pool. Waiting won't change
// that, so the wait fails at once and cancels the run instead of timing out.
func TestWaitForSubmittedServerFailsFastWhenItsServerCannotConfirmThePool(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 7}).Return(nil, nil)
	opts := ClientOptions{ConnectionName: "conn", EnvironmentVersion: 4, Accelerator: "GPU_1xA10", AcceleratorPoolID: "pool-1"}

	calls := 0
	lookup := func() (serverMetadata, error) {
		calls++
		return serverMetadata{
			Port:                2,
			ClusterID:           "submitted",
			EnvironmentVersion:  4,
			Accelerator:         "GPU_1xA10",
			EnvironmentRecorded: true,
			JobRunID:            7,
		}, nil
	}

	_, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 7, "", opts, lookup)
	require.ErrorContains(t, err, `the ssh server started by run 7 could not confirm --accelerator-pool-id "pool-1", so the run was canceled`)
	startErr, ok := errors.AsType[*serverStartError](err)
	require.True(t, ok)
	assert.Equal(t, protos.SshTunnelServerStartFailureRunFailedAfterStart, startErr.reason)
	assert.Equal(t, 1, calls)
}

// A server another connection left behind can't confirm the pool either, but the one just
// submitted will replace its metadata, so the wait skips it.
func TestWaitForSubmittedServerSkipsEarlierServerWithoutThePool(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	opts := ClientOptions{ConnectionName: "conn", EnvironmentVersion: 4, Accelerator: "GPU_1xA10", AcceleratorPoolID: "pool-1"}

	earlier := serverMetadata{
		Port:                1,
		ClusterID:           "earlier",
		EnvironmentVersion:  4,
		Accelerator:         "GPU_1xA10",
		EnvironmentRecorded: true,
	}
	submitted := serverMetadata{
		Port:                    2,
		ClusterID:               "submitted",
		EnvironmentVersion:      4,
		Accelerator:             "GPU_1xA10",
		EnvironmentRecorded:     true,
		AcceleratorPoolID:       "pool-1",
		AcceleratorPoolRecorded: true,
	}
	results := []serverMetadata{earlier, submitted}
	calls := 0
	lookup := func() (serverMetadata, error) {
		meta := results[calls]
		calls++
		return meta, nil
	}

	// Run ID 0 skips the run status checks, so the test needs no jobs API.
	meta, err := waitForSubmittedServer(ctx, m.WorkspaceClient, 0, "", opts, lookup)
	require.NoError(t, err)
	assert.Equal(t, submitted, meta)
	assert.Equal(t, 2, calls)
}

// hostKeyFailureStderr is the relevant tail of ssh's stderr when strict checking aborts a
// connection because the remote host key changed.
const hostKeyFailureStderr = `@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
Host key for databricks-cpu-6e7644d0 has changed and you have requested strict checking.
Host key verification failed.`

func TestHostKeyChangedHint(t *testing.T) {
	tests := []struct {
		name           string
		stderr         string
		hostName       string
		knownHostsFile string
		wantContains   []string
		wantOmits      []string
		wantEmpty      bool
	}{
		{
			name:           "host key failure names the host and the pinned file",
			stderr:         hostKeyFailureStderr,
			hostName:       "databricks-cpu-6e7644d0",
			knownHostsFile: "/tmp/known_hosts",
			wantContains:   []string{"databricks-cpu-6e7644d0", "/tmp/known_hosts"},
		},
		{
			// The stale-entry advice this hint used to give no longer applies: the CLI
			// rewrites the entry from the workspace before every connection.
			name:           "host key failure does not blame a stale local entry",
			stderr:         hostKeyFailureStderr,
			hostName:       "databricks-cpu-6e7644d0",
			knownHostsFile: "/tmp/known_hosts",
			wantOmits:      []string{"ssh-keygen -R"},
		},
		{
			name:      "unrelated failure",
			stderr:    "kex_exchange_identification: Connection closed by remote host",
			hostName:  "databricks-cpu-6e7644d0",
			wantEmpty: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hostKeyChangedHint(tt.stderr, tt.hostName, tt.knownHostsFile)
			if tt.wantEmpty {
				assert.Empty(t, got)
				return
			}
			for _, want := range tt.wantContains {
				assert.Contains(t, got, want)
			}
			for _, unwanted := range tt.wantOmits {
				assert.NotContains(t, got, unwanted)
			}
		})
	}
}

func TestBuildRemoteShellArgs(t *testing.T) {
	const bashCmd = `command -v bash >/dev/null 2>&1 && exec bash -i || exec "${SHELL:-/bin/sh}" -i`
	const wsHome = "/Workspace/Users/me@example.com"

	// A serverless session has a connection name and no cluster ID.
	serverless := ClientOptions{ConnectionName: "my-conn"}

	t.Run("interactive cds into the workspace home, then opens bash", func(t *testing.T) {
		args := buildRemoteShellArgs(serverless, wsHome)
		assert.Equal(t, []string{`cd '` + wsHome + `' 2>/dev/null; ` + bashCmd}, args)
	})

	t.Run("interactive cds into a custom folder, quoting it", func(t *testing.T) {
		args := buildRemoteShellArgs(serverless, "/Workspace/Users/me@example.com/it's a project")
		assert.Equal(t, []string{`cd '/Workspace/Users/me@example.com/it'\''s a project' 2>/dev/null; ` + bashCmd}, args)
	})

	t.Run("interactive without a workspace home just opens bash", func(t *testing.T) {
		args := buildRemoteShellArgs(serverless, "")
		assert.Equal(t, []string{bashCmd}, args)
	})

	t.Run("non-interactive passes additional args verbatim", func(t *testing.T) {
		additional := []string{"ls", "-la"}
		args := buildRemoteShellArgs(ClientOptions{ConnectionName: "my-conn", AdditionalArgs: additional}, wsHome)
		assert.Equal(t, additional, args)
	})
}

func TestBuildSSHArgsSetsServerAliveInterval(t *testing.T) {
	args := buildSSHArgs("user", "/key", "/pins/myhost", "proxy command", "myhost", "", ClientOptions{})

	// ssh stops parsing options at the destination, so an option placed after the host would be
	// treated as part of the remote command rather than as an ssh option.
	optIdx := slices.Index(args, "ServerAliveInterval="+strconv.Itoa(sshconfig.ServerAliveIntervalSeconds))
	require.NotEqual(t, -1, optIdx, "ssh must be asked to send keepalives")
	require.Equal(t, "-o", args[optIdx-1])
	assert.Less(t, optIdx, slices.Index(args, "myhost"), "the option must precede the destination host")
}

func TestBuildSSHArgsPinsHostKey(t *testing.T) {
	args := buildSSHArgs("user", "/key", "/pins/myhost", "proxy command", "myhost", "", ClientOptions{})

	// The pinned file is the whole point of strict checking here: without it ssh would
	// fall back to ~/.ssh/known_hosts, where an entry for this name may be left over from
	// other compute (DECO-27882).
	hostIdx := slices.Index(args, "myhost")
	for _, want := range []string{"StrictHostKeyChecking=yes", "UserKnownHostsFile=/pins/myhost"} {
		optIdx := slices.Index(args, want)
		require.NotEqual(t, -1, optIdx, "%s must be passed to ssh", want)
		require.Equal(t, "-o", args[optIdx-1])
		assert.Less(t, optIdx, hostIdx, "the option must precede the destination host")
	}
}

func TestBuildSSHArgsPTYPlacement(t *testing.T) {
	indexOf := func(args []string, want string) int {
		for i, a := range args {
			if a == want {
				return i
			}
		}
		return -1
	}

	t.Run("interactive forces a PTY before the destination", func(t *testing.T) {
		args := buildSSHArgs("user", "/key", "/pins/myhost", "proxy command", "myhost", "/Workspace/Users/me@example.com", ClientOptions{})
		ptyIdx := indexOf(args, "-t")
		hostIdx := indexOf(args, "myhost")
		require.NotEqual(t, -1, ptyIdx, "-t must be present for interactive sessions")
		require.NotEqual(t, -1, hostIdx)
		assert.Less(t, ptyIdx, hostIdx, "-t must precede the destination host")
		// The remote command is the final arg, after the host.
		assert.Greater(t, len(args)-1, hostIdx)
		assert.Contains(t, args[len(args)-1], "exec bash -i")
	})

	t.Run("non-interactive does not force a PTY", func(t *testing.T) {
		args := buildSSHArgs("user", "/key", "/pins/myhost", "proxy command", "myhost", "", ClientOptions{AdditionalArgs: []string{"ls", "-la"}})
		assert.Equal(t, -1, indexOf(args, "-t"), "no PTY for non-interactive passthrough")
		hostIdx := indexOf(args, "myhost")
		require.NotEqual(t, -1, hostIdx)
		assert.Equal(t, []string{"ls", "-la"}, args[hostIdx+1:], "additional args follow the host verbatim")
	})
}

func TestBuildSshTunnelEvent(t *testing.T) {
	tests := []struct {
		name string
		opts ClientOptions
		want protos.SshTunnelEvent
	}{
		{
			name: "dedicated cluster via raw SSH client",
			opts: ClientOptions{ClusterID: "abc-123", AutoStartCluster: true},
			want: protos.SshTunnelEvent{
				ComputeType:      protos.SshTunnelComputeTypeDedicated,
				ClientMode:       protos.SshTunnelClientModeSSH,
				AutoStartCluster: true,
			},
		},
		{
			name: "serverless with accelerator",
			opts: ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_1xA10"},
			want: protos.SshTunnelEvent{
				ComputeType:        protos.SshTunnelComputeTypeServerless,
				AcceleratorType:    "GPU_1xA10",
				ClientMode:         protos.SshTunnelClientModeSSH,
				EnvironmentVersion: 4,
			},
		},
		{
			name: "serverless GPU in proxy mode",
			opts: ClientOptions{ConnectionName: "my-conn", Accelerator: "GPU_1xA10", ProxyMode: true},
			want: protos.SshTunnelEvent{
				ComputeType:        protos.SshTunnelComputeTypeServerless,
				AcceleratorType:    "GPU_1xA10",
				ClientMode:         protos.SshTunnelClientModeProxy,
				EnvironmentVersion: 4,
			},
		},
		{
			name: "proxy mode takes precedence over IDE",
			opts: ClientOptions{ConnectionName: "my-conn", ProxyMode: true, IDE: "vscode"},
			want: protos.SshTunnelEvent{
				ComputeType:        protos.SshTunnelComputeTypeServerless,
				IdeType:            "vscode",
				ClientMode:         protos.SshTunnelClientModeProxy,
				EnvironmentVersion: 5,
			},
		},
		{
			name: "IDE mode",
			opts: ClientOptions{ConnectionName: "my-conn", IDE: "cursor"},
			want: protos.SshTunnelEvent{
				ComputeType:        protos.SshTunnelComputeTypeServerless,
				IdeType:            "cursor",
				ClientMode:         protos.SshTunnelClientModeIDE,
				EnvironmentVersion: 5,
			},
		},
		{
			name: "explicit serverless environment version",
			opts: ClientOptions{ConnectionName: "my-conn", EnvironmentVersion: 6},
			want: protos.SshTunnelEvent{
				ComputeType:        protos.SshTunnelComputeTypeServerless,
				ClientMode:         protos.SshTunnelClientModeSSH,
				EnvironmentVersion: 6,
			},
		},
		{
			// The raw --base-environment value can carry PII, so only its presence is recorded.
			name: "custom base environment records presence only",
			opts: ClientOptions{ConnectionName: "my-conn", BaseEnvironment: "/Workspace/Users/me@example.com/env.yaml"},
			want: protos.SshTunnelEvent{
				ComputeType:        protos.SshTunnelComputeTypeServerless,
				ClientMode:         protos.SshTunnelClientModeSSH,
				HasBaseEnvironment: true,
			},
		},
		{
			name: "keeping detached processes records the request",
			opts: ClientOptions{ClusterID: "abc-123", KeepDetachedProcesses: true},
			want: protos.SshTunnelEvent{
				ComputeType:           protos.SshTunnelComputeTypeDedicated,
				ClientMode:            protos.SshTunnelClientModeSSH,
				KeepDetachedRequested: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSshTunnelEvent(tt.opts, connectOutcome{
				isSuccess:         true,
				isReconnect:       true,
				serverStartTimeMs: 1500,
			})
			tt.want.IsSuccess = true
			tt.want.IsReconnect = true
			tt.want.ServerStartTimeMs = 1500
			tt.want.ErrorCategory = protos.SshTunnelErrorCategoryUnspecified
			assert.Equal(t, &tt.want, got)
		})
	}
}

// An air ssh --run reconnect sets ServerVersion but no metadata, so it must not count as a first
// start: a first session's external attach sets neither.
func TestIsReconnectAttach(t *testing.T) {
	tests := []struct {
		name string
		opts ClientOptions
		want bool
	}{
		{
			name: "first air ssh session",
			opts: ClientOptions{ExternalServerCheck: func(context.Context) (string, error) { return "", nil }},
		},
		{
			name: "air ssh --run reconnect",
			opts: ClientOptions{Reconnect: true, ServerVersion: "1.31.0"},
			want: true,
		},
		{
			// The version only names the metadata folder; a first session that sets it is still a
			// first session.
			name: "first session with an explicit server version",
			opts: ClientOptions{ExternalServerCheck: func(context.Context) (string, error) { return "", nil }, ServerVersion: "1.31.0"},
		},
		{
			name: "proxy reconnect with metadata",
			opts: ClientOptions{ServerMetadata: "user,7772,cluster"},
			want: true,
		},
		{
			name: "plain connect",
			opts: ClientOptions{ClusterID: "abc-123"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isReconnectAttach(tt.opts))
			got := buildSshTunnelEvent(tt.opts, connectOutcome{isReconnect: isReconnectAttach(tt.opts)})
			assert.Equal(t, tt.want, got.IsReconnect)
		})
	}
}

func TestBuildSshTunnelEventReportsLocalSSHClient(t *testing.T) {
	outcome := connectOutcome{localClient: openssh.Client{Version: "9.6p1", Kex: []string{openssh.KexSNTRUP761X25519}}}
	got := buildSshTunnelEvent(ClientOptions{ClusterID: "abc"}, outcome)
	assert.Equal(t, &protos.SshLocalClient{
		OpensshVersion:           "9.6p1",
		KexMlkem768x25519Sha256:  protos.SshKexSupportUnsupported,
		KexSntrup761x25519Sha512: protos.SshKexSupportSupported,
	}, got.LocalSshClient)

	// A probe that observed nothing sends no local_ssh_client at all.
	got = buildSshTunnelEvent(ClientOptions{ClusterID: "abc"}, connectOutcome{})
	assert.Nil(t, got.LocalSshClient)
}

func TestConnectOutcomeCategory(t *testing.T) {
	errFailed := errors.New("failed")

	tests := []struct {
		name    string
		outcome connectOutcome
		want    protos.SshTunnelErrorCategory
	}{
		{
			name:    "success reports no category",
			outcome: connectOutcome{isSuccess: true},
			want:    protos.SshTunnelErrorCategoryUnspecified,
		},
		{
			// A non-zero exit after the tunnel is up belongs to the ssh client, not the connection.
			name:    "error after a successful connection reports no category",
			outcome: connectOutcome{isSuccess: true, err: errFailed},
			want:    protos.SshTunnelErrorCategoryUnspecified,
		},
		{
			// A session end the proxy did attribute must survive isSuccess, or a mid-session
			// drop is indistinguishable from a clean exit.
			name: "attributed session end after a successful connection keeps its category",
			outcome: connectOutcome{
				isSuccess:     true,
				errorCategory: protos.SshTunnelErrorCategoryWebsocketDropped,
				err:           errFailed,
			},
			want: protos.SshTunnelErrorCategoryWebsocketDropped,
		},
		{
			name:    "attributed failure keeps its category",
			outcome: connectOutcome{errorCategory: protos.SshTunnelErrorCategoryIDECommandNotOnPath, err: errFailed},
			want:    protos.SshTunnelErrorCategoryIDECommandNotOnPath,
		},
		{
			name:    "unattributed failure falls back to UNKNOWN",
			outcome: connectOutcome{err: errFailed},
			want:    protos.SshTunnelErrorCategoryUnknown,
		},
		{
			name:    "cancellation reports USER_ABORTED",
			outcome: connectOutcome{err: fmt.Errorf("wrapped: %w", context.Canceled)},
			want:    protos.SshTunnelErrorCategoryUserAborted,
		},
		{
			// A Ctrl-C at the node picker ends only the prompt, so ctx is still live.
			name:    "Ctrl-C at a prompt reports USER_ABORTED",
			outcome: connectOutcome{err: fmt.Errorf("wrapped: %w", cmdio.ErrCtrlC)},
			want:    protos.SshTunnelErrorCategoryUserAborted,
		},
		{
			// Ctrl-C surfaces as a cancellation from whichever step observed it first, so the
			// interruption must win over the category that step recorded.
			name: "cancellation wins over the category set at the failure site",
			outcome: connectOutcome{
				errorCategory: protos.SshTunnelErrorCategoryServerStartTimeout,
				err:           fmt.Errorf("wrapped: %w", context.Canceled),
			},
			want: protos.SshTunnelErrorCategoryUserAborted,
		},
		{
			// A step that shells out reports a killed child as *exec.ExitError, which does not
			// wrap context.Canceled, so the canceled context is the only evidence left. Without
			// this branch a Ctrl-C during the extension install counts as a rejected install and
			// pollutes the bucket that is supposed to mean "the marketplace or a policy blocked
			// it" -- one of only two reachable under --auto-approve.
			name: "interruption wins over the category set at the failure site",
			outcome: connectOutcome{
				ctxErr:        context.Canceled,
				errorCategory: protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed,
				err:           errors.New("signal: killed"),
			},
			want: protos.SshTunnelErrorCategoryUserAborted,
		},
		{
			// Only a cancellation is the user giving up. No ancestor of the connect context
			// carries a deadline today, so this is unreachable; matching the cause rather than
			// testing ctxErr for non-nil keeps it that way if one is ever added.
			name: "an expired deadline is not a user abort",
			outcome: connectOutcome{
				ctxErr:        context.DeadlineExceeded,
				errorCategory: protos.SshTunnelErrorCategoryServerStartTimeout,
				err:           errFailed,
			},
			want: protos.SshTunnelErrorCategoryServerStartTimeout,
		},
		{
			// Interrupting an established tunnel is not a connection failure.
			name:    "interruption after a successful connection reports no category",
			outcome: connectOutcome{isSuccess: true, ctxErr: context.Canceled, err: errFailed},
			want:    protos.SshTunnelErrorCategoryUnspecified,
		},
		{
			// ...but a session end the proxy did attribute outranks the interruption, or a drop
			// that happened to coincide with the user giving up would be lost.
			name: "an attributed session end wins over an interruption",
			outcome: connectOutcome{
				isSuccess:     true,
				ctxErr:        context.Canceled,
				errorCategory: protos.SshTunnelErrorCategoryWebsocketDropped,
				err:           errFailed,
			},
			want: protos.SshTunnelErrorCategoryWebsocketDropped,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.outcome.category())
		})
	}
}

// The four Remote SSH extension outcomes were reported as one category until they were split,
// which left the largest IDE-mode failure bucket unattributable. Pin the mapping, including the
// wrapping, since CheckIDESSHExtension returns its sentinels wrapped in a message.
func TestSshExtensionErrorCategory(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want protos.SshTunnelErrorCategory
	}{
		{
			name: "list failure",
			err:  fmt.Errorf("%w in VS Code: %w", vscode.ErrSSHExtensionListFailed, errors.New("exit 4")),
			want: protos.SshTunnelErrorCategoryIDESSHExtensionListFailed,
		},
		{
			name: "install failure",
			err:  fmt.Errorf("%w: %w", vscode.ErrSSHExtensionInstallFailed, errors.New("exit 3")),
			want: protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed,
		},
		{
			name: "install failure with a classified reason",
			err: &vscode.InstallError{
				IDEName: "VS Code",
				Reason:  protos.SshTunnelExtensionInstallFailureNetwork,
				Err:     errors.New("exit status 1"),
			},
			want: protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed,
		},
		{
			name: "user declined the install",
			err:  fmt.Errorf("%w: install it with ...", vscode.ErrSSHExtensionInstallDeclined),
			want: protos.SshTunnelErrorCategoryIDESSHExtensionInstallDeclined,
		},
		{
			name: "no way to ask for consent",
			err:  fmt.Errorf("%w: install it with ...", vscode.ErrSSHExtensionInstallUnavailable),
			want: protos.SshTunnelErrorCategoryIDESSHExtensionInstallUnavailable,
		},
		{
			// Only reachable if a new failure path forgets its sentinel.
			name: "unsentinelled failure falls back to UNKNOWN",
			err:  errors.New("something else"),
			want: protos.SshTunnelErrorCategoryUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sshExtensionErrorCategory(tt.err))
		})
	}
}

func TestIDECommandErrorCategory(t *testing.T) {
	assert.Equal(t, protos.SshTunnelErrorCategoryIDECommandOverrideInvalid,
		ideCommandErrorCategory(fmt.Errorf("wrapped: %w", vscode.ErrIDECommandOverrideInvalid)))
	assert.Equal(t, protos.SshTunnelErrorCategoryIDECommandNotOnPath,
		ideCommandErrorCategory(errors.New("command not found on PATH")))
}

func TestProxySessionEndCategory(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want protos.SshTunnelErrorCategory
	}{
		{
			name: "clean finish is not attributed",
			err:  nil,
			want: "",
		},
		{
			name: "dropped websocket",
			err:  fmt.Errorf("wrapped: %w", proxy.ErrWebsocketDropped),
			want: protos.SshTunnelErrorCategoryWebsocketDropped,
		},
		{
			name: "handover failure",
			err:  fmt.Errorf("wrapped: %w", proxy.ErrHandoverFailed),
			want: protos.SshTunnelErrorCategoryHandoverFailed,
		},
		{
			name: "connect failure",
			err:  fmt.Errorf("wrapped: %w", proxy.ErrConnectFailed),
			want: protos.SshTunnelErrorCategoryWebsocketConnectFailed,
		},
		{
			// A drop landing during a handover surfaces from either the receiving loop or the
			// handover goroutine, so it must be counted as a drop either way.
			name: "a drop during a handover counts as a drop",
			err:  errors.Join(proxy.ErrHandoverFailed, proxy.ErrWebsocketDropped),
			want: protos.SshTunnelErrorCategoryWebsocketDropped,
		},
		{
			name: "an unrecognized error is left unattributed",
			err:  errors.New("something else"),
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, proxySessionEndCategory(tt.err))
		})
	}
}

func TestBuildSshTunnelEventReportsErrorCategory(t *testing.T) {
	got := buildSshTunnelEvent(ClientOptions{ConnectionName: "my-conn", IDE: "vscode"}, connectOutcome{
		errorCategory: protos.SshTunnelErrorCategoryIDECommandNotOnPath,
		err:           errors.New("failed"),
	})

	assert.False(t, got.IsSuccess)
	assert.Equal(t, protos.SshTunnelErrorCategoryIDECommandNotOnPath, got.ErrorCategory)
}

// The install-failure reason is reported only on an IDE_SSH_EXTENSION_INSTALL_FAILED event. An
// install the user interrupted reports USER_ABORTED, and the reason classified from the killed
// child would be noise there.
func TestBuildSshTunnelEventReportsExtensionInstallFailure(t *testing.T) {
	tests := []struct {
		name         string
		outcome      connectOutcome
		wantCategory protos.SshTunnelErrorCategory
		wantReason   protos.SshTunnelExtensionInstallFailure
	}{
		{
			name: "install failed",
			outcome: connectOutcome{
				errorCategory:              protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed,
				sshExtensionInstallFailure: protos.SshTunnelExtensionInstallFailureNetwork,
				err:                        errors.New("failed"),
			},
			wantCategory: protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed,
			wantReason:   protos.SshTunnelExtensionInstallFailureNetwork,
		},
		{
			name: "install interrupted by the user",
			outcome: connectOutcome{
				errorCategory:              protos.SshTunnelErrorCategoryIDESSHExtensionInstallFailed,
				sshExtensionInstallFailure: protos.SshTunnelExtensionInstallFailureOther,
				err:                        errors.New("failed"),
				ctxErr:                     context.Canceled,
			},
			wantCategory: protos.SshTunnelErrorCategoryUserAborted,
			wantReason:   "",
		},
		{
			name: "another failure",
			outcome: connectOutcome{
				errorCategory: protos.SshTunnelErrorCategoryIDECommandNotOnPath,
				err:           errors.New("failed"),
			},
			wantCategory: protos.SshTunnelErrorCategoryIDECommandNotOnPath,
			wantReason:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSshTunnelEvent(ClientOptions{ConnectionName: "my-conn", IDE: "vscode"}, tt.outcome)
			assert.Equal(t, tt.wantCategory, got.ErrorCategory)
			assert.Equal(t, tt.wantReason, got.SshExtensionInstallFailure)
		})
	}
}

// The server start step is reported only on a SERVER_START_TIMEOUT event. A start the user
// interrupted reports USER_ABORTED, where the step that observed the interruption explains nothing.
func TestBuildSshTunnelEventReportsServerStartFailure(t *testing.T) {
	tests := []struct {
		name         string
		outcome      connectOutcome
		wantCategory protos.SshTunnelErrorCategory
		wantReason   protos.SshTunnelServerStartFailure
	}{
		{
			name: "server start failed",
			outcome: connectOutcome{
				errorCategory:      protos.SshTunnelErrorCategoryServerStartTimeout,
				serverStartFailure: protos.SshTunnelServerStartFailureTaskStartTimeout,
				err:                errors.New("failed"),
			},
			wantCategory: protos.SshTunnelErrorCategoryServerStartTimeout,
			wantReason:   protos.SshTunnelServerStartFailureTaskStartTimeout,
		},
		{
			name: "server start interrupted by the user",
			outcome: connectOutcome{
				errorCategory:      protos.SshTunnelErrorCategoryServerStartTimeout,
				serverStartFailure: protos.SshTunnelServerStartFailureTaskStartTimeout,
				err:                errors.New("failed"),
				ctxErr:             context.Canceled,
			},
			wantCategory: protos.SshTunnelErrorCategoryUserAborted,
			wantReason:   "",
		},
		{
			name: "another failure",
			outcome: connectOutcome{
				errorCategory:      protos.SshTunnelErrorCategoryDriverProxyForbidden,
				serverStartFailure: protos.SshTunnelServerStartFailureLookupFailed,
				err:                errors.New("failed"),
			},
			wantCategory: protos.SshTunnelErrorCategoryDriverProxyForbidden,
			wantReason:   "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSshTunnelEvent(ClientOptions{ConnectionName: "my-conn"}, tt.outcome)
			assert.Equal(t, tt.wantCategory, got.ErrorCategory)
			assert.Equal(t, tt.wantReason, got.ServerStartFailure)
		})
	}
}

// The binary upload step and error class are reported only on a BINARY_UPLOAD_FAILED event. An
// upload the user interrupted reports USER_ABORTED, and the step it stopped at explains nothing.
func TestBuildSshTunnelEventReportsBinaryUploadFailure(t *testing.T) {
	tests := []struct {
		name         string
		outcome      connectOutcome
		wantCategory protos.SshTunnelErrorCategory
		wantStep     protos.SshTunnelBinaryUploadStep
		wantError    protos.SshTunnelBinaryUploadError
	}{
		{
			name: "upload failed",
			outcome: connectOutcome{
				errorCategory:     protos.SshTunnelErrorCategoryBinaryUploadFailed,
				binaryUploadStep:  protos.SshTunnelBinaryUploadStepUpload,
				binaryUploadError: protos.SshTunnelBinaryUploadErrorPermissionDenied,
				err:               errors.New("failed"),
			},
			wantCategory: protos.SshTunnelErrorCategoryBinaryUploadFailed,
			wantStep:     protos.SshTunnelBinaryUploadStepUpload,
			wantError:    protos.SshTunnelBinaryUploadErrorPermissionDenied,
		},
		{
			name: "upload interrupted by the user",
			outcome: connectOutcome{
				errorCategory:     protos.SshTunnelErrorCategoryBinaryUploadFailed,
				binaryUploadStep:  protos.SshTunnelBinaryUploadStepDownload,
				binaryUploadError: protos.SshTunnelBinaryUploadErrorOther,
				err:               errors.New("failed"),
				ctxErr:            context.Canceled,
			},
			wantCategory: protos.SshTunnelErrorCategoryUserAborted,
		},
		{
			name: "another failure",
			outcome: connectOutcome{
				errorCategory: protos.SshTunnelErrorCategoryServerStartTimeout,
				err:           errors.New("failed"),
			},
			wantCategory: protos.SshTunnelErrorCategoryServerStartTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildSshTunnelEvent(ClientOptions{ConnectionName: "my-conn"}, tt.outcome)
			assert.Equal(t, tt.wantCategory, got.ErrorCategory)
			assert.Equal(t, tt.wantStep, got.BinaryUploadStep)
			assert.Equal(t, tt.wantError, got.BinaryUploadError)
		})
	}
}

// A failed first attempt is the case the telemetry exists to measure, so assert
// the outcome fields reach the payload as an explicit false rather than being
// dropped as zero values.
func TestBuildSshTunnelEventReportsFailure(t *testing.T) {
	got := buildSshTunnelEvent(ClientOptions{ClusterID: "abc-123"}, connectOutcome{})

	assert.False(t, got.IsSuccess)

	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"is_success":false`)
}

func TestMetadataResponseError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		forbidden  bool
		message    string
	}{
		{
			name:       "feature disabled",
			statusCode: 403,
			body:       `"FEATURE_DISABLED: An administrator has disabled port forwarding to serverless compute for this workspace"`,
			forbidden:  true,
			message:    "the workspace refused the SSH tunnel connection: FEATURE_DISABLED: An administrator has disabled port forwarding to serverless compute for this workspace",
		},
		{
			name:       "forbidden with a body that is not a JSON string",
			statusCode: 403,
			body:       "Forbidden\n",
			forbidden:  true,
			message:    "the workspace refused the SSH tunnel connection: Forbidden",
		},
		{
			name:       "forbidden with an empty body",
			statusCode: 403,
			body:       "",
			forbidden:  true,
			message:    "the workspace refused the SSH tunnel connection: status code 403",
		},
		{
			// A stale metadata.json points at a terminated cluster; the caller must start a new server.
			name:       "terminated cluster is retried",
			statusCode: 400,
			body:       `"INVALID_STATE: Cluster 1014-135824-abcdefgh-v2n is in Terminated state but Spark driver is not healthy"`,
			forbidden:  false,
			message:    "server metadata error\nserver is not ok, status code 400",
		},
		{
			name:       "server still starting is retried",
			statusCode: 502,
			body:       "",
			forbidden:  false,
			message:    "server metadata error\nserver is not ok, status code 502",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := metadataResponseError(tc.statusCode, []byte(tc.body))
			assert.Equal(t, tc.forbidden, errors.Is(err, errDriverProxyForbidden))
			assert.Equal(t, !tc.forbidden, errors.Is(err, errServerMetadata))
			assert.EqualError(t, err, tc.message)
		})
	}
}

func TestCheckPortForwardingToServerless(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{
			name:    "disabled",
			status:  http.StatusOK,
			body:    `{"effective_boolean_val": {"value": false}}`,
			wantErr: errPortForwardingDisabled,
		},
		{
			name:   "enabled",
			status: http.StatusOK,
			body:   `{"effective_boolean_val": {"value": true}}`,
		},
		{
			name:   "no effective value",
			status: http.StatusOK,
			body:   `{}`,
		},
		{
			// Production does not serve the setting through the public API yet.
			name:   "read fails",
			status: http.StatusBadRequest,
			body:   `{"error_code": "INVALID_PARAMETER_VALUE", "message": "Setting port_fwd_serverless_enabled is not enabled for public API"}`,
		},
		{
			// A retriable status is not retried, so a throttled service cannot hold up the connection.
			name:   "throttled",
			status: http.StatusTooManyRequests,
			body:   `{"error_code": "TOO_MANY_REQUESTS", "message": "slow down"}`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/2.1/settings/"+portFwdServerlessSetting {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				reads.Add(1)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			ctx := cmdio.MockDiscard(t.Context())
			assert.Equal(t, tc.wantErr, checkPortForwardingToServerless(ctx, newProbeClient(t, srv.URL)))
			assert.Equal(t, int32(1), reads.Load())
		})
	}
}

// fakeIDECommand writes an IDE command that records its arguments, space-separated, to argsFile.
func fakeIDECommand(t *testing.T) (command, argsFile string) {
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	var script string
	if runtime.GOOS == "windows" {
		command = filepath.Join(dir, "code.cmd")
		script = fmt.Sprintf("@echo off\r\necho %%*> \"%s\"\r\n", argsFile)
	} else {
		command = filepath.Join(dir, "code")
		script = fmt.Sprintf("#!/bin/sh\necho \"$@\" > '%s'\n", argsFile)
	}
	require.NoError(t, os.WriteFile(command, []byte(script), 0o755))
	return command, argsFile
}

// runIDE must open opts.Folder in the IDE, and fall back to the workspace home folder only
// without it. The fake IDE records the arguments of the real child process.
func TestRunIDEOpensFolder(t *testing.T) {
	tests := []struct {
		name     string
		folder   string
		mockMe   bool
		wantArgs string
	}{
		{
			name:     "folder from options",
			folder:   "/Workspace/Users/me@example.com/proj",
			wantArgs: "--remote ssh-remote+my-conn /Workspace/Users/me@example.com/proj",
		},
		{
			name:     "workspace home by default",
			mockMe:   true,
			wantArgs: "--remote ssh-remote+my-conn /Workspace/Users/me@example.com/",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			command, argsFile := fakeIDECommand(t)
			ctx := cmdio.MockDiscard(t.Context())
			ctx = env.WithUserHomeDir(ctx, t.TempDir())
			ctx = env.Set(ctx, vscode.IDECommandEnv, command)

			// Without an expectation, a call to Me fails the test: --folder needs no user lookup.
			m := mocks.NewMockWorkspaceClient(t)
			if tt.mockMe {
				m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.com"}, nil)
			}

			opts := ClientOptions{ConnectionName: "my-conn", IDE: vscode.VSCodeOption, Folder: tt.folder}
			err := runIDE(ctx, m.WorkspaceClient, "spark-user", filepath.Join(t.TempDir(), "key"), filepath.Join(t.TempDir(), "known_hosts"), 2222, "cluster-123", opts)
			require.NoError(t, err)

			got, err := os.ReadFile(argsFile)
			require.NoError(t, err)
			assert.Equal(t, tt.wantArgs, strings.TrimSpace(string(got)))
		})
	}
}

// spawnSSHClient must start the interactive shell in opts.Folder, and fall back to the
// workspace home folder only without it. The --folder value stays out of the ProxyCommand.
func TestSpawnSSHClientStartsShellInFolder(t *testing.T) {
	const bashCmd = `command -v bash >/dev/null 2>&1 && exec bash -i || exec "${SHELL:-/bin/sh}" -i`
	tests := []struct {
		name          string
		folder        string
		mockMe        bool
		wantRemoteCmd string
	}{
		{
			name:          "folder from options",
			folder:        "/Workspace/Users/me@example.com/it's a project",
			wantRemoteCmd: `cd '/Workspace/Users/me@example.com/it'\''s a project' 2>/dev/null; ` + bashCmd,
		},
		{
			name:          "workspace home by default",
			mockMe:        true,
			wantRemoteCmd: `cd '/Workspace/Users/me@example.com' 2>/dev/null; ` + bashCmd,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			orig := runSSHClient
			t.Cleanup(func() { runSSHClient = orig })
			runSSHClient = func(cmd *exec.Cmd) error {
				gotArgs = cmd.Args
				return runInPlaceOfSSH(t, cmd)
			}

			ctx := cmdio.MockDiscard(t.Context())
			// Without an expectation, a call to Me fails the test: --folder needs no user lookup.
			m := mocks.NewMockWorkspaceClient(t)
			if tt.mockMe {
				m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.com"}, nil)
			}

			opts := ClientOptions{ConnectionName: "my-conn", Folder: tt.folder}
			ran, err := spawnSSHClient(ctx, m.WorkspaceClient, "spark-user", "key", "known_hosts", 2222, "cluster-123", opts)
			require.NoError(t, err)
			assert.True(t, ran)

			require.GreaterOrEqual(t, len(gotArgs), 3)
			assert.Equal(t, "ssh", gotArgs[0])
			assert.Equal(t, []string{"-t", "my-conn", tt.wantRemoteCmd}, gotArgs[len(gotArgs)-3:])
			for _, arg := range gotArgs {
				assert.NotContains(t, arg, "--folder")
			}
		})
	}
}

// ssh for a node other than 0 opens that node's host alias, and checks the host key under the
// session, where it is pinned.
func TestSpawnSSHClientForANodeChecksTheSessionHostKey(t *testing.T) {
	var gotArgs []string
	orig := runSSHClient
	t.Cleanup(func() { runSSHClient = orig })
	runSSHClient = func(cmd *exec.Cmd) error {
		gotArgs = cmd.Args
		return runInPlaceOfSSH(t, cmd)
	}

	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	opts := ClientOptions{ConnectionName: "my-conn", Folder: "/Workspace/Users/me@example.com", Node: 1}
	ran, err := spawnSSHClient(ctx, m.WorkspaceClient, "spark-user", "key", "known_hosts", 2222, "cluster-123", opts)
	require.NoError(t, err)
	assert.True(t, ran)

	assert.Contains(t, gotArgs, "HostKeyAlias=my-conn")
	require.GreaterOrEqual(t, len(gotArgs), 3)
	assert.Equal(t, []string{"-t", "my-conn-node-1"}, gotArgs[len(gotArgs)-3:len(gotArgs)-1])
	var proxyCommand string
	for _, arg := range gotArgs {
		if after, ok := strings.CutPrefix(arg, "ProxyCommand="); ok {
			proxyCommand = after
		}
	}
	assert.Contains(t, proxyCommand, "--node=1")
}

func TestNodeInRange(t *testing.T) {
	for _, tc := range []struct {
		name      string
		node      int
		nodeCount int
		wantErr   string
	}{
		{name: "unknown count", node: 5, nodeCount: 0},
		{name: "node 0 of one", node: 0, nodeCount: 1},
		{name: "last node", node: 3, nodeCount: 4},
		{name: "single-node session", node: 1, nodeCount: 1, wantErr: "node 1 is not in this session, which has only node 0"},
		{name: "past the last node", node: 4, nodeCount: 4, wantErr: "node 4 is not in this session, which has nodes 0 to 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := nodeInRange(tc.node, tc.nodeCount)
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tc.wantErr)
			}
		})
	}
}

// A closed terminal hangs up both the CLI and ssh. When ssh then exits cleanly after the signal
// canceled ctx, Wait reports ctx's error rather than an exit status, and the session still ran.
// runInPlaceOfSSH runs a real process that exits 0 in place of ssh, so cmd gets a ProcessState.
func runInPlaceOfSSH(t *testing.T, cmd *exec.Cmd) error {
	cmd.Path = os.Args[0]
	cmd.Args = []string{os.Args[0], "-test.run=^$"}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	require.NoError(t, cmd.Run())
	return nil
}

// ssh that never started, for example not on PATH, ran no session.
func TestSpawnSSHClientDidNotRunWhenSSHNeverStarted(t *testing.T) {
	orig := runSSHClient
	t.Cleanup(func() { runSSHClient = orig })
	runSSHClient = func(*exec.Cmd) error { return &exec.Error{Name: "ssh", Err: exec.ErrNotFound} }
	m := mocks.NewMockWorkspaceClient(t)

	ran, err := spawnSSHClient(cmdio.MockDiscard(t.Context()), m.WorkspaceClient, "spark-user", "key", "known_hosts", 2222, "cluster-123", ClientOptions{ConnectionName: "my-conn", AdditionalArgs: []string{"true"}})

	require.ErrorIs(t, err, exec.ErrNotFound)
	assert.False(t, ran)
}

func TestSpawnSSHClientRanWhenWaitReportsTheCanceledContext(t *testing.T) {
	orig := runSSHClient
	t.Cleanup(func() { runSSHClient = orig })
	runSSHClient = func(cmd *exec.Cmd) error {
		require.NoError(t, runInPlaceOfSSH(t, cmd))
		return context.Canceled
	}
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)

	ran, err := spawnSSHClient(ctx, m.WorkspaceClient, "spark-user", "key", "known_hosts", 2222, "cluster-123", ClientOptions{ConnectionName: "my-conn", AdditionalArgs: []string{"true"}})

	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, ran)
}

// For a server a caller started, ssh counts as a session only once its ProxyCommand opened the
// tunnel: a ProxyCommand that never connected exits 255 like a session that dropped.
func TestSpawnSSHClientExternalServerCountsASessionOnlyOnceTheTunnelOpened(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opened bool
	}{
		{
			name:   "tunnel opened",
			opened: true,
		},
		{
			name:   "tunnel never opened",
			opened: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := runSSHClient
			t.Cleanup(func() { runSSHClient = orig })
			runSSHClient = func(cmd *exec.Cmd) error {
				var marker string
				for _, kv := range cmd.Env {
					if v, ok := strings.CutPrefix(kv, tunnelOpenedFileEnvVar+"="); ok {
						marker = v
					}
				}
				require.NotEmpty(t, marker, "ssh's environment names the tunnel-opened file for its ProxyCommand")
				if tc.opened {
					require.NoError(t, os.WriteFile(marker, nil, 0o600))
				}
				// An exit error, as ssh reports a connection-level failure.
				return &exec.ExitError{}
			}
			ctx := cmdio.MockDiscard(t.Context())
			m := mocks.NewMockWorkspaceClient(t)
			opts := ClientOptions{ConnectionName: "air-ssh-1", AdditionalArgs: []string{"true"}, ExternalServerCheck: func(context.Context) (string, error) { return "", nil }}

			ran, err := spawnSSHClient(ctx, m.WorkspaceClient, "root", "key", "known_hosts", 2222, "air-ssh-1", opts)

			require.Error(t, err)
			assert.Equal(t, tc.opened, ran)
		})
	}
}

func TestTunnelOpenedWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opened")
	var out bytes.Buffer
	w := &tunnelOpenedWriter{w: &out, path: path}

	// Nothing from the server yet: a websocket that opened onto no sshd sends nothing.
	_, err := w.Write(nil)
	require.NoError(t, err)
	assert.NoFileExists(t, path)

	n, err := w.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
	require.NoError(t, err)
	assert.Equal(t, 21, n)
	assert.FileExists(t, path)
	assert.Equal(t, "SSH-2.0-OpenSSH_9.6\r\n", out.String())
}

// A session whose start can't be recorded doesn't run, so no live session is ever counted as
// never connected.
func TestTunnelOpenedWriterPassesNothingWhenItCantRecord(t *testing.T) {
	var out bytes.Buffer
	w := &tunnelOpenedWriter{w: &out, path: filepath.Join(t.TempDir(), "missing-dir", "opened")}

	_, err := w.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n"))

	require.ErrorContains(t, err, "failed to record that the tunnel opened")
	assert.Empty(t, out.String())
}

// A reconnect looks up the server's metadata under the version its server runs, which can differ
// from this CLI's when the session was started by another CLI version.
func TestServerVersion(t *testing.T) {
	assert.Equal(t, "0.290.0", serverVersion(ClientOptions{ServerVersion: "0.290.0"}))
	assert.Equal(t, build.GetInfo().Version, serverVersion(ClientOptions{}))
}

func TestCancelOnSignalHidesOnlySSHHangupOfTheProxy(t *testing.T) {
	const message = "Received termination signal, cleaning up...\n"
	for _, tc := range []struct {
		name      string
		proxyMode bool
		sig       os.Signal
		want      string
	}{
		{
			// ssh hangs up on its ProxyCommand at every exit, a plain `exit` included.
			name:      "proxy hangup",
			proxyMode: true,
			sig:       syscall.SIGHUP,
		},
		{
			name:      "proxy interrupt",
			proxyMode: true,
			sig:       os.Interrupt,
			want:      message,
		},
		{
			name: "interactive hangup",
			sig:  syscall.SIGHUP,
			want: message,
		},
		{
			name: "interactive interrupt",
			sig:  os.Interrupt,
			want: message,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			ctx, cancel := context.WithCancel(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &out, &out, cmdio.TestOptions{})))
			defer cancel()
			sigCh := make(chan os.Signal, 1)
			sigCh <- tc.sig

			cancelOnSignal(ctx, sigCh, tc.proxyMode, cancel)

			assert.ErrorIs(t, ctx.Err(), context.Canceled)
			assert.Equal(t, tc.want, out.String())
		})
	}
}

// A node other than 0 connects under its own host alias but checks the session's pinned key.
func TestBuildSSHArgsChecksTheSessionKeyForANode(t *testing.T) {
	opts := ClientOptions{ConnectionName: "air-ssh-0123", Node: 1}
	args := buildSSHArgs("user", "/key", "/pins/air-ssh-0123", "proxy command", opts.hostAlias(), "", opts)
	assert.Contains(t, args, "HostKeyAlias=air-ssh-0123")
	assert.Contains(t, args, "air-ssh-0123-node-1")
}

// pickNode puts the picked node in opts, so the host alias and the ProxyCommand follow it, and
// checks the IDE settings again only for a node other than the one already checked.
func TestPickNode(t *testing.T) {
	for _, tc := range []struct {
		name          string
		pick          int
		wantAlias     string
		wantProxyNode bool
		wantSettings  bool
	}{
		{
			// The session's own host was checked before submit: no second check.
			name:      "node 0",
			pick:      0,
			wantAlias: "air-ssh-abc",
		},
		{
			name:          "another node",
			pick:          2,
			wantAlias:     "air-ssh-abc-node-2",
			wantProxyNode: true,
			wantSettings:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /driver-proxy-api/o/123/cluster/7772/capabilities", func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"resume_version":2,"node_count":3}`))
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token", WorkspaceID: "123", AuthType: "pat"})
			require.NoError(t, err)

			home := t.TempDir()
			ctx := env.Set(cmdio.MockDiscard(t.Context()), env.HomeEnvVar(), home)
			ctx = env.Set(ctx, "APPDATA", "")
			opts := ClientOptions{
				IDE:            vscode.VSCodeOption,
				ConnectionName: "air-ssh-abc",
				AutoApprove:    true,
				ChooseNode:     func(context.Context, int) (int, error) { return tc.pick, nil },
			}

			_, err = pickNode(ctx, client, "cluster", 7772, &opts)
			require.NoError(t, err)

			assert.Equal(t, tc.pick, opts.Node)
			assert.Equal(t, tc.wantAlias, opts.hostAlias())
			proxyCommand, err := opts.ToProxyCommand()
			require.NoError(t, err)
			if tc.wantProxyNode {
				assert.Contains(t, proxyCommand, "--node="+strconv.Itoa(tc.pick))
			} else {
				assert.NotContains(t, proxyCommand, "--node=")
			}
			var settings strings.Builder
			require.NoError(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
				if err == nil && d.Name() == "settings.json" {
					var data []byte
					data, err = os.ReadFile(path)
					settings.Write(data)
				}
				return err
			}))
			if tc.wantSettings {
				assert.Contains(t, settings.String(), `"air-ssh-abc-node-2"`)
			} else {
				assert.Empty(t, settings.String(), "no second settings check for the host already checked")
			}
		})
	}
}

// A connection that reuses a running server started with other settings says so, instead of
// ignoring the flags it set. Jobs.Submit has no mock expectation, so a submit fails the test.
func TestEnsureSSHServerIsRunningWarnsOnSettingsMismatch(t *testing.T) {
	// The server's /metadata endpoint, reached through the driver proxy.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("spark-user"))
	}))
	defer srv.Close()
	m := newProxyModeTestClient(t, srv)

	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.test"}, nil).Once()
	m.GetMockWorkspaceAPI().EXPECT().Download(mock.Anything, mock.Anything).
		Return(io.NopCloser(strings.NewReader(`{"port":7772,"max_clients":3,"shutdown_delay":300000000000,"lifecycle_recorded":true}`)), nil).Once()

	opts := ClientOptions{
		ClusterID:        "cluster-123",
		MaxClients:       5,
		MaxClientsSet:    true,
		ShutdownDelay:    5 * time.Minute,
		ShutdownDelaySet: true,
		StartupDeadline:  time.Now().Add(time.Minute),
	}
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	_, port, _, err := ensureSSHServerIsRunning(ctx, m.WorkspaceClient, "1.0.0", "scope", opts)
	require.NoError(t, err)
	assert.Equal(t, 7772, port)
	assert.Contains(t, stderr.String(), "--max-clients: running 3, requested 5")
	assert.NotContains(t, stderr.String(), "--shutdown-delay:")
}

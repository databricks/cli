package workspaceurls

import (
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/apierr"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestResolverPostgresInvalidNames(t *testing.T) {
	tests := []struct {
		resourceType string
		name         string
	}{
		{
			resourceType: "postgres_projects",
		},
		{
			resourceType: "postgres_projects",
			name:         "project-name",
		},
		{
			resourceType: "postgres_projects",
			name:         "projects/../branches/branch",
		},
		{
			resourceType: "postgres_branches",
			name:         "projects/project/branches/",
		},
		{
			resourceType: "postgres_endpoints",
			name:         "projects/project/branches/branch",
		},
		{
			resourceType: "postgres_roles",
			name:         "projects/project/branches/branch/endpoints/endpoint",
		},
		{
			resourceType: "postgres_databases",
			name:         "projects//branches/branch/databases/database",
		},
		{
			resourceType: "postgres_snapshot_schedules",
			name:         "projects/project/branches/branch/snapshot-schedule/schedule",
		},
		{
			resourceType: "postgres_snapshots",
			name:         "projects/project/branches/branch/snapshots/snapshot",
		},
	}
	for _, test := range tests {
		t.Run(test.resourceType+"/"+test.name, func(t *testing.T) {
			result, err := NewResolver(nil).BuildResourceURL(t.Context(), "https://workspace.test", test.resourceType, test.name, "")
			assert.Empty(t, result)
			assert.ErrorContains(t, err, "invalid Postgres resource name")
			assert.ErrorContains(t, err, "expected projects/")
		})
	}
}

func TestResolverPostgresCachesFailures(t *testing.T) {
	tests := []struct {
		name       string
		projectUID string
		projectErr error
		branchUID  string
		branchErr  error
		wantError  string
	}{
		{
			name:       "project permission denied",
			projectErr: apierr.ErrPermissionDenied,
			wantError:  "resolve project UID",
		},
		{
			name:      "project UID missing",
			wantError: "project \"projects/project\" has no UID",
		},
		{
			name:       "branch missing",
			projectUID: "project-uid",
			branchErr:  apierr.ErrResourceDoesNotExist,
			wantError:  "resolve branch UID",
		},
		{
			name:       "branch permission denied",
			projectUID: "project-uid",
			branchErr:  apierr.ErrPermissionDenied,
			wantError:  "resolve branch UID",
		},
		{
			name:       "branch UID missing",
			projectUID: "project-uid",
			wantError:  "branch \"projects/project/branches/branch\" has no UID",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := mocks.NewMockWorkspaceClient(t)
			api := client.GetMockPostgresAPI()
			api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project"}).Return(&postgres.Project{Uid: test.projectUID}, test.projectErr).Once()
			if test.projectUID != "" && test.projectErr == nil {
				api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/project/branches/branch"}).Return(&postgres.Branch{Uid: test.branchUID}, test.branchErr).Once()
			}
			resolver := NewResolver(client.WorkspaceClient.Postgres)
			for range 2 {
				result, err := resolver.BuildResourceURL(t.Context(), "https://workspace.test", "postgres_endpoints", "projects/project/branches/branch/endpoints/endpoint", "")
				assert.Empty(t, result)
				assert.ErrorContains(t, err, test.wantError)
				if test.projectErr != nil {
					assert.ErrorIs(t, err, test.projectErr)
				}
				if test.branchErr != nil {
					assert.ErrorIs(t, err, test.branchErr)
				}
			}
		})
	}
}

func TestResolverSnapshotSourceErrors(t *testing.T) {
	tests := []struct {
		name        string
		status      *postgres.SnapshotStatus
		snapshotErr error
		branchErr   error
		wantError   string
	}{
		{
			name:        "snapshot missing",
			snapshotErr: apierr.ErrResourceDoesNotExist,
			wantError:   "get snapshot",
		},
		{
			name:      "status missing",
			wantError: "has no source branch",
		},
		{
			name:      "source branch missing",
			status:    &postgres.SnapshotStatus{},
			wantError: "has no source branch",
		},
		{
			name:      "invalid source name",
			status:    &postgres.SnapshotStatus{SourceBranch: "branch-uid"},
			wantError: "invalid Postgres resource name",
		},
		{
			name:      "different project",
			status:    &postgres.SnapshotStatus{SourceBranch: "projects/other/branches/branch"},
			wantError: "belongs to a different project",
		},
		{
			name:      "source branch permission denied",
			status:    &postgres.SnapshotStatus{SourceBranch: "projects/project/branches/branch"},
			branchErr: apierr.ErrPermissionDenied,
			wantError: "resolve branch UID",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := mocks.NewMockWorkspaceClient(t)
			api := client.GetMockPostgresAPI()
			api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project"}).Return(&postgres.Project{Uid: "project-uid"}, nil).Once()
			api.EXPECT().GetSnapshot(mock.Anything, postgres.GetSnapshotRequest{Name: "projects/project/snapshots/snapshot"}).Return(&postgres.Snapshot{Status: test.status}, test.snapshotErr).Once()
			if test.branchErr != nil {
				api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: test.status.SourceBranch}).Return(nil, test.branchErr).Once()
			}
			result, err := NewResolver(client.WorkspaceClient.Postgres).BuildResourceURL(t.Context(), "https://workspace.test", "postgres_snapshots", "projects/project/snapshots/snapshot", "")
			assert.Empty(t, result)
			assert.ErrorContains(t, err, test.wantError)
		})
	}
}

func TestResolverSnapshotDeletedSourceOpensProject(t *testing.T) {
	deleteTime := sdktime.New(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	tests := []struct {
		name      string
		branch    *postgres.Branch
		branchErr error
	}{
		{
			name:      "purged",
			branchErr: apierr.ErrResourceDoesNotExist,
		},
		{
			name:   "soft-deleted",
			branch: &postgres.Branch{Uid: "branch-uid", Status: &postgres.BranchStatus{DeleteTime: deleteTime}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := mocks.NewMockWorkspaceClient(t)
			api := client.GetMockPostgresAPI()
			api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project"}).Return(&postgres.Project{Uid: "project-uid"}, nil).Once()
			api.EXPECT().GetSnapshot(mock.Anything, postgres.GetSnapshotRequest{Name: "projects/project/snapshots/snapshot"}).Return(&postgres.Snapshot{Status: &postgres.SnapshotStatus{SourceBranch: "projects/project/branches/branch"}}, nil).Once()
			api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/project/branches/branch"}).Return(test.branch, test.branchErr).Once()

			result, err := NewResolver(client.WorkspaceClient.Postgres).BuildResourceURL(t.Context(), "https://workspace.test", "postgres_snapshots", "projects/project/snapshots/snapshot", "")
			require.NoError(t, err)
			assert.Equal(t, "https://workspace.test/lakebase/projects/project-uid", result)
		})
	}
}

func TestResolverPostgresEscapesUIDs(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project"}).Return(&postgres.Project{Uid: "project ?#/%"}, nil).Once()
	api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/project/branches/branch"}).Return(&postgres.Branch{Uid: "branch ?#/%"}, nil).Once()

	result, err := NewResolver(client.WorkspaceClient.Postgres).BuildResourceURL(t.Context(), "https://workspace.test/old?keep=yes#old", "postgres_endpoints", "projects/project/branches/branch/endpoints/endpoint", "42")
	require.NoError(t, err)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project%20%3F%23%2F%25/branches/branch%20%3F%23%2F%25/computes?keep=yes&w=42", result)
}

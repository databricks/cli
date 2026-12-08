package workspaceurls

import (
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestResolverPostgresURLs(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/api-project"}).Return(&postgres.Project{Uid: "project-uid"}, nil).Once()
	api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/api-project/branches/api-branch"}).Return(&postgres.Branch{Uid: "branch-uid"}, nil).Once()
	api.EXPECT().GetSnapshot(mock.Anything, postgres.GetSnapshotRequest{Name: "projects/api-project/snapshots/api-snapshot"}).Return(&postgres.Snapshot{
		Status: &postgres.SnapshotStatus{SourceBranch: "projects/api-project/branches/api-branch"},
	}, nil).Once()
	resolver := NewResolver(client.WorkspaceClient.Postgres)

	tests := []struct {
		resourceType string
		name         string
		path         string
	}{
		{
			resourceType: "postgres_projects",
			name:         "projects/api-project",
			path:         "/lakebase/projects/project-uid",
		},
		{
			resourceType: "postgres_branches",
			name:         "projects/api-project/branches/api-branch",
			path:         "/lakebase/projects/project-uid/branches/branch-uid",
		},
		{
			resourceType: "postgres_endpoints",
			name:         "projects/api-project/branches/api-branch/endpoints/api-endpoint",
			path:         "/lakebase/projects/project-uid/branches/branch-uid/computes",
		},
		{
			resourceType: "postgres_roles",
			name:         "projects/api-project/branches/api-branch/roles/api-role",
			path:         "/lakebase/projects/project-uid/branches/branch-uid/roles-and-databases",
		},
		{
			resourceType: "postgres_databases",
			name:         "projects/api-project/branches/api-branch/databases/api-database",
			path:         "/lakebase/projects/project-uid/branches/branch-uid/roles-and-databases",
		},
		{
			resourceType: "postgres_snapshot_schedules",
			name:         "projects/api-project/branches/api-branch/snapshot-schedule",
			path:         "/lakebase/projects/project-uid/branches/branch-uid/restore",
		},
		{
			resourceType: "postgres_snapshots",
			name:         "projects/api-project/snapshots/api-snapshot",
			path:         "/lakebase/projects/project-uid/branches/branch-uid/restore",
		},
	}
	for _, test := range tests {
		t.Run(test.resourceType, func(t *testing.T) {
			result, err := resolver.BuildResourceURL(t.Context(), "https://workspace.test/?keep=yes", test.resourceType, test.name, "42")
			require.NoError(t, err)
			assert.Equal(t, "https://workspace.test"+test.path+"?keep=yes&w=42", result)
			assert.Contains(t, ResourceTypes(), test.resourceType)
			assert.True(t, SupportsResourceType(test.resourceType))
			assert.Empty(t, ResourceURL(url.URL{Scheme: "https", Host: "workspace.test"}, test.resourceType, test.name))
		})
	}
}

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

func TestResolverSnapshotDeletedSourceBranch(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project"}).Return(&postgres.Project{Uid: "project-uid"}, nil).Once()
	api.EXPECT().GetSnapshot(mock.Anything, postgres.GetSnapshotRequest{Name: "projects/project/snapshots/snapshot"}).Return(&postgres.Snapshot{
		Status: &postgres.SnapshotStatus{SourceBranch: "projects/project/branches/deleted"},
	}, nil).Once()
	api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/project/branches/deleted"}).Return(nil, apierr.ErrResourceDoesNotExist).Once()

	result, err := NewResolver(client.WorkspaceClient.Postgres).BuildResourceURL(t.Context(), "https://workspace.test", "postgres_snapshots", "projects/project/snapshots/snapshot", "42")
	require.NoError(t, err)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project-uid?w=42", result)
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

func TestResolverPostgresEscapesUIDs(t *testing.T) {
	client := mocks.NewMockWorkspaceClient(t)
	api := client.GetMockPostgresAPI()
	api.EXPECT().GetProject(mock.Anything, postgres.GetProjectRequest{Name: "projects/project"}).Return(&postgres.Project{Uid: "project ?#/%"}, nil).Once()
	api.EXPECT().GetBranch(mock.Anything, postgres.GetBranchRequest{Name: "projects/project/branches/branch"}).Return(&postgres.Branch{Uid: "branch ?#/%"}, nil).Once()

	result, err := NewResolver(client.WorkspaceClient.Postgres).BuildResourceURL(t.Context(), "https://workspace.test/old?keep=yes#old", "postgres_endpoints", "projects/project/branches/branch/endpoints/endpoint", "42")
	require.NoError(t, err)
	assert.Equal(t, "https://workspace.test/lakebase/projects/project%20%3F%23%2F%25/branches/branch%20%3F%23%2F%25/computes?keep=yes&w=42", result)
}

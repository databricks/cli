package permissions

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestApplyWorkspaceRootPermissions(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/Users/foo@bar.test",
				ArtifactPath: "/Users/foo@bar.test/artifacts",
				FilePath:     "/Users/foo@bar.test/files",
				StatePath:    "/Users/foo@bar.test/state",
				ResourcePath: "/Users/foo@bar.test/resources",
			},
			Permissions: []resources.Permission{
				{Level: CAN_MANAGE, UserName: "TestUser"},
				{Level: CAN_VIEW, GroupName: "TestGroup"},
				{Level: CAN_RUN, ServicePrincipalName: "TestServicePrincipal"},
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job_1": {JobSettings: jobs.JobSettings{Name: "job_1"}},
					"job_2": {JobSettings: jobs.JobSettings{Name: "job_2"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"pipeline_1": {CreatePipeline: pipelines.CreatePipeline{}},
					"pipeline_2": {CreatePipeline: pipelines.CreatePipeline{}},
				},
				Models: map[string]*resources.MlflowModel{
					"model_1": {},
					"model_2": {},
				},
				Experiments: map[string]*resources.MlflowExperiment{
					"experiment_1": {CreateExperiment: ml.CreateExperiment{}},
					"experiment_2": {CreateExperiment: ml.CreateExperiment{}},
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"endpoint_1": {CreateServingEndpoint: serving.CreateServingEndpoint{}},
					"endpoint_2": {CreateServingEndpoint: serving.CreateServingEndpoint{}},
				},
			},
		},
	}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)
	workspaceApi := m.GetMockWorkspaceAPI()
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Users/foo@bar.test").Return(&workspace.ObjectInfo{
		ObjectId: 1234,
	}, nil)
	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{UserName: "TestUser", PermissionLevel: "CAN_MANAGE"},
			{GroupName: "TestGroup", PermissionLevel: "CAN_READ"},
			{ServicePrincipalName: "TestServicePrincipal", PermissionLevel: "CAN_RUN"},
		},
		WorkspaceObjectId:   "1234",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	diags := bundle.ApplySeq(t.Context(), b, ValidateSharedRootPermissions(), ApplyWorkspaceRootPermissions())
	require.Empty(t, diags)
}

func TestApplyWorkspaceRootPermissionsMergesDuplicatePrincipals(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{RootPath: "/Users/foo@bar.test"},
			Permissions: []resources.Permission{
				{Level: CAN_MANAGE, ServicePrincipalName: "app-id"},
				{Level: CAN_VIEW, ServicePrincipalName: "app-id"},
			},
		},
	}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)
	workspaceApi := m.GetMockWorkspaceAPI()
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Users/foo@bar.test").Return(&workspace.ObjectInfo{
		ObjectId: 1234,
	}, nil)
	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{ServicePrincipalName: "app-id", PermissionLevel: "CAN_MANAGE"},
		},
		WorkspaceObjectId:   "1234",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	diags := bundle.Apply(t.Context(), b, ApplyWorkspaceRootPermissions())
	require.Empty(t, diags)
}

func TestApplyWorkspaceRootPermissionsForAllPaths(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/Some/Root/Path",
				ArtifactPath: "/Users/foo@bar.test/artifacts",
				FilePath:     "/Users/foo@bar.test/files",
				StatePath:    "/Users/foo@bar.test/state",
				ResourcePath: "/Users/foo@bar.test/resources",
			},
			Permissions: []resources.Permission{
				{Level: CAN_MANAGE, UserName: "TestUser"},
				{Level: CAN_VIEW, GroupName: "TestGroup"},
				{Level: CAN_RUN, ServicePrincipalName: "TestServicePrincipal"},
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job_1": {JobSettings: jobs.JobSettings{Name: "job_1"}},
					"job_2": {JobSettings: jobs.JobSettings{Name: "job_2"}},
				},
				Pipelines: map[string]*resources.Pipeline{
					"pipeline_1": {CreatePipeline: pipelines.CreatePipeline{}},
					"pipeline_2": {CreatePipeline: pipelines.CreatePipeline{}},
				},
				Models: map[string]*resources.MlflowModel{
					"model_1": {},
					"model_2": {},
				},
				Experiments: map[string]*resources.MlflowExperiment{
					"experiment_1": {CreateExperiment: ml.CreateExperiment{}},
					"experiment_2": {CreateExperiment: ml.CreateExperiment{}},
				},
				ModelServingEndpoints: map[string]*resources.ModelServingEndpoint{
					"endpoint_1": {CreateServingEndpoint: serving.CreateServingEndpoint{}},
					"endpoint_2": {CreateServingEndpoint: serving.CreateServingEndpoint{}},
				},
			},
		},
	}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)
	workspaceApi := m.GetMockWorkspaceAPI()
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Some/Root/Path").Return(&workspace.ObjectInfo{
		ObjectId: 1,
	}, nil)
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Users/foo@bar.test/artifacts").Return(&workspace.ObjectInfo{
		ObjectId: 2,
	}, nil)
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Users/foo@bar.test/files").Return(&workspace.ObjectInfo{
		ObjectId: 3,
	}, nil)
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Users/foo@bar.test/state").Return(&workspace.ObjectInfo{
		ObjectId: 4,
	}, nil)
	workspaceApi.EXPECT().GetStatusByPath(mock.Anything, "/Users/foo@bar.test/resources").Return(&workspace.ObjectInfo{
		ObjectId: 5,
	}, nil)

	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{UserName: "TestUser", PermissionLevel: "CAN_MANAGE"},
			{GroupName: "TestGroup", PermissionLevel: "CAN_READ"},
			{ServicePrincipalName: "TestServicePrincipal", PermissionLevel: "CAN_RUN"},
		},
		WorkspaceObjectId:   "1",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{UserName: "TestUser", PermissionLevel: "CAN_MANAGE"},
			{GroupName: "TestGroup", PermissionLevel: "CAN_READ"},
			{ServicePrincipalName: "TestServicePrincipal", PermissionLevel: "CAN_RUN"},
		},
		WorkspaceObjectId:   "2",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{UserName: "TestUser", PermissionLevel: "CAN_MANAGE"},
			{GroupName: "TestGroup", PermissionLevel: "CAN_READ"},
			{ServicePrincipalName: "TestServicePrincipal", PermissionLevel: "CAN_RUN"},
		},
		WorkspaceObjectId:   "3",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{UserName: "TestUser", PermissionLevel: "CAN_MANAGE"},
			{GroupName: "TestGroup", PermissionLevel: "CAN_READ"},
			{ServicePrincipalName: "TestServicePrincipal", PermissionLevel: "CAN_RUN"},
		},
		WorkspaceObjectId:   "4",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	workspaceApi.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
		AccessControlList: []workspace.WorkspaceObjectAccessControlRequest{
			{UserName: "TestUser", PermissionLevel: "CAN_MANAGE"},
			{GroupName: "TestGroup", PermissionLevel: "CAN_READ"},
			{ServicePrincipalName: "TestServicePrincipal", PermissionLevel: "CAN_RUN"},
		},
		WorkspaceObjectId:   "5",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{}, nil)

	diags := bundle.Apply(t.Context(), b, ApplyWorkspaceRootPermissions())
	require.NoError(t, diags.Error())
}

func TestUndeclaredWriterTypes(t *testing.T) {
	const deployer = "me@example.com"
	self := resources.Permission{Level: CAN_MANAGE, UserName: deployer}
	other := resources.Permission{Level: CAN_MANAGE, UserName: "other@example.com"}
	sp := resources.Permission{Level: CAN_MANAGE, ServicePrincipalName: "sp-1"}
	group := resources.Permission{Level: CAN_MANAGE, GroupName: "team"}

	cases := []struct {
		name                                   string
		undeclared                             []resources.Permission
		wantSelf, wantOther, wantSP, wantGroup bool
	}{
		{"empty", nil, false, false, false, false},
		{"deploying user", []resources.Permission{self}, true, false, false, false},
		{"other user", []resources.Permission{other}, false, true, false, false},
		{"service principal", []resources.Permission{sp}, false, false, true, false},
		{"group", []resources.Permission{group}, false, false, false, true},
		{"all types", []resources.Permission{self, other, sp, group}, true, true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotSelf, gotOther, gotSP, gotGroup := undeclaredWriterTypes(tc.undeclared, deployer)
			require.Equal(t, tc.wantSelf, gotSelf)
			require.Equal(t, tc.wantOther, gotOther)
			require.Equal(t, tc.wantSP, gotSP)
			require.Equal(t, tc.wantGroup, gotGroup)
		})
	}
}

func TestUserHomeOwner(t *testing.T) {
	cases := []struct {
		path  string
		owner string
		ok    bool
	}{
		{"/Workspace/Users/alice@example.com/.bundle/x/state", "alice@example.com", true},
		{"/Workspace/Users/alice@example.com", "alice@example.com", true},
		{"/Workspace/Shared/state", "", false},
		{"/Workspace/team/state", "", false},
		{"/Workspace/Users/", "", false},
	}
	for _, tc := range cases {
		owner, ok := userHomeOwner(tc.path)
		require.Equal(t, tc.ok, ok, tc.path)
		require.Equal(t, tc.owner, owner, tc.path)
	}
}

func TestServicePrincipalDeployerPermissionMetrics(t *testing.T) {
	const deployer = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	declared := []resources.Permission{{Level: CAN_MANAGE, GroupName: "team"}}
	b := &bundle.Bundle{Config: config.Root{
		Workspace: config.Workspace{
			CurrentUser: &config.User{User: &iam.User{UserName: deployer}},
			StatePath:   "/Workspace/Users/" + deployer + "/state",
		},
		Permissions: declared,
	}}
	folder := &WorkspacePathPermissions{Permissions: []resources.Permission{
		{Level: CAN_MANAGE, ServicePrincipalName: deployer},
	}}

	recordPermissionMetrics(b, folder, declared)
	require.True(t, *b.Telemetry.DMSUndeclaredDeployingUser)
	require.False(t, *b.Telemetry.DMSUndeclaredOtherUser)
	require.False(t, *b.Telemetry.DMSUndeclaredServicePrincipal)
	require.True(t, b.Telemetry.DMSCompatOnlySelfUndeclared)
	require.False(t, b.Telemetry.DMSCompatNot)

	other := resources.Permission{Level: CAN_MANAGE, ServicePrincipalName: "bbbbbbbb-cccc-4ddd-eeee-ffffffffffff"}
	require.False(t, isDeployingUser(b, other))
	self, _, sp, _ := undeclaredWriterTypes([]resources.Permission{other}, deployer)
	require.False(t, self)
	require.True(t, sp)
	require.False(t, permissionMatchesIdentity(resources.Permission{GroupName: deployer}, deployer))
	require.False(t, permissionMatchesIdentity(resources.Permission{}, ""))
}

func TestWorkspaceRootPermissionsFallback(t *testing.T) {
	tests := []struct {
		name         string
		initial      error
		fallbackErr  error
		lookupErr    error
		stateClosed  bool
		present      bool
		keepSecond   bool
		wantRetry    bool
		wantOriginal bool
	}{
		{
			name:      "bad request retries",
			initial:   &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "initial grant failed"},
			wantRetry: true,
		},
		{
			name:      "not found retries",
			initial:   &apierr.APIError{StatusCode: http.StatusNotFound, Message: "initial grant failed"},
			wantRetry: true,
		},
		{
			name:         "none gone returns original error",
			initial:      &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "initial grant failed"},
			present:      true,
			keepSecond:   true,
			wantOriginal: true,
		},
		{
			name:       "one of two gone keeps the other",
			initial:    &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "initial grant failed"},
			keepSecond: true,
			wantRetry:  true,
		},
		{
			name:         "closed state returns original error",
			initial:      &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "initial grant failed"},
			stateClosed:  true,
			wantOriginal: true,
		},
		{
			name:         "principal lookup failure returns original error",
			initial:      &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "initial grant failed"},
			lookupErr:    errors.New("principal lookup failed"),
			wantOriginal: true,
		},
		{
			name:        "fallback error is reported",
			initial:     &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "initial grant failed"},
			fallbackErr: errors.New("fallback grant failed"),
			wantRetry:   true,
		},
		{
			name:         "forbidden with bad-request error code is not retried",
			initial:      &apierr.APIError{StatusCode: http.StatusForbidden, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "forbidden"},
			wantOriginal: true,
		},
		{
			name:         "server error with bad-request error code is not retried",
			initial:      &apierr.APIError{StatusCode: http.StatusInternalServerError, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "server error"},
			wantOriginal: true,
		},
		{
			name:         "transport error is not retried",
			initial:      errors.New("connection failed"),
			wantOriginal: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fallback := []resources.Permission{{Level: CAN_MANAGE, UserName: "user@example.test"}}
			applied := append(slices.Clone(fallback), resources.Permission{Level: CAN_VIEW, ServicePrincipalName: "principal"})
			declared := append(slices.Clone(fallback), resources.Permission{Level: CAN_VIEW, ServicePrincipalName: "${resources.service_principals.sp1.application_id}"})
			initialACL := []workspace.WorkspaceObjectAccessControlRequest{
				{UserName: "user@example.test", PermissionLevel: "CAN_MANAGE"},
				{ServicePrincipalName: "principal", PermissionLevel: "CAN_READ"},
			}
			fallbackACL := slices.Clone(initialACL[:1])
			if tc.keepSecond {
				applied = append(applied, resources.Permission{Level: CAN_VIEW, ServicePrincipalName: "principal2"})
				declared = append(declared, resources.Permission{Level: CAN_VIEW, ServicePrincipalName: "${resources.service_principals.sp2.application_id}"})
				fallback = append(fallback, resources.Permission{Level: CAN_VIEW, ServicePrincipalName: "principal2"})
				kept := workspace.WorkspaceObjectAccessControlRequest{ServicePrincipalName: "principal2", PermissionLevel: "CAN_READ"}
				initialACL = append(initialACL, kept)
				fallbackACL = append(fallbackACL, kept)
			}
			original := slices.Clone(applied)
			b := &bundle.Bundle{Config: config.Root{
				Workspace:   config.Workspace{RootPath: "/Workspace/team"},
				Permissions: declared,
			}}
			if !tc.stateClosed {
				b.DeploymentBundle.StateDB.OpenWithData("state", dstate.Database{State: map[string]dstate.ResourceEntry{
					"resources.service_principals.sp1": {ID: "scim1", State: json.RawMessage(`{"application_id":"principal"}`)},
					"resources.service_principals.sp2": {ID: "scim2", State: json.RawMessage(`{"application_id":"principal2"}`)},
				}})
			}
			m := mocks.NewMockWorkspaceClient(t)
			b.SetWorkpaceClient(m.WorkspaceClient)
			api := m.GetMockWorkspaceAPI()
			calls := 1
			if tc.wantRetry {
				calls++
			}
			api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/team").Return(&workspace.ObjectInfo{ObjectId: 1}, nil).Times(calls)
			api.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
				WorkspaceObjectId:   "1",
				WorkspaceObjectType: "directories",
				AccessControlList:   initialACL,
			}).Return(nil, tc.initial).Once()
			if tc.wantRetry || tc.present || tc.lookupErr != nil {
				lookupErr := tc.lookupErr
				if !tc.present && lookupErr == nil {
					lookupErr = apierr.ErrNotFound
				}
				m.GetMockServicePrincipalsV2API().EXPECT().Get(mock.Anything, iam.GetServicePrincipalRequest{Id: "scim1"}).
					Return(&iam.ServicePrincipal{Id: "scim1"}, lookupErr).Once()
				if tc.keepSecond {
					m.GetMockServicePrincipalsV2API().EXPECT().Get(mock.Anything, iam.GetServicePrincipalRequest{Id: "scim2"}).
						Return(&iam.ServicePrincipal{Id: "scim2"}, nil).Once()
				}
			}
			if tc.wantRetry {
				api.EXPECT().SetPermissions(mock.Anything, workspace.WorkspaceObjectPermissionsRequest{
					WorkspaceObjectId:   "1",
					WorkspaceObjectType: "directories",
					AccessControlList:   fallbackACL,
				}).Return(&workspace.WorkspaceObjectPermissions{}, tc.fallbackErr).Once()
			}

			diags := bundle.Apply(t.Context(), b, ApplyWorkspaceRootPermissionsWithFallback(&applied, nil))
			if tc.wantOriginal {
				require.Equal(t, diag.FromErr(tc.initial), diags)
				require.Equal(t, original, applied)
			} else if tc.fallbackErr != nil {
				require.Equal(t, diag.FromErr(tc.fallbackErr), diags)
				require.Equal(t, original, applied)
			} else {
				require.NoError(t, diags.Error())
				require.Equal(t, fallback, applied)
			}
		})
	}
}

func TestWorkspaceRootPermissionsWithoutBundlePrincipalsDoesNotRetry(t *testing.T) {
	applied := []resources.Permission{{Level: CAN_MANAGE, UserName: "user@example.test"}}
	b := &bundle.Bundle{Config: config.Root{
		Workspace:   config.Workspace{RootPath: "/Workspace/team"},
		Permissions: applied,
	}}
	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/team").Return(&workspace.ObjectInfo{ObjectId: 1}, nil).Once()
	api.EXPECT().SetPermissions(mock.Anything, mock.Anything).Return(nil, &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "grant failed"}).Once()

	diags := bundle.Apply(t.Context(), b, ApplyWorkspaceRootPermissionsWithFallback(&applied, nil))
	require.ErrorContains(t, diags.Error(), "grant failed")
}

func TestWorkspaceRootPermissionsLookupFailureDoesNotRetry(t *testing.T) {
	applied := []resources.Permission{
		{Level: CAN_MANAGE, UserName: "user@example.test"},
		{Level: CAN_VIEW, ServicePrincipalName: "principal"},
	}
	declared := []resources.Permission{
		{Level: CAN_MANAGE, UserName: "user@example.test"},
		{Level: CAN_VIEW, ServicePrincipalName: "${resources.service_principals.sp1.application_id}"},
	}
	b := &bundle.Bundle{Config: config.Root{
		Workspace:   config.Workspace{RootPath: "/Workspace/team"},
		Permissions: declared,
	}}
	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)
	api := m.GetMockWorkspaceAPI()
	lookupErr := &apierr.APIError{StatusCode: http.StatusNotFound, Message: "folder not found"}
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/team").Return(nil, lookupErr).Once()

	diags := bundle.Apply(t.Context(), b, ApplyWorkspaceRootPermissionsWithFallback(&applied, nil))
	require.Equal(t, diag.FromErr(lookupErr), diags)
	require.Len(t, applied, 2)
}

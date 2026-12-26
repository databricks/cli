package validate

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestFolderPermissionsInheritedWhenRootPathDoesNotExist(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/Workspace/Users/foo@bar.test",
				ArtifactPath: "/Workspace/Users/otherfoo@bar.test/artifacts",
				FilePath:     "/Workspace/Users/foo@bar.test/files",
				StatePath:    "/Workspace/Users/foo@bar.test/state",
				ResourcePath: "/Workspace/Users/foo@bar.test/resources",
			},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "foo@bar.test"},
			},
		},
	}
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/Users/otherfoo@bar.test/artifacts").Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/Users/otherfoo@bar.test").Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/Users/foo@bar.test").Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/Users").Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace").Return(&workspace.ObjectInfo{
		ObjectId: 1234,
	}, nil)

	api.EXPECT().GetPermissions(mock.Anything, workspace.GetWorkspaceObjectPermissionsRequest{
		WorkspaceObjectId:   "1234",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{
		ObjectId: "1234",
		AccessControlList: []workspace.WorkspaceObjectAccessControlResponse{
			{
				UserName: "foo@bar.test",
				AllPermissions: []workspace.WorkspaceObjectPermission{
					{PermissionLevel: "CAN_MANAGE"},
				},
			},
		},
	}, nil)

	b.SetWorkpaceClient(m.WorkspaceClient)
	diags := ValidateFolderPermissions().Apply(t.Context(), b)
	require.Empty(t, diags)
}

func TestValidateFolderPermissionsFailsOnMissingBundlePermission(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/Workspace/Users/foo@bar.test",
				ArtifactPath: "/Workspace/Users/foo@bar.test/artifacts",
				FilePath:     "/Workspace/Users/foo@bar.test/files",
				StatePath:    "/Workspace/Users/foo@bar.test/state",
				ResourcePath: "/Workspace/Users/foo@bar.test/resources",
			},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "foo@bar.test"},
			},
		},
	}
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/Users/foo@bar.test").Return(&workspace.ObjectInfo{
		ObjectId: 1234,
	}, nil)

	api.EXPECT().GetPermissions(mock.Anything, workspace.GetWorkspaceObjectPermissionsRequest{
		WorkspaceObjectId:   "1234",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{
		ObjectId: "1234",
		AccessControlList: []workspace.WorkspaceObjectAccessControlResponse{
			{
				UserName: "foo@bar.test",
				AllPermissions: []workspace.WorkspaceObjectPermission{
					{PermissionLevel: "CAN_MANAGE"},
				},
			},
			{
				UserName: "foo2@bar.test",
				AllPermissions: []workspace.WorkspaceObjectPermission{
					{PermissionLevel: "CAN_MANAGE"},
				},
			},
		},
	}, nil)

	b.SetWorkpaceClient(m.WorkspaceClient)
	diags := ValidateFolderPermissions().Apply(t.Context(), b)
	require.Len(t, diags, 1)
	require.Equal(t, "workspace folder has permissions not configured in bundle", diags[0].Summary)
	require.Equal(t, diag.Warning, diags[0].Severity)
	expectedDetail := "The following permissions apply to the workspace folder at \"/Workspace/Users/foo@bar.test\" " +
		"but are not configured in the bundle:\n- level: CAN_MANAGE, user_name: foo2@bar.test\n\n" +
		"Add them to your bundle permissions or remove them from the folder.\n" +
		"See https://docs.databricks.com/dev-tools/bundles/permissions"
	require.Equal(t, expectedDetail, diags[0].Detail)
}

func TestValidateFolderPermissionsFailsOnPermissionMismatch(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/Workspace/Users/foo@bar.test",
				ArtifactPath: "/Workspace/Users/foo@bar.test/artifacts",
				FilePath:     "/Workspace/Users/foo@bar.test/files",
				StatePath:    "/Workspace/Users/foo@bar.test/state",
				ResourcePath: "/Workspace/Users/foo@bar.test/resources",
			},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "foo@bar.test"},
			},
		},
	}
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/Users/foo@bar.test").Return(&workspace.ObjectInfo{
		ObjectId: 1234,
	}, nil)

	api.EXPECT().GetPermissions(mock.Anything, workspace.GetWorkspaceObjectPermissionsRequest{
		WorkspaceObjectId:   "1234",
		WorkspaceObjectType: "directories",
	}).Return(&workspace.WorkspaceObjectPermissions{
		ObjectId: "1234",
		AccessControlList: []workspace.WorkspaceObjectAccessControlResponse{
			{
				UserName: "foo2@bar.test",
				AllPermissions: []workspace.WorkspaceObjectPermission{
					{PermissionLevel: "CAN_MANAGE"},
				},
			},
		},
	}, nil)

	b.SetWorkpaceClient(m.WorkspaceClient)
	diags := ValidateFolderPermissions().Apply(t.Context(), b)
	require.Len(t, diags, 1)
	require.Equal(t, "workspace folder has permissions not configured in bundle", diags[0].Summary)
	require.Equal(t, diag.Warning, diags[0].Severity)
}

func TestValidateFolderPermissionsFailsOnNoRootFolder(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/NotExisting",
				ArtifactPath: "/NotExisting/artifacts",
				FilePath:     "/NotExisting/files",
				StatePath:    "/NotExisting/state",
				ResourcePath: "/NotExisting/resources",
			},
			Permissions: []resources.Permission{
				{Level: permissions.CAN_MANAGE, UserName: "foo@bar.test"},
			},
		},
	}
	m := mocks.NewMockWorkspaceClient(t)
	api := m.GetMockWorkspaceAPI()
	api.EXPECT().GetStatusByPath(mock.Anything, "/NotExisting").Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})
	api.EXPECT().GetStatusByPath(mock.Anything, "/").Return(nil, &apierr.APIError{
		StatusCode: 404,
		ErrorCode:  "RESOURCE_DOES_NOT_EXIST",
	})

	b.SetWorkpaceClient(m.WorkspaceClient)
	diags := ValidateFolderPermissions().Apply(t.Context(), b)
	require.Len(t, diags, 1)
	require.Equal(t, "folder / and its parent folders do not exist", diags[0].Summary)
	require.Equal(t, diag.Error, diags[0].Severity)
}

func TestFolderPermissionsResolvePrincipalFromState(t *testing.T) {
	for _, deployed := range []bool{false, true} {
		t.Run(fmt.Sprintf("deployed=%t", deployed), func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{
				Workspace: config.Workspace{RootPath: "/Workspace/folder"},
				Permissions: []resources.Permission{
					{Level: permissions.CAN_MANAGE, UserName: "owner@example.test"},
					{Level: permissions.CAN_VIEW, ServicePrincipalName: "${resources.service_principals.sp1.application_id}"},
				},
			}}
			acl := []workspace.WorkspaceObjectAccessControlResponse{{
				UserName:       "owner@example.test",
				AllPermissions: []workspace.WorkspaceObjectPermission{{PermissionLevel: "CAN_MANAGE"}},
			}}
			// Without state the principal is pending, and the folder grant the bundle's
			// deploy makes again is not compared.
			acl = append(acl, workspace.WorkspaceObjectAccessControlResponse{
				ServicePrincipalName: "app-id",
				AllPermissions:       []workspace.WorkspaceObjectPermission{{PermissionLevel: "CAN_READ"}},
			})
			if deployed {
				b.DeploymentBundle.StateDB.OpenWithData("state", dstate.Database{State: map[string]dstate.ResourceEntry{
					"resources.service_principals.sp1": {ID: "id", State: json.RawMessage(`{"application_id":"app-id"}`)},
				}})
			}
			m := mocks.NewMockWorkspaceClient(t)
			b.SetWorkpaceClient(m.WorkspaceClient)
			api := m.GetMockWorkspaceAPI()
			api.EXPECT().GetStatusByPath(mock.Anything, "/Workspace/folder").Return(&workspace.ObjectInfo{ObjectId: 1234}, nil)
			api.EXPECT().GetPermissions(mock.Anything, workspace.GetWorkspaceObjectPermissionsRequest{
				WorkspaceObjectId: "1234", WorkspaceObjectType: "directories",
			}).Return(&workspace.WorkspaceObjectPermissions{AccessControlList: acl}, nil)
			require.Empty(t, ValidateFolderPermissions().Apply(t.Context(), b))
		})
	}
}

package testserver

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/require"
)

func TestServicePrincipalPermissionsUpdatePreservesOtherEntries(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	workspace.ServicePrincipals["scim-id"] = iam.ServicePrincipal{Id: "scim-id", ApplicationId: "app-id"}
	workspace.Permissions["/servicePrincipals/app-id"] = iam.ObjectPermissions{
		AccessControlList: []iam.AccessControlResponse{{
			UserName:       "manager@example.test",
			AllPermissions: []iam.Permission{{PermissionLevel: "CAN_MANAGE"}},
		}},
	}
	response := workspace.SetPermissions(Request{
		Method: http.MethodPatch,
		Vars:   map[string]string{"object_type": "servicePrincipals", "object_id": "app-id"},
		Body:   []byte(`{"access_control_list":[{"user_name":"user@example.test","permission_level":"CAN_USE"}]}`),
	})
	require.Equal(t, 0, response.(Response).StatusCode)
	perms := workspace.Permissions["/servicePrincipals/app-id"]
	require.Len(t, perms.AccessControlList, 2)
	require.Equal(t, "manager@example.test", perms.AccessControlList[0].UserName)
	require.Equal(t, "user@example.test", perms.AccessControlList[1].UserName)
	require.Equal(t, iam.PermissionLevel("CAN_USE"), perms.AccessControlList[1].AllPermissions[0].PermissionLevel)
}

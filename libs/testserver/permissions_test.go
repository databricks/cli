package testserver

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// permissionsRequest sends a permissions request on an object to its handler.
func permissionsRequest(workspace *FakeWorkspace, method, prefix, objectType, objectId, token string) Response {
	req := Request{
		Body:  []byte(`{"access_control_list": [{"group_name": "users", "permission_level": "CAN_MANAGE"}]}`),
		Vars:  map[string]string{"prefix": prefix, "object_type": objectType, "object_id": objectId},
		Token: token,
	}
	var response any
	switch method {
	case http.MethodGet:
		response = workspace.GetPermissions(req)
	case http.MethodPut:
		response = workspace.SetPermissions(req)
	case http.MethodPatch:
		response = workspace.UpdatePermissions(req)
	}
	return response.(Response)
}

func TestPermissionsOfMissingObject(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	workspace.InstancePools["a-pool"] = compute.GetInstancePool{InstancePoolId: "a-pool"}
	workspace.Pipelines["a-pipeline"] = pipelines.GetPipelineResponse{PipelineId: "a-pipeline"}

	tests := []struct {
		name        string
		prefix      string
		objectType  string
		objectId    string
		token       string
		wantStatus  int
		wantCode    string
		wantMessage string
	}{
		{
			name:       "an instance pool that exists",
			objectType: "instance-pools",
			objectId:   "a-pool",
			token:      "dbapi123",
		},
		{
			name:       "an instance pool that every workspace lists",
			objectType: "instance-pools",
			objectId:   TestDefaultInstancePoolId,
			token:      "dbapi123",
		},
		{
			name:        "an instance pool that doesn't exist",
			objectType:  "instance-pools",
			objectId:    "missing",
			token:       "dbapi123",
			wantStatus:  404,
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "instance-pool missing does not exist",
		},
		{
			name:       "a warehouse that exists",
			prefix:     "sql",
			objectType: "warehouses",
			objectId:   TestDefaultWarehouseId,
			token:      "dbapi123",
		},
		{
			name:        "a warehouse that doesn't exist",
			prefix:      "sql",
			objectType:  "warehouses",
			objectId:    "missing",
			token:       "dbapi123",
			wantStatus:  404,
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "endpoints missing does not exist",
		},
		{
			name:        "a warehouse that doesn't exist, by the Warehouses API's path",
			objectType:  "warehouses",
			objectId:    "missing",
			token:       "dbapi123",
			wantStatus:  404,
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "endpoints missing does not exist",
		},
		{
			name:        "a guest on a pipeline that doesn't exist",
			objectType:  "pipelines",
			objectId:    "missing",
			token:       GuestServicePrincipalTokenPrefix + "-guest",
			wantStatus:  403,
			wantCode:    "PERMISSION_DENIED",
			wantMessage: TestUserSP.UserName + " does not have Manage permissions on Pipeline with ID: missing. Please contact the owner or an administrator for access.",
		},
	}
	for _, tc := range tests {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				response := permissionsRequest(workspace, method, tc.prefix, tc.objectType, tc.objectId, tc.token)
				assert.Equal(t, tc.wantStatus, response.StatusCode)
				if tc.wantStatus == 0 {
					return
				}
				body, ok := response.Body.(map[string]string)
				require.True(t, ok)
				assert.Equal(t, tc.wantCode, body["error_code"])
				assert.Equal(t, tc.wantMessage, body["message"])
			})
		}
	}
}

// The admin passes the API's Manage check, so a pipeline that doesn't exist keeps the
// "empty ACL on miss" fallback of GetPermissions.
func TestPermissionsOfMissingPipelineForAdmin(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	response := permissionsRequest(workspace, http.MethodGet, "", "pipelines", "missing", "dbapi123")
	assert.Equal(t, 0, response.StatusCode)
	assert.Equal(t, "/pipelines/missing", response.Body.(iam.ObjectPermissions).ObjectId)
}

// The Warehouses API's path and the Permissions API's path name the same object.
func TestPermissionsOfWarehouseByEitherPath(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	set := permissionsRequest(workspace, http.MethodPut, "", "warehouses", TestDefaultWarehouseId, "dbapi123")
	require.Equal(t, 0, set.StatusCode)
	assert.Equal(t, "/sql/warehouses/"+TestDefaultWarehouseId, set.Body.(iam.ObjectPermissions).ObjectId)

	get := permissionsRequest(workspace, http.MethodGet, "sql", "warehouses", TestDefaultWarehouseId, "dbapi123")
	require.Equal(t, 0, get.StatusCode)
	assert.Equal(t, set.Body, get.Body)
}

func TestGetPermissionLevelsOfWarehouse(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

	// A warehouse that doesn't exist still gets the levels of its type, as from the API.
	response := workspace.GetPermissionLevels(Request{
		Vars: map[string]string{"object_type": "warehouses", "object_id": "missing"},
	})
	require.Equal(t, 0, response.StatusCode)
	var levels []iam.PermissionLevel
	for _, description := range response.Body.(iam.GetPermissionLevelsResponse).PermissionLevels {
		levels = append(levels, description.PermissionLevel)
	}
	assert.Equal(t, []iam.PermissionLevel{"CAN_MANAGE", "CAN_USE", "IS_OWNER", "CAN_MONITOR", "CAN_VIEW"}, levels)
}

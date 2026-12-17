package testserver

import (
	"net/http"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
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

// The cases under acceptance/sdkgo cover the paths that the commands of instance-pools,
// pipelines and warehouses send; these are the ones that no script reaches.
func TestPermissionsOfMissingObject(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")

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
			name:       "an instance pool that every workspace lists",
			objectType: "instance-pools",
			objectId:   TestDefaultInstancePoolId,
			token:      "dbapi123",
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
			name:        "a pipeline that doesn't exist, for an admin",
			objectType:  "pipelines",
			objectId:    "missing",
			token:       "dbapi123",
			wantStatus:  404,
			wantCode:    "RESOURCE_DOES_NOT_EXIST",
			wantMessage: "pipelines missing does not exist",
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

// The API keeps a deleted pipeline's ACL, so a bundle plan against it updates the
// pipeline's permissions instead of creating them.
func TestPermissionsOfDeletedPipeline(t *testing.T) {
	tests := []struct {
		name      string
		acl       string
		wantOwner string
	}{
		{
			name:      "with permissions that were set",
			acl:       `{"access_control_list": [{"user_name": "alpha@example.com", "permission_level": "IS_OWNER"}]}`,
			wantOwner: "alpha@example.com",
		},
		{
			name:      "with permissions that were never set",
			wantOwner: "tester@databricks.com",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace := NewFakeWorkspace("http://test", "dbapi123")
			pipelineId := createTestPipeline(t, workspace)
			if tc.acl != "" {
				set := workspace.SetPermissions(Request{
					Body:  []byte(tc.acl),
					Vars:  map[string]string{"object_type": "pipelines", "object_id": pipelineId},
					Token: "dbapi123",
				}).(Response)
				require.Equal(t, 0, set.StatusCode)
			}
			require.Equal(t, 0, workspace.PipelineDelete(pipelineId).StatusCode)

			get := permissionsRequest(workspace, http.MethodGet, "", "pipelines", pipelineId, "dbapi123")
			require.Equal(t, 0, get.StatusCode)
			assert.Equal(t, tc.wantOwner, aclOwner(get.Body.(iam.ObjectPermissions)))

			// A PATCH that names no owner keeps the one the pipeline had.
			patch := permissionsRequest(workspace, http.MethodPatch, "", "pipelines", pipelineId, "dbapi123")
			require.Equal(t, 0, patch.StatusCode)
			assert.Equal(t, tc.wantOwner, aclOwner(patch.Body.(iam.ObjectPermissions)))
		})
	}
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

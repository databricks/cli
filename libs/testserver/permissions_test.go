package testserver

import (
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// permissionsRequest sends a permissions request on an object to its handler.
func permissionsRequest(workspace *FakeWorkspace, method, prefix, objectType, objectId, token string) Response {
	body := `{"access_control_list": [{"group_name": "users", "permission_level": "CAN_MANAGE"}]}`
	return permissionsRequestWithBody(workspace, method, prefix, objectType, objectId, token, body)
}

// permissionsRequestWithBody sends a permissions request with the given body on an
// object to its handler.
func permissionsRequestWithBody(workspace *FakeWorkspace, method, prefix, objectType, objectId, token, body string) Response {
	req := Request{
		Body:  []byte(body),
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

// A request on a deleted pipeline's permissions gets the 404 of a pipeline that never
// existed, even when they were set before the delete.
func TestPermissionsOfDeletedPipeline(t *testing.T) {
	for _, setBeforeDelete := range []bool{false, true} {
		t.Run(fmt.Sprintf("set before delete: %t", setBeforeDelete), func(t *testing.T) {
			workspace := NewFakeWorkspace("http://test", "dbapi123")
			pipelineId := createTestPipeline(t, workspace)
			if setBeforeDelete {
				patch := permissionsRequest(workspace, http.MethodPatch, "", "pipelines", pipelineId, "dbapi123")
				require.Equal(t, 0, patch.StatusCode)
			}
			require.Equal(t, 0, MapDelete(workspace, workspace.Pipelines, pipelineId).StatusCode)

			for _, method := range []string{http.MethodGet, http.MethodPatch} {
				response := permissionsRequest(workspace, method, "", "pipelines", pipelineId, "dbapi123")
				assert.Equal(t, 404, response.StatusCode, method)
				assert.Equal(t, map[string]string{
					"error_code": "RESOURCE_DOES_NOT_EXIST",
					"message":    fmt.Sprintf("pipelines %s does not exist", pipelineId),
				}, response.Body, method)
			}
		})
	}
}

// createPipeline creates a pipeline with the given name and returns its ID.
func createPipeline(t *testing.T, workspace *FakeWorkspace, name string) string {
	response := workspace.PipelineCreate(Request{Body: []byte(`{"name": "` + name + `"}`)})
	require.Equal(t, 0, response.StatusCode)
	return response.Body.(pipelines.CreatePipelineResponse).PipelineId
}

// Until its permissions are set, a job or a pipeline lists its creator, a user or a
// service principal, as owner. A pipeline lists the admins entry after its owner, and
// after a PUT's entries too, in the PUT's own admins entry when it names one. A
// principal that a PATCH adds goes before a job's or a pipeline's admins entry.
func TestPermissionsNeverSet(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	isOwner := []iam.Permission{{
		PermissionLevel: "IS_OWNER",
		ForceSendFields: []string{"Inherited"},
	}}
	userOwner := iam.AccessControlResponse{
		UserName:       TestUser.UserName,
		DisplayName:    TestUser.UserName,
		AllPermissions: isOwner,
	}
	spOwner := iam.AccessControlResponse{
		ServicePrincipalName: TestUserSP.UserName,
		DisplayName:          TestUserSP.UserName,
		AllPermissions:       isOwner,
	}
	pipelineAdmins := iam.AccessControlResponse{
		GroupName: "admins",
		AllPermissions: []iam.Permission{{
			Inherited:           true,
			InheritedFromObject: []string{"/pipelines/"},
			PermissionLevel:     "CAN_MANAGE",
		}},
	}
	usersCanView := iam.AccessControlResponse{
		GroupName: "users",
		AllPermissions: []iam.Permission{{
			PermissionLevel: "CAN_VIEW",
			ForceSendFields: []string{"Inherited"},
		}},
	}

	spToken := ServicePrincipalTokenPrefix + "-token"
	spJob := workspace.JobsCreate(Request{Body: []byte(`{"name": "sp-job"}`), Token: spToken})
	require.Equal(t, 0, spJob.StatusCode)
	spPipeline := workspace.PipelineCreate(Request{Body: []byte(`{"name": "sp-pipeline"}`), Token: spToken})
	require.Equal(t, 0, spPipeline.StatusCode)
	setOwner := `{"user_name": "` + TestUser.UserName + `", "permission_level": "IS_OWNER"}`

	tests := []struct {
		name       string
		objectType string
		objectId   string
		// put and patch are the bodies of a PUT and a PATCH that the case sends, in that
		// order and before its GET, when set.
		put   string
		patch string
		want  []iam.AccessControlResponse
	}{
		{
			name:       "a job",
			objectType: "jobs",
			objectId:   strconv.FormatInt(createJob(t, workspace), 10),
			want:       append([]iam.AccessControlResponse{userOwner}, defaultPermissions("jobs")...),
		},
		{
			name:       "a pipeline",
			objectType: "pipelines",
			objectId:   createTestPipeline(t, workspace),
			want:       []iam.AccessControlResponse{userOwner, pipelineAdmins},
		},
		{
			name:       "a pipeline after a PUT",
			objectType: "pipelines",
			objectId:   createPipeline(t, workspace, "put"),
			put: `{"access_control_list": [` + setOwner +
				`, {"group_name": "users", "permission_level": "CAN_VIEW"}]}`,
			want: []iam.AccessControlResponse{userOwner, usersCanView, pipelineAdmins},
		},
		{
			name:       "a pipeline after a PUT that names admins",
			objectType: "pipelines",
			objectId:   createPipeline(t, workspace, "put-admins"),
			put: `{"access_control_list": [` + setOwner +
				`, {"group_name": "admins", "permission_level": "CAN_MANAGE"}]}`,
			want: []iam.AccessControlResponse{userOwner, {
				GroupName: "admins",
				AllPermissions: append([]iam.Permission{{
					PermissionLevel: "CAN_MANAGE",
					ForceSendFields: []string{"Inherited"},
				}}, pipelineAdmins.AllPermissions...),
			}},
		},
		{
			name:       "a pipeline after a PATCH",
			objectType: "pipelines",
			objectId:   createPipeline(t, workspace, "patch"),
			patch:      `{"access_control_list": [{"group_name": "users", "permission_level": "CAN_VIEW"}]}`,
			want:       []iam.AccessControlResponse{userOwner, usersCanView, pipelineAdmins},
		},
		{
			name:       "a job after a PUT and a PATCH",
			objectType: "jobs",
			objectId:   strconv.FormatInt(createJob(t, workspace), 10),
			put:        `{"access_control_list": [` + setOwner + `]}`,
			patch:      `{"access_control_list": [{"group_name": "users", "permission_level": "CAN_VIEW"}]}`,
			want: append([]iam.AccessControlResponse{userOwner, usersCanView},
				defaultPermissions("jobs")...),
		},
		{
			name:       "a service principal's job",
			objectType: "jobs",
			objectId:   strconv.FormatInt(spJob.Body.(jobs.CreateResponse).JobId, 10),
			want:       append([]iam.AccessControlResponse{spOwner}, defaultPermissions("jobs")...),
		},
		{
			name:       "a service principal's pipeline",
			objectType: "pipelines",
			objectId:   spPipeline.Body.(pipelines.CreatePipelineResponse).PipelineId,
			want:       []iam.AccessControlResponse{spOwner, pipelineAdmins},
		},
		{
			name:       "a job that doesn't exist",
			objectType: "jobs",
			objectId:   "404",
			want:       []iam.AccessControlResponse{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var update Response
			if tc.put != "" {
				update = permissionsRequestWithBody(workspace, http.MethodPut, "",
					tc.objectType, tc.objectId, "dbapi123", tc.put)
				require.Equal(t, 0, update.StatusCode)
			}
			if tc.patch != "" {
				update = permissionsRequestWithBody(workspace, http.MethodPatch, "",
					tc.objectType, tc.objectId, "dbapi123", tc.patch)
				require.Equal(t, 0, update.StatusCode)
			}
			if update.Body != nil {
				assert.Equal(t, tc.want, update.Body.(iam.ObjectPermissions).AccessControlList)
			}
			get := permissionsRequest(workspace, http.MethodGet, "", tc.objectType, tc.objectId, "dbapi123")
			require.Equal(t, 0, get.StatusCode)
			assert.Equal(t, tc.want, get.Body.(iam.ObjectPermissions).AccessControlList)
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

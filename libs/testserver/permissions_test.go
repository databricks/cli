package testserver

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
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
		{
			name:        "a pipeline that doesn't exist, for a guest",
			objectType:  "pipelines",
			objectId:    "missing",
			token:       GuestServicePrincipalTokenPrefix + "123",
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

// Until its permissions are set, a job or a pipeline lists its creator, a user or a
// service principal, as owner, and a PATCH starts from the ACL that GET lists.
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
	// The entry that permissionsRequest's PATCH adds.
	usersCanManage := iam.AccessControlResponse{
		GroupName: "users",
		AllPermissions: []iam.Permission{{
			PermissionLevel: "CAN_MANAGE",
			ForceSendFields: []string{"Inherited"},
		}},
	}

	spToken := ServicePrincipalTokenPrefix + "-token"
	spJob := workspace.JobsCreate(Request{Body: []byte(`{"name": "sp-job"}`), Token: spToken})
	require.Equal(t, 0, spJob.StatusCode)
	spPipeline := workspace.PipelineCreate(Request{Body: []byte(`{"name": "sp-pipeline"}`), Token: spToken})
	require.Equal(t, 0, spPipeline.StatusCode)

	tests := []struct {
		name       string
		objectType string
		objectId   string
		want       []iam.AccessControlResponse
		// patchFrom is the ACL that a PATCH starts from, when it isn't the one GET lists.
		patchFrom []iam.AccessControlResponse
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
			want:       []iam.AccessControlResponse{userOwner},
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
			want:       []iam.AccessControlResponse{spOwner},
		},
		{
			name:       "a job that doesn't exist",
			objectType: "jobs",
			objectId:   "404",
			want:       []iam.AccessControlResponse{},
			patchFrom:  defaultPermissions("jobs"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			get := permissionsRequest(workspace, http.MethodGet, "", tc.objectType, tc.objectId, "dbapi123")
			require.Equal(t, 0, get.StatusCode)
			acl := get.Body.(iam.ObjectPermissions).AccessControlList
			assert.Equal(t, tc.want, acl)

			patchFrom := tc.patchFrom
			if patchFrom == nil {
				patchFrom = acl
			}
			patch := permissionsRequest(workspace, http.MethodPatch, "", tc.objectType, tc.objectId, "dbapi123")
			require.Equal(t, 0, patch.StatusCode)
			assert.Equal(t, append(slices.Clone(patchFrom), usersCanManage), patch.Body.(iam.ObjectPermissions).AccessControlList)
		})
	}
}

// An app's grant on a job whose permissions were never set keeps the job's creator as
// owner and the admins' entry, and names the app's service principal by its application
// ID. Dogfood lists the app's entry first (read 2026-12-17); the test server appends it,
// as a PATCH does.
func TestPermissionsOfJobThatAnAppReferences(t *testing.T) {
	tests := []struct {
		name       string
		permission string
		want       iam.PermissionLevel
	}{
		{
			name:       "CAN_MANAGE_RUN",
			permission: "CAN_MANAGE_RUN",
			want:       "CAN_MANAGE_RUN",
		},
		{
			name:       "IS_OWNER, which grants CAN_MANAGE",
			permission: "IS_OWNER",
			want:       "CAN_MANAGE",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace := NewFakeWorkspace("http://test", "dbapi123")
			jobId := strconv.FormatInt(createJob(t, workspace), 10)

			app := workspace.AppsUpsert(Request{
				URL:  &url.URL{},
				Body: []byte(`{"name": "my-app", "resources": [{"name": "job", "job": {"id": "` + jobId + `", "permission": "` + tc.permission + `"}}]}`),
			}, "")
			require.Equal(t, 0, app.StatusCode)

			get := permissionsRequest(workspace, http.MethodGet, "", "jobs", jobId, "dbapi123")
			require.Equal(t, 0, get.StatusCode)
			assert.Equal(t, iam.ObjectPermissions{
				ObjectId:   "/jobs/" + jobId,
				ObjectType: "job",
				AccessControlList: []iam.AccessControlResponse{
					{
						UserName:    TestUser.UserName,
						DisplayName: TestUser.UserName,
						AllPermissions: []iam.Permission{{
							PermissionLevel: "IS_OWNER",
							ForceSendFields: []string{"Inherited"},
						}},
					},
					{
						GroupName: "admins",
						AllPermissions: []iam.Permission{{
							Inherited:           true,
							InheritedFromObject: []string{"/jobs/"},
							PermissionLevel:     "CAN_MANAGE",
						}},
					},
					{
						ServicePrincipalName: app.Body.(apps.App).ServicePrincipalClientId,
						DisplayName:          "app-my-app",
						AllPermissions: []iam.Permission{{
							PermissionLevel: tc.want,
							ForceSendFields: []string{"Inherited"},
						}},
					},
				},
			}, get.Body)
		})
	}
}

// An app's grant and a job permission that names the app's client ID, as a bundle's does,
// are one entry, so an app update replaces the PATCH's entry. The PATCH grants another
// level than the app, so that the result shows the update wrote the entry.
func TestPermissionsOfJobThatAnAppAndAPatchGrant(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	jobId := strconv.FormatInt(createJob(t, workspace), 10)
	body := []byte(`{"name": "my-app", "resources": [{"name": "job", "job": {"id": "` + jobId + `", "permission": "CAN_MANAGE_RUN"}}]}`)

	app := workspace.AppsUpsert(Request{URL: &url.URL{}, Body: body}, "")
	require.Equal(t, 0, app.StatusCode)
	clientId := app.Body.(apps.App).ServicePrincipalClientId

	patch := workspace.UpdatePermissions(Request{
		Body:  []byte(`{"access_control_list": [{"service_principal_name": "` + clientId + `", "permission_level": "CAN_VIEW"}]}`),
		Vars:  map[string]string{"object_type": "jobs", "object_id": jobId},
		Token: "dbapi123",
	}).(Response)
	require.Equal(t, 0, patch.StatusCode)

	update := workspace.AppsUpsert(Request{URL: &url.URL{}, Body: body}, "my-app")
	require.Equal(t, 0, update.StatusCode)

	get := permissionsRequest(workspace, http.MethodGet, "", "jobs", jobId, "dbapi123")
	require.Equal(t, 0, get.StatusCode)
	var servicePrincipals []iam.AccessControlResponse
	for _, acl := range get.Body.(iam.ObjectPermissions).AccessControlList {
		if acl.ServicePrincipalName != "" {
			servicePrincipals = append(servicePrincipals, acl)
		}
	}
	assert.Equal(t, []iam.AccessControlResponse{{
		ServicePrincipalName: clientId,
		DisplayName:          "app-my-app",
		AllPermissions: []iam.Permission{{
			PermissionLevel: "CAN_MANAGE_RUN",
			ForceSendFields: []string{"Inherited"},
		}},
	}}, servicePrincipals)
}

// A PUT or a PATCH of a job's permissions that names an app's service principal by its
// application ID shows the app's service principal name as the entry's display name, as
// dogfood does (read 2026-12-18), and keeps a user's name as the user's display name.
func TestPermissionsOfJobThatNameAnAppsServicePrincipal(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	app := workspace.AppsUpsert(Request{URL: &url.URL{}, Body: []byte(`{"name": "my-app"}`)}, "")
	require.Equal(t, 0, app.StatusCode)
	clientId := app.Body.(apps.App).ServicePrincipalClientId

	owner := iam.AccessControlResponse{
		UserName:    TestUser.UserName,
		DisplayName: TestUser.UserName,
		AllPermissions: []iam.Permission{{
			PermissionLevel: "IS_OWNER",
			ForceSendFields: []string{"Inherited"},
		}},
	}
	servicePrincipal := iam.AccessControlResponse{
		ServicePrincipalName: clientId,
		DisplayName:          "app-my-app",
		AllPermissions: []iam.Permission{{
			PermissionLevel: "CAN_MANAGE_RUN",
			ForceSendFields: []string{"Inherited"},
		}},
	}
	admins := defaultPermissions("jobs")[0]

	tests := []struct {
		name string
		send func(Request) any
		want []iam.AccessControlResponse
	}{
		{
			name: "PUT",
			send: workspace.SetPermissions,
			want: []iam.AccessControlResponse{owner, servicePrincipal, admins},
		},
		{
			// A PATCH appends the entry to the ACL of a job whose permissions were never set.
			name: "PATCH",
			send: workspace.UpdatePermissions,
			want: []iam.AccessControlResponse{owner, admins, servicePrincipal},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			jobId := strconv.FormatInt(createJob(t, workspace), 10)
			response := tc.send(Request{
				Body:  []byte(`{"access_control_list": [{"user_name": "` + TestUser.UserName + `", "permission_level": "IS_OWNER"}, {"service_principal_name": "` + clientId + `", "permission_level": "CAN_MANAGE_RUN"}]}`),
				Vars:  map[string]string{"object_type": "jobs", "object_id": jobId},
				Token: "dbapi123",
			}).(Response)
			require.Equal(t, 0, response.StatusCode)

			get := permissionsRequest(workspace, http.MethodGet, "", "jobs", jobId, "dbapi123")
			require.Equal(t, 0, get.StatusCode)
			assert.Equal(t, tc.want, get.Body.(iam.ObjectPermissions).AccessControlList)
		})
	}
}

// A group's entry gets no display name, even from an app whose masked update cleared its
// service principal's application ID.
func TestPermissionsOfJobThatNameAGroup(t *testing.T) {
	workspace := NewFakeWorkspace("http://test", "dbapi123")
	app := workspace.AppsUpsert(Request{URL: &url.URL{}, Body: []byte(`{"name": "my-app"}`)}, "")
	require.Equal(t, 0, app.StatusCode)
	update := workspace.AppsCreateUpdate(Request{
		Body: []byte(`{"app": {"name": "my-app"}, "update_mask": "service_principal_client_id"}`),
	}, "my-app")
	require.Equal(t, 0, update.StatusCode)
	require.Empty(t, workspace.Apps["my-app"].ServicePrincipalClientId)

	jobId := strconv.FormatInt(createJob(t, workspace), 10)
	patch := permissionsRequest(workspace, http.MethodPatch, "", "jobs", jobId, "dbapi123")
	require.Equal(t, 0, patch.StatusCode)

	get := permissionsRequest(workspace, http.MethodGet, "", "jobs", jobId, "dbapi123")
	require.Equal(t, 0, get.StatusCode)
	assert.Equal(t, []iam.AccessControlResponse{
		{
			UserName:    TestUser.UserName,
			DisplayName: TestUser.UserName,
			AllPermissions: []iam.Permission{{
				PermissionLevel: "IS_OWNER",
				ForceSendFields: []string{"Inherited"},
			}},
		},
		defaultPermissions("jobs")[0],
		{
			GroupName: "users",
			AllPermissions: []iam.Permission{{
				PermissionLevel: "CAN_MANAGE",
				ForceSendFields: []string{"Inherited"},
			}},
		},
	}, get.Body.(iam.ObjectPermissions).AccessControlList)
}

// The API's Manage check refuses a guest's GET, PUT and PATCH on a pipeline that it can't
// manage, and lets a guest that may manage it through.
func TestPermissionsOfPipelineForGuest(t *testing.T) {
	const admin = UserNameTokenPrefix + "123"
	const guest = GuestServicePrincipalTokenPrefix + "123"
	guestName := TestUserSP.UserName

	tests := []struct {
		name       string
		creator    string
		acl        string
		wantDenied bool
	}{
		{
			name:       "a pipeline that another user created",
			creator:    admin,
			wantDenied: true,
		},
		{
			name:    "a pipeline that the guest created",
			creator: guest,
		},
		{
			name:       "a pipeline that the guest created and whose owner is another user",
			creator:    guest,
			acl:        `[{"user_name": "alpha@example.com", "permission_level": "IS_OWNER"}]`,
			wantDenied: true,
		},
		{
			name:       "an entry that lets the guest view the pipeline",
			creator:    admin,
			acl:        `[{"user_name": "alpha@example.com", "permission_level": "IS_OWNER"}, {"service_principal_name": "` + guestName + `", "permission_level": "CAN_VIEW"}]`,
			wantDenied: true,
		},
		{
			name:    "an entry that lets the guest manage the pipeline",
			creator: admin,
			acl:     `[{"user_name": "alpha@example.com", "permission_level": "IS_OWNER"}, {"service_principal_name": "` + guestName + `", "permission_level": "CAN_MANAGE"}]`,
		},
		{
			name:    "an entry that makes the guest the owner",
			creator: admin,
			acl:     `[{"service_principal_name": "` + guestName + `", "permission_level": "IS_OWNER"}]`,
		},
	}
	for _, tc := range tests {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch} {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				workspace := NewFakeWorkspace("http://test", admin)
				created := workspace.PipelineCreate(Request{Body: []byte(`{"name": "p"}`), Token: tc.creator})
				require.Equal(t, 0, created.StatusCode)
				pipelineId := created.Body.(pipelines.CreatePipelineResponse).PipelineId
				if tc.acl != "" {
					set := workspace.SetPermissions(Request{
						Body:  []byte(`{"access_control_list": ` + tc.acl + `}`),
						Vars:  map[string]string{"object_type": "pipelines", "object_id": pipelineId},
						Token: admin,
					})
					require.Equal(t, 0, set.(Response).StatusCode)
				}

				response := permissionsRequest(workspace, method, "", "pipelines", pipelineId, guest)
				if !tc.wantDenied {
					// Past the Manage check, a PUT of permissionsRequest's ACL, which names no
					// owner, fails the owner rule of pipelines.
					wantStatus := 0
					if method == http.MethodPut {
						wantStatus = 400
					}
					assert.Equal(t, wantStatus, response.StatusCode)
					return
				}
				assert.Equal(t, 403, response.StatusCode)
				body, ok := response.Body.(map[string]string)
				require.True(t, ok)
				assert.Equal(t, "PERMISSION_DENIED", body["error_code"])
				assert.Equal(t, guestName+" does not have Manage permissions on Pipeline with ID: "+pipelineId+". Please contact the owner or an administrator for access.", body["message"])
			})
		}
	}
}

// guestEntry returns an ACL entry of a permissions request that gives the guest a level.
func guestEntry(level string) string {
	return `{"service_principal_name": "` + TestUserSP.UserName + `", "permission_level": "` + level + `"}`
}

// A guest's permissions requests on a job and its delete of the job need Manage, while its
// get of the job passes any level in its own entry of the job's ACL.
func TestJobAccessForGuest(t *testing.T) {
	const admin = UserNameTokenPrefix + "123"
	const guest = GuestServicePrincipalTokenPrefix + "123"
	guestName := TestUserSP.UserName
	otherOwner := `{"user_name": "alpha@example.com", "permission_level": "IS_OWNER"}`

	tests := []struct {
		name      string
		creator   string
		acl       string
		canView   bool
		canManage bool
	}{
		{
			name:    "a job that another user created",
			creator: admin,
		},
		{
			name:    "an entry that lets the guest view the job",
			creator: admin,
			acl:     `[` + otherOwner + `, ` + guestEntry("CAN_VIEW") + `]`,
			canView: true,
		},
		{
			name:    "an entry that lets the guest run the job",
			creator: admin,
			acl:     `[` + otherOwner + `, ` + guestEntry("CAN_MANAGE_RUN") + `]`,
			canView: true,
		},
		{
			name:      "an entry that lets the guest manage the job",
			creator:   admin,
			acl:       `[` + otherOwner + `, ` + guestEntry("CAN_MANAGE") + `]`,
			canView:   true,
			canManage: true,
		},
		{
			name:      "an entry that makes the guest the owner",
			creator:   admin,
			acl:       `[` + guestEntry("IS_OWNER") + `]`,
			canView:   true,
			canManage: true,
		},
		{
			name:      "a job that the guest created",
			creator:   guest,
			canView:   true,
			canManage: true,
		},
		{
			name:    "a job that the guest created and whose owner is another user",
			creator: guest,
			acl:     `[` + otherOwner + `]`,
		},
	}
	for _, tc := range tests {
		for _, route := range []string{http.MethodGet, http.MethodPut, http.MethodPatch, "jobs/get", "jobs/delete"} {
			t.Run(tc.name+"/"+route, func(t *testing.T) {
				workspace := NewFakeWorkspace("http://test", admin)
				created := workspace.JobsCreate(Request{Body: []byte(`{"name": "j"}`), Token: tc.creator})
				require.Equal(t, 0, created.StatusCode)
				jobId := created.Body.(jobs.CreateResponse).JobId
				objectId := strconv.FormatInt(jobId, 10)
				if tc.acl != "" {
					set := workspace.SetPermissions(Request{
						Body:  []byte(`{"access_control_list": ` + tc.acl + `}`),
						Vars:  map[string]string{"object_type": "jobs", "object_id": objectId},
						Token: admin,
					})
					require.Equal(t, 0, set.(Response).StatusCode)
				}

				var response Response
				var allowed bool
				var wantMessage string
				switch route {
				case "jobs/get":
					response = workspace.JobsGet(Request{URL: &url.URL{RawQuery: "job_id=" + objectId}, Token: guest})
					allowed = tc.canView
					wantMessage = "User " + guestName + " does not have View or Admin or Manage Run or Owner permissions on job " + objectId
				case "jobs/delete":
					response = workspace.JobsDelete(Request{Token: guest}, jobId)
					allowed = tc.canManage
					wantMessage = "User " + guestName + " does not have Admin or Owner permissions on job " + objectId
					_, exists := workspace.Jobs[jobId]
					assert.Equal(t, !allowed, exists)
				default:
					response = permissionsRequest(workspace, route, "", "jobs", objectId, guest)
					allowed = tc.canManage
					wantMessage = guestName + " does not have Manage permissions on Job with ID: ElasticJobId(" + objectId + "). Please contact the owner or an administrator for access."
				}
				if allowed {
					// Past the Manage check, a PUT of permissionsRequest's ACL, which names no
					// owner, fails the owner rule of jobs.
					wantStatus := 0
					if route == http.MethodPut {
						wantStatus = 400
					}
					assert.Equal(t, wantStatus, response.StatusCode)
					return
				}
				assert.Equal(t, 403, response.StatusCode)
				body, ok := response.Body.(map[string]string)
				require.True(t, ok)
				assert.Equal(t, "PERMISSION_DENIED", body["error_code"])
				assert.Equal(t, wantMessage, body["message"])
			})
		}
	}
}

// A job ID with a leading zero names the same job, so once an owner is set through either
// spelling, the job's creator gets no access through the other.
func TestJobPermissionsForGuestByPaddedId(t *testing.T) {
	const admin = UserNameTokenPrefix + "123"
	const guest = GuestServicePrincipalTokenPrefix + "123"

	tests := []struct {
		setPrefix     string
		requestPrefix string
	}{
		{
			requestPrefix: "0",
		},
		{
			setPrefix: "0",
		},
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch} {
		for _, tc := range tests {
			t.Run(method+"/set as "+tc.setPrefix+"id, requested as "+tc.requestPrefix+"id", func(t *testing.T) {
				workspace := NewFakeWorkspace("http://test", admin)
				created := workspace.JobsCreate(Request{Body: []byte(`{"name": "j"}`), Token: guest})
				require.Equal(t, 0, created.StatusCode)
				objectId := strconv.FormatInt(created.Body.(jobs.CreateResponse).JobId, 10)
				set := workspace.SetPermissions(Request{
					Body:  []byte(`{"access_control_list": [{"user_name": "alpha@example.com", "permission_level": "IS_OWNER"}]}`),
					Vars:  map[string]string{"object_type": "jobs", "object_id": tc.setPrefix + objectId},
					Token: admin,
				})
				require.Equal(t, 0, set.(Response).StatusCode)

				response := permissionsRequest(workspace, method, "", "jobs", tc.requestPrefix+objectId, guest)
				assert.Equal(t, 403, response.StatusCode)
			})
		}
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

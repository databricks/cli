package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// source: https://github.com/databricks/terraform-provider-databricks/blob/main/permissions/permission_definitions.go

var requestObjectTypeToObjectType = map[string]string{
	"cluster-policies":        "cluster-policy",
	"instance-pools":          "instance-pool",
	"clusters":                "cluster",
	"pipelines":               "pipelines",
	"jobs":                    "job",
	"notebooks":               "notebook",
	"directories":             "directory",
	"files":                   "file",
	"repos":                   "repo",
	"authorization":           "tokens", // maps to both "tokens" and "passwords"; see permissionsObjectType
	"sql/warehouses":          "warehouses",
	"dbsql-dashboards":        "dashboard",
	"sql/alerts":              "alert",
	"sql/queries":             "query",
	"dashboards":              "dashboard",
	"genie":                   "genie-space",
	"experiments":             "mlflowExperiment",
	"registered-models":       "registered-model",
	"serving-endpoints":       "serving-endpoint",
	"vector-search-endpoints": "vector-search-endpoints",
	"apps":                    "apps",
	"database-instances":      "database-instances",
	"database-projects":       "database-projects",
	"alertsv2":                "alertv2",
	"zero-ops-agents":         "zero-ops-agent",
}

// permissionsRequestObjectType returns the request object type that a permissions
// request's path names. The Warehouses API's permission methods name a warehouse
// "warehouses", which the API reads as "sql/warehouses", the type that its object_id
// names (verified against the backend).
func permissionsRequestObjectType(req Request) string {
	requestObjectType := req.Vars["object_type"]
	if prefix := req.Vars["prefix"]; prefix != "" {
		requestObjectType = prefix + "/" + requestObjectType
	}
	if requestObjectType == "warehouses" {
		return "sql/warehouses"
	}
	return requestObjectType
}

// permissionsObjectId returns the ID of a permissions request's object as the object's key in
// Permissions names it. A job's ID is a number, so a spelling with leading zeros names the
// same job; the backend's answer for one was not read.
func permissionsObjectId(requestObjectType, objectId string) string {
	if requestObjectType == "jobs" {
		if jobId, err := strconv.ParseInt(objectId, 10, 64); err == nil {
			return strconv.FormatInt(jobId, 10)
		}
	}
	return objectId
}

// permissionsObjectType returns the object type of a permissions request's object, or ""
// for an unknown one. The ID of an authorization object, tokens or passwords, is its type;
// without an ID, the caller's check for a missing ID answers.
func permissionsObjectType(requestObjectType, objectId string) string {
	if requestObjectType == "authorization" && objectId != "" {
		if objectId == "tokens" || objectId == "passwords" {
			return objectId
		}
		return ""
	}
	return requestObjectTypeToObjectType[requestObjectType]
}

// permissionLevelsByObjectType lists the permission levels of each object type that
// GetPermissionLevels models. Clusters, jobs and tokens list them as dogfood does
// (reported 2026-12-15), and so do instance pools and warehouses (read 2026-12-16).
// That gives clusters CAN_VIEW, a level that the SDK's ClusterPermissionLevel lacks.
var permissionLevelsByObjectType = map[string][]iam.PermissionLevel{
	"cluster":        {"CAN_MANAGE", "CAN_RESTART", "CAN_ATTACH_TO", "CAN_VIEW"},
	"cluster-policy": {"CAN_USE"},
	"directory":      {"CAN_READ", "CAN_RUN", "CAN_EDIT", "CAN_MANAGE"},
	"instance-pool":  {"CAN_MANAGE", "CAN_ATTACH_TO"},
	"job":            {"CAN_VIEW", "CAN_MANAGE_RUN", "CAN_MANAGE", "IS_OWNER"},
	"passwords":      {"CAN_USE"},
	"pipelines":      {"CAN_VIEW", "CAN_RUN", "CAN_MANAGE", "IS_OWNER"},
	"tokens":         {"CAN_MANAGE", "CAN_USE"},
	"warehouses":     {"CAN_MANAGE", "CAN_USE", "IS_OWNER", "CAN_MONITOR", "CAN_VIEW"},
}

// aclPrincipalKey returns a unique key identifying the principal in an ACL entry.
func aclPrincipalKey(acl iam.AccessControlResponse) string {
	switch {
	case acl.UserName != "":
		return "user:" + acl.UserName
	case acl.GroupName != "":
		return "group:" + acl.GroupName
	case acl.ServicePrincipalName != "":
		return "sp:" + acl.ServicePrincipalName
	default:
		return ""
	}
}

// upsertACL adds or replaces an ACL entry by principal key.
// Entries with no principal key are ignored.
func upsertACL(perms *iam.ObjectPermissions, entry iam.AccessControlResponse) {
	key := aclPrincipalKey(entry)
	if key == "" {
		return
	}
	for i, acl := range perms.AccessControlList {
		if aclPrincipalKey(acl) == key {
			perms.AccessControlList[i] = entry
			return
		}
	}
	perms.AccessControlList = append(perms.AccessControlList, entry)
}

// upsertPermission adds or replaces an ACL entry on the given object. An object whose
// permissions were never set starts from its neverSetACL, as a PATCH does. Must be called
// with s.mu held.
func (s *FakeWorkspace) upsertPermission(requestObjectType, objectId string, entry iam.AccessControlResponse) {
	update := permissionsUpdate{
		requestObjectType: requestObjectType,
		objectId:          objectId,
		objectType:        permissionsObjectType(requestObjectType, objectId),
	}
	perms := s.permissions(update)
	upsertACL(&perms, entry)
	s.Permissions[update.objectKey()] = perms
}

// principalPermissions returns the permissions in a principal's own entries of an ACL. The
// entries of groups don't count.
func principalPermissions(perms iam.ObjectPermissions, principal string) []iam.Permission {
	var permissions []iam.Permission
	for _, acl := range perms.AccessControlList {
		if acl.UserName == principal || acl.ServicePrincipalName == principal {
			permissions = append(permissions, acl.AllPermissions...)
		}
	}
	return permissions
}

// guestCanViewJob reports whether a guest may get a job: with any level in its own entry of
// the job's ACL, or as its owner. The API's 403 names every level of a job: View, Admin,
// Manage Run and Owner. Call with s.mu held.
func (s *FakeWorkspace) guestCanViewJob(jobId int64, principal string) bool {
	objectId := strconv.FormatInt(jobId, 10)
	return len(principalPermissions(s.Permissions["/jobs/"+objectId], principal)) > 0 || s.objectOwner("jobs", objectId) == principal
}

// guestCanManage reports whether a guest may manage a job or a pipeline: with CAN_MANAGE in
// its own entry of the object's ACL, or as its owner. Call with s.mu held.
func (s *FakeWorkspace) guestCanManage(requestObjectType, objectId, principal string) bool {
	for _, permission := range principalPermissions(s.Permissions["/"+requestObjectType+"/"+objectId], principal) {
		if permission.PermissionLevel == "CAN_MANAGE" {
			return true
		}
	}
	return s.objectOwner(requestObjectType, objectId) == principal
}

// objectOwner returns the principal with IS_OWNER in the ACL of a job or a pipeline or, while
// no owner was set explicitly, its creator. Call with s.mu held.
func (s *FakeWorkspace) objectOwner(requestObjectType, objectId string) string {
	return cmp.Or(aclOwner(s.Permissions["/"+requestObjectType+"/"+objectId]), s.objectCreator(requestObjectType, objectId))
}

// objectCreator returns the creator of a job or a pipeline, or "" for one that doesn't exist.
// Call with s.mu held.
func (s *FakeWorkspace) objectCreator(requestObjectType, objectId string) string {
	switch requestObjectType {
	case "jobs":
		if jobId, err := strconv.ParseInt(objectId, 10, 64); err == nil {
			return s.Jobs[jobId].CreatorUserName
		}
	case "pipelines":
		return s.Pipelines[objectId].CreatorUserName
	}
	return ""
}

// aclOwner returns the principal with IS_OWNER in an ACL, if any.
func aclOwner(perms iam.ObjectPermissions) string {
	for _, acl := range perms.AccessControlList {
		for _, p := range acl.AllPermissions {
			if p.PermissionLevel == "IS_OWNER" {
				return cmp.Or(acl.UserName, acl.ServicePrincipalName)
			}
		}
	}
	return ""
}

// GetPermissions retrieves permissions for a given object type and ID
func (s *FakeWorkspace) GetPermissions(req Request) any {
	defer s.LockUnlock()()

	requestObjectType := permissionsRequestObjectType(req)
	objectId := permissionsObjectId(requestObjectType, req.Vars["object_id"])

	if requestObjectType == "" {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "object_type is required"},
		}
	}

	objectType := permissionsObjectType(requestObjectType, objectId)
	if objectType == "" {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "request_object_type is not recognized: " + requestObjectType},
		}
	}

	if objectId == "" {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "object_id is required"},
		}
	}

	if errResponse := s.permissionsObjectMissing(requestObjectType, objectId); errResponse != nil {
		return *errResponse
	}
	if errResponse := s.permissionsDenied(requestObjectType, objectId, req.Token); errResponse != nil {
		return *errResponse
	}

	responseObjectID := fmt.Sprintf("/%s/%s", requestObjectType, objectId)

	// V2 permissions APIs cascade-delete ACLs with the parent, so the cloud
	// returns 404 once the parent is gone. Other types fall through to the
	// "empty ACL on miss" branch below, which is close enough for V1 APIs that
	// retain ACL data after delete via async/soft delete. A type whose GET, PUT
	// and PATCH all fail on a missing object, such as a job, goes in
	// permissionsObjectMissing; permissionsParentExists covers types where only
	// GET fails.
	if !s.permissionsParentExists(requestObjectType, objectId) {
		if requestObjectType == "zero-ops-agents" {
			return Response{
				StatusCode: 403,
				Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "Cannot read agent permissions"},
			}
		}
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("%s %s not found.", requestObjectType, objectId)},
		}
	}

	permissions, exists := s.Permissions[responseObjectID]

	if !exists {
		// A job or a pipeline whose permissions were never set lists the ACL that a PATCH
		// starts from. Dogfood lists the same (read 2026-12-17). Other objects, which
		// have no creator, list an empty ACL, while a PATCH of them starts from the type's
		// default entries.
		permissions = iam.ObjectPermissions{
			ObjectId:          responseObjectID,
			ObjectType:        objectType,
			AccessControlList: []iam.AccessControlResponse{},
		}
		if s.creatorOwner(requestObjectType, objectId) != nil {
			permissions.AccessControlList = s.neverSetACL(requestObjectType, objectId)
		}
	}

	return Response{
		Body: permissions,
	}
}

// permissionsParentExists reports whether the parent object backing a
// permissions request exists in workspace state. Returns true for resource
// types without a parent-existence check wired up; V1 resources rely on
// that fallback to keep their "empty ACL on miss" behavior.
func (s *FakeWorkspace) permissionsParentExists(requestObjectType, objectId string) bool {
	switch requestObjectType {
	case "zero-ops-agents":
		_, exists := s.ZeroOpsAgents[objectId]
		return exists
	case "vector-search-endpoints":
		for _, ep := range s.VectorSearchEndpoints {
			if ep.Id == objectId {
				return true
			}
		}
		return false
	}
	return true
}

// permissionsObjectMissing returns the API's 404 for a permissions request on an
// instance pool, a warehouse, a pipeline or a job that doesn't exist, for any caller, and
// nil otherwise. That was verified against the backend only as a user who isn't an admin;
// an admin and a service principal are assumed to get the same 404. A request on a
// deleted pipeline or job gets the same 404, even when its permissions were set, and one
// on a job ID that isn't a number gets the API's 400. Call with s.mu held.
func (s *FakeWorkspace) permissionsObjectMissing(requestObjectType, objectId string) *Response {
	var message string
	switch requestObjectType {
	case "jobs":
		jobId, err := strconv.ParseInt(objectId, 10, 64)
		if err != nil {
			response := apiError(400, "INVALID_PARAMETER_VALUE", "Job ID is invalid")
			return &response
		}
		if _, ok := s.Jobs[jobId]; ok {
			return nil
		}
		message = fmt.Sprintf("job %s does not exist", objectId)
	case "instance-pools":
		if s.instancePoolExists(objectId) {
			return nil
		}
		message = fmt.Sprintf("instance-pool %s does not exist", objectId)
	case "sql/warehouses":
		if _, ok := s.SqlWarehouses[objectId]; ok {
			return nil
		}
		// The API names a warehouse by its former name, a SQL endpoint.
		message = fmt.Sprintf("endpoints %s does not exist", objectId)
	case "pipelines":
		if _, ok := s.Pipelines[objectId]; ok {
			return nil
		}
		message = fmt.Sprintf("pipelines %s does not exist", objectId)
	default:
		return nil
	}
	return &Response{
		StatusCode: 404,
		Body:       map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": message},
	}
}

// permissionsDenied returns the API's 403 for a guest's permissions request on a job or a
// pipeline that it can't manage, and nil otherwise. A level that lets the guest view or run
// the object doesn't pass it (verified against the backend for pipelines, and taken for
// jobs, whose permissions the same API serves). A primary identity that is a service
// principal has the guest's name, so the guest passes as the creator of its objects. Call
// with s.mu held, after permissionsObjectMissing.
func (s *FakeWorkspace) permissionsDenied(requestObjectType, objectId, token string) *Response {
	if !isGuestToken(token) {
		return nil
	}
	principal := userForToken(token).UserName
	var resp Response
	switch requestObjectType {
	case "jobs":
		// permissionsObjectMissing has answered an ID that isn't a number.
		jobId, _ := strconv.ParseInt(objectId, 10, 64)
		if s.guestCanManage(requestObjectType, objectId, principal) {
			return nil
		}
		resp = jobManagePermissionDenied(principal, jobId)
	case "pipelines":
		if s.guestCanManage(requestObjectType, objectId, principal) {
			return nil
		}
		resp = apiError(403, permissionDeniedErrorCode,
			fmt.Sprintf("%s does not have Manage permissions on Pipeline with ID: %s. Please contact the owner or an administrator for access.", principal, objectId))
	default:
		return nil
	}
	return &resp
}

// permissionsUpdate is a parsed PUT or PATCH request on an object's permissions.
type permissionsUpdate struct {
	requestObjectType string
	objectId          string
	objectType        string
	request           iam.UpdateObjectPermissions
}

// objectKey is the object's key in Permissions, which is also its object_id.
func (u permissionsUpdate) objectKey() string {
	return fmt.Sprintf("/%s/%s", u.requestObjectType, u.objectId)
}

// permissions returns the object's stored permissions or, for an object whose
// permissions were never set, its neverSetACL. Call with s.mu held.
func (s *FakeWorkspace) permissions(u permissionsUpdate) iam.ObjectPermissions {
	existing, exists := s.Permissions[u.objectKey()]
	if !exists {
		existing = iam.ObjectPermissions{
			ObjectId:          u.objectKey(),
			ObjectType:        u.objectType,
			AccessControlList: s.neverSetACL(u.requestObjectType, u.objectId),
		}
	}
	return existing
}

// parsePermissionsUpdate parses and validates a PUT or PATCH request on an object's
// permissions.
func parsePermissionsUpdate(req Request) (permissionsUpdate, *Response) {
	update := permissionsUpdate{requestObjectType: permissionsRequestObjectType(req)}
	update.objectId = permissionsObjectId(update.requestObjectType, req.Vars["object_id"])

	if update.requestObjectType == "" {
		return update, &Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "request_object_type is required"},
		}
	}

	update.objectType = permissionsObjectType(update.requestObjectType, update.objectId)
	if update.objectType == "" {
		return update, &Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "request_object_type is not recognized: " + update.requestObjectType},
		}
	}

	if update.objectId == "" {
		return update, &Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "object_id is required"},
		}
	}

	if err := json.Unmarshal(req.Body, &update.request); err != nil {
		return update, &Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse permissions update: %s", err)},
		}
	}

	// The real API rejects an entry that names no user, group or service principal.
	for _, acl := range update.request.AccessControlList {
		if acl.UserName == "" && acl.GroupName == "" && acl.ServicePrincipalName == "" {
			resp := apiError(400, "INVALID_PARAMETER_VALUE", "Principal name not defined")
			return update, &resp
		}
	}

	// Cluster policies only support CAN_USE; the real API rejects other levels
	// with this exact message. Model it so deploys fail the same way on cloud.
	if update.requestObjectType == "cluster-policies" {
		for _, acl := range update.request.AccessControlList {
			if acl.PermissionLevel != "" && acl.PermissionLevel != "CAN_USE" {
				resp := apiError(400, "INVALID_PARAMETER_VALUE",
					fmt.Sprintf("Unknown Cluster Policy Permission Level: %s", acl.PermissionLevel))
				return update, &resp
			}
		}
	}
	return update, nil
}

// aclResponse converts an ACL entry of a request to the entry that the API returns. The
// permissions API returns service principal grants under service_principal_name.
// Call with s.mu held.
func (s *FakeWorkspace) aclResponse(acl iam.AccessControlRequest) iam.AccessControlResponse {
	acl.UserName, acl.ServicePrincipalName = iamutil.NormalizePrincipal(acl.UserName, acl.ServicePrincipalName)
	display := acl.UserName
	if display == "" {
		display = s.servicePrincipalDisplayName(acl.ServicePrincipalName)
	}

	response := iam.AccessControlResponse{
		UserName:             acl.UserName,
		GroupName:            acl.GroupName,
		ServicePrincipalName: acl.ServicePrincipalName,
		DisplayName:          display,
	}

	if acl.PermissionLevel != "" {
		response.AllPermissions = []iam.Permission{{
			Inherited:       false,
			PermissionLevel: acl.PermissionLevel,
			ForceSendFields: []string{"Inherited"},
		}}
	}
	return response
}

// deletedPrincipalResponse rejects a request that grants permissions to a deleted
// service principal, which the API answers with 404 and the principal's name.
func (s *FakeWorkspace) deletedPrincipalResponse(update permissionsUpdate) *Response {
	for _, acl := range update.request.AccessControlList {
		_, principal := iamutil.NormalizePrincipal(acl.UserName, acl.ServicePrincipalName)
		if s.deletedPrincipalApps[principal] {
			return &Response{StatusCode: 404, Body: map[string]string{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Principal: %s does not exist", principal),
			}}
		}
	}
	return nil
}

// servicePrincipalDisplayName returns the display name of the service principal with the
// given application ID: its app's service principal name, as dogfood shows it on a job
// permission that a PUT or a PATCH sets (read 2026-12-18), or the application ID of one
// that no app has. Other objects' permissions were not read and are assumed to show it
// the same way. Call with s.mu held.
func (s *FakeWorkspace) servicePrincipalDisplayName(applicationId string) string {
	for _, app := range s.Apps {
		if app.ServicePrincipalClientId == applicationId {
			return app.ServicePrincipalName
		}
	}
	return applicationId
}

func (s *FakeWorkspace) SetPermissions(req Request) any {
	defer s.LockUnlock()()

	update, errResponse := parsePermissionsUpdate(req)
	if errResponse != nil {
		return *errResponse
	}
	if errResponse := s.permissionsObjectMissing(update.requestObjectType, update.objectId); errResponse != nil {
		return *errResponse
	}
	if errResponse := s.permissionsDenied(update.requestObjectType, update.objectId, req.Token); errResponse != nil {
		return *errResponse
	}
	requestObjectType := update.requestObjectType
	responseObjectID := update.objectKey()
	existingPermissions := s.permissions(update)

	if errResponse := s.deletedPrincipalResponse(update); errResponse != nil {
		return *errResponse
	}

	// Replace the ACL with the request's.
	existingPermissions.AccessControlList = nil
	for _, acl := range update.request.AccessControlList {
		upsertACL(&existingPermissions, s.aclResponse(acl))
	}
	addDefaultPermissions(&existingPermissions, requestObjectType)

	if errResponse := s.checkOwners(update, existingPermissions, req.Token, 1); errResponse != nil {
		return *errResponse
	}

	s.Permissions[responseObjectID] = existingPermissions

	return Response{
		Body: s.permissionsResponse(update, existingPermissions),
	}
}

// defaultPermissions returns the entries that an object of the request type has besides
// the ones that a PUT sets, which a PUT adds and which a PATCH of an object whose
// permissions were never set starts from.
func defaultPermissions(requestObjectType string) []iam.AccessControlResponse {
	switch requestObjectType {
	// Apply cloud environment fixups - better match cloud env
	// Dogfood lists a pipeline's admins entry after a GET of permissions that were never
	// set and after a PUT or a PATCH (read 2026-12-17), as it does a job's.
	case "jobs", "pipelines":
		return []iam.AccessControlResponse{{
			AllPermissions: []iam.Permission{
				{
					Inherited:           true,
					InheritedFromObject: []string{"/" + requestObjectType + "/"},
					PermissionLevel:     "CAN_MANAGE",
				},
			},
			GroupName: "admins",
		}}

	// Add default ACLs for alertsv2 to match cloud environment
	case "alertsv2":
		return []iam.AccessControlResponse{{
			AllPermissions: []iam.Permission{
				{
					Inherited:           true,
					InheritedFromObject: []string{"/directories/4454031293888593"},
					PermissionLevel:     "CAN_MANAGE",
				},
			},
			UserName:    "shreyas.goenka@databricks.com",
			DisplayName: "shreyas.goenka@databricks.com",
		}, {
			AllPermissions: []iam.Permission{
				{
					Inherited:           true,
					InheritedFromObject: []string{"/directories/"},
					PermissionLevel:     "CAN_MANAGE",
				},
			},
			GroupName: "admins",
		}}
	}
	return nil
}

// addDefaultPermissions adds the request type's default entries to the ACL that a PUT
// sets. A principal that the PUT names keeps one entry, its direct permission followed by
// the inherited ones, as dogfood lists a job's and a pipeline's admins (read 2026-12-17).
// Dogfood listed that merged admins entry before the owner, while this keeps the PUT's
// order. An alert's default entries are assumed to merge the same way, which wasn't read.
func addDefaultPermissions(perms *iam.ObjectPermissions, requestObjectType string) {
	acl := perms.AccessControlList
	for _, entry := range defaultPermissions(requestObjectType) {
		i := slices.IndexFunc(acl, func(existing iam.AccessControlResponse) bool {
			return aclPrincipalKey(existing) == aclPrincipalKey(entry)
		})
		if i < 0 {
			acl = append(acl, entry)
			continue
		}
		acl[i].AllPermissions = append(acl[i].AllPermissions, entry.AllPermissions...)
	}
	perms.AccessControlList = acl
}

// permissionsResponse is the response of a PUT or a PATCH that stored the given
// permissions. Call with s.mu held.
func (s *FakeWorkspace) permissionsResponse(update permissionsUpdate, stored iam.ObjectPermissions) iam.ObjectPermissions {
	// A directory under /Workspace/Users/<owner> grants the owner CAN_MANAGE
	// (inherited), mirroring real workspaces where a user manages everything in their
	// home folder. This holds regardless of what the request configured for them, so
	// it overrides any lower level. SetPermissions replaces the direct ACL but this
	// inherited access persists, so we add it to the response (not the stored value).
	response := stored
	if update.requestObjectType == "directories" {
		if owner := s.directoryHomeOwner(update.objectId); owner != "" {
			response.AccessControlList = slices.Clone(stored.AccessControlList)
			user, sp := iamutil.NormalizePrincipal(owner, "")
			upsertACL(&response, iam.AccessControlResponse{
				UserName:             user,
				ServicePrincipalName: sp,
				AllPermissions:       []iam.Permission{{PermissionLevel: "CAN_MANAGE", Inherited: true}},
			})
		}
	}
	return response
}

// checkOwners applies the owner rules of jobs and pipelines to the ACL that a PUT or a
// PATCH would store, which needs at least minOwners owners. A PATCH can't take away the
// owner of the ACL that it starts from, and passes 0 only when that ACL has none. Call
// with s.mu held.
func (s *FakeWorkspace) checkOwners(update permissionsUpdate, permissions iam.ObjectPermissions, token string, minOwners int) *Response {
	// Jobs and pipelines require exactly one owner. The real Permissions API rejects
	// a PUT with zero owners OR more than one owner (verified against the backend);
	// both cases return "The <type> must have exactly one owner."
	ownerNoun := map[string]string{"jobs": "job", "pipelines": "pipeline"}[update.requestObjectType]
	if ownerNoun != "" {
		owners := 0
		for _, acl := range permissions.AccessControlList {
			for _, perm := range acl.AllPermissions {
				if perm.PermissionLevel == "IS_OWNER" {
					owners++
				}
			}
		}

		if owners < minOwners || owners > 1 {
			resp := apiError(400, "INVALID_PARAMETER_VALUE",
				"The "+ownerNoun+" must have exactly one owner.")
			return &resp
		}
	}

	// Only a workspace admin can change the owner of a job (verified against the backend). The
	// primary identity is treated as an admin. An as-test-sp guest that owns the job may pass
	// ownership on; whether the backend allows that is not modeled.
	if update.requestObjectType == "jobs" && isGuestToken(token) {
		caller := userForToken(token).UserName
		owner := s.objectOwner(update.requestObjectType, update.objectId)
		if owner != caller && aclOwner(permissions) != owner {
			response := jobPermissionDenied(caller + " does not have Manage permissions on Jobs: only workspace admins can change the owner of a job. Please contact the owner or an administrator for access.")
			return &response
		}
	}

	// Only a workspace admin can change the owner of a pipeline. Unlike the rule for jobs, this
	// refuses the owner too, as the backend refused a pipeline's owner that isn't an admin. The
	// primary identity is treated as an admin.
	if update.requestObjectType == "pipelines" && isGuestToken(token) &&
		aclOwner(permissions) != s.objectOwner(update.requestObjectType, update.objectId) {
		response := apiError(403, permissionDeniedErrorCode,
			"Only admins can change pipeline owners. Please contact your Databricks administrator")
		return &response
	}
	return nil
}

// UpdatePermissions handles PATCH, which adds or replaces the request's ACL entries and
// keeps the object's other entries.
func (s *FakeWorkspace) UpdatePermissions(req Request) any {
	defer s.LockUnlock()()

	update, errResponse := parsePermissionsUpdate(req)
	if errResponse != nil {
		return *errResponse
	}
	if errResponse := s.permissionsObjectMissing(update.requestObjectType, update.objectId); errResponse != nil {
		return *errResponse
	}
	if errResponse := s.permissionsDenied(update.requestObjectType, update.objectId, req.Token); errResponse != nil {
		return *errResponse
	}
	if errResponse := s.deletedPrincipalResponse(update); errResponse != nil {
		return *errResponse
	}
	permissions := s.permissions(update)
	permissions.AccessControlList = slices.Clone(permissions.AccessControlList)
	minOwners := 0
	if aclOwner(permissions) != "" {
		minOwners = 1
	}
	for _, acl := range update.request.AccessControlList {
		upsertACL(&permissions, withInheritedPermissions(permissions, s.aclResponse(acl)))
	}
	// Dogfood lists a principal that a PATCH adds before the entries that are only
	// inherited, such as a job's or a pipeline's admins (read 2026-12-17). An alert's
	// inherited default entries are assumed to go last too, which wasn't read.
	permissions.AccessControlList = inheritedLast(permissions.AccessControlList)
	if errResponse := s.checkOwners(update, permissions, req.Token, minOwners); errResponse != nil {
		return *errResponse
	}
	s.Permissions[update.objectKey()] = permissions
	return Response{Body: s.permissionsResponse(update, permissions)}
}

// neverSetACL returns the ACL that a PATCH of an object whose permissions were never set
// starts from: a job's or pipeline's creator as owner, then the type's default entries.
// Call with s.mu held.
func (s *FakeWorkspace) neverSetACL(requestObjectType, objectId string) []iam.AccessControlResponse {
	return append(s.creatorOwner(requestObjectType, objectId), defaultPermissions(requestObjectType)...)
}

// creatorOwner returns the IS_OWNER entry of a job's or pipeline's creator, who owns it
// until its permissions are set, and nil for an object that has no creator. Call with
// s.mu held.
func (s *FakeWorkspace) creatorOwner(requestObjectType, objectId string) []iam.AccessControlResponse {
	creator := s.objectCreator(requestObjectType, objectId)
	if creator == "" {
		return nil
	}

	// A service principal's user name is its application ID, a UUID.
	acl := iam.AccessControlRequest{UserName: creator, PermissionLevel: "IS_OWNER"}
	if _, err := uuid.Parse(creator); err == nil {
		acl = iam.AccessControlRequest{ServicePrincipalName: creator, PermissionLevel: "IS_OWNER"}
	}
	return []iam.AccessControlResponse{s.aclResponse(acl)}
}

// withInheritedPermissions adds to a PATCH's entry the permissions that its principal
// inherits on the object, which a PATCH of the principal's direct permission keeps.
func withInheritedPermissions(permissions iam.ObjectPermissions, entry iam.AccessControlResponse) iam.AccessControlResponse {
	key := aclPrincipalKey(entry)
	for _, existing := range permissions.AccessControlList {
		if key == "" || aclPrincipalKey(existing) != key {
			continue
		}
		for _, permission := range existing.AllPermissions {
			if permission.Inherited {
				entry.AllPermissions = append(entry.AllPermissions, permission)
			}
		}
	}
	return entry
}

// inheritedLast returns an ACL's entries with the ones whose permissions are all
// inherited after the others, keeping the order within each.
func inheritedLast(acl []iam.AccessControlResponse) []iam.AccessControlResponse {
	direct := make([]iam.AccessControlResponse, 0, len(acl))
	var inherited []iam.AccessControlResponse
	for _, entry := range acl {
		if onlyInherited(entry) {
			inherited = append(inherited, entry)
		} else {
			direct = append(direct, entry)
		}
	}
	return append(direct, inherited...)
}

// onlyInherited reports whether an ACL entry has permissions and all of them are
// inherited.
func onlyInherited(entry iam.AccessControlResponse) bool {
	for _, permission := range entry.AllPermissions {
		if !permission.Inherited {
			return false
		}
	}
	return len(entry.AllPermissions) > 0
}

// GetPermissionLevels returns the permission levels of an object whose type
// permissionLevelsByObjectType lists.
func (s *FakeWorkspace) GetPermissionLevels(req Request) Response {
	requestObjectType := permissionsRequestObjectType(req)
	levels, ok := permissionLevelsByObjectType[permissionsObjectType(requestObjectType, req.Vars["object_id"])]
	if !ok {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": "the test server doesn't model the permission levels of " + requestObjectType},
		}
	}

	var response iam.GetPermissionLevelsResponse
	for _, level := range levels {
		response.PermissionLevels = append(response.PermissionLevels, iam.PermissionsDescription{PermissionLevel: level})
	}
	return Response{Body: response}
}

// MigratePermissions moves the ACL entries of a workspace group to an account group, in
// the order of the objects' keys and up to the request's size when it sets one. An entry
// moves into the account group's entry when the object has one.
func (s *FakeWorkspace) MigratePermissions(req Request) Response {
	defer s.LockUnlock()()

	var request iam.MigratePermissionsRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       map[string]string{"message": fmt.Sprintf("Failed to parse the request: %s", err)},
		}
	}
	// An empty group name would match the entries of users and service principals.
	if request.FromWorkspaceGroupName == "" || request.ToAccountGroupName == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"from_workspace_group_name and to_account_group_name are required.")
	}
	if request.WorkspaceId != TestWorkspaceID {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			fmt.Sprintf("Workspace %d is not the workspace of the request.", request.WorkspaceId))
	}

	migrated := 0
	for _, key := range slices.Sorted(maps.Keys(s.Permissions)) {
		permissions := s.Permissions[key]
		index := slices.IndexFunc(permissions.AccessControlList, func(acl iam.AccessControlResponse) bool {
			return acl.GroupName == request.FromWorkspaceGroupName
		})
		if index < 0 {
			continue
		}
		if request.Size > 0 && migrated == request.Size {
			break
		}
		entry := permissions.AccessControlList[index]
		permissions.AccessControlList = slices.Delete(slices.Clone(permissions.AccessControlList), index, index+1)
		target := iam.AccessControlResponse{GroupName: request.ToAccountGroupName, AllPermissions: entry.AllPermissions}
		for _, acl := range permissions.AccessControlList {
			if acl.GroupName == request.ToAccountGroupName {
				target.AllPermissions = mergePermissions(acl.AllPermissions, entry.AllPermissions)
			}
		}
		upsertACL(&permissions, target)
		s.Permissions[key] = permissions
		migrated++
	}
	return Response{Body: map[string]int{"permissions_migrated": migrated}}
}

// mergePermissions adds to a principal's permissions each added one that it doesn't hold
// yet with the same level and inheritance.
func mergePermissions(existing, added []iam.Permission) []iam.Permission {
	merged := slices.Clone(existing)
	for _, permission := range added {
		if !slices.ContainsFunc(merged, func(p iam.Permission) bool {
			return p.PermissionLevel == permission.PermissionLevel && p.Inherited == permission.Inherited
		}) {
			merged = append(merged, permission)
		}
	}
	return merged
}

// directoryHomeOwner returns the home-directory owner for the directory with the
// given object id, i.e. <owner> when its path is under /Workspace/Users/<owner>.
// Returns an empty string otherwise.
func (s *FakeWorkspace) directoryHomeOwner(objectId string) string {
	const usersPrefix = "/Workspace/Users/"
	for path, info := range s.directories {
		if strconv.FormatInt(info.ObjectId, 10) != objectId {
			continue
		}
		if !strings.HasPrefix(path, usersPrefix) {
			return ""
		}
		rest := path[len(usersPrefix):]
		if before, _, ok := strings.Cut(rest, "/"); ok {
			return before
		}
		return rest
	}
	return ""
}

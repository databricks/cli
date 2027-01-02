package testserver

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/databricks/databricks-sdk-go/common/types/duration"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/postgres"
)

const postgresPrefix = "/api/2.0/postgres/"

func postgresName(req Request) string {
	return strings.TrimPrefix(req.URL.Path, postgresPrefix)
}

func postgresGet[T any](req Request, items map[string]T, kind string) Response {
	defer req.Workspace.LockUnlock()()

	item, ok := items[postgresName(req)]
	if !ok {
		return postgresNotFoundResponse(req.Workspace, kind)
	}
	return Response{Body: item}
}

func nowTime(s *FakeWorkspace) *sdktime.Time {
	return sdktime.New(s.now().UTC())
}

// Backend defaults applied to a project's status when the spec omits them.
// These mirror the values the real API materializes on create.
const (
	defaultHistoryRetention      = 604800 * time.Second // 7 days
	defaultSuspendTimeout        = 86400 * time.Second  // 1 day
	defaultAutoscalingLimitMinCu = 1
	defaultAutoscalingLimitMaxCu = 1
)

// postgresManagedByParentErrorResponse creates a 400 BAD_REQUEST response that
// mirrors the real backend's "managed by parent" payload — including the
// details[].ErrorInfo.metadata.declarative_context=MANAGED_BY_PARENT marker
// that declarative clients (TF provider, direct engine) use to disregard the
// delete and rely on the parent to cascade.
func postgresManagedByParentErrorResponse(s *FakeWorkspace, message string) Response {
	return Response{
		StatusCode: 400,
		Body: map[string]any{
			"error_code": "BAD_REQUEST",
			"message":    message,
			"details": []any{
				map[string]any{
					"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
					"domain": "databricks.com",
					"reason": "RESOURCE_CONFLICT",
					"metadata": map[string]string{
						"declarative_context": "MANAGED_BY_PARENT",
					},
				},
				map[string]any{
					"@type":        "type.googleapis.com/google.rpc.RequestInfo",
					"request_id":   s.nextUUID(),
					"serving_data": "",
				},
			},
		},
	}
}

// postgresNotFoundResponse creates a NOT_FOUND error response for a resource type.
func postgresNotFoundResponse(s *FakeWorkspace, resourceType string) Response {
	// Include trace ID to match real API behavior for not found errors
	message := resourceType + " id not found [TraceId: " + s.nextUUID() + "]"
	return apiError(404, "NOT_FOUND", message)
}

// PostgresProjectCreate creates a new postgres project.
func (s *FakeWorkspace) PostgresProjectCreate(req Request, projectID string) Response {
	defer s.LockUnlock()()

	// Validate that project_id is provided
	if projectID == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'project_id' is required, expected non-default value (not "")!`)
	}

	var project postgres.Project
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &project); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	name := "projects/" + projectID

	// Check for duplicate
	if _, exists := s.PostgresProjects[name]; exists {
		return apiError(400, "BAD_REQUEST", "A project with this resource name already exists in the workspace.")
	}

	now := nowTime(s)
	project.Name = name
	project.ProjectId = projectID
	project.Uid = s.nextUUID()
	project.CreateTime = now
	project.UpdateTime = now

	// Copy spec fields to status (API returns status as materialized view)
	if project.Spec != nil {
		// The backend materializes a default retention when the spec omits it.
		historyRetention := project.Spec.HistoryRetentionDuration
		if historyRetention == nil {
			historyRetention = duration.New(defaultHistoryRetention)
		}

		project.Status = &postgres.ProjectStatus{
			ProjectId:                   projectID,
			DefaultBranch:               name + "/branches/production",
			DisplayName:                 project.Spec.DisplayName,
			PgVersion:                   project.Spec.PgVersion,
			HistoryRetentionDuration:    historyRetention,
			EnablePgNativeLogin:         project.Spec.EnablePgNativeLogin,
			CustomTags:                  project.Spec.CustomTags,
			Owner:                       TestUser.UserName,
			BranchLogicalSizeLimitBytes: 8796093022208, // 8 TB (real API default)
			SyntheticStorageSizeBytes:   0,
			ForceSendFields:             []string{"EnablePgNativeLogin", "SyntheticStorageSizeBytes"},
		}

		// The backend materializes default endpoint settings when the spec omits them.
		project.Status.DefaultEndpointSettings = &postgres.ProjectDefaultEndpointSettings{
			AutoscalingLimitMinCu:  defaultAutoscalingLimitMinCu,
			AutoscalingLimitMaxCu:  defaultAutoscalingLimitMaxCu,
			SuspendTimeoutDuration: duration.New(defaultSuspendTimeout),
		}
		if project.Spec.DefaultEndpointSettings != nil {
			if project.Spec.DefaultEndpointSettings.AutoscalingLimitMinCu != 0 {
				project.Status.DefaultEndpointSettings.AutoscalingLimitMinCu = project.Spec.DefaultEndpointSettings.AutoscalingLimitMinCu
			}
			if project.Spec.DefaultEndpointSettings.AutoscalingLimitMaxCu != 0 {
				project.Status.DefaultEndpointSettings.AutoscalingLimitMaxCu = project.Spec.DefaultEndpointSettings.AutoscalingLimitMaxCu
			}
			if project.Spec.DefaultEndpointSettings.NoSuspension {
				project.Status.DefaultEndpointSettings.SuspendTimeoutDuration = nil
			} else if project.Spec.DefaultEndpointSettings.SuspendTimeoutDuration != nil {
				project.Status.DefaultEndpointSettings.SuspendTimeoutDuration = project.Spec.DefaultEndpointSettings.SuspendTimeoutDuration
			}
			project.Status.DefaultEndpointSettings.PgSettings = project.Spec.DefaultEndpointSettings.PgSettings
		}
		project.Spec = echoedSpec[postgres.ProjectSpec](nil, req.Body, "", projectOneofGroups, projectInputOnlySpecFields...)
	}

	s.PostgresProjects[name] = project

	// Create a default branch for the project
	s.createDefaultBranchLocked(name)

	return Response{
		Body: s.createOperationLocked(project.Name, project),
	}
}

// PostgresProjectGet retrieves a postgres project by name.
func (s *FakeWorkspace) PostgresProjectGet(name string) Response {
	defer s.LockUnlock()()

	project, exists := s.PostgresProjects[name]
	if !exists {
		return postgresNotFoundResponse(s, "project")
	}

	return Response{
		Body: project,
	}
}

// PostgresProjectList lists all postgres projects.
func (s *FakeWorkspace) PostgresProjectList(req Request) Response {
	defer s.LockUnlock()()

	items := listChildren(s.PostgresProjects, "projects/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: postgres.ListProjectsResponse{
		Projects:      page,
		NextPageToken: token,
	}}
}

// PostgresProjectUpdate updates a postgres project.
func (s *FakeWorkspace) PostgresProjectUpdate(req Request, name string) Response {
	if resp := validateUpdateMask(req, projectUpdateMaskPaths, projectOneofGroups); resp != nil {
		return *resp
	}

	defer s.LockUnlock()()

	project, exists := s.PostgresProjects[name]
	if !exists {
		return postgresNotFoundResponse(s, "project")
	}

	var updateProject postgres.Project
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateProject); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	// Apply updates from spec to status
	if updateProject.Spec != nil {
		if project.Status == nil {
			project.Status = &postgres.ProjectStatus{}
		}
		if updateProject.Spec.DisplayName != "" {
			project.Status.DisplayName = updateProject.Spec.DisplayName
		}
		// Verified against a real workspace: dropping the field from config sends a
		// mask naming it with no value in the body, and the API keeps the previous
		// value rather than clearing it. So a removal never takes effect.
		if updateProject.Spec.HistoryRetentionDuration != nil {
			project.Status.HistoryRetentionDuration = updateProject.Spec.HistoryRetentionDuration
		}
		if updateProject.Spec.DefaultEndpointSettings != nil {
			if project.Status.DefaultEndpointSettings == nil {
				project.Status.DefaultEndpointSettings = &postgres.ProjectDefaultEndpointSettings{}
			}
			if updateProject.Spec.DefaultEndpointSettings.AutoscalingLimitMinCu != 0 {
				project.Status.DefaultEndpointSettings.AutoscalingLimitMinCu = updateProject.Spec.DefaultEndpointSettings.AutoscalingLimitMinCu
			}
			if updateProject.Spec.DefaultEndpointSettings.AutoscalingLimitMaxCu != 0 {
				project.Status.DefaultEndpointSettings.AutoscalingLimitMaxCu = updateProject.Spec.DefaultEndpointSettings.AutoscalingLimitMaxCu
			}
			group := "spec.default_endpoint_settings.suspension"
			mask := req.URL.Query().Get("update_mask")
			if mask == "" || maskSetsGroup(mask, group, projectOneofGroups[group]) || maskCovers(mask, group) {
				if updateProject.Spec.DefaultEndpointSettings.NoSuspension {
					project.Status.DefaultEndpointSettings.SuspendTimeoutDuration = nil
				} else if updateProject.Spec.DefaultEndpointSettings.SuspendTimeoutDuration != nil {
					project.Status.DefaultEndpointSettings.SuspendTimeoutDuration = updateProject.Spec.DefaultEndpointSettings.SuspendTimeoutDuration
				}
			}
		}

		mask := req.URL.Query().Get("update_mask")
		body := requestBodyMap(req)
		if maskApplies(mask, body, "spec.custom_tags") {
			project.Status.CustomTags = updateProject.Spec.CustomTags
		}
		if maskApplies(mask, body, "spec.enable_pg_native_login") {
			project.Status.EnablePgNativeLogin = updateProject.Spec.EnablePgNativeLogin
		}
		if maskApplies(mask, body, "spec.default_endpoint_settings.pg_settings") {
			if project.Status.DefaultEndpointSettings == nil {
				project.Status.DefaultEndpointSettings = &postgres.ProjectDefaultEndpointSettings{}
			}
			project.Status.DefaultEndpointSettings.PgSettings = updateProject.Spec.DefaultEndpointSettings.PgSettings
		}
	}

	project.Spec = echoedSpec(project.Spec, req.Body, req.URL.Query().Get("update_mask"), projectOneofGroups, projectInputOnlySpecFields...)
	project.UpdateTime = nowTime(s)
	s.PostgresProjects[name] = project

	// Whole-spec mask + a body that omits default_endpoint_settings keeps the stored
	// settings. Until 2026-11-02 the real API returned 500 here when they were non-default.
	return Response{
		Body: s.createOperationLocked(project.Name, project),
	}
}

// PostgresProjectDelete deletes a postgres project. The `purge` query parameter
// is ignored: acceptance tests assert on the recorded HTTP request rather than
// on retention semantics, so a single "remove from map" action serves both
// hard- and soft-delete paths.
func (s *FakeWorkspace) PostgresProjectDelete(name string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresProjects[name]; !exists {
		return postgresNotFoundResponse(s, "project")
	}

	// Deleting a project cascade-deletes all its branches and endpoints.
	branchPrefix := name + "/branches/"
	for brName := range s.PostgresBranches {
		if strings.HasPrefix(brName, branchPrefix) {
			delete(s.PostgresBranches, brName)
			delete(s.postgresImplicitBranches, brName)
			endpointPrefix := brName + "/endpoints/"
			for epName := range s.PostgresEndpoints {
				if strings.HasPrefix(epName, endpointPrefix) {
					delete(s.PostgresEndpoints, epName)
					delete(s.postgresImplicitEndpoints, epName)
				}
			}
		}
	}

	for key := range s.PostgresSnapshots {
		if strings.HasPrefix(key, name+"/snapshots/") {
			delete(s.PostgresSnapshots, key)
		}
	}
	for key := range s.PostgresSnapshotSchedules {
		if strings.HasPrefix(key, branchPrefix) {
			delete(s.PostgresSnapshotSchedules, key)
		}
	}
	delete(s.PostgresProjects, name)
	delete(s.Permissions, "/database-projects/"+strings.TrimPrefix(name, "projects/"))

	return Response{
		Body: s.createOperationLocked(name, nil),
	}
}

// PostgresBranchCreate creates a new postgres branch.
//
// When replaceExisting is true, an existing branch with the same ID is updated
// in place instead of returning ALREADY_EXISTS. This mirrors the backend behavior
// that lets users bring the implicitly-created production branch under management.
func (s *FakeWorkspace) PostgresBranchCreate(req Request, parent, branchID string, replaceExisting bool) Response {
	defer s.LockUnlock()()

	// Validate that branch_id is provided
	if branchID == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'branch_id' is required, expected non-default value (not "")!`)
	}

	// Check if parent project exists
	if _, exists := s.PostgresProjects[parent]; !exists {
		return postgresNotFoundResponse(s, "project")
	}

	var branch postgres.Branch
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &branch); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	name := fmt.Sprintf("%s/branches/%s", parent, branchID)

	existing, exists := s.PostgresBranches[name]
	if exists && !replaceExisting {
		return apiError(409, "ALREADY_EXISTS", "branch with such id already exists")
	}

	now := nowTime(s)
	branch.BranchId = branchID
	if exists {
		// Preserve identifying / output-only fields; apply incoming spec to status.
		branch.Name = existing.Name
		branch.Parent = existing.Parent
		branch.Uid = existing.Uid
		branch.CreateTime = existing.CreateTime
		branch.UpdateTime = now
		branch.Status = existing.Status
	} else {
		branch.Name = name
		branch.Parent = parent
		branch.Uid = "br-" + s.nextUUID()[:20]
		branch.CreateTime = now
		branch.UpdateTime = now
		branch.Status = &postgres.BranchStatus{
			BranchId:         branchID,
			CurrentState:     postgres.BranchStatusStateReady,
			StateChangeTime:  now,
			Default:          false,
			IsProtected:      false,
			LogicalSizeBytes: 0,
			ForceSendFields:  []string{"Default", "IsProtected", "LogicalSizeBytes"},
		}

		// Set source branch info if a default branch exists.
		prefix := parent + "/branches/"
		for brName, br := range s.PostgresBranches {
			if strings.HasPrefix(brName, prefix) && br.Status != nil && br.Status.Default {
				branch.Status.SourceBranch = br.Name
				branch.Status.SourceBranchLsn = "0/0"
				branch.Status.SourceBranchTime = nowTime(s)
				break
			}
		}
	}

	// Apply user-provided spec fields to status (where input fields are surfaced).
	if branch.Spec != nil {
		branch.Status.IsProtected = branch.Spec.IsProtected
		branch.Status.ExpireTime = branch.Spec.ExpireTime
	}

	branch.Spec = echoedSpec[postgres.BranchSpec](nil, req.Body, "", branchOneofGroups, branchInputOnlySpecFields...)

	s.PostgresBranches[name] = branch

	// Each branch implicitly provisions a primary read-write endpoint. Only create
	// it on first branch creation; on replace_existing the primary already exists.
	if !exists {
		s.createDefaultEndpointLocked(name)
	}

	return Response{
		Body: s.createOperationLocked(branch.Name, branch),
	}
}

// PostgresBranchGet retrieves a postgres branch by name.
func (s *FakeWorkspace) PostgresBranchGet(name string) Response {
	defer s.LockUnlock()()

	// Extract project name from branch name (format: projects/{project}/branches/{branch})
	parts := strings.Split(name, "/branches/")
	if len(parts) == 2 {
		projectName := parts[0]
		if _, exists := s.PostgresProjects[projectName]; !exists {
			return postgresNotFoundResponse(s, "project")
		}
	}

	branch, exists := s.PostgresBranches[name]
	if !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	return Response{
		Body: branch,
	}
}

// PostgresBranchList lists all postgres branches for a project.
func (s *FakeWorkspace) PostgresBranchList(req Request, parent string) Response {
	defer s.LockUnlock()()

	// Check if parent project exists
	if _, exists := s.PostgresProjects[parent]; !exists {
		return postgresNotFoundResponse(s, "project")
	}

	items := listChildren(s.PostgresBranches, parent+"/branches/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: postgres.ListBranchesResponse{
		Branches:      page,
		NextPageToken: token,
	}}
}

// PostgresBranchUpdate updates a postgres branch.
func (s *FakeWorkspace) PostgresBranchUpdate(req Request, name string) Response {
	allowed := branchUpdateMaskPaths
	for path := range strings.SplitSeq(req.URL.Query().Get("update_mask"), ",") {
		if strings.TrimSpace(path) == "spec.source_branch_time" {
			allowed = append(slices.Clone(allowed), "spec.source_branch_time")
			break
		}
	}
	if resp := validateUpdateMask(req, allowed, branchOneofGroups); resp != nil {
		return *resp
	}

	defer s.LockUnlock()()

	branch, exists := s.PostgresBranches[name]
	if !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	var updateBranch postgres.Branch
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateBranch); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}
	if updateBranch.Spec != nil && updateBranch.Spec.SourceBranchTime != nil && branch.Status != nil && branch.Status.SourceBranchTime != nil {
		for path := range strings.SplitSeq(req.URL.Query().Get("update_mask"), ",") {
			if strings.TrimSpace(path) == "spec.source_branch_time" && !updateBranch.Spec.SourceBranchTime.AsTime().Equal(branch.Status.SourceBranchTime.AsTime()) {
				return apiError(400, "BAD_REQUEST", "Field 'spec.source_branch_time' is immutable and cannot be changed.")
			}
		}
	}

	// Apply updates from spec to status
	if updateBranch.Spec != nil {
		if branch.Status == nil {
			branch.Status = &postgres.BranchStatus{}
		}
		// update_mask=spec with is_protected omitted keeps it (probed against a real
		// workspace on 2026-11-19); a field mask naming it with the field omitted is
		// rejected earlier, by missingMaskedField.
		if maskApplies(req.URL.Query().Get("update_mask"), requestBodyMap(req), "spec.is_protected") {
			branch.Status.IsProtected = updateBranch.Spec.IsProtected
		}
		if updateBranch.Spec.ExpireTime != nil {
			branch.Status.ExpireTime = updateBranch.Spec.ExpireTime
		}
	}

	branch.Spec = echoedSpec(branch.Spec, req.Body, req.URL.Query().Get("update_mask"), branchOneofGroups, branchInputOnlySpecFields...)
	branch.UpdateTime = nowTime(s)
	s.PostgresBranches[name] = branch

	return Response{
		Body: s.createOperationLocked(branch.Name, branch),
	}
}

// PostgresBranchDelete deletes a postgres branch. The `purge` query parameter
// is ignored: acceptance tests assert on the recorded HTTP request rather than
// on retention semantics, so a single "remove from map" action serves both
// hard- and soft-delete paths.
func (s *FakeWorkspace) PostgresBranchDelete(name string) Response {
	defer s.LockUnlock()()

	branch, exists := s.PostgresBranches[name]
	if !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	if branch.Status != nil && branch.Status.IsProtected {
		return apiError(400, "BAD_REQUEST", "cannot delete protected branch")
	}

	// Branches the server provisioned implicitly (the project's root branch)
	// cannot be deleted independently; they are removed when the project is
	// deleted. Matches the real backend's error payload including the
	// declarative_context=MANAGED_BY_PARENT marker.
	if s.postgresImplicitBranches[name] {
		return postgresManagedByParentErrorResponse(s, fmt.Sprintf("Cannot delete root branch '%s'. Root branches cannot be deleted independently.", name))
	}

	// Deleting a branch cascade-deletes its endpoints (including the implicit
	// primary).
	endpointPrefix := name + "/endpoints/"
	for epName := range s.PostgresEndpoints {
		if strings.HasPrefix(epName, endpointPrefix) {
			delete(s.PostgresEndpoints, epName)
			delete(s.postgresImplicitEndpoints, epName)
		}
	}

	delete(s.PostgresBranches, name)
	delete(s.postgresImplicitBranches, name)

	return Response{
		Body: s.createOperationLocked(name, nil),
	}
}

var snapshotScheduleUpdateMaskPaths = []string{"schedule"}

// PostgresSnapshotScheduleGet retrieves a branch's snapshot schedule. The
// schedule is intrinsic to the branch: for a branch that never had one set, the
// API returns an empty schedule rather than 404, so the fake mirrors that.
func (s *FakeWorkspace) PostgresSnapshotScheduleGet(name string) Response {
	defer s.LockUnlock()()

	branchName := strings.TrimSuffix(name, "/snapshot-schedule")
	if _, exists := s.PostgresBranches[branchName]; !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	schedule, exists := s.PostgresSnapshotSchedules[name]
	if !exists {
		schedule = postgres.SnapshotSchedule{Name: name}
	}

	return Response{
		Body: schedule,
	}
}

// PostgresSnapshotScheduleUpdate sets a branch's snapshot schedule. There is no
// create/delete endpoint; the schedule is managed entirely through this update.
// An empty schedule set disables automatic snapshots.
func (s *FakeWorkspace) PostgresSnapshotScheduleUpdate(req Request, name string) Response {
	if resp := validateUpdateMask(req, snapshotScheduleUpdateMaskPaths, nil); resp != nil {
		return *resp
	}

	defer s.LockUnlock()()

	branchName := strings.TrimSuffix(name, "/snapshot-schedule")
	branch, exists := s.PostgresBranches[branchName]
	if !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	// Snapshots are only allowed on the root (default) branch; the backend
	// rejects a schedule on any branch created off another.
	if branch.Status == nil || !branch.Status.Default {
		return apiError(400, "BAD_REQUEST", "not allowed to snapshot non-root branch")
	}

	var updateSchedule postgres.SnapshotSchedule
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateSchedule); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	schedule := postgres.SnapshotSchedule{
		Name:     name,
		Schedule: updateSchedule.Schedule,
	}
	s.PostgresSnapshotSchedules[name] = schedule

	return Response{
		Body: s.createOperationLocked(name, schedule),
	}
}

// PostgresEndpointCreate creates a new postgres endpoint.
//
// When replaceExisting is true, an existing endpoint with the same ID is updated
// in place instead of returning ALREADY_EXISTS. This mirrors the backend behavior
// that lets users bring the implicitly-created primary read-write endpoint under
// management.
func (s *FakeWorkspace) PostgresEndpointCreate(req Request, parent, endpointID string, replaceExisting bool) Response {
	defer s.LockUnlock()()

	// Validate that endpoint_id is provided
	if endpointID == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'endpoint_id' is required, expected non-default value (not "")!`)
	}

	// Check if parent branch exists
	branch, exists := s.PostgresBranches[parent]
	if !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	var endpoint postgres.Endpoint
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &endpoint); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	name := fmt.Sprintf("%s/endpoints/%s", parent, endpointID)

	existing, exists := s.PostgresEndpoints[name]
	if exists && !replaceExisting {
		return apiError(409, "ALREADY_EXISTS", "endpoint with such id already exists")
	}

	now := nowTime(s)
	endpoint.EndpointId = endpointID
	if exists {
		endpoint.Name = existing.Name
		endpoint.Parent = existing.Parent
		endpoint.Uid = existing.Uid
		endpoint.CreateTime = existing.CreateTime
		endpoint.UpdateTime = now
		endpoint.Status = existing.Status
	} else {
		endpoint.Name = name
		endpoint.Parent = parent
		endpoint.Uid = "ep-" + s.nextUUID()[:20]
		endpoint.CreateTime = now
		endpoint.UpdateTime = now

		// Inherit suspend timeout default from the project.
		var defaultSuspendTimeout *duration.Duration
		if project, ok := s.PostgresProjects[branch.Parent]; ok {
			if project.Status != nil && project.Status.DefaultEndpointSettings != nil {
				defaultSuspendTimeout = project.Status.DefaultEndpointSettings.SuspendTimeoutDuration
			}
		}

		endpoint.Status = &postgres.EndpointStatus{
			EndpointId:             endpointID,
			CurrentState:           postgres.EndpointStatusStateActive,
			Disabled:               false,
			Settings:               &postgres.EndpointSettings{},
			SuspendTimeoutDuration: defaultSuspendTimeout,
			ForceSendFields:        []string{"Disabled"},
		}

		host := endpoint.Uid + ".database.us-east-1.cloud.databricks.com"
		endpoint.Status.Hosts = &postgres.EndpointHosts{
			Host:         host,
			ReadOnlyHost: host,
		}
		endpoint.Status.Group = &postgres.EndpointGroupStatus{
			EnableReadableSecondaries: true,
			Max:                       1,
			Min:                       1,
		}
	}

	// Apply user-provided spec to status (where input fields are surfaced).
	if endpoint.Spec != nil {
		endpoint.Status.EndpointType = endpoint.Spec.EndpointType
		endpoint.Status.AutoscalingLimitMinCu = endpoint.Spec.AutoscalingLimitMinCu
		endpoint.Status.AutoscalingLimitMaxCu = endpoint.Spec.AutoscalingLimitMaxCu
		if endpoint.Spec.NoSuspension {
			endpoint.Status.SuspendTimeoutDuration = nil
		} else if endpoint.Spec.SuspendTimeoutDuration != nil {
			endpoint.Status.SuspendTimeoutDuration = endpoint.Spec.SuspendTimeoutDuration
		}
		endpoint.Status.Disabled = endpoint.Spec.Disabled
		if endpoint.Spec.Settings != nil {
			endpoint.Status.Settings = endpoint.Spec.Settings
		}
	}

	endpoint.Spec = echoedSpec[postgres.EndpointSpec](nil, req.Body, "", endpointOneofGroups)

	s.PostgresEndpoints[name] = endpoint

	return Response{
		Body: s.createOperationLocked(endpoint.Name, endpoint),
	}
}

// PostgresEndpointGet retrieves a postgres endpoint by name.
func (s *FakeWorkspace) PostgresEndpointGet(name string) Response {
	defer s.LockUnlock()()

	// Extract project and branch names from endpoint name
	// Format: projects/{project}/branches/{branch}/endpoints/{endpoint}
	parts := strings.Split(name, "/branches/")
	if len(parts) == 2 {
		projectName := parts[0]
		if _, exists := s.PostgresProjects[projectName]; !exists {
			return postgresNotFoundResponse(s, "project")
		}
		// Check if branch exists
		branchParts := strings.Split(parts[1], "/endpoints/")
		if len(branchParts) == 2 {
			branchName := projectName + "/branches/" + branchParts[0]
			if _, exists := s.PostgresBranches[branchName]; !exists {
				return postgresNotFoundResponse(s, "branch")
			}
		}
	}

	endpoint, exists := s.PostgresEndpoints[name]
	if !exists {
		return postgresNotFoundResponse(s, "endpoint")
	}

	return Response{
		Body: endpoint,
	}
}

// PostgresEndpointList lists all postgres endpoints for a branch.
func (s *FakeWorkspace) PostgresEndpointList(req Request, parent string) Response {
	defer s.LockUnlock()()

	// Check if parent branch exists
	if _, exists := s.PostgresBranches[parent]; !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	items := listChildren(s.PostgresEndpoints, parent+"/endpoints/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: postgres.ListEndpointsResponse{
		Endpoints:     page,
		NextPageToken: token,
	}}
}

// PostgresEndpointUpdate updates a postgres endpoint.
// The update_mask paths each postgres Update accepts, as probed against the real
// API. The backend rejects anything else with 400, most notably the members of a
// oneof: it masks them together under the group name and refuses the individual
// field names. Without these lists the fake accepts any mask and hides that class
// of bug until a cloud run.
var endpointUpdateMaskPaths = []string{
	// The Terraform provider masks the whole spec and sends every field in the
	// body; the API accepts that.
	"spec",

	"spec.autoscaling_limit_max_cu",
	"spec.autoscaling_limit_min_cu",
	"spec.disabled",
	"spec.group.enable_readable_secondaries",
	"spec.group.max",
	"spec.group.min",

	// A message is maskable on its own, which is how a bundle that adds a whole
	// settings block reaches the API. Probed on a real endpoint 2026-08-31: both
	// spec.settings and spec.settings.pg_settings get past mask validation.
	"spec.settings",
	"spec.settings.pg_settings",

	"spec.suspension",
}

var branchUpdateMaskPaths = []string{
	// The Terraform provider masks the whole spec.
	"spec",

	"spec.is_protected",

	// expire_time, no_expiry and ttl are three sides of one oneof.
	"spec.expiration",
}

var projectUpdateMaskPaths = []string{
	// The Terraform provider masks the whole spec plus both initial_* specs.
	"spec",
	"initial_branch_spec",
	"initial_endpoint_spec",

	"spec.budget_policy_id",
	"spec.custom_tags",
	"spec.default_branch",
	"spec.default_endpoint_settings",
	"spec.default_endpoint_settings.autoscaling_limit_max_cu",
	"spec.default_endpoint_settings.autoscaling_limit_min_cu",
	"spec.default_endpoint_settings.pg_settings",
	"spec.display_name",
	"spec.enable_pg_native_login",
	"spec.history_retention_duration",

	// default_endpoint_settings.no_suspension and .suspend_timeout_duration are
	// two sides of one oneof.
	"spec.default_endpoint_settings.suspension",
}

// The oneof groups under each spec, mapped to the body fields that can populate them.
// A mask that names a message expands to the oneof groups beneath it, and each of those
// must be populated in the request body, even though a plain optional field beneath the
// same message may be omitted. Probed against a real workspace on 2026-08-31:
// update_mask=spec.default_endpoint_settings with a body carrying only the autoscaling
// limits is rejected with "Field 'spec.default_endpoint_settings.suspension' is in
// update_mask but not provided in request", while the equally absent pg_settings under
// the same message is tolerated.
var endpointOneofGroups = map[string][]string{
	"spec.suspension": {"spec.no_suspension", "spec.suspend_timeout_duration"},
}

var branchOneofGroups = map[string][]string{
	"spec.expiration": {"spec.expire_time", "spec.no_expiry", "spec.ttl"},
}

var projectOneofGroups = map[string][]string{
	"spec.default_endpoint_settings.suspension": {
		"spec.default_endpoint_settings.no_suspension",
		"spec.default_endpoint_settings.suspend_timeout_duration",
	},
}

// unpopulatedOneofGroup returns the first oneof group the mask covers but the body does
// not populate.
//
// Only two mask shapes are known to require a group: the group itself, and the nested
// message directly enclosing it. Masking the top-level spec does not, at either depth.
// All three were probed against a real workspace on 2026-08-31:
//
//	spec.default_endpoint_settings           rejects a body without a suspension field
//	spec (project, one level above that)     accepts it
//	spec (endpoint, suspension right below)  accepts it
//
// So the rule is not "every group under the mask" and not "every group one level under
// the mask" either. Rather than guess at the real shape, this only reproduces what was
// measured; widen it when there is a probe to back the wider rule.
func unpopulatedOneofGroup(mask string, body map[string]any, groups map[string][]string) string {
	for group, members := range groups {
		if !maskCovers(mask, group) {
			continue
		}
		populated := false
		for _, member := range members {
			if bodyHasPath(body, strings.Split(member, ".")) {
				populated = true
				break
			}
		}
		if !populated {
			return group
		}
	}
	return ""
}

func maskCovers(mask, path string) bool {
	for entry := range strings.SplitSeq(mask, ",") {
		entry = strings.TrimSpace(entry)
		// A nested message only: masking the top-level spec does not pull in groups.
		if entry == path || (entry == parentPath(path) && strings.Contains(entry, ".")) {
			return true
		}
	}
	return false
}

// parentPath returns path with its last segment removed, or "" when it has only one.
func parentPath(path string) string {
	before, _, ok := strings.CutLast(path, ".")
	if !ok {
		return ""
	}
	return before
}

// Repeated fields under spec. Unlike a scalar, one named in update_mask but absent from
// the body is accepted and cleared: probed against a real workspace on 2026-11-19,
// update_mask=spec.custom_tags with no custom_tags removes every tag, and the same holds
// for spec.membership_roles.
var postgresRepeatedMaskPaths = []string{"spec.custom_tags", "spec.membership_roles"}

// Map fields under spec. One named in update_mask but absent from the body is accepted
// and keeps the stored map (probed against a real workspace on 2026-11-19).
var postgresMapMaskPaths = []string{"spec.default_endpoint_settings.pg_settings", "spec.settings.pg_settings"}

// maskApplies reports whether an update writes path: the mask covers it (names it, an
// enclosing message, the whole spec, or the wildcard) and the body carries it, or the
// mask names a repeated field the body omits, which clears it. A present but empty
// pg_settings map is the exception: it writes nothing (see isEmptyMap).
func maskApplies(mask string, body map[string]any, path string) bool {
	if mask == "" {
		// The real API rejects an update without update_mask (probed against a real
		// workspace on 2026-12-02 for all five resources). The engine always sends one
		// for a real change, but dresources' TestAll calls DoUpdate with no changes, so
		// the fake applies the body as is, as echoedSpec does for an empty mask.
		mask = "*"
	}
	for entry := range strings.SplitSeq(mask, ",") {
		entry = strings.TrimSpace(entry)
		if entry != "*" && entry != path && !strings.HasPrefix(path, entry+".") {
			continue
		}
		if v, ok := specMapGet(body, strings.Split(path, ".")); ok {
			// An empty map keeps the stored one, like an omitted map (probed against a
			// real workspace on 2026-12-02 with "pg_settings": {}).
			if isEmptyMap(v) && slices.Contains(postgresMapMaskPaths, path) {
				return false
			}
			return true
		}
		if entry == path && slices.Contains(postgresRepeatedMaskPaths, path) {
			return true
		}
	}
	return false
}

// isEmptyMap reports whether v is a JSON object with no keys.
func isEmptyMap(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) == 0
}

// maskPaths splits an update_mask into trimmed, non-empty paths, so validation, the echoed
// spec and status all see the same tokens.
func maskPaths(mask string) []string {
	var paths []string
	for p := range strings.SplitSeq(mask, ",") {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

func requestBodyMap(req Request) map[string]any {
	var body map[string]any
	_ = json.Unmarshal(req.Body, &body)
	return body
}

// roleAttributeMaskPaths are the leaves of spec.attributes, in the order the API reports
// a missing one: createrole, then bypassrls, then createdb (observed against a real
// workspace on 2026-12-05 and 2026-12-02; the order is not contractual).
var roleAttributeMaskPaths = []string{"spec.attributes.createrole", "spec.attributes.bypassrls", "spec.attributes.createdb"}

// missingRoleAttribute returns the first role attribute the mask covers but the body
// omits. Probed against a real workspace: update_mask=spec.attributes (2026-11-19) and
// update_mask=* (2026-12-02) require all three attributes, and a masked attribute is
// required even when the body has no attributes message (2026-12-02). Under
// update_mask=spec an omitted attribute keeps its value instead.
func missingRoleAttribute(req Request) string {
	body := requestBodyMap(req)
	for path := range strings.SplitSeq(req.URL.Query().Get("update_mask"), ",") {
		path = strings.TrimSpace(path)
		var required []string
		switch {
		case path == "*" || path == "spec.attributes":
			required = roleAttributeMaskPaths
		case slices.Contains(roleAttributeMaskPaths, path):
			required = []string{path}
		}
		for _, leaf := range required {
			if !bodyHasPath(body, strings.Split(leaf, ".")) {
				return leaf
			}
		}
	}
	return ""
}

// postgresMessageMaskRequires maps a message named in update_mask to the child the API
// reports as missing when the body omits the message or leaves it empty. Probed against a
// real workspace on 2026-08-31 and 2026-12-05: update_mask=spec.settings with no settings
// answers "Field 'spec.settings.pg_settings' is in update_mask but not provided".
var postgresMessageMaskRequires = map[string]string{"spec.settings": "spec.settings.pg_settings"}

// missingMaskedField returns the first update_mask path the API would reject
// because the mask names it but the request body carries no value for it, which is
// how a removal from bundle config reaches the API. Verified against a real
// workspace: "Field 'spec.history_retention_duration' is in update_mask but not
// provided in request".
func missingMaskedField(req Request, oneofGroups map[string][]string) string {
	mask := req.URL.Query().Get("update_mask")
	if mask == "" || len(req.Body) == 0 {
		return ""
	}
	var body map[string]any
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return ""
	}
	for path := range strings.SplitSeq(mask, ",") {
		path = strings.TrimSpace(path)
		if _, ok := oneofGroups[path]; ok {
			// A group is not a body field of its own; a member populates it instead, which
			// unpopulatedOneofGroup checks.
			continue
		}
		if slices.Contains(postgresRepeatedMaskPaths, path) || slices.Contains(postgresMapMaskPaths, path) {
			continue
		}
		if child, ok := postgresMessageMaskRequires[path]; ok {
			if !bodyHasPath(body, strings.Split(child, ".")) {
				return child
			}
			continue
		}
		parts := strings.Split(path, ".")
		if path == "" || path == "*" || len(parts) < 2 {
			// A whole message the request omits is tolerated: the Terraform provider
			// masks initial_branch_spec and initial_endpoint_spec without sending
			// either, and the API accepts that.
			continue
		}
		// Only a field whose parent the request does carry must itself be present.
		if bodyHasPath(body, parts[:len(parts)-1]) && !bodyHasPath(body, parts) {
			return path
		}
	}
	return ""
}

func bodyHasPath(body map[string]any, parts []string) bool {
	_, ok := specMapGet(body, parts)
	return ok
}

func missingMaskedFieldResponse(path string) Response {
	return apiError(400, "INVALID_PARAMETER_VALUE", fmt.Sprintf("Field '%s' is in update_mask but not provided in request", path))
}

// validateUpdateMask mirrors the API's rejection of unknown update_mask paths.
// Returns nil when every path is accepted.
func validateUpdateMask(req Request, allowed []string, oneofGroups map[string][]string) *Response {
	mask := req.URL.Query().Get("update_mask")
	if mask == "" {
		return nil
	}
	wildcard := false
	for path := range strings.SplitSeq(mask, ",") {
		path = strings.TrimSpace(path)
		if path == "*" {
			// The API accepts the wildcard, then requires every field populated;
			// see wildcardMissingField.
			wildcard = true
			continue
		}
		if path == "" || slices.Contains(allowed, path) {
			continue
		}
		resp := apiError(400, "INVALID_PARAMETER_VALUE", fmt.Sprintf("Unknown field path in update_mask: '%s'", path))
		return &resp
	}
	var body map[string]any
	_ = json.Unmarshal(req.Body, &body)
	if wildcard {
		if path := wildcardMissingField(body, allowed, oneofGroups); path != "" {
			resp := missingMaskedFieldResponse(path)
			return &resp
		}
		return nil
	}
	// An unknown path is reported ahead of a missing one, matching the API.
	if path := missingMaskedField(req, oneofGroups); path != "" {
		resp := missingMaskedFieldResponse(path)
		return &resp
	}
	if group := unpopulatedOneofGroup(mask, body, oneofGroups); group != "" {
		resp := missingMaskedFieldResponse(group)
		return &resp
	}
	return nil
}

// wildcardMissingField returns the first spec field that update_mask=* requires but the
// body does not carry. The wildcard expands to every settable leaf, and — unlike a bare
// message mask — the API then demands each one be present (probed against a real
// workspace: * with a create-shaped body is rejected field by field). The required set is
// the leaf paths of `allowed`: an entry with no more-specific entry beneath it, a oneof
// group counting as satisfied by any of its members.
func wildcardMissingField(body map[string]any, allowed []string, oneofGroups map[string][]string) string {
	var required []string
	for _, p := range allowed {
		if !strings.HasPrefix(p, "spec.") {
			// "spec" itself and the initial_* specs are not spec leaves.
			continue
		}
		isParent := false
		for _, q := range allowed {
			if q != p && strings.HasPrefix(q, p+".") {
				isParent = true
				break
			}
		}
		if !isParent {
			required = append(required, p)
		}
	}
	slices.Sort(required)
	for _, p := range required {
		if members, ok := oneofGroups[p]; ok {
			satisfied := false
			for _, m := range members {
				if bodyHasPath(body, strings.Split(m, ".")) {
					satisfied = true
					break
				}
			}
			if !satisfied {
				return p
			}
			continue
		}
		if !bodyHasPath(body, strings.Split(p, ".")) {
			return p
		}
	}
	return ""
}

func (s *FakeWorkspace) PostgresEndpointUpdate(req Request, name string) Response {
	if resp := validateUpdateMask(req, endpointUpdateMaskPaths, endpointOneofGroups); resp != nil {
		return *resp
	}

	defer s.LockUnlock()()

	endpoint, exists := s.PostgresEndpoints[name]
	if !exists {
		return postgresNotFoundResponse(s, "endpoint")
	}

	var updateEndpoint postgres.Endpoint
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateEndpoint); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	// Apply updates from spec to status
	if updateEndpoint.Spec != nil {
		if endpoint.Status == nil {
			endpoint.Status = &postgres.EndpointStatus{}
		}
		if updateEndpoint.Spec.AutoscalingLimitMinCu != 0 {
			endpoint.Status.AutoscalingLimitMinCu = updateEndpoint.Spec.AutoscalingLimitMinCu
		}
		if updateEndpoint.Spec.AutoscalingLimitMaxCu != 0 {
			endpoint.Status.AutoscalingLimitMaxCu = updateEndpoint.Spec.AutoscalingLimitMaxCu
		}
		mask, body := req.URL.Query().Get("update_mask"), requestBodyMap(req)
		if mask == "" || maskSetsGroup(mask, "spec.suspension", endpointOneofGroups["spec.suspension"]) {
			if updateEndpoint.Spec.NoSuspension {
				endpoint.Status.SuspendTimeoutDuration = nil
			} else if updateEndpoint.Spec.SuspendTimeoutDuration != nil {
				endpoint.Status.SuspendTimeoutDuration = updateEndpoint.Spec.SuspendTimeoutDuration
			}
		}
		// update_mask=spec with disabled omitted keeps it (probed against a real workspace
		// on 2026-11-19); a field mask naming it with the field omitted is rejected
		// earlier, by missingMaskedField.
		if maskApplies(mask, body, "spec.disabled") {
			endpoint.Status.Disabled = updateEndpoint.Spec.Disabled
		}
		if maskApplies(mask, body, "spec.settings.pg_settings") {
			endpoint.Status.Settings = &postgres.EndpointSettings{PgSettings: updateEndpoint.Spec.Settings.PgSettings}
		}
	}

	endpoint.Spec = echoedSpec(endpoint.Spec, req.Body, req.URL.Query().Get("update_mask"), endpointOneofGroups)
	endpoint.UpdateTime = nowTime(s)
	s.PostgresEndpoints[name] = endpoint

	return Response{
		Body: s.createOperationLocked(endpoint.Name, endpoint),
	}
}

// PostgresEndpointDelete deletes a postgres endpoint.
func (s *FakeWorkspace) PostgresEndpointDelete(name string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresEndpoints[name]; !exists {
		return postgresNotFoundResponse(s, "endpoint")
	}

	// Endpoints the server provisioned implicitly (the primary read-write
	// endpoint on every branch) cannot be deleted independently; they are
	// removed when the parent branch is deleted. Matches the real backend's
	// error payload including the declarative_context=MANAGED_BY_PARENT marker.
	if s.postgresImplicitEndpoints[name] {
		return postgresManagedByParentErrorResponse(s, fmt.Sprintf("Cannot delete read-write endpoint '%s'. Read-write endpoints cannot be deleted.", name))
	}

	delete(s.PostgresEndpoints, name)
	delete(s.postgresImplicitEndpoints, name)

	return Response{
		Body: s.createOperationLocked(name, nil),
	}
}

// PostgresDatabaseCreate creates a new postgres database.
//
// When replaceExisting is true, an existing database with the same ID is updated
// in place instead of returning ALREADY_EXISTS. This mirrors the backend behavior
// that lets users bring an already-existing database under management.
func (s *FakeWorkspace) PostgresDatabaseCreate(req Request, parent, databaseID string, replaceExisting bool) Response {
	defer s.LockUnlock()()

	if databaseID == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'database_id' is required, expected non-default value (not "")!`)
	}

	// Check if parent branch exists
	if _, exists := s.PostgresBranches[parent]; !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	var database postgres.Database
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &database); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	// The real Lakebase API requires the owning role on create and rejects an empty
	// one with this exact error (verified on aws-ucws 2026-07-13). The fake does
	// not synthesize a default, matching that behavior.
	if database.Spec == nil || database.Spec.Role == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'database.spec.role' is required, expected non-default value (not "")!`)
	}

	name := fmt.Sprintf("%s/databases/%s", parent, databaseID)

	existing, exists := s.PostgresDatabases[name]
	if exists && !replaceExisting {
		// The real Lakebase API returns 400 BAD_REQUEST (not 409) for a duplicate
		// create, the same as postgres_roles. Match it so the conflict a bundle hits
		// on a pre-existing database looks the same.
		return apiError(400, "BAD_REQUEST", "database with that name already exists")
	}

	now := nowTime(s)
	if exists {
		// Preserve identifying / output-only fields; apply incoming spec to status.
		status := &postgres.DatabaseDatabaseStatus{
			DatabaseId:       databaseID,
			PostgresDatabase: database.Spec.PostgresDatabase,
			Role:             database.Spec.Role,
		}
		existing.UpdateTime = now
		existing.Status = status
		existing.Spec = echoedSpec[postgres.DatabaseDatabaseSpec](nil, req.Body, "", nil)
		s.PostgresDatabases[name] = existing

		return Response{
			Body: s.createOperationLocked(existing.Name, existing),
		}
	}

	database.Name = name
	database.DatabaseId = databaseID
	database.Parent = parent
	database.CreateTime = now
	database.UpdateTime = now

	// Mirror spec onto status.
	status := &postgres.DatabaseDatabaseStatus{
		DatabaseId:       databaseID,
		PostgresDatabase: database.Spec.PostgresDatabase,
		Role:             database.Spec.Role,
	}
	database.Status = status
	database.Spec = echoedSpec[postgres.DatabaseDatabaseSpec](nil, req.Body, "", nil)

	s.PostgresDatabases[name] = database

	return Response{
		Body: s.createOperationLocked(database.Name, database),
	}
}

// PostgresDatabaseGet retrieves a postgres database by name.
func (s *FakeWorkspace) PostgresDatabaseGet(name string) Response {
	defer s.LockUnlock()()

	// Extract project and branch names from database name
	// Format: projects/{project}/branches/{branch}/databases/{database}
	parts := strings.Split(name, "/branches/")
	if len(parts) == 2 {
		projectName := parts[0]
		if _, exists := s.PostgresProjects[projectName]; !exists {
			return postgresNotFoundResponse(s, "project")
		}
		branchParts := strings.Split(parts[1], "/databases/")
		if len(branchParts) == 2 {
			branchName := projectName + "/branches/" + branchParts[0]
			if _, exists := s.PostgresBranches[branchName]; !exists {
				return postgresNotFoundResponse(s, "branch")
			}
		}
	}

	database, exists := s.PostgresDatabases[name]
	if !exists {
		return postgresNotFoundResponse(s, "database")
	}

	return Response{
		Body: database,
	}
}

// PostgresDatabaseList lists all postgres databases for a branch.
func (s *FakeWorkspace) PostgresDatabaseList(req Request, parent string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresBranches[parent]; !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	items := listChildren(s.PostgresDatabases, parent+"/databases/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: postgres.ListDatabasesResponse{
		Databases:     page,
		NextPageToken: token,
	}}
}

// PostgresDatabaseUpdate updates a postgres database.
func (s *FakeWorkspace) PostgresDatabaseUpdate(req Request, name string) Response {
	if resp := validateDatabaseUpdate(req); resp != nil {
		return *resp
	}

	defer s.LockUnlock()()

	database, exists := s.PostgresDatabases[name]
	if !exists {
		return postgresNotFoundResponse(s, "database")
	}

	var updateDatabase postgres.Database
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateDatabase); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	if updateDatabase.Spec != nil {
		// Preserve database_id which is derived from the resource name.
		databaseID := ""
		if database.Status != nil {
			databaseID = database.Status.DatabaseId
		}
		paths := maskPaths(req.URL.Query().Get("update_mask"))
		database.Status = applyDatabaseSpecMask(database.Status, databaseStatusFromSpec(updateDatabase.Spec), paths, requestBodyMap(req))
		database.Status.DatabaseId = databaseID
	}

	database.Spec = echoedSpec(database.Spec, req.Body, req.URL.Query().Get("update_mask"), nil)
	database.UpdateTime = nowTime(s)
	s.PostgresDatabases[name] = database

	return Response{
		Body: s.createOperationLocked(database.Name, database),
	}
}

// databaseStatusFromSpec mirrors the real Postgres Database server's behavior of
// echoing the spec onto Status.
func databaseStatusFromSpec(spec *postgres.DatabaseDatabaseSpec) *postgres.DatabaseDatabaseStatus {
	status := &postgres.DatabaseDatabaseStatus{}
	if spec == nil {
		return status
	}
	status.PostgresDatabase = spec.PostgresDatabase
	status.Role = spec.Role
	return status
}

// validateDatabaseUpdate mirrors what the real API rejects on a database update. Probed
// against a real workspace on 2026-12-05: a mask covering role (spec, * or spec.role)
// needs a non-empty role in the body; update_mask=* and a named leaf need every field
// they cover in the body, while update_mask=spec accepts a body with only role.
func validateDatabaseUpdate(req Request) *Response {
	body := requestBodyMap(req)
	covers := func(path string, wholeSpec bool) bool {
		for entry := range strings.SplitSeq(req.URL.Query().Get("update_mask"), ",") {
			entry = strings.TrimSpace(entry)
			if entry == "*" || entry == path || (wholeSpec && entry == "spec") {
				return true
			}
		}
		return false
	}
	if role, _ := specMapGet(body, []string{"spec", "role"}); covers("spec.role", true) && (role == nil || role == "") {
		resp := apiError(400, "INVALID_PARAMETER_VALUE", `Field 'spec.role' is required, expected non-default value (not "")!`)
		return &resp
	}
	if covers("spec.postgres_database", false) && !bodyHasPath(body, []string{"spec", "postgres_database"}) {
		resp := missingMaskedFieldResponse("spec.postgres_database")
		return &resp
	}
	return nil
}

// applyDatabaseSpecMask applies the fields named in paths (the update_mask) from
// desired onto existing. Paths are relative to the Database and "spec."-prefixed. The
// whole-spec mask and the wildcard apply the fields the body carries and keep the rest, as
// the real API does (probed 2026-12-05). An empty mask does the same only so that
// dresources' TestAll, which sends no mask, keeps working; the real API rejects it (see
// maskApplies).
func applyDatabaseSpecMask(existing, desired *postgres.DatabaseDatabaseStatus, paths []string, body map[string]any) *postgres.DatabaseDatabaseStatus {
	if existing == nil {
		return desired
	}
	var leaves []string
	for _, p := range paths {
		if p != "spec" && p != "*" {
			leaves = append(leaves, p)
			continue
		}
		for _, field := range []string{"spec.postgres_database", "spec.role"} {
			if bodyHasPath(body, strings.Split(field, ".")) {
				leaves = append(leaves, field)
			}
		}
	}
	if len(paths) == 0 {
		return applyDatabaseSpecMask(existing, desired, []string{"spec"}, body)
	}
	result := *existing
	for _, p := range leaves {
		switch strings.TrimPrefix(p, "spec.") {
		case "postgres_database":
			result.PostgresDatabase = desired.PostgresDatabase
		case "role":
			result.Role = desired.Role
		}
	}
	return &result
}

// PostgresDatabaseDelete deletes a postgres database.
func (s *FakeWorkspace) PostgresDatabaseDelete(name string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresDatabases[name]; !exists {
		return postgresNotFoundResponse(s, "database")
	}

	for key := range s.PostgresCdfConfigs {
		if strings.HasPrefix(key, name+"/cdf-configs/") {
			delete(s.PostgresCdfConfigs, key)
		}
	}
	delete(s.PostgresDatabases, name)
	// The Data API is a sub-resource of the database and goes away with it.
	delete(s.PostgresDataApis, name+dataApiSuffix)

	return Response{
		Body: s.createOperationLocked(name, nil),
	}
}

// dataApiSuffix is the final segment of a Data API's resource name:
// "projects/{project_id}/branches/{branch_id}/databases/{database_id}/data-api".
const dataApiSuffix = "/data-api"

// dataApiUpdateMaskPaths is the update_mask the fake accepts: the whole spec,
// which is what the CLI sends. The real API also accepts leaf paths, which reset
// an omitted field instead of keeping it; the CLI never sends them, so the fake
// does not model them.
var dataApiUpdateMaskPaths = []string{"spec"}

// dataApiNotEnabledMessage is the message the real API answers a get, update, or
// delete with when the database's Data API is not enabled.
const dataApiNotEnabledMessage = "Data API is not enabled for this database"

// dataApiNotEnabledResponse is the 404 the real API returns for a Data API that
// is not enabled.
func dataApiNotEnabledResponse() Response {
	return apiError(404, "NOT_FOUND", dataApiNotEnabledMessage)
}

// readWriteEndpointLocked returns the read-write endpoint of a branch (caller
// must hold lock).
func (s *FakeWorkspace) readWriteEndpointLocked(branchName string) (postgres.Endpoint, bool) {
	prefix := branchName + "/endpoints/"
	for name, endpoint := range s.PostgresEndpoints {
		if strings.HasPrefix(name, prefix) && endpoint.Status != nil && endpoint.Status.EndpointType == postgres.EndpointTypeEndpointTypeReadWrite {
			return endpoint, true
		}
	}
	return postgres.Endpoint{}, false
}

// withDataApiURLLocked returns the Data API with status.url set the way the real
// API reports it: https://{read-write endpoint host}/api/2.0/workspace/{workspace
// ID}/rest/{Postgres database name}. It is derived from the current endpoint and
// database on every response rather than stored. The caller must hold the lock
// and have passed dataApiPreconditionLocked.
func (s *FakeWorkspace) withDataApiURLLocked(dataApi postgres.DataApi) postgres.DataApi {
	branchName, _, _ := strings.Cut(dataApi.Parent, "/databases/")
	endpoint, _ := s.readWriteEndpointLocked(branchName)
	database := s.PostgresDatabases[dataApi.Parent]

	status := *dataApi.Status
	status.Url = fmt.Sprintf("https://%s/api/2.0/workspace/%d/rest/%s", endpoint.Status.Hosts.Host, TestWorkspaceID, database.Status.PostgresDatabase)
	dataApi.Status = &status
	return dataApi
}

// dataApiPreconditionLocked returns the error the API answers a Data API create,
// get, or update with when its database is missing (404) or the database's
// branch has no read-write endpoint (400), which the backend requires to serve
// the Data API. Returns nil when the request may proceed (caller must hold lock).
func (s *FakeWorkspace) dataApiPreconditionLocked(databaseName string) *Response {
	// Project and branch deletion do not cascade to databases in this fake, so
	// check the ancestors first, as PostgresDatabaseGet does.
	branchName, _, _ := strings.Cut(databaseName, "/databases/")
	projectName, _, _ := strings.Cut(branchName, "/branches/")
	if _, exists := s.PostgresProjects[projectName]; !exists {
		resp := postgresNotFoundResponse(s, "project")
		return &resp
	}
	if _, exists := s.PostgresBranches[branchName]; !exists {
		resp := postgresNotFoundResponse(s, "branch")
		return &resp
	}
	if _, exists := s.PostgresDatabases[databaseName]; !exists {
		resp := postgresNotFoundResponse(s, "database")
		return &resp
	}
	if _, ok := s.readWriteEndpointLocked(branchName); !ok {
		resp := apiError(400, "BAD_REQUEST", "Data API requires a read-write endpoint on branch "+branchName)
		return &resp
	}
	return nil
}

// dataApiDefaultStatus is the status the real API reports right after enabling
// the Data API with only db_schemas set: the server defaults, which the status
// echoes because it reports every setting in effect.
func dataApiDefaultStatus() *postgres.DataApiDataApiStatus {
	return &postgres.DataApiDataApiStatus{
		AvailableSchemas:         []string{"public"},
		DbAggregatesEnabled:      true,
		DbSchemas:                []string{"public"},
		JwtRoleClaimKey:          ".sub",
		OpenapiMode:              postgres.OpenApiModeOpenApiModeDisabled,
		ServerCorsAllowedOrigins: []string{"none"},
	}
}

// applyDataApiSpec returns the status after applying the fields the spec sets,
// the way the real API applies a create or an update_mask=spec update: a field
// the request omits keeps its current value.
func applyDataApiSpec(current *postgres.DataApiDataApiStatus, spec *postgres.DataApiDataApiSpec) *postgres.DataApiDataApiStatus {
	status := *current
	status.ForceSendFields = slices.Clone(current.ForceSendFields)
	if spec == nil {
		return &status
	}
	applyDataApiBool(&status, spec, "DbAggregatesEnabled", &status.DbAggregatesEnabled, spec.DbAggregatesEnabled)
	applyDataApiBool(&status, spec, "ServerTimingEnabled", &status.ServerTimingEnabled, spec.ServerTimingEnabled)
	if spec.DbExtraSearchPath != nil {
		status.DbExtraSearchPath = spec.DbExtraSearchPath
	}
	if spec.DbMaxRows != 0 {
		status.DbMaxRows = spec.DbMaxRows
	}
	if spec.DbSchemas != nil {
		status.DbSchemas = spec.DbSchemas
	}
	if spec.JwtCacheMaxLifetime != nil {
		status.JwtCacheMaxLifetime = spec.JwtCacheMaxLifetime
	}
	if spec.JwtRoleClaimKey != "" {
		status.JwtRoleClaimKey = spec.JwtRoleClaimKey
	}
	if spec.OpenapiMode != "" {
		status.OpenapiMode = spec.OpenapiMode
	}
	if spec.ServerCorsAllowedOrigins != nil {
		status.ServerCorsAllowedOrigins = spec.ServerCorsAllowedOrigins
	}
	return &status
}

// applyDataApiBool sets a bool status field when the spec sets it. A false sent
// explicitly is recorded in the spec's ForceSendFields, so it counts as set. Once
// set, the real API reports the bool even when it is false, so the status forces
// it too; a bool that was never set and is false is omitted.
func applyDataApiBool(status *postgres.DataApiDataApiStatus, spec *postgres.DataApiDataApiSpec, field string, dst *bool, value bool) {
	if !value && !slices.Contains(spec.ForceSendFields, field) {
		return
	}
	*dst = value
	if !slices.Contains(status.ForceSendFields, field) {
		status.ForceSendFields = append(status.ForceSendFields, field)
	}
}

// PostgresDataApiCreate enables the Data API on a database. At most one Data API
// exists per database, so a second create returns ALREADY_EXISTS.
func (s *FakeWorkspace) PostgresDataApiCreate(req Request, parent string) Response {
	defer s.LockUnlock()()

	if errResp := s.dataApiPreconditionLocked(parent); errResp != nil {
		return *errResp
	}

	name := parent + dataApiSuffix
	if _, exists := s.PostgresDataApis[name]; exists {
		return apiError(409, "ALREADY_EXISTS", "Data API is already enabled for this database")
	}

	var dataApi postgres.DataApi
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &dataApi); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	// The real API rejects enabling the Data API with an empty spec. A field sent
	// explicitly with its zero value is recorded in ForceSendFields, so it counts.
	if dataApi.Spec == nil || reflect.ValueOf(*dataApi.Spec).IsZero() {
		return apiError(400, "INVALID_PARAMETER_VALUE", "Field 'data_api' is required and must contain at least one subfield with a non-default value!")
	}

	now := nowTime(s)
	dataApi.Name = name
	dataApi.Parent = parent
	dataApi.CreateTime = now
	dataApi.UpdateTime = now
	dataApi.Status = applyDataApiSpec(dataApiDefaultStatus(), dataApi.Spec)
	// spec is INPUT_ONLY: GET only returns status.
	dataApi.Spec = nil

	s.PostgresDataApis[name] = dataApi

	return Response{
		Body: s.createOperationLocked(name, s.withDataApiURLLocked(dataApi)),
	}
}

// PostgresDataApiGet retrieves the Data API of a database.
func (s *FakeWorkspace) PostgresDataApiGet(name string) Response {
	defer s.LockUnlock()()

	if errResp := s.dataApiPreconditionLocked(strings.TrimSuffix(name, dataApiSuffix)); errResp != nil {
		return *errResp
	}

	dataApi, exists := s.PostgresDataApis[name]
	if !exists {
		return dataApiNotEnabledResponse()
	}

	return Response{
		Body: s.withDataApiURLLocked(dataApi),
	}
}

// PostgresDataApiUpdate updates the Data API configuration of a database.
func (s *FakeWorkspace) PostgresDataApiUpdate(req Request, name string) Response {
	if resp := validateUpdateMask(req, dataApiUpdateMaskPaths, nil); resp != nil {
		return *resp
	}

	defer s.LockUnlock()()

	if errResp := s.dataApiPreconditionLocked(strings.TrimSuffix(name, dataApiSuffix)); errResp != nil {
		return *errResp
	}

	dataApi, exists := s.PostgresDataApis[name]
	if !exists {
		return dataApiNotEnabledResponse()
	}

	var updateDataApi postgres.DataApi
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateDataApi); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	// The "spec" mask keeps the current value of a field the request omits.
	dataApi.Status = applyDataApiSpec(dataApi.Status, updateDataApi.Spec)
	dataApi.UpdateTime = nowTime(s)
	s.PostgresDataApis[name] = dataApi

	return Response{
		Body: s.createOperationLocked(name, s.withDataApiURLLocked(dataApi)),
	}
}

// PostgresDataApiDelete disables the Data API of a database. The database and
// its data are not affected.
func (s *FakeWorkspace) PostgresDataApiDelete(name string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresDataApis[name]; !exists {
		return dataApiNotEnabledResponse()
	}

	delete(s.PostgresDataApis, name)

	return Response{
		Body: s.createOperationLocked(name, nil),
	}
}

// PostgresCatalogCreate creates a new postgres catalog.
func (s *FakeWorkspace) PostgresCatalogCreate(req Request, catalogID string) Response {
	defer s.LockUnlock()()

	if catalogID == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'catalog_id' is required, expected non-default value (not "")!`)
	}

	// The SDK sends request.Catalog (the inner struct) as the body — NOT a
	// {"catalog": ...} wrapper. Unmarshal directly into postgres.Catalog.
	var catalog postgres.Catalog
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &catalog); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	name := "catalogs/" + catalogID

	// The catalog id is the Unity Catalog catalog name, unique in the metastore.
	_, pgExists := s.PostgresCatalogs[name]
	_, ucExists := s.Catalogs[catalogID]
	if pgExists || ucExists {
		return apiError(400, "CATALOG_ALREADY_EXISTS", fmt.Sprintf("Catalog '%s' already exists", catalogID))
	}

	// The real API returns neither create_time nor update_time for a catalog.
	catalog.CreateTime = nil
	catalog.UpdateTime = nil
	catalog.Name = name
	catalog.CatalogId = catalogID
	catalog.Uid = s.nextUUID()

	status := &postgres.CatalogCatalogStatus{}
	if catalog.Spec != nil {
		status.Branch = catalog.Spec.Branch
		status.PostgresDatabase = catalog.Spec.PostgresDatabase
		// Project portion of the status is "projects/{project_id}", derived
		// from the branch name "projects/{project_id}/branches/{branch_id}".
		if idx := strings.Index(catalog.Spec.Branch, "/branches/"); idx > 0 {
			status.Project = catalog.Spec.Branch[:idx]
		}
	}
	catalog.Status = status

	// Real API only returns status on GET (no spec). Match that to keep
	// acceptance test output stable between local and cloud.
	catalog.Spec = nil

	s.PostgresCatalogs[name] = catalog

	s.registerOnlineCatalogLocked(catalogID)

	return Response{Body: s.createOperationLocked(name, catalog)}
}

// PostgresCatalogGet retrieves a postgres catalog by name.
func (s *FakeWorkspace) PostgresCatalogGet(name string) Response {
	defer s.LockUnlock()()

	catalog, exists := s.PostgresCatalogs[name]
	if !exists {
		return postgresNotFoundResponse(s, "catalog")
	}
	return Response{Body: catalog}
}

// PostgresCatalogDelete deletes a postgres catalog.
func (s *FakeWorkspace) PostgresCatalogDelete(name string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresCatalogs[name]; !exists {
		return postgresNotFoundResponse(s, "catalog")
	}
	delete(s.PostgresCatalogs, name)
	delete(s.Catalogs, strings.TrimPrefix(name, "catalogs/"))
	return Response{Body: s.createOperationLocked(name, nil)}
}

// roleIDPattern matches a valid postgres role_id per RFC 1123: lowercase letters,
// numbers and hyphens; 4-63 chars; must start with a letter.
var roleIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{3,62}$`)

// roleStatusFromSpec mirrors the real Postgres Role server's behavior of echoing
// the spec onto Status (plus default-deriving fields the user did not specify).
func roleStatusFromSpec(spec *postgres.RoleRoleSpec) *postgres.RoleRoleStatus {
	status := &postgres.RoleRoleStatus{}
	if spec == nil {
		return status
	}
	status.PostgresRole = spec.PostgresRole
	status.MembershipRoles = spec.MembershipRoles
	status.IdentityType = spec.IdentityType
	if status.IdentityType == "" {
		// Server returns IDENTITY_TYPE_UNSPECIFIED for plain Postgres roles.
		status.IdentityType = "IDENTITY_TYPE_UNSPECIFIED"
	}
	status.AuthMethod = spec.AuthMethod
	if status.AuthMethod == "" {
		// Server derives auth_method from identity_type when the user omits it:
		// see SDK comment on postgres.RoleRoleSpec.AuthMethod.
		switch spec.IdentityType {
		case postgres.RoleIdentityTypeGroup:
			status.AuthMethod = postgres.RoleAuthMethodNoLogin
		case postgres.RoleIdentityTypeUser, postgres.RoleIdentityTypeServicePrincipal:
			status.AuthMethod = postgres.RoleAuthMethodLakebaseOauthV1
		default:
			status.AuthMethod = postgres.RoleAuthMethodPgPasswordScramSha256
		}
	}
	// Real server always echoes an attributes block (all-false when unspecified).
	attrs := &postgres.RoleAttributes{
		ForceSendFields: []string{"Bypassrls", "Createdb", "Createrole"},
	}
	if spec.Attributes != nil {
		attrs.Bypassrls = spec.Attributes.Bypassrls
		attrs.Createdb = spec.Attributes.Createdb
		attrs.Createrole = spec.Attributes.Createrole
	}
	status.Attributes = attrs
	return status
}

// PostgresRoleCreate creates a new postgres role.
//
// When replaceExisting is true, an existing role with the same ID is updated in
// place instead of returning ALREADY_EXISTS. This mirrors the backend behavior
// that lets users bring an inherited/pre-existing role under management.
func (s *FakeWorkspace) PostgresRoleCreate(req Request, parent, roleID string, replaceExisting bool) Response {
	defer s.LockUnlock()()

	// Check if parent branch exists
	if _, exists := s.PostgresBranches[parent]; !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	// When role_id is empty the real API generates one; mirror that here so the
	// CLI's "let the server pick" path is exercised by tests.
	if roleID == "" {
		roleID = "role-" + s.nextUUID()[:8]
	}
	if !roleIDPattern.MatchString(roleID) {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			`Field 'role_id' must be 4-63 characters, start with a lowercase letter, and contain only lowercase letters, numbers and hyphens (RFC 1123).`)
	}

	var role postgres.Role
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &role); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	name := fmt.Sprintf("%s/roles/%s", parent, roleID)

	existing, exists := s.PostgresRoles[name]
	if exists && !replaceExisting {
		// The real Lakebase API returns 400 BAD_REQUEST (not 409) for a duplicate
		// role, with this message (verified on dogfood 2026-06-10). Match it so the
		// conflict a bundle hits on an inherited/pre-existing role looks the same.
		return apiError(400, "BAD_REQUEST", "role with that name already exists")
	}

	now := nowTime(s)
	if exists {
		// Preserve identifying / output-only fields; apply incoming spec to status.
		existing.UpdateTime = now
		existing.Status = roleStatusFromSpec(role.Spec)
		existing.Status.RoleId = roleID
		existing.Spec = echoedSpec[postgres.RoleRoleSpec](nil, req.Body, "", nil, roleInputOnlySpecFields...)
		s.PostgresRoles[name] = existing

		return Response{
			Body: s.createOperationLocked(existing.Name, existing),
		}
	}

	role.Name = name
	role.RoleId = roleID
	role.Parent = parent
	role.CreateTime = now
	role.UpdateTime = now

	role.Status = roleStatusFromSpec(role.Spec)
	role.Status.RoleId = roleID
	role.Spec = echoedSpec[postgres.RoleRoleSpec](nil, req.Body, "", nil, roleInputOnlySpecFields...)

	s.PostgresRoles[name] = role

	return Response{
		Body: s.createOperationLocked(role.Name, role),
	}
}

// PostgresRoleGet retrieves a postgres role by name.
func (s *FakeWorkspace) PostgresRoleGet(name string) Response {
	defer s.LockUnlock()()

	// Extract project and branch names from role name
	// Format: projects/{project}/branches/{branch}/roles/{role}
	parts := strings.Split(name, "/branches/")
	if len(parts) == 2 {
		projectName := parts[0]
		if _, exists := s.PostgresProjects[projectName]; !exists {
			return postgresNotFoundResponse(s, "project")
		}
		branchParts := strings.Split(parts[1], "/roles/")
		if len(branchParts) == 2 {
			branchName := projectName + "/branches/" + branchParts[0]
			if _, exists := s.PostgresBranches[branchName]; !exists {
				return postgresNotFoundResponse(s, "branch")
			}
		}
	}

	role, exists := s.PostgresRoles[name]
	if !exists {
		return postgresNotFoundResponse(s, "role")
	}

	return Response{
		Body: role,
	}
}

// PostgresRoleList lists all postgres roles for a branch.
func (s *FakeWorkspace) PostgresRoleList(req Request, parent string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresBranches[parent]; !exists {
		return postgresNotFoundResponse(s, "branch")
	}

	items := listChildren(s.PostgresRoles, parent+"/roles/")
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: postgres.ListRolesResponse{
		Roles:         page,
		NextPageToken: token,
	}}
}

// PostgresRoleUpdate updates a postgres role. The update_mask query parameter
// selects which spec fields to apply, and the body must carry every field the mask
// names (see missingMaskedField and missingRoleAttribute).
func (s *FakeWorkspace) PostgresRoleUpdate(req Request, name string) Response {
	if path := missingMaskedField(req, nil); path != "" {
		return missingMaskedFieldResponse(path)
	}
	if path := missingRoleAttribute(req); path != "" {
		return missingMaskedFieldResponse(path)
	}

	defer s.LockUnlock()()

	role, exists := s.PostgresRoles[name]
	if !exists {
		return postgresNotFoundResponse(s, "role")
	}

	var updateRole postgres.Role
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &updateRole); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	if updateRole.Spec != nil {
		// Preserve role_id which is derived from the resource name.
		roleID := ""
		if role.Status != nil {
			roleID = role.Status.RoleId
		}
		paths := maskPaths(req.URL.Query().Get("update_mask"))
		role.Status = applyRoleSpecMask(role.Status, roleStatusFromSpec(updateRole.Spec), paths, requestBodyMap(req))
		role.Status.RoleId = roleID
	}

	role.Spec = echoedSpec(role.Spec, req.Body, req.URL.Query().Get("update_mask"), nil, roleInputOnlySpecFields...)
	role.UpdateTime = nowTime(s)
	s.PostgresRoles[name] = role

	return Response{
		Body: s.createOperationLocked(role.Name, role),
	}
}

// applyRoleSpecMask applies the fields named in paths (the update_mask) from
// desired onto existing. Paths are relative to the Role and "spec."-prefixed, and an
// empty paths slice replaces everything.
//
// The bare path "spec" is a patch, as probed against a real workspace on 2026-11-19:
// it applies the attributes the body carries, keeps an omitted one, and clears an
// omitted membership_roles. A path under attributes applies that one attribute; the
// real backend masks at the leaf (verified on dogfood 2026-06-16 —
// update_mask=spec.attributes.createdb leaves the sibling attributes untouched).
func applyRoleSpecMask(existing, desired *postgres.RoleRoleStatus, paths []string, body map[string]any) *postgres.RoleRoleStatus {
	if len(paths) == 0 || existing == nil {
		return desired
	}
	var expanded []string
	for _, p := range paths {
		if p != "spec" && p != "*" {
			expanded = append(expanded, p)
			continue
		}
		expanded = append(expanded, "spec.membership_roles")
		// postgres_role, auth_method and identity_type are immutable, and the backend
		// silently ignores them under the whole-spec mask.
		for _, leaf := range roleAttributeMaskPaths {
			if bodyHasPath(body, strings.Split(leaf, ".")) {
				expanded = append(expanded, leaf)
			}
		}
	}
	result := *existing
	attrs := postgres.RoleAttributes{ForceSendFields: []string{"Bypassrls", "Createdb", "Createrole"}}
	if existing.Attributes != nil {
		attrs.Bypassrls, attrs.Createdb, attrs.Createrole = existing.Attributes.Bypassrls, existing.Attributes.Createdb, existing.Attributes.Createrole
	}
	for _, p := range expanded {
		switch strings.TrimPrefix(p, "spec.") {
		case "postgres_role":
			result.PostgresRole = desired.PostgresRole
		case "auth_method":
			result.AuthMethod = desired.AuthMethod
		case "identity_type":
			result.IdentityType = desired.IdentityType
		case "membership_roles":
			result.MembershipRoles = desired.MembershipRoles
		case "attributes":
			attrs = *desired.Attributes
		case "attributes.bypassrls":
			attrs.Bypassrls = desired.Attributes.Bypassrls
		case "attributes.createdb":
			attrs.Createdb = desired.Attributes.Createdb
		case "attributes.createrole":
			attrs.Createrole = desired.Attributes.Createrole
		}
	}
	result.Attributes = &attrs
	return &result
}

// PostgresRoleDelete deletes a postgres role.
func (s *FakeWorkspace) PostgresRoleDelete(name string) Response {
	defer s.LockUnlock()()

	if _, exists := s.PostgresRoles[name]; !exists {
		return postgresNotFoundResponse(s, "role")
	}

	delete(s.PostgresRoles, name)
	delete(s.postgresRolePasswords, name)

	return Response{
		Body: s.createOperationLocked(name, nil),
	}
}

func revealPostgresRolePassword(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	name := strings.TrimSuffix(postgresName(req), "/password")
	role, ok := s.PostgresRoles[name]
	if !ok {
		return postgresNotFoundResponse(req.Workspace, "role")
	}
	if role.Status.AuthMethod != postgres.RoleAuthMethodPgPasswordScramSha256 {
		return apiError(400, "BAD_REQUEST", "Role does not use password authentication")
	}
	if s.postgresRolePasswords[name] == "" {
		s.postgresRolePasswords[name] = req.Workspace.nextUUID()
	}
	return postgres.RevealRolePasswordResponse{Password: s.postgresRolePasswords[name]}
}

// PostgresOperationGet retrieves a postgres operation by name.
func (s *FakeWorkspace) PostgresOperationGet(name string) Response {
	defer s.LockUnlock()()

	operation, exists := s.PostgresOperations[name]
	if !exists {
		return postgresNotFoundResponse(s, "operation")
	}

	return Response{
		Body: operation,
	}
}

// createOperationLocked creates and stores an operation (caller must hold lock).
func (s *FakeWorkspace) createOperationLocked(resourceName string, response any) postgres.Operation {
	// Determine resource type from name for metadata @type.
	// Check the more specific suffixes first since database/role/endpoint names
	// also contain "/branches/".
	resourceType := "Project"
	switch {
	case strings.HasPrefix(resourceName, "migrations/"):
		resourceType = "Migration"
	case strings.HasPrefix(resourceName, "catalogs/"):
		resourceType = "Catalog"
	case strings.HasPrefix(resourceName, "synced_tables/"):
		resourceType = "SyncedTable"
	case strings.HasSuffix(resourceName, "/snapshot-schedule"):
		resourceType = "SnapshotSchedule"
	case strings.HasSuffix(resourceName, dataApiSuffix):
		resourceType = "DataApi"
	case strings.Contains(resourceName, "/endpoints/"):
		resourceType = "Endpoint"
	case strings.Contains(resourceName, "/databases/"):
		resourceType = "Database"
	case strings.Contains(resourceName, "/roles/"):
		resourceType = "Role"
	case strings.Contains(resourceName, "/branches/"):
		resourceType = "Branch"
	}

	return s.createTypedOperationLocked(resourceName, resourceType, response)
}

// Snapshot and CDF operations live under their parent, so its name alone
// cannot identify the operation's metadata type.
func (s *FakeWorkspace) createTypedOperationLocked(
	parent, resourceType string, response any,
) postgres.Operation {
	operationName := parent + "/operations/" + s.nextUUID()
	op := postgres.Operation{
		Name:     operationName,
		Done:     true,
		Metadata: fmt.Appendf(nil, `{"@type":"type.googleapis.com/databricks.postgres.v1.%sOperationMetadata"}`, resourceType),
	}
	if response != nil {
		data, _ := json.Marshal(response)
		op.Response = data
	} else {
		// For delete operations, provide Empty response with @type
		op.Response = []byte(`{"@type":"type.googleapis.com/google.protobuf.Empty"}`)
	}

	s.PostgresOperations[operationName] = op
	return op
}

// PostgresSyncedTableCreate creates a new postgres synced table.
func (s *FakeWorkspace) PostgresSyncedTableCreate(req Request, syncedTableID string) Response {
	defer s.LockUnlock()()

	if syncedTableID == "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", `Field 'synced_table_id' is required, expected non-default value (not "")!`)
	}

	var table postgres.SyncedTable
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &table); err != nil {
			return Response{
				StatusCode: 400,
				Body:       fmt.Sprintf("cannot unmarshal request body: %v", err),
			}
		}
	}

	name := "synced_tables/" + syncedTableID

	if _, exists := s.PostgresSyncedTables[name]; exists {
		return apiError(409, "ALREADY_EXISTS", "synced table with such id already exists")
	}
	table.Name = name
	table.Uid = s.nextUUID()
	table.CreateTime = nowTime(s)

	// GET on the real API returns only status; clear spec to match.
	table.Spec = nil
	table.Status = &postgres.SyncedTableSyncedTableStatus{
		DetailedState:                 postgres.SyncedTableStateSyncedTableOnline,
		UnityCatalogProvisioningState: postgres.ProvisioningInfoStateActive,
	}

	s.PostgresSyncedTables[name] = table

	return Response{Body: s.createOperationLocked(name, table)}
}

// PostgresSyncedTableGet retrieves a postgres synced table by name.
func (s *FakeWorkspace) PostgresSyncedTableGet(name string) Response {
	defer s.LockUnlock()()

	table, exists := s.PostgresSyncedTables[name]
	if !exists {
		return postgresNotFoundResponse(s, "synced table")
	}
	return Response{Body: table}
}

// PostgresSyncedTableDelete deletes a postgres synced table. When the workspace
// simulates eventual consistency, deletion is asynchronous and slow: the record is
// not removed but left in DELETING, so GET keeps returning it and a create for the
// same name keeps hitting 409 — the stuck-teardown race WaitAfterDelete waits out.
// Otherwise (the default, and terraform, which recreates without polling) it is
// removed immediately.
func (s *FakeWorkspace) PostgresSyncedTableDelete(name string) Response {
	defer s.LockUnlock()()

	table, exists := s.PostgresSyncedTables[name]
	if !exists {
		return postgresNotFoundResponse(s, "synced table")
	}

	if !s.eventualConsistency {
		delete(s.PostgresSyncedTables, name)
		return Response{Body: s.createOperationLocked(name, nil)}
	}

	if table.Status == nil {
		table.Status = &postgres.SyncedTableSyncedTableStatus{}
	}
	table.Status.DetailedState = postgres.SyncedTableStateSyncedTableOffline
	table.Status.UnityCatalogProvisioningState = postgres.ProvisioningInfoStateDeleting
	s.PostgresSyncedTables[name] = table

	return Response{Body: s.createOperationLocked(name, nil)}
}

// createDefaultBranchLocked creates a default branch for a project (caller must hold lock).
// The default branch is named "production" to match cloud API behavior.
func (s *FakeWorkspace) createDefaultBranchLocked(projectName string) {
	now := nowTime(s)
	branchUID := "br-" + s.nextUUID()[:20]
	branchName := projectName + "/branches/production"

	defaultBranch := postgres.Branch{
		Name:       branchName,
		BranchId:   "production",
		Parent:     projectName,
		Uid:        branchUID,
		CreateTime: now,
		UpdateTime: now,
		Status: &postgres.BranchStatus{
			BranchId:         "production",
			CurrentState:     postgres.BranchStatusStateReady,
			StateChangeTime:  now,
			Default:          true,
			IsProtected:      false,
			LogicalSizeBytes: 0,
			ForceSendFields:  []string{"Default", "IsProtected", "LogicalSizeBytes"},
		},
	}

	s.PostgresBranches[branchName] = defaultBranch
	s.postgresImplicitBranches[branchName] = true

	// Each branch implicitly provisions a primary read-write endpoint.
	s.createDefaultEndpointLocked(branchName)
}

// createDefaultEndpointLocked creates the implicit primary read-write endpoint for
// a branch (caller must hold lock). The endpoint is named "primary" to match cloud
// API behavior.
func (s *FakeWorkspace) createDefaultEndpointLocked(branchName string) {
	now := nowTime(s)
	endpointName := branchName + "/endpoints/primary"

	// Inherit default endpoint settings from the project where available.
	var (
		minCu, maxCu   float64
		suspendTimeout *duration.Duration
		projectName    = strings.Split(branchName, "/branches/")[0]
	)
	if project, ok := s.PostgresProjects[projectName]; ok {
		if project.Status != nil && project.Status.DefaultEndpointSettings != nil {
			minCu = project.Status.DefaultEndpointSettings.AutoscalingLimitMinCu
			maxCu = project.Status.DefaultEndpointSettings.AutoscalingLimitMaxCu
			suspendTimeout = project.Status.DefaultEndpointSettings.SuspendTimeoutDuration
		}
	}

	endpointUID := "ep-" + s.nextUUID()[:20]
	host := endpointUID + ".database.us-east-1.cloud.databricks.com"

	s.PostgresEndpoints[endpointName] = postgres.Endpoint{
		Name:       endpointName,
		EndpointId: "primary",
		Parent:     branchName,
		Uid:        endpointUID,
		CreateTime: now,
		UpdateTime: now,
		Status: &postgres.EndpointStatus{
			EndpointId:             "primary",
			EndpointType:           postgres.EndpointTypeEndpointTypeReadWrite,
			CurrentState:           postgres.EndpointStatusStateActive,
			Disabled:               false,
			Settings:               &postgres.EndpointSettings{},
			AutoscalingLimitMinCu:  minCu,
			AutoscalingLimitMaxCu:  maxCu,
			SuspendTimeoutDuration: suspendTimeout,
			// Primary read-write endpoint exposes only the read-write host;
			// read_only_host is set on read-only endpoints created later.
			Hosts: &postgres.EndpointHosts{Host: host},
			Group: &postgres.EndpointGroupStatus{
				Max:             1,
				Min:             1,
				ForceSendFields: []string{"EnableReadableSecondaries"},
			},
			ForceSendFields: []string{"Disabled"},
		},
	}
	s.postgresImplicitEndpoints[endpointName] = true
}

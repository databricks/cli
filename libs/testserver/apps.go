package testserver

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

const (
	appStatusRunningMessage     = "App has status: App is running"
	appStatusUnavailableMessage = "App status is unavailable."
)

// appUpdateMaskFields are the fields the Apps API accepts in an update's update_mask, as its
// error for any other field lists them (seen on AWS, 2026-12-22).
var appUpdateMaskFields = []string{
	"description",
	"budget_policy_id",
	"usage_policy_id",
	"resources",
	"user_api_scopes",
	"compute_size",
	"compute_min_instances",
	"compute_max_instances",
	"compute_autoscaling",
	"git_repository",
	"git_source",
	"telemetry_export_destinations",
	"forward_user_access_token",
	"compatibility_flags",
	"compute_generation",
	"custom_domains",
	"source_code_path",
}

// setUcSecurableKinds mimics the platform computing an output-only
// securable_kind (e.g. TABLE_DELTA) for UC TABLE securables. The client never
// sends it, but the backend returns it on every read; VOLUME and other
// securable types get none. See https://github.com/databricks/cli/issues/6342
func setUcSecurableKinds(app *apps.App) {
	for _, res := range app.Resources {
		if res.UcSecurable != nil && res.UcSecurable.SecurableType == apps.AppResourceUcSecurableUcSecurableTypeTable {
			res.UcSecurable.SecurableKind = "TABLE_DELTA"
		}
	}
}

func (s *FakeWorkspace) AppsCreateUpdate(req Request, name string) Response {
	var updateReq apps.AsyncUpdateAppRequest
	if err := json.Unmarshal(req.Body, &updateReq); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	// The real API rejects source_code_path in the UpdateApp body at any value.
	if updateReq.App != nil {
		var rawBody struct {
			App json.RawMessage `json:"app"`
		}
		if err := json.Unmarshal(req.Body, &rawBody); err == nil {
			var appFields map[string]json.RawMessage
			if err := json.Unmarshal(rawBody.App, &appFields); err == nil {
				if _, ok := appFields["source_code_path"]; ok {
					return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
						"deployment_source.source_code_path cannot be set on UpdateApp.")
				}
			}
		}
	}

	// The real API rejects any other field in update_mask with this error: the immutable
	// compute_type, a dotted path, a field with a space around it. It takes "*", which the
	// fake accepts without applying anything, and an empty mask, which changes nothing
	// (seen on AWS, 2026-12-22).
	if updateReq.UpdateMask != "" && updateReq.UpdateMask != "*" {
		fields := strings.Split(updateReq.UpdateMask, ",")
		for _, field := range fields {
			if !slices.Contains(appUpdateMaskFields, field) {
				return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
					"Invalid update mask. Only "+strings.Join(appUpdateMaskFields, ", ")+
						" are allowed. Supplied update mask: "+strings.Join(fields, ", "))
			}
		}
	}

	defer s.LockUnlock()()

	existing, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	if isAppStarting(existing) {
		return appUpdateWhileStarting(name)
	}

	if updateReq.App != nil {
		// Convert both to maps and apply only the fields listed in update_mask.
		existingJSON, err := json.Marshal(existing)
		if err != nil {
			return Response{Body: fmt.Sprintf("internal error: %s", err), StatusCode: http.StatusInternalServerError}
		}
		var existingMap map[string]any
		if err := json.Unmarshal(existingJSON, &existingMap); err != nil {
			return Response{Body: fmt.Sprintf("internal error: %s", err), StatusCode: http.StatusInternalServerError}
		}

		updateJSON, err := json.Marshal(updateReq.App)
		if err != nil {
			return Response{Body: fmt.Sprintf("internal error: %s", err), StatusCode: http.StatusInternalServerError}
		}
		var updateMap map[string]any
		if err := json.Unmarshal(updateJSON, &updateMap); err != nil {
			return Response{Body: fmt.Sprintf("internal error: %s", err), StatusCode: http.StatusInternalServerError}
		}

		for field := range strings.SplitSeq(updateReq.UpdateMask, ",") {
			field = strings.TrimSpace(field)
			// Like the real API, a masked field absent from the body is cleared.
			if v, ok := updateMap[field]; ok {
				existingMap[field] = v
			} else {
				delete(existingMap, field)
			}
		}

		merged, err := json.Marshal(existingMap)
		if err != nil {
			return Response{Body: fmt.Sprintf("internal error: %s", err), StatusCode: http.StatusInternalServerError}
		}
		// Unmarshal into a fresh struct so that cleared fields are not retained.
		var updated apps.App
		if err := json.Unmarshal(merged, &updated); err != nil {
			return Response{Body: fmt.Sprintf("internal error: %s", err), StatusCode: http.StatusInternalServerError}
		}
		// Once compute_min_instances and compute_max_instances are set (the API takes them only
		// together), the app is scalable, and the real API rejects an update that clears both,
		// even when they were set by an earlier update rather than at create (seen on AWS, Azure
		// and GCP, 2026-12-17).
		isScalable := existing.ComputeMinInstances != 0 || existing.ComputeMaxInstances != 0
		if isScalable && updated.ComputeMinInstances == 0 && updated.ComputeMaxInstances == 0 {
			return apiError(http.StatusBadRequest, "BAD_REQUEST", "App "+name+
				" cannot have horizontal scaling disabled. Apps created as scalable cannot be downgraded to non-scalable.")
		}
		existing = updated
	}
	setUcSecurableKinds(&existing)
	s.Apps[name] = existing

	return Response{
		Body: apps.AppUpdate{
			Status: &apps.AppUpdateUpdateStatus{
				State: apps.AppUpdateUpdateStatusUpdateStateSucceeded,
			},
		},
	}
}

func (s *FakeWorkspace) AppsGetUpdate(_ Request, name string) Response {
	defer s.LockUnlock()()

	_, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	return Response{
		Body: apps.AppUpdate{
			Status: &apps.AppUpdateUpdateStatus{
				State: apps.AppUpdateUpdateStatusUpdateStateSucceeded,
			},
		},
	}
}

func (s *FakeWorkspace) AppsCreateDeployment(req Request, name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	// The messages for a starting compute in this file are the real API's, as seen on AWS.
	if isAppStarting(app) {
		return apiError(http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("Cannot deploy app %s as it is not in RUNNING state: it is still starting. "+
				"Please wait until it is RUNNING and try again.", name))
	}

	var deployment apps.AppDeployment
	if err := json.Unmarshal(req.Body, &deployment); err != nil {
		return Response{StatusCode: 500, Body: fmt.Sprintf("internal error: %s", err)}
	}

	deployment.DeploymentId = fmt.Sprintf("deploy-%d", s.nextID())
	deployment.Status = &apps.AppDeploymentStatus{
		State:   apps.AppDeploymentStateSucceeded,
		Message: "Deployment succeeded",
	}

	// The backend returns env vars with their name only: value and value_from are never
	// read back, neither from get-deployment nor from the app's active_deployment. Mask
	// them before storing so every read path agrees. See https://github.com/databricks/cli/issues/7301
	for i, ev := range deployment.EnvVars {
		deployment.EnvVars[i] = apps.EnvVar{Name: ev.Name}
	}

	s.recordAppFindings(name, &deployment)
	app.ActiveDeployment = &deployment
	app.DefaultSourceCodePath = deployment.SourceCodePath
	s.Apps[name] = app

	return Response{Body: deployment}
}

func (s *FakeWorkspace) AppsGetDeployment(_ Request, name, deploymentID string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	if app.ActiveDeployment == nil || app.ActiveDeployment.DeploymentId != deploymentID {
		return Response{StatusCode: 404}
	}

	return Response{Body: app.ActiveDeployment}
}

func (s *FakeWorkspace) AppsStart(_ Request, name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	if app.ComputeStatus != nil && (app.ComputeStatus.State == apps.ComputeStateActive || app.ComputeStatus.State == apps.ComputeStateStarting) {
		return apiError(400, "BAD_REQUEST",
			fmt.Sprintf("Cannot start app %s as its compute is in %s state. App compute needs to be STOPPED to start.", name, app.ComputeStatus.State))
	}

	app.ComputeStatus = appComputeStarting()
	// Starting the compute brings the application up.
	app.AppStatus = &apps.ApplicationStatus{
		State:   "RUNNING",
		Message: appStatusRunningMessage,
	}
	s.Apps[name] = app

	return Response{Body: app}
}

func (s *FakeWorkspace) AppsStop(_ Request, name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	// The backend rejects a stop of stopped compute, as it does a start of active compute.
	if app.ComputeStatus != nil && app.ComputeStatus.State == apps.ComputeStateStopped {
		return apiError(400, "BAD_REQUEST",
			fmt.Sprintf("Cannot stop app %s as its compute is in STOPPED state. App compute needs to be ACTIVE to stop.", name))
	}

	app.ComputeStatus = &apps.ComputeStatus{
		State:   apps.ComputeStateStopped,
		Message: "Start the app compute to deploy the app.",
	}
	// Stopping the compute takes the application down.
	app.AppStatus = &apps.ApplicationStatus{
		State:   "UNAVAILABLE",
		Message: appStatusUnavailableMessage,
	}
	// The backend clears both deployments on stop for the apps these fixtures use,
	// so the deploy-only fields read back empty. Match that so drift tests are realistic.
	app.ActiveDeployment = nil
	app.PendingDeployment = nil
	s.Apps[name] = app

	return Response{Body: app}
}

// AppsUpdateThumbnail sets thumbnail_url, the only trace of the image the real API returns.
func (s *FakeWorkspace) AppsUpdateThumbnail(name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}
	app.ThumbnailUrl = "/ajax-api/2.0/thumbnails/raw/apps/" + app.Id + "/SMALL_DEFAULT.png"
	s.Apps[name] = app

	return Response{Body: apps.AppThumbnail{}}
}

// AppsDeleteThumbnail clears thumbnail_url.
func (s *FakeWorkspace) AppsDeleteThumbnail(name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}
	app.ThumbnailUrl = ""
	s.Apps[name] = app

	return Response{}
}

// AppsGet returns the app, keeping DELETING resources visible so callers can
// observe transient state (matches the cloud DELETE lifecycle).
func (s *FakeWorkspace) AppsGet(name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	// A teardown that rejected a create ends on the second read after it, as on the next create:
	// one read still finds the app DELETING, and a deploy that waits by reading sees it end.
	if ok && s.appCreateRejectedWhileDeleting[name] {
		if s.appReadWhileDeleting[name] {
			s.deleteApp(name)
			ok = false
		} else {
			s.appReadWhileDeleting[name] = true
		}
	}
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Resource apps.App not found: %v", name)},
		}
	}

	// A starting compute reports STARTING once, so a command that waits for ACTIVE polls again.
	if isAppStarting(app) {
		active := app
		active.ComputeStatus = &apps.ComputeStatus{
			State:   apps.ComputeStateActive,
			Message: "App compute is active.",
		}
		s.Apps[name] = active
	}

	return Response{Body: app}
}

// appComputeStarting is the compute of an app that a create or start just returned.
func appComputeStarting() *apps.ComputeStatus {
	return &apps.ComputeStatus{
		State:   apps.ComputeStateStarting,
		Message: "App compute is starting.",
	}
}

// appUpdateWhileStarting is the refusal of an update, synchronous or not, while the compute starts.
func appUpdateWhileStarting(name string) Response {
	return apiError(http.StatusBadRequest, "BAD_REQUEST",
		fmt.Sprintf("Cannot update app %s as its compute is in STARTING state. "+
			"App compute needs to be ACTIVE or STOPPED to update.", name))
}

func isAppStarting(app apps.App) bool {
	return app.ComputeStatus != nil && app.ComputeStatus.State == apps.ComputeStateStarting
}

// AppsDelete simulates the real Apps DELETE lifecycle: the first DELETE flips
// the app into DELETING state (without removing it), and a second DELETE while
// still in DELETING returns 400 with the exact cloud error message.
func (s *FakeWorkspace) AppsDelete(name string) Response {
	defer s.LockUnlock()()

	app, ok := s.Apps[name]
	if !ok {
		return Response{StatusCode: 404}
	}

	if app.ComputeStatus != nil && (app.ComputeStatus.State == apps.ComputeStateDeleting || app.ComputeStatus.State == apps.ComputeStateStarting) {
		return apiError(http.StatusBadRequest, "BAD_REQUEST",
			fmt.Sprintf("Cannot delete app %s as it is not terminal with state %s, "+
				"and was updated less than 20 minutes ago. Please wait before trying again.", name, app.ComputeStatus.State))
	}

	app.ComputeStatus = &apps.ComputeStatus{
		State:   apps.ComputeStateDeleting,
		Message: "App is being deleted.",
	}
	app.AppStatus = &apps.ApplicationStatus{
		State:   "UNAVAILABLE",
		Message: appStatusUnavailableMessage,
	}
	s.Apps[name] = app

	return Response{}
}

func (s *FakeWorkspace) AppsUpsert(req Request, name string) Response {
	var app apps.App

	if err := json.Unmarshal(req.Body, &app); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	defer s.LockUnlock()()

	// Only a create leaves the compute STARTING; an update reports it ACTIVE.
	creating := name == ""
	if !creating {
		existing, ok := s.Apps[name]
		if !ok {
			return Response{
				StatusCode: 404,
			}
		}
		if isAppStarting(existing) {
			return appUpdateWhileStarting(name)
		}
		// An update keeps the app's service principal (read on dogfood 2026-12-18), so
		// its grants on jobs keep their key.
		app.ServicePrincipalClientId = existing.ServicePrincipalClientId
		app.ServicePrincipalId = existing.ServicePrincipalId
		app.ServicePrincipalName = existing.ServicePrincipalName
	} else {
		name = app.Name
		if name == "" {
			return Response{
				StatusCode: 400,
				Body:       "name is required",
			}
		}
		// Check if app already exists on create. An app that is DELETING still holds its
		// name. The error is the real API's (seen on AWS, 2026-12-22).
		if existing, exists := s.Apps[name]; exists {
			deleting := existing.ComputeStatus != nil && existing.ComputeStatus.State == apps.ComputeStateDeleting
			// A deleted app is gone a few seconds after the delete. The fake has no clock, so
			// the teardown ends after the first create it rejects: a read that follows still
			// finds the app DELETING, and the next create finds the name free.
			if !deleting || !s.appCreateRejectedWhileDeleting[name] {
				if deleting {
					s.appCreateRejectedWhileDeleting[name] = true
				}
				return apiError(http.StatusConflict, "ALREADY_EXISTS",
					"Failed to create app "+name+". An app with the same name already exists.")
			}
			s.deleteApp(name)
		}
		// Some workspaces reject a deployment source on CreateApp, so the fake does too:
		// the CLI must pass source_code_path and git_source to the Deploy API only.
		if app.SourceCodePath != "" || app.GitSource != nil {
			return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
				"Setting deployment_source on CreateApp is not enabled in this workspace")
		}
	}

	// The test workspaces accept compute_type and drop it: no read returns it, nor
	// effective_compute_type (seen on AWS, 2026-12-22).
	app.ComputeType = ""
	app.ForceSendFields = slices.DeleteFunc(app.ForceSendFields, func(f string) bool { return f == "ComputeType" })

	// A no_compute app is created without running compute, so on cloud it
	// reports an UNAVAILABLE application status until it is started.
	if req.URL.Query().Get("no_compute") == "true" {
		app.AppStatus = &apps.ApplicationStatus{
			State:   "UNAVAILABLE",
			Message: appStatusUnavailableMessage,
		}
		app.ComputeStatus = &apps.ComputeStatus{
			State:   apps.ComputeStateStopped,
			Message: "App compute is stopped.",
		}
	} else {
		app.AppStatus = &apps.ApplicationStatus{
			State:   "RUNNING",
			Message: "Application is running.",
		}
		if creating {
			app.ComputeStatus = appComputeStarting()
		} else {
			app.ComputeStatus = &apps.ComputeStatus{
				State:   apps.ComputeStateActive,
				Message: "App compute is active.",
			}
		}

		// Simulate the apps platform side effect: when an app is created, it is deployed with the default source code path.
		deployment := apps.AppDeployment{
			SourceCodePath: "/Workspace/Users/tester@databricks.com/" + name,
		}

		deployment.DeploymentId = fmt.Sprintf("deploy-%d", s.nextID())
		deployment.Status = &apps.AppDeploymentStatus{
			State:   apps.AppDeploymentStateSucceeded,
			Message: "Deployment succeeded",
		}

		app.ActiveDeployment = &deployment
		app.DefaultSourceCodePath = deployment.SourceCodePath
	}

	app.Url = name + "-123.cloud.databricksapps.com"
	app.Id = strconv.Itoa(len(s.Apps) + 1000)
	// The bundle reads these back after a lost create request, to tell the app that request made
	// from one that predates the deploy or that someone else created.
	if existing, ok := s.Apps[name]; ok {
		app.CreateTime = existing.CreateTime
		app.Creator = existing.Creator
	} else {
		app.CreateTime = time.Unix(0, s.nowNano()).UTC().Format(time.RFC3339)
		app.Creator = s.MeUser(req.Token).UserName
	}

	if app.ComputeSize == "" {
		app.ComputeSize = "MEDIUM"
	}

	// The platform enables user access token forwarding regardless of what the
	// request asked for, so the remote always reports true.
	app.ForwardUserAccessToken = true

	// Assign a service principal to the app, mimicking the real platform.
	if app.ServicePrincipalClientId == "" {
		app.ServicePrincipalClientId = s.nextUUID()
		app.ServicePrincipalId = s.nextID()
		app.ServicePrincipalName = "app-" + name
	}

	// Simulate the apps platform side effect: when an app references a job
	// with a permission, the platform grants that permission to the app's
	// service principal on the referenced resource.
	for _, res := range app.Resources {
		if res.Job == nil {
			continue
		}
		// The job keeps its owner: dogfood grants CAN_MANAGE for IS_OWNER (read
		// 2026-12-17).
		level := iam.PermissionLevel(res.Job.Permission)
		if level == "IS_OWNER" {
			level = "CAN_MANAGE"
		}
		// Dogfood keys the grant by the service principal's application ID and shows its
		// name as the display name (read 2026-12-18), so a job permission that names the
		// app's service_principal_client_id is the same entry. What the grant does to a job
		// that the service principal owns isn't modeled: only an admin can make it the
		// owner, so it wasn't read.
		s.upsertPermission("jobs", res.Job.Id, iam.AccessControlResponse{
			ServicePrincipalName: app.ServicePrincipalClientId,
			DisplayName:          app.ServicePrincipalName,
			AllPermissions: []iam.Permission{{
				PermissionLevel: level,
				ForceSendFields: []string{"Inherited"},
			}},
		})
	}

	setUcSecurableKinds(&app)

	s.Apps[name] = app
	return Response{
		Body: app,
	}
}

// deleteApp ends an app's teardown: the app, its permissions and its deployment findings are gone.
func (s *FakeWorkspace) deleteApp(name string) {
	delete(s.Apps, name)
	delete(s.Permissions, "/apps/"+name)
	prefix := "apps/" + name + "/deployments/"
	maps.DeleteFunc(s.deploymentFindings,
		func(parent string, _ []apps.AppDeploymentScanFinding) bool {
			return strings.HasPrefix(parent, prefix)
		})
	delete(s.appCreateRejectedWhileDeleting, name)
	delete(s.appReadWhileDeleting, name)
	delete(s.appListedWhileDeleting, name)
}

// AppsList lists the apps, DELETING ones too. A deleted app is gone about a minute after the
// delete (AWS, 2026-12); the fake has no clock, so a DELETING app is gone on the list after the
// first one that found it DELETING. Only a list's first page advances teardowns: one between its
// pages would shift what the next page holds.
func (s *FakeWorkspace) AppsList(req Request) Response {
	defer s.LockUnlock()()

	q := req.URL.Query()
	if q.Get("page_token") == "" {
		for _, name := range slices.Sorted(maps.Keys(s.Apps)) {
			app := s.Apps[name]
			if app.ComputeStatus == nil || app.ComputeStatus.State != apps.ComputeStateDeleting {
				continue
			}
			if s.appListedWhileDeleting[name] {
				s.deleteApp(name)
			} else {
				s.appListedWhileDeleting[name] = true
			}
		}
	}
	var items []apps.App
	for _, name := range slices.Sorted(maps.Keys(s.Apps)) {
		items = append(items, s.Apps[name])
	}
	size, _ := strconv.Atoi(q.Get("page_size"))
	page, token, invalid := pageFromToken(items, cmp.Or(size, 100), q.Get("page_token"))
	if invalid != nil {
		return *invalid
	}
	return Response{Body: apps.ListAppsResponse{Apps: page, NextPageToken: token}}
}

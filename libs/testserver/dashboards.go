package testserver

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

// Generate 32 character hex string for dashboard ID
func generateDashboardId() (string, error) {
	randomBytes := make([]byte, 16)
	_, err := rand.Read(randomBytes)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(randomBytes), nil
}

// Transform the serialized dashboard to mimic remote behavior.
func transformSerializedDashboard(serializedDashboard, datasetCatalog, datasetSchema string) string {
	decoder := json.NewDecoder(strings.NewReader(serializedDashboard))
	decoder.UseNumber()
	var dashboardContent map[string]any
	if decoder.Decode(&dashboardContent) != nil {
		return serializedDashboard
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return serializedDashboard
	}

	// Track whether we modify the parsed content below.
	mutated := false

	// Lakeview's undocumented page default applies only when pageType is absent.
	if pages, ok := dashboardContent["pages"].([]any); ok {
		for _, page := range pages {
			if pageMap, ok := page.(map[string]any); ok {
				if _, exists := pageMap["pageType"]; !exists {
					pageMap["pageType"] = "PAGE_TYPE_CANVAS"
					mutated = true
				}
			}
		}
	}

	// Apply dataset_catalog and dataset_schema overrides to all datasets
	if datasets, ok := dashboardContent["datasets"].([]any); ok {
		for _, dataset := range datasets {
			if datasetMap, ok := dataset.(map[string]any); ok {
				if datasetCatalog != "" {
					datasetMap["catalog"] = datasetCatalog
					mutated = true
				}
				if datasetSchema != "" {
					datasetMap["schema"] = datasetSchema
					mutated = true
				}
			}
		}
	}

	// Cloud returns the serialized dashboard verbatim, except it re-serializes
	// the content when it injects the fields above and canonicalizes an empty
	// object to "{}" (both verified against cloud). Marshaling the parsed content
	// covers both: a mutated object re-serializes and an empty object yields "{}".
	result := serializedDashboard
	if mutated || len(dashboardContent) == 0 {
		updatedContent, err := json.Marshal(dashboardContent)
		if err != nil {
			return serializedDashboard
		}
		result = string(updatedContent)
	}

	// Cloud always terminates the stored dashboard with a single trailing newline.
	if !strings.HasSuffix(result, "\n") {
		result += "\n"
	}
	return result
}

type publishedDashboard struct {
	dashboards.PublishedDashboard
	definition string
}

func (s *FakeWorkspace) DashboardList(req Request) Response {
	defer s.LockUnlock()()

	showTrashed := req.URL.Query().Get("show_trashed") == "true"
	var items []dashboards.Dashboard
	for _, value := range s.Dashboards.values {
		d := value.ReadStrong()
		if !showTrashed && d.LifecycleState == dashboards.LifecycleStateTrashed {
			continue
		}
		// Lakeview lists only summary fields, even when the view is omitted.
		items = append(items, dashboards.Dashboard{
			DashboardId:    d.DashboardId,
			CreateTime:     d.CreateTime,
			DisplayName:    d.DisplayName,
			LifecycleState: d.LifecycleState,
			WarehouseId:    d.WarehouseId,
		})
	}
	slices.SortFunc(items, func(a, b dashboards.Dashboard) int {
		return cmp.Or(cmp.Compare(a.DisplayName, b.DisplayName),
			cmp.Compare(a.DashboardId, b.DashboardId))
	})
	page, token, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: dashboards.ListDashboardsResponse{
		Dashboards: page, NextPageToken: token,
	}}
}

func (s *FakeWorkspace) DashboardMigrate(req Request) Response {
	var migrate dashboards.MigrateDashboardRequest
	if err := json.Unmarshal(req.Body, &migrate); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	defer s.LockUnlock()()
	if _, ok := s.Dashboards.ReadStrong(migrate.SourceDashboardId); ok {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"Source is already a Lakeview dashboard")
	}
	// The API retired migration from legacy SQL dashboards.
	return apiError(400, "BAD_REQUEST", "Legacy dashboard migration is no longer supported")
}

func (s *FakeWorkspace) DashboardRevert(req Request) Response {
	var revert dashboards.RevertDashboardRequest
	if err := json.Unmarshal(req.Body, &revert); err != nil {
		return apiError(400, "MALFORMED_REQUEST", err.Error())
	}
	defer s.LockUnlock()()
	id := req.Vars["dashboard_id"]
	published, ok := s.PublishedDashboards[id]
	if !ok {
		return resourceNotFound[dashboards.PublishedDashboard](id)
	}
	draft, _ := s.Dashboards.ReadStrong(id)
	// A workspace delete can free the path for a different dashboard.
	entry, ok := s.dashboardEntry(draft.Path)
	if !ok || entry.Info.ResourceId != id {
		return resourceNotFound[dashboards.Dashboard](id)
	}
	if revert.Etag != "" && revert.Etag != draft.Etag {
		return apiError(409, "ABORTED", "The draft has been modified")
	}

	// Revert restores the definition, keeping the draft's other settings.
	updated := *draft
	if failure, ok := updated.bumpEtag(); !ok {
		return failure
	}
	updated.UpdateTime = nextTimestamp()
	updated.SerializedDashboard = published.definition
	updated.InputSerializedDashboard = published.definition
	s.Dashboards.Write(id, &updated)
	entry.Data = []byte(updated.SerializedDashboard)
	s.files[entry.Info.Path] = entry
	return Response{Body: dashboards.RevertDashboardResponse{Dashboard: &updated.Dashboard}}
}

func (s *FakeWorkspace) DashboardGet(req Request) Response {
	defer s.LockUnlock()()

	dashboardId := req.Vars["dashboard_id"]
	// Read applies eventual consistency: the first GET after a create returns nil
	// (404) to simulate propagation delay. Updates are immediately visible.
	ptr, ok := s.Dashboards.Read(dashboardId)
	if !ok || ptr == nil {
		return Response{StatusCode: 404}
	}
	return Response{Body: *ptr}
}

func (s *FakeWorkspace) DashboardCreate(req Request) Response {
	defer s.LockUnlock()()

	var dashboard dashboards.Dashboard
	if err := json.Unmarshal(req.Body, &dashboard); err != nil {
		return Response{
			StatusCode: 400,
		}
	}

	// Default to user's home directory if parent_path is not provided (matches cloud behavior)
	if dashboard.ParentPath == "" {
		dashboard.ParentPath = "/Users/" + s.CurrentUser().UserName
	}

	if _, ok := s.directories[dashboard.ParentPath]; !ok {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": fmt.Sprintf("Path (%s) doesn't exist.", dashboard.ParentPath),
			},
		}
	}

	var err error
	dashboard.DashboardId, err = generateDashboardId()
	if err != nil {
		return Response{
			StatusCode: 500,
			Body: map[string]string{
				"message": "Failed to generate dashboard ID",
			},
		}
	}

	// All dashboards are active by default:
	dashboard.LifecycleState = dashboards.LifecycleStateActive

	// Remove /Workspace prefix from parent_path. This matches the remote behavior.
	if strings.HasPrefix(dashboard.ParentPath, "/Workspace/") {
		dashboard.ParentPath = strings.TrimPrefix(dashboard.ParentPath, "/Workspace")
	}

	// Change path field if parent_path is provided
	if dashboard.ParentPath != "" {
		dashboard.Path = dashboard.ParentPath + "/" + dashboard.DisplayName + ".lvdash.json"
	}

	workspacePath := path.Join("/Workspace", dashboard.Path)
	if _, exists := s.files[workspacePath]; exists {
		return apiError(http.StatusConflict, "ALREADY_EXISTS",
			fmt.Sprintf("A node with name '%s' already exists under the specified parent", dashboard.DisplayName))
	}

	dashboard.CreateTime = nextTimestamp()
	dashboard.UpdateTime = dashboard.CreateTime

	inputSerializedDashboard := dashboard.SerializedDashboard

	// Extract dataset_catalog and dataset_schema from query parameters
	datasetCatalog := req.URL.Query().Get("dataset_catalog")
	datasetSchema := req.URL.Query().Get("dataset_schema")

	// Parse serializedDashboard into json and put it back as a string
	if dashboard.SerializedDashboard != "" {
		dashboard.SerializedDashboard = transformSerializedDashboard(dashboard.SerializedDashboard, datasetCatalog, datasetSchema)
	}
	dashboard.Etag = "80611980"

	// Write so that, when eventual consistency is enabled, the first GET after this
	// create returns 404.
	s.Dashboards.Write(dashboard.DashboardId, &fakeDashboard{
		Dashboard:                dashboard,
		InputSerializedDashboard: inputSerializedDashboard,
	})

	s.Schedules[dashboard.DashboardId] = map[string]*dashboardSchedule{}
	s.files[workspacePath] = FileEntry{
		Info: workspace.ObjectInfo{
			ObjectType: "DASHBOARD",
			// Include the /Workspace prefix for workspace get-status API.
			Path:       workspacePath,
			ResourceId: dashboard.DashboardId,
		},
		Data: []byte(dashboard.SerializedDashboard),
	}

	return Response{
		Body: dashboard,
	}
}

func (s *FakeWorkspace) DashboardUpdate(req Request) Response {
	defer s.LockUnlock()()

	var updateReq dashboards.Dashboard
	if err := json.Unmarshal(req.Body, &updateReq); err != nil {
		return Response{
			StatusCode: 400,
		}
	}

	dashboardId := req.Vars["dashboard_id"]
	dashboard, ok := s.Dashboards.ReadStrong(dashboardId)
	if !ok || dashboard.LifecycleState == dashboards.LifecycleStateTrashed {
		return Response{StatusCode: 404}
	}
	updated := *dashboard
	if updateReq.Etag != "" && updateReq.Etag != dashboard.Etag {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "ABORTED",
				"message":    "The dashboard was modified. Fetch it again before updating.",
			},
		}
	}
	if resp, ok := updated.bumpEtag(); !ok {
		return resp
	}

	if updateReq.SerializedDashboard != updated.InputSerializedDashboard {
		updated.InputSerializedDashboard = updateReq.SerializedDashboard
	}

	// Update the dashboard.
	if updateReq.DisplayName != "" {
		updated.DisplayName = updateReq.DisplayName
		dir := path.Dir(updated.Path)
		base := updateReq.DisplayName + ".lvdash.json"
		s.moveDashboardFile(updated.Path, path.Join(dir, base), dashboardId)
		updated.Path = path.Join(dir, base)
	}
	if updateReq.SerializedDashboard != "" {
		// Extract dataset_catalog and dataset_schema from query parameters
		datasetCatalog := req.URL.Query().Get("dataset_catalog")
		datasetSchema := req.URL.Query().Get("dataset_schema")
		updated.SerializedDashboard = transformSerializedDashboard(updateReq.SerializedDashboard, datasetCatalog, datasetSchema)
	}
	updated.WarehouseId = updateReq.WarehouseId
	updated.UpdateTime = nextTimestamp()

	// Write stages a stale value: like a real backend, the first read after an update
	// returns the pre-update value. Tests that read right after an update wait for the
	// new value with a content-aware retry (retry --until / --until-not).
	s.Dashboards.Write(dashboardId, &updated)

	return Response{
		Body: updated,
	}
}

func (s *FakeWorkspace) DashboardPublish(req Request) Response {
	defer s.LockUnlock()()

	var publishReq dashboards.PublishRequest
	if err := json.Unmarshal(req.Body, &publishReq); err != nil {
		return Response{
			StatusCode: 400,
		}
	}

	dashboardId := req.Vars["dashboard_id"]
	dashboard, ok := s.Dashboards.ReadStrong(dashboardId)
	if !ok || dashboard.LifecycleState == dashboards.LifecycleStateTrashed {
		return Response{StatusCode: 404}
	}

	published := dashboards.PublishedDashboard{
		WarehouseId:        dashboard.WarehouseId,
		DisplayName:        dashboard.DisplayName,
		EmbedCredentials:   publishReq.EmbedCredentials,
		RevisionCreateTime: nextTimestamp(),
		ForceSendFields:    []string{"EmbedCredentials"},
	}

	if publishReq.WarehouseId != "" {
		published.WarehouseId = publishReq.WarehouseId
	}
	s.PublishedDashboards[dashboardId] = publishedDashboard{
		PublishedDashboard: published,
		definition:         dashboard.SerializedDashboard,
	}
	return Response{Body: published}
}

func (s *FakeWorkspace) DashboardTrash(req Request) Response {
	defer s.LockUnlock()()

	dashboardId := req.Vars["dashboard_id"]
	dashboard, ok := s.Dashboards.ReadStrong(dashboardId)
	if !ok {
		return Response{
			StatusCode: 404,
		}
	}
	// The cloud answers a trash of an already-trashed dashboard with 404 NOT_FOUND (AWS, 2026-12).
	if dashboard.LifecycleState == dashboards.LifecycleStateTrashed {
		return apiError(404, "NOT_FOUND",
			fmt.Sprintf("dashboard [dashboards/%s] lifecycle state [TRASHED] is not among the accepted states [Set(ACTIVE)]", dashboardId))
	}

	// The dashboard is marked as trashed and moved to the trash, which frees its path.
	s.moveDashboardFile(dashboard.Path, "", dashboardId)
	s.Dashboards.Put(dashboardId, &fakeDashboard{
		Etag:           dashboard.Etag,
		DashboardId:    dashboardId,
		LifecycleState: dashboards.LifecycleStateTrashed,
		ParentPath:     path.Join("/Users", s.CurrentUser().UserName, "Trash"),
	})

	// The published dashboard is deleted.
	delete(s.PublishedDashboards, dashboardId)
	delete(s.Schedules, dashboardId)

	return Response{
		Body: *dashboard,
	}
}

func (s *FakeWorkspace) DashboardUnpublish(req Request) Response {
	defer s.LockUnlock()()

	dashboardId := req.Vars["dashboard_id"]
	if _, ok := s.Dashboards.ReadStrong(dashboardId); !ok {
		return Response{
			StatusCode: 404,
		}
	}

	// Delete the published dashboard entry.
	delete(s.PublishedDashboards, dashboardId)
	for _, schedule := range s.Schedules[dashboardId] {
		if schedule.PauseStatus != dashboards.SchedulePauseStatusPaused {
			schedule.PauseStatus = dashboards.SchedulePauseStatusPaused
			schedule.touch()
		}
	}

	return Response{
		Body: "",
	}
}

func (s *FakeWorkspace) DashboardGetPublished(req Request) Response {
	defer s.LockUnlock()()

	dashboardId := req.Vars["dashboard_id"]
	published, ok := s.PublishedDashboards[dashboardId]
	if !ok {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": fmt.Sprintf("Unable to find published dashboard [%s]", dashboardId),
			},
		}
	}

	return Response{
		Body: published.PublishedDashboard,
	}
}

// DashboardGetPublishedTokenInfo returns what an application needs to mint a token that
// views only the published dashboard. The permission set and the scopes are assumed,
// since the API doesn't document their values.
func (s *FakeWorkspace) DashboardGetPublishedTokenInfo(req Request) Response {
	defer s.LockUnlock()()

	dashboardId := req.Vars["dashboard_id"]
	if _, ok := s.PublishedDashboards[dashboardId]; !ok {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": fmt.Sprintf("Unable to find published dashboard [%s]", dashboardId),
			},
		}
	}

	response := dashboards.GetPublishedDashboardTokenInfoResponse{
		AuthorizationDetails: []dashboards.AuthorizationDetails{{
			Type:         "workspace_rule_set",
			ResourceName: fmt.Sprintf("workspaces/%d/dashboards/%s", TestWorkspaceID, dashboardId),
			GrantRules:   []dashboards.AuthorizationDetailsGrantRule{{PermissionSet: "dashboards.viewer"}},
		}},
		Scope: "dashboards.genie dashboards.lakeview",
	}
	// The claim is present when either value is: the format leaves the other one empty.
	query := req.URL.Query()
	if externalValue, viewerID := query.Get("external_value"), query.Get("external_viewer_id"); externalValue != "" || viewerID != "" {
		response.CustomClaim = fmt.Sprintf("urn:aibi:external_data:%s:%s:%s", externalValue, viewerID, dashboardId)
	}
	return Response{Body: response}
}

// moveDashboardFile moves the workspace file of dashboard dashboardId from oldPath to newPath, or
// removes it if newPath is empty. Paths are as in Dashboard.Path, without the /Workspace prefix.
func (s *FakeWorkspace) moveDashboardFile(oldPath, newPath, dashboardId string) {
	oldWorkspacePath := path.Join("/Workspace", oldPath)
	entry, ok := s.files[oldWorkspacePath]
	if !ok || entry.Info.ResourceId != dashboardId {
		return
	}
	delete(s.files, oldWorkspacePath)
	if newPath != "" {
		entry.Info.Path = path.Join("/Workspace", newPath)
		s.files[entry.Info.Path] = entry
	}
}

// dashboardEntry finds the workspace object of a dashboard by the path Lakeview returns for it
// (Dashboard.Path, without the /Workspace prefix), which the real Workspace API accepts as well.
// Only dashboards are resolved this way. The caller must hold the lock.
func (s *FakeWorkspace) dashboardEntry(filePath string) (FileEntry, bool) {
	if strings.HasPrefix(filePath, "/Workspace/") {
		return FileEntry{}, false
	}
	entry, ok := s.files[path.Join("/Workspace", filePath)]
	if !ok || entry.Info.ObjectType != workspace.ObjectTypeDashboard {
		return FileEntry{}, false
	}
	return entry, true
}

// bumpEtag advances the etag, as the cloud does on every write. ok is false, with the response to
// return, when the stored etag is not a number.
func (d *fakeDashboard) bumpEtag() (Response, bool) {
	prevEtag, err := strconv.Atoi(d.Etag)
	if err != nil {
		return Response{
			Body: map[string]string{
				"message": "Invalid etag: " + d.Etag,
			},
			StatusCode: 400,
		}, false
	}
	d.Etag = strconv.Itoa(prevEtag + 1)
	return Response{}, true
}

// WorkspaceImportOverDashboard serves an AUTO-format /workspace/import with overwrite onto the
// .lvdash.json path of an existing dashboard. The real API updates that dashboard in place: the
// path keeps the dashboard's identity (get-status resource_id), and the import sets its
// serialized_dashboard, etag and update_time. ok is false when the request is not such an import.
func (s *FakeWorkspace) WorkspaceImportOverDashboard(filePath string, body []byte, overwrite bool) (Response, bool) {
	if !overwrite {
		return Response{}, false
	}
	filePath = path.Clean("/" + filePath)

	defer s.LockUnlock()()

	entry, ok := s.files[filePath]
	if !ok {
		entry, ok = s.dashboardEntry(filePath)
		filePath = entry.Info.Path
	}
	if !ok || entry.Info.ObjectType != workspace.ObjectTypeDashboard {
		return Response{}, false
	}
	dashboard, ok := s.Dashboards.ReadStrong(entry.Info.ResourceId)
	if !ok {
		return Response{
			StatusCode: http.StatusInternalServerError,
			Body:       fmt.Sprintf("internal error: no dashboard %s for workspace object %s", entry.Info.ResourceId, filePath),
		}, true
	}
	updated := *dashboard
	if resp, ok := updated.bumpEtag(); !ok {
		return resp, true
	}
	updated.InputSerializedDashboard = string(body)
	updated.SerializedDashboard = transformSerializedDashboard(string(body), "", "")
	updated.UpdateTime = nextTimestamp()
	s.Dashboards.Write(updated.DashboardId, &updated)

	entry.Data = []byte(updated.SerializedDashboard)
	s.files[filePath] = entry
	return Response{}, true
}

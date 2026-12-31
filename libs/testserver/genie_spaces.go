package testserver

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
)

type fakeGenieSpace struct {
	dashboards.GenieSpace
	conversations map[string]*genieConversation
	runs          map[string]*genieEvalRun
}

func genieListSpaces(req Request) any {
	defer req.Workspace.LockUnlock()()

	spaces := slices.Collect(maps.Values(req.Workspace.GenieSpaces))
	slices.SortFunc(spaces, func(a, b *fakeGenieSpace) int {
		return b.UpdateTime.AsTime().Compare(a.UpdateTime.AsTime())
	})
	var summaries []dashboards.GenieSpace
	for _, space := range spaces {
		summary := space.GenieSpace
		summary.SerializedSpace = ""
		summary.Etag = ""
		summaries = append(summaries, summary)
	}
	return geniePage(req, "spaces", summaries)
}

// canonicalizeGenieSerializedSpace mimics the backend's schema migration: a
// serialized_space authored at version 1 is upgraded to version 2 (gaining an
// empty data_sources object) when written. Observed on aws-prod-ucws (2026-06):
// a create with {"version":1} reads back from GET as
// {"version":2,"data_sources":{}}. The local config keeps version 1, so the
// remote-vs-local serialized_space differs permanently; the resource relies on
// ignore_remote_changes (etag_based) to avoid spurious drift. Reproducing the
// migration here lets that handling be exercised against the mock server.
func canonicalizeGenieSerializedSpace(serialized string) string {
	if serialized == "" {
		return serialized
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(serialized), &m); err != nil {
		// Not a JSON object we recognize; store verbatim.
		return serialized
	}
	if v, ok := m["version"].(float64); !ok || v != 1 {
		return serialized
	}
	m["version"] = 2
	if _, ok := m["data_sources"]; !ok {
		m["data_sources"] = map[string]any{}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return serialized
	}
	return string(b)
}

func genieSerializedSpaceVersion(serialized string) float64 {
	var space struct {
		Version *float64 `json:"version"`
	}
	if err := json.Unmarshal([]byte(serialized), &space); err != nil || space.Version == nil {
		return 1
	}
	return *space.Version
}

func (s *FakeWorkspace) GenieSpaceCreate(req Request) Response {
	defer s.LockUnlock()()

	var createReq dashboards.GenieCreateSpaceRequest
	if err := json.Unmarshal(req.Body, &createReq); err != nil {
		return Response{
			StatusCode: 400,
			Body: map[string]string{
				"message": "Invalid request body: " + err.Error(),
			},
		}
	}

	// Default to user's home directory if parent_path is not provided (matches cloud behavior)
	if createReq.ParentPath == "" {
		createReq.ParentPath = "/Users/" + s.CurrentUser().UserName
	}

	spaceId, err := s.randomHexID()
	if err != nil {
		return Response{
			StatusCode: 500,
			Body: map[string]string{
				"message": "Failed to generate genie space ID",
			},
		}
	}

	// Strip the /Workspace prefix from parent_path before storing. This matches
	// the remote behavior: the GET API returns parent_path without the prefix,
	// mirroring DashboardCreate.
	if strings.HasPrefix(createReq.ParentPath, "/Workspace/") {
		createReq.ParentPath = strings.TrimPrefix(createReq.ParentPath, "/Workspace")
	}

	now := sdktime.New(time.UnixMilli(req.nowMilli()))
	genieSpace := dashboards.GenieSpace{
		CreateTime:      now,
		UpdateTime:      now,
		SpaceId:         spaceId,
		Title:           createReq.Title,
		Description:     createReq.Description,
		ParentPath:      createReq.ParentPath,
		WarehouseId:     createReq.WarehouseId,
		SerializedSpace: canonicalizeGenieSerializedSpace(createReq.SerializedSpace),
		// Mirror libs/testserver/dashboards.go: initialize etag to a numeric
		// string so each subsequent update can bump it monotonically.
		Etag: "1",
	}

	s.GenieSpaces[spaceId] = &fakeGenieSpace{
		GenieSpace:    genieSpace,
		conversations: make(map[string]*genieConversation),
		runs:          make(map[string]*genieEvalRun),
	}

	// Genie spaces are not exposed as workspace files ("dataRoom is not
	// user-facing"), so unlike dashboards we do not register a workspace path
	// entry — there is nothing to resolve via the Workspace API.

	return Response{
		Body: genieSpace,
	}
}

func (s *FakeWorkspace) GenieSpaceGet(req Request) Response {
	defer s.LockUnlock()()

	spaceId := req.Vars["space_id"]
	space, ok := s.GenieSpaces[spaceId]
	if !ok {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": "Genie space not found",
			},
		}
	}

	genieSpace := space.GenieSpace
	// Only the export includes the configuration and its etag. Clear them
	// on the response copy so a later export still sees both.
	if req.URL.Query().Get("include_serialized_space") != "true" {
		genieSpace.Etag = ""
		genieSpace.SerializedSpace = ""
	}

	return Response{
		Body: genieSpace,
	}
}

func (s *FakeWorkspace) GenieSpaceUpdate(req Request) Response {
	defer s.LockUnlock()()

	spaceId := req.Vars["space_id"]
	space, ok := s.GenieSpaces[spaceId]
	if !ok {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": "Genie space not found",
			},
		}
	}

	genieSpace := space.GenieSpace
	var updateReq dashboards.GenieUpdateSpaceRequest
	if err := json.Unmarshal(req.Body, &updateReq); err != nil {
		return Response{
			StatusCode: 400,
			Body: map[string]string{
				"message": "Invalid request body: " + err.Error(),
			},
		}
	}

	// Which fields the caller actually sent, so an explicit "description": "" (the CLI
	// force-sends it) clears the value instead of being treated as "not provided".
	fields, _ := parseUpdateFields(req.Body)

	// Optimistic concurrency: if the caller sent an etag, it must match the
	// current one. Empty etag means apply unconditionally. The etag covers only
	// serialized_space, and the backend rejects one sent without it.
	if updateReq.Etag != "" && updateReq.SerializedSpace == "" {
		return apiError(400, "BAD_REQUEST", "etag can only be provided together with serialized_space.")
	}
	// The backend compares an etag only with a serialized_space at version 2 or
	// later, the last non-cosmetic export format change; a missing version is 1.
	if updateReq.Etag != "" && genieSerializedSpaceVersion(updateReq.SerializedSpace) < 2 {
		return apiError(409, "ABORTED", "The etag was generated under an older export format and cannot be compared. "+
			"Re-export the space to get an updated etag, or omit the etag to skip conflict detection.")
	}
	if updateReq.Etag != "" && updateReq.Etag != genieSpace.Etag {
		return apiError(409, "ABORTED", "Space configuration has been modified since this export was taken. "+
			"Re-export the space and merge your changes, or omit the etag to skip conflict detection.")
	}

	prev := genieSpace
	if updateReq.Title != "" {
		genieSpace.Title = updateReq.Title
	}
	if _, ok := fields["description"]; ok {
		genieSpace.Description = updateReq.Description
	}
	if updateReq.WarehouseId != "" {
		genieSpace.WarehouseId = updateReq.WarehouseId
	}
	if updateReq.ParentPath != "" {
		parentPath := updateReq.ParentPath
		if strings.HasPrefix(parentPath, "/Workspace/") {
			parentPath = strings.TrimPrefix(parentPath, "/Workspace")
		}
		genieSpace.ParentPath = parentPath
	}
	if updateReq.SerializedSpace != "" {
		genieSpace.SerializedSpace = canonicalizeGenieSerializedSpace(updateReq.SerializedSpace)
	}

	// The backend bumps the etag only when serialized_space changes; updates to
	// other fields (title, description, warehouse_id, parent_path) leave it
	// unchanged. This mirrors the GET API, which only returns the etag
	// alongside serialized_space.
	if prev.SerializedSpace != genieSpace.SerializedSpace {
		prevEtag, err := strconv.Atoi(genieSpace.Etag)
		if err != nil {
			return Response{
				StatusCode: 500,
				Body: map[string]string{
					"message": "Invalid stored etag: " + genieSpace.Etag,
				},
			}
		}
		genieSpace.Etag = strconv.Itoa(prevEtag + 1)
	}

	genieSpace.UpdateTime = sdktime.New(time.UnixMilli(req.nowMilli()))
	space.GenieSpace = genieSpace

	return Response{
		Body: genieSpace,
	}
}

func (s *FakeWorkspace) GenieSpaceTrash(req Request) Response {
	defer s.LockUnlock()()

	spaceId := req.Vars["space_id"]
	if _, ok := s.GenieSpaces[spaceId]; !ok {
		return Response{
			StatusCode: 404,
			Body: map[string]string{
				"message": "Genie space not found",
			},
		}
	}

	delete(s.GenieSpaces, spaceId)

	return Response{
		StatusCode: 200,
	}
}

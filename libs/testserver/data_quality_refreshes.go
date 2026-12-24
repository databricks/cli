package testserver

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/databricks/databricks-sdk-go/service/dataquality"
)

func (s *FakeWorkspace) dataQualityRefreshCreate(req Request) Response {
	defer s.LockUnlock()()

	key := monitorKey(req)
	monitor, ok := s.DataQualityMonitors[key]
	if !ok {
		return resourceNotFound[dataquality.Monitor](key)
	}
	if monitor.ObjectType != "table" {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Only table monitors support refreshes.")
	}

	if err := json.Unmarshal(req.Body, &dataquality.Refresh{}); err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", err.Error())
	}

	// The fake takes the object from the path because the classic SDK can
	// leave the body's object fields empty (KD-35).
	s.lastRefreshID++
	refresh := dataquality.Refresh{
		ObjectType:  monitor.ObjectType,
		ObjectId:    monitor.ObjectId,
		RefreshId:   s.lastRefreshID,
		StartTimeMs: req.nowMilli(),
		State:       dataquality.RefreshStateMonitorRefreshStateRunning,
		Trigger:     dataquality.RefreshTriggerMonitorRefreshTriggerManual,
	}
	if s.monitorRefreshes[key] == nil {
		s.monitorRefreshes[key] = make(map[int64]dataquality.Refresh)
	}
	s.monitorRefreshes[key][refresh.RefreshId] = refresh
	return Response{Body: refresh}
}

func (s *FakeWorkspace) dataQualityRefreshList(req Request) Response {
	defer s.LockUnlock()()

	key := monitorKey(req)
	if _, ok := s.DataQualityMonitors[key]; !ok {
		return resourceNotFound[dataquality.Monitor](key)
	}
	refreshes := s.monitorRefreshes[key]
	var items []dataquality.Refresh
	for _, id := range slices.Sorted(maps.Keys(refreshes)) {
		items = append(items, refreshes[id])
	}
	page, next, invalid := pageByOffset(req, items, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: dataquality.ListRefreshResponse{
		Refreshes:     page,
		NextPageToken: next,
	}}
}

func dataQualityRefresh(req Request) any {
	s := req.Workspace
	defer s.LockUnlock()()

	key := monitorKey(req)
	if _, ok := s.DataQualityMonitors[key]; !ok {
		return resourceNotFound[dataquality.Monitor](key)
	}
	id, err := strconv.ParseInt(req.Vars["refresh_id"], 10, 64)
	if err != nil {
		return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
			"Invalid refresh ID.")
	}
	refreshes := s.monitorRefreshes[key]
	refresh, ok := refreshes[id]
	if !ok {
		return resourceNotFound[dataquality.Refresh](req.Vars["refresh_id"])
	}

	switch req.Method {
	case http.MethodPost:
		if refresh.State != dataquality.RefreshStateMonitorRefreshStateRunning {
			return apiError(http.StatusBadRequest, "INVALID_STATE",
				"Refresh is not running.")
		}
		refresh.State = dataquality.RefreshStateMonitorRefreshStateCanceled
		refresh.EndTimeMs = req.nowMilli()
		refreshes[id] = refresh
		return Response{Body: dataquality.CancelRefreshResponse{Refresh: &refresh}}
	default:
		return Response{Body: refresh}
	}
}

// dataQualityRefreshDelete models DELETE on a refresh, which the API documents as
// unimplemented.
func dataQualityRefreshDelete(Request) any {
	return apiError(http.StatusNotImplemented, "NOT_IMPLEMENTED",
		"Delete Refresh is not yet implemented.")
}

package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/catalog"
)

func (s *FakeWorkspace) QualityMonitorUpsert(req Request, tableName string, checkExists bool) Response {
	var request catalog.CreateMonitor
	var info catalog.MonitorInfo

	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	err := jsonConvert(request, &info)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Cannot convert request to MonitorInfo: %s", err),
		}
	}

	defer s.LockUnlock()()

	if checkExists {
		existing, ok := s.Monitors[tableName]
		if !ok {
			return Response{
				StatusCode: 404,
			}
		}
		// As the backend does, reject an update while it still sets the monitor up.
		if existing.Status == catalog.MonitorInfoStatusMonitorStatusPending {
			return Response{
				StatusCode: http.StatusConflict,
				Body: map[string]string{
					"error_code": "INVALID_STATE_TRANSITION",
					"message":    "Cannot transition a monitor from `MONITOR_STATUS_PENDING` to `MONITOR_STATUS_PENDING`.",
				},
			}
		}
		// For updates, preserve fields that cannot be changed after creation
		info.AssetsDir = existing.AssetsDir
	}

	// A new monitor is pending until it is read once (QualityMonitorGet), so a deploy that
	// doesn't wait for it after create fails the next update, as on the backend.
	if info.Status == "" && !checkExists {
		info.Status = catalog.MonitorInfoStatusMonitorStatusPending
	}
	if info.Status == "" {
		info.Status = catalog.MonitorInfoStatusMonitorStatusActive
	}

	if info.TableName == "" {
		info.TableName = tableName
	}

	if info.DriftMetricsTableName == "" {
		info.DriftMetricsTableName = tableName + "_drift_metrics"
	}

	if info.ProfileMetricsTableName == "" {
		info.ProfileMetricsTableName = tableName + "_profile_metrics"
	}

	if info.DashboardId == "" {
		info.DashboardId = nextDashboardID()
	}

	s.Monitors[tableName] = info
	return Response{
		Body: info,
	}
}

// QualityMonitorGet returns the monitor; a pending one turns active for the next read.
func (s *FakeWorkspace) QualityMonitorGet(tableName string) Response {
	defer s.LockUnlock()()
	info, ok := s.Monitors[tableName]
	if !ok {
		return resourceNotFound[catalog.MonitorInfo](tableName)
	}
	if info.Status == catalog.MonitorInfoStatusMonitorStatusPending {
		active := info
		active.Status = catalog.MonitorInfoStatusMonitorStatusActive
		s.Monitors[tableName] = active
	}
	return Response{Body: info}
}

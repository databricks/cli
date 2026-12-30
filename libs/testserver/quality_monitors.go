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
		// pause_status is read-only, so an update keeps the one the monitor has.
		if info.Schedule != nil && info.Schedule.PauseStatus == "" && existing.Schedule != nil {
			info.Schedule.PauseStatus = existing.Schedule.PauseStatus
		}
	}

	// A new monitor is pending for its first qualityMonitorPendingReads reads (QualityMonitorGet), so
	// a deploy that doesn't wait for it after create fails the next update, as on the backend.
	if info.Status == "" && !checkExists {
		info.Status = catalog.MonitorInfoStatusMonitorStatusPending
		delete(s.MonitorPendingReads, tableName)
	}
	if info.Status == "" {
		info.Status = catalog.MonitorInfoStatusMonitorStatusActive
	}

	if info.TableName == "" {
		info.TableName = tableName
	}

	// The backend sets the read-only pause_status of a schedule and returns it on every read.
	if info.Schedule != nil && info.Schedule.PauseStatus == "" {
		info.Schedule.PauseStatus = catalog.MonitorCronSchedulePauseStatusUnpaused
	}

	if info.DriftMetricsTableName == "" {
		info.DriftMetricsTableName = tableName + "_drift_metrics"
	}

	if info.ProfileMetricsTableName == "" {
		info.ProfileMetricsTableName = tableName + "_profile_metrics"
	}

	if info.DashboardId == "" {
		info.DashboardId = s.nextDashboardID()
	}

	s.Monitors[tableName] = info
	return Response{
		Body: info,
	}
}

// qualityMonitorPendingReads is how many reads a new monitor answers with MONITOR_STATUS_PENDING. Two,
// so that the read of a plan alone does not make it active before the update that plan schedules.
const qualityMonitorPendingReads = 2

// QualityMonitorGet returns the monitor; a pending one turns active after qualityMonitorPendingReads reads.
func (s *FakeWorkspace) QualityMonitorGet(tableName string) Response {
	defer s.LockUnlock()()
	info, ok := s.Monitors[tableName]
	if !ok {
		return resourceNotFound[catalog.MonitorInfo](tableName)
	}
	if info.Status == catalog.MonitorInfoStatusMonitorStatusPending {
		s.MonitorPendingReads[tableName]++
		if s.MonitorPendingReads[tableName] >= qualityMonitorPendingReads {
			active := info
			active.Status = catalog.MonitorInfoStatusMonitorStatusActive
			s.Monitors[tableName] = active
			delete(s.MonitorPendingReads, tableName)
		}
	}
	return Response{Body: info}
}

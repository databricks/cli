package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/databricks/databricks-sdk-go/service/dataquality"
)

// DataQualityMonitors are keyed by {object_type}/{object_id}, the id the bundle engine uses.

func dataQualityMonitorError(statusCode int, errorCode, message string) Response {
	return Response{
		StatusCode: statusCode,
		Body:       map[string]string{"error_code": errorCode, "message": message},
	}
}

// dataQualityMonitorServerFields fills what the server computes and drops what it never echoes
// (warehouse_id and skip_builtin_dashboard are INPUT_ONLY).
func dataQualityMonitorServerFields(m *dataquality.Monitor) {
	cfg := m.DataProfilingConfig
	if cfg == nil {
		return
	}
	cfg.Status = dataquality.DataProfilingStatusDataProfilingStatusActive
	cfg.WarehouseId = ""
	cfg.SkipBuiltinDashboard = false
	if cfg.Schedule != nil {
		cfg.Schedule.PauseStatus = dataquality.CronSchedulePauseStatusCronSchedulePauseStatusUnpaused
	}
}

func (s *FakeWorkspace) DataQualityMonitorCreate(req Request) Response {
	var monitor dataquality.Monitor
	if err := json.Unmarshal(req.Body, &monitor); err != nil {
		return dataQualityMonitorError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("request parsing error: %s", err))
	}
	if monitor.ObjectType == "" || monitor.ObjectId == "" {
		return dataQualityMonitorError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", "object_type and object_id are required")
	}

	defer s.LockUnlock()()

	key := monitor.ObjectType + "/" + monitor.ObjectId
	if _, ok := s.DataQualityMonitors[key]; ok {
		return dataQualityMonitorError(http.StatusConflict, "RESOURCE_ALREADY_EXISTS", fmt.Sprintf("Monitor for %s already exists", key))
	}

	dataQualityMonitorServerFields(&monitor)
	s.DataQualityMonitors[key] = monitor
	return Response{Body: monitor}
}

func (s *FakeWorkspace) DataQualityMonitorGet(objectType, objectID string) Response {
	defer s.LockUnlock()()

	key := objectType + "/" + objectID
	monitor, ok := s.DataQualityMonitors[key]
	if !ok {
		return dataQualityMonitorError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", fmt.Sprintf("Monitor for %s does not exist", key))
	}
	return Response{Body: monitor}
}

// DataQualityMonitorUpdate supports update_mask "*" only, which is what the bundle sends: the body
// replaces every writable field.
func (s *FakeWorkspace) DataQualityMonitorUpdate(req Request, objectType, objectID string) Response {
	if mask := req.URL.Query().Get("update_mask"); mask != "*" {
		return dataQualityMonitorError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("fake supports update_mask=* only, got %q", mask))
	}

	var monitor dataquality.Monitor
	if err := json.Unmarshal(req.Body, &monitor); err != nil {
		return dataQualityMonitorError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE", fmt.Sprintf("request parsing error: %s", err))
	}

	defer s.LockUnlock()()

	key := objectType + "/" + objectID
	if _, ok := s.DataQualityMonitors[key]; !ok {
		return dataQualityMonitorError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", fmt.Sprintf("Monitor for %s does not exist", key))
	}

	monitor.ObjectType = objectType
	monitor.ObjectId = objectID
	dataQualityMonitorServerFields(&monitor)
	s.DataQualityMonitors[key] = monitor
	return Response{Body: monitor}
}

func (s *FakeWorkspace) DataQualityMonitorDelete(objectType, objectID string) Response {
	defer s.LockUnlock()()

	key := objectType + "/" + objectID
	if _, ok := s.DataQualityMonitors[key]; !ok {
		return dataQualityMonitorError(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", fmt.Sprintf("Monitor for %s does not exist", key))
	}
	delete(s.DataQualityMonitors, key)
	return Response{}
}

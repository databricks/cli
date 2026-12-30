package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func upsertQualityMonitor(t *testing.T, workspace *FakeWorkspace, body string, checkExists bool) catalog.MonitorInfo {
	t.Helper()
	response := workspace.QualityMonitorUpsert(Request{Body: []byte(body)}, "main.s.t", checkExists)
	require.Equal(t, 0, response.StatusCode)
	info, ok := response.Body.(catalog.MonitorInfo)
	require.True(t, ok)
	return info
}

func TestQualityMonitorUpsert_SchedulePauseStatus(t *testing.T) {
	schedule := `{"output_schema_name": "main.s", "schedule": {"quartz_cron_expression": "0 0 12 * * ?", "timezone_id": "UTC"}}`

	workspace := NewFakeWorkspace("http://test", "dbapi123")
	created := upsertQualityMonitor(t, workspace, schedule, false)
	require.NotNil(t, created.Schedule)
	assert.Equal(t, catalog.MonitorCronSchedulePauseStatusUnpaused, created.Schedule.PauseStatus)

	// A monitor paused on the backend stays paused after an update that doesn't send pause_status.
	paused := workspace.Monitors["main.s.t"]
	paused.Status = catalog.MonitorInfoStatusMonitorStatusActive
	paused.Schedule.PauseStatus = catalog.MonitorCronSchedulePauseStatusPaused
	workspace.Monitors["main.s.t"] = paused

	updated := upsertQualityMonitor(t, workspace, schedule, true)
	require.NotNil(t, updated.Schedule)
	assert.Equal(t, catalog.MonitorCronSchedulePauseStatusPaused, updated.Schedule.PauseStatus)
	assert.Equal(t, catalog.MonitorCronSchedulePauseStatusPaused, workspace.Monitors["main.s.t"].Schedule.PauseStatus)
}

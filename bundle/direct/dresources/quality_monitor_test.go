package dresources

import (
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const qualityMonitorTestTable = "main.schema.table"

// qualityMonitorServer returns a resource whose monitor GET reports the given statuses in turn,
// repeating the last one, and a counter of those GETs.
func qualityMonitorServer(t *testing.T, statuses []catalog.MonitorInfoStatus, failureMsg string) (*ResourceQualityMonitor, *atomic.Int32) {
	t.Helper()
	var gets atomic.Int32
	server := testserver.New(t)
	server.Handle("GET", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		n := int(gets.Add(1))
		return catalog.MonitorInfo{
			TableName:               req.Vars["table_name"],
			Status:                  statuses[min(n, len(statuses))-1],
			LatestMonitorFailureMsg: failureMsg,
		}
	})
	return (&ResourceQualityMonitor{}).New(jobRunClientFor(t, server)), &gets
}

func TestQualityMonitorWaitAfterCreateWaitsUntilActive(t *testing.T) {
	r, gets := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
		catalog.MonitorInfoStatusMonitorStatusPending,
		catalog.MonitorInfoStatusMonitorStatusActive,
	}, "")

	info, err := r.WaitAfterCreate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{})

	require.NoError(t, err)
	assert.Equal(t, catalog.MonitorInfoStatusMonitorStatusActive, info.Status)
	assert.Equal(t, int32(3), gets.Load())
}

func TestQualityMonitorWaitAfterUpdateWaitsUntilActive(t *testing.T) {
	r, gets := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
		catalog.MonitorInfoStatusMonitorStatusActive,
	}, "")

	info, err := r.WaitAfterUpdate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{}, nil)

	require.NoError(t, err)
	assert.Equal(t, catalog.MonitorInfoStatusMonitorStatusActive, info.Status)
	assert.Equal(t, int32(2), gets.Load())
}

func TestQualityMonitorWaitStopsOnError(t *testing.T) {
	r, gets := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusError,
	}, "output schema does not exist")

	_, err := r.WaitAfterCreate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{})

	require.EqualError(t, err, "quality monitor main.schema.table is MONITOR_STATUS_ERROR: output schema does not exist")
	assert.Equal(t, int32(1), gets.Load())
}

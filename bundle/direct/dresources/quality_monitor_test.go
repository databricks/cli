package dresources

import (
	"bytes"
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const qualityMonitorTestTable = "main.schema.table"

// qualityMonitorCalls counts the monitor requests a test server received; getsBeforeUpdate is the
// number of GETs that came before the first PUT.
type qualityMonitorCalls struct {
	gets             atomic.Int32
	updates          atomic.Int32
	getsBeforeUpdate atomic.Int32
}

// qualityMonitorServer returns a resource whose monitor GET reports the given statuses in turn,
// repeating the last one, and the counts of the requests it serves.
func qualityMonitorServer(t *testing.T, statuses []catalog.MonitorInfoStatus, failureMsg string) (*ResourceQualityMonitor, *qualityMonitorCalls) {
	t.Helper()
	calls := &qualityMonitorCalls{}
	server := testserver.New(t)
	server.Handle("GET", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		n := int(calls.gets.Add(1))
		return catalog.MonitorInfo{
			TableName:               req.Vars["table_name"],
			Status:                  statuses[min(n, len(statuses))-1],
			LatestMonitorFailureMsg: failureMsg,
		}
	})
	server.Handle("PUT", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		if calls.updates.Add(1) == 1 {
			calls.getsBeforeUpdate.Store(calls.gets.Load())
		}
		return catalog.MonitorInfo{TableName: req.Vars["table_name"], Status: catalog.MonitorInfoStatusMonitorStatusPending}
	})
	return (&ResourceQualityMonitor{}).New(jobRunClientFor(t, server)), calls
}

func TestQualityMonitorWaitAfterCreateWaitsUntilActive(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
		catalog.MonitorInfoStatusMonitorStatusActive,
	}, "")

	info, err := r.WaitAfterCreate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{})

	require.NoError(t, err)
	assert.Equal(t, catalog.MonitorInfoStatusMonitorStatusActive, info.Status)
	assert.Equal(t, int32(2), calls.gets.Load())
}

func TestQualityMonitorWaitAfterCreateStopsOnError(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusError,
	}, "output schema does not exist")

	_, err := r.WaitAfterCreate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{})

	require.EqualError(t, err, "quality monitor main.schema.table is MONITOR_STATUS_ERROR: output schema does not exist")
	assert.Equal(t, int32(1), calls.gets.Load())
}

// A monitor deleted outside the bundle never becomes active, so the wait must not run out its timeout.
func TestQualityMonitorWaitAfterCreateStopsOnDeletePending(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusDeletePending,
	}, "")

	_, err := r.WaitAfterCreate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{})

	require.EqualError(t, err, "quality monitor main.schema.table is MONITOR_STATUS_DELETE_PENDING")
	assert.Equal(t, int32(1), calls.gets.Load())
}

// plannedMonitor returns the plan entry of an update whose read found the monitor in status.
func plannedMonitor(status catalog.MonitorInfoStatus) *PlanEntry {
	return &PlanEntry{RemoteState: &catalog.MonitorInfo{TableName: qualityMonitorTestTable, Status: status}}
}

// The update of a monitor that is still pending, e.g. because the deploy that created it skipped its
// wait, must wait first: the backend rejects it with 409 INVALID_STATE_TRANSITION.
func TestQualityMonitorUpdateWaitsWhilePending(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
		catalog.MonitorInfoStatusMonitorStatusActive,
	}, "")

	_, err := r.DoUpdate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusPending))

	require.NoError(t, err)
	assert.Equal(t, int32(1), calls.updates.Load())
	assert.Equal(t, int32(2), calls.getsBeforeUpdate.Load())
}

// A monitor in an error state is updated right away: the update may be what fixes it.
func TestQualityMonitorUpdateDoesNotWaitOnError(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusError,
	}, "output schema does not exist")

	_, err := r.DoUpdate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusPending))

	require.NoError(t, err)
	assert.Equal(t, int32(1), calls.updates.Load())
	assert.Equal(t, int32(1), calls.getsBeforeUpdate.Load())
}

// A monitor the plan found active is updated without reading it again.
func TestQualityMonitorUpdateSkipsWaitWhenPlannedActive(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusActive,
	}, "")

	_, err := r.DoUpdate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusActive))

	require.NoError(t, err)
	assert.Equal(t, int32(1), calls.updates.Load())
	assert.Equal(t, int32(0), calls.gets.Load())
}

func TestQualityMonitorPlannedPending(t *testing.T) {
	tests := []struct {
		name   string
		remote any
		want   bool
	}{
		{
			name:   "pending",
			remote: &catalog.MonitorInfo{Status: catalog.MonitorInfoStatusMonitorStatusPending},
			want:   true,
		},
		{
			name:   "active",
			remote: &catalog.MonitorInfo{Status: catalog.MonitorInfoStatusMonitorStatusActive},
			want:   false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, plannedPending(&PlanEntry{RemoteState: tc.remote}))
		})
	}
}

// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT bounds the wait before an update; once it runs out, the
// update goes ahead and the backend decides.
func TestQualityMonitorUpdateWaitHonorsMaxWait(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
	}, "")
	ctx := WithResourceMaxWait(t.Context(), time.Second)

	_, err := r.DoUpdate(ctx, qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusPending))

	require.NoError(t, err)
	assert.Positive(t, calls.getsBeforeUpdate.Load())
	assert.Equal(t, int32(1), calls.updates.Load())
}

// An interrupted deploy stops the wait and is not reported as the max wait running out, although
// retries.Poll reports both as timed out.
func TestQualityMonitorUpdateStopsWhenInterrupted(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
	}, "")
	var logs bytes.Buffer
	ctx := log.NewContext(WithResourceMaxWait(t.Context(), time.Minute), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: log.LevelDebug})))
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()

	_, err := r.DoUpdate(ctx, qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusPending))

	require.Error(t, err)
	assert.Equal(t, int32(0), calls.updates.Load())
	assert.NotContains(t, logs.String(), "Stopped waiting")
}

// DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT=0 means do not wait, so the update goes out at once.
func TestQualityMonitorUpdateSkipsWaitForZeroMaxWait(t *testing.T) {
	r, calls := qualityMonitorServer(t, []catalog.MonitorInfoStatus{
		catalog.MonitorInfoStatusMonitorStatusPending,
	}, "")
	ctx := WithResourceMaxWait(t.Context(), 0)

	_, err := r.DoUpdate(ctx, qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusPending))

	require.NoError(t, err)
	assert.Equal(t, int32(0), calls.gets.Load())
	assert.Equal(t, int32(1), calls.updates.Load())
}

// A transient read error the SDK does not retry, such as a 500, keeps the wait polling, so the retry
// around DoUpdate does not start it over.
func TestQualityMonitorWaitPollsThroughTransientReadError(t *testing.T) {
	var gets atomic.Int32
	server := testserver.New(t)
	server.Handle("GET", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		if gets.Add(1) == 1 {
			return testserver.Response{StatusCode: 500, Body: map[string]string{"error_code": "INTERNAL_ERROR", "message": "try again"}}
		}
		return catalog.MonitorInfo{TableName: req.Vars["table_name"], Status: catalog.MonitorInfoStatusMonitorStatusActive}
	})
	r := (&ResourceQualityMonitor{}).New(jobRunClientFor(t, server))

	info, err := r.WaitAfterCreate(t.Context(), qualityMonitorTestTable, &QualityMonitorState{})

	require.NoError(t, err)
	assert.Equal(t, catalog.MonitorInfoStatusMonitorStatusActive, info.Status)
	assert.GreaterOrEqual(t, gets.Load(), int32(2))
}

// A read slower than the max wait is cut off at the deadline, so the wait ends on time.
func TestQualityMonitorUpdateWaitCutsSlowRead(t *testing.T) {
	var puts atomic.Int32
	server := testserver.New(t)
	server.Handle("GET", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		time.Sleep(3 * time.Second)
		return catalog.MonitorInfo{TableName: req.Vars["table_name"], Status: catalog.MonitorInfoStatusMonitorStatusPending}
	})
	server.Handle("PUT", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		puts.Add(1)
		return catalog.MonitorInfo{TableName: req.Vars["table_name"], Status: catalog.MonitorInfoStatusMonitorStatusActive}
	})
	r := (&ResourceQualityMonitor{}).New(jobRunClientFor(t, server))
	ctx := WithResourceMaxWait(t.Context(), 500*time.Millisecond)

	start := time.Now()
	_, err := r.DoUpdate(ctx, qualityMonitorTestTable, &QualityMonitorState{}, plannedMonitor(catalog.MonitorInfoStatusMonitorStatusPending))

	require.NoError(t, err)
	assert.Equal(t, int32(1), puts.Load())
	assert.Less(t, time.Since(start), 2*time.Second)
}

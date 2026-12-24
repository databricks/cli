package direct

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Update passes DATABRICKS_BUNDLE_RESOURCE_MAX_WAIT to DoUpdate, so a quality monitor that is
// still pending is updated at once under 0 instead of being waited for.
func TestUpdatePassesMaxWaitToDoUpdate(t *testing.T) {
	var gets, puts atomic.Int32
	server := testserver.New(t)
	server.Handle("GET", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		gets.Add(1)
		return catalog.MonitorInfo{TableName: req.Vars["table_name"], Status: catalog.MonitorInfoStatusMonitorStatusPending}
	})
	server.Handle("PUT", "/api/2.1/unity-catalog/tables/{table_name}/monitor", func(req testserver.Request) any {
		puts.Add(1)
		return catalog.MonitorInfo{TableName: req.Vars["table_name"], Status: catalog.MonitorInfoStatusMonitorStatusActive}
	})
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	adapter, err := dresources.NewAdapter((*dresources.ResourceQualityMonitor)(nil), "quality_monitors", client)
	require.NoError(t, err)

	db := newEmptyIDDeploymentState(t)
	defer finalizeEmptyIDState(t, db)
	d := &DeploymentUnit{ResourceKey: "resources.quality_monitors.foo", Adapter: adapter, MaxWait: 0}
	const id = "main.schema.table"
	state := &dresources.QualityMonitorState{TableName: id}
	require.NoError(t, db.SaveState(t.Context(), d.ResourceKey, id, state, nil))
	entry := &deployplan.PlanEntry{RemoteState: &catalog.MonitorInfo{TableName: id, Status: catalog.MonitorInfoStatusMonitorStatusPending}}

	// Without the max wait, DoUpdate waits for the monitor, which stays pending, until this deadline.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, d.Update(ctx, db, id, state, entry))

	assert.Equal(t, int32(0), gets.Load())
	assert.Equal(t, int32(1), puts.Load())
}

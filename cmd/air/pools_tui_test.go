package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type poolsTableModel = tableModel[poolTableRow, poolCols]

func testPoolsData(t *testing.T) []poolWorkloadsData {
	t.Helper()
	used, idle := int64(16), int64(0)
	alpha := poolWorkloadsFrom(poolDetailData{ID: "pool-alpha", AcceleratorType: "GPU_8xH100", ReservedAccelerators: 16, UsedAccelerators: &used, IdleAccelerators: &idle},
		poolWorkloads{Workloads: decodeWorkflows(t, `[
			{"job_run_id":"8850","metadata":{"creator_name":"alice@team.test"},"spec":{"compute":{"accelerator_count":8},"priority_class":"HIGH"},"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"},"submit_time":"2026-12-17T09:05:00Z"},
			{"notebook_id":"4113","metadata":{"creator_name":"cara@team.test"},"spec":{"compute":{"accelerator_count":8}},"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}},
			{"job_run_id":"8841","metadata":{"creator_name":"bob@team.test"},"spec":{"compute":{"accelerator_count":8},"priority_class":"NORMAL"},"status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING"},"submit_time":"2026-12-17T08:00:00Z"}
		]`)})
	beta := poolWorkloadsData{
		WorkloadsErrorCode: "PERMISSION_DENIED",
		WorkloadsError:     "Workloads could not be read: permission denied.",
	}
	beta.ID, beta.AcceleratorType, beta.ReservedAccelerators = "pool-beta", "GPU_1xH100", 8
	return []poolWorkloadsData{alpha, beta}
}

func decodeWorkflows(t *testing.T, raw string) []aiTrainingWorkflow {
	t.Helper()
	var ws []aiTrainingWorkflow
	require.NoError(t, json.Unmarshal([]byte(raw), &ws))
	return ws
}

func newPoolsTableModel(t *testing.T, pools []poolWorkloadsData, reload func(context.Context) ([]poolWorkloadsData, error)) poolsTableModel {
	t.Helper()
	ctx := cmdio.MockDiscard(t.Context())
	r, _ := cmdio.NewRenderer(ctx, io.Discard)
	runs := runsSource{fetcher: &runFetcher{ctx: ctx, w: newTestWorkspaceClient(t, "https://x.test")}}
	m := newTableModel[poolTableRow, poolCols](r, newPoolsSource(newListStyles(r), pools, runs, reload), poolTableRows(pools))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 24})
	return next.(poolsTableModel)
}

func updatePoolsTable(t *testing.T, m poolsTableModel, msg tea.Msg) (poolsTableModel, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(poolsTableModel), cmd
}

func TestPoolsTableShowsSummaryAndWorkloads(t *testing.T) {
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	assert.Equal(t, []string{
		" POOL        TYPE        RESERVED  USED  IDLE  QUEUED",
		" pool-alpha  GPU_8xH100  16        16    0     2",
		" pool-beta   GPU_1xH100  8         -     -     -",
		" pool-beta: Workloads could not be read: permission denied.",
		"",
		"   POOL        RUN   KIND      OWNER            PRIORITY  GPUS  STATE      SUBMITTED",
		"▸  pool-alpha  8841  job       bob@team.test    NORMAL       8  ● RUNNING  2026-12-17 08:00 UTC",
		"   pool-alpha  8850  job       alice@team.test  HIGH         8  ● PENDING  2026-12-17 09:05 UTC",
		"   pool-alpha  4113  notebook  cara@team.test   -            8  ● PENDING  -",
		"↑/↓ navigate · ←/→ page · i info · L logs · r reload · q quit  ·  row 1/3",
	}, plainViewLines(m.render()))
}

func TestPoolsTableOnePoolHasNoPoolColumn(t *testing.T) {
	m := newPoolsTableModel(t, testPoolsData(t)[:1], nil)
	lines := plainViewLines(m.render())
	assert.Equal(t, "   RUN   KIND      OWNER            PRIORITY  GPUS  STATE      SUBMITTED", lines[3])
}

func TestPoolsTableActions(t *testing.T) {
	m := newPoolsTableModel(t, testPoolsData(t), nil)

	// A job row opens the details and logs of `air list`.
	for key, title := range map[string]string{"i": "Run Details", "L": "Logs Snapshot", "l": "Logs Snapshot"} {
		opened, cmd := updatePoolsTable(t, m, teainput.Type(key))
		assert.Equal(t, modeDetail, opened.mode, key)
		assert.Equal(t, title, opened.detailTitle, key)
		assert.NotNil(t, cmd, key)
	}

	// A run the caller cannot read shows the error in the pane.
	opened, _ := updatePoolsTable(t, m, teainput.Type("i"))
	failed, _ := updatePoolsTable(t, opened, detailMsg{title: "Run Details", err: errors.New("you do not have permission")})
	assert.Contains(t, failed.render(), "Error: you do not have permission")

	// Enter has no MLflow page to open, and a notebook row has no actions.
	same, cmd := updatePoolsTable(t, m, teainput.Press("enter"))
	assert.Equal(t, modeList, same.mode)
	assert.Nil(t, cmd)
	m, _ = updatePoolsTable(t, m, teainput.Press("end"))
	require.Equal(t, "4113", m.rows[m.cursor].NotebookID)
	for _, key := range []string{"i", "L", "l"} {
		same, cmd := updatePoolsTable(t, m, teainput.Type(key))
		assert.Equal(t, modeList, same.mode, key)
		assert.Nil(t, cmd, key)
	}
}

func TestPoolsTableReload(t *testing.T) {
	pools := testPoolsData(t)
	calls := 0
	reload := func(context.Context) ([]poolWorkloadsData, error) {
		calls++
		if calls == 2 {
			return nil, errors.New("boom")
		}
		// The running workload has ended and pool-beta is readable now.
		alpha := pools[0]
		alpha.Workloads = alpha.Workloads[1:]
		beta := poolWorkloadsData{poolDetailData: pools[1].poolDetailData, Workloads: []poolWorkloadRow{}}
		zero := int64(0)
		beta.TotalWorkloads, beta.QueuedWorkloads = &zero, &zero
		return []poolWorkloadsData{alpha, beta}, nil
	}
	m := newPoolsTableModel(t, pools, reload)

	m, cmd := updatePoolsTable(t, m, teainput.Type("r"))
	require.NotNil(t, cmd)
	m, _ = updatePoolsTable(t, m, cmd())
	lines := plainViewLines(m.render())
	assert.Equal(t, " pool-beta   GPU_1xH100  8         -     -     0", lines[2])
	assert.NotContains(t, lines, " pool-beta: Workloads could not be read: permission denied.")
	assert.Len(t, m.rows, 2)

	// A failed reload keeps the rows and says so.
	m, cmd = updatePoolsTable(t, m, teainput.Type("r"))
	m, _ = updatePoolsTable(t, m, cmd())
	assert.Len(t, m.rows, 2)
	lines = plainViewLines(m.render())
	assert.Contains(t, lines[len(lines)-1], "(load failed)")
}

func TestPoolsTableNarrowTerminalHidesColumns(t *testing.T) {
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	m, _ = updatePoolsTable(t, m, tea.WindowSizeMsg{Width: 60, Height: 24})
	assert.Equal(t, []string{"SUBMITTED", "PRIORITY", "KIND"}, m.cols.hiddenNames())
	for _, line := range plainViewLines(m.render())[5:8] {
		assert.LessOrEqual(t, len([]rune(line)), 60, line)
	}
}

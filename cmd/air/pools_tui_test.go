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

const (
	testPoolA = "1d224d78-6f0e-4c1a-9d3b-5a7c2e9f0b11"
	testPoolB = "uw2-a10"
)

func testPoolsData(t *testing.T) []poolWorkloadsData {
	t.Helper()
	used, idle := int64(16), int64(0)
	alpha := poolWorkloadsFrom(poolDetailData{ID: testPoolA, AcceleratorType: "GPU_8xH100", ReservedAccelerators: 16, UsedAccelerators: &used, IdleAccelerators: &idle},
		poolWorkloads{Workloads: decodeWorkflows(t, `[
			{"job_run_id":"8850","metadata":{"creator_name":"alice@team.test"},"spec":{"compute":{"accelerator_count":8},"priority_class":"HIGH"},"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"},"submit_time":"2026-12-17T09:05:00Z"},
			{"notebook_id":"4113","metadata":{"creator_name":"cara@team.test"},"spec":{"compute":{"accelerator_count":8}},"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}},
			{"job_run_id":"8841","metadata":{"creator_name":"bob@team.test"},"spec":{"compute":{"accelerator_count":8},"priority_class":"NORMAL"},"status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING"},"submit_time":"2026-12-17T08:00:00Z"}
		]`)})
	beta := poolWorkloadsFrom(poolDetailData{ID: testPoolB, AcceleratorType: "GPU_1xA10", ReservedAccelerators: 4},
		poolWorkloads{Workloads: decodeWorkflows(t, `[
			{"job_run_id":"8790","metadata":{"creator_name":"dan@team.test"},"spec":{"compute":{"accelerator_count":1},"priority_class":"PREEMPTABLE"},"status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING"},"submit_time":"2026-12-17T07:30:00Z"}
		]`)})
	gamma := poolWorkloadsData{
		WorkloadsErrorCode: "PERMISSION_DENIED",
		WorkloadsError:     "Workloads could not be read: permission denied.",
	}
	gamma.ID, gamma.AcceleratorType, gamma.ReservedAccelerators = "pool-gamma", "GPU_1xH100", 8
	return []poolWorkloadsData{alpha, beta, gamma}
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
	source := newPoolsSource(newListStyles(r), pools, runs, reload)
	m := newTableModel[poolTableRow, poolCols](r, source, source.rows())
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	return next.(poolsTableModel)
}

func updatePoolsTable(t *testing.T, m poolsTableModel, msg tea.Msg) (poolsTableModel, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(poolsTableModel), cmd
}

// pressPoolsTable presses a key and runs the command it returns, as the
// program would.
func pressPoolsTable(t *testing.T, m poolsTableModel, key string) poolsTableModel {
	t.Helper()
	m, cmd := updatePoolsTable(t, m, teainput.Press(key))
	require.NotNil(t, cmd, key)
	m, _ = updatePoolsTable(t, m, cmd())
	return m
}

func TestPoolsTableShowsSummaryAndWorkloads(t *testing.T) {
	// Every pool's rows, grouped in summary order, with the pool id cut short in
	// the table and in full in the summary.
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	assert.Equal(t, []string{
		"   POOL                                  TYPE        RESERVED  USED  IDLE  QUEUED",
		"   1d224d78-6f0e-4c1a-9d3b-5a7c2e9f0b11  GPU_8xH100  16        16    0     2",
		"   uw2-a10                               GPU_1xA10   4         -     -     0",
		"   pool-gamma                            GPU_1xH100  8         -     -     -",
		"   pool-gamma: Workloads could not be read: permission denied.",
		"",
		"   POOL       RUN   KIND      OWNER            PRIORITY     GPUS  STATE      SUBMITTED",
		"▸  1d224d78…  8841  job       bob@team.test    NORMAL          8  ● RUNNING  2026-12-17 08:00 UTC",
		"   1d224d78…  8850  job       alice@team.test  HIGH            8  ● PENDING  2026-12-17 09:05 UTC",
		"   1d224d78…  4113  notebook  cara@team.test   -               8  ● PENDING  -",
		"   uw2-a10    8790  job       dan@team.test    PREEMPTABLE     1  ● RUNNING  2026-12-17 07:30 UTC",
		"↑/↓ navigate · ←/→ page · tab pool · i info · L logs · r reload · q quit  ·  row 1/4",
	}, plainViewLines(m.render()))
}

func TestPoolsTableColors(t *testing.T) {
	// Primary cells take the body color, HIGH stands out and PREEMPTABLE
	// recedes; secondary text alone is muted.
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	assert.Equal(t, [numPoolColumns]cmdio.Color{colBlue, colRunID, colN11, colN11, colN11, colN11, colAmber, colN9}, m.rows[0].colors())
	assert.Equal(t, colAmber, m.rows[1].colors()[poolColumnPriority])
	assert.Equal(t, colN7, m.rows[3].colors()[poolColumnPriority])

	// The summary's pool id shares the POOL column's color, and a queue above
	// zero is highlighted.
	_, colors := summaryCells(testPoolsData(t)[0])
	assert.Equal(t, []cmdio.Color{colBlue, colN11, colN11, colN11, colN11, colAmber}, colors)
	_, colors = summaryCells(testPoolsData(t)[1])
	assert.Equal(t, colN11, colors[5])

	// The rendered cell carries the style: rendering it alone with that color
	// gives the same text the row contains.
	cell := m.source.(poolsSource).styles.cell(m.styles.r.NewStyle(), "HIGH", m.cols.widths[poolColumnPriority], colAmber, false, false, "")
	assert.Contains(t, m.source.renderRow(m.cols, m.rows[1], false), cell)
}

func TestPoolsTableShortPoolID(t *testing.T) {
	assert.Equal(t, "1d224d78…", shortPoolID(testPoolA))
	assert.Equal(t, "uw2-8xh1…", shortPoolID("uw2-8xh100-pool"))
	assert.Equal(t, "uw2-a10", shortPoolID(testPoolB))
}

func TestPoolsTableCyclesPools(t *testing.T) {
	m := newPoolsTableModel(t, testPoolsData(t), nil)

	// tab selects the first pool: the summary marks it, the table shows its rows
	// only and drops the POOL column, and the counter counts its rows.
	m = pressPoolsTable(t, m, "tab")
	lines := plainViewLines(m.render())
	assert.Equal(t, "▸  1d224d78-6f0e-4c1a-9d3b-5a7c2e9f0b11  GPU_8xH100  16        16    0     2", lines[1])
	assert.Equal(t, "   RUN   KIND      OWNER            PRIORITY  GPUS  STATE      SUBMITTED", lines[6])
	assert.Len(t, m.rows, 3)
	assert.Contains(t, lines[len(lines)-1], "row 1/3")

	// The next pool, then the pool without readable workloads, then every pool
	// again; shift+tab goes back.
	m = pressPoolsTable(t, m, "tab")
	require.Len(t, m.rows, 1)
	assert.Equal(t, "8790", m.rows[0].JobRunID)
	m = pressPoolsTable(t, m, "tab")
	assert.Empty(t, m.rows)
	assert.Contains(t, plainViewLines(m.render()), "No running or queued workloads in this GPU Pool.")
	m = pressPoolsTable(t, m, "tab")
	assert.Len(t, m.rows, 4)
	m = pressPoolsTable(t, m, "shift+tab")
	assert.Equal(t, "pool-gamma", m.source.(poolsSource).selected)
}

func TestPoolsTableOnePool(t *testing.T) {
	// With one pool there is no POOL column and nothing to choose.
	m := newPoolsTableModel(t, testPoolsData(t)[:1], nil)
	lines := plainViewLines(m.render())
	assert.Equal(t, "   RUN   KIND      OWNER            PRIORITY  GPUS  STATE      SUBMITTED", lines[3])
	assert.Equal(t, "↑/↓ navigate · ←/→ page · i info · L logs · r reload · q quit  ·  row 1/3", lines[len(lines)-1])
	_, cmd := updatePoolsTable(t, m, teainput.Press("tab"))
	assert.Nil(t, cmd)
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
	m, _ = updatePoolsTable(t, m, teainput.Type("j"))
	m, _ = updatePoolsTable(t, m, teainput.Type("j"))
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
		// The running workload has ended and pool-gamma is readable now.
		alpha := pools[0]
		alpha.Workloads = alpha.Workloads[1:]
		gamma := poolWorkloadsData{poolDetailData: pools[2].poolDetailData, Workloads: []poolWorkloadRow{}}
		zero := int64(0)
		gamma.TotalWorkloads, gamma.QueuedWorkloads = &zero, &zero
		return []poolWorkloadsData{alpha, pools[1], gamma}, nil
	}
	m := newPoolsTableModel(t, pools, reload)

	// Reload keeps the selected pool.
	m = pressPoolsTable(t, m, "tab")
	m, cmd := updatePoolsTable(t, m, teainput.Type("r"))
	require.NotNil(t, cmd)
	m, _ = updatePoolsTable(t, m, cmd())
	lines := plainViewLines(m.render())
	assert.Equal(t, "   pool-gamma                            GPU_1xH100  8         -     -     0", lines[3])
	assert.NotContains(t, lines, "   pool-gamma: Workloads could not be read: permission denied.")
	assert.Equal(t, testPoolA, m.source.(poolsSource).selected)
	assert.Len(t, m.rows, 2)

	// A failed reload keeps the rows and says so.
	m, cmd = updatePoolsTable(t, m, teainput.Type("r"))
	m, _ = updatePoolsTable(t, m, cmd())
	assert.Len(t, m.rows, 2)
	lines = plainViewLines(m.render())
	assert.Contains(t, lines[len(lines)-1], "(load failed)")
}

func TestPoolsTableNarrowTerminalHidesColumns(t *testing.T) {
	// SUBMITTED fits a normal terminal with the short POOL column and goes first
	// when the terminal narrows.
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	assert.Empty(t, m.cols.hiddenNames())
	m, _ = updatePoolsTable(t, m, tea.WindowSizeMsg{Width: 70, Height: 24})
	assert.Equal(t, []string{"SUBMITTED", "PRIORITY"}, m.cols.hiddenNames())
	for _, line := range plainViewLines(m.render())[6:11] {
		assert.LessOrEqual(t, len([]rune(line)), 70, line)
	}
}

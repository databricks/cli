package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/teainput"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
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
			{"job_run_id":"8841","metadata":{"creator_name":"bob@team.test"},"spec":{"compute":{"accelerator_count":8},"priority_class":"NORMAL"},"status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING","start_time":"2026-12-17T08:10:00Z","mlflow":{"experiment_id":"4410","run_id":"0f6b2c9e4d1a4c7e8b3f5a6d7e8f9a01"}},"submit_time":"2026-12-17T08:00:00Z"}
		]`)})
	beta := poolWorkloadsFrom(poolDetailData{ID: testPoolB, AcceleratorType: "GPU_1xA10", ReservedAccelerators: 4},
		poolWorkloads{Workloads: decodeWorkflows(t, `[
			{"job_run_id":"8790","metadata":{"creator_name":"dan@team.test"},"spec":{"compute":{"accelerator_count":1},"priority_class":"PREEMPTABLE"},"status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING","start_time":"2026-12-17T07:45:00Z"},"submit_time":"2026-12-17T07:30:00Z"}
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

// testPoolsNow is the clock of the pools table tests, an hour and a bit after
// the latest submit time of testPoolsData.
var testPoolsNow = time.Date(2026, 12, 17, 10, 15, 30, 0, time.UTC)

func newPoolsTableModel(t *testing.T, pools []poolWorkloadsData, reload func(context.Context) ([]poolWorkloadsData, error)) poolsTableModel {
	t.Helper()
	poolsNow = func() time.Time { return testPoolsNow }
	t.Cleanup(func() { poolsNow = time.Now })
	ctx := cmdio.MockDiscard(t.Context())
	r, _ := cmdio.NewRenderer(ctx, io.Discard)
	runs := runsSource{fetcher: &runFetcher{ctx: ctx, w: newTestWorkspaceClient(t, "https://x.test")}}
	source := newPoolsSource(newListStyles(r), pools, runs, reload)
	source.links = runLinks{host: "https://x.test"}
	m := newTableModel[poolTableRow, poolCols](r, source, source.rows())
	next, _ := m.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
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
		"   POOL       RUN   KIND      OWNER            PRIORITY     GPUS  STATE      STARTED                   MLFLOW",
		"▸  1d224d78…  8841  job       bob@team.test    NORMAL          8  ● RUNNING  12-17 08:10 (2h 5m ago)   …a6d7e8f9a01",
		"   1d224d78…  8850  job       alice@team.test  HIGH            8  ● PENDING  -                         -",
		"   1d224d78…  4113  notebook  cara@team.test   -               8  ● PENDING  -                         -",
		"   uw2-a10    8790  job       dan@team.test    PREEMPTABLE     1  ● RUNNING  12-17 07:45 (2h 30m ago)  -",
		"↑/↓ navigate · ←/→ page · tab pool · i info · L logs · r reload · q quit  ·  row 1/4",
	}, plainViewLines(m.render()))
}

func TestPoolsTableEscapesControlCharacters(t *testing.T) {
	// The pool id, owner and state come from the server.
	m := newPoolsTableModel(t, []poolWorkloadsData{{
		ID:              "p\x1b]0;t\x07",
		AcceleratorType: "GPU\x1b[2J",
		MoreNotShown:    true,
		Workloads:       []poolWorkloadRow{{State: "RUN\x1b[2J", Owner: "o\x1b]0;t\x07\tx\ny", JobRunID: "7"}},
	}}, nil)
	view := m.render()
	assert.NotContains(t, view, "\x1b]0;")
	assert.NotContains(t, view, "\x1b[2J")
	// A tab or newline in a cell would add a column or a row.
	assert.NotContains(t, view, "\t")
	assert.Contains(t, view, `o\u001b]0;t\u0007\tx\ny`)
	assert.Contains(t, view, `p\u001b]0;t\u0007: Not all workloads are shown.`)
	assert.Contains(t, view, `GPU\u001b[2J`)
	assert.Contains(t, view, `● RUN\u001b[2J`)
}

func TestPoolsTableColors(t *testing.T) {
	// Primary cells take the body color, HIGH stands out and PREEMPTABLE
	// recedes; secondary text alone is muted.
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	assert.Equal(t, [numPoolColumns]cmdio.Color{colN11, colRunID, colN11, colN11, colN11, colN11, colBlue, colN9, colBlue}, m.rows[0].colors())
	assert.Equal(t, colAmber, m.rows[1].colors()[poolColumnPriority])
	assert.Equal(t, colN7, m.rows[3].colors()[poolColumnPriority])

	// The pool ids take the body color, leaving blue to RUNNING, and a queue
	// above zero is highlighted.
	colors := summaryColors(testPoolsData(t)[0])
	assert.Equal(t, []cmdio.Color{colN11, colN11, colN11, colN11, colN11, colAmber}, colors)

	// Waiting, starting and running each have their own color, unlike in
	// `air list`, and terminating does not share waiting's amber.
	assert.Equal(t, colAmber, poolStateColor("PENDING"))
	assert.Equal(t, colGreen, poolStateColor("STARTING"))
	assert.Equal(t, colBlue, poolStateColor("RUNNING"))
	assert.Equal(t, colN9, poolStateColor("TERMINATING"))
	assert.Equal(t, colAmber, m.rows[1].colors()[poolColumnState])
	colors = summaryColors(testPoolsData(t)[1])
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
	assert.Equal(t, "   RUN   KIND      OWNER            PRIORITY  GPUS  STATE      STARTED                  MLFLOW", lines[6])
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
	assert.Equal(t, "   RUN   KIND      OWNER            PRIORITY  GPUS  STATE      STARTED                  MLFLOW", lines[3])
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

func TestPoolsTableEscapesTheReloadError(t *testing.T) {
	// The error carries the server's message: an escape sequence in it must not reach the
	// terminal, and a newline must not make the heading taller than the rows leave room for.
	reload := func(context.Context) ([]poolWorkloadsData, error) {
		return nil, errors.New("boom\x1b]0;title\x07\x1b[2J\nnext")
	}
	m := newPoolsTableModel(t, testPoolsData(t), reload)
	before := len(m.headingRows())
	m, cmd := updatePoolsTable(t, m, teainput.Type("r"))
	require.NotNil(t, cmd)
	m, _ = updatePoolsTable(t, m, cmd())
	view := m.render()
	assert.NotContains(t, view, "\x1b]0;")
	assert.NotContains(t, view, "\x1b[2J")
	assert.Len(t, m.headingRows(), before+1)
	assert.Contains(t, plainViewLines(view), `Could not reload: boom\u001b]0;title\u0007\u001b[2J\nnext`)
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

	// A failed reload keeps the rows and says why.
	m, cmd = updatePoolsTable(t, m, teainput.Type("r"))
	m, _ = updatePoolsTable(t, m, cmd())
	assert.Len(t, m.rows, 2)
	assert.Contains(t, plainViewLines(m.render()), "Could not reload: boom")

	// The next reload clears it.
	m, cmd = updatePoolsTable(t, m, teainput.Type("r"))
	m, _ = updatePoolsTable(t, m, cmd())
	assert.NotContains(t, plainViewLines(m.render()), "Could not reload: boom")
}

func TestPoolsTableTabWaitsForReload(t *testing.T) {
	// tab while a reload is in flight does nothing, so the reload cannot land
	// on a pool picked after it started.
	m := newPoolsTableModel(t, testPoolsData(t), func(context.Context) ([]poolWorkloadsData, error) {
		return testPoolsData(t), nil
	})
	m, reload := updatePoolsTable(t, m, teainput.Type("r"))
	require.NotNil(t, reload)
	_, cmd := updatePoolsTable(t, m, teainput.Press("tab"))
	assert.Nil(t, cmd)
	m, _ = updatePoolsTable(t, m, reload())
	m = pressPoolsTable(t, m, "tab")
	assert.Equal(t, testPoolA, m.source.(poolsSource).selected)
}

func TestPoolsTableHyperlinks(t *testing.T) {
	// The server sends no run page, so RUN links to the page `air list` builds
	// from a job run id; MLFLOW links to the MLflow run's Logs tab. A notebook
	// row has neither.
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	source := m.source.(poolsSource)
	source.links = runLinks{host: "https://x.test", workspaceID: 7}

	job := source.renderRow(m.cols, m.rows[0], false)
	assert.Contains(t, job, "\x1b]8;;https://x.test/jobs/runs/8841?o=7")
	assert.Contains(t, job, "\x1b]8;;https://x.test/ml/experiments/4410/runs/0f6b2c9e4d1a4c7e8b3f5a6d7e8f9a01/logs")
	noMLflow := source.renderRow(m.cols, m.rows[1], false)
	assert.Contains(t, noMLflow, "\x1b]8;;https://x.test/jobs/runs/8850?o=7")
	assert.NotContains(t, noMLflow, "/ml/experiments/")
	assert.NotContains(t, source.renderRow(m.cols, m.rows[2], false), "\x1b]8;;")

	// A run page the server sends wins.
	sent := m.rows[1]
	sent.RunPageURL = "https://x.test/jobs/runs/8850?o=9"
	assert.Contains(t, source.renderRow(m.cols, sent, false), "\x1b]8;;https://x.test/jobs/runs/8850?o=9")

	// Without the workspace id (its lookup failed) RUN is plain text.
	source.links.workspaceID = 0
	assert.NotContains(t, source.renderRow(m.cols, m.rows[1], false), "/jobs/runs/")
}

// widePoolsData is testPoolsData with ids and owners as long as real ones.
func widePoolsData(t *testing.T) []poolWorkloadsData {
	t.Helper()
	pools := testPoolsData(t)
	for i := range pools {
		for j := range pools[i].Workloads {
			w := &pools[i].Workloads[j]
			if w.JobRunID != "" {
				w.JobRunID = "33474706704" + w.JobRunID
			}
			w.Owner = "firstname.lastname." + w.Owner
		}
	}
	return pools
}

func TestPoolsTableWidths(t *testing.T) {
	// With the short STARTED, 120 columns show every column, OWNER shrunk as
	// `air list` shrinks User; 100 columns drop KIND and MLFLOW, keeping RUN,
	// STATE, PRIORITY and OWNER.
	m := newPoolsTableModel(t, widePoolsData(t), nil)
	for _, tc := range []struct {
		width  int
		hidden []string
		header string
		row    string
	}{
		{
			width:  120,
			header: "   POOL       RUN              KIND      OWNER      PRIORITY     GPUS  STATE      STARTED                   MLFLOW",
			row:    "▸  1d224d78…  334747067048841  job       firstnam…  NORMAL          8  ● RUNNING  12-17 08:10 (2h 5m ago)   …a6d7e8f9a01",
		},
		{
			width:  100,
			hidden: []string{"KIND", "MLFLOW"},
			header: "   POOL       RUN              OWNER          PRIORITY     GPUS  STATE      STARTED",
			row:    "▸  1d224d78…  334747067048841  firstname.la…  NORMAL          8  ● RUNNING  12-17 08:10 (2h 5m ago)",
		},
	} {
		m, _ = updatePoolsTable(t, m, tea.WindowSizeMsg{Width: tc.width, Height: 24})
		assert.Equal(t, tc.hidden, m.cols.hiddenNames(), tc.width)
		lines := plainViewLines(m.render())
		assert.Equal(t, tc.header, lines[6], tc.width)
		assert.Equal(t, tc.row, lines[7], tc.width)
		for _, line := range lines {
			assert.LessOrEqual(t, ansi.StringWidth(line), tc.width, line)
		}
	}
}

func TestPoolsTableNarrowTerminalHidesColumns(t *testing.T) {
	// Every column fits a normal terminal with the short POOL column; a narrow
	// one drops KIND, MLFLOW and the time columns first.
	m := newPoolsTableModel(t, testPoolsData(t), nil)
	assert.Empty(t, m.cols.hiddenNames())
	m, _ = updatePoolsTable(t, m, tea.WindowSizeMsg{Width: 70, Height: 24})
	assert.Equal(t, []string{"KIND", "MLFLOW", "STARTED"}, m.cols.hiddenNames())
	// Every line fits, the summary above the table included.
	for _, line := range plainViewLines(m.render()) {
		assert.LessOrEqual(t, ansi.StringWidth(line), 70, line)
	}
}

func TestTaskKeyOfTaskRun(t *testing.T) {
	run := &jobs.Run{Tasks: []jobs.RunTask{{TaskKey: "prep", RunId: 11}, {TaskKey: "train", RunId: 12}}}
	assert.Equal(t, "train", taskKeyOfTaskRun(run, "12"))
	assert.Equal(t, "prep", taskKeyOfTaskRun(run, "11"))
	assert.Empty(t, taskKeyOfTaskRun(run, "99"))
	assert.Empty(t, taskKeyOfTaskRun(run, ""))
}

func TestPoolsTableDetailsShowTheTaskOnThePool(t *testing.T) {
	// A job of two AI runtime tasks where the second holds the pool: i and L
	// show that task, not the first.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.2/jobs/runs/get" {
			_, _ = w.Write([]byte(`{"run_id":8841,"tasks":[{"task_key":"prep","run_id":11},{"task_key":"train","run_id":12}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	ctx := cmdio.MockDiscard(t.Context())
	s := poolsSource{runs: runsSource{fetcher: &runFetcher{ctx: ctx, w: newTestWorkspaceClient(t, srv.URL)}}}
	var gotKey string
	render := func(_ context.Context, _ *databricks.WorkspaceClient, run *jobs.Run, runID int64, taskKey string) (string, error) {
		gotKey = taskKey
		return "details", nil
	}
	msg := s.taskDetail("Run Details", 8841, "12", render)().(detailMsg)
	require.NoError(t, msg.err)
	assert.Equal(t, "train", gotKey)
	assert.Equal(t, "details", msg.body)
}

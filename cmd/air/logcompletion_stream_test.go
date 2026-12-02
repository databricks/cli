package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type completionStreamFixture struct {
	selectedPolls   atomic.Int32
	probes          atomic.Int32
	retry           bool
	failedNode      bool
	terminalFailure bool
	terminalAfter   int32
	taskFailure     bool
	probeError      bool
	unknownNodes    bool
	plain           bool
	pending         bool
}

func (f *completionStreamFixture) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs/runs/get"):
			attempt := 0
			if f.retry && f.selectedPolls.Load() >= 2 {
				attempt = 1
			}
			state := map[string]string{"life_cycle_state": "RUNNING"}
			if f.pending {
				state["life_cycle_state"] = "PENDING"
			}
			if (f.terminalFailure || f.probeError || f.unknownNodes) && (f.selectedPolls.Load() >= 6 || (f.terminalAfter > 0 && f.selectedPolls.Load() >= f.terminalAfter)) {
				state = map[string]string{"life_cycle_state": "TERMINATED", "result_state": "FAILED"}
			}
			task := map[string]any{"run_id": 11 + attempt, "attempt_number": attempt}
			if f.taskFailure {
				task["state"] = map[string]string{"life_cycle_state": "TERMINATED", "result_state": "FAILED"}
			}
			if !f.unknownNodes {
				task["ai_runtime_task"] = map[string]any{"deployments": []any{map[string]any{"compute": map[string]any{"accelerator_type": "GPU_1xA10", "accelerator_count": 2}}}}
			}
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"run_id": 5, "start_time": 1700000000000, "state": state, "tasks": []any{task}}))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			probe := r.URL.Query().Get("from") == ""
			if probe {
				f.probes.Add(1)
				if f.probeError {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			} else if r.URL.Query().Get("ascending") == "true" {
				f.selectedPolls.Add(1)
			}
			attempt, err := strconv.Atoi(r.URL.Query().Get("ref.attempt_number"))
			assert.NoError(t, err, "every query must select an explicit attempt")
			node, err := strconv.Atoi(r.URL.Query().Get("filter.node_index"))
			assert.NoError(t, err)
			outcome := "Completed at Tue Dec 1 12:00:00 UTC 2026"
			if node == 1 && f.failedNode && (!f.retry || attempt == 0) {
				outcome = "ERROR: Script failed with exit code 7 after 3s"
			}
			lines := completionTestLines(fmt.Sprintf("Time in container: %d.0s", attempt+1), outcome)
			if f.plain {
				lines = nil
				for i := range logCompletionContextLines {
					lines = append(lines, fmt.Sprintf("line%d", i))
				}
			}
			records := make([]logRecord, len(lines))
			for i, line := range lines {
				records[i] = logRecord{RecordID: fmt.Sprintf("%d-%d-%d", attempt, node, i), TimeUnixNano: json.Number(strconv.FormatInt(1700000001000000000+int64(attempt)*1000000000+int64(i), 10)), Body: line, NodeIndex: node}
			}
			if r.URL.Query().Get("ascending") == "false" {
				slices.Reverse(records)
			}
			assert.NoError(t, json.NewEncoder(w).Encode(bricklensLogsResponse{LogRecords: records}))
		default:
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{}))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLogsFollowAllNodesCompletion(t *testing.T) {
	originalPoll, originalSettle := bricklensPollInterval, logCompletionSettleTime
	bricklensPollInterval, logCompletionSettleTime = time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { bricklensPollInterval, logCompletionSettleTime = originalPoll, originalSettle })
	for _, tc := range []struct {
		name    string
		fixture *completionStreamFixture
		json    bool
		tail    int
		fail    bool
	}{
		{
			name:    "all nodes succeed",
			fixture: &completionStreamFixture{},
			tail:    100,
		},
		{
			name:    "Jobs startup status lags",
			fixture: &completionStreamFixture{pending: true},
			tail:    100,
		},
		{
			name:    "JSON",
			fixture: &completionStreamFixture{},
			json:    true,
			tail:    100,
		},
		{
			name:    "small tail",
			fixture: &completionStreamFixture{},
			tail:    1,
		},
		{
			name:    "small tail without summary",
			fixture: &completionStreamFixture{plain: true, terminalFailure: true},
			tail:    1,
			fail:    true,
		},
		{
			name:    "another node fails",
			fixture: &completionStreamFixture{failedNode: true, terminalFailure: true},
			tail:    100,
			fail:    true,
		},
		{
			name:    "retry then succeed",
			fixture: &completionStreamFixture{failedNode: true, retry: true},
			tail:    100,
		},
		{
			name:    "Jobs failure wins",
			fixture: &completionStreamFixture{terminalFailure: true, terminalAfter: 2},
			tail:    100,
			fail:    true,
		},
		{
			name:    "task failure wins",
			fixture: &completionStreamFixture{taskFailure: true, terminalFailure: true},
			tail:    100,
			fail:    true,
		},
		{
			name:    "probe error keeps Jobs fallback",
			fixture: &completionStreamFixture{probeError: true},
			tail:    100,
			fail:    true,
		},
		{
			name:    "unknown nodes keep Jobs fallback",
			fixture: &completionStreamFixture{unknownNodes: true},
			tail:    100,
			fail:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := tc.fixture.server(t)
			output := flags.OutputText
			if tc.json {
				output = flags.OutputJSON
			}
			var stdout, stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{NoColor: true}))
			ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL))
			cmd := withOutput(newLogsCommand(), output)
			cmd.SetContext(ctx)
			cmd.SetOut(&stdout)
			require.NoError(t, cmd.ParseFlags([]string{"--follow", "--tail", strconv.Itoa(tc.tail)}))
			err := cmd.RunE(cmd, []string{"5"})
			if tc.fail {
				require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			} else {
				require.NoError(t, err)
			}
			assert.NoError(t, ctx.Err())
			assert.NotContains(t, stdout.String(), "ERROR: Script failed with exit code 7", "other nodes' probe logs stay hidden")
			if tc.fixture.retry {
				assert.Contains(t, stderr.String(), "Retrying (1)")
				assert.Contains(t, stdout.String(), "Time in container: 2.0s")
			}
			if tc.fail && tc.fixture.terminalAfter == 0 {
				assert.GreaterOrEqual(t, tc.fixture.selectedPolls.Load(), int32(6))
			}
			if tc.fixture.unknownNodes || tc.fixture.plain || tc.fixture.taskFailure {
				assert.Zero(t, tc.fixture.probes.Load())
			} else {
				assert.Positive(t, tc.fixture.probes.Load())
			}
			if tc.tail == 1 {
				assert.NotContains(t, stdout.String(), "Execution Summary")
			}
			if tc.fixture.plain {
				assert.Contains(t, stdout.String(), "line7")
				assert.NotContains(t, stdout.String(), "line0")
			}
			assert.NotContains(t, stdout.String(), "\"status\":\"SUCCESS\"")
		})
	}
}

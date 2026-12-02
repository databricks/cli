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
	jobsmocks "github.com/databricks/databricks-sdk-go/experimental/mocks/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestLogsFollowAllNodesCompletion(t *testing.T) {
	oldPoll, oldSettle := bricklensPollInterval, logCompletionSettleTime
	bricklensPollInterval, logCompletionSettleTime = time.Millisecond, 0
	t.Cleanup(func() { bricklensPollInterval, logCompletionSettleTime = oldPoll, oldSettle })
	for _, tc := range []struct {
		name          string
		transition    string
		defaultFollow bool
		late          bool
	}{
		{
			name: "all nodes succeed while displaying node one",
		},
		{
			name:          "default follow waits for Jobs",
			defaultFollow: true,
		},
		{
			name: "late older record recovers",
			late: true,
		},
		{
			name:       "final check catches failure",
			transition: "failure",
		},
		{
			name:       "final check catches retry",
			transition: "retry",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var polls, probes, runReads atomic.Int32
			var expectedAttempt atomic.Int32
			var probedNodes atomic.Uint32
			var confirmed atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/logs") {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				q := r.URL.Query()
				node, err := strconv.Atoi(q.Get("filter.node_index"))
				assert.NoError(t, err)
				attempt := 0
				if value := q.Get("ref.attempt_number"); value != "" {
					attempt, err = strconv.Atoi(value)
					assert.NoError(t, err)
					assert.EqualValues(t, expectedAttempt.Load(), attempt)
				}
				if q.Get("from") == "" {
					assert.NotEmpty(t, q.Get("ref.attempt_number"))
					probedNodes.Or(1 << node)
					if node == 0 {
						probes.Add(1)
					}
				} else if q.Get("ascending") == "true" {
					polls.Add(1)
				}
				lines := append([]string{fmt.Sprintf("node %d", node)}, completionTestLines(fmt.Sprintf("Time in container: %d.0s", attempt+1), "Completed at Tue Dec  1 12:00:00 UTC 2026")...)
				records := make([]logRecord, len(lines))
				for i, line := range lines {
					records[i] = logRecord{RecordID: fmt.Sprintf("%d-%d-%d", attempt, node, i), TimeUnixNano: json.Number(strconv.FormatInt(1700000001000000000+int64(attempt)*1000000000+int64(i), 10)), Body: line, NodeIndex: node}
				}
				if tc.late && polls.Load() >= 2 {
					records = append([]logRecord{{RecordID: "late", TimeUnixNano: "1700000000000000000", Body: "older record indexed late", NodeIndex: node}}, records...)
				}
				if q.Get("ascending") == "false" {
					slices.Reverse(records)
				}
				assert.NoError(t, json.NewEncoder(w).Encode(bricklensLogsResponse{LogRecords: records}))
			}))
			t.Cleanup(srv.Close)
			w := newTestWorkspaceClient(t, srv.URL)
			api := jobsmocks.NewMockJobsInterface(t)
			w.Jobs = api
			api.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 123}).RunAndReturn(func(context.Context, jobs.GetRunRequest) (*jobs.Run, error) {
				run := airRunWithCompute("GPU_1xA10", 2)
				run.StartTime = 1700000000000
				run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}
				if tc.defaultFollow && runReads.Add(1) >= 2 {
					run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}
				}
				// Change Jobs only after the last all-node check, immediately before early exit.
				if tc.transition != "" && probes.Load() >= 1+bricklensTerminalEmptyPolls {
					confirmed.Store(true)
					if tc.transition == "failure" {
						run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}
					} else {
						expectedAttempt.Store(1)
						run.Tasks[0].AttemptNumber = 1
						run.Tasks[0].RunId++
					}
				}
				return run, nil
			})
			var stdout, stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			ctx = cmdctx.SetWorkspaceClient(cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{NoColor: true})), w)
			cmd := withOutput(newLogsCommand(), flags.OutputText)
			cmd.SetContext(ctx)
			cmd.SetOut(&stdout)
			args := []string{"--follow", "--node", "1"}
			if !tc.defaultFollow {
				args = append(args, "--exit-on-success")
			}
			require.NoError(t, cmd.ParseFlags(args))
			err := cmd.RunE(cmd, []string{"123"})
			if tc.defaultFollow || tc.transition == "failure" {
				require.ErrorIs(t, err, root.ErrAlreadyPrinted)
				assert.NotContains(t, stderr.String(), "finished successfully.")
			} else {
				require.NoError(t, err)
				assert.Contains(t, stderr.String(), "All 2 nodes finished successfully.")
			}
			if tc.defaultFollow {
				assert.Zero(t, probedNodes.Load())
			} else {
				assert.Equal(t, uint32(3), probedNodes.Load(), "check both nodes")
			}
			assert.Contains(t, stdout.String(), "node 1")
			assert.NotContains(t, stdout.String(), "node 0", "other nodes' probe output stays hidden")
			if tc.transition != "" {
				assert.True(t, confirmed.Load())
			}
			if tc.transition == "retry" {
				assert.Contains(t, stderr.String(), "Retrying (1)")
				assert.Contains(t, stdout.String(), "Time in container: 2.0s")
			}
			if tc.late {
				assert.Equal(t, 1, strings.Count(stdout.String(), "older record indexed late"))
			}
		})
	}
}

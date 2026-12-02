package aircmd

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	mlflowNode0 = "logs/attempt_0/node_0"
	mlflowNode1 = "logs/attempt_0/node_1"
)

func mlflowCompletionSummary() string {
	return strings.Join(completionTestLines("Time in container: 0.3s", "Completed at Tue Dec 1 12:00:00 UTC 2026"), "\n") + "\n"
}

// Only signed downloads need HTTP; Jobs and artifact metadata use the SDK mocks.
func mlflowCompletionClient(t *testing.T, chunks map[string]string) (*mocks.MockWorkspaceClient, *atomic.Int32) {
	t.Helper()
	dirs := map[string][]ml.FileInfo{"logs": {{Path: "logs/attempt_0", IsDir: true}, {Path: "logs/attempt_1", IsDir: true}}}
	for name := range chunks {
		dirs[path.Dir(name)] = append(dirs[path.Dir(name)], ml.FileInfo{Path: name})
	}
	var base string
	var otherReads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("path")
		if strings.HasSuffix(r.URL.Path, "/credentials-for-read") {
			_, _ = fmt.Fprintf(w, `{"credential_infos":[{"signed_uri":%q}]}`, base+"/artifact?path="+url.QueryEscape(name))
		} else if r.URL.Path == "/artifact" {
			if path.Dir(name) == mlflowNode1 {
				otherReads.Add(1)
			}
			if body, ok := chunks[name]; ok {
				_, _ = fmt.Fprint(w, body)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		} else {
			_, _ = fmt.Fprint(w, `{}`)
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)
	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &config.Config{Host: srv.URL, Token: "token", RateLimitPerSecond: 10000}
	m.GetMockExperimentsAPI().EXPECT().GetRun(mock.Anything, mock.Anything).Return(&ml.GetRunResponse{}, nil)
	m.GetMockExperimentsAPI().EXPECT().ListArtifacts(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, req ml.ListArtifactsRequest) listing.Iterator[ml.FileInfo] {
		files := listing.SliceIterator[ml.FileInfo](slices.Clone(dirs[req.Path]))
		return &files
	})
	return m, &otherReads
}

func mlflowCompletionRun(attempt int) *jobs.Run {
	run := airRunWithCompute("GPU_1xA10", 2)
	run.RunId = 5
	run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}
	run.Tasks[0].RunId = int64(101 + attempt)
	run.Tasks[0].AttemptNumber = attempt
	return run
}

func streamMLflowCompletion(t *testing.T, m *mocks.MockWorkspaceClient) (bool, string, string) {
	t.Helper()
	oldInterval, oldSettle := retryCheckInterval, logCompletionSettleTime
	retryCheckInterval, logCompletionSettleTime = time.Millisecond, 0
	t.Cleanup(func() { retryCheckInterval, logCompletionSettleTime = oldInterval, oldSettle })
	m.GetMockJobsAPI().EXPECT().GetRunOutputByRunId(mock.Anything, mock.Anything).Return(&jobs.RunOutput{
		AiRuntimeTaskOutput: &jobs.AiRuntimeTaskOutput{MlflowExperimentId: "exp", MlflowRunId: "completion-run"},
	}, nil)
	var out, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, &stderr, cmdio.TestOptions{NoColor: true})), 5*time.Second)
	defer cancel()
	ok, err := streamMLflowLogs(ctx, m.WorkspaceClient, &out,
		logRequest{runID: 5, attempt: -1, completion: &runLogCompletion{nodes: 2}},
		logRunStatus{lifeCycleState: "RUNNING", nodeCount: 2})
	require.NoError(t, err)
	return ok, out.String(), stderr.String()
}

func TestMLflowLogsCompleteWhileJobsRunning(t *testing.T) {
	summary := mlflowCompletionSummary()
	m, probes := mlflowCompletionClient(t, map[string]string{
		mlflowNode0 + "/logs-0.chunk.txt": "earlier partial",
		mlflowNode0 + "/logs-1.chunk.txt": " line\n" + summary,
		mlflowNode1 + "/logs-0.chunk.txt": summary,
	})
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, mock.Anything).Return(mlflowCompletionRun(0), nil)
	ok, out, stderr := streamMLflowCompletion(t, m)
	assert.True(t, ok)
	assert.Equal(t, "earlier partial\n line\n"+summary, out)
	assert.Equal(t, "All 2 nodes finished successfully.\nThe job run is still finalizing. Run \"databricks air get 5\" for its final status.\n", stderr)
	assert.Positive(t, probes.Load())
	m.GetMockJobsAPI().AssertNumberOfCalls(t, "GetRunOutputByRunId", int(probes.Load()))
	m.GetMockExperimentsAPI().AssertNumberOfCalls(t, "ListArtifacts", 4*int(probes.Load()))
}

func TestMLflowCompletionChecksOtherNode(t *testing.T) {
	summary := mlflowCompletionSummary()
	m, probes := mlflowCompletionClient(t, map[string]string{
		mlflowNode0 + "/logs-0.chunk.txt": summary,
		mlflowNode1 + "/logs-0.chunk.txt": strings.Replace(summary, "Completed at Tue Dec 1 12:00:00 UTC 2026", "ERROR: Script failed with exit code 7 after 1s", 1),
	})
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, jobs.GetRunRequest) (*jobs.Run, error) {
		run := mlflowCompletionRun(0)
		if probes.Load() > bricklensTerminalEmptyPolls {
			run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}
		}
		return run, nil
	})
	ok, out, stderr := streamMLflowCompletion(t, m)
	assert.False(t, ok)
	assert.Equal(t, summary, out)
	assert.Empty(t, stderr)
}

func TestMLflowCompletionRechecksRunAfterNodeProbes(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%t", retry), func(t *testing.T) {
			summary := mlflowCompletionSummary()
			m, probes := mlflowCompletionClient(t, map[string]string{
				mlflowNode0 + "/logs-0.chunk.txt":        summary,
				mlflowNode1 + "/logs-0.chunk.txt":        summary,
				"logs/attempt_1/node_0/logs-0.chunk.txt": "retry failed\n",
			})
			var changed bool
			m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, jobs.GetRunRequest) (*jobs.Run, error) {
				run := mlflowCompletionRun(0)
				if probes.Load() >= 1+bricklensTerminalEmptyPolls {
					if retry {
						run = mlflowCompletionRun(1)
					}
					if changed || !retry {
						run.State = &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed}
					}
					changed = true
				}
				return run, nil
			})
			ok, out, stderr := streamMLflowCompletion(t, m)
			assert.True(t, changed)
			assert.False(t, ok)
			assert.Contains(t, out, summary)
			assert.Empty(t, stderr)
			if retry {
				assert.Contains(t, out, "retry failed\n")
			}
		})
	}
}

func TestReadMLflowCompletionTail(t *testing.T) {
	summary := mlflowCompletionSummary()
	cut := strings.Index(summary, "Time in container:")
	for _, tc := range []struct {
		name    string
		last    int
		partial bool
		missing bool
		want    bool
	}{
		{
			name: "adjacent chunks",
			last: 1,
			want: true,
		},
		{
			name: "missing chunk",
			last: 2,
		},
		{
			name:    "partial last line",
			last:    1,
			partial: true,
		},
		{
			name:    "download failure",
			last:    1,
			missing: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lastPath := fmt.Sprintf("%s/logs-%d.chunk.txt", mlflowNode0, tc.last)
			chunks := map[string]string{mlflowNode0 + "/logs-0.chunk.txt": summary[:cut], lastPath: summary[cut:]}
			if tc.partial {
				chunks[lastPath] = strings.TrimSuffix(chunks[lastPath], "\n")
			}
			m, _ := mlflowCompletionClient(t, chunks)
			if tc.missing {
				delete(chunks, lastPath)
			}
			lines, err := readMLflowCompletionTail(t.Context(), m.WorkspaceClient, "completion-run", mlflowNode0)
			if tc.missing {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tc.want {
				assert.Equal(t, strings.Split(strings.TrimSuffix(summary, "\n"), "\n"), lines)
			} else {
				assert.Empty(t, lines)
			}
		})
	}
}

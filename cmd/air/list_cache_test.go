package aircmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cache/v2"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// putRow caches a single-row run, the common case in these tests.
func putRow(ctx context.Context, c *cache.Store, host string, runID int64, tasks []jobs.RunTask, submitTimeMs int64, row listRow, fields filterFields) {
	putEntries(ctx, c, host, runID, []taskEntry{{entry: listedRun{row: row, tasks: tasks}, fields: fields}}, submitTimeMs)
}

// rawCached reads the persisted value for a run, to check what was stored.
func rawCached(t *testing.T, ctx context.Context, c *cache.Store, host string, runID int64) cachedRuns {
	t.Helper()
	got, ok := cache.Get[cachedRuns](ctx, c, listCacheSpec(), listCacheKey(host, runID))
	require.True(t, ok)
	return got
}

func TestListCacheRoundTrip(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	ctx := t.Context()
	c := newListCache(ctx)

	_, ok := cachedEntries(ctx, c, "https://host.test", 42)
	require.False(t, ok, "miss before write")

	row := listRow{
		RunID: "42", TaskKey: new("train"), Status: "SUCCESS", ExperimentName: new("exp"), DurationSeconds: new(int64(12)),
		AcceleratorType: new("GPU_1xA10"), NumAccelerators: new(1), DashboardURL: "https://host.test/jobs/runs/42?o=1", Experiment: "exp",
	}
	fields := filterFields{Experiment: "exp", GPUType: "GPU_1xA10", GPUCount: 1}
	tasks := []jobs.RunTask{{RunId: 420, TaskKey: "train"}, {RunId: 421, TaskKey: "train", AttemptNumber: 1}}
	putRow(ctx, c, "https://host.test", 42, tasks, 1700000000000, row, fields)

	got, ok := cachedEntries(ctx, c, "https://host.test", 42)
	require.True(t, ok, "hit after write")
	require.Len(t, got, 1)
	assert.Equal(t, row, got[0].entry.row)
	assert.Equal(t, fields, got[0].fields)
	assert.Equal(t, int64(42), got[0].entry.runID)
	assert.True(t, got[0].entry.terminal)
	assert.Equal(t, int64(1700000000000), rawCached(t, ctx, c, "https://host.test", 42).Rows[0].SubmitTimeMs)
	gotTasks := got[0].entry.tasks
	for i := range gotTasks {
		gotTasks[i].ForceSendFields = nil // set by the JSON round trip
	}
	assert.Equal(t, tasks, gotTasks)

	// Different host is a different key.
	_, ok = cachedEntries(ctx, c, "https://other.test", 42)
	assert.False(t, ok)

	// An entry with no rows or a row lacking task runs must be treated as a miss.
	cache.Put(ctx, c, listCacheSpec(), listCacheKey("https://host.test", 43), cachedRuns{})
	_, ok = cachedEntries(ctx, c, "https://host.test", 43)
	assert.False(t, ok, "an entry with no rows is a miss")
	cache.Put(ctx, c, listCacheSpec(), listCacheKey("https://host.test", 44), cachedRuns{Rows: []cachedRun{{RunID: "44"}}})
	_, ok = cachedEntries(ctx, c, "https://host.test", 44)
	assert.False(t, ok, "a row without task runs is a miss")
}

func TestListCacheKeepsOneRowPerAirTask(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	ctx := t.Context()
	c := newListCache(ctx)
	host := "https://host.test"

	putEntries(ctx, c, host, 42, []taskEntry{
		{entry: listedRun{row: listRow{RunID: "42", TaskKey: new("train"), Experiment: "exp-a"}, tasks: []jobs.RunTask{{RunId: 420, TaskKey: "train"}}}, fields: filterFields{Experiment: "exp-a"}},
		{entry: listedRun{row: listRow{RunID: "42", TaskKey: new("eval"), Experiment: "exp-b"}, tasks: []jobs.RunTask{{RunId: 421, TaskKey: "eval"}}}, fields: filterFields{Experiment: "exp-b"}},
	}, 1000)

	// The MLflow link of one task updates that row alone.
	updateCachedRow(ctx, c, host, 42, "eval", listRow{RunID: "42", TaskKey: new("eval"), Experiment: "exp-b", MLflowURL: "https://host.test/ml/x"})
	updateCachedRow(ctx, c, host, 42, "missing", listRow{RunID: "42", TaskKey: new("missing")})

	got := rawCached(t, ctx, c, host, 42).Rows
	require.Len(t, got, 2)
	assert.Equal(t, "train", got[0].TaskKey)
	assert.Empty(t, got[0].MLflowURL)
	assert.Equal(t, "eval", got[1].TaskKey)
	assert.Equal(t, "https://host.test/ml/x", got[1].MLflowURL)
	assert.Equal(t, int64(1000), got[1].SubmitTimeMs, "cache metadata is preserved")
}

func TestIndexStrategyServesCachedRowWithoutFetch(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	refs := []workflowRef{{jobRunID: 7, submitTimeMs: 1000_000}}
	srv, hits := indexAndGetServer(t, refs, map[int64]jobs.Run{7: indexRun(7, 1000_000)}, nil, nil)
	host := srv.URL

	// Pre-seed the cache for run 7 so hydration should skip runs/get entirely.
	ctx := t.Context()
	putRow(ctx, newListCache(ctx), host, 7, []jobs.RunTask{{RunId: 70}}, 1000_000, listRow{RunID: "7", Status: "SUCCESS"}, filterFields{})

	f := newRunFetcher(ctx, newTestWorkspaceClient(t, host), listQuery{
		currentUser: selfUser, limit: 10,
	})
	rows, err := f.next(10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "7", rows[0].RunID)
	assert.Equal(t, 0, hits.get, "cached run must not hit runs/get")
}

func TestIndexStrategyFiltersCachedRow(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	refs := []workflowRef{{jobRunID: 7, submitTimeMs: 1000_000}}
	srv, hits := indexAndGetServer(t, refs, map[int64]jobs.Run{7: indexRun(7, 1000_000)}, nil, nil)
	host := srv.URL

	// Cache hit under experiment "bar" must be filtered out by an experiment=foo query.
	ctx := t.Context()
	putRow(ctx, newListCache(ctx), host, 7, []jobs.RunTask{{RunId: 70}}, 1000_000,
		listRow{RunID: "7", Status: "SUCCESS", Experiment: "bar"},
		filterFields{Experiment: "bar"})

	f := newRunFetcher(ctx, newTestWorkspaceClient(t, host), listQuery{
		currentUser: selfUser, limit: 10,
		filters: listFilters{Experiment: "foo"},
	})
	rows, err := f.next(10)
	require.NoError(t, err)
	assert.Empty(t, rows, "cached row not matching the filter must be dropped")
	assert.Equal(t, 0, hits.get, "non-matching cached row must not hit runs/get")
}

func TestIndexStrategyServesMatchingCachedRow(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	refs := []workflowRef{{jobRunID: 7, submitTimeMs: 1000_000}}
	srv, hits := indexAndGetServer(t, refs, map[int64]jobs.Run{7: indexRun(7, 1000_000)}, nil, nil)
	host := srv.URL

	ctx := t.Context()
	putRow(ctx, newListCache(ctx), host, 7, []jobs.RunTask{{RunId: 70}}, 1000_000,
		listRow{RunID: "7", Status: "SUCCESS", Experiment: "foo"},
		filterFields{Experiment: "foo"})

	f := newRunFetcher(ctx, newTestWorkspaceClient(t, host), listQuery{
		currentUser: selfUser, limit: 10,
		filters: listFilters{Experiment: "foo"},
	})
	rows, err := f.next(10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "7", rows[0].RunID)
	assert.Equal(t, 0, hits.get, "matching cached row must not hit runs/get")
}

func TestIndexStrategyCachesMLflowEnrichment(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())

	run := indexRun(7, 1000_000)
	run.Tasks[0].RunId = 70
	var getHits, outputHits, mlflowHits int
	var outputRunIDs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case aiTrainingWorkflowsPath:
			_ = json.NewEncoder(w).Encode(map[string]any{"training_workflows": []map[string]any{{
				"job_run_id": "7", "submit_time": map[string]any{"seconds": 1000},
			}}})
		case "/api/2.2/jobs/runs/get":
			getHits++
			_ = json.NewEncoder(w).Encode(run)
		case "/api/2.2/jobs/runs/get-output":
			outputHits++
			outputRunIDs = append(outputRunIDs, r.URL.Query().Get("run_id"))
			if r.URL.Query().Get("run_id") != "70" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"get-output requires a task run id"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ai_runtime_task_output":{"mlflow_experiment_id":"exp1","mlflow_run_id":"mlflow1"}}`))
		case "/api/2.0/mlflow/runs/get":
			mlflowHits++
			_, _ = w.Write([]byte(`{"run":{"info":{"run_name":"training-run"}}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	query := listQuery{
		currentUser: selfUser, limit: 10,
	}
	rows, err := newRunFetcher(t.Context(), newTestWorkspaceClient(t, srv.URL), query).next(10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "-", rows[0].MLflowLabel)

	query.fetchMLflow = true
	for range 2 {
		rows, err = newRunFetcher(t.Context(), newTestWorkspaceClient(t, srv.URL), query).next(10)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, "training-run", rows[0].MLflowLabel)
		assert.Equal(t, srv.URL+"/ml/experiments/exp1/runs/mlflow1/logs", rows[0].MLflowURL)
	}

	assert.Equal(t, 1, getHits, "warm cache must skip runs/get")
	assert.Equal(t, 1, outputHits, "warm cache must skip get-output")
	assert.Equal(t, 1, mlflowHits, "warm cache must skip the MLflow lookup")
	assert.Equal(t, []string{"70"}, outputRunIDs, "get-output must use the task run id")
}

func TestIsTerminal(t *testing.T) {
	assert.True(t, isTerminal(&jobs.Run{State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated}}))
	assert.True(t, isTerminal(&jobs.Run{State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError}}))
	assert.False(t, isTerminal(&jobs.Run{State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}))
	assert.False(t, isTerminal(&jobs.Run{State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStatePending}}))
}

// Rows are derived by the release that wrote them, so another release must not
// read them, even when cachedRuns is unchanged.
func TestListCacheIsScopedToRelease(t *testing.T) {
	t.Setenv("DATABRICKS_CACHE_DIR", t.TempDir())
	original := build.GetInfo().Version
	t.Cleanup(func() { build.SetBuildVersion(original) })
	ctx := t.Context()
	c := cache.Open(ctx)

	build.SetBuildVersion("1.32.0")
	putRow(ctx, c, "https://host.test", 42, nil, 0, listRow{RunID: "42"}, filterFields{})
	_, ok := cache.Get[cachedRuns](ctx, c, listCacheSpec(), listCacheKey("https://host.test", 42))
	require.True(t, ok)

	build.SetBuildVersion("1.33.0")
	_, ok = cache.Get[cachedRuns](ctx, c, listCacheSpec(), listCacheKey("https://host.test", 42))
	assert.False(t, ok)
}

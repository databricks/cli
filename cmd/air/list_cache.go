package aircmd

import (
	"context"
	"strconv"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cache/v2"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// The AiTrainingService index path caches hydrated terminal runs on disk:
// terminal runs are immutable, so once we've paid for runs/get + get-output +
// MLflow we persist the finished row and skip those round-trips next time. The
// TTL matches AICM's ~60-day retention, after which the run drops out of the
// index anyway.
const listCacheTTL = 60 * 24 * time.Hour

// listCacheSpec scopes rows to the CLI release, as the per-release cache
// directory did before. Rows are derived by this release's code
// (cachedRunFromRow, toRow), and updateCachedRow rewrites them with a fresh
// TTL, so sharing them across releases would keep a derivation fix from ever
// reaching rows that are still listed. Bump the "v4" prefix when derivation
// changes within a release.
func listCacheSpec() cache.Spec {
	return cache.Spec{Component: "air-list-runs", TTL: listCacheTTL, Version: "v4/" + build.GetInfo().GetSanitizedVersion()}
}

// listCacheKey fingerprints a cached run. Host isolates workspaces (a Jobs run
// id is unique only within one).
func listCacheKey(host string, runID int64) cache.CacheKey {
	return cache.Key(host, strconv.FormatInt(runID, 10))
}

// cachedRuns is the persisted value for a run: one cachedRun per AI runtime
// task, before filtering (see buildTaskEntries), so a hit can be re-filtered.
type cachedRuns struct {
	Rows []cachedRun `json:"rows"`
}

// cachedRun is one persisted list row: every listRow field (including the
// table-only columns, which listRow tags json:"-" and so wouldn't survive a
// direct marshal), the filter inputs, and the submit time.
type cachedRun struct {
	RunID           string       `json:"run_id"`
	TaskKey         string       `json:"task_key"`
	RunName         string       `json:"run_name"`
	User            string       `json:"user"`
	Status          string       `json:"status"`
	StartedAt       *string      `json:"started_at"`
	IsSweep         bool         `json:"is_sweep"`
	ExperimentName  *string      `json:"experiment_name"`
	DurationSeconds *int64       `json:"duration_seconds"`
	AcceleratorType *string      `json:"accelerator_type"`
	NumAccelerators *int         `json:"num_accelerators"`
	DashboardURL    string       `json:"dashboard_url"`
	Experiment      string       `json:"experiment"`
	Duration        string       `json:"duration"`
	MLflowURL       string       `json:"mlflow_url"`
	MLflowLabel     string       `json:"mlflow_label"`
	RunURL          string       `json:"run_url"`
	ExperimentURL   string       `json:"experiment_url"`
	Accelerators    string       `json:"accelerators"`
	Fields          filterFields `json:"filter_fields"`
	SubmitTimeMs    int64        `json:"submit_time_ms"`

	// Tasks are the run's task runs (see retryTasks), which pick its MLflow link.
	Tasks []jobs.RunTask `json:"tasks"`
}

func (c cachedRun) toRow() listRow {
	return listRow{
		RunID: c.RunID, TaskKey: nilIfEmpty(c.TaskKey), RunName: c.RunName, User: c.User, Status: c.Status,
		StartedAt: c.StartedAt, IsSweep: c.IsSweep, ExperimentName: c.ExperimentName,
		DurationSeconds: c.DurationSeconds, AcceleratorType: c.AcceleratorType, NumAccelerators: c.NumAccelerators, DashboardURL: c.DashboardURL, Experiment: c.Experiment,
		Duration: c.Duration, MLflowURL: c.MLflowURL, MLflowLabel: c.MLflowLabel,
		RunURL: c.RunURL, ExperimentURL: c.ExperimentURL, Accelerators: c.Accelerators,
	}
}

func cachedRunFromRow(r listRow, tasks []jobs.RunTask, fields filterFields, submitTimeMs int64) cachedRun {
	return cachedRun{
		RunID: r.RunID, TaskKey: r.taskKey(), RunName: r.RunName, User: r.User, Status: r.Status,
		StartedAt: r.StartedAt, IsSweep: r.IsSweep, ExperimentName: r.ExperimentName,
		DurationSeconds: r.DurationSeconds, AcceleratorType: r.AcceleratorType, NumAccelerators: r.NumAccelerators, DashboardURL: r.DashboardURL, Experiment: r.Experiment,
		Duration: r.Duration, MLflowURL: r.MLflowURL, MLflowLabel: r.MLflowLabel,
		RunURL: r.RunURL, ExperimentURL: r.ExperimentURL, Accelerators: r.Accelerators,
		Tasks: tasks, Fields: fields, SubmitTimeMs: submitTimeMs,
	}
}

// newListCache opens the cache for the index path. It fails open, so any cache
// error just means every run is hydrated from the API.
func newListCache(ctx context.Context) *cache.Store {
	return cache.Open(ctx)
}

// cachedEntries returns the cached entries of a run, one per AI runtime task.
// An entry whose row lacks task runs is treated as a miss.
func cachedEntries(ctx context.Context, c *cache.Store, host string, runID int64) ([]taskEntry, bool) {
	cached, ok := cache.Get[cachedRuns](ctx, c, listCacheSpec(), listCacheKey(host, runID))
	if !ok || len(cached.Rows) == 0 {
		return nil, false
	}
	entries := make([]taskEntry, len(cached.Rows))
	for i, row := range cached.Rows {
		if len(row.Tasks) == 0 {
			return nil, false
		}
		entries[i] = taskEntry{
			entry:  listedRun{row: row.toRow(), runID: runID, taskKey: row.TaskKey, tasks: row.Tasks, terminal: true},
			fields: row.Fields,
		}
	}
	return entries, true
}

// putEntries caches a terminal run's entries, all of them, so a later hit can
// be re-filtered on every task.
func putEntries(ctx context.Context, c *cache.Store, host string, runID int64, entries []taskEntry, submitTimeMs int64) {
	rows := make([]cachedRun, len(entries))
	for i, e := range entries {
		rows[i] = cachedRunFromRow(e.entry.row, e.entry.tasks, e.fields, submitTimeMs)
	}
	cache.Put(ctx, c, listCacheSpec(), listCacheKey(host, runID), cachedRuns{Rows: rows})
}

// updateCachedRow replaces the display row of the run's task while preserving
// cache metadata. A run or task that is not cached is left alone.
func updateCachedRow(ctx context.Context, c *cache.Store, host string, runID int64, taskKey string, row listRow) {
	key := listCacheKey(host, runID)
	entry, ok := cache.Get[cachedRuns](ctx, c, listCacheSpec(), key)
	if !ok {
		return
	}
	for i, cached := range entry.Rows {
		if cached.TaskKey == taskKey {
			entry.Rows[i] = cachedRunFromRow(row, cached.Tasks, cached.Fields, cached.SubmitTimeMs)
			cache.Put(ctx, c, listCacheSpec(), key, entry)
			return
		}
	}
}

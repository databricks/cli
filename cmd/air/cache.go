package aircmd

import (
	"context"
	"net/http"
	"time"

	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// This file declares every local cache that cmd/air uses: its component name, TTL
// and key type. Entries live in libs/cache, under DATABRICKS_CACHE_DIR. Each cache
// stores a value that stays correct for its TTL, so serving it is safe:
//
//   - air-list-runs-v4 (listCache*): finished rows for `air list`. A terminal run
//     does not change, so a row stays correct until AICM drops the run.
//   - air-user-name (userNameCache*): the SCIM userName for one credential. It does
//     not change within the TTL, and the key includes the Authorization header, so a
//     credential never receives another identity's name.

// The AiTrainingService index path caches hydrated terminal runs on disk:
// terminal runs are immutable, so once we've paid for runs/get + get-output +
// MLflow we persist the finished row and skip those round-trips next time. The
// TTL matches AICM's ~60-day retention, after which the run drops out of the
// index anyway.
const (
	listCacheComponent = "air-list-runs-v4"
	listCacheTTL       = 60 * 24 * time.Hour
)

// listCacheKey fingerprints a cached run. Host isolates workspaces (a Jobs run
// id is unique only within one), matching how libs/cache namespaces entries.
type listCacheKey struct {
	Host  string `json:"host"`
	RunID int64  `json:"run_id"`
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
	// A row cached by an older CLI keeps the MLflow label as the server sent it, so
	// it is escaped here as mlflowRunLabel escapes a fetched one.
	return listRow{
		RunID: c.RunID, TaskKey: nilIfEmpty(c.TaskKey), RunName: c.RunName, User: c.User, Status: c.Status,
		StartedAt: c.StartedAt, IsSweep: c.IsSweep, ExperimentName: c.ExperimentName,
		DurationSeconds: c.DurationSeconds, AcceleratorType: c.AcceleratorType, NumAccelerators: c.NumAccelerators, DashboardURL: c.DashboardURL, Experiment: c.Experiment,
		Duration: c.Duration, MLflowURL: c.MLflowURL, MLflowLabel: textutil.EscapeControlOneLine(c.MLflowLabel),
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

// newListCache builds the cache for the index path. It fails open, so a nil
// return (or any cache error) just means every run is hydrated from the API.
func newListCache(ctx context.Context) *cache.Cache {
	return cache.NewCache(ctx, listCacheComponent, listCacheTTL, nil)
}

// cachedEntries returns the cached entries of a run, one per AI runtime task.
// An entry whose row lacks task runs is treated as a miss.
func cachedEntries(ctx context.Context, c *cache.Cache, host string, runID int64) ([]taskEntry, bool) {
	cached, ok := cache.Get[cachedRuns](ctx, c, listCacheKey{Host: host, RunID: runID})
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
func putEntries(ctx context.Context, c *cache.Cache, host string, runID int64, entries []taskEntry, submitTimeMs int64) {
	rows := make([]cachedRun, len(entries))
	for i, e := range entries {
		rows[i] = cachedRunFromRow(e.entry.row, e.entry.tasks, e.fields, submitTimeMs)
	}
	cache.Put(ctx, c, listCacheKey{Host: host, RunID: runID}, cachedRuns{Rows: rows})
}

// updateCachedRow replaces the display row of the run's task while preserving
// cache metadata. A run or task that is not cached is left alone.
func updateCachedRow(ctx context.Context, c *cache.Cache, host string, runID int64, taskKey string, row listRow) {
	key := listCacheKey{Host: host, RunID: runID}
	entry, ok := cache.Get[cachedRuns](ctx, c, key)
	if !ok {
		return
	}
	for i, cached := range entry.Rows {
		if cached.TaskKey == taskKey {
			entry.Rows[i] = cachedRunFromRow(row, cached.Tasks, cached.Fields, cached.SubmitTimeMs)
			cache.Put(ctx, c, key, entry)
			return
		}
	}
}

// userNameCacheComponent names the cached SCIM userName. It is separate from the
// bundle's "user" component, which stores the full user; sharing that entry would
// hand a bundle a userName-only record.
const userNameCacheComponent = "air-user-name"

// userNameCacheTTL matches the bundle's user cache.
const userNameCacheTTL = 30 * time.Minute

// userNameCacheKey is keyed like bundle.UserFingerprint: the host and the
// Authorization header the credential produces, so an entry only serves the
// credential that stored it. libs/cache stores a hash of the key, never the header.
type userNameCacheKey struct {
	Host       string `json:"host"`
	AuthHeader string `json:"auth_header"`
}

// cachedCurrentUserEmail is currentUserEmail for launch paths. A hit skips the SCIM
// round trip that the launch path otherwise waits on before any upload or submit.
// Credentials the SDK cannot turn into a header bypass the cache.
func cachedCurrentUserEmail(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	req := &http.Request{Header: http.Header{}}
	if err := w.Config.Authenticate(req); err != nil || req.Header.Get("Authorization") == "" {
		return currentUserEmail(ctx, w)
	}
	key := userNameCacheKey{Host: w.Config.Host, AuthHeader: req.Header.Get("Authorization")}
	c := cache.NewCache(ctx, userNameCacheComponent, userNameCacheTTL, nil)
	return cache.GetOrCompute(ctx, c, key, func(ctx context.Context) (string, error) {
		return currentUserEmail(ctx, w)
	})
}

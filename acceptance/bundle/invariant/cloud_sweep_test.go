package invariant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCloudSweepersCoverEveryResourceType checks that every resource type the engine can create
// has a sweeper or a reason to skip it on cloud, so a new type can't run there unswept.
func TestCloudSweepersCoverEveryResourceType(t *testing.T) {
	for typ := range dresources.SupportedResources {
		if strings.Contains(typ, ".") {
			// Permissions and grants go with their resource.
			continue
		}
		_, swept := cloudSweepers[sweeperType(typ)]
		_, skipped := CloudSkipped[typ]
		assert.NotEqualf(t, swept, skipped, "%s needs a sweeper in cloudSweepers or a reason in CloudSkipped, not both", typ)
	}
	for typ := range CloudSkipped {
		assert.Contains(t, dresources.SupportedResources, typ)
	}
	assert.ElementsMatch(t, slices.Collect(maps.Keys(cloudSweepers)), SweepOrder)
	for typ, s := range cloudSweepers {
		assert.NotEqualf(t, (s.list == nil), (s.listSince == nil), "%s needs one of list and listSince", typ)
		assert.NotNilf(t, s.remove, "%s has no remove", typ)
	}
	for typ, parent := range sweptWith {
		assert.Contains(t, dresources.SupportedResources, typ)
		assert.Contains(t, cloudSweepers, parent)
		assert.NotContains(t, cloudSweepers, typ, "%s is swept with %s", typ, parent)
	}
}

func TestSweepDeletesChildrenFirstAndRetries(t *testing.T) {
	var deleted []string
	refused := map[string]int{"app-inv1x": 2}
	store := map[string][]SweptObject{
		"apps":    {{ID: "app-inv1x", Name: "app-inv1x"}, {ID: "app-other", Name: "app-other"}},
		"schemas": {{ID: "main.test-schema-inv1x", Name: "test-schema-inv1x"}},
		"volumes": {{ID: "main.default.test-volume-inv1x", Name: "test-volume-inv1x"}},
	}
	withSweepers(t, store, refused, &deleted)

	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"apps", "schemas", "volumes"}, Substr: "inv1x", DryRun: false, Wait: time.Minute, Poll: time.Millisecond, Logf: t.Logf})
	require.NoError(t, err)
	assert.Equal(t, []string{"app-inv1x", "app-inv1x", "app-inv1x", "main.default.test-volume-inv1x", "main.test-schema-inv1x"}, deleted)
	assert.Equal(t, map[string]int{"apps": 1, "schemas": 1, "volumes": 1, BundleFilesType: 0}, counts.Before)
	assert.Equal(t, map[string]int{"apps": 0, "schemas": 0, "volumes": 0, BundleFilesType: 0}, counts.After)
	assert.Empty(t, counts.Leftovers)
	assert.Len(t, store["apps"], 1, "an app without the marker stays")
}

func TestSweepReportsLeftoversAfterTheWait(t *testing.T) {
	var deleted []string
	store := map[string][]SweptObject{"apps": {{ID: "app-inv1x", Name: "app-inv1x"}}}
	withSweepers(t, store, map[string]int{"app-inv1x": 1 << 30}, &deleted)

	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"apps"}, Substr: "inv1x", DryRun: false, Wait: 10 * time.Millisecond, Poll: time.Millisecond, Logf: t.Logf})
	require.NoError(t, err)
	assert.Equal(t, map[string][]SweptObject{"apps": {{ID: "app-inv1x", Name: "app-inv1x"}}}, counts.Leftovers)
}

func TestSweepDryRunDeletesNothing(t *testing.T) {
	var deleted []string
	store := map[string][]SweptObject{"apps": {{ID: "app-inv1x", Name: "app-inv1x"}}}
	withSweepers(t, store, nil, &deleted)

	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"apps"}, Substr: "inv1x", DryRun: true, Wait: time.Minute, Poll: time.Millisecond, Logf: t.Logf})
	require.NoError(t, err)
	assert.Empty(t, deleted)
	assert.Len(t, counts.Leftovers["apps"], 1)
}

// withSweepers replaces the sweepers of the types in store, and of the bundle's files, with ones
// over store for the test. A remove of an id in refused fails that many times first.
func withSweepers(t *testing.T, store map[string][]SweptObject, refused map[string]int, deleted *[]string) {
	saved := cloudSweepers
	t.Cleanup(func() { cloudSweepers = saved })
	cloudSweepers = maps.Clone(saved)
	store[BundleFilesType] = nil
	for typ := range store {
		cloudSweepers[typ] = sweeper{
			list: func(_ context.Context, _ SweepAPI, substr string) ([]SweptObject, error) {
				var out []SweptObject
				for _, o := range store[typ] {
					if strings.Contains(o.Name, substr) {
						out = append(out, o)
					}
				}
				return out, nil
			},
			remove: func(_ context.Context, _ SweepAPI, o SweptObject) error {
				*deleted = append(*deleted, o.ID)
				if refused[o.ID] > 0 {
					refused[o.ID]--
					return assert.AnError
				}
				store[typ] = slices.DeleteFunc(store[typ], func(x SweptObject) bool { return x.ID == o.ID })
				return nil
			},
		}
	}
}

func TestSweepDeletesLaterTypesAfterTheDeadline(t *testing.T) {
	var deleted []string
	store := map[string][]SweptObject{
		"apps":    {{ID: "app-inv1x", Name: "app-inv1x"}},
		"schemas": {{ID: "main.test-schema-inv1x", Name: "test-schema-inv1x"}},
	}
	// The app is never deleted, and uses up the wait.
	withSweepers(t, store, map[string]int{"app-inv1x": 1 << 30}, &deleted)

	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"apps", "schemas"}, Substr: "inv1x", DryRun: false, Wait: 5 * time.Millisecond, Poll: time.Millisecond, Logf: t.Logf})
	require.NoError(t, err)
	assert.Contains(t, deleted, "main.test-schema-inv1x")
	assert.Equal(t, 0, counts.After["schemas"])
	assert.Len(t, counts.Leftovers["apps"], 1)
}

func TestSweepGoesOnAfterAListFails(t *testing.T) {
	var deleted []string
	store := map[string][]SweptObject{
		"models":  nil,
		"schemas": {{ID: "main.test-schema-inv1x", Name: "test-schema-inv1x"}},
	}
	withSweepers(t, store, nil, &deleted)
	cloudSweepers["models"] = sweeper{list: func(context.Context, SweepAPI, string) ([]SweptObject, error) { return nil, assert.AnError }}

	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"models", "schemas"}, Substr: "inv1x", DryRun: false, Wait: time.Minute, Poll: time.Millisecond, Logf: t.Logf})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, []string{"main.test-schema-inv1x"}, deleted)
	assert.Equal(t, 0, counts.After["schemas"])
}

func TestSweepRetriesAFailedList(t *testing.T) {
	var deleted []string
	store := map[string][]SweptObject{"registered_models": {{ID: "main.default.test-model-inv1x", Name: "test-model-inv1x"}}}
	withSweepers(t, store, nil, &deleted)
	list := cloudSweepers["registered_models"].list
	failures := 2
	cloudSweepers["registered_models"] = sweeper{
		list: func(ctx context.Context, api SweepAPI, substr string) ([]SweptObject, error) {
			if failures > 0 {
				failures--
				return nil, assert.AnError
			}
			return list(ctx, api, substr)
		},
		remove: cloudSweepers["registered_models"].remove,
	}

	var logged []string
	logf := func(format string, args ...any) { logged = append(logged, fmt.Sprintf(format, args...)) }
	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"registered_models"}, Substr: "inv1x", DryRun: false, Wait: time.Minute, Poll: time.Millisecond, Logf: logf})
	require.NoError(t, err)
	assert.Equal(t, []string{"main.default.test-model-inv1x"}, deleted)
	assert.Empty(t, counts.Leftovers)
	assert.Contains(t, logged, "sweep: list registered_models, attempt 2: "+assert.AnError.Error())
}

// failingList makes typ's list fail every time and counts the calls.
func failingList(t *testing.T, typ string) *int {
	var deleted []string
	withSweepers(t, map[string][]SweptObject{typ: nil}, nil, &deleted)
	calls := 0
	cloudSweepers[typ] = sweeper{list: func(context.Context, SweepAPI, string) ([]SweptObject, error) {
		calls++
		return nil, assert.AnError
	}}
	return &calls
}

func TestSweepGivesUpAfterListAttempts(t *testing.T) {
	calls := failingList(t, "registered_models")
	_, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"registered_models"}, Substr: "inv1x", Wait: time.Minute, Poll: time.Millisecond, Logf: t.Logf})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, 3, *calls)
}

func TestSweepStopsRetryingOnADoneContext(t *testing.T) {
	calls := failingList(t, "registered_models")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Sweep(ctx, nil, SweepOptions{Types: []string{"registered_models"}, Substr: "inv1x", Wait: time.Minute, Poll: time.Hour, Logf: t.Logf})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, 1, *calls)
}

func TestSweepStopsRetryingWhenCanceledDuringThePause(t *testing.T) {
	var deleted []string
	withSweepers(t, map[string][]SweptObject{"registered_models": nil}, nil, &deleted)
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	cloudSweepers["registered_models"] = sweeper{list: func(context.Context, SweepAPI, string) ([]SweptObject, error) {
		calls++
		// Canceled in the pause after this failure.
		time.AfterFunc(10*time.Millisecond, cancel)
		return nil, assert.AnError
	}}
	_, err := Sweep(ctx, nil, SweepOptions{Types: []string{"registered_models"}, Substr: "inv1x", Wait: time.Minute, Poll: time.Hour, Logf: t.Logf})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, 1, calls)
}

func TestCountLimitedRetriesAFailedList(t *testing.T) {
	calls := failingList(t, "apps")
	_, err := CountLimited(t.Context(), nil, "apps", t.Logf, time.Millisecond)
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, 3, *calls)
}

func TestSweepWaitsForADeleteThatFinishesLater(t *testing.T) {
	// The app is gone a moment after its delete, as a cloud app is.
	var deletedAt time.Time
	saved := cloudSweepers
	t.Cleanup(func() { cloudSweepers = saved })
	cloudSweepers = maps.Clone(saved)
	cloudSweepers[BundleFilesType] = sweeper{list: func(context.Context, SweepAPI, string) ([]SweptObject, error) { return nil, nil }}
	cloudSweepers["apps"] = sweeper{
		list: func(context.Context, SweepAPI, string) ([]SweptObject, error) {
			if !deletedAt.IsZero() && time.Since(deletedAt) > 5*time.Millisecond {
				return nil, nil
			}
			return []SweptObject{{ID: "app-inv1x", Name: "app-inv1x"}}, nil
		},
		remove: func(context.Context, SweepAPI, SweptObject) error {
			deletedAt = time.Now()
			return nil
		},
	}

	// No wait at all: the one round of deletes still waits before it lists again.
	counts, err := Sweep(t.Context(), nil, SweepOptions{Types: []string{"apps"}, Substr: "inv1x", DryRun: false, Wait: 0, Poll: 20 * time.Millisecond, Logf: t.Logf})
	require.NoError(t, err)
	assert.Empty(t, counts.Leftovers)
}

func TestCountLimitedSkipsHostedModels(t *testing.T) {
	var deleted []string
	store := map[string][]SweptObject{"model_serving_endpoints": {
		{ID: "databricks-gpt-oss-20b", Name: "databricks-gpt-oss-20b"},
		{ID: "test-endpoint-inv1x", Name: "test-endpoint-inv1x"},
	}}
	withSweepers(t, store, nil, &deleted)

	n, err := CountLimited(t.Context(), nil, "model_serving_endpoints", t.Logf, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

// hookVariant is the variant sweepNamed needs: its cleanup hook calls onCleanup. The embedded
// Variant is nil, so any other call panics.
type hookVariant struct {
	Variant
	t         *testing.T
	onCleanup func()
}

func (v *hookVariant) T() *testing.T                            { return v.t }
func (v *hookVariant) WithoutDeadline() Variant                 { return v }
func (v *hookVariant) Cleanup(deployed bool)                    { v.onCleanup() }
func (v *hookVariant) RunCLI(...string) (string, string, error) { return "", "", nil }

func TestSweepNamedSweepsBeforeTheCleanupHook(t *testing.T) {
	// A canary batch exports the dry run, which would make the sweep only list.
	t.Setenv(CloudDryRunEnv, "false")
	var deleted []string
	store := map[string][]SweptObject{
		"materialization_sets": {{ID: "set1", Name: "main.feat_inv1x.f"}},
		"features":             {{ID: "main.feat_inv1x.f", Name: "main.feat_inv1x.f"}},
		"schemas":              {{ID: "main.feat_inv1x", Name: "feat_inv1x"}},
	}
	withSweepers(t, store, nil, &deleted)
	saved := subtestSweepPoll
	t.Cleanup(func() { subtestSweepPoll = saved })
	subtestSweepPoll = time.Millisecond
	hookRan := false
	v := &hookVariant{t: t, onCleanup: func() {
		// The config's cleanup hook drops the schema, after which no list finds the feature or its set.
		hookRan = true
		deleted = append(deleted, "cleanup hook")
		store["schemas"], store["features"], store["materialization_sets"] = nil, nil, nil
	}}
	plan := interruptedPlan{Plan: map[string]planEntry{
		"resources.features.foo":             {},
		"resources.materialization_sets.bar": {},
	}}
	sweepNamed(v, plan, "inv1x", time.Now())
	require.True(t, hookRan)
	assert.Equal(t, []string{"set1", "main.feat_inv1x.f", "cleanup hook"}, deleted)
}

// runsAPI answers the runs list in two pages and records each list's query.
type runsAPI struct{ queries []url.Values }

func (a *runsAPI) Do(_ context.Context, method, path string, query url.Values, _, out any) error {
	if method != "GET" || path != "/api/2.2/jobs/runs/list" {
		return fmt.Errorf("unexpected %s %s", method, path)
	}
	a.queries = append(a.queries, maps.Clone(query))
	page := `{"runs": [{"run_id": 1, "run_name": "test-job-inv1798747200xa"}, {"run_id": 2, "run_name": "other"}], "next_page_token": "p2"}`
	if query.Get("page_token") == "p2" {
		page = `{"runs": [{"run_id": 3, "run_name": "test-job-inv1798747200xb"}]}`
	}
	return json.Unmarshal([]byte(page), out)
}

func TestListJobRunsListsSinceTheSweptBatchOrSubtestStarted(t *testing.T) {
	api := &runsAPI{}
	started := time.Unix(1798747200, 0)
	found, err := listJobRuns(t.Context(), api, "inv1798747200x", started)
	require.NoError(t, err)
	assert.Equal(t, []SweptObject{{ID: "1", Name: "test-job-inv1798747200xa"}, {ID: "3", Name: "test-job-inv1798747200xb"}}, found)
	require.Len(t, api.queries, 2)
	assert.Equal(t, strconv.FormatInt(started.Add(-sweepClockMargin).UnixMilli(), 10), api.queries[0].Get("start_time_from"))

	// A sweep of old batches, the janitor's, lists the runs Jobs keeps.
	api = &runsAPI{}
	_, err = listJobRuns(t.Context(), api, "inv", time.Time{})
	require.NoError(t, err)
	from, err := strconv.ParseInt(api.queries[0].Get("start_time_from"), 10, 64)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().Add(-jobRunsKeptFor), time.UnixMilli(from), time.Minute)
}

func TestCloudUnsweepable(t *testing.T) {
	plan := func(keys ...string) interruptedPlan {
		p := interruptedPlan{Plan: map[string]planEntry{}}
		for _, k := range keys {
			p.Plan[k] = planEntry{}
		}
		return p
	}
	// job_runs lists with listSince, not list.
	assert.Empty(t, cloudUnsweepable(plan("resources.jobs.foo", "resources.job_runs.foo_run")))
	assert.Empty(t, cloudUnsweepable(plan("resources.schemas.s", "resources.feature_specs.f")))
	assert.Equal(t, "resources.genie_spaces.g: "+CloudSkipped["genie_spaces"], cloudUnsweepable(plan("resources.jobs.foo", "resources.genie_spaces.g")))
}

// activeRunAPI refuses to delete run 7 while it is active, until a cancel ends it.
type activeRunAPI struct {
	active bool
	calls  []string
}

func (a *activeRunAPI) Do(_ context.Context, method, path string, _ url.Values, body, _ any) error {
	a.calls = append(a.calls, method+" "+path)
	if body.(map[string]any)["run_id"] != int64(7) {
		return fmt.Errorf("unexpected body %v", body)
	}
	switch path {
	case "/api/2.2/jobs/runs/cancel":
		a.active = false
		return nil
	case "/api/2.2/jobs/runs/delete":
		if a.active {
			return errors.New("run 7 is still active")
		}
		return nil
	}
	return fmt.Errorf("unexpected %s %s", method, path)
}

func TestRemoveJobRunCancelsAnActiveRunBeforeItsDelete(t *testing.T) {
	api := &activeRunAPI{active: true}
	require.NoError(t, removeJobRun(t.Context(), api, SweptObject{ID: "7", Name: "test-job-inv1x"}))
	assert.Equal(t, []string{"POST /api/2.2/jobs/runs/cancel", "POST /api/2.2/jobs/runs/delete"}, api.calls)
	assert.False(t, api.active)
}

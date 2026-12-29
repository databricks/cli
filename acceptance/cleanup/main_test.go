package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil/hostenv"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain clears the SDK environment of the machine running the tests, so a
// DATABRICKS_* variable there doesn't add an auth method to the fake clients.
func TestMain(m *testing.M) {
	hostenv.UnsetSDKEnv()
	m.Run()
}

// fakeApp is how fakeApps answers for one app.
type fakeApp struct {
	// refusals is how many deletes are refused with the API's 400 for a non-terminal app.
	refusals int
	// state is the compute state a get reports; STARTING if empty, and no
	// compute status for NONE.
	state string
	// deleteStatus, if set, answers every delete with this status.
	deleteStatus int
	// failOnce answers the first delete with a 500.
	failOnce bool
	// goneAfterRefusal makes a get after a refused delete find no app.
	goneAfterRefusal bool
}

// fakeApps serves the Apps list, get and delete endpoints and counts the
// requests per app.
type fakeApps struct {
	mu          sync.Mutex
	apps        map[string]*fakeApp
	failListing int
	deletes     map[string]int
	gets        map[string]int
}

// deleteCounts returns the deletes per app so far. Handlers of requests the
// client gave up on can still be running, so read under the lock.
func (f *fakeApps) deleteCounts() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.deletes)
}

// getCounts returns the gets per app so far.
func (f *fakeApps) getCounts() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.gets)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error_code": code, "message": message})
}

func (f *fakeApps) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.Method == http.MethodGet && r.URL.Path == "/api/2.0/apps" {
		if f.failListing > 0 {
			f.failListing--
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "listing failed")
			return
		}
		var list []map[string]string
		for name := range f.apps {
			list = append(list, map[string]string{"name": name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"apps": list})
		return
	}

	name, ok := strings.CutPrefix(r.URL.Path, "/api/2.0/apps/")
	app := f.apps[name]
	if !ok || app == nil {
		writeError(w, http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "App "+name+" does not exist.")
		return
	}

	switch r.Method {
	case http.MethodGet:
		f.gets[name]++
		if app.goneAfterRefusal {
			writeError(w, http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST", "App "+name+" does not exist.")
			return
		}
		state := app.state
		if state == "" {
			state = "STARTING"
		}
		if state == "NONE" {
			_ = json.NewEncoder(w).Encode(map[string]any{"name": name})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": name, "compute_status": map[string]string{"state": state}})
	case http.MethodDelete:
		f.deletes[name]++
		switch {
		case app.deleteStatus != 0:
			writeError(w, app.deleteStatus, "PERMISSION_DENIED", "no access to "+name)
		case app.failOnce:
			app.failOnce = false
			writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "delete failed")
		case app.refusals > 0:
			app.refusals--
			writeError(w, http.StatusBadRequest, "BAD_REQUEST", "Cannot delete app "+name+" as it is not terminal with state STARTING, and was updated less than 20 minutes ago. Please wait before trying again.")
		default:
			_ = json.NewEncoder(w).Encode(map[string]string{"name": name})
		}
	default:
		http.NotFound(w, r)
	}
}

func newFakeApps(t *testing.T, apps map[string]*fakeApp) (*fakeApps, *databricks.WorkspaceClient) {
	f, _, w := newFakeServer(t, apps, nil)
	return f, w
}

// newFakeServer serves the Apps API from fakeApps and the rest from fakeWorkspace.
func newFakeServer(t *testing.T, apps map[string]*fakeApp, listStatus map[string][]int) (*fakeApps, *fakeWorkspace, *databricks.WorkspaceClient) {
	f := &fakeApps{apps: apps, deletes: map[string]int{}, gets: map[string]int{}}
	ws := &fakeWorkspace{listStatus: listStatus, lists: map[string]int{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.0/apps" || strings.HasPrefix(r.URL.Path, "/api/2.0/apps/") {
			f.ServeHTTP(w, r)
			return
		}
		ws.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DATABRICKS_HOST", server.URL)
	t.Setenv("DATABRICKS_TOKEN", "test-token")
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "databrickscfg"))
	// Lift the SDK's client-side rate limit, which would throttle the tests' fast retries.
	t.Setenv("DATABRICKS_RATE_LIMIT", "100000")
	w, err := databricks.NewWorkspaceClient()
	require.NoError(t, err)
	return f, ws, w
}

// fastRetries makes libs/retry pause 1ms between attempts.
func fastRetries(t *testing.T) context.Context {
	return env.Set(t.Context(), retry.IntervalMsVariable, "1")
}

func TestCleanAppsDeletesOnlyThisRunsApps(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc":  {},
		"bar-ci123xabc":  {refusals: 2},
		"app-ci1234xabc": {},
		"app-ci999xabc":  {},
		"my-app":         {},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)

	assert.Equal(t, map[string]int{
		"app-ci123xabc": 1,
		"bar-ci123xabc": 3,
	}, f.deleteCounts())
}

func TestCleanAppsRetriesTransientErrors(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {failOnce: true},
	})
	f.failListing = 1

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 2, f.deleteCounts()["app-ci123xabc"])
}

func TestCleanAppsCountsGoneAppsAsDeleted(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {refusals: 1000, goneAfterRefusal: true},
		"bar-ci123xabc": {refusals: 1000, state: "DELETING"},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{
		"app-ci123xabc": 1,
		"bar-ci123xabc": 1,
	}, f.deleteCounts())
}

func TestCleanAppsCountsAppGoneOnDeleteAsDeleted(t *testing.T) {
	// Listed, then gone before the delete: the fake answers 404 for an unknown app.
	f, w := newFakeApps(t, map[string]*fakeApp{"app-ci123xabc": {}})
	f.apps["app-ci123xgone"] = nil

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 1, f.deleteCounts()["app-ci123xabc"])
}

func TestCleanAppsDoesNotRepeatOtherErrors(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {deleteStatus: http.StatusForbidden},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	assert.ErrorContains(t, err, "failed to delete 1 app(s): app-ci123xabc")
	assert.Equal(t, map[string]int{"app-ci123xabc": 1}, f.deleteCounts())
	// Only a refused delete reads the app.
	assert.Empty(t, f.getCounts())
}

func TestCleanAppsWaitsWhileComputeSettles(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {refusals: 2, state: "UPDATING"},
		"bar-ci123xabc": {refusals: 2, state: "STOPPING"},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{
		"app-ci123xabc": 3,
		"bar-ci123xabc": 3,
	}, f.deleteCounts())
}

func TestCleanAppsDeletesOtherAppsWhileStartingOnesWait(t *testing.T) {
	// More starting apps than request slots: the deletable apps must not queue
	// behind them until the sweep times out.
	apps := map[string]*fakeApp{}
	for i := range 100 {
		apps[fmt.Sprintf("app-ci123x%03d", i)] = &fakeApp{refusals: 1000}
	}
	for i := range 5 {
		apps[fmt.Sprintf("bar-ci123x%02d", i)] = &fakeApp{}
	}
	f, w := newFakeApps(t, apps)

	// The starting apps wait longer than the sweep lasts, so a slot held while
	// waiting is never released in time.
	err := cleanApps(fastRetries(t), w, "ci123x", 500*time.Millisecond, time.Minute)
	assert.ErrorContains(t, err, "failed to delete 100 app(s)")
	for i := range 5 {
		assert.NotContains(t, err.Error(), fmt.Sprintf("bar-ci123x%02d", i))
		assert.Equal(t, 1, f.deleteCounts()[fmt.Sprintf("bar-ci123x%02d", i)])
	}
}

func TestCleanAppsGivesUpWhenTheSweepTimesOut(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {refusals: 1000},
		"bar-ci123xabc": {refusals: 1000},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", 50*time.Millisecond, 10*time.Millisecond)
	assert.ErrorContains(t, err, "failed to delete 2 app(s): app-ci123xabc, bar-ci123xabc")
	assert.Positive(t, f.deleteCounts()["app-ci123xabc"])
	assert.Positive(t, f.deleteCounts()["bar-ci123xabc"])
}

// fakeWorkspace serves the current user and workspace listings for
// cleanBundles. listStatus gives each directory a sequence of statuses for its
// successive listings, the last one repeating; 200 lists no children. A
// directory it doesn't name is missing.
type fakeWorkspace struct {
	mu         sync.Mutex
	listStatus map[string][]int
	lists      map[string]int
}

func (f *fakeWorkspace) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/api/2.0/preview/scim/v2/Me":
		_ = json.NewEncoder(w).Encode(map[string]string{"userName": "me@example.test"})
	case "/api/2.0/workspace/list":
		dir := r.URL.Query().Get("path")
		statuses := f.listStatus[dir]
		n := f.lists[dir]
		f.lists[dir]++
		status := http.StatusNotFound
		if n < len(statuses) {
			status = statuses[n]
		} else if len(statuses) > 0 {
			status = statuses[len(statuses)-1]
		}
		if status == http.StatusOK {
			_ = json.NewEncoder(w).Encode(map[string]any{"objects": []any{}})
			return
		}
		writeError(w, status, "ERROR", "listing "+dir)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeWorkspace) listCounts() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.lists)
}

const userBundleRoot = "/Workspace/Users/me@example.test/.bundle"

func TestCleanBundlesRetriesTransientListingErrors(t *testing.T) {
	_, ws, w := newFakeServer(t, nil, map[string][]int{
		userBundleRoot: {http.StatusInternalServerError, http.StatusOK},
	})

	err := cleanBundles(fastRetries(t), w, "unused", "ci123x")
	require.NoError(t, err)
	assert.Equal(t, 2, ws.listCounts()[userBundleRoot])
}

func TestCleanBundlesFailsWhenADirectoryCannotBeListed(t *testing.T) {
	_, _, w := newFakeServer(t, nil, map[string][]int{
		userBundleRoot: {http.StatusForbidden},
	})

	err := cleanBundles(fastRetries(t), w, "unused", "ci123x")
	assert.ErrorContains(t, err, "cannot list "+userBundleRoot)
}

func TestCleanAppsDeletesAgainWhenComputeSettled(t *testing.T) {
	// The delete is refused while the compute is transitional, but it has left
	// that state by the time the app is read, so the next delete goes through
	// without a wait.
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {refusals: 1, state: "ACTIVE"},
		"bar-ci123xabc": {refusals: 1000, state: "STOPPED"},
		"baz-ci123xabc": {refusals: 1, state: "ERROR"},
		"qux-ci123xabc": {refusals: 1, state: "NONE"},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Hour)
	assert.ErrorContains(t, err, "failed to delete 1 app(s): bar-ci123xabc")
	assert.Equal(t, map[string]int{
		"app-ci123xabc": 2,
		"bar-ci123xabc": 2,
		"baz-ci123xabc": 2,
		"qux-ci123xabc": 2,
	}, f.deleteCounts())
}

func runContext(t *testing.T) context.Context {
	return env.Set(fastRetries(t), "GITHUB_RUN_ID", "123")
}

func TestRunCleansAppsAfterFailedBundleCleanup(t *testing.T) {
	f, _, _ := newFakeServer(t, map[string]*fakeApp{"app-ci123xabc": {}}, map[string][]int{
		userBundleRoot: {http.StatusForbidden},
	})

	err := run(runContext(t), "unused")
	assert.ErrorContains(t, err, "failed to clean bundles: cannot list "+userBundleRoot)
	assert.NotContains(t, err.Error(), "failed to clean apps")
	assert.Equal(t, map[string]int{"app-ci123xabc": 1}, f.deleteCounts())
}

func TestRunReportsBothCleanupFailures(t *testing.T) {
	f, _, _ := newFakeServer(t, map[string]*fakeApp{"app-ci123xabc": {deleteStatus: http.StatusForbidden}}, map[string][]int{
		userBundleRoot: {http.StatusForbidden},
	})

	err := run(runContext(t), "unused")
	assert.ErrorContains(t, err, "failed to clean bundles")
	assert.ErrorContains(t, err, "failed to clean apps: failed to delete 1 app(s): app-ci123xabc")
	assert.Equal(t, map[string]int{"app-ci123xabc": 1}, f.deleteCounts())
}

func TestRunCleansAppsWithoutCLIPath(t *testing.T) {
	f, ws, _ := newFakeServer(t, map[string]*fakeApp{"app-ci123xabc": {}}, nil)

	err := run(runContext(t), "")
	assert.ErrorContains(t, err, "-cli: path to databricks CLI binary is required")
	assert.Equal(t, map[string]int{"app-ci123xabc": 1}, f.deleteCounts())
	assert.Empty(t, ws.listCounts())
}

func TestRunSucceedsWhenNothingIsLeft(t *testing.T) {
	newFakeServer(t, map[string]*fakeApp{"app-ci999xabc": {}}, nil)

	require.NoError(t, run(runContext(t), "unused"))
}

func TestRunRejectsInvalidRunID(t *testing.T) {
	f, _, _ := newFakeServer(t, map[string]*fakeApp{"app-cixabc": {}}, nil)

	err := run(env.Set(t.Context(), "GITHUB_RUN_ID", ""), "unused")
	assert.ErrorContains(t, err, `GITHUB_RUN_ID "" is not a valid run id`)
	assert.Empty(t, f.deleteCounts())
}

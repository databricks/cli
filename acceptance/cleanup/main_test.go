package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeApp is how fakeApps answers for one app.
type fakeApp struct {
	// refusals is how many deletes are refused with the API's 400 for a non-terminal app.
	refusals int
	// state is the compute state a get reports; STARTING if empty.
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
	f := &fakeApps{apps: apps, deletes: map[string]int{}, gets: map[string]int{}}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	// Lift the SDK's client-side rate limit, which would throttle the tests' fast retries.
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token", RateLimitPerSecond: 100000})
	require.NoError(t, err)
	return f, w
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
	}, f.deletes)
}

func TestCleanAppsRetriesTransientErrors(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {failOnce: true},
	})
	f.failListing = 1

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 2, f.deletes["app-ci123xabc"])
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
	}, f.deletes)
}

func TestCleanAppsCountsAppGoneOnDeleteAsDeleted(t *testing.T) {
	// Listed, then gone before the delete: the fake answers 404 for an unknown app.
	f, w := newFakeApps(t, map[string]*fakeApp{"app-ci123xabc": {}})
	f.apps["app-ci123xgone"] = nil

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 1, f.deletes["app-ci123xabc"])
}

func TestCleanAppsDoesNotRepeatOtherErrors(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {deleteStatus: http.StatusForbidden},
		"bar-ci123xabc": {refusals: 1000, state: "ERROR"},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", time.Minute, time.Millisecond)
	assert.ErrorContains(t, err, "failed to delete 2 app(s): app-ci123xabc, bar-ci123xabc")
	assert.Equal(t, map[string]int{
		"app-ci123xabc": 1,
		"bar-ci123xabc": 1,
	}, f.deletes)
	// Only the refused delete reads the app.
	assert.Equal(t, map[string]int{"bar-ci123xabc": 1}, f.gets)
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
	}, f.deletes)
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
		assert.Equal(t, 1, f.deletes[fmt.Sprintf("bar-ci123x%02d", i)])
	}
}

func TestCleanAppsGivesUpWhenTheSweepTimesOut(t *testing.T) {
	f, w := newFakeApps(t, map[string]*fakeApp{
		"app-ci123xabc": {refusals: 1000},
		"bar-ci123xabc": {refusals: 1000},
	})

	err := cleanApps(fastRetries(t), w, "ci123x", 50*time.Millisecond, 10*time.Millisecond)
	assert.ErrorContains(t, err, "failed to delete 2 app(s): app-ci123xabc, bar-ci123xabc")
	assert.Positive(t, f.deletes["app-ci123xabc"])
	assert.Positive(t, f.deletes["bar-ci123xabc"])
}

// newFakeWorkspace serves the current user and workspace listings for
// cleanBundles. listStatus gives each directory a sequence of statuses for its
// successive listings, the last one repeating; 200 lists no children. A
// directory it doesn't name is missing.
func newFakeWorkspace(t *testing.T, listStatus map[string][]int) (*databricks.WorkspaceClient, map[string]int) {
	var mu sync.Mutex
	lists := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/2.0/preview/scim/v2/Me":
			_ = json.NewEncoder(w).Encode(map[string]string{"userName": "me@example.test"})
		case "/api/2.0/workspace/list":
			dir := r.URL.Query().Get("path")
			statuses := listStatus[dir]
			n := lists[dir]
			lists[dir]++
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
	}))
	t.Cleanup(server.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)
	return w, lists
}

const userBundleRoot = "/Workspace/Users/me@example.test/.bundle"

func TestCleanBundlesRetriesTransientListingErrors(t *testing.T) {
	w, lists := newFakeWorkspace(t, map[string][]int{
		userBundleRoot: {http.StatusInternalServerError, http.StatusOK},
	})

	err := cleanBundles(fastRetries(t), w, "unused", "ci123x")
	require.NoError(t, err)
	assert.Equal(t, 2, lists[userBundleRoot])
}

func TestCleanBundlesFailsWhenADirectoryCannotBeListed(t *testing.T) {
	w, _ := newFakeWorkspace(t, map[string][]int{
		userBundleRoot: {http.StatusForbidden},
	})

	err := cleanBundles(fastRetries(t), w, "unused", "ci123x")
	assert.ErrorContains(t, err, "cannot list "+userBundleRoot)
}

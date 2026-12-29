package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeApps serves the Apps list, get and delete endpoints. A delete of a name in
// refusals is answered with the API's 400 for a non-terminal app that many
// times before it succeeds. A get reports the app STARTING, or DELETING for a
// name in deleting.
type fakeApps struct {
	mu       sync.Mutex
	names    []string
	refusals map[string]int
	deleting map[string]bool
	deletes  map[string]int
}

func (f *fakeApps) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.Method == http.MethodGet && r.URL.Path == "/api/2.0/apps" {
		var list []map[string]string
		for _, name := range f.names {
			list = append(list, map[string]string{"name": name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"apps": list})
		return
	}

	name, ok := strings.CutPrefix(r.URL.Path, "/api/2.0/apps/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		state := "STARTING"
		if f.deleting[name] {
			state = "DELETING"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": name, "compute_status": map[string]string{"state": state}})
		return
	}
	f.deletes[name]++
	if f.refusals[name] > 0 {
		f.refusals[name]--
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error_code": "BAD_REQUEST",
			"message":    "Cannot delete app " + name + " as it is not terminal with state STARTING, and was updated less than 20 minutes ago. Please wait before trying again.",
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"name": name})
}

func newFakeAppsClient(t *testing.T, f *fakeApps) *databricks.WorkspaceClient {
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)
	return w
}

func TestCleanAppsDeletesOnlyThisRunsApps(t *testing.T) {
	f := &fakeApps{
		names: []string{
			"app-ci123xabc",
			"bar-ci123xabc",
			"app-ci1234xabc",
			"app-ci999xabc",
			"my-app",
		},
		refusals: map[string]int{"bar-ci123xabc": 2},
		deletes:  map[string]int{},
	}
	w := newFakeAppsClient(t, f)

	err := cleanApps(t.Context(), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)

	assert.Equal(t, map[string]int{
		"app-ci123xabc": 1,
		"bar-ci123xabc": 3,
	}, f.deletes)
}

func TestCleanAppsGivesUpAfterTimeout(t *testing.T) {
	f := &fakeApps{
		names:    []string{"app-ci123xabc"},
		refusals: map[string]int{"app-ci123xabc": 1000},
		deletes:  map[string]int{},
	}
	w := newFakeAppsClient(t, f)

	err := cleanApps(t.Context(), w, "ci123x", 50*time.Millisecond, 10*time.Millisecond)
	assert.ErrorContains(t, err, "failed to delete 1 app(s): app-ci123xabc")
	assert.Positive(t, f.deletes["app-ci123xabc"])
}

func TestCleanAppsStopsAtAnAppBeingDeleted(t *testing.T) {
	f := &fakeApps{
		names:    []string{"app-ci123xabc"},
		refusals: map[string]int{"app-ci123xabc": 1000},
		deleting: map[string]bool{"app-ci123xabc": true},
		deletes:  map[string]int{},
	}
	w := newFakeAppsClient(t, f)

	err := cleanApps(t.Context(), w, "ci123x", time.Minute, time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, 1, f.deletes["app-ci123xabc"])
}

func TestCleanAppsDoesNotRepeatOtherErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"apps": []map[string]string{{"name": "app-ci123xabc"}}})
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"error_code": "PERMISSION_DENIED", "message": "no access"})
	}))
	t.Cleanup(server.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)

	start := time.Now()
	err = cleanApps(t.Context(), w, "ci123x", time.Minute, time.Second)
	assert.ErrorContains(t, err, "failed to delete 1 app(s): app-ci123xabc")
	assert.Less(t, time.Since(start), time.Second)
}

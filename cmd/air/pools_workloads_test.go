package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIIDUnmarshal(t *testing.T) {
	var s struct {
		JobRunID   apiID `json:"job_run_id"`
		NotebookID apiID `json:"notebook_id"`
		Missing    apiID `json:"missing"`
	}
	// An int64 id may arrive as a number or as a string; both give the same id.
	require.NoError(t, json.Unmarshal([]byte(`{"job_run_id": 8841, "notebook_id": "nb-41c", "missing": null}`), &s))
	assert.Equal(t, apiID("8841"), s.JobRunID)
	assert.Equal(t, apiID("nb-41c"), s.NotebookID)
	assert.Empty(t, s.Missing)
}

func TestPoolsClientReadsAcceleratorPools(t *testing.T) {
	// The accelerator-pools calls answer with accelerator_pools and the name
	// "accelerator-pools/{id}". The first list page is empty and still carries a
	// token: paging goes on until the token is empty.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case poolsAPIPath:
			if r.URL.Query().Get("page_token") == "" {
				_, _ = w.Write([]byte(`{"accelerator_pools":[],"next_page_token":"tok2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"accelerator_pools":[{"name":"accelerator-pools/pool-a","spec":{"accelerator_type":"GPU_8xH100","accelerator_count":64}}]}`))
		case poolsAPIPath + "/pool-a":
			_, _ = w.Write([]byte(`{"name":"accelerator-pools/pool-a","spec":{"accelerator_type":"GPU_8xH100","accelerator_count":64},"status":{"usage":{"used_accelerator_count":40,"idle_accelerator_count":24}}}`))
		case legacyPoolsAPIPath, legacyPoolsAPIPath + "/pool-a":
			t.Errorf("unexpected request to %s", r.URL.Path)
		default:
			// The SDK's config discovery request.
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	api, err := newPoolsClient(newTestWorkspaceClient(t, srv.URL))
	require.NoError(t, err)

	pools, err := api.list(t.Context())
	require.NoError(t, err)
	require.Len(t, pools, 1)
	assert.Equal(t, poolRow{ID: "pool-a", AcceleratorType: "GPU_8xH100", ReservedAccelerators: 64}, poolRowFrom(pools[0]))

	pool, err := api.get(t.Context(), "pool-a")
	require.NoError(t, err)
	detail := poolDetailFrom(*pool)
	assert.Equal(t, "pool-a", detail.ID)
	require.NotNil(t, detail.UsedAccelerators)
	assert.Equal(t, int64(40), *detail.UsedAccelerators)
}

func TestGetPoolWorkloadsFailureIsNotViewOff(t *testing.T) {
	// A failure of the workloads call other than FEATURE_DISABLED or
	// ENDPOINT_NOT_FOUND is reported, and no further call follows it.
	tests := []struct {
		name      string
		args      []string
		wantCalls []string
	}{
		{
			name:      "with a pool id",
			args:      []string{"pool-a"},
			wantCalls: []string{poolsAPIPath + "/pool-a/workloads"},
		},
		{
			name:      "with no pool id",
			wantCalls: []string{poolsAPIPath, poolsAPIPath + "/pool-a/workloads"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Skip the SDK's config discovery request.
				if !strings.HasPrefix(r.URL.Path, "/api/") {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				calls = append(calls, r.URL.Path)
				if r.URL.Path == poolsAPIPath {
					_, _ = w.Write([]byte(`{"accelerator_pools":[{"name":"accelerator-pools/pool-a"}]}`))
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error_code":"INTERNAL_ERROR","message":"boom"}`))
			}))
			t.Cleanup(srv.Close)

			var buf bytes.Buffer
			ctx := cmdctx.SetWorkspaceClient(t.Context(), newTestWorkspaceClient(t, srv.URL))
			ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &buf, &buf, cmdio.TestOptions{}))
			cmd := withOutput(newGetPoolCommand(), flags.OutputJSON)
			cmd.SetContext(ctx)

			err := cmd.RunE(cmd, tc.args)
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)

			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INTERNAL_ERROR", got.Error.Code)
			assert.Contains(t, got.Error.Message, "boom")
			assert.Equal(t, tc.wantCalls, calls)
		})
	}
}

func TestGetPoolWorkloadsNoPools(t *testing.T) {
	// With no pool the caller may use, the error is the same as before the view.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"accelerator_pools":[]}`))
	}))
	t.Cleanup(srv.Close)

	ctx := cmdctx.SetWorkspaceClient(cmdio.MockDiscard(t.Context()), newTestWorkspaceClient(t, srv.URL))
	cmd := withOutput(newGetPoolCommand(), flags.OutputText)
	cmd.SetContext(ctx)
	cmd.SetOut(&bytes.Buffer{})

	err := cmd.RunE(cmd, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no GPU Pools found")
}

func TestPoolWorkloadsFrom(t *testing.T) {
	// The server sends the queue first. The CLI moves it below the other rows in
	// received order, which is the queue order.
	var ws []aiTrainingWorkflow
	require.NoError(t, json.Unmarshal([]byte(`[
		{"job_run_id":"1","status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}},
		{"job_run_id":"2","status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}},
		{"job_run_id":"3","status":{"state":"TRAINING_WORKFLOW_STATE_PENDING_SENT"}},
		{"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}},
		{"notebook_id":"4","status":{"state":"TRAINING_WORKFLOW_STATE_SOMETHING_NEW"}},
		{"status":{"state":"TRAINING_WORKFLOW_STATE_UNSPECIFIED"}}
	]`), &ws))
	data := poolWorkloadsFrom(poolDetailData{ID: "pool-a"}, poolWorkloads{Workloads: ws})

	var got []string
	for _, w := range data.Workloads {
		run, _ := workloadRun(w)
		got = append(got, run+":"+w.State)
	}
	assert.Equal(t, []string{
		"3:STARTING", "4:SOMETHING_NEW", "-:UNKNOWN",
		"1:PENDING", "2:PENDING", "-:PENDING",
	}, got)
	assert.Equal(t, int64(6), *data.TotalWorkloads)
	assert.Equal(t, int64(3), *data.QueuedWorkloads)

	// Where paging stopped early the counts are unknown.
	data = poolWorkloadsFrom(poolDetailData{}, poolWorkloads{Workloads: ws, MoreNotShown: true})
	assert.True(t, data.MoreNotShown)
	assert.Nil(t, data.TotalWorkloads)
	assert.Nil(t, data.QueuedWorkloads)
}

func TestWorkloadKey(t *testing.T) {
	// A row is the same only when all five parts match; a row without any of
	// them has no identity.
	var ws []aiTrainingWorkflow
	require.NoError(t, json.Unmarshal([]byte(`[
		{"job_run_id":"1","task_run_id":"11","metadata":{"creator_name":"a@x"},"submit_time":"2026-12-17T09:00:00Z"},
		{"job_run_id":"1","task_run_id":"11","metadata":{"creator_name":"a@x"},"submit_time":"2026-12-17T09:05:00Z"},
		{"job_run_id":"1","task_run_id":"11","metadata":{"creator_name":"a@x"},"submit_time":"2026-12-17T09:00:00Z"},
		{"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}}
	]`), &ws))
	k0, ok0 := keyOf(ws[0])
	k1, _ := keyOf(ws[1])
	k2, _ := keyOf(ws[2])
	_, ok3 := keyOf(ws[3])
	assert.True(t, ok0)
	assert.NotEqual(t, k0, k1)
	assert.Equal(t, k0, k2)
	assert.False(t, ok3)
}

func TestDisplayWorkflowState(t *testing.T) {
	for state, want := range map[string]string{
		"TRAINING_WORKFLOW_STATE_PENDING":               "PENDING",
		"TRAINING_WORKFLOW_STATE_PENDING_SENT":          "STARTING",
		"TRAINING_WORKFLOW_STATE_RUNNING":               "RUNNING",
		"TRAINING_WORKFLOW_STATE_TERMINATION_REQUESTED": "TERMINATING",
		"TRAINING_WORKFLOW_STATE_TERMINATION_SENT":      "TERMINATING",
		"TRAINING_WORKFLOW_STATE_UNSPECIFIED":           "UNKNOWN",
		"":                                              "UNKNOWN",
		"SOMETHING_ELSE":                                "SOMETHING_ELSE",
	} {
		assert.Equal(t, want, displayWorkflowState(state), state)
	}
}

func TestPoolWorkloadsPaging(t *testing.T) {
	page := func(ids, next string) string {
		var rows []string
		for id := range strings.SplitSeq(ids, ",") {
			if id == "" {
				continue
			}
			if id == "_" {
				// A row without any identity.
				rows = append(rows, `{"status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"}}`)
				continue
			}
			rows = append(rows, fmt.Sprintf(`{"notebook_id":%q}`, id))
		}
		return fmt.Sprintf(`{"accelerator_pool_workloads":[%s],"next_page_token":%q}`, strings.Join(rows, ","), next)
	}
	tests := []struct {
		name string
		// pages answers the calls in order; the last one answers the rest.
		pages      []string
		wantIDs    []string
		wantTokens []string
		wantMore   bool
	}{
		{
			name:       "an empty page with a token is followed",
			pages:      []string{page("a,b", "p2"), page("", "p3"), page("c", "")},
			wantIDs:    []string{"a", "b", "c"},
			wantTokens: []string{"", "p2", "p3"},
		},
		{
			name: "a page repeating a collected id refetches from the start",
			pages: []string{
				page("stale,a", "p2"),
				page("a,b", "p3"),
				page("a,b", "p2"),
				page("c", ""),
			},
			wantIDs:    []string{"a", "b", "c"},
			wantTokens: []string{"", "p2", "", "p2"},
		},
		{
			// Page size 2: C and D are queued ahead of A and B after the first page,
			// and the server restarts without the first restarted page overlapping.
			name: "a restart one call before the overlap loses no rows",
			pages: []string{
				page("A,B", "t1"),
				page("C,D", "t2"),
				page("A,B", ""),
				page("C,D", "t1"),
				page("A,B", ""),
			},
			wantIDs:    []string{"C", "D", "A", "B"},
			wantTokens: []string{"", "t1", "t2", "", "t1"},
		},
		{
			name: "a restarted first page that is empty is followed",
			pages: []string{
				page("a", "t1"),
				page("a,b", ""),
				page("", "t1"),
				page("a,b", ""),
			},
			wantIDs:    []string{"a", "b"},
			wantTokens: []string{"", "t1", "", "t1"},
		},
		{
			name: "a row without an id is not kept from a discarded pass",
			pages: []string{
				page("_,a", "p2"),
				page("a", ""),
				page("_,a", ""),
			},
			wantIDs:    []string{"", "a"},
			wantTokens: []string{"", "p2", ""},
		},
		{
			// Every answer repeats the token: after two restarts paging stops with
			// the last pass, marked incomplete.
			name:       "a token followed before restarts the pass",
			pages:      []string{page("a", "p2")},
			wantIDs:    []string{"a"},
			wantTokens: []string{"", "p2", "", "p2", "", "p2"},
			wantMore:   true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var tokens []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/workloads") {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				tokens = append(tokens, r.URL.Query().Get("page_token"))
				_, _ = w.Write([]byte(tc.pages[min(len(tokens), len(tc.pages))-1]))
			}))
			t.Cleanup(srv.Close)

			api, err := newPoolsClient(newTestWorkspaceClient(t, srv.URL))
			require.NoError(t, err)
			pw, err := api.workloads(t.Context(), "pool-a")
			require.NoError(t, err)
			var ids []string
			for _, w := range pw.Workloads {
				ids = append(ids, string(w.NotebookID))
			}
			assert.Equal(t, tc.wantIDs, ids)
			assert.Equal(t, tc.wantTokens, tokens)
			assert.Equal(t, tc.wantMore, pw.MoreNotShown)
		})
	}
}

func TestPoolWorkloadsPagingCap(t *testing.T) {
	// A server that keeps sending new tokens is cut off at the cap.
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/workloads") {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		calls++
		fmt.Fprintf(w, `{"accelerator_pool_workloads":[{"notebook_id":"w%d"}],"next_page_token":"t%d"}`, calls, calls)
	}))
	t.Cleanup(srv.Close)

	api, err := newPoolsClient(newTestWorkspaceClient(t, srv.URL))
	require.NoError(t, err)
	pw, err := api.workloads(t.Context(), "pool-a")
	require.NoError(t, err)
	assert.Equal(t, workloadsMaxPages, calls)
	assert.True(t, pw.MoreNotShown)
	assert.Len(t, pw.Workloads, workloadsMaxPages)
}

func TestListPoolsPermissionDeniedUnchanged(t *testing.T) {
	// Outside the workload view a 403 is reported as before this view.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/2.0/ai-training/") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error_code":"PERMISSION_DENIED","message":"no access"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	ctx := cmdctx.SetWorkspaceClient(t.Context(), newTestWorkspaceClient(t, srv.URL))
	ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &buf, &buf, cmdio.TestOptions{}))
	cmd := withOutput(newListPoolsCommand(), flags.OutputJSON)
	cmd.SetContext(ctx)

	require.ErrorIs(t, cmd.RunE(cmd, nil), root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "UNAUTHENTICATED", got.Error.Code)
	assert.Contains(t, got.Error.Message, "authentication was not successful: no access")
}

func TestGetPoolWorkloadsPermissionDenied(t *testing.T) {
	// A 403 on a named pool is missing access, unless the credential check
	// fails too.
	tests := []struct {
		name     string
		meStatus int
		wantCode string
		wantMsg  string
	}{
		{
			name:     "valid credentials",
			meStatus: http.StatusOK,
			wantCode: "PERMISSION_DENIED",
			wantMsg:  `you do not have access to GPU Pool "pool-a"`,
		},
		{
			name:     "bad credentials",
			meStatus: http.StatusUnauthorized,
			wantCode: "UNAUTHENTICATED",
			wantMsg:  "authentication was not successful",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/workloads"):
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"error_code":"PERMISSION_DENIED","message":"no access"}`))
				case strings.HasSuffix(r.URL.Path, "/Me"):
					w.WriteHeader(tc.meStatus)
					if tc.meStatus == http.StatusOK {
						_, _ = w.Write([]byte(`{"userName":"u@team.test"}`))
						return
					}
					_, _ = w.Write([]byte(`{"error_code":"UNAUTHENTICATED","message":"bad token"}`))
				default:
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			t.Cleanup(srv.Close)

			var buf bytes.Buffer
			ctx := cmdctx.SetWorkspaceClient(t.Context(), newTestWorkspaceClient(t, srv.URL))
			ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &buf, &buf, cmdio.TestOptions{}))
			cmd := withOutput(newGetPoolCommand(), flags.OutputJSON)
			cmd.SetContext(ctx)

			err := cmd.RunE(cmd, []string{"pool-a"})
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, tc.wantCode, got.Error.Code)
			assert.Contains(t, got.Error.Message, tc.wantMsg)
			// Either way the 403 decides the exit code.
			assert.Equal(t, exitcode.Auth, root.ExitStatus(err))
		})
	}
}

func TestPoolAPIErrorCanceled(t *testing.T) {
	// A canceled command is not reported as a retryable server failure.
	var buf bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ctx = cmdio.InContext(ctx, cmdio.NewTestIOWith(nil, &buf, &buf, cmdio.TestOptions{}))
	cmd := withOutput(newGetPoolCommand(), flags.OutputJSON)
	cmd.SetContext(ctx)

	require.ErrorIs(t, poolAPIError(ctx, cmd, "list GPU Pools", context.Canceled), root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, codeInterrupted, got.Error.Code)
	assert.False(t, got.Error.Retryable)
}

func TestPoolWorkloadRowTimesAndLinks(t *testing.T) {
	// STARTED is when the workload started running on the pool and how long
	// ago.
	now := time.Date(2026, 12, 17, 9, 42, 30, 0, time.UTC)
	poolsNow = func() time.Time { return now }
	t.Cleanup(func() { poolsNow = time.Now })

	var ws []aiTrainingWorkflow
	require.NoError(t, json.Unmarshal([]byte(`[
		{"job_run_id":"8850","status":{"state":"TRAINING_WORKFLOW_STATE_PENDING"},"submit_time":"2026-12-17T09:30:00Z"},
		{"job_run_id":"8841","status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING","start_time":"2026-12-17T08:10:00Z","job":{"run_page_url":"https://x.test/jobs/runs/8841"},"mlflow":{"experiment_id":"4410","run_id":"0f6b2c9e4d1a4c7e8b3f5a6d7e8f9a01"}},"submit_time":"2026-12-17T08:00:00Z"},
		{"job_run_id":"8839","status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING"},"submit_time":"2026-12-17T08:00:00Z"},
		{"notebook_id":"4113","status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING"}}
	]`), &ws))
	waiting, running, noStart, notebook := poolWorkloadRowFrom(ws[0]), poolWorkloadRowFrom(ws[1]), poolWorkloadRowFrom(ws[2]), poolWorkloadRowFrom(ws[3])

	// Waiting, or running without a start time (an older backend): no STARTED.
	assert.Equal(t, "-", waiting.startedText(true))
	assert.Nil(t, waiting.StartTime)
	assert.Equal(t, "-", noStart.startedText(false))
	assert.Equal(t, "-", notebook.startedText(true))

	// Running: started at 08:10, 1h 32m 30s before the clock.
	assert.Equal(t, "2026-12-17T08:10:00 (1h 32m ago)", running.startedText(false))
	assert.Equal(t, "12-17 08:10 (1h 32m ago)", running.startedText(true))
	assert.Equal(t, "https://x.test/jobs/runs/8841", running.RunPageURL)
	assert.Equal(t, "…a6d7e8f9a01", running.mlflowLabel())
	assert.Equal(t, "-", notebook.mlflowLabel())
}

func TestAgeText(t *testing.T) {
	for seconds, want := range map[int64]string{
		0:                  "<1m",
		45:                 "<1m",
		12*60 + 30:         "12m",
		4*3600 + 5*60 + 59: "4h 5m",
		4 * 3600:           "4h",
		28*3600 + 30*60:    "1d 4h",
		48*3600 + 59*60:    "2d",
	} {
		assert.Equal(t, want, ageText(seconds), seconds)
	}
}

// stubPools serves the pool calls from routes, path to status and body; any
// other API path answers 404.
func stubPools(t *testing.T, routes map[string]string) *poolsClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		route, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"no such pool"}`))
			return
		}
		status, body, _ := strings.Cut(route, " ")
		code, _ := strconv.Atoi(status)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	api, err := newPoolsClient(newTestWorkspaceClient(t, srv.URL))
	require.NoError(t, err)
	return api
}

const (
	stubPoolList     = `200 {"accelerator_pools":[{"name":"accelerator-pools/a"},{"name":"accelerator-pools/b"},{"name":"accelerator-pools/c"}]}`
	stubPoolGet      = `200 {"spec":{"accelerator_type":"GPU_8xH100","accelerator_count":8}}`
	stubWorkloadsOne = `200 {"accelerator_pool_workloads":[{"job_run_id":"1","status":{"state":"TRAINING_WORKFLOW_STATE_RUNNING"}}]}`
	stubViewOff      = `404 {"error_code":"ENDPOINT_NOT_FOUND","message":"no route"}`
	stubDenied       = `403 {"error_code":"PERMISSION_DENIED","message":"no access"}`
)

func TestLoadAllPools(t *testing.T) {
	// The interactive view's reload runs these loaders, so they are tested on
	// their own: a later pool without the view, no access and an unknown pool
	// each get a note, and only a first pool without the view turns it off.
	api := stubPools(t, map[string]string{
		poolsAPIPath:                  stubPoolList,
		poolsAPIPath + "/a":           stubPoolGet,
		poolsAPIPath + "/b":           stubPoolGet,
		poolsAPIPath + "/c":           stubPoolGet,
		poolsAPIPath + "/a/workloads": stubWorkloadsOne,
		poolsAPIPath + "/b/workloads": stubDenied,
		poolsAPIPath + "/c/workloads": stubViewOff,
	})
	data, viewOff, err := loadAllPools(t.Context(), api)
	require.NoError(t, err)
	assert.False(t, viewOff)
	require.Len(t, data, 3)
	assert.Len(t, data[0].Workloads, 1)
	assert.Equal(t, "PERMISSION_DENIED", data[1].WorkloadsErrorCode)
	assert.True(t, data[2].viewOff)
	assert.Equal(t, "Workloads are not available for this GPU Pool yet.", poolNoteText(data[2]))

	// Not found is a note too.
	api = stubPools(t, map[string]string{poolsAPIPath: stubPoolList, poolsAPIPath + "/a/workloads": stubWorkloadsOne})
	data, _, err = loadAllPools(t.Context(), api)
	require.NoError(t, err)
	assert.Equal(t, "NOT_FOUND", data[1].WorkloadsErrorCode)

	// The first pool without the view turns it off for every pool.
	api = stubPools(t, map[string]string{poolsAPIPath: stubPoolList, poolsAPIPath + "/a/workloads": stubViewOff})
	data, viewOff, err = loadAllPools(t.Context(), api)
	require.NoError(t, err)
	assert.True(t, viewOff)
	for _, p := range data {
		assert.True(t, p.viewOff, p.ID)
	}
}

func TestLoadAllPoolsFailures(t *testing.T) {
	// A failing list call and a workspace without pools fail the load, with
	// the error the command reports.
	for _, tc := range []struct {
		name   string
		routes map[string]string
		want   string
	}{
		{
			name:   "list fails",
			routes: map[string]string{poolsAPIPath: `500 {"error_code":"INTERNAL_ERROR","message":"boom"}`},
			want:   "boom",
		},
		{
			name:   "no pools",
			routes: map[string]string{poolsAPIPath: `200 {"accelerator_pools":[]}`},
			want:   "no GPU Pools found in this workspace",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := loadAllPools(t.Context(), stubPools(t, tc.routes))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			_, ok := errors.AsType[*poolsFailure](err)
			assert.True(t, ok)
		})
	}
}

func TestLoadNamedPool(t *testing.T) {
	api := stubPools(t, map[string]string{poolsAPIPath + "/a": stubPoolGet, poolsAPIPath + "/a/workloads": stubWorkloadsOne})
	data, err := loadNamedPool(t.Context(), api, "a")
	require.NoError(t, err)
	require.Len(t, data, 1)
	assert.Len(t, data[0].Workloads, 1)

	// Without the view the load says so; the command then shows the pool as
	// before the view, and a reload keeps its rows and shows the error.
	api = stubPools(t, map[string]string{poolsAPIPath + "/a/workloads": stubViewOff})
	_, err = loadNamedPool(t.Context(), api, "a")
	assert.ErrorIs(t, err, errViewOff)

	// No access fails the load with the error the command reports.
	api = stubPools(t, map[string]string{poolsAPIPath + "/a/workloads": stubDenied})
	_, err = loadNamedPool(t.Context(), api, "a")
	_, ok := errors.AsType[*poolsFailure](err)
	assert.True(t, ok)
	assert.ErrorIs(t, err, apierr.ErrPermissionDenied)
}

func TestShowsPoolsTable(t *testing.T) {
	reload := func(context.Context) ([]poolWorkloadsData, error) { return nil, nil }
	for _, tc := range []struct {
		name     string
		terminal bool
		color    bool
		reload   func(context.Context) ([]poolWorkloadsData, error)
		want     bool
	}{
		{
			name:     "color terminal",
			terminal: true,
			color:    true,
			reload:   reload,
			want:     true,
		},
		{
			name:     "NO_COLOR",
			terminal: true,
			reload:   reload,
		},
		{
			name:   "piped",
			color:  true,
			reload: reload,
		},
		{
			name:     "no reload",
			terminal: true,
			color:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, &out, cmdio.TestOptions{PromptSupported: tc.terminal}))
			assert.Equal(t, tc.want, showsPoolsTable(ctx, tc.color, tc.reload))
		})
	}
}

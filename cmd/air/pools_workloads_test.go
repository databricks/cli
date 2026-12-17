package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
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
	// A failure other than FEATURE_DISABLED or ENDPOINT_NOT_FOUND is reported,
	// and no further call follows it.
	tests := []struct {
		name string
		args []string
	}{
		{
			name: "with a pool id",
			args: []string{"pool-a"},
		},
		{
			name: "with no pool id",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Skip the SDK's config discovery request.
				if strings.HasPrefix(r.URL.Path, "/api/") {
					calls = append(calls, r.URL.Path)
				}
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error_code":"INTERNAL_ERROR","message":"boom"}`))
			}))
			t.Cleanup(srv.Close)

			var buf bytes.Buffer
			ctx := cmdctx.SetWorkspaceClient(t.Context(), newTestWorkspaceClient(t, srv.URL))
			ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputJSON, nil, &buf, &buf, "", ""))
			cmd := withOutput(newGetPoolCommand(), flags.OutputJSON)
			cmd.SetContext(ctx)

			err := cmd.RunE(cmd, tc.args)
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)

			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INTERNAL_ERROR", got.Error.Code)
			assert.Contains(t, got.Error.Message, "boom")
			assert.Len(t, calls, 1)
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

func TestAPITimeUnmarshal(t *testing.T) {
	var s struct {
		RFC3339  apiTime `json:"a"`
		Millis   apiTime `json:"b"`
		MillisS  apiTime `json:"c"`
		Bad      apiTime `json:"d"`
		Missing  apiTime `json:"e"`
		Explicit apiTime `json:"f"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"a":"2026-12-17T09:30:00Z","b":1797499800000,"c":"1797499800000","d":"soon","f":null}`), &s))
	want := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	assert.True(t, want.Equal(s.RFC3339.Time))
	assert.True(t, want.Equal(s.Millis.Time))
	assert.True(t, want.Equal(s.MillisS.Time))
	assert.True(t, s.Bad.IsZero())
	assert.True(t, s.Missing.IsZero())
	assert.True(t, s.Explicit.IsZero())
}

func TestPoolWorkloadsFrom(t *testing.T) {
	// The server sends the queue first. The CLI moves it below the other rows in
	// received order, and a workload seen twice (paging restarted) keeps only
	// its last place.
	ws := dedupWorkloads([]acceleratorPoolWorkload{
		{WorkloadID: "w1", State: "PENDING"},
		{WorkloadID: "w2", State: "PENDING"},
		{WorkloadID: "w3", State: "STARTING"},
		{WorkloadID: "w1", State: "PENDING"},
		{State: "PENDING"},
		{WorkloadID: "w4", State: "SOMETHING_NEW"},
	})
	data := poolWorkloadsFrom(poolDetailData{ID: "pool-a"}, poolWorkloads{Workloads: ws, QueueOrdered: true})

	var got []string
	for _, w := range data.Workloads {
		got = append(got, countCell(w.Position)+":"+w.WorkloadID+":"+w.State)
	}
	assert.Equal(t, []string{"-:w3:STARTING", "-:w4:SOMETHING_NEW", "1:w2:PENDING", "2:w1:PENDING", "3::PENDING"}, got)
	assert.Equal(t, int64(5), *data.TotalWorkloads)
	assert.Equal(t, int64(3), *data.QueuedWorkloads)

	// Where paging stopped early the counts are of the rows shown. Without a
	// queue order the PENDING rows still come last, unnumbered.
	data = poolWorkloadsFrom(poolDetailData{}, poolWorkloads{Workloads: ws, MoreNotShown: true})
	assert.True(t, data.MoreNotShown)
	assert.Equal(t, int64(5), *data.TotalWorkloads)
	assert.Equal(t, int64(3), *data.QueuedWorkloads)
	assert.Nil(t, data.Workloads[2].Position)
	assert.Equal(t, "w2", data.Workloads[2].WorkloadID)
}

func TestPoolWorkloadsPaging(t *testing.T) {
	page := func(ids, next string) string {
		var rows []string
		for id := range strings.SplitSeq(ids, ",") {
			if id == "" {
				continue
			}
			if id == "_" {
				// A row without a workload id.
				rows = append(rows, `{"state":"PENDING"}`)
				continue
			}
			rows = append(rows, fmt.Sprintf(`{"workload_id":%q}`, id))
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
				ids = append(ids, w.WorkloadID)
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
		fmt.Fprintf(w, `{"accelerator_pool_workloads":[{"workload_id":"w%d"}],"next_page_token":"t%d"}`, calls, calls)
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
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputJSON, nil, &buf, &buf, "", ""))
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
			ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputJSON, nil, &buf, &buf, "", ""))
			cmd := withOutput(newGetPoolCommand(), flags.OutputJSON)
			cmd.SetContext(ctx)

			require.ErrorIs(t, cmd.RunE(cmd, []string{"pool-a"}), root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, tc.wantCode, got.Error.Code)
			assert.Contains(t, got.Error.Message, tc.wantMsg)
		})
	}
}

func TestPoolAPIErrorCanceled(t *testing.T) {
	// A canceled command is not reported as a retryable server failure.
	var buf bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ctx = cmdio.InContext(ctx, cmdio.NewIO(ctx, flags.OutputJSON, nil, &buf, &buf, "", ""))
	cmd := withOutput(newGetPoolCommand(), flags.OutputJSON)
	cmd.SetContext(ctx)

	require.ErrorIs(t, poolAPIError(ctx, cmd, "list GPU Pools", context.Canceled), root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, codeInterrupted, got.Error.Code)
	assert.False(t, got.Error.Retryable)
}

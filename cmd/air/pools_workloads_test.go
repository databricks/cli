package aircmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestPoolsClientReadsNewFieldsFromNewPath(t *testing.T) {
	// The accelerator-pools paths answer with accelerator_pools and
	// accelerator_pool_id. The bodies here carry only those, so the ids below
	// can't have come from provisioned_capacities or name.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case poolsAPIPath:
			_, _ = w.Write([]byte(`{"accelerator_pools":[{"accelerator_pool_id":"pool-a","spec":{"accelerator_type":"GPU_8xH100","accelerator_count":64}}]}`))
		case poolsAPIPath + "/pool-a":
			_, _ = w.Write([]byte(`{"accelerator_pool_id":"pool-a","spec":{"accelerator_type":"GPU_8xH100","accelerator_count":64}}`))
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
	assert.Equal(t, "pool-a", pools[0].AcceleratorPoolID)

	pool, err := api.get(t.Context(), "pool-a")
	require.NoError(t, err)
	assert.Equal(t, "pool-a", pool.AcceleratorPoolID)
}

func TestGetPoolWorkloadsFailureIsNotViewOff(t *testing.T) {
	// A failure of the workloads call other than FEATURE_DISABLED or
	// ENDPOINT_NOT_FOUND is reported, and no pool call follows it.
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
	// With the view on and no pool the caller may use, the error is the same as
	// before the view.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"accelerator_pool_workloads":[]}`))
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

func TestPoolCount(t *testing.T) {
	three := apiInt64(3)
	// A count the server sent is kept, truncated pool or not.
	assert.Equal(t, int64(3), *poolCount(&three, false))
	assert.Equal(t, int64(3), *poolCount(&three, true))
	// An absent count is unknown only on a truncated pool.
	assert.Nil(t, poolCount(nil, true))
	assert.Equal(t, int64(0), *poolCount(nil, false))
}

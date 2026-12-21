package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWithAcceleratorPoolID(t *testing.T) {
	body := []byte(`{"run_name":"r","tasks":[{"task_key":"start_ssh_server","timeout_seconds":60,` +
		`"compute":{"hardware_accelerator":"GPU_8xH100"}}],"timeout_seconds":60}`)

	got, err := withAcceleratorPoolID(body, "pool-1")
	require.NoError(t, err)

	var run struct {
		RunName string `json:"run_name"`
		Tasks   []struct {
			TaskKey        string `json:"task_key"`
			TimeoutSeconds int    `json:"timeout_seconds"`
			Compute        struct {
				HardwareAccelerator string `json:"hardware_accelerator"`
				AcceleratorPoolID   string `json:"accelerator_pool_id"`
			} `json:"compute"`
		} `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal(got, &run))
	assert.Equal(t, "r", run.RunName)
	require.Len(t, run.Tasks, 1)
	assert.Equal(t, "start_ssh_server", run.Tasks[0].TaskKey)
	assert.Equal(t, 60, run.Tasks[0].TimeoutSeconds)
	assert.Equal(t, "GPU_8xH100", run.Tasks[0].Compute.HardwareAccelerator)
	assert.Equal(t, "pool-1", run.Tasks[0].Compute.AcceleratorPoolID)
}

func TestWithAcceleratorPoolIDRejectsBodyWithoutTasks(t *testing.T) {
	for _, body := range []string{`{"run_name":"r","tasks":[]}`, `{"run_name":"r"}`} {
		t.Run(body, func(t *testing.T) {
			_, err := withAcceleratorPoolID([]byte(body), "pool-1")
			require.Error(t, err)
		})
	}
}

func TestSubmitRunSendsAcceleratorPoolOnlyWhenSet(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The SDK also asks for host metadata; only the submit is recorded.
		if r.URL.Path != "/api/2.2/jobs/runs/submit" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw, err := io.ReadAll(r.Body)
		var body map[string]any
		if assert.NoError(t, err) && assert.NoError(t, json.Unmarshal(raw, &body)) {
			bodies = append(bodies, body)
		}
		_, _ = w.Write([]byte(`{"run_id": 42}`))
	}))
	t.Cleanup(srv.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "token"})
	require.NoError(t, err)

	request := jobs.SubmitRun{
		RunName: "ssh-server-bootstrap-conn",
		Tasks: []jobs.SubmitTask{{
			TaskKey: sshServerTaskKey,
			Compute: &jobs.Compute{HardwareAccelerator: "GPU_1xA10"},
		}},
	}

	runID, err := submitRun(t.Context(), w, request, "")
	require.NoError(t, err)
	assert.EqualValues(t, 42, runID)
	require.Len(t, bodies, 1)
	assert.Equal(t, map[string]any{"hardware_accelerator": "GPU_1xA10"}, bodies[0]["tasks"].([]any)[0].(map[string]any)["compute"])

	runID, err = submitRun(t.Context(), w, request, "pool-1")
	require.NoError(t, err)
	assert.EqualValues(t, 42, runID)
	require.Len(t, bodies, 2)
	assert.Equal(t, map[string]any{"hardware_accelerator": "GPU_1xA10", "accelerator_pool_id": "pool-1"},
		bodies[1]["tasks"].([]any)[0].(map[string]any)["compute"])
	assert.Equal(t, "ssh-server-bootstrap-conn", bodies[1]["run_name"])
}

func TestBuildSSHServerSubmitRunAcceleratorPool(t *testing.T) {
	base := ClientOptions{ConnectionName: "conn", Accelerator: "GPU_1xA10", ServerTimeout: time.Minute}

	unset := buildSSHServerSubmitRun("v", "scope", "/nb", "", base)
	assert.NotContains(t, unset.Tasks[0].NotebookTask.BaseParameters, "acceleratorPoolId")

	withPool := base
	withPool.AcceleratorPoolID = "pool-1"
	set := buildSSHServerSubmitRun("v", "scope", "/nb", "", withPool)
	assert.Equal(t, "pool-1", set.Tasks[0].NotebookTask.BaseParameters["acceleratorPoolId"])
	// The SDK has no pool field, so the compute is unchanged.
	assert.Equal(t, unset.Tasks[0].Compute, set.Tasks[0].Compute)
}

func TestValidateAcceleratorPoolID(t *testing.T) {
	gpu := ClientOptions{ConnectionName: "conn", Accelerator: "GPU_1xA10", MaxClients: 10, ServerTimeout: time.Minute}

	for _, id := range []string{
		"uw2-1xa10-gc-mint-test-20261215",
		"0b7e2c1a-9f3d-4c55-8a1e-6d2f4b7c9e10",
		"pool.one_2",
		"ON_DEMAND",
		strings.Repeat("a", 255),
		strings.Repeat("a", 256),
		strings.Repeat("a", 512),
	} {
		t.Run("accepts "+id, func(t *testing.T) {
			opts := gpu
			opts.AcceleratorPoolID = id
			assert.NoError(t, opts.Validate())
		})
	}

	for _, id := range []string{"a b", "pool;rm", "$(id)", "-leading", ".leading"} {
		t.Run("rejects "+id, func(t *testing.T) {
			opts := gpu
			opts.AcceleratorPoolID = id
			err := opts.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid --accelerator-pool-id value")
		})
	}

	for _, tt := range []struct {
		name string
		opts ClientOptions
	}{
		{
			name: "CPU serverless",
			opts: ClientOptions{
				ConnectionName: "conn",
			},
		},
		{
			name: "dedicated cluster",
			opts: ClientOptions{
				ClusterID: "cluster-1",
			},
		},
	} {
		t.Run("rejects a pool on "+tt.name, func(t *testing.T) {
			opts := tt.opts
			opts.AcceleratorPoolID = "pool-1"
			opts.MaxClients = 10
			opts.ServerTimeout = time.Minute
			err := opts.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "--accelerator-pool-id can only be used with serverless GPU compute")
		})
	}
}

// The acceptance case covers reuse on the same pool, refusal of a different pool, and an
// unrecorded server; these are the reuse cases it does not reach.
func TestCheckServerAcceleratorPool(t *testing.T) {
	tests := []struct {
		name      string
		meta      serverMetadata
		requested string
		wantErr   bool
	}{
		{
			name: "no pool requested accepts any server",
			meta: serverMetadata{
				AcceleratorPoolID:       "pool-a",
				AcceleratorPoolRecorded: true,
			},
		},
		{
			name: "matching ON_DEMAND is reused",
			meta: serverMetadata{
				AcceleratorPoolID:       "ON_DEMAND",
				AcceleratorPoolRecorded: true,
			},
			requested: "ON_DEMAND",
		},
		{
			name: "server without a pool is refused for a pool",
			meta: serverMetadata{
				AcceleratorPoolRecorded: true,
			},
			requested: "pool-b",
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkServerAcceleratorPool(tt.meta, "conn", tt.requested)
			if !tt.wantErr {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errServerEnvironmentMismatch)
			assert.Contains(t, err.Error(), `connection "conn"`)
			assert.Contains(t, err.Error(), `was started without --accelerator-pool-id, but accelerator pool "pool-b" was requested`)
			assert.Contains(t, err.Error(), "Connect with a different --name")
			assert.Contains(t, err.Error(), "or connect without --accelerator-pool-id to use the running server")
		})
	}
}

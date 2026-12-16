package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const poolsPathPrefix = "/api/2.0/ai-training/provisioned-capacities/"

// poolServer counts requests so a test can tell whether a pool was read at all.
type poolServer struct {
	srv       *httptest.Server
	responses map[string]string
	hits      int
}

func newPoolServer(t *testing.T, responses map[string]string) (*poolServer, *databricks.WorkspaceClient) {
	t.Helper()
	ps := &poolServer{responses: responses}
	ps.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ps.hits++
		id, ok := strings.CutPrefix(r.URL.Path, poolsPathPrefix)
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, found := ps.responses[id]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code":"RESOURCE_DOES_NOT_EXIST","message":"no such pool"}`))
			return
		}
		// "HTTP <status> <body>" lets a case return an error status.
		if rest, isErr := strings.CutPrefix(body, "HTTP "); isErr {
			status, errBody, _ := strings.Cut(rest, " ")
			var code int
			_, _ = fmt.Sscan(status, &code)
			w.WriteHeader(code)
			_, _ = w.Write([]byte(errBody))
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ps.srv.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: ps.srv.URL, Token: "token"})
	require.NoError(t, err)
	return ps, w
}

// poolBody builds a pool response of the given accelerator type and idle GPU count.
func poolBody(acceleratorType string, idle int) string {
	return fmt.Sprintf(`{"name":"provisioned-capacities/x","spec":{"accelerator_type":%q,"accelerator_count":8},`+
		`"status":{"usage":{"used_accelerator_count":0,"idle_accelerator_count":%d}}}`, acceleratorType, idle)
}

func TestCheckAcceleratorPool(t *testing.T) {
	ps, w := newPoolServer(t, map[string]string{
		"pool-h100":    poolBody("GPU_8xH100", 8),
		"pool-partial": poolBody("GPU_8xH100", 4),
		"pool-a10":     poolBody("GPU_1xA10", 1),
		"pool-forbid":  "HTTP 403 {\"error_code\":\"FEATURE_DISABLED\",\"message\":\"not enabled\"}",
		"pool-plain":   "HTTP 404 {\"message\":\"no such thing\"}",
		"pool-nousage": `{"name":"provisioned-capacities/x","spec":{"accelerator_type":"GPU_8xH100","accelerator_count":8}}`,
	})

	tests := []struct {
		name        string
		poolID      string
		accelerator string
		wantErr     string
	}{
		{name: "idle GPUs cover one node", poolID: "pool-h100", accelerator: "GPU_8xH100"},
		{name: "missing pool is an error", poolID: "pool-missing", accelerator: "GPU_8xH100", wantErr: `GPU pool "pool-missing" does not exist in this workspace`},
		{name: "pool for another accelerator is an error", poolID: "pool-a10", accelerator: "GPU_8xH100", wantErr: `GPU pool "pool-a10" is for GPU_1xA10, not GPU_8xH100`},
		{name: "too few idle GPUs is an error", poolID: "pool-partial", accelerator: "GPU_8xH100", wantErr: `GPU pool "pool-partial" has 4 idle GPUs, fewer than the 8 that GPU_8xH100 needs`},
		{name: "FEATURE_DISABLED proceeds", poolID: "pool-forbid", accelerator: "GPU_8xH100"},
		{name: "a plain 404 proceeds", poolID: "pool-plain", accelerator: "GPU_8xH100"},
		{name: "missing usage proceeds", poolID: "pool-nousage", accelerator: "GPU_8xH100"},
		{name: "on-demand is not checked", poolID: "ON_DEMAND", accelerator: "GPU_8xH100"},
		{name: "no pool is not checked", poolID: "", accelerator: "GPU_8xH100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAcceleratorPool(t.Context(), w, tt.poolID, tt.accelerator)
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.True(t, isAcceleratorPoolError(err), "telemetry must not count a refused pool as a server start failure")
		})
	}

	t.Run("on-demand and no pool send no request", func(t *testing.T) {
		before := ps.hits
		require.NoError(t, checkAcceleratorPool(t.Context(), w, "ON_DEMAND", "GPU_8xH100"))
		require.NoError(t, checkAcceleratorPool(t.Context(), w, "", "GPU_8xH100"))
		assert.Equal(t, before, ps.hits)
	})
}

func TestCheckAcceleratorPoolWarnsWhenUnreadable(t *testing.T) {
	_, w := newPoolServer(t, map[string]string{
		"pool-forbid": "HTTP 403 {\"error_code\":\"PERMISSION_DENIED\",\"message\":\"no access\"}",
	})
	var logs bytes.Buffer
	ctx := log.NewContext(t.Context(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))

	require.NoError(t, checkAcceleratorPool(ctx, w, "pool-forbid", "GPU_8xH100"))
	assert.Contains(t, logs.String(), "Cannot check GPU pool")
}

func TestAcceleratorGPUCount(t *testing.T) {
	assert.EqualValues(t, 8, acceleratorGPUCount("GPU_8xH100"))
	assert.EqualValues(t, 1, acceleratorGPUCount("GPU_1xA10"))
	assert.EqualValues(t, 1, acceleratorGPUCount("GPU_1xRTX6000"))
	// Without a count in the name, one GPU is the minimum to check.
	assert.EqualValues(t, 1, acceleratorGPUCount("GPU_A10"))
}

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
	} {
		t.Run("accepts "+id, func(t *testing.T) {
			opts := gpu
			opts.AcceleratorPoolID = id
			assert.NoError(t, opts.Validate())
		})
	}

	for _, id := range []string{"a b", "pool;rm", "$(id)", "-leading", ".leading", strings.Repeat("a", 256)} {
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
		{name: "CPU serverless", opts: ClientOptions{ConnectionName: "conn"}},
		{name: "dedicated cluster", opts: ClientOptions{ClusterID: "cluster-1"}},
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

func TestCheckServerAcceleratorPool(t *testing.T) {
	tests := []struct {
		name      string
		meta      serverMetadata
		requested string
		wantErr   bool
	}{
		{name: "no pool requested accepts any server", meta: serverMetadata{AcceleratorPoolID: "pool-a", AcceleratorPoolRecorded: true}},
		{name: "matching pool is reused", meta: serverMetadata{AcceleratorPoolID: "pool-a", AcceleratorPoolRecorded: true}, requested: "pool-a"},
		{name: "matching ON_DEMAND is reused", meta: serverMetadata{AcceleratorPoolID: "ON_DEMAND", AcceleratorPoolRecorded: true}, requested: "ON_DEMAND"},
		{name: "different pool is refused", meta: serverMetadata{AcceleratorPoolID: "pool-a", AcceleratorPoolRecorded: true}, requested: "pool-b", wantErr: true},
		{name: "server without a pool is refused for a pool", meta: serverMetadata{AcceleratorPoolRecorded: true}, requested: "pool-b", wantErr: true},
		{name: "pool is refused for ON_DEMAND", meta: serverMetadata{AcceleratorPoolID: "pool-a", AcceleratorPoolRecorded: true}, requested: "ON_DEMAND", wantErr: true},
		{name: "unrecorded server is refused", meta: serverMetadata{AcceleratorPoolID: "pool-a"}, requested: "pool-a", wantErr: true},
		{name: "old metadata is refused", meta: serverMetadata{EnvironmentRecorded: true}, requested: "pool-a", wantErr: true},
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
			assert.Contains(t, err.Error(), "Connect with a different --name")
		})
	}
}

func TestNeedNewServerForAcceleratorPool(t *testing.T) {
	opts := ClientOptions{ConnectionName: "conn", Accelerator: "GPU_1xA10", AcceleratorPoolID: "pool-a", ServerTimeout: time.Minute}
	running := serverMetadata{
		Accelerator:             "GPU_1xA10",
		EnvironmentRecorded:     true,
		AcceleratorPoolID:       "pool-a",
		AcceleratorPoolRecorded: true,
	}

	needNew, err := needNewServerFor(running, true, "", opts)
	require.NoError(t, err)
	assert.False(t, needNew, "a matching running server is reused without a pool check")

	other := running
	other.AcceleratorPoolID = "pool-b"
	_, err = needNewServerFor(other, true, "", opts)
	require.ErrorIs(t, err, errServerEnvironmentMismatch)

	unset := opts
	unset.AcceleratorPoolID = ""
	needNew, err = needNewServerFor(other, true, "", unset)
	require.NoError(t, err)
	assert.False(t, needNew, "without a pool the reuse logic is unchanged")
}

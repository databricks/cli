package aircmd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMakeInteractive(t *testing.T) {
	cfg := &runConfig{EnvVariables: map[string]string{"FOO": "bar"}}

	require.NoError(t, makeInteractive(cfg, "air-ssh-1", "0.290.0", 90*time.Second, time.Hour))

	assert.Equal(t, map[string]string{
		"FOO":                            "bar",
		"DATABRICKS_AIR_SSH_SESSION_ID":  "air-ssh-1",
		"DATABRICKS_AIR_SSH_CLI_VERSION": "0.290.0",
	}, cfg.EnvVariables)
	// Rounded up to whole minutes.
	assert.Equal(t, map[string]any{"time_limit_minutes": int64(2)}, cfg.interactive.body())
}

func TestMakeInteractiveLeavesDefaultTimeLimitToServer(t *testing.T) {
	cfg := &runConfig{}

	require.NoError(t, makeInteractive(cfg, "air-ssh-1", "0.290.0", 0, time.Hour))

	assert.Equal(t, map[string]any{}, cfg.interactive.body())
}

func TestMakeInteractiveRejects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     runConfig
		limit   time.Duration
		wantErr string
	}{
		{"negative limit", runConfig{}, -time.Minute, "--time-limit cannot be negative"},
		{"idempotency token", runConfig{IdempotencyToken: new("tok")}, 0, "idempotency_token cannot be used with air ssh"},
		{"session in env", runConfig{EnvVariables: map[string]string{"DATABRICKS_AIR_SSH_SESSION_ID": "x"}}, 0, "env_variables cannot set DATABRICKS_AIR_SSH_SESSION_ID"},
		{"session in a container", runConfig{Containers: []containerConfig{{}, {EnvironmentVariables: &containerEnvironmentVariablesConfig{Variables: map[string]string{"DATABRICKS_AIR_SSH_SESSION_ID": "x"}}}}}, 0, "containers[1].environment_variables cannot set DATABRICKS_AIR_SSH_SESSION_ID"},
		{"version in secrets", runConfig{Secrets: map[string]string{"DATABRICKS_AIR_SSH_CLI_VERSION": "s/k"}}, 0, "secrets cannot set DATABRICKS_AIR_SSH_CLI_VERSION"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorContains(t, makeInteractive(&tc.cfg, "air-ssh-1", "0.290.0", tc.limit, time.Hour), tc.wantErr)
		})
	}
}

func TestNewSSHSessionName(t *testing.T) {
	a, err := newSSHSessionName()
	require.NoError(t, err)
	b, err := newSSHSessionName()
	require.NoError(t, err)

	// The shape the in-job launcher accepts.
	assert.Regexp(t, `^[A-Za-z0-9_-]{1,64}$`, a)
	assert.NotEqual(t, a, b)
}

func TestRunEndedError(t *testing.T) {
	running := &jobs.Run{RunId: 7, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}}
	assert.NoError(t, runEndedError(running))
	assert.NoError(t, runEndedError(&jobs.Run{RunId: 7}))

	failed := &jobs.Run{RunId: 7, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, StateMessage: "no capacity"}}
	assert.EqualError(t, runEndedError(failed), "run 7 ended (INTERNAL_ERROR): no capacity")
}

func TestSubmitRunSendsInteractive(t *testing.T) {
	server := testserver.New(t)
	t.Cleanup(server.Close)
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		var body map[string]any
		require.NoError(t, json.Unmarshal(req.Body, &body))
		airTask := body["tasks"].([]any)[0].(map[string]any)["ai_runtime_task"].(map[string]any)
		assert.Equal(t, map[string]any{"time_limit_minutes": float64(120)}, airTask["interactive"])
		return jobs.SubmitRunResponse{RunId: 42}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
	require.NoError(t, err)
	payload := buildSubmitPayload(&runConfig{
		ExperimentName: "exp",
		Command:        new("x"),
		Compute:        &computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1},
	}, "/command.sh", "4", "", snapshotResult{}, nil)

	runID, err := submitRun(t.Context(), w, payload, "", "", "", nil, &interactiveSettings{timeLimitMinutes: 120})

	require.NoError(t, err)
	assert.Equal(t, int64(42), runID)
}

func TestMakeInteractiveRejectsNonPositiveStartupTimeout(t *testing.T) {
	assert.ErrorContains(t, makeInteractive(&runConfig{}, "air-ssh-1", "0.290.0", 0, 0), "--startup-timeout must be positive, got 0s")
}

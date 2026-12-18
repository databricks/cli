package aircmd

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/iamutil/iamutiltest"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/cli/libs/usagepolicy"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAirTestServer(t *testing.T) *testserver.Server {
	t.Helper()
	iamutiltest.IsolateSCIMFallbackMemo(t)
	return testserver.New(t)
}

// stubValidateConfig registers an OK ValidateConfig response so submitWorkload's
// pre-flight passes. Register before AddDefaultHandlers (the router is first-wins).
func stubValidateConfig(server *testserver.Server) {
	server.Handle("POST", "/api/2.0/ai-training/config:validate", func(req testserver.Request) any {
		return validateConfigResponse{}
	})
}

func TestEffectiveIdempotencyToken(t *testing.T) {
	cfg := &runConfig{IdempotencyToken: new("from-config")}
	assert.Equal(t, "from-flag", effectiveIdempotencyToken("from-flag", cfg.IdempotencyToken))
	assert.Equal(t, "from-config", effectiveIdempotencyToken("", cfg.IdempotencyToken))
	assert.NotEmpty(t, effectiveIdempotencyToken("", nil))
}

func TestDlRuntimeImage(t *testing.T) {
	ctx := t.Context()
	// A config runtime version wins and is used bare.
	assert.Equal(t, "5", dlRuntimeImage(ctx, "5"))
	// The CLIENT-GPU- prefix is always stripped, even from the config version.
	assert.Equal(t, "5", dlRuntimeImage(ctx, "CLIENT-GPU-5"))
	// Default, with the prefix stripped.
	assert.Equal(t, "6", dlRuntimeImage(ctx, ""))
	// Env override, prefix stripped.
	t.Setenv(dlRuntimeImageEnv, "CLIENT-GPU-7")
	assert.Equal(t, "7", dlRuntimeImage(ctx, ""))
}

func TestBuildSubmitPayload(t *testing.T) {
	cfg := &runConfig{
		ExperimentName:            "exp",
		Command:                   new("python train.py"),
		Compute:                   &computeConfig{AcceleratorType: "GPU_8xH100", NumAccelerators: 16},
		MaxRetries:                new(2),
		TimeoutMinutes:            new(30),
		MLflowRunName:             new("run-v2"),
		MLflowExperimentDirectory: new("/Workspace/Users/me/exp"),
		MLflowArtifactLocation:    new("dbfs:/Volumes/main/default/artifacts"),
	}

	p := buildSubmitPayload(cfg, "/d/command.sh", "5", "", snapshotResult{}, nil)

	assert.Equal(t, "exp", p.RunName)
	assert.Equal(t, 1800, p.TimeoutSeconds)
	// No policy configured: the field stays empty and is omitted from the wire form.
	assert.Empty(t, p.BudgetPolicyId)
	require.Len(t, p.Environments, 1)
	assert.Equal(t, aiRuntimeEnvironmentKey, p.Environments[0].EnvironmentKey)
	require.NotNil(t, p.Environments[0].Spec)
	assert.Equal(t, "5", p.Environments[0].Spec.EnvironmentVersion)
	environmentJSON, err := json.Marshal(p.Environments[0].Spec)
	require.NoError(t, err)
	assert.JSONEq(t, `{"environment_version":"5"}`, string(environmentJSON))

	require.Len(t, p.Tasks, 1)
	task := p.Tasks[0]
	assert.Equal(t, "exp", task.TaskKey)
	assert.Equal(t, jobs.RunIfAllSuccess, task.RunIf)
	assert.Equal(t, aiRuntimeEnvironmentKey, task.EnvironmentKey)
	assert.Equal(t, 2, task.MaxRetries)
	assert.True(t, task.RetryOnTimeout)

	at := task.AiRuntimeTask
	require.NotNil(t, at)
	assert.Equal(t, "exp", at.Experiment)
	assert.Equal(t, "run-v2", at.MlflowRun)
	assert.Equal(t, "/Workspace/Users/me/exp", at.MlflowExperimentDirectory)
	assert.Equal(t, "dbfs:/Volumes/main/default/artifacts", at.MlflowArtifactLocation)
	require.Len(t, at.Deployments, 1)
	assert.Equal(t, "/d/command.sh", at.Deployments[0].CommandPath)
	assert.Equal(t, jobs.ComputeSpec{AcceleratorType: jobs.ComputeSpecAcceleratorTypeGpu8xH100, AcceleratorCount: 16}, at.Deployments[0].Compute)

	// No env_variables: no run-level entry, no task key reference, and neither
	// key appears in the wire form.
	assert.Empty(t, p.EnvironmentVariables)
	assert.Empty(t, task.EnvironmentVariablesKey)
	payloadJSON, err := json.Marshal(p)
	require.NoError(t, err)
	assert.NotContains(t, string(payloadJSON), "environment_variables")
}

// TestBuildSubmitPayloadEnvVariables covers the delivery option: jobs_api
// delivery sends the complete plain set as a named run-level entry that the
// task references (AI Runtime native ingress reads task env); the default
// sidecar delivery keeps the payload identical to a config without env vars.
func TestBuildSubmitPayloadEnvVariables(t *testing.T) {
	build := func(delivery string, env map[string]string) jobs.SubmitRun {
		return buildSubmitPayload(&runConfig{
			ExperimentName:       "exp",
			Command:              new("x"),
			Compute:              &computeConfig{AcceleratorType: "GPU_1xA10", NumAccelerators: 1},
			EnvVariables:         env,
			EnvVariablesDelivery: delivery,
		}, "/d/command.sh", "5", "", snapshotResult{}, nil)
	}

	t.Run("jobs_api delivery inlines the complete plain set", func(t *testing.T) {
		env := map[string]string{"LOG_LEVEL": "debug", "WANDB": "demo"}
		p := build(envDeliveryJobsAPI, env)
		require.Len(t, p.EnvironmentVariables, 1)
		entry := p.EnvironmentVariables[0]
		assert.Equal(t, aiRuntimeEnvironmentKey, entry.EnvironmentVariablesKey)
		require.NotNil(t, entry.Spec)
		assert.Equal(t, env, entry.Spec.Variables)
		require.Len(t, p.Tasks, 1)
		assert.Equal(t, aiRuntimeEnvironmentKey, p.Tasks[0].EnvironmentVariablesKey)

		// The wire entry nests the values under spec.variables.
		entryJSON, err := json.Marshal(p.EnvironmentVariables)
		require.NoError(t, err)
		assert.JSONEq(t, `[{"environment_variables_key":"default","spec":{"variables":{"LOG_LEVEL":"debug","WANDB":"demo"}}}]`, string(entryJSON))
	})

	t.Run("default delivery adds nothing", func(t *testing.T) {
		for name, env := range map[string]map[string]string{
			"env vars only":             {"LOG_LEVEL": "debug"},
			"with the ingress variable": {aiRuntimeIngressEnvVar: "true", "LOG_LEVEL": "debug"},
		} {
			t.Run(name, func(t *testing.T) {
				p := build("", env)
				assert.Empty(t, p.EnvironmentVariables)
				require.Len(t, p.Tasks, 1)
				assert.Empty(t, p.Tasks[0].EnvironmentVariablesKey)
				payloadJSON, err := json.Marshal(p)
				require.NoError(t, err)
				assert.NotContains(t, string(payloadJSON), "environment_variables")
			})
		}
	})
}

func TestBuildSubmitPayloadB300(t *testing.T) {
	cfg := &runConfig{
		ExperimentName: "b300",
		Command:        new("nvidia-smi"),
		Compute:        &computeConfig{AcceleratorType: "GPU_8xB300", NumAccelerators: 8},
	}

	p := buildSubmitPayload(cfg, "/d/command.sh", "databricks_ai_v6", "", snapshotResult{}, nil)
	require.Len(t, p.Environments, 1)
	require.NotNil(t, p.Environments[0].Spec)
	assert.Equal(t, "workspace-base-environments/databricks_ai_v6", p.Environments[0].Spec.BaseEnvironment)
	assert.Empty(t, p.Environments[0].Spec.EnvironmentVersion)
	require.Len(t, p.Tasks, 1)
	require.NotNil(t, p.Tasks[0].AiRuntimeTask)
	require.Len(t, p.Tasks[0].AiRuntimeTask.Deployments, 1)
	assert.Equal(t, jobs.ComputeSpec{AcceleratorType: jobs.ComputeSpecAcceleratorType("GPU_8xB300"), AcceleratorCount: 8}, p.Tasks[0].AiRuntimeTask.Deployments[0].Compute)
}

func TestBuildSubmitPayloadRTX6000(t *testing.T) {
	cfg, err := loadRunConfig(writeConfig(t, `
experiment_name: rtx6000
command: nvidia-smi
compute:
  accelerator_type: GPU_1xRTX6000
  num_accelerators: 1
`))
	require.NoError(t, err)

	p := buildSubmitPayload(cfg, "/d/command.sh", "6", "", snapshotResult{}, nil)
	require.Len(t, p.Tasks, 1)
	require.NotNil(t, p.Tasks[0].AiRuntimeTask)
	require.Len(t, p.Tasks[0].AiRuntimeTask.Deployments, 1)
	computeJSON, err := json.Marshal(p.Tasks[0].AiRuntimeTask.Deployments[0].Compute)
	require.NoError(t, err)
	assert.JSONEq(t, `{"accelerator_type":"GPU_1xRTX6000","accelerator_count":1}`, string(computeJSON))
}

func TestSubmitRun(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		poolID                string
		priorityClass         string
		wantPriorityClass     string
		unityCatalogImagePath string
	}{
		{name: "on-demand"},
		{
			name:   "pool",
			poolID: "capacity-1",
		},
		{
			name:              "pool-normal",
			poolID:            "capacity-1",
			priorityClass:     "NORMAL",
			wantPriorityClass: "NORMAL",
		},
		{
			name:              "pool-high",
			poolID:            "capacity-1",
			priorityClass:     "high",
			wantPriorityClass: "HIGH",
		},
		{
			name:              "pool-preemptable",
			poolID:            "capacity-1",
			priorityClass:     "preemptable",
			wantPriorityClass: "PREEMPTABLE",
		},
		{
			name:                  "image",
			unityCatalogImagePath: "main.air.training:prod",
		},
		{
			name:                  "pool-image",
			poolID:                "capacity-1",
			unityCatalogImagePath: "main.air.training:prod",
		},
		{
			name:                  "pool-priority-image",
			poolID:                "capacity-1",
			priorityClass:         "PREEMPTABLE",
			wantPriorityClass:     "PREEMPTABLE",
			unityCatalogImagePath: "main.air.training:prod",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newAirTestServer(t)
			t.Cleanup(server.Close)
			server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
				assert.Equal(t, "123", req.Headers.Get("X-Databricks-Workspace-Id"))
				var body map[string]any
				require.NoError(t, json.Unmarshal(req.Body, &body))
				assert.Equal(t, "idem-key", body["idempotency_token"])
				tasks := body["tasks"].([]any)
				require.Len(t, tasks, 1)
				task := tasks[0].(map[string]any)
				assert.EqualValues(t, 0, task["max_retries"])
				airTask := task["ai_runtime_task"].(map[string]any)
				// priority_class rides directly on the ai_runtime_task, next to
				// accelerator_pool_id on the deployment compute.
				if tc.priorityClass == "" {
					assert.NotContains(t, airTask, "priority_class")
				} else {
					assert.Equal(t, tc.wantPriorityClass, airTask["priority_class"])
				}
				if tc.unityCatalogImagePath == "" {
					assert.NotContains(t, airTask, "unity_catalog_image_path")
				} else {
					assert.Equal(t, tc.unityCatalogImagePath, airTask["unity_catalog_image_path"])
				}
				deployments := airTask["deployments"].([]any)
				require.Len(t, deployments, 1)
				deployment := deployments[0].(map[string]any)
				compute := deployment["compute"].(map[string]any)
				if tc.poolID == "" {
					assert.NotContains(t, compute, "accelerator_pool_id")
				} else {
					assert.Equal(t, tc.poolID, compute["accelerator_pool_id"])
				}
				return jobs.SubmitRunResponse{RunId: 42}
			})

			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", WorkspaceID: "123"})
			require.NoError(t, err)
			payload := buildSubmitPayload(&runConfig{
				ExperimentName: "exp",
				Command:        new("x"),
				Compute:        &computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1},
				MaxRetries:     new(0),
			}, "/command.sh", "4", "", snapshotResult{}, nil)
			payload.IdempotencyToken = "idem-key"

			priority := ""
			if tc.priorityClass != "" {
				compute := computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1, AcceleratorPoolID: new(tc.poolID), PriorityClass: new(tc.priorityClass)}
				require.NoError(t, compute.validate())
				priority = *compute.PriorityClass
			}
			runID, err := submitRun(t.Context(), w, payload, tc.poolID, priority, tc.unityCatalogImagePath, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, int64(42), runID)
		})
	}
}

func TestBuildSubmitPayloadDefaultRetries(t *testing.T) {
	// max_retries unset defaults to 3 (matching the Python native path), so both
	// retry fields are sent.
	cfg := &runConfig{
		ExperimentName: "exp",
		Command:        new("x"),
		Compute:        &computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1},
	}
	task := buildSubmitPayload(cfg, "/d/command.sh", "4", "", snapshotResult{}, nil).Tasks[0]
	assert.Equal(t, defaultMaxRetries, task.MaxRetries)
	assert.True(t, task.RetryOnTimeout)
}

func TestBuildSubmitPayloadNoRetries(t *testing.T) {
	// max_retries: 0 must be sent explicitly so Jobs honors "no retries" instead
	// of applying the server default. retry_on_timeout is omitted when retries
	// aren't allowed.
	cfg := &runConfig{
		ExperimentName: "exp",
		Command:        new("x"),
		Compute:        &computeConfig{AcceleratorType: "GPU_1xH100", NumAccelerators: 1},
		MaxRetries:     new(0),
	}
	task := buildSubmitPayload(cfg, "/d/command.sh", "4", "", snapshotResult{}, nil).Tasks[0]
	assert.Equal(t, 0, task.MaxRetries)
	assert.False(t, task.RetryOnTimeout)

	b, err := json.Marshal(task)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"max_retries":0`)
	assert.NotContains(t, string(b), "retry_on_timeout")
}

// TestBuildSubmitPayloadInlineDependencies covers how deps land on the environment
// spec: a non-empty list is set alongside the runtime channel; empty and nil omit
// the key so the payload is unchanged.
func TestBuildSubmitPayloadInlineDependencies(t *testing.T) {
	cfg := &runConfig{
		ExperimentName: "exp",
		Command:        new("x"),
		Compute:        &computeConfig{AcceleratorType: "GPU_8xH100", NumAccelerators: 8},
	}

	deps := []string{"torch==2.3.0", "--extra-index-url https://internal/pypi", "numpy"}
	spec := buildSubmitPayload(cfg, "/d/command.sh", "5", "", snapshotResult{}, deps).Environments[0].Spec
	assert.Equal(t, deps, spec.Dependencies)
	assert.Equal(t, "5", spec.EnvironmentVersion)

	// The SDK marshaler drops empty/nil slices, so no "dependencies" key is emitted.
	for _, empty := range [][]string{{}, nil} {
		spec = buildSubmitPayload(cfg, "/d/command.sh", "5", "", snapshotResult{}, empty).Environments[0].Spec
		b, err := json.Marshal(spec)
		require.NoError(t, err)
		assert.NotContains(t, string(b), "dependencies")
	}
}

func TestBuildSubmitPayloadDatabricksAIEnvironment(t *testing.T) {
	cfg := &runConfig{
		ExperimentName: "exp",
		Command:        new("x"),
		Compute:        &computeConfig{AcceleratorType: "GPU_1xA10", NumAccelerators: 1},
	}

	spec := buildSubmitPayload(cfg, "/d/command.sh", "databricks_ai_v5", "", snapshotResult{}, []string{"accelerate"}).Environments[0].Spec
	b, err := json.Marshal(spec)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"base_environment": "workspace-base-environments/databricks_ai_v5",
		"dependencies": ["accelerate"]
	}`, string(b))
}

type blockingLaunchWriter struct {
	started       chan struct{}
	release       chan struct{}
	finished      chan struct{}
	signalStarted func()
}

func (w *blockingLaunchWriter) Mkdir(ctx context.Context, name string) error { return nil }

func (w *blockingLaunchWriter) Write(ctx context.Context, name string, reader io.Reader, mode ...filer.WriteMode) error {
	w.signalStarted()
	select {
	case <-w.release:
		close(w.finished)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestStageRunArtifactsOverlapsLaunchAndSnapshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	launch := &blockingLaunchWriter{
		started:  make(chan struct{}),
		release:  make(chan struct{}),
		finished: make(chan struct{}),
	}
	launch.signalStarted = sync.OnceFunc(func() { close(launch.started) })
	snapshotStarted := make(chan struct{})
	snapshotRelease := make(chan struct{})
	done := make(chan struct {
		snap snapshotResult
		err  error
	}, 1)

	go func() {
		snap, err := stageRunArtifacts(ctx, launch, []uploadItem{{commandScriptName, []byte("cmd")}}, func(ctx context.Context) (snapshotResult, error) {
			close(snapshotStarted)
			select {
			case <-snapshotRelease:
				return snapshotResult{CodeSourcePath: "/snapshot.tar.gz"}, nil
			case <-ctx.Done():
				return snapshotResult{}, ctx.Err()
			}
		})
		done <- struct {
			snap snapshotResult
			err  error
		}{snap: snap, err: err}
	}()

	// Both branches must start before either is released, proving they overlap.
	select {
	case <-launch.started:
	case <-ctx.Done():
		t.Fatal("launch staging did not start")
	}
	select {
	case <-snapshotStarted:
	case <-ctx.Done():
		t.Fatal("snapshot staging did not overlap the launch upload")
	}
	close(launch.release)
	<-launch.finished
	select {
	case <-done:
		t.Fatal("staging returned before the snapshot completed")
	default:
	}
	close(snapshotRelease)

	result := <-done
	require.NoError(t, result.err)
	assert.Equal(t, "/snapshot.tar.gz", result.snap.CodeSourcePath)
}

func TestSubmitWorkload(t *testing.T) {
	// A workspace ID in the developer's environment would replace the test server's in the run link.
	t.Setenv("DATABRICKS_WORKSPACE_ID", "")
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	// Register before AddDefaultHandlers: the router is first-wins, so this must claim the route ahead of the default handler.
	var got jobs.SubmitRun
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 777}
	})
	var validatedToken string
	server.Handle("POST", validateConfigPath, func(req testserver.Request) any {
		var body map[string]any
		require.NoError(t, json.Unmarshal(req.Body, &body))
		runOptions := body["run_options"].(map[string]any)
		validatedToken = runOptions["idempotency_token"].(string)
		return validateConfigResponse{}
	})
	testserver.AddDefaultHandlers(server)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	runID, dashboardURL, err := submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.NoError(t, err)
	assert.Equal(t, int64(777), runID)
	assert.Equal(t, server.URL+"/jobs/runs/777?o="+strconv.Itoa(testserver.TestWorkspaceID), dashboardURL)
	assert.Equal(t, "idem-key", validatedToken)

	// The submitted payload is a native ai_runtime_task pointing at the uploaded
	// command.sh under the run's launch directory.
	assert.Equal(t, "my-run", got.RunName)
	assert.Equal(t, "idem-key", got.IdempotencyToken)
	require.Len(t, got.Environments, 1)
	require.Len(t, got.Tasks, 1)
	at := got.Tasks[0].AiRuntimeTask
	require.NotNil(t, at)
	require.Len(t, at.Deployments, 1)
	d := at.Deployments[0]
	assert.True(t, strings.HasSuffix(d.CommandPath, "/"+commandScriptName), d.CommandPath)
	assert.Contains(t, d.CommandPath, "/.air/cli_launch/")
	assert.Equal(t, jobs.ComputeSpecAcceleratorTypeGpu1xH100, d.Compute.AcceleratorType)
	assert.Equal(t, 1, d.Compute.AcceleratorCount)
	assert.Empty(t, d.Compute.ProvisionedCapacityId)
}

func TestSubmitWorkloadValidationOutcome(t *testing.T) {
	tests := []struct {
		name       string
		response   any
		wantError  string
		wantSubmit bool
		wantStderr string
	}{
		{
			name: "field error",
			response: validateConfigResponse{Errors: []configFieldError{{
				Path: "task.deployments[0].compute.accelerator_count", Message: "must be positive", Code: "INVALID_COUNT",
			}}},
			wantError: "accelerator_count: must be positive",
		},
		{
			name:       "service unavailable",
			response:   testserver.Response{StatusCode: 503, Body: map[string]string{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "try again"}},
			wantSubmit: true,
			wantStderr: "Warning: server-side config validation was unavailable; continuing with submission.\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newAirTestServer(t)
			t.Cleanup(server.Close)
			var uploads, submissions atomic.Int32
			server.Handle("POST", validateConfigPath, func(req testserver.Request) any { return tt.response })
			server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
				uploads.Add(1)
				return req.Workspace.WorkspaceFilesImportFile(req.Vars["path"], req.Body, true)
			})
			server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
				submissions.Add(1)
				return jobs.SubmitRunResponse{RunId: 777}
			})
			testserver.AddDefaultHandlers(server)

			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token", RetryTimeoutSeconds: 1})
			require.NoError(t, err)
			cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
			cfg, err := loadRunConfig(cfgPath)
			require.NoError(t, err)

			ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
			_, _, err = submitWorkload(ctx, w, cfg, cfgPath, "idem-key", false)
			if tt.wantError != "" {
				require.ErrorContains(t, err, tt.wantError)
			} else {
				require.NoError(t, err)
			}
			// Uploads overlap validation, so a rejected config may still have
			// staged artifacts; only submission is gated on validation.
			if tt.wantSubmit {
				assert.Positive(t, uploads.Load())
				assert.Equal(t, int32(1), submissions.Load())
			} else {
				assert.Zero(t, submissions.Load())
			}
			assert.Equal(t, tt.wantStderr, stderr.String())
		})
	}
}

// Validation and artifact staging must run concurrently: the validate handler
// only answers once an upload has arrived, which can't happen if staging waits
// for validation.
func TestSubmitWorkloadValidatesWhileStaging(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	uploadStarted := make(chan struct{})
	markUploadStarted := sync.OnceFunc(func() { close(uploadStarted) })
	server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
		markUploadStarted()
		return req.Workspace.WorkspaceFilesImportFile(req.Vars["path"], req.Body, true)
	})
	server.Handle("POST", validateConfigPath, func(req testserver.Request) any {
		select {
		case <-uploadStarted:
			return validateConfigResponse{}
		case <-time.After(submissionValidationTimeout / 2):
			return validateConfigResponse{Errors: []configFieldError{{Message: "staging did not overlap validation"}}}
		}
	})
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		return jobs.SubmitRunResponse{RunId: 777}
	})
	testserver.AddDefaultHandlers(server)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	runID, _, err := submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.NoError(t, err)
	assert.Equal(t, int64(777), runID)
}

// A validation failure must cancel in-flight staging and surface the validation
// error, not the cancellation. The upload handler stalls until cleanup, so
// without the cancellation submitWorkload would hit the test deadline instead.
func TestSubmitWorkloadValidationFailureCancelsStaging(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var submissions atomic.Int32
	server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
		<-release
		return req.Workspace.WorkspaceFilesImportFile(req.Vars["path"], req.Body, true)
	})
	server.Handle("POST", validateConfigPath, func(req testserver.Request) any {
		return validateConfigResponse{Errors: []configFieldError{{Path: "task.experiment", Message: "is invalid"}}}
	})
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		submissions.Add(1)
		return jobs.SubmitRunResponse{RunId: 777}
	})
	testserver.AddDefaultHandlers(server)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, _, err = submitWorkload(ctx, w, cfg, cfgPath, "idem-key", false)
	require.ErrorContains(t, err, "task.experiment: is invalid")
	require.NoError(t, ctx.Err(), "staging was not canceled by the validation failure")
	assert.Zero(t, submissions.Load())
}

func TestSubmitWorkloadStagingErrorPreventsSubmit(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	var submitCalls atomic.Int32
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		submitCalls.Add(1)
		return jobs.SubmitRunResponse{RunId: 777}
	})
	server.Handle("POST", "/api/2.0/workspace/mkdirs", func(req testserver.Request) any {
		return testserver.Response{StatusCode: 500, Body: map[string]string{"message": "mkdir failed"}}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	_, _, err = submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.Error(t, err)
	assert.ErrorContains(t, err, "failed to create launch directory")
	assert.Zero(t, submitCalls.Load())
}

// TestSubmitWorkloadHonorsOverride proves a --override reaches the actual
// runs/submit payload on a real submit, not just dry-run validation: the config
// pins num_accelerators=1, the override bumps it to 4, and the recorded request
// body must carry 4.
func TestSubmitWorkloadHonorsOverride(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	// Register before AddDefaultHandlers: the router is first-wins, so this must
	// claim the route ahead of the default jobs/runs/submit handler.
	var got jobs.SubmitRun
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 777}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cfg, err := loadRunConfigWithOverrides(t.Context(), cfgPath, []string{"compute.num_accelerators=4"})
	require.NoError(t, err)

	_, _, err = submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.NoError(t, err)

	require.Len(t, got.Tasks, 1)
	at := got.Tasks[0].AiRuntimeTask
	require.NotNil(t, at)
	require.Len(t, at.Deployments, 1)
	assert.Equal(t, 4, at.Deployments[0].Compute.AcceleratorCount)
}

func TestSubmitWorkloadSendsUnityCatalogImagePath(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	var got map[string]any
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 777}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig+`
environment:
  unity_catalog_image: main.air.training:prod
`)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	_, _, err = submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.NoError(t, err)

	tasks, ok := got["tasks"].([]any)
	require.True(t, ok)
	require.Len(t, tasks, 1)
	task, ok := tasks[0].(map[string]any)
	require.True(t, ok)
	aiRuntimeTask, ok := task["ai_runtime_task"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "main.air.training:prod", aiRuntimeTask["unity_catalog_image_path"])
}

func TestInjectContainers(t *testing.T) {
	cfg := baseRunConfig()
	cfg.Containers = []containerConfig{{Name: "inference", Ranks: []int{0, 1}, UnityCatalogImage: "main.ml.inference:v1"}}
	payload := buildSubmitPayload(cfg, "/Workspace/run/command.sh", "6", "", snapshotResult{}, nil)
	assert.Empty(t, payload.Tasks[0].AiRuntimeTask.Deployments[0].CommandPath)
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))

	err = injectContainers(body, []submittedContainer{
		{Name: "inference", CommandPath: "/Workspace/run/containers/inference/command.sh", Ranks: []int{0, 1}, UnityCatalogImagePath: "main.ml.inference:v1"},
		{Name: "dataproc", CommandPath: "/Workspace/run/containers/dataproc/command.sh", Ranks: []int{2}, UnityCatalogImagePath: "main.ml.dataproc:v1"},
	})
	require.NoError(t, err)

	task, err := aiRuntimeTaskFromSubmitBody(body)
	require.NoError(t, err)
	deployment := task["deployments"].([]any)[0].(map[string]any)
	assert.NotContains(t, deployment, "command_path")
	containers := deployment["containers"].([]any)
	require.Len(t, containers, 2)
	first := containers[0].(map[string]any)
	assert.Equal(t, "inference", first["name"])
	assert.Equal(t, "/Workspace/run/containers/inference/command.sh", first["command_path"])
	assert.Equal(t, "main.ml.inference:v1", first["unity_catalog_image_path"])
	assert.Equal(t, []any{0, 1}, first["ranks"])
	assert.NotContains(t, first, "environment_variables")
}

func TestSubmitWorkloadSendsContainerCommandsWithoutDeploymentCommand(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	var got map[string]any
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 777}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	cfgPath := writeConfigFile(t, "run.yaml", `experiment_name: container-run
compute:
  accelerator_type: GPU_1xA10
  num_accelerators: 2
containers:
  - name: inference
    ranks: [0]
    unity_catalog_image: main.ml.inference:v1
    command: python infer.py
  - name: trainer
    ranks: [1]
    unity_catalog_image: main.ml.trainer:v1
    command: python train.py
`)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)
	_, _, err = submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.NoError(t, err)

	aiRuntimeTask, err := aiRuntimeTaskFromSubmitBody(got)
	require.NoError(t, err)
	deployments := aiRuntimeTask["deployments"].([]any)
	require.Len(t, deployments, 1)
	deployment := deployments[0].(map[string]any)
	assert.NotContains(t, deployment, "command_path")
	containers := deployment["containers"].([]any)
	require.Len(t, containers, 2)
	for i, name := range []string{"inference", "trainer"} {
		container := containers[i].(map[string]any)
		assert.Equal(t, name, container["name"])
		assert.True(t, strings.HasSuffix(container["command_path"].(string), "/containers/"+name+"/command.sh"))
	}
}

// An unresolved workspace ID yields a link without ?o=, looked up before the run is created.
func TestSubmitWorkloadWithoutWorkspaceID(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	// Register before AddDefaultHandlers: the router is first-wins, so these must claim the routes ahead of the default handlers.
	var workspaceIDLookups, lookupsBeforeSubmit atomic.Int32
	server.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(req testserver.Request) any {
		// The workspace ID lookup is the /Me call without attributes; answering it
		// without the X-Databricks-Org-Id header makes the lookup fail.
		if req.URL.Query().Get("attributes") == "" {
			workspaceIDLookups.Add(1)
		}
		return req.Workspace.MeUser(req.Token)
	})
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		lookupsBeforeSubmit.Store(workspaceIDLookups.Load())
		return jobs.SubmitRunResponse{RunId: 777}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	// The test server's host metadata supplies a workspace ID; drop it to force the lookup.
	w.Config.WorkspaceID = ""

	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	cfg, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	runID, runURL, err := submitWorkload(t.Context(), w, cfg, cfgPath, "idem-key", false)
	require.NoError(t, err)
	assert.Equal(t, int64(777), runID)
	assert.Equal(t, server.URL+"/jobs/runs/777", runURL)
	assert.Equal(t, int32(1), lookupsBeforeSubmit.Load(), "the workspace ID must be resolved before the run is created")
	assert.Equal(t, int32(1), workspaceIDLookups.Load())
}

// A working-tree code_source is packaged into a tarball, uploaded via libs/filer,
// and its remote code_source_path attached to the submitted task.
func TestSubmitWorkloadWithCodeSource(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	// Register before AddDefaultHandlers: the router is first-wins, so this must claim the route ahead of the default handler.
	var got jobs.SubmitRun
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 555}
	})
	var meCalls atomic.Int32
	server.Handle("GET", "/api/2.0/identity/me", func(req testserver.Request) any {
		meCalls.Add(1)
		return req.Workspace.IdentityMe(req.Token)
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	// A plain working-tree directory: packaging is plain-tar.
	repo := filepath.Join(t.TempDir(), "src")
	writeRepoFile(t, repo, "train.py", "print()")

	cfg := minimalConfig + `
code_source:
  type: snapshot
  snapshot:
    root_path: ` + repo + `
`
	cfgPath := writeConfigFile(t, "run.yaml", cfg)
	loaded, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	// The upload path logs via cmdio; the real `air run` context carries it.
	ctx := cmdio.MockDiscard(t.Context())
	_, _, err = submitWorkload(ctx, w, loaded, cfgPath, "idem", false)
	require.NoError(t, err)

	at := got.Tasks[0].AiRuntimeTask
	// The tarball is uploaded to the artifact .internal dir and code_source_path
	// rewritten to it.
	assert.Contains(t, at.CodeSourcePath, "/.air/repo_snapshots/.internal/")
	assert.True(t, strings.HasSuffix(at.CodeSourcePath, ".tar.gz"), at.CodeSourcePath)
	assert.Equal(t, int32(1), meCalls.Load(), "code-source submission should resolve the workspace base once")
}

// A git-pinned code_source is git-archived at the commit, uploaded via libs/filer,
// and its remote code_source_path attached to the submitted task.
func TestSubmitWorkloadWithGitPinnedCodeSource(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	var got jobs.SubmitRun
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 555}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	// A git repo committed at HEAD, referenced by commit so packaging is git_archive.
	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "print()")
	sha := commitAll(t, repo, "init")

	cfg := minimalConfig + `
code_source:
  type: snapshot
  snapshot:
    root_path: ` + repo + `
    git:
      commit: ` + sha + `
`
	cfgPath := writeConfigFile(t, "run.yaml", cfg)
	loaded, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	ctx := cmdio.MockDiscard(t.Context())
	_, _, err = submitWorkload(ctx, w, loaded, cfgPath, "idem", false)
	require.NoError(t, err)

	at := got.Tasks[0].AiRuntimeTask
	assert.Contains(t, at.CodeSourcePath, "/.air/repo_snapshots/.internal/")
	assert.True(t, strings.HasSuffix(at.CodeSourcePath, ".tar.gz"), at.CodeSourcePath)
}

// testSidecarStore builds a workspace filer + base path standing in for the run's
// launch dir, where uploadSnapshot writes git provenance sidecars.
func testSidecarStore(t *testing.T, w *databricks.WorkspaceClient) (filer.Filer, string) {
	t.Helper()
	base := "/Workspace/Users/tester@databricks.com/.air/cli_launch/test"
	f, err := filer.NewWorkspaceFilesClient(w, base)
	require.NoError(t, err)
	return f, base
}

const testSnapshotArtifactPath = "/Workspace/Users/tester@databricks.com/.air/repo_snapshots"

// A plain-tar (working-tree) snapshot is content-addressed by its file fingerprint
// (working-tree metadata): submitting the same unchanged tree twice reuses the already-uploaded
// tarball and skips the second upload, resolving to the identical remote path.
func TestSubmitWorkloadPlainTarContentAddressed(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		return jobs.SubmitRunResponse{RunId: 555}
	})
	// Count snapshot import-file calls, preserving fake-workspace persistence so the
	// second submit's existence Stat sees the first upload. A count (not a set keyed by
	// path) is what proves the skip: both submits resolve to the same content-addressed
	// name, so a set could not tell a skipped second submit from one that re-uploaded to
	// that same path.
	snapshotUploads := 0
	server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
		p := req.Vars["path"]
		if strings.Contains(p, "/.air/repo_snapshots/") {
			snapshotUploads++
		}
		return req.Workspace.WorkspaceFilesImportFile(p, req.Body, req.URL.Query().Get("overwrite") == "true")
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	// A plain working-tree directory named "src": the old code named the tarball
	// after the dir alone (src.tar.gz), so any two submissions collided.
	repo := filepath.Join(t.TempDir(), "src")
	writeRepoFile(t, repo, "train.py", "print()")

	cfg := minimalConfig + `
code_source:
  type: snapshot
  snapshot:
    root_path: ` + repo + `
`
	cfgPath := writeConfigFile(t, "run.yaml", cfg)
	loaded, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	ctx := cmdio.MockDiscard(t.Context())
	sidecarStore, sidecarBase := testSidecarStore(t, w)
	first, err := uploadSnapshot(ctx, w, loaded.CodeSource.Snapshot, cfgPath, testSnapshotArtifactPath, sidecarStore, sidecarBase)
	require.NoError(t, err)
	require.NotZero(t, snapshotUploads, "first submit should upload the tarball")
	afterFirst := snapshotUploads
	second, err := uploadSnapshot(ctx, w, loaded.CodeSource.Snapshot, cfgPath, testSnapshotArtifactPath, sidecarStore, sidecarBase)
	require.NoError(t, err)

	// Content-addressed name: not the bare dir, but a 16-hex-char fingerprint.
	base := path.Base(first.CodeSourcePath)
	assert.NotEqual(t, "src.tar.gz", base, "plain-tar name must be content-addressed, not the bare dir name")
	assert.Regexp(t, `^src_[0-9a-f]{16}\.tar\.gz$`, base)

	// Same unchanged tree → identical remote path, and the second submit moved no bytes:
	// zero new import-file calls (a real skip), not a re-upload to the same name.
	assert.Equal(t, first.CodeSourcePath, second.CodeSourcePath)
	assert.Equal(t, afterFirst, snapshotUploads, "unchanged plain_tar should skip the second upload")
	require.NotNil(t, first.SizeBytes)
	assert.Positive(t, *first.SizeBytes)
	assert.Nil(t, second.SizeBytes)
	assert.Equal(t, new(false), second.UsesGit)
	assert.Equal(t, new(modePlainTar), first.PackagingMode)
	assert.Equal(t, first.PackagingMode, second.PackagingMode)
	assert.NotNil(t, first.PackagingDurationMs)
	assert.NotNil(t, first.UploadDurationMs)
	assert.Equal(t, new(int64(0)), second.PackagingDurationMs)
	assert.Equal(t, new(int64(0)), second.UploadDurationMs)
}

// A git_archive snapshot is content-addressed by (commit, include_paths): submitting
// the same commit twice reuses the already-uploaded tarball and skips the second
// upload (cache hit), while resolving to the identical remote path.
func TestSubmitWorkloadGitArchiveCaching(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		return jobs.SubmitRunResponse{RunId: 555}
	})
	// Track which snapshot tarballs get uploaded, preserving fake-workspace
	// persistence so the second submit's cache-existence Stat sees the first upload.
	// Dedupe by path: the filer mkdirs-and-retries the import on a missing
	// parent dir, so one logical upload can hit this route more than once.
	uploaded := map[string]bool{}
	server.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
		p := req.Vars["path"]
		if strings.Contains(p, "/.air/repo_snapshots/") {
			uploaded[p] = true
		}
		return req.Workspace.WorkspaceFilesImportFile(p, req.Body, req.URL.Query().Get("overwrite") == "true")
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "print()")
	sha := commitAll(t, repo, "init")

	cfg := minimalConfig + `
code_source:
  type: snapshot
  snapshot:
    root_path: ` + repo + `
    git:
      commit: ` + sha + `
`
	cfgPath := writeConfigFile(t, "run.yaml", cfg)
	loaded, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	ctx := cmdio.MockDiscard(t.Context())
	sidecarStore, sidecarBase := testSidecarStore(t, w)
	first, err := uploadSnapshot(ctx, w, loaded.CodeSource.Snapshot, cfgPath, testSnapshotArtifactPath, sidecarStore, sidecarBase)
	require.NoError(t, err)
	second, err := uploadSnapshot(ctx, w, loaded.CodeSource.Snapshot, cfgPath, testSnapshotArtifactPath, sidecarStore, sidecarBase)
	require.NoError(t, err)

	// Same pinned commit → identical content-addressed remote path, uploaded once
	// (the second submit is a cache hit and moves no bytes).
	assert.Equal(t, first.CodeSourcePath, second.CodeSourcePath)
	assert.Len(t, uploaded, 1, "git_archive cache hit should skip the second upload")
	require.NotNil(t, first.SizeBytes)
	assert.Positive(t, *first.SizeBytes)
	assert.Nil(t, second.SizeBytes)
	assert.Equal(t, new(true), second.UsesGit)
	assert.Equal(t, new(modeGitArchive), first.PackagingMode)
	assert.Equal(t, first.PackagingMode, second.PackagingMode)
	assert.NotNil(t, first.PackagingDurationMs)
	assert.NotNil(t, first.UploadDurationMs)
	assert.Equal(t, new(int64(0)), second.PackagingDurationMs)
	assert.Equal(t, new(int64(0)), second.UploadDurationMs)
}

// When enabled, a code source uploads provenance sidecars (git_state.json and
// git_diff.patch when the tree is dirty) next to the run's launch directory.
// This path is paused to avoid dirty-state query and WSFS write latency.
func TestSubmitWorkloadSkipsProvenanceSidecars(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		return jobs.SubmitRunResponse{RunId: 555}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	// Commit, then dirty the tree to cover the previously active sidecar path.
	repo := newTestRepo(t)
	writeRepoFile(t, repo, "train.py", "print()")
	commitAll(t, repo, "init")
	writeRepoFile(t, repo, "train.py", "print('dirty')")

	cfg := minimalConfig + `
code_source:
  type: snapshot
  snapshot:
    root_path: ` + repo + `
`
	cfgPath := writeConfigFile(t, "run.yaml", cfg)
	loaded, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	ctx := cmdio.MockDiscard(t.Context())
	sidecarStore, sidecarBase := testSidecarStore(t, w)
	snap, err := uploadSnapshot(ctx, w, loaded.CodeSource.Snapshot, cfgPath, testSnapshotArtifactPath, sidecarStore, sidecarBase)
	require.NoError(t, err)

	assert.Empty(t, snap.GitStatePath)
	assert.Empty(t, snap.GitDiffPath)
	assert.Equal(t, new(true), snap.UsesGit)
	assert.Equal(t, new(modePlainTar), snap.PackagingMode)

	_, err = sidecarStore.Read(ctx, gitStateName)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	_, err = sidecarStore.Read(ctx, gitDiffName)
	assert.ErrorIs(t, err, fs.ErrNotExist)
}

// remote_volume uploads the snapshot to a UC Volume: snapshotUploadFiler routes
// /Volumes destinations to a Files API filer, so code_source_path lands under the Volume path.
func TestSubmitWorkloadWithRemoteVolumeCodeSource(t *testing.T) {
	server := newAirTestServer(t)
	t.Cleanup(server.Close)

	var got jobs.SubmitRun
	server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
		require.NoError(t, json.Unmarshal(req.Body, &got))
		return jobs.SubmitRunResponse{RunId: 555}
	})
	// Stub the UC Volume file write: the fake server's default handler 404s when the
	// parent dir is absent (no auto-mkdir), so accept the PUT to exercise the Volume
	// upload route. This asserts we route to /api/2.0/fs/files/Volumes/... at all.
	server.Handle("PUT", "/api/2.0/fs/files/Volumes/{path...}", func(req testserver.Request) any {
		return testserver.Response{StatusCode: 204}
	})
	stubValidateConfig(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)

	repo := filepath.Join(t.TempDir(), "src")
	writeRepoFile(t, repo, "train.py", "print()")

	cfg := minimalConfig + `
code_source:
  type: snapshot
  snapshot:
    root_path: ` + repo + `
    remote_volume: /Volumes/main/default/code
`
	cfgPath := writeConfigFile(t, "run.yaml", cfg)
	loaded, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	ctx := cmdio.MockDiscard(t.Context())
	_, _, err = submitWorkload(ctx, w, loaded, cfgPath, "idem", false)
	require.NoError(t, err)

	at := got.Tasks[0].AiRuntimeTask
	assert.Contains(t, at.CodeSourcePath, "/Volumes/main/default/code/.internal/")
	assert.True(t, strings.HasSuffix(at.CodeSourcePath, ".tar.gz"), at.CodeSourcePath)
}

func TestSubmitWorkloadGuards(t *testing.T) {
	cfgPath := writeConfigFile(t, "run.yaml", minimalConfig)
	base, err := loadRunConfig(cfgPath)
	require.NoError(t, err)

	t.Run("unresolvable usage_policy_name blocks submission", func(t *testing.T) {
		// An empty policy list makes the name unresolvable.
		server := newAirTestServer(t)
		t.Cleanup(server.Close)
		var submissions atomic.Int32
		server.Handle("GET", "/api/2.0/serverless-policies", func(req testserver.Request) any {
			return usagepolicy.ListResponse{}
		})
		server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
			submissions.Add(1)
			return jobs.SubmitRunResponse{RunId: 777}
		})
		stubValidateConfig(server)
		testserver.AddDefaultHandlers(server)
		pw, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
		require.NoError(t, err)

		cfg := *base
		cfg.UsagePolicyName = new("nope")
		_, _, err = submitWorkload(t.Context(), pw, &cfg, cfgPath, "", false)
		require.ErrorContains(t, err, `no usage policy named "nope"`)
		assert.Zero(t, submissions.Load())
	})

	t.Run("validation field errors take precedence over usage policy errors", func(t *testing.T) {
		server := newAirTestServer(t)
		t.Cleanup(server.Close)
		var policyLookups atomic.Int32
		server.Handle("GET", "/api/2.0/serverless-policies", func(req testserver.Request) any {
			policyLookups.Add(1)
			return usagepolicy.ListResponse{}
		})
		server.Handle("POST", validateConfigPath, func(req testserver.Request) any {
			return validateConfigResponse{Errors: []configFieldError{{Path: "task.experiment", Message: "is invalid"}}}
		})
		testserver.AddDefaultHandlers(server)
		pw, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
		require.NoError(t, err)

		cfg := *base
		cfg.UsagePolicyName = new("nope")
		_, _, err = submitWorkload(t.Context(), pw, &cfg, cfgPath, "", false)
		require.ErrorContains(t, err, "task.experiment: is invalid")
		assert.Zero(t, policyLookups.Load())
	})
}

// The resolved policy id must reach the submit payload, by literal id and by name.
func TestSubmitWorkloadSendsUsagePolicy(t *testing.T) {
	const policyID = "12345678-90ab-cdef-1234-567890abcdef"

	setup := func(t *testing.T) (*databricks.WorkspaceClient, *jobs.SubmitRun) {
		server := newAirTestServer(t)
		t.Cleanup(server.Close)

		got := &jobs.SubmitRun{}
		server.Handle("POST", "/api/2.2/jobs/runs/submit", func(req testserver.Request) any {
			require.NoError(t, json.Unmarshal(req.Body, got))
			return jobs.SubmitRunResponse{RunId: 1}
		})
		server.Handle("GET", "/api/2.0/serverless-policies", func(req testserver.Request) any {
			return usagepolicy.ListResponse{Policies: []usagepolicy.Policy{{PolicyID: policyID, PolicyName: "team-a"}}}
		})
		stubValidateConfig(server)
		testserver.AddDefaultHandlers(server)
		w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
		require.NoError(t, err)
		return w, got
	}

	t.Run("literal id", func(t *testing.T) {
		w, got := setup(t)
		cfgPath := writeConfigFile(t, "run.yaml", minimalConfig+"usage_policy_id: "+policyID+"\n")
		cfg, err := loadRunConfig(cfgPath)
		require.NoError(t, err)

		_, _, err = submitWorkload(cmdio.MockDiscard(t.Context()), w, cfg, cfgPath, "idem", false)
		require.NoError(t, err)
		assert.Equal(t, policyID, got.BudgetPolicyId)
	})

	t.Run("resolved from name", func(t *testing.T) {
		w, got := setup(t)
		cfgPath := writeConfigFile(t, "run.yaml", minimalConfig+"usage_policy_name: team-a\n")
		cfg, err := loadRunConfig(cfgPath)
		require.NoError(t, err)

		_, _, err = submitWorkload(cmdio.MockDiscard(t.Context()), w, cfg, cfgPath, "idem", false)
		require.NoError(t, err)
		assert.Equal(t, policyID, got.BudgetPolicyId)
	})
}

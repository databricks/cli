package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// modelVersionsJSON lists the versions of the test model: 4 is the newest READY one.
const modelVersionsJSON = `{"model_versions": [
	{"version": 2, "status": "READY"},
	{"version": 5, "status": "PENDING_REGISTRATION"},
	{"version": 4, "status": "READY"}
]}`

// fakeServing serves the test model's versions, as Unity Catalog lists them, each
// version's MLmodel through the Files API, and the serving endpoints API from
// endpoints. It counts the version listings.
type fakeServing struct {
	endpoints *fakeEndpoints
	mlmodel   string
	// versions is the version listing, modelVersionsJSON unless a test sets one;
	// modelMissing makes the model not exist.
	versions string
	// versionStatus is the status a version's lookup reports, READY unless set;
	// versionMissing makes the version not exist.
	versionStatus map[string]string
	// timesOut names a request, as its method and a part of its path, that is
	// answered as a gateway does when the API behind it doesn't answer in time: 504,
	// with no message.
	timesOut string
	mu       sync.Mutex
	listings int
}

// versionMissing is a versionStatus for a version that doesn't exist.
const versionMissing = "missing"

// modelMissing is a version listing for a model that doesn't exist.
const modelMissing = "missing"

// modelMissingNoMessage is modelMissing answered without a message.
const modelMissingNoMessage = "missing, no message"

func (f *fakeServing) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if method, path, ok := strings.Cut(f.timesOut, " "); ok && r.Method == method && strings.Contains(r.URL.Path, path) {
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error_code": "DEADLINE_EXCEEDED", "message": ""}`))
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/versions"):
		f.mu.Lock()
		f.listings++
		f.mu.Unlock()
		versions := f.versions
		switch versions {
		case modelMissing:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "Routine or Model 'main.models.qwen' does not exist."}`))
			return
		case modelMissingNoMessage:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": ""}`))
			return
		case "":
			versions = modelVersionsJSON
		}
		_, _ = w.Write([]byte(versions))
	case strings.Contains(r.URL.Path, "/unity-catalog/models/main.models.qwen/versions/"):
		version := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		status := f.versionStatus[version]
		switch status {
		case versionMissing:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "Model version does not exist."}`))
			return
		case "":
			status = "READY"
		}
		_, _ = fmt.Fprintf(w, `{"version": %s, "status": %q}`, version, status)
	case strings.HasPrefix(r.URL.Path, "/api/2.0/fs/files/Models/main/models/qwen/") && strings.HasSuffix(r.URL.Path, "/MLmodel") && f.mlmodel != "":
		_, _ = w.Write([]byte(f.mlmodel))
	case strings.HasPrefix(r.URL.Path, "/api/2.0/fs/files/"):
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error_code": "NOT_FOUND", "message": "The file being accessed is not found."}`))
	default:
		f.endpoints.ServeHTTP(w, r)
	}
}

// serveServer serves versions of the test model whose MLmodel is mlmodel, and the
// serving endpoints API from endpoints.
func serveServer(t *testing.T, endpoints *fakeEndpoints, mlmodel string) (*httptest.Server, *fakeServing) {
	t.Helper()
	fake := &fakeServing{endpoints: endpoints, mlmodel: mlmodel}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return srv, fake
}

// runServeCmd runs `air serve` on config with the given flags.
func runServeCmd(t *testing.T, out flags.Output, buf *bytes.Buffer, srvURL, config string, flagValues ...string) error {
	t.Helper()
	flagValues = append([]string{"file", writeConfigFile(t, "serve.yaml", config)}, flagValues...)
	return runModelCmd(t, newServeCommand(), out, buf, srvURL, flagValues...)
}

func serveJSON(t *testing.T, buf *bytes.Buffer) serveResult {
	t.Helper()
	var got struct {
		Data serveResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	return got.Data
}

func TestServeNewestReadyVersionOfACommand(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	assert.Equal(t, serveResult{
		Status:       "READY",
		UCModel:      "main.models.qwen",
		ModelVersion: "4",
		Endpoint:     "qwen-chat",
		EndpointURL:  srv.URL + "/serving-endpoints/qwen-chat/invocations",
	}, serveJSON(t, &buf))
	assert.Equal(t, []string{"create"}, endpoints.writes)
	served := endpoints.endpoint.Config.ServedEntities[0]
	assert.Equal(t, "4", served.EntityVersion)
	assert.Equal(t, "GPU_MEDIUM", served.WorkloadType)
	assert.Equal(t, 4, served.MinProvisionedConcurrency)
	assert.Equal(t, 4, served.MaxProvisionedConcurrency)
	// scale_to_zero_enabled: false is sent, not left to the server's default, and the
	// scale goes as a concurrency range instead of a workload size.
	require.Len(t, endpoints.rawWrites, 1)
	assert.Contains(t, endpoints.rawWrites[0], `"scale_to_zero_enabled":false`)
	assert.NotContains(t, endpoints.rawWrites[0], "workload_size")
	assert.NotContains(t, endpoints.rawWrites[0], "environment_vars")
}

func TestServeText(t *testing.T) {
	srv, _ := serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	out := buf.String()
	assert.Contains(t, out, "Serving version 4, the newest READY version of main.models.qwen.")
	assert.Contains(t, out, "Serving version 4 of main.models.qwen on endpoint qwen-chat")
	assert.Contains(t, out, "Endpoint qwen-chat serves version 4 of main.models.qwen.\nQuery it at: "+srv.URL+"/serving-endpoints/qwen-chat/invocations\n")
	// Creating an endpoint replaces nothing.
	assert.NotContains(t, out, "Warning: updating endpoint")
}

func TestServeWarnsBeforeReplacingAnEndpointsConfiguration(t *testing.T) {
	existing := endpointServing(resizedEntity("2"), readyState)
	existing.Config.ServedEntities[0].EnvironmentVars = map[string]string{"MODE": "fast", "HF_TOKEN": "{{secrets/serving/hf}}"}
	endpoints := newFakeEndpoints(t, existing)
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	assert.Contains(t, buf.String(), "Warning: updating endpoint qwen-chat replaces its configuration instead of merging into it. It will serve only version 4 of main.models.qwen, on the compute it has now, and its environment variables HF_TOKEN, MODE are removed.")
	// Values can reference secrets.
	assert.NotContains(t, buf.String(), "secrets/serving/hf")
	assert.Equal(t, []string{"update"}, endpoints.writes)
	// The config names no compute, so the update carries the endpoint's own.
	assert.Equal(t, []observedEntity{observe(resizedEntity("4"))}, endpoints.endpoint.Config.ServedEntities)

	// A config that names compute says so, and replaces the endpoint's.
	endpoints = newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	srv, _ = serveServer(t, endpoints, commandMLmodel)
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, gpuServeConfig, "watch", "true", "override", "compute.gpu.min_replicas=2"))
	assert.Contains(t, buf.String(), "It will serve only version 3 of main.models.qwen, on the config's compute, with no environment variables.")
}

// engine.command starts the model server in place of the registered command, until
// air serve runs without it.
func TestServeStartsTheConfigsCommand(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, commandServeConfig, "watch", "true"))
	assert.Contains(t, buf.String(), "Serving version 4 of main.models.qwen on endpoint qwen-chat, started by engine.command in place of the command it was registered with")
	require.Len(t, endpoints.rawWrites, 1)
	assert.Contains(t, endpoints.rawWrites[0], `"environment_vars":{"DATABRICKS_SERVING_CUSTOM_ENTRYPOINT_OVERRIDE":"python serve.py --context 4096"}`)

	// The endpoint already starts that command, so it isn't updated.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, commandServeConfig, "watch", "true"))
	assert.Equal(t, []string{"create"}, endpoints.writes)

	// Another command replaces it.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, commandServeConfig, "watch", "true", "override", "engine.command=python serve.py --context 8192"))
	assert.Contains(t, buf.String(), "It will serve only version 4 of main.models.qwen, on the compute it has now, started by engine.command, with no other environment variables.")
	assert.Equal(t, []string{"create", "update"}, endpoints.writes)
	assert.Equal(t, map[string]string{commandOverrideEnvVar: "python serve.py --context 8192"}, endpoints.endpoint.Config.ServedEntities[0].EnvironmentVars)

	// Without engine, the endpoint starts the registered command again, which the
	// warning says instead of naming the variable that carried the other one.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	assert.Contains(t, buf.String(), "It will serve only version 4 of main.models.qwen, on the compute it has now, started as it was registered, not by the command the endpoint has now, with no environment variables.")
	assert.NotContains(t, buf.String(), commandOverrideEnvVar)
	assert.Equal(t, []string{"create", "update", "update"}, endpoints.writes)
	assert.Empty(t, endpoints.endpoint.Config.ServedEntities[0].EnvironmentVars)
}

// The endpoint's other environment variables are removed with a command too.
func TestServeWarnsAboutOtherEnvironmentVariablesWithACommand(t *testing.T) {
	existing := endpointServing(resizedEntity("2"), readyState)
	existing.Config.ServedEntities[0].EnvironmentVars = map[string]string{"MODE": "fast", commandOverrideEnvVar: "python old.py"}
	endpoints := newFakeEndpoints(t, existing)
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, commandServeConfig, "watch", "true"))
	assert.Contains(t, buf.String(), "It will serve only version 4 of main.models.qwen, on the compute it has now, started by engine.command, and its other environment variables MODE are removed.")
	assert.Equal(t, map[string]string{commandOverrideEnvVar: "python serve.py --context 4096"}, endpoints.endpoint.Config.ServedEntities[0].EnvironmentVars)
}

// A workspace that doesn't replace a registered command leaves the command out
// without an error, which air serve reports instead of an endpoint someone changed.
func TestServeReportsACommandTheWorkspaceLeftOut(t *testing.T) {
	const wantErr = "endpoint qwen-chat took version 4 of main.models.qwen without engine.command: Model Serving left the command out"
	tests := []struct {
		name     string
		existing *servingEndpoint
		failure  string
		watch    string
	}{
		{
			name:  "a new endpoint",
			watch: "false",
		},
		{
			name:  "a new endpoint, watched",
			watch: "true",
		},
		{
			// The endpoint already starts the registered command, so what it took is
			// what it had.
			name:     "an endpoint that serves the version as registered",
			existing: endpointServing(resizedEntity("4"), readyState),
			watch:    "false",
		},
		{
			// As a real endpoint reports an update: what it took is in its pending
			// config, and its current config still has the version it served.
			name:     "an endpoint that serves another version",
			existing: endpointServing(resizedEntity("2"), readyState),
			failure:  "Model server crashed before it became ready (exit code 3).",
			watch:    "false",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoints := newFakeEndpoints(t, tt.existing)
			endpoints.dropsVars = true
			endpoints.failure = tt.failure
			srv, _ := serveServer(t, endpoints, commandMLmodel)

			var buf bytes.Buffer
			err := runServeCmd(t, flags.OutputText, &buf, srv.URL, commandServeConfig, "watch", tt.watch)
			assert.ErrorContains(t, err, wantErr)
			assert.NotContains(t, err.Error(), "To try again")
			assert.Len(t, endpoints.writes, 1)
		})
	}
}

func TestServeRefusesACommandForADedicatedCheckpoint(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, dedicatedMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputText, &buf, srv.URL, commandServeConfig, "watch", "true")
	assert.ErrorContains(t, err, "engine.command can't be set: version 4 of main.models.qwen wasn't registered with a command, so there is none to replace; leave engine out")
	assert.Empty(t, endpoints.writes)
}

func TestServeWarnsOnStderrInJSONMode(t *testing.T) {
	endpoints := newFakeEndpoints(t, endpointServing(resizedEntity("2"), readyState))
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	cmd := withOutput(newServeCommand(), flags.OutputJSON)
	require.NoError(t, cmd.Flags().Set("file", writeConfigFile(t, "serve.yaml", minimalServeConfig)))
	require.NoError(t, cmd.Flags().Set("watch", "true"))
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL)))
	cmd.SetOut(&stdout)
	require.NoError(t, cmd.RunE(cmd, nil))

	assert.Contains(t, stderr.String(), "Warning: updating endpoint qwen-chat replaces its configuration")
	assert.NotContains(t, stdout.String(), "Warning")
	assert.Equal(t, "READY", serveJSON(t, &stdout).Status)
}

func TestServeSaysItWaitsBehindAnotherUpdateOnStderrInJSONMode(t *testing.T) {
	existing := endpointServing(resizedEntity("1"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(resizedEntity("2"))}}
	endpoints := newFakeEndpoints(t, existing)
	// The other update ends by the first poll of the wait.
	endpoints.readyAfterGets = 2
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	cmd := withOutput(newServeCommand(), flags.OutputJSON)
	require.NoError(t, cmd.Flags().Set("file", writeConfigFile(t, "serve.yaml", minimalServeConfig)))
	require.NoError(t, cmd.Flags().Set("watch", "true"))
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL)))
	cmd.SetOut(&stdout)
	require.NoError(t, cmd.RunE(cmd, nil))

	assert.Contains(t, stderr.String(), "Endpoint qwen-chat is being updated to serve version 2 of main.models.qwen. An endpoint takes one update at a time, so air serve waits for that one to end")
	assert.NotContains(t, stdout.String(), "waits for that one")
	assert.Equal(t, "READY", serveJSON(t, &stdout).Status)
	assert.Equal(t, []string{"update"}, endpoints.writes)
}

// A serve --watch that waits for the endpoint prints a line about the wait on stderr
// for each interval, and stdout keeps its envelope.
func TestServeWaitLogsProgressOnNonTerminalStderrInJSONMode(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	// The endpoint is created still updating, and is ready on the third read, so the
	// first two reads see it updating. Its ready state carries a control character,
	// which the line leaves out.
	endpoints := newFakeEndpoints(t, nil)
	endpoints.finalState = serving.EndpointState{Ready: "NOT_READY\x07", ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	endpoints.readyAfterGets = 3
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	require.NoError(t, runModelCmdIn(t, ctx, newServeCommand(), flags.OutputJSON, &stdout, srv.URL,
		"file", writeConfigFile(t, "serve.yaml", minimalServeConfig), "watch", "true"))

	lines := progressLines(stderr.String())
	require.GreaterOrEqual(t, len(lines), 2, "stderr: %s", stderr.String())
	assert.Contains(t, stderr.String(), "Waiting for endpoint qwen-chat (NOT_READY, IN_PROGRESS), ")
	assert.NotContains(t, stderr.String(), "\x07")
	assert.NotContains(t, stderr.String(), "…")
	assert.Equal(t, "READY", serveJSON(t, &stdout).Status)
}

// A serve without --watch that waits behind another update prints lines about the
// wait on stderr in text mode too, and stdout keeps the text it always printed.
func TestServeWaitLogsProgressOnNonTerminalStderrInTextMode(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	existing := endpointServing(resizedEntity("1"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(resizedEntity("2"))}}
	endpoints := newFakeEndpoints(t, existing)
	// The other update ends on the third read, so two reads see it in progress.
	endpoints.readyAfterGets = 3
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	require.NoError(t, runModelCmdIn(t, ctx, newServeCommand(), flags.OutputText, &stdout, srv.URL,
		"file", writeConfigFile(t, "serve.yaml", minimalServeConfig)))

	assert.Contains(t, stderr.String(), "is being updated to serve version 2 of main.models.qwen. An endpoint takes one update at a time")
	lines := progressLines(stderr.String())
	require.GreaterOrEqual(t, len(lines), 2, "stderr: %s", stderr.String())
	assert.Contains(t, stderr.String(), "Waiting for endpoint qwen-chat (READY, IN_PROGRESS), ")
	assert.NotContains(t, stdout.String(), "so far")
	assert.Contains(t, stdout.String(), "Endpoint qwen-chat is updating to serve version 4 of main.models.qwen")
	assert.Equal(t, []string{"update"}, endpoints.writes)
}

func TestServeRefusesAGivenVersionThatIsNotReady(t *testing.T) {
	tests := []struct {
		name    string
		status  string
		wantErr string
	}{
		{
			name:    "still registering",
			status:  "PENDING_REGISTRATION",
			wantErr: "version 5 of main.models.qwen is PENDING_REGISTRATION, not READY, so it can't be served; register one with databricks air models register, or leave out model_version",
		},
		{
			name:    "failed registration",
			status:  "FAILED_REGISTRATION",
			wantErr: "version 5 of main.models.qwen is FAILED_REGISTRATION, not READY",
		},
		{
			name:    "missing",
			status:  versionMissing,
			wantErr: "version 5 of main.models.qwen doesn't exist; register one with databricks air models register",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoints := newFakeEndpoints(t, nil)
			srv, fake := serveServer(t, endpoints, commandMLmodel)
			fake.versionStatus = map[string]string{"5": tt.status}

			var buf bytes.Buffer
			err := runModelCmd(t, newServeCommand(), flags.OutputJSON, &buf, srv.URL,
				"uc-model", "main.models.qwen", "endpoint-name", "qwen-chat", "model-version", "5")
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INVALID_ARGS", got.Error.Code)
			assert.Contains(t, got.Error.Message, tt.wantErr)
			assert.Empty(t, endpoints.writes)
		})
	}
}

func TestServeWithoutWatchReturnsWhileTheEndpointUpdates(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig))
	got := serveJSON(t, &buf)
	assert.Equal(t, "UPDATING", got.Status)
	assert.Equal(t, "4", got.ModelVersion)
	assert.Equal(t, []string{"create"}, endpoints.writes)

	srv, _ = serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig))
	assert.Contains(t, buf.String(), "Endpoint qwen-chat is updating to serve version 4 of main.models.qwen, at "+srv.URL+"/serving-endpoints/qwen-chat/invocations once it's ready. To wait for it, run:\n  databricks air serve -f ")
	assert.Contains(t, buf.String(), " --model-version 4 --watch\n")
}

func TestServeTimesOutWhileTheEndpointUpdates(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true", "timeout", "1s")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Contains(t, got.Error.Message, "air serve timed out while serving on endpoint qwen-chat. Any update it started keeps going; to continue, run:\n  databricks air serve -f ")
	// The timeout that ran out isn't repeated: it would run out again.
	assert.Contains(t, got.Error.Message, " --model-version 4 --watch --timeout 1h0m0s -o json")
	assert.Equal(t, []string{"create"}, endpoints.writes)
}

// ownUpdateEndpoint is the endpoint in the middle of air serve's update to version 4.
// Its pending served entity is named name, in state, and the update started at
// startMillis (0 when the server sends no start). The current config is version 4 too,
// so the wait accepts the endpoint once the update is done.
func ownUpdateEndpoint(name string, state serving.ServedModelState, startMillis int64) *servingEndpoint {
	existing := endpointServing(fixedReplicaEntity("4"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	// The current config serves the version under another name, as a version that was
	// served before does not collide with the pending one.
	existing.Config.ServedEntities[0].Name = "qwen-old"
	pending := observe(fixedReplicaEntity("4"))
	pending.Name = name
	pending.State = &state
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{pending}, StartTime: startMillis}
	return existing
}

// otherUpdateEndpoint is the endpoint in the middle of another update, to version 3, while
// air serve wants version 4. The other update's served entity is in creatingState with a
// message, and started at startMillis.
func otherUpdateEndpoint(startMillis int64) *servingEndpoint {
	existing := endpointServing(fixedReplicaEntity("2"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	pending := observe(fixedReplicaEntity("3"))
	pending.State = &creatingState
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{pending}, StartTime: startMillis}
	return existing
}

// fixedReplicaEntity is a version of the test model on one replica, the compute of a
// version served by its command: such a version can't scale.
func fixedReplicaEntity(version string) servedEntity {
	entity := testEntity(version)
	entity.Serving.MaxConcurrency = entity.Serving.MinConcurrency
	return entity
}

var creatingState = serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentCreating, DeploymentStateMessage: "Deploying served entities."}

// serveWaitStderr runs `air serve --watch` on endpoints and returns its stderr. The
// endpoint is ready on the readyAfterGets-th read. serve reads the endpoint before it
// waits, so with 3 the wait sees one poll in progress and then ready, one second later.
func serveWaitStderr(t *testing.T, endpoints *fakeEndpoints, readyAfterGets int) string {
	t.Helper()
	endpoints.readyAfterGets = readyAfterGets
	srv, _ := serveServer(t, endpoints, commandMLmodel)
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	err := runModelCmdIn(t, ctx, newServeCommand(), flags.OutputJSON, &stdout, srv.URL,
		"file", writeConfigFile(t, "serve.yaml", minimalServeConfig), "watch", "true")
	require.NoError(t, err, "stdout: %s", stdout.String())
	return stderr.String()
}

// The wait line shows the server's message on this command's version, after the time
// waited, with control characters left out and the message's own ellipsis kept.
func TestServeWaitLineShowsTheServersMessage(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	tests := []struct {
		name     string
		endpoint *servingEndpoint
		want     string
	}{
		{
			name:     "own update",
			endpoint: ownUpdateEndpoint("qwen-4", creatingState, 0),
			want:     `(?m)^Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\), \d+s so far: Deploying served entities\.$`,
		},
		{
			name:     "control characters are left out",
			endpoint: ownUpdateEndpoint("qwen-4", serving.ServedModelState{DeploymentStateMessage: "Deploying\x1b[2J  served\nentities."}, 0),
			want:     `(?m)^Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\), \d+s so far: Deploying served entities\.$`,
		},
		{
			name:     "the message's own ellipsis is kept",
			endpoint: ownUpdateEndpoint("qwen-4", serving.ServedModelState{DeploymentStateMessage: "Deploying served entities…"}, 0),
			want:     `(?m)^Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\), \d+s so far: Deploying served entities…$`,
		},
		{
			name:     "no message",
			endpoint: ownUpdateEndpoint("qwen-4", serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentCreating}, 0),
			want:     `(?m)^Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\), \d+s so far$`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr := serveWaitStderr(t, newFakeEndpoints(t, tt.endpoint), 3)
			assert.NotEmpty(t, progressLines(stderr), "stderr: %s", stderr)
			assert.Regexp(t, tt.want, stderr)
		})
	}
}

// A wait counts an update's age from the start the server sends, so a resumed wait shows
// the age rather than zero.
func TestServeWaitCountsFromTheUpdatesStart(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	start := time.Now().Add(-37 * time.Minute).UnixMilli()
	stderr := serveWaitStderr(t, newFakeEndpoints(t, ownUpdateEndpoint("qwen-4", creatingState, start)), 3)
	lines := progressLines(stderr)
	require.NotEmpty(t, lines, "stderr: %s", stderr)
	// The first line can come before the first poll, when the wait has no start yet; the
	// last one is after it.
	assert.Regexp(t, `, 37m\d+s so far: Deploying served entities\.$`, lines[len(lines)-1])
}

// A wait for an update that has run for ten minutes, with this command's version not
// ready, names the logs of that version once, and only when the version has a name.
func TestServeWaitNamesTheLogsOfASlowUpdateOnce(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	elevenMinutes := time.Now().Add(-11 * time.Minute).UnixMilli()
	// The current config runs the pending version's name, as it does when the same version
	// is served on other compute: the logs commands would read those replicas.
	sameName := ownUpdateEndpoint("qwen-4", creatingState, elevenMinutes)
	sameName.Config.ServedEntities[0].Name = "qwen-4"
	tests := []struct {
		name       string
		endpoint   *servingEndpoint
		readyAfter int
		// wantNotice is what the wait prints, once; "" when it prints nothing.
		wantNotice string
	}{
		{
			// Four reads leave two polls in progress past the threshold: the notice must
			// not repeat on the second.
			name:       "named, not ready, over ten minutes, seen on two polls",
			endpoint:   ownUpdateEndpoint("qwen-4", creatingState, elevenMinutes),
			readyAfter: 4,
			wantNotice: "Endpoint qwen-chat: version 4 of main.models.qwen hasn't become ready after 11 minutes. Its logs may show what it is doing.\nTo read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-4\nTo read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-4\n",
		},
		{
			name:       "under ten minutes",
			endpoint:   ownUpdateEndpoint("qwen-4", creatingState, time.Now().Add(-9*time.Minute).UnixMilli()),
			readyAfter: 3,
		},
		{
			// A served entity with no name, as a dedicated endpoint has, has no logs to read.
			name:       "no served name: no notice",
			endpoint:   ownUpdateEndpoint("", creatingState, elevenMinutes),
			readyAfter: 3,
		},
		{
			name:       "the current config runs the same name: the Serving UI instead of the commands",
			endpoint:   sameName,
			readyAfter: 3,
			wantNotice: "Endpoint qwen-chat: version 4 of main.models.qwen hasn't become ready after 11 minutes. Its logs may show what it is doing.\nCheck its events and logs in the Serving UI\n",
		},
		{
			name:       "ready",
			endpoint:   ownUpdateEndpoint("qwen-4", serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentReady}, elevenMinutes),
			readyAfter: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr := serveWaitStderr(t, newFakeEndpoints(t, tt.endpoint), tt.readyAfter)
			if tt.wantNotice == "" {
				assert.NotContains(t, stderr, "hasn't become ready")
				return
			}
			assert.Equal(t, 1, strings.Count(stderr, "hasn't become ready"), "stderr: %s", stderr)
			assert.Contains(t, stderr, tt.wantNotice)
		})
	}
}

// A resumed wait on a 37-minute update says 37 minutes, not the ten the notice fires at.
func TestServeWaitNoticeSaysTheAgeOfAResumedUpdate(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	start := time.Now().Add(-37 * time.Minute).UnixMilli()
	stderr := serveWaitStderr(t, newFakeEndpoints(t, ownUpdateEndpoint("qwen-4", creatingState, start)), 3)
	assert.Equal(t, 1, strings.Count(stderr, "hasn't become ready"), "stderr: %s", stderr)
	assert.Contains(t, stderr, "version 4 of main.models.qwen hasn't become ready after 37 minutes. Its logs may show what it is doing.\nTo read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-4\nTo read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-4\n")
}

// Behind another update, the wait is as it was: its line shows neither the other update's
// message nor its age, and it gives no notice about that update.
func TestServeWaitBehindAnotherUpdateIsUnchanged(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	start := time.Now().Add(-37 * time.Minute).UnixMilli()
	stderr := serveWaitStderr(t, newFakeEndpoints(t, otherUpdateEndpoint(start)), 3)
	lines := progressLines(stderr)
	require.NotEmpty(t, lines, "stderr: %s", stderr)
	// The line follows the endpoint's states, as before, and shows seconds, not the age. A
	// tick before the first poll shows the initial state, as it always has.
	for _, line := range lines {
		if strings.HasPrefix(line, "Waiting for endpoint qwen-chat, ") {
			continue
		}
		assert.Regexp(t, `^Waiting for endpoint qwen-chat \((NOT_READY|READY), (IN_PROGRESS|NOT_UPDATING)\), \d+s so far$`, line)
	}
	assert.NotContains(t, stderr, "37m")
	assert.NotContains(t, stderr, "Deploying served entities")
	assert.NotContains(t, stderr, "hasn't become ready")
	assert.NotContains(t, stderr, "serving-endpoints logs")
}

// A --timeout names what the wait last saw of this command's version, and the logs of
// that version, in the JSON error too. The exit code and the retryable flag are as before.
func TestServeTimeoutSaysWhatItLastSaw(t *testing.T) {
	// The current config runs the pending version's name, as it does when the same version
	// is served on other compute.
	sameName := ownUpdateEndpoint("qwen-4", creatingState, 0)
	sameName.Config.ServedEntities[0].Name = "qwen-4"
	tests := []struct {
		name     string
		endpoint *servingEndpoint
		want     string
	}{
		{
			name:     "a version with no message",
			endpoint: ownUpdateEndpoint("qwen-4", serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentCreating}, 0),
			want:     "air serve timed out while serving on endpoint qwen-chat. Any update it started keeps going. Last seen: endpoint NOT_READY, IN_PROGRESS.\nTo read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-4\nTo read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-4\nTo continue, run:\n  databricks air serve -f ",
		},
		{
			name:     "the current config runs the same name: the Serving UI instead of the commands",
			endpoint: sameName,
			want:     "air serve timed out while serving on endpoint qwen-chat. Any update it started keeps going. Last seen: endpoint NOT_READY, IN_PROGRESS. Version 4 of main.models.qwen: Deploying served entities.\nCheck its events and logs in the Serving UI\nTo continue, run:\n  databricks air serve -f ",
		},
		{
			// No name, no logs to read: the detail gives the state and message, and no pointer.
			name:     "a served entity with no name: no logs pointer",
			endpoint: ownUpdateEndpoint("", creatingState, 0),
			want:     "air serve timed out while serving on endpoint qwen-chat. Any update it started keeps going. Last seen: endpoint NOT_READY, IN_PROGRESS. Version 4 of main.models.qwen: Deploying served entities.\nTo continue, run:\n  databricks air serve -f ",
		},
		{
			name:     "another update's version",
			endpoint: otherUpdateEndpoint(time.Now().Add(-37 * time.Minute).UnixMilli()),
			want:     "air serve timed out while serving on endpoint qwen-chat. Any update it started keeps going; to continue, run:\n  databricks air serve -f ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoints := newFakeEndpoints(t, tt.endpoint)
			srv, _ := serveServer(t, endpoints, commandMLmodel)

			var buf bytes.Buffer
			err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true", "timeout", "1s")
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "TIMEOUT", got.Error.Code)
			assert.True(t, got.Error.Retryable)
			assert.Contains(t, got.Error.Message, tt.want)
			assert.Empty(t, endpoints.writes)
		})
	}
}

// The spinner's text puts the detail after the state, in place of the state's ellipsis,
// and the state alone is what it was.
func TestWithDetail(t *testing.T) {
	state := "Waiting for endpoint qwen-chat (READY, IN_PROGRESS)…"
	assert.Equal(t, state, withDetail(state, ""))
	assert.Equal(t, "Waiting for endpoint qwen-chat (READY, IN_PROGRESS): Deploying served entities.", withDetail(state, "Deploying served entities."))
	// A detail that ends in an ellipsis keeps it.
	assert.Equal(t, "Waiting for endpoint qwen-chat (READY, IN_PROGRESS): Deploying…", withDetail(state, "Deploying…"))
}

// The line a wait prints shows the time waited before the detail, and the state alone is
// what it was.
func TestProgressLine(t *testing.T) {
	state := "Waiting for endpoint qwen-chat (NOT_READY, IN_PROGRESS)"
	assert.Equal(t, "Waiting for endpoint qwen-chat (NOT_READY, IN_PROGRESS), 37m1s so far: Deploying served entities.", progressLine(state, 37*time.Minute+1400*time.Millisecond, "Deploying served entities."))
	assert.Equal(t, "Waiting for endpoint qwen-chat (NOT_READY, IN_PROGRESS), 1m0s so far", progressLine(state, time.Minute, ""))
}

// The own update's time counts from the server's start when that is earlier than its own
// wait's start, and from its own wait's start otherwise, so it is at least the time its own
// wait has run. A start that is missing or in the future counts for nothing.
func TestOwnClockFrom(t *testing.T) {
	now := time.Now()
	base := now.Add(-2 * time.Second)
	t.Run("the server's start earlier than the wait counts from it", func(t *testing.T) {
		began, ok := ownClockFrom(base, now.Add(-37*time.Minute), now)
		assert.True(t, ok)
		assert.Equal(t, 37*time.Minute, now.Sub(began))
	})
	// Production's start comes from Unix milliseconds, with no monotonic reading, so it takes
	// the wall clock; the age it gives is within a millisecond of the one it was sent with.
	t.Run("a start from Unix milliseconds counts from that instant", func(t *testing.T) {
		start := time.UnixMilli(now.Add(-37 * time.Minute).UnixMilli())
		began, ok := ownClockFrom(base, start, now)
		assert.True(t, ok)
		assert.InDelta(t, float64(37*time.Minute), float64(now.Sub(began)), float64(time.Millisecond))
	})
	t.Run("a start after the wait began keeps the wait's start", func(t *testing.T) {
		began, ok := ownClockFrom(base, now.Add(-time.Second), now)
		assert.True(t, ok)
		assert.Equal(t, base, began)
	})
	t.Run("no start, or a start in the future, is not taken", func(t *testing.T) {
		_, ok := ownClockFrom(base, time.Time{}, now)
		assert.False(t, ok)
		_, ok = ownClockFrom(base, now.Add(time.Hour), now)
		assert.False(t, ok)
	})
}

// The server's start time is read from the pending config only.
func TestUpdateStart(t *testing.T) {
	endpoint := &servingEndpoint{PendingConfig: &endpointConfig{StartTime: 1765000000000}}
	assert.Equal(t, time.UnixMilli(1765000000000), updateStart(endpoint))
	assert.True(t, updateStart(&servingEndpoint{}).IsZero())
	assert.True(t, updateStart(&servingEndpoint{PendingConfig: &endpointConfig{}}).IsZero())
}

// The notice gives the age of the update to the minute, for this command's version only.
func TestSlowUpdateNoticeAge(t *testing.T) {
	own := waitView{state: "NOT_READY, IN_PROGRESS", entity: &observedEntity{Name: "qwen-4", EntityName: "main.models.qwen", EntityVersion: "4", State: &serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentCreating}}}
	assert.Contains(t, slowUpdateNotice("qwen-chat", own, 37*time.Minute+20*time.Second, ""), "after 37 minutes.")
	assert.Empty(t, slowUpdateNotice("qwen-chat", own, slowUpdateNoticeAfter-time.Second, ""))
	assert.Empty(t, slowUpdateNotice("qwen-chat", waitView{state: "NOT_READY, IN_PROGRESS"}, time.Hour, ""))
	ready := own
	ready.entity = &observedEntity{Name: "qwen-4", EntityName: "main.models.qwen", EntityVersion: "4", State: &serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentReady}}
	assert.Empty(t, slowUpdateNotice("qwen-chat", ready, time.Hour, ""))
}

func TestServeADedicatedCheckpoint(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, dedicatedMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	assert.Equal(t, []string{"create dedicated"}, endpoints.writes)
	require.Len(t, endpoints.rawWrites, 1)
	assert.JSONEq(t, `{"name": "qwen-chat", "config": {"served_entities": [{
		"entity_name": "main.models.qwen",
		"entity_version": "4",
		"provisioned_model_units": 600,
		"compute_profile": "COMPUTE_PROFILE_LOW_LATENCY"
	}]}}`, endpoints.rawWrites[0])
}

func TestServeALoggedModelOnCPU(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, loggedMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	assert.Equal(t, "CPU", endpoints.endpoint.Config.ServedEntities[0].WorkloadType)
}

func TestServeAnAudioCommandReportsItsAudioRoute(t *testing.T) {
	srv, _ := serveServer(t, newFakeEndpoints(t, nil), replaceFirst("task: llm/v1/chat", "task: llm/v1/audio/transcriptions")(commandMLmodel))

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true"))
	assert.Equal(t, srv.URL+"/serving-endpoints/qwen-chat/audio/transcriptions", serveJSON(t, &buf).EndpointURL)
}

func TestServeAGivenVersionDoesntListVersions(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, fake := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	// A fixed number of replicas, as a version served by its command takes.
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, gpuServeConfig, "watch", "true", "override", "compute.gpu.min_replicas=2"))
	assert.Zero(t, fake.listings)
	assert.Equal(t, "3", endpoints.endpoint.Config.ServedEntities[0].EntityVersion)
	assert.Equal(t, 8, endpoints.endpoint.Config.ServedEntities[0].MaxProvisionedConcurrency)
	assert.NotContains(t, buf.String(), "newest READY")
}

func TestServeFromFlags(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	require.NoError(t, runModelCmd(t, newServeCommand(), flags.OutputJSON, &buf, srv.URL,
		"uc-model", "main.models.qwen", "endpoint-name", "from-flags", "model-version", "2", "watch", "true"))
	got := serveJSON(t, &buf)
	assert.Equal(t, "from-flags", got.Endpoint)
	assert.Equal(t, "2", got.ModelVersion)
}

func TestServeRefusesComputeOfTheOtherKindBeforeChangingTheEndpoint(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, dedicatedMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, gpuServeConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Contains(t, got.Error.Message, "compute.gpu can't be set: version 3 of main.models.qwen is a checkpoint registered without engine")
	assert.Empty(t, endpoints.writes)
}

func TestServeRefusesAReplicaRangeForACommand(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, gpuServeConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Contains(t, got.Error.Message, "compute.gpu.min_replicas must equal max_replicas, got 1 and 2")
	assert.Empty(t, endpoints.writes)
}

func TestServeWithoutAReadyVersionFails(t *testing.T) {
	srv, fake := serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)
	fake.versions = `{"model_versions": [{"version": 5, "status": "PENDING_REGISTRATION"}]}`

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Contains(t, got.Error.Message, "main.models.qwen has no READY version to serve; register one with databricks air models register, or set model_version")
}

func TestServeAMissingModelSaysHowToRegisterOne(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, fake := serveServer(t, endpoints, commandMLmodel)
	fake.versions = modelMissing

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	// The server's code and text are kept: they say what is missing.
	assert.Equal(t, "RESOURCE_DOES_NOT_EXIST", got.Error.Code)
	assert.False(t, got.Error.Retryable)
	assert.Equal(t, "listing the versions of main.models.qwen: Routine or Model 'main.models.qwen' does not exist.\nCheck the model name. If the model doesn't exist yet, register a version of it with databricks air models register", got.Error.Message)
	assert.Empty(t, endpoints.writes)
}

func TestServeAVersionWithoutAnMLmodelFails(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	srv, _ := serveServer(t, endpoints, "")

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig)
	assert.ErrorContains(t, err, "version 4 of main.models.qwen doesn't exist or has no MLmodel, so air serve can't tell what serves it")
	assert.Empty(t, endpoints.writes)
}

func TestServeReportsAnEndpointThatIsNotReady(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating}
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	// Running air serve again doesn't make the endpoint ready, so nothing says to.
	assert.Equal(t, "ENDPOINT_NOT_READY", got.Error.Code)
	assert.False(t, got.Error.Retryable)
	assert.NotContains(t, got.Error.Message, "run:")
}

func TestServeReportsAFailedUpdateAsPermanent(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	endpoints.failure = "Model server crashed before it became ready (exit code 3)."
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	// The same update would fail the same way, so nothing says to run it again.
	assert.Equal(t, "ENDPOINT_UPDATE_FAILED", got.Error.Code)
	assert.False(t, got.Error.Retryable)
	assert.Equal(t, "serving version 4 of main.models.qwen on endpoint qwen-chat failed: the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n"+
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-4\n"+
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-4", got.Error.Message)
}

// The JSON error carries the lines of the service log in its logs field, as well as in its
// message, so a script reads them without parsing the message.
func TestServeEndpointFailureCarriesTheServiceLogInJSON(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.deployFails = true
	endpoints.failure = "Model server crashed before it became ready (exit code 3)."
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	logs := "Loading weights\nerror: out of memory\n"
	endpoints.serviceLog = &logs
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	// One envelope and nothing else on stdout.
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, []string{"Loading weights", "error: out of memory"}, got.Error.Logs)
	assert.Contains(t, got.Error.Message, "Last lines of the service logs:\n  Loading weights\n  error: out of memory\n\nTo read the service logs, run:")
}

// A dedicated checkpoint's failed update lists its events in the JSON error's events field,
// newest first, and has no logs field: it has no service log.
func TestServeReportsTheEventsOfAFailedDedicatedCheckpointInJSON(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.deployFails = true
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	endpoints.events = []fakeEvent{
		{eventType: "ENDPOINT_UPDATE_EVENT", message: "Configuration deployment failed.", timestamp: 1797469535000, configVersion: 3},
		{eventType: "ENDPOINT_MODEL_SCAN_EVENT", message: "Model preparation attempt failed during scan (EXAMPLE_CODE).", timestamp: 1797469534000, configVersion: 2},
	}
	srv, _ := serveServer(t, endpoints, dedicatedMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, dedicatedServeConfig, "watch", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	// One envelope and nothing else on stdout.
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "ENDPOINT_UPDATE_FAILED", got.Error.Code)
	assert.Equal(t, "serving version 4 of main.models.qwen on endpoint qwen-chat failed: the endpoint's update ended in UPDATE_FAILED\n\n"+
		"Latest events on the endpoint, newest first:\n"+
		"  2026-12-17T01:05:35Z  config version 3  Configuration deployment failed.\n"+
		"  2026-12-17T01:05:34Z  config version 2  Model preparation attempt failed during scan (EXAMPLE_CODE).\n"+
		"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events", got.Error.Message)
	assert.Equal(t, []errorEvent{
		{Time: "2026-12-17T01:05:35Z", ConfigVersion: 3, Type: "ENDPOINT_UPDATE_EVENT", Message: "Configuration deployment failed."},
		{Time: "2026-12-17T01:05:34Z", ConfigVersion: 2, Type: "ENDPOINT_MODEL_SCAN_EVENT", Message: "Model preparation attempt failed during scan (EXAMPLE_CODE)."},
	}, got.Error.Events)
	assert.Empty(t, got.Error.Logs)
	assert.NotContains(t, buf.String(), `"logs"`)
}

// An event with no timestamp has no "time" in the JSON error, where the text says "unknown time".
func TestServeReportsAnEventWithNoTimeInJSON(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.deployFails = true
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	endpoints.events = []fakeEvent{{eventType: "ENDPOINT_UPDATE_EVENT", message: "Configuration deployment failed."}}
	srv, _ := serveServer(t, endpoints, dedicatedMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, dedicatedServeConfig, "watch", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, []errorEvent{{Type: "ENDPOINT_UPDATE_EVENT", Message: "Configuration deployment failed."}}, got.Error.Events)
	var raw struct {
		Error struct {
			Events []map[string]any `json:"events"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &raw))
	require.Len(t, raw.Error.Events, 1)
	assert.NotContains(t, raw.Error.Events[0], "time")
	assert.NotContains(t, raw.Error.Events[0], "config_version")
	assert.Contains(t, got.Error.Message, "\n  unknown time  Configuration deployment failed.\n")
}

// A quoted config version is shown as the number in the JSON error too.
func TestServeReportsAQuotedConfigVersionInJSON(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.deployFails = true
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	endpoints.eventsRaw = `{"events": [{"event_type": "ENDPOINT_UPDATE_EVENT", "message": "Configuration deployment failed.", "timestamp": 1797469535000, "config_version": "3"}]}`
	srv, _ := serveServer(t, endpoints, dedicatedMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, dedicatedServeConfig, "watch", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, []errorEvent{{Time: "2026-12-17T01:05:35Z", ConfigVersion: 3, Type: "ENDPOINT_UPDATE_EVENT", Message: "Configuration deployment failed."}}, got.Error.Events)
}

// A stop during the reads that describe a failed update doesn't replace the failure. A cancel
// stops the command as an interrupt does, and a timeout as --timeout does; either way the
// command reports the failure, in text and JSON, as it would have without the stop.
func TestServeReportsAnUpdateFailureWhenAReadIsStopped(t *testing.T) {
	const eventsFailed = "serving version 4 of main.models.qwen on endpoint qwen-chat failed: the endpoint's update ended in UPDATE_FAILED\n\n" +
		"To list its events, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events"
	const logsFailed = "serving version 4 of main.models.qwen on endpoint qwen-chat failed: the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n" +
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-4\n" +
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-4"
	for _, read := range []string{"events", "logs"} {
		for _, stop := range []string{"cancel", "timeout"} {
			for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
				t.Run(read+" "+stop+" "+string(out), func(t *testing.T) {
					t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "databrickscfg"))
					ctx, cancel := context.WithCancel(fastRetries(t.Context()))
					t.Cleanup(cancel)

					endpoints := newFakeEndpoints(t, nil)
					endpoints.deployFails = true
					endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
					config, mlmodel, want := dedicatedServeConfig, dedicatedMLmodel, eventsFailed
					if read == "logs" {
						endpoints.failure = "Model server crashed before it became ready (exit code 3)."
						config, mlmodel, want = minimalServeConfig, commandMLmodel, logsFailed
					}
					flagValues := []string{"watch", "true"}
					switch {
					case stop == "cancel" && read == "events":
						endpoints.onEvents = cancel
					case stop == "cancel":
						endpoints.onLogs = cancel
					case read == "events":
						endpoints.eventsDelay = time.Minute
						flagValues = append(flagValues, "timeout", "300ms")
					default:
						endpoints.logsDelay = time.Minute
						flagValues = append(flagValues, "timeout", "300ms")
					}
					srv, _ := serveServer(t, endpoints, mlmodel)

					var buf bytes.Buffer
					var stderr io.Writer = &buf
					if out == flags.OutputJSON {
						stderr = io.Discard
					}
					ctx = cmdio.InContext(ctx, cmdio.NewIO(t.Context(), out, nil, &buf, stderr, "", ""))
					flagValues = append([]string{"file", writeConfigFile(t, "serve.yaml", config)}, flagValues...)
					err := runModelCmdIn(t, ctx, newServeCommand(), out, &buf, srv.URL, flagValues...)

					if out == flags.OutputJSON {
						require.ErrorIs(t, err, root.ErrAlreadyPrinted)
						var got errorEnvelope
						require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
						assert.Equal(t, "ENDPOINT_UPDATE_FAILED", got.Error.Code)
						assert.Equal(t, "PERMANENT", got.Error.Kind)
						assert.False(t, got.Error.Retryable)
						assert.Equal(t, want, got.Error.Message)
						return
					}
					assert.EqualError(t, err, want)
				})
			}
		}
	}
}

func TestServeEndpointFailureSaysHowToRetry(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	// The first read of the endpoint fails, and so does every retry of it.
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	endpoints.failOnGets = map[int]bool{}
	for get := 1; get <= retry.MaxRetries+1; get++ {
		endpoints.failOnGets[get] = true
	}
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig, "watch", "true")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "serving version 4 of main.models.qwen on endpoint qwen-chat failed: ")
	assert.Contains(t, err.Error(), "To try again, run:\n  databricks air serve -f ")
	assert.Contains(t, err.Error(), " --model-version 4 --watch")
}

func TestServeDescribesAFailureWithoutAMessage(t *testing.T) {
	const failed = "API request failed with 504 Gateway Timeout (DEADLINE_EXCEEDED) from "
	const serving = "serving version 4 of main.models.qwen on endpoint qwen-chat failed: " + failed
	tests := []struct {
		name     string
		timesOut string
		existing *servingEndpoint
		mlmodel  string
		config   string
		flags    []string
		wantErr  string
	}{
		{
			name:     "listing the versions",
			timesOut: "GET /versions",
			wantErr:  "listing the versions of main.models.qwen: " + failed + "GET /api/2.1/unity-catalog/models/main.models.qwen/versions",
		},
		{
			name:     "reading a version",
			timesOut: "GET /versions/",
			flags:    []string{"model-version", "4"},
			wantErr:  "reading version 4 of main.models.qwen: " + failed + "GET /api/2.1/unity-catalog/models/main.models.qwen/versions/4",
		},
		{
			name:     "reading the MLmodel",
			timesOut: "GET /MLmodel",
			wantErr:  "reading the MLmodel of version 4 of main.models.qwen: " + failed + "GET /api/2.0/fs/files/Models/main/models/qwen/4/MLmodel",
		},
		{
			name:     "reading the endpoint",
			timesOut: "GET /serving-endpoints/",
			wantErr:  serving + "GET /api/2.0/serving-endpoints/qwen-chat\n",
		},
		{
			name:     "creating the endpoint",
			timesOut: "POST /serving-endpoints",
			wantErr:  serving + "POST /api/2.0/serving-endpoints\n",
		},
		{
			name:     "updating the endpoint",
			timesOut: "PUT /serving-endpoints/",
			existing: endpointServing(resizedEntity("2"), readyState),
			wantErr:  serving + "PUT /api/2.0/serving-endpoints/qwen-chat/config\n",
		},
		{
			name:     "creating a dedicated endpoint",
			timesOut: "POST /serving-endpoints",
			mlmodel:  dedicatedMLmodel,
			config:   dedicatedServeConfig,
			wantErr:  serving + "POST /api/2.0/serving-endpoints/pt\n",
		},
		{
			name:     "updating a dedicated endpoint",
			timesOut: "PUT /serving-endpoints/",
			existing: endpointServing(testDedicatedEntity("2"), readyState),
			mlmodel:  dedicatedMLmodel,
			config:   dedicatedServeConfig,
			wantErr:  serving + "PUT /api/2.0/serving-endpoints/pt/qwen-chat/config\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mlmodel, config := tt.mlmodel, tt.config
			if mlmodel == "" {
				mlmodel, config = commandMLmodel, minimalServeConfig
			}
			srv, fake := serveServer(t, newFakeEndpoints(t, tt.existing), mlmodel)
			fake.timesOut = tt.timesOut

			var buf bytes.Buffer
			err := runServeCmd(t, flags.OutputText, &buf, srv.URL, config, tt.flags...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}

	// The JSON error has the same description, under the server's code.
	t.Run("in JSON", func(t *testing.T) {
		srv, fake := serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)
		fake.timesOut = "GET /versions"

		var buf bytes.Buffer
		err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig)
		require.ErrorIs(t, err, root.ErrAlreadyPrinted)
		var got errorEnvelope
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		assert.Equal(t, "DEADLINE_EXCEEDED", got.Error.Code)
		assert.True(t, got.Error.Retryable)
		assert.Equal(t, "listing the versions of main.models.qwen: "+failed+"GET /api/2.1/unity-catalog/models/main.models.qwen/versions", got.Error.Message)
	})

	// A model that doesn't exist, answered without a message, still gets its hint.
	t.Run("a missing model", func(t *testing.T) {
		srv, fake := serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)
		fake.versions = modelMissingNoMessage

		var buf bytes.Buffer
		err := runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig)
		require.ErrorIs(t, err, apierr.ErrNotFound)
		assert.Contains(t, err.Error(), "listing the versions of main.models.qwen: API request failed with 404 Not Found (RESOURCE_DOES_NOT_EXIST) from GET /api/2.1/unity-catalog/models/main.models.qwen/versions\nCheck the model name.")
	})
}

func TestWaitingNotice(t *testing.T) {
	endpoint := endpointServing(testEntity("1"), serving.EndpointState{ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	endpoint.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("2"))}}
	assert.Equal(t,
		"Endpoint qwen-chat is being updated to serve version 2 of main.models.qwen. An endpoint takes one update at a time, so air serve waits for that one to end before it sends its own. Nothing is changed until then, and if --timeout passes first, air serve stops without changing the endpoint.",
		waitingNotice("qwen-chat", endpoint))

	// An update in progress that reports no pending config.
	endpoint.PendingConfig = nil
	assert.Contains(t, waitingNotice("qwen-chat", endpoint), "Endpoint qwen-chat has another update in progress. ")
}

func TestServeRefusesToReplaceAnotherModel(t *testing.T) {
	other := testEntity("5")
	other.EntityName = "main.models.llama"
	endpoints := newFakeEndpoints(t, endpointServing(other, readyState))
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputText, &buf, srv.URL, minimalServeConfig)
	assert.ErrorContains(t, err, "endpoint qwen-chat serves version 5 of main.models.llama")
	// Running the same command again would fail the same way, so none is suggested.
	assert.NotContains(t, err.Error(), "run:")
	assert.Empty(t, endpoints.writes)
}

func TestServeRefusesAnEmptyVersionFlag(t *testing.T) {
	var buf bytes.Buffer
	err := runModelCmd(t, newServeCommand(), flags.OutputText, &buf, "", "uc-model", "main.models.qwen", "endpoint-name", "ep", "model-version", "", "dry-run", "true")
	assert.ErrorContains(t, err, "--model-version cannot be empty")
}

// The dry run refuses a blank model_version too, and JSON mode reports it as an error.
func TestServeRefusesABlankVersionInTheFile(t *testing.T) {
	blank := minimalServeConfig + "model_version:\n"

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputText, &buf, "", blank, "dry-run", "true")
	assert.ErrorContains(t, err, "model_version is empty")

	buf.Reset()
	err = runServeCmd(t, flags.OutputJSON, &buf, "", blank, "dry-run", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.False(t, got.Error.Retryable)
	assert.Contains(t, got.Error.Message, "model_version is empty")
}

// minimalDryRunText is the text dry run of minimalServeConfig, as printed.
const minimalDryRunText = "Dry run: would serve the newest READY version of main.models.qwen on endpoint qwen-chat. Without compute in the config:\n" +
	"  An endpoint that serves one version of main.models.qwen on the same kind of compute keeps its compute.\n" +
	"  A new endpoint, or one serving nothing, gets the default for the version's kind:\n" +
	"    GPU_1xA10 with 1 replica for a version registered with a command.\n" +
	"    600 model units in latency_sensitive mode for a checkpoint registered without engine.\n" +
	"    CPU with 1 replica for any other version.\n" +
	"  Serving refuses an endpoint that serves another model, or more than one version of main.models.qwen.\n" +
	"  Serving also refuses one that serves main.models.qwen on the other kind of compute: dedicated inference or replicas.\n" +
	"  When the endpoint's compute can't be kept for the version, serving asks for compute instead of changing the endpoint.\n" +
	"  Serving checks that the version can run on the endpoint's compute.\n" +
	"Dry run: configuration for endpoint \"qwen-chat\" is valid; nothing was changed.\n"

// defaultComputeJSON is the default_compute of a plan for a config that names no compute.
const defaultComputeJSON = `"default_compute": {
	"command": {"gpu": {"accelerator_type": "GPU_1xA10", "min_replicas": 1, "max_replicas": 1}},
	"dedicated": {"mode": "latency_sensitive", "model_units": {"min_units": 600, "max_units": 600}},
	"other": {"gpu": {"accelerator_type": "CPU", "min_replicas": 1, "max_replicas": 1}}}`

// A model name the server refuses fails the dry run, before anything is sent.
func TestServeDryRunRefusesAModelNameTheServerRefuses(t *testing.T) {
	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig, "uc-model", "main.models.qwen:v1", "dry-run", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Contains(t, got.Error.Message, `--uc-model can't have ':' in its model name, which Unity Catalog reserves: remove it, and to serve a version pin it with --model-version (or model_version) instead, got "main.models.qwen:v1"`)
}

// The character rule applies to the dry run too: the real run refuses such a name before
// any request, so a dry run that passed it would say the config is valid.
func TestServeDryRunRefusesAnEndpointNameWithAPathCharacter(t *testing.T) {
	for _, name := range []string{"a b", "x/../../jobs", strings.Repeat("é", 32)} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			err := runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig, "endpoint-name", name, "dry-run", "true")
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INVALID_ARGS", got.Error.Code)
			assert.Equal(t, fmt.Sprintf(`the endpoint name %q has a character other than a-z, A-Z, 0-9, '-' or '_': set --endpoint-name or endpoint_name to another name`, name), got.Error.Message)
		})
	}
}

// A name set by --override is checked like one in the file, in the dry run too.
func TestServeDryRunRefusesAnOverriddenEndpointNameWithAPathCharacter(t *testing.T) {
	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig, "override", "endpoint_name=a b", "dry-run", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Equal(t, `the endpoint name "a b" has a character other than a-z, A-Z, 0-9, '-' or '_': set --endpoint-name or endpoint_name to another name`, got.Error.Message)
}

// The dry run doesn't refuse an endpoint name that the server refuses on create. It
// notes each create rule the name breaks, in the JSON plan's warnings.
func TestServeDryRunNotesTheCreateRulesAnEndpointNameBreaks(t *testing.T) {
	long := "air-caj-" + strings.Repeat("x", 60)
	tests := []struct {
		name         string
		config       string
		flags        []string
		wantWarnings []string
	}{
		{
			name:  "flag longer than 63 characters",
			flags: []string{"endpoint-name", long},
			wantWarnings: []string{
				`Serving refuses endpoint name "` + long + `" when it creates an endpoint: it's longer than 63 characters.`,
				`Endpoint name "` + long + `" works only if an endpoint with that name already exists.`,
			},
		},
		{
			name:  "flag starts with a dash",
			flags: []string{"endpoint-name", "-air-caj"},
			wantWarnings: []string{
				`Serving refuses endpoint name "-air-caj" when it creates an endpoint: it doesn't start with a letter or digit.`,
				`Endpoint name "-air-caj" works only if an endpoint with that name already exists.`,
			},
		},
		{
			name:   "file starts with a dash",
			config: "uc_model: main.models.qwen\nendpoint_name: -air-caj\n",
			wantWarnings: []string{
				`Serving refuses endpoint name "-air-caj" when it creates an endpoint: it doesn't start with a letter or digit.`,
				`Endpoint name "-air-caj" works only if an endpoint with that name already exists.`,
			},
		},
		{
			name:  "override ends with a dash",
			flags: []string{"override", "endpoint_name=air-caj-"},
			wantWarnings: []string{
				`Serving refuses endpoint name "air-caj-" when it creates an endpoint: it doesn't end with a letter or digit.`,
				`Endpoint name "air-caj-" works only if an endpoint with that name already exists.`,
			},
		},
		{
			name:  "flag is the reserved name",
			flags: []string{"endpoint-name", "New"},
			wantWarnings: []string{
				`Serving refuses endpoint name "New" when it creates an endpoint: "new" is a reserved name.`,
				`Endpoint name "New" works only if an endpoint with that name already exists.`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := tt.config
			if config == "" {
				config = minimalServeConfig
			}
			var buf bytes.Buffer
			require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", config, append(tt.flags, "dry-run", "true")...))
			got := serveJSON(t, &buf)
			assert.Equal(t, "DRY_RUN_OK", got.Status)
			assert.Equal(t, tt.wantWarnings, got.Plan.Warnings)
		})
	}
}

// The server checks an endpoint name's create rules only when it creates the endpoint,
// so air serve refuses such a name there, after the endpoint lookup and before the
// create is sent. The dry run accepts it.
func TestServeRefusesAnEndpointNameOnCreate(t *testing.T) {
	tests := []struct {
		name    string
		wantErr string
	}{
		{
			name:    "New",
			wantErr: `serving version 4 of main.models.qwen on endpoint New failed: can't create an endpoint named "New": "new" is a reserved name; choose another name with --endpoint-name or endpoint_name`,
		},
		{
			name:    "Databricks-Qwen",
			wantErr: `serving version 4 of main.models.qwen on endpoint Databricks-Qwen failed: can't create an endpoint named "Databricks-Qwen": names that start with 'databricks-' are reserved for Databricks endpoints, in any capitalization; choose another name with --endpoint-name or endpoint_name`,
		},
		{
			name:    "-air-caj",
			wantErr: `serving version 4 of main.models.qwen on endpoint -air-caj failed: can't create an endpoint named "-air-caj": it doesn't start with a letter or digit; choose another name with --endpoint-name or endpoint_name`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoints := newFakeEndpoints(t, nil)
			srv, _ := serveServer(t, endpoints, commandMLmodel)

			var buf bytes.Buffer
			require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig, "endpoint-name", tt.name, "dry-run", "true"))
			assert.Equal(t, "DRY_RUN_OK", serveJSON(t, &buf).Status)

			buf.Reset()
			err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "endpoint-name", tt.name)
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INVALID_ARGS", got.Error.Code)
			assert.False(t, got.Error.Retryable)
			assert.Equal(t, tt.wantErr, got.Error.Message)
			assert.Empty(t, endpoints.writes)
		})
	}
}

// An endpoint that exists is updated under its name, whichever create rules the name
// breaks: the server checks them on create only.
func TestServeUpdatesAnEndpointWhoseNameBreaksCreateRules(t *testing.T) {
	for _, name := range []string{"New", "-air-caj"} {
		t.Run(name, func(t *testing.T) {
			existing := endpointServing(testEntity("2"), readyState)
			existing.Name = name
			endpoints := newFakeEndpoints(t, existing)
			srv, _ := serveServer(t, endpoints, commandMLmodel)

			var buf bytes.Buffer
			require.NoError(t, runServeCmd(t, flags.OutputText, &buf, srv.URL, gpuServeConfig, "endpoint-name", name, "watch", "true", "override", "compute.gpu.min_replicas=2"))
			assert.Equal(t, []string{"update"}, endpoints.writes)
		})
	}
}

// The text dry run notes what serving refuses on create, and says nothing about a name
// that breaks no create rule.
func TestServeDryRunSaysWhatServingRefusesOnCreate(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, "", minimalServeConfig, "endpoint-name", "New", "dry-run", "true"))
	assert.Contains(t, buf.String(), `Serving refuses endpoint name "New" when it creates an endpoint: "new" is a reserved name.`)
	assert.Contains(t, buf.String(), `Endpoint name "New" works only if an endpoint with that name already exists.`)

	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, "", minimalServeConfig, "dry-run", "true"))
	assert.NotContains(t, buf.String(), "Serving refuses endpoint name")
	assert.NotContains(t, buf.String(), "works only if an endpoint with that name already exists")
}

// A name with a character its URL path can't carry is refused before any request, so
// the lookup never sends it to another path.
func TestServeRefusesAnEndpointNameWithAPathCharacterBeforeAnyRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The SDK's own discovery request is not the command's: only the API's paths count.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "endpoint-name", "x/../../jobs")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Contains(t, got.Error.Message, `the endpoint name "x/../../jobs" has a character other than a-z, A-Z, 0-9, '-' or '_': set --endpoint-name or endpoint_name to another name`)
}

func TestServeDryRunNeedsNoWorkspace(t *testing.T) {
	cmd := newServeCommand()
	require.NoError(t, cmd.Flags().Set("dry-run", "true"))
	assert.NoError(t, cmd.PreRunE(cmd, nil))

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, "", minimalServeConfig, "dry-run", "true"))
	assert.Equal(t, minimalDryRunText, buf.String())

	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, "", gpuServeConfig, "dry-run", "true"))
	assert.Contains(t, buf.String(), "Dry run: would serve version 3 of main.models.qwen on endpoint qwen-chat, on the compute in the config. Serving checks that the version can run on it.")

	// A compute block with nothing in it names no compute, as when serving.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, "", minimalServeConfig+"compute: {}\n", "dry-run", "true"))
	assert.Equal(t, minimalDryRunText, buf.String())

	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", gpuServeConfig, "dry-run", "true"))
	assert.Equal(t, "DRY_RUN_OK", serveJSON(t, &buf).Status)
	assert.JSONEq(t, `{"uc_model": "main.models.qwen", "endpoint_name": "qwen-chat", "model_version": "3",
		"compute": {"gpu": {"accelerator_type": "GPU_1xA10", "min_replicas": 1, "max_replicas": 2}}}`, dryRunPlanJSON(t, &buf))

	// A zero is a value the file set, not a field it left out.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", gpuServeConfig, "dry-run", "true", "override", "compute.gpu.min_replicas=0"))
	assert.JSONEq(t, `{"uc_model": "main.models.qwen", "endpoint_name": "qwen-chat", "model_version": "3",
		"compute": {"gpu": {"accelerator_type": "GPU_1xA10", "min_replicas": 0, "max_replicas": 2}}}`, dryRunPlanJSON(t, &buf))

	// A file without compute has none in the plan, only the default compute serving uses.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig, "dry-run", "true"))
	assert.JSONEq(t, `{"uc_model": "main.models.qwen", "endpoint_name": "qwen-chat", `+defaultComputeJSON+`}`, dryRunPlanJSON(t, &buf))

	// A command that replaces the registered one is part of the plan.
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", commandServeConfig, "dry-run", "true"))
	assert.JSONEq(t, `{"uc_model": "main.models.qwen", "endpoint_name": "qwen-chat", "engine": {"command": "python serve.py --context 4096"}, `+defaultComputeJSON+`}`, dryRunPlanJSON(t, &buf))
	buf.Reset()
	require.NoError(t, runServeCmd(t, flags.OutputText, &buf, "", commandServeConfig, "dry-run", "true"))
	assert.Contains(t, buf.String(), "Dry run: engine.command would start the model server, in place of the command the version was registered with. Serving checks that the version was registered with one.")
}

// A compute block with nothing in it is in the plan as written, next to the default
// compute serving uses for it.
func TestServeDryRunPlanWithAnEmptyComputeBlock(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig+"compute: {}\n", "dry-run", "true"))
	assert.JSONEq(t, `{"uc_model": "main.models.qwen", "endpoint_name": "qwen-chat", "compute": {}, `+defaultComputeJSON+`}`, dryRunPlanJSON(t, &buf))
}

// Compute set by --override is compute in the config even when no file names it, so the
// plan has no default compute, and the text says the compute is in the config.
func TestServeDryRunOverridesThatSetComputeHaveNoDefault(t *testing.T) {
	const wantPlan = `{"uc_model": "main.models.qwen", "endpoint_name": "qwen-chat", "compute": {"gpu": {"min_replicas": 2}}}`

	var buf bytes.Buffer
	require.NoError(t, runServeCmd(t, flags.OutputJSON, &buf, "", minimalServeConfig, "dry-run", "true", "override", "compute.gpu.min_replicas=2"))
	assert.JSONEq(t, wantPlan, dryRunPlanJSON(t, &buf))

	buf.Reset()
	require.NoError(t, runModelCmd(t, newServeCommand(), flags.OutputJSON, &buf, "",
		"uc-model", "main.models.qwen", "endpoint-name", "qwen-chat", "dry-run", "true", "override", "compute.gpu.min_replicas=2"))
	assert.JSONEq(t, wantPlan, dryRunPlanJSON(t, &buf))

	buf.Reset()
	require.NoError(t, runModelCmd(t, newServeCommand(), flags.OutputText, &buf, "",
		"uc-model", "main.models.qwen", "endpoint-name", "qwen-chat", "dry-run", "true", "override", "compute.gpu.min_replicas=2"))
	assert.Equal(t, "Override: setting compute.gpu.min_replicas to 2\n"+
		"Dry run: would serve the newest READY version of main.models.qwen on endpoint qwen-chat, on the compute in the config. Serving checks that the version can run on it.\n"+
		"Dry run: configuration for endpoint \"qwen-chat\" is valid; nothing was changed.\n", buf.String())
}

// dryRunPlanJSON is the plan of a dry run's JSON output, as printed.
func dryRunPlanJSON(t *testing.T, buf *bytes.Buffer) string {
	t.Helper()
	var got struct {
		Data struct {
			Plan json.RawMessage `json:"plan"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	return string(got.Data.Plan)
}

func TestServeFlagValidation(t *testing.T) {
	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputText, &buf, "", minimalServeConfig, "timeout", "0s", "dry-run", "true")
	assert.ErrorContains(t, err, "--timeout must be positive")
}

func TestServeResumeCommand(t *testing.T) {
	abs, err := filepath.Abs("my serve.yaml")
	require.NoError(t, err)
	opts := serveOptions{file: "my serve.yaml", overrides: []string{"compute.gpu.max_replicas=4"}, endpoint: "other"}
	assert.Equal(t,
		"databricks air serve -f "+shellquote.BashArg(filepath.ToSlash(abs))+" --override 'compute.gpu.max_replicas=4' --endpoint-name other --model-version 4 --watch -p dev",
		serveResumeCommand("dev", opts, "4", false, nil))

	assert.Equal(t,
		"databricks air serve --uc-model a.b.c --endpoint-name ep --model-version 2 --watch",
		serveResumeCommand("", serveOptions{ucModel: "a.b.c", endpoint: "ep", timeout: defaultServeTimeout}, "2", false, nil))

	assert.Equal(t,
		"databricks air serve --uc-model a.b.c --endpoint-name ep --model-version 2 --watch --timeout 3h0m0s -o json -p dev",
		serveResumeCommand("dev", serveOptions{ucModel: "a.b.c", endpoint: "ep", timeout: 3 * time.Hour}, "2", true, nil))
}

func TestServeHelpSaysAnUpdateReplacesTheConfiguration(t *testing.T) {
	assert.Contains(t, newServeCommand().Long, "Updating an existing endpoint replaces its configuration instead of merging\ninto it")
}

func TestServeHelpDocumentsAField(t *testing.T) {
	var out strings.Builder
	cmd := newServeCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h", "config.compute"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "config.compute\n  Compute to serve on")
	assert.Contains(t, out.String(), "model_units")

	out.Reset()
	cmd = newServeCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h", "config"})
	require.NoError(t, cmd.Execute())
	// The coding agent skill writes run YAML, so the serve help leaves it out.
	assert.NotContains(t, out.String(), "databricks-ai-runtime")
}

func TestEndpointQueryURL(t *testing.T) {
	tests := []struct {
		task string
		want string
	}{
		{
			task: "llm/v1/chat",
			want: "https://h/serving-endpoints/ep/invocations",
		},
		{
			task: taskAudioTranscriptions,
			want: "https://h/serving-endpoints/ep/audio/transcriptions",
		},
		{
			task: taskAudioTranslations,
			want: "https://h/serving-endpoints/ep/audio/translations",
		},
		{
			want: "https://h/serving-endpoints/ep/invocations",
		},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, endpointQueryURL("https://h/", "ep", tt.task))
	}
}

func TestStoppedBeforeServing(t *testing.T) {
	cfg := &serveConfig{Endpoint: "qwen-chat"}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	err := stoppedBeforeServing(canceled, cfg, fmt.Errorf("listing the versions of main.models.qwen: %w", context.Canceled))
	assert.ErrorIs(t, err, errInterrupted)
	assert.EqualError(t, err, "air serve was interrupted before changing endpoint qwen-chat, which is unchanged")
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "INTERRUPTED", code)
	assert.True(t, retryable)

	boom := errors.New("boom")
	assert.Equal(t, boom, stoppedBeforeServing(t.Context(), cfg, boom))
}

func TestServeIsHidden(t *testing.T) {
	assert.True(t, newServeCommand().Hidden)
}

// A flag the command rejects exits 2, in JSON mode as in text mode.
func TestServeArgumentErrorsAreUsageErrors(t *testing.T) {
	srv, _ := serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)
	for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
		for _, flagValues := range [][]string{
			{"uc-model", "main.models.qwen", "endpoint-name", "ep", "model-version", "abc"},
			{"uc-model", "main.models.qwen"},
		} {
			var buf bytes.Buffer
			err := runModelCmd(t, newServeCommand(), out, &buf, srv.URL, flagValues...)
			require.Error(t, err)
			assert.Equal(t, exitcode.Usage, root.ExitStatus(err), "%s %v", out, flagValues)
		}
	}
}

// Behind another update for this command's own version, on other compute, the wait is
// as it was on main: its line, its timeout and its notice show nothing of that update,
// though it is the same version.
func TestServeWaitBehindTheSameVersionOnOtherComputeIsUnchanged(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	// The pending version is on GPU_LARGE, other compute than this command's GPU_1xA10 (GPU_MEDIUM).
	other := observe(fixedReplicaEntity("3"))
	other.WorkloadType = "GPU_LARGE"
	other.State = &creatingState
	existing := endpointServing(fixedReplicaEntity("2"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{other}, StartTime: time.Now().Add(-37 * time.Minute).UnixMilli()}
	endpoints := newFakeEndpoints(t, existing)
	srv, _ := serveServer(t, endpoints, commandMLmodel)
	// Version 3 on one GPU_1xA10 replica.
	config := minimalServeConfig + "model_version: 3\ncompute:\n  gpu:\n    accelerator_type: GPU_1xA10\n    min_replicas: 1\n    max_replicas: 1\n"

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	err := runModelCmdIn(t, ctx, newServeCommand(), flags.OutputJSON, &stdout, srv.URL,
		"file", writeConfigFile(t, "serve.yaml", config), "watch", "true", "timeout", "1500ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	lines := progressLines(stderr.String())
	require.NotEmpty(t, lines, "stderr: %s", stderr.String())
	for _, line := range lines {
		if strings.HasPrefix(line, "Waiting for endpoint qwen-chat, ") {
			continue
		}
		assert.Regexp(t, `^Waiting for endpoint qwen-chat \(NOT_READY, IN_PROGRESS\), \d+s so far$`, line)
	}
	assert.NotContains(t, stderr.String(), "Deploying served entities")
	assert.NotContains(t, stderr.String(), "hasn't become ready")

	var got errorEnvelope
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Contains(t, got.Error.Message, "air serve timed out while serving on endpoint qwen-chat. Any update it started keeps going; to continue, run:\n  databricks air serve -f ")
	assert.NotContains(t, got.Error.Message, "Last seen")
	assert.NotContains(t, got.Error.Message, "serving-endpoints logs")
}

// shortenNotice makes the notice's threshold d, for a test that waits past it.
func shortenNotice(t *testing.T, d time.Duration) {
	t.Helper()
	original := slowUpdateNoticeAfter
	slowUpdateNoticeAfter = d
	t.Cleanup(func() { slowUpdateNoticeAfter = original })
}

// A wait behind another update that runs past the notice's threshold, and then this
// command's own update, counts the own update's time from its own wait: its first line is
// near zero, and no notice fires for the own update, which is seconds old.
//
// The test ends each phase by read, not by the clock. The other update is still in progress
// at the first three reads and finishes at the fourth. The SDK waits a second and then two
// before its second and third polls, so the fourth read is at least 3.1 s in, against a
// threshold of 2 s. This command's update is in progress at its first read, and the notice
// is judged there: that read follows its own wait's start at once, so its time is near zero
// however loaded the machine is. The update is ready at the sixth read.
func TestServeOwnUpdateAfterAWaitBehindAnother(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	shortenNotice(t, 2*time.Second)
	// The other update started 12 minutes ago: a clock counting from it would show that.
	endpoints := newFakeEndpoints(t, otherUpdateEndpoint(time.Now().Add(-12*time.Minute).UnixMilli()))
	endpoints.pendingUpdates = true
	// This command's update is in progress once accepted, until the sixth read ends it.
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	endpoints.onRead = func(read int) {
		switch read {
		case 4:
			endpoints.endpoint.State = &serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating}
			endpoints.endpoint.PendingConfig = nil
		case 6:
			endpoints.endpoint.Config = &endpointConfig{ServedEntities: endpoints.endpoint.PendingConfig.ServedEntities}
			endpoints.endpoint.PendingConfig = nil
			endpoints.endpoint.State = &readyState
		}
	}
	srv, _ := serveServer(t, endpoints, commandMLmodel)

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	// The timeout is only a backstop: the wait ends at the sixth read.
	require.NoError(t, runModelCmdIn(t, ctx, newServeCommand(), flags.OutputJSON, &stdout, srv.URL,
		"file", writeConfigFile(t, "serve.yaml", minimalServeConfig), "watch", "true", "timeout", "1m"))
	assert.Equal(t, "READY", serveJSON(t, &stdout).Status)

	lines := progressLines(stderr.String())
	require.NotEmpty(t, lines, "stderr: %s", stderr.String())
	var own []string
	for _, line := range lines {
		if strings.Contains(line, "Deploying served entities.") {
			own = append(own, line)
			continue
		}
		// Behind the other update the line is as it always was: the time waited, no age.
		assert.Regexp(t, `^Waiting for endpoint qwen-chat(| \((NOT_READY|READY), (IN_PROGRESS|NOT_UPDATING)\)), \d+s so far$`, line)
	}
	require.NotEmpty(t, own, "stderr: %s", stderr.String())
	// The first line of the own wait is near zero, not the three seconds it waited behind.
	assert.Regexp(t, `, [01]s so far: Deploying served entities\.$`, own[0])
	assert.NotContains(t, stderr.String(), "hasn't become ready")
}

// A bad --override or --endpoint-name is a usage error, before the server is asked about the endpoint.
func TestServeOverrideAndEndpointNameErrorsAreUsageErrors(t *testing.T) {
	srv, _ := serveServer(t, newFakeEndpoints(t, nil), commandMLmodel)
	for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
		for _, flagValues := range [][]string{
			{"override", "bogus=1"},
			{"uc-model", "main.models.qwen", "endpoint-name", "qwen chat"},
			// A name the server refuses to create: it is checked after the lookup, before the create.
			{"uc-model", "main.models.qwen", "endpoint-name", "databricks-qwen"},
		} {
			var buf bytes.Buffer
			err := runModelCmd(t, newServeCommand(), out, &buf, srv.URL, flagValues...)
			require.Error(t, err)
			assert.Equal(t, exitcode.Usage, root.ExitStatus(err), "%s %v", out, flagValues)
		}
	}
}

// A wait that runs out of --timeout is transient, as the envelope's TIMEOUT code says.
func TestServeTimeoutIsTransient(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	existing := endpointServing(fixedReplicaEntity("2"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	other := observe(fixedReplicaEntity("3"))
	other.WorkloadType = "GPU_LARGE"
	other.State = &creatingState
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{other}, StartTime: time.Now().Add(-37 * time.Minute).UnixMilli()}
	srv, _ := serveServer(t, newFakeEndpoints(t, existing), commandMLmodel)
	config := minimalServeConfig + "model_version: 3\ncompute:\n  gpu:\n    accelerator_type: GPU_1xA10\n    min_replicas: 1\n    max_replicas: 1\n"

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	err := runModelCmdIn(t, ctx, newServeCommand(), flags.OutputJSON, &stdout, srv.URL,
		"file", writeConfigFile(t, "serve.yaml", config), "watch", "true", "timeout", "1500ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	var got errorEnvelope
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Equal(t, exitcode.Transient, root.ExitStatus(err))
}

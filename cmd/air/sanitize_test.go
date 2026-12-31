package aircmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An OSC set-title, a CSI clear-screen, an SGR color code and a carriage return
// in one value, and how it is shown.
const (
	controlPayload = "x\x1b]0;pwned\x07y\x1b[2J\x1b[31mz\rw"
	controlEscaped = `x\u001b]0;pwned\u0007y\u001b[2J\u001b[31mz\rw`
)

func TestColorizeConfigEscapesControlCharacters(t *testing.T) {
	// A raw ESC makes the YAML parser reject the config, so it is shown as stored.
	body := reformatYAMLForDisplay([]byte("command: |\n  echo " + controlPayload + "\n\techo done\n"))
	p, plain := asciiPalette(t)
	assert.Equal(t, "command: |\n  echo "+controlEscaped+"\n    echo done\n", plain(colorizeConfig(p, body)))
}

func TestEmitNoLogsEscapesControlCharacters(t *testing.T) {
	status := logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAIL\x1b[2J\x1b[31mED", stateMessage: controlPayload}

	var text bytes.Buffer
	emitNoLogs(&text, logRequest{runID: 1, attempt: -1}, status)
	assert.Equal(t, `No logs available for run 1. Run terminated in state FAIL\u001b[2J\u001b[31mED: `+controlEscaped+"\n", text.String())

	// JSON output keeps the message as the server sent it, escaped by the encoder.
	var js bytes.Buffer
	emitNoLogs(&js, logRequest{runID: 1, attempt: -1, jsonOutput: true}, status)
	assert.Contains(t, js.String(), `x\u001b]0;pwned\u0007y\u001b[2J\u001b[31mz\rw`)
}

func TestEmitNoLogsEscapesControlCharactersInThePreemptedOutcome(t *testing.T) {
	// Attempt 0 was preempted; its message is the task's termination details or
	// state message, as the server sent it.
	status := logRunStatus{lifeCycleState: "RUNNING", latestAttempt: 1, attemptOutcomes: map[int]attemptOutcome{
		0: {resultState: string(resultStatePreempted), message: controlPayload},
	}}

	var text bytes.Buffer
	emitNoLogs(&text, logRequest{runID: 1, attempt: 0}, status)
	assert.Equal(t, "No logs available for run 1, attempt 0. That attempt was preempted and requeued as a new attempt: "+controlEscaped+"\n", text.String())

	// JSON output keeps the message as the server sent it, escaped by the encoder.
	var js bytes.Buffer
	emitNoLogs(&js, logRequest{runID: 1, attempt: 0, jsonOutput: true}, status)
	assert.Contains(t, js.String(), `requeued as a new attempt: x\u001b]0;pwned\u0007y\u001b[2J\u001b[31mz\rw`)
}

func TestTerminationReasonLineEscapesControlCharacters(t *testing.T) {
	p, plain := asciiPalette(t)
	assert.Equal(t, "Failure reason: "+controlEscaped, plain(terminationReasonLine(p, "FAILED", controlPayload)))
	assert.Equal(t, "Cancel reason: "+controlEscaped, plain(terminationReasonLine(p, "CANCELED", controlPayload)))
	assert.Equal(t, "Preemption reason: "+controlEscaped, plain(terminationReasonLine(p, "PREEMPTED", controlPayload)))
}

func TestDisplayCancelPreviewEscapesControlCharacters(t *testing.T) {
	// Colors on, so that the color code in each value is not escaped by LogString.
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, io.Discard, &stderr))
	displayCancelPreview(ctx, []listRow{{RunID: "1", Experiment: controlPayload + "\n2\tfake"}}, map[string][]string{"1": {"train\x1b[31m\n3\tfake"}}, "https://h.test")
	assert.Equal(t, "\nWorkspace: https://h.test\nFound 1 active run(s) to cancel:\n\n"+
		"Run ID  Experiment                                              AI Runtime tasks          Started\n"+
		"1       "+controlEscaped+`\n2\tfake  train\u001b[31m\n3\tfake  N/A`+"\n\n", stderr.String())
}

func TestRenderPoolsEscapeControlCharacters(t *testing.T) {
	var table bytes.Buffer
	renderPoolTable(&table, []poolRow{{ID: controlPayload, AcceleratorType: controlPayload}})
	assert.Equal(t, "ID                                       ACCELERATOR    RESERVED\n"+
		controlEscaped+" "+controlEscaped+" 0\n", table.String())

	var detail bytes.Buffer
	renderPoolDetail(&detail, poolDetailData{ID: controlPayload, AcceleratorType: controlPayload})
	assert.Equal(t, "Pool ID:                 "+controlEscaped+"\n"+
		"Accelerator Type:        "+controlEscaped+"\n"+
		"Reserved Accelerators:   0\n"+
		"Used Accelerators:       N/A\n"+
		"Idle Accelerators:       N/A\n", detail.String())

	var workloads bytes.Buffer
	renderPoolWorkloads(&workloads, []poolWorkloadsData{{
		ID:        controlPayload,
		Workloads: []poolWorkloadRow{{State: controlPayload, Owner: "o\tfake\nrow", JobRunID: "7"}},
	}})
	assert.NotContains(t, workloads.String(), "\x1b")
	assert.Contains(t, workloads.String(), controlEscaped)
	// A tab or newline in a cell would add a column or a row.
	lines := strings.Split(strings.TrimSuffix(workloads.String(), "\n"), "\n")
	require.Len(t, lines, 5, workloads.String())
	assert.Contains(t, lines[4], `o\tfake\nrow`)
}

func TestModelServingMessagesEscapeControlCharacters(t *testing.T) {
	cfg := &registerConfig{UCModel: "main.models.qwen"}
	registering := &registerModelPackageResponse{ModelVersion: controlPayload}
	copying := &registerModelPackageResponse{
		ModelVersion:  "3",
		StagingStatus: &modelStagingStatus{ModelArtifact: &artifactStagingStatus{State: controlPayload}},
	}
	finalizing := &registerModelPackageResponse{
		ModelVersion:  controlPayload,
		StagingStatus: &modelStagingStatus{ModelArtifact: &artifactStagingStatus{State: stagingStateSucceeded}},
	}
	copyingVersion := &registerModelPackageResponse{
		ModelVersion:  controlPayload,
		StagingStatus: &modelStagingStatus{ModelArtifact: &artifactStagingStatus{State: stagingStateInProgress}},
	}

	served := []observedEntity{{EntityName: "main.models.other", EntityVersion: controlPayload}, {EntityName: controlPayload}}
	endpoint := &servingEndpoint{Name: controlPayload, Config: &endpointConfig{ServedEntities: served}}
	dedicated := &servingEndpoint{Name: controlPayload, Config: &endpointConfig{ServedEntities: []observedEntity{{EntityName: "main.models.qwen", ComputeProfile: "p"}}}}
	_, servesErr := checkServes(endpoint, servedEntity{EntityName: "main.models.qwen", EntityVersion: "3"})
	withVars := &servingEndpoint{Config: &endpointConfig{ServedEntities: []observedEntity{{EnvironmentVars: map[string]string{controlPayload: "v"}}}}}

	entity := servedEntity{EntityName: "main.models.qwen", EntityVersion: "3"}

	assert.Equal(t, "Registering version "+controlEscaped+" of main.models.qwen…", registrationProgress(cfg, registering))
	assert.Equal(t, "Copying the weights into version 3 of main.models.qwen ("+controlEscaped+")…", registrationProgress(cfg, copying))
	assert.Equal(t, "Copying the weights into version "+controlEscaped+" of main.models.qwen (IN_PROGRESS)…", registrationProgress(cfg, copyingVersion))
	assert.Equal(t, "Finalizing version "+controlEscaped+" of main.models.qwen…", registrationProgress(cfg, finalizing))
	assert.Equal(t, controlEscaped, describeEntities(served[1:]))
	assert.Equal(t, "version "+controlEscaped+" of main.models.other", describeEntities(served[:1]))
	assert.EqualError(t, servesErr, "endpoint "+controlEscaped+" was changed to serve version "+controlEscaped+" of main.models.other and "+controlEscaped+" while air serve waited for it")
	assert.EqualError(t, checkKind(dedicated, false), "endpoint "+controlEscaped+" serves on dedicated compute, and this version is served on serving compute; an endpoint can't change between the two, so set endpoint_name to another name")
	assert.EqualError(t, checkReplaceable(endpoint, "main.models.qwen"), "endpoint "+controlEscaped+" serves version "+controlEscaped+" of main.models.other and "+controlEscaped+", and air serve replaces only a single version of main.models.qwen; set endpoint_name to another name, or change this endpoint with databricks serving-endpoints update-config")
	assert.Equal(t, "Warning: updating endpoint "+controlEscaped+" replaces its configuration instead of merging into it. It will serve only version 3 of main.models.qwen, on the config's compute, with no environment variables.", replaceWarning(controlPayload, entity, &servingEndpoint{}))
	assert.Equal(t, "Warning: updating endpoint qwen-chat replaces its configuration instead of merging into it. It will serve only version 3 of main.models.qwen, on the config's compute, and its environment variables "+controlEscaped+" are removed.", replaceWarning("qwen-chat", entity, withVars))
}

func TestServeEscapesControlCharactersInVersionStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 5, "status": controlPayload})
	}))
	t.Cleanup(srv.Close)

	err := checkVersionReady(t.Context(), newTestWorkspaceClient(t, srv.URL), "main.models.qwen", "5")
	assert.EqualError(t, err, "version 5 of main.models.qwen is "+controlEscaped+", not READY, so it can't be served; register one with databricks air models register, or leave out model_version to serve the newest READY version")
}

// stripControl stays for air commands still in review: they get escaping too.
func TestStripControlEscapes(t *testing.T) {
	assert.Equal(t, controlEscaped, stripControl(controlPayload))
}

func TestMLflowRunLabelEscapesTheRunIDFallback(t *testing.T) {
	// The name lookup found nothing, so the label is the run ID from get-output.
	assert.Equal(t, controlEscaped, mlflowRunLabel("", controlPayload, 0))
	assert.Equal(t, "…u001b[31mz\\rw", mlflowRunLabel("", controlPayload, 14))
}

func TestOutputLineRemovesColorsAndEscapesTheRest(t *testing.T) {
	// A model server's colors are dropped; anything else that acts on the terminal is shown escaped.
	assert.Equal(t, `error: x\u001b]0;pwned\u0007 \u001b[2Jdone`, outputLine("\x1b[31merror:\x1b[0m x\x1b]0;pwned\x07\n\x1b[2Jdone"))
	assert.Equal(t, `x\u001b[31my`, oneLine("x\x1b[31my"))
}

// A value of only control characters was empty once they were removed, so it counted as
// missing. Escaped, it would show as escapes where nothing was shown before; it still
// counts as missing.
func TestControlOnlyValuesAreMissing(t *testing.T) {
	for _, s := range []string{"\x07", "\x1b[2J\x07", " \x1b]0;title\x07 "} {
		headline, details := normalizeStatusMessageParts("STATUS:" + s)
		assert.Empty(t, headline, "%q", s)
		assert.Empty(t, details, "%q", s)
		headline, details = normalizeStatusMessageParts("STATUS:Finding compute\n" + s + "\n" + s)
		assert.Equal(t, "Finding compute...", headline)
		assert.Empty(t, details, "%q", s)
		assert.Empty(t, normalizeStatusMessage("STATUS:"+s))

		assert.Empty(t, cleanFailureMessage(s), "%q", s)
		assert.Empty(t, oneLine(s), "%q", s)
		assert.Empty(t, outputLine(s), "%q", s)
		assert.Empty(t, stripControl(s), "%q", s)
		assert.Empty(t, shownOneLine(s), "%q", s)
	}
	// Detail lines with text keep their order around a dropped line.
	_, details := normalizeStatusMessageParts("STATUS:Finding compute\nQueue position: 3.\n\x07\nWait: 3h.")
	assert.Equal(t, "Queue position: 3.\n\nWait: 3h.", details)
}

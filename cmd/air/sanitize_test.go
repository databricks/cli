package aircmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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

func assertControlEscaped(t *testing.T, out string) {
	t.Helper()
	assert.NotContains(t, out, "\x1b")
	assert.NotContains(t, out, "\x07")
	assert.NotContains(t, out, "\r")
	assert.Contains(t, out, controlEscaped)
}

func TestOSC8(t *testing.T) {
	assert.Equal(t, "\x1b]8;;https://h.test/a\x1b\\label\x1b]8;;\x1b\\", osc8("https://h.test/a", "label"))
	// A control character in the target would end the sequence early.
	assert.Equal(t, "label", osc8("https://h.test/a\x07\x1b[2J\x1b[31m", "label"))
	assert.Equal(t, "label", osc8("https://h.test/a\x1b\\", "label"))
	// A raw C1 byte is a control character to a terminal in 8-bit mode.
	assert.Equal(t, "label", osc8("https://h.test/a\x9c", "label"))
}

func TestColorizeConfigEscapesControlCharacters(t *testing.T) {
	// A raw ESC makes the YAML parser reject the config, so it is shown as stored.
	body := reformatYAMLForDisplay([]byte("command: |\n  echo " + controlPayload + "\n\techo done\n"))
	out := colorizeConfig(asciiPalette(t), body)
	assertControlEscaped(t, out)
	assert.Contains(t, out, "echo done")
}

func TestEmitNoLogsEscapesControlCharacters(t *testing.T) {
	status := logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAIL\x1b[2J\x1b[31mED", stateMessage: controlPayload}

	var text bytes.Buffer
	emitNoLogs(&text, logRequest{runID: 1, attempt: -1}, status)
	assertControlEscaped(t, text.String())
	assert.Contains(t, text.String(), `in state FAIL\u001b[2J\u001b[31mED`)

	// JSON output keeps the message as the server sent it, escaped by the encoder.
	var js bytes.Buffer
	emitNoLogs(&js, logRequest{runID: 1, attempt: -1, jsonOutput: true}, status)
	assert.Contains(t, js.String(), `x\u001b]0;pwned\u0007y\u001b[2J\u001b[31mz\rw`)
}

func TestDisplayCancelPreviewEscapesControlCharacters(t *testing.T) {
	// Colors on, so that the color code in each value is not escaped by LogString.
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIO(nil, io.Discard, &stderr))
	displayCancelPreview(ctx, []listRow{{RunID: "1", Experiment: controlPayload + "\n2\tfake"}}, map[string][]string{"1": {"train\x1b[31m\n3\tfake"}}, "https://h.test")
	assertControlEscaped(t, stderr.String())
	assert.Contains(t, stderr.String(), controlEscaped+`\n2\tfake`)
	assert.Contains(t, stderr.String(), `train\u001b[31m\n3\tfake`)
}

func TestRenderPoolsEscapeControlCharacters(t *testing.T) {
	var table bytes.Buffer
	renderPoolTable(&table, []poolRow{{ID: controlPayload, AcceleratorType: controlPayload}})
	assertControlEscaped(t, table.String())

	var detail bytes.Buffer
	renderPoolDetail(&detail, poolDetailData{ID: controlPayload, AcceleratorType: controlPayload})
	assertControlEscaped(t, detail.String())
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

	for name, out := range map[string]string{
		"registering":                           registrationProgress(cfg, registering),
		"copying, state":                        registrationProgress(cfg, copying),
		"copying, version":                      registrationProgress(cfg, copyingVersion),
		"finalizing":                            registrationProgress(cfg, finalizing),
		"served entity name":                    describeEntities(served[1:]),
		"served entity version":                 describeEntities(served[:1]),
		"endpoint changed while waiting":        servesErr.Error(),
		"endpoint of the other kind":            checkKind(dedicated, false).Error(),
		"endpoint serving another model":        checkReplaceable(endpoint, "main.models.qwen").Error(),
		"replace warning, endpoint name":        replaceWarning(controlPayload, servedEntity{EntityName: "main.models.qwen", EntityVersion: "3"}, &servingEndpoint{}),
		"replace warning, environment variable": replaceWarning("qwen-chat", servedEntity{EntityName: "main.models.qwen", EntityVersion: "3"}, withVars),
	} {
		t.Run(name, func(t *testing.T) { assertControlEscaped(t, out) })
	}
}

func TestServeEscapesControlCharactersInVersionStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 5, "status": controlPayload})
	}))
	t.Cleanup(srv.Close)

	err := checkVersionReady(t.Context(), newTestWorkspaceClient(t, srv.URL), "main.models.qwen", "5")
	require.Error(t, err)
	assertControlEscaped(t, err.Error())
}

// stripControl stays for air commands still in review: they get escaping too.
func TestStripControlEscapes(t *testing.T) {
	assert.Equal(t, controlEscaped, stripControl(controlPayload))
}

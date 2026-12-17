package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// registerServer serves registerModelPackage with responses, and the staging status
// and finalizeModelPackage with their defaults.
func registerServer(t *testing.T, responses ...string) (*httptest.Server, *fakeModelServing) {
	t.Helper()
	fake := newFakeModelServing(t, responses...)
	return fake.start(), fake
}

// runModelCmd runs cmd with the given flags. An empty srvURL runs it without a
// workspace client, as --dry-run does. A dry run reads the config file for the
// profile it checks, so the command gets a file of its own, which doesn't exist.
func runModelCmd(t *testing.T, cmd *cobra.Command, out flags.Output, buf *bytes.Buffer, srvURL string, flagValues ...string) error {
	t.Helper()
	t.Setenv("DATABRICKS_CONFIG_FILE", filepath.Join(t.TempDir(), "databrickscfg"))
	return execModelCmd(t, cmd, out, buf, srvURL, flagValues...)
}

// execModelCmd is runModelCmd without the config file: the environment decides which
// config file the command reads.
func execModelCmd(t *testing.T, cmd *cobra.Command, out flags.Output, buf *bytes.Buffer, srvURL string, flagValues ...string) error {
	t.Helper()
	// JSON tests parse buf, so stderr's progress lines go elsewhere.
	var stderr io.Writer = buf
	if out == flags.OutputJSON {
		stderr = io.Discard
	}
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewIO(t.Context(), out, nil, buf, stderr, "", ""))
	return runModelCmdIn(t, ctx, cmd, out, buf, srvURL, flagValues...)
}

// runModelCmdIn runs cmd in ctx with the given flags, writing its stdout to buf. An
// empty srvURL runs it without a workspace client, as --dry-run does.
func runModelCmdIn(t *testing.T, ctx context.Context, cmd *cobra.Command, out flags.Output, buf *bytes.Buffer, srvURL string, flagValues ...string) error {
	t.Helper()
	cmd = withOutput(cmd, out)
	for i := 0; i < len(flagValues); i += 2 {
		require.NoError(t, cmd.Flags().Set(flagValues[i], flagValues[i+1]))
	}
	if srvURL != "" {
		ctx = cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srvURL))
	}
	cmd.SetContext(ctx)
	cmd.SetOut(buf)
	return cmd.RunE(cmd, nil)
}

// shortenProgress makes a wait print a progress line every interval, so a short test
// sees several.
func shortenProgress(t *testing.T, interval time.Duration) {
	t.Helper()
	original := modelProgressInterval
	modelProgressInterval = interval
	t.Cleanup(func() { modelProgressInterval = original })
}

// progressLines returns the lines of stderr that report a wait, which say how long it
// has run.
func progressLines(stderr string) []string {
	var lines []string
	for line := range strings.SplitSeq(strings.TrimSpace(stderr), "\n") {
		if strings.Contains(line, " so far") {
			lines = append(lines, line)
		}
	}
	return lines
}

// runRegisterCmd runs `air models register` on config with the given flags.
func runRegisterCmd(t *testing.T, out flags.Output, buf *bytes.Buffer, srvURL, config string, flagValues ...string) error {
	t.Helper()
	flagValues = append([]string{"file", writeConfigFile(t, "register.yaml", config)}, flagValues...)
	return runModelCmd(t, newRegisterCommandWithPollInterval(time.Millisecond), out, buf, srvURL, flagValues...)
}

func TestRegisterCommandJSON(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1"))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, registerResult{
		Status:         "READY",
		UCModel:        "main.models.qwen",
		ModelVersion:   "3",
		ModelID:        "m-1",
		IdempotencyKey: "key-1",
	}, got.Data)

	bodies := fake.requests()
	require.Len(t, bodies, 1)
	assert.Equal(t, "key-1", bodies[0].IdempotencyKey)
	assert.Equal(t, "/Volumes/main/models/weights/qwen3_8b", bodies[0].ModelSource)
	assert.Equal(t, []finalizeModelPackageRequest{{UCModel: "main.models.qwen", ModelVersion: "3"}}, fake.finalizeRequests)
}

func TestRegisterCommandText(t *testing.T) {
	srv, _ := registerServer(t, stagingReady)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	out := buf.String()
	assert.Contains(t, out, "Registering a version of main.models.qwen with idempotency key ")
	assert.Contains(t, out, "Version 3 of main.models.qwen is ready. To serve it, run:\n  databricks air serve --uc-model main.models.qwen --endpoint-name <endpoint> --model-version 3\n")
	assert.NotContains(t, out, "Warning")
}

// An empty folder is refused before anything is registered: the server would accept
// it and fail only when it copies the weights.
func TestRegisterRefusesAnEmptySourceFolder(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)
	fake.sourceListing = emptyListing

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.False(t, got.Error.Retryable)
	assert.Equal(t, "model_source /Volumes/main/models/weights/qwen3_8b is empty: copy the checkpoint's files into it, then register", got.Error.Message)
	assert.Empty(t, fake.requests())

	// A folder the flag gave is named by the flag.
	buf.Reset()
	err = runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "model-source", "/Volumes/main/models/weights/other")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "--model-source /Volumes/main/models/weights/other is empty: copy the checkpoint's files into it, then register", got.Error.Message)
	assert.Empty(t, fake.requests())
}

// A folder the caller may not list is left to the server, which reads it itself.
func TestRegisterLeavesAFolderItCannotListToTheServer(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)
	fake.sourceListing = forbiddenResponse

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	assert.Len(t, fake.requests(), 1)
	assert.Equal(t, 1, fake.listings())
}

// A registration continued with its key may have copied its weights already, and a
// new key can't be told from one that is continued, so with a key this only warns.
func TestRegisterWarnsAboutAnEmptySourceFolderWhenGivenAKey(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)
	fake.sourceListing = emptyListing

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1"))
	assert.Contains(t, buf.String(), "Warning: model_source /Volumes/main/models/weights/qwen3_8b is empty. Unless this registration has copied its weights already, it fails when it copies them.")
	assert.Len(t, fake.requests(), 1)
}

// A folder that doesn't exist isn't an empty one: the CLI registers anyway.
func TestRegisterLeavesAMissingFolderToTheServer(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)
	fake.sourceListing = notFoundResponse

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	assert.NotContains(t, buf.String(), "is empty")
	assert.Len(t, fake.requests(), 1)
	assert.Equal(t, 1, fake.listings())
}

// A listing that outlasts --timeout ends the command before it registers anything,
// so there is nothing to continue.
func TestRegisterStopsBeforeRegisteringWhenTheListingOutlastsTheTimeout(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)
	fake.sourceListing = hangingResponse

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "timeout", "300ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Equal(t, "air models register timed out before it registered anything", got.Error.Message)
	assert.Empty(t, fake.requests())
	assert.Equal(t, 1, fake.listings())
}

// The dry run needs no workspace, so it doesn't look at the folder.
func TestRegisterDryRunDoesNotListTheFolder(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)
	fake.sourceListing = emptyListing

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "dry-run", "true"))
	assert.Zero(t, fake.listings())
	assert.Empty(t, fake.requests())
}

func TestRegisterDedicatedFromFlags(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)

	var buf bytes.Buffer
	require.NoError(t, runModelCmd(t, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputJSON, &buf, srv.URL,
		"model-source", "/Volumes/main/models/weights/gemma", "uc-model", "main.models.gemma"))
	bodies := fake.requests()
	require.Len(t, bodies, 1)
	assert.Nil(t, bodies[0].Engine)
	assert.Equal(t, "/Volumes/main/models/weights/gemma", bodies[0].ModelSource)
	assert.Equal(t, "main.models.gemma", bodies[0].UCModel)
}

func TestRegisterWarnsWhenTheEnvironmentFailedToStage(t *testing.T) {
	environmentFailed := strings.Replace(stagingReady, `"environment_artifact": {"state": "SUCCEEDED"}`, `"environment_artifact": {"state": "FAILED"}`, 1)
	srv, _ := registerServer(t, environmentFailed)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	assert.Contains(t, buf.String(), "Warning: the version's serving environment couldn't be prepared ahead of time")

	buf.Reset()
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
	assert.Contains(t, buf.String(), `"environment_staging_failed": true`)
}

func TestRegisterWarnsWhenTheFinalizedEnvironmentFailedToStage(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)
	fake.finalizations = []string{strings.Replace(finalizedResponse, `"environment_artifact": {"state": "IN_PROGRESS"}`, `"environment_artifact": {"state": "FAILED"}`, 1)}

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	assert.Contains(t, buf.String(), "Warning: the version's serving environment couldn't be prepared ahead of time")
}

func TestRegisterUsesTheFlagKeyElseANewOne(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "from-flag"))
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
	bodies := fake.requests()
	require.Len(t, bodies, 2)
	assert.Equal(t, "from-flag", bodies[0].IdempotencyKey)
	assert.Regexp(t, registrationKeyRe(), bodies[1].IdempotencyKey)
	assert.NotEqual(t, "from-flag", bodies[1].IdempotencyKey)
}

func TestRegisterPrintsTheKeyBeforeRegisteringInJSONMode(t *testing.T) {
	srv, _ := registerServer(t, conflictResponse)

	var stdout, stderr bytes.Buffer
	cmd := withOutput(newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputJSON)
	require.NoError(t, cmd.Flags().Set("file", writeConfigFile(t, "register.yaml", commandRegisterConfig)))
	require.NoError(t, cmd.Flags().Set("idempotency-key", "key-1"))
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL)))
	require.ErrorIs(t, cmd.RunE(cmd, nil), root.ErrAlreadyPrinted)
	assert.Equal(t, "Registering a version of main.models.qwen with idempotency key key-1\n", stderr.String())
	assert.Contains(t, stdout.String(), `"code": "RESOURCE_CONFLICT"`)
}

// A registration that waits on its weights prints a line about the wait on stderr
// every interval, and stdout keeps the text it always printed.
func TestRegisterWaitLogsProgressOnNonTerminalStderrInTextMode(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{statusInProgress, statusInProgress, statusInProgress, statusSucceeded}
	fake.statusDelay = 5 * time.Millisecond

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	require.NoError(t, runModelCmdIn(t, ctx, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputText, &stdout, srv.URL,
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig), "idempotency-key", "key-1"))

	lines := progressLines(stderr.String())
	require.GreaterOrEqual(t, len(lines), 2, "stderr: %s", stderr.String())
	// A tick before the first response shows the initial state, so any line may
	// be the first; the wait's state shows on some of them.
	assert.Contains(t, stderr.String(), "Copying the weights into version 3 of main.models.qwen (IN_PROGRESS), ")
	assert.Contains(t, stderr.String(), "Registering a version of main.models.qwen with idempotency key key-1\n")
	assert.Equal(t, "Version 3 of main.models.qwen is ready. To serve it, run:\n  databricks air serve --uc-model main.models.qwen --endpoint-name <endpoint> --model-version 3\n", stdout.String())
}

// The JSON counterpart of TestRegisterWaitLogsProgressOnNonTerminalStderrInTextMode:
// stdout is the envelope alone, and the progress lines are on stderr.
func TestRegisterWaitLogsProgressOnNonTerminalStderrInJSONMode(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{statusInProgress, statusInProgress, statusInProgress, statusSucceeded}
	fake.statusDelay = 5 * time.Millisecond

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	require.NoError(t, runModelCmdIn(t, ctx, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputJSON, &stdout, srv.URL,
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig), "idempotency-key", "key-1"))

	lines := progressLines(stderr.String())
	require.GreaterOrEqual(t, len(lines), 2, "stderr: %s", stderr.String())
	// A tick before the first response shows the initial state, so any line may
	// be the first; the wait's state shows on some of them.
	assert.Contains(t, stderr.String(), "Copying the weights into version 3 of main.models.qwen (IN_PROGRESS), ")
	assert.Contains(t, stderr.String(), "Registering a version of main.models.qwen with idempotency key key-1\n")
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
	assert.Equal(t, registerResult{
		Status:         "READY",
		UCModel:        "main.models.qwen",
		ModelVersion:   "3",
		ModelID:        "m-1",
		IdempotencyKey: "key-1",
	}, got.Data)
}

// A status call that takes several intervals still gets a line for each interval,
// so the wait shows it hasn't stopped, and each line carries the last state seen.
func TestRegisterWaitLogsWhileOneStatusCallStalls(t *testing.T) {
	shortenProgress(t, 10*time.Millisecond)
	srv, fake := registerServer(t, stagingInProgress)
	fake.statusDelay = 100 * time.Millisecond

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	require.NoError(t, runModelCmdIn(t, ctx, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputText, &stdout, srv.URL,
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig), "idempotency-key", "key-1"))

	lines := progressLines(stderr.String())
	assert.GreaterOrEqual(t, len(lines), 4, "stderr: %s", stderr.String())
	assert.Contains(t, stderr.String(), "Copying the weights into version 3 of main.models.qwen (IN_PROGRESS), ")
}

// On a terminal the spinner shows the wait, so stderr gets no progress lines.
func TestRegisterWaitShowsNoProgressLinesOnATerminal(t *testing.T) {
	shortenProgress(t, time.Millisecond)
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{statusInProgress, statusSucceeded}

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(fastRetries(t.Context()), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{StderrTTY: true}))
	require.NoError(t, runModelCmdIn(t, ctx, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputText, &stdout, srv.URL,
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig), "idempotency-key", "key-1"))

	assert.Empty(t, progressLines(stderr.String()))
	assert.Contains(t, stdout.String(), "Version 3 of main.models.qwen is ready.")
}

func TestRegisterSendsRetryFailedStaging(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1", "retry-failed-staging", "true"))
	bodies := fake.requests()
	require.Len(t, bodies, 1)
	assert.True(t, bodies[0].RetryFailedStaging)
}

func TestRegisterFailedStagingSaysHowToRetry(t *testing.T) {
	srv, _ := registerServer(t, stagingFailed)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "copying the weights in /Volumes/main/models/weights/qwen3_8b into version 3 of main.models.qwen failed")
	assert.Contains(t, err.Error(), "failed. To copy them again, run:\n  databricks air models register ")
	assert.Contains(t, err.Error(), " --idempotency-key key-1 --retry-failed-staging")
	assert.Contains(t, err.Error(), "\nIf that fails too, check that you can read every file in /Volumes/main/models/weights/qwen3_8b")

	// A retry that fails too says to check the files before the next one.
	err = runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1", "retry-failed-staging", "true")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "into version 3 of main.models.qwen failed. Check that you can read every file in /Volumes/main/models/weights/qwen3_8b, then run:\n  databricks air models register ")
	assert.Contains(t, err.Error(), " --idempotency-key key-1 --retry-failed-staging")
	assert.NotContains(t, err.Error(), "If that fails too")
}

// The reasons the server gives for a staging failure, and the command and files the
// staging failure errors name for the checkpoint registered from flags.
const (
	stagingWeightsReason     = "Databricks couldn't find capacity to copy the weights. Try again in a few minutes."
	stagingEnvironmentReason = "Databricks couldn't find capacity to prepare the serving environment. Try again in a few minutes."
	stagingCopyFailed        = "copying the weights in /Volumes/main/models/weights/qwen3_8b into version 3 of main.models.qwen failed."
	stagingFiles             = "every file in /Volumes/main/models/weights/qwen3_8b"
	stagingRerunCommand      = "databricks air models register --model-source /Volumes/main/models/weights/qwen3_8b --uc-model main.models.qwen --idempotency-key key-1 --retry-failed-staging"
)

// withFailureMessage returns response with the artifact's status carrying message, the
// reason the server sends for a failed artifact.
func withFailureMessage(response, artifact, message string) string {
	return strings.Replace(response, `"`+artifact+`": {"state": "FAILED"}`, `"`+artifact+`": {"state": "FAILED", "failure_message": "`+message+`"}`, 1)
}

// withEnvironmentFailed returns response with the serving environment failed.
func withEnvironmentFailed(response string) string {
	return strings.Replace(response, `"environment_artifact": {"state": "SUCCEEDED"}`, `"environment_artifact": {"state": "FAILED"}`, 1)
}

// runFlagsRegister runs register with the checkpoint and the model as flags, so the
// command an error names has no file path. retry adds --retry-failed-staging, as a rerun does.
func runFlagsRegister(t *testing.T, out flags.Output, buf *bytes.Buffer, srvURL string, retry bool) error {
	t.Helper()
	flagValues := []string{"model-source", "/Volumes/main/models/weights/qwen3_8b", "uc-model", "main.models.qwen", "idempotency-key", "key-1"}
	if retry {
		flagValues = append(flagValues, "retry-failed-staging", "true")
	}
	return runModelCmd(t, newRegisterCommandWithPollInterval(time.Millisecond), out, buf, srvURL, flagValues...)
}

// Without a reason from the server, a failed staging's error is what it was before the
// server sent reasons: the same words, and the same command to run again.
func TestRegisterFailedStagingWithoutAReasonIsUnchanged(t *testing.T) {
	srv, _ := registerServer(t, stagingFailed)

	var buf bytes.Buffer
	err := runFlagsRegister(t, flags.OutputText, &buf, srv.URL, false)
	assert.EqualError(t, err, stagingCopyFailed+" To copy them again, run:\n  "+stagingRerunCommand+"\nIf that fails too, check that you can read "+stagingFiles)

	err = runFlagsRegister(t, flags.OutputText, &buf, srv.URL, true)
	assert.EqualError(t, err, stagingCopyFailed+" Check that you can read "+stagingFiles+", then run:\n  "+stagingRerunCommand)

	buf.Reset()
	err = runFlagsRegister(t, flags.OutputJSON, &buf, srv.URL, false)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "STAGING_FAILED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Equal(t, stagingCopyFailed+" To copy them again, run:\n  "+stagingRerunCommand+" -o json\nIf that fails too, check that you can read "+stagingFiles, got.Error.Message)
}

// With the server's reason for a failed part, the error says it and the command to run
// again. The check of the files is left out, since the reason says what to do.
func TestRegisterFailedStagingSaysTheServersReason(t *testing.T) {
	const envSentence = "Preparing the serving environment failed too. " + stagingEnvironmentReason
	weightsOnly := withFailureMessage(stagingFailed, "model_artifact", stagingWeightsReason)
	environmentOnly := withFailureMessage(withEnvironmentFailed(stagingFailed), "environment_artifact", stagingEnvironmentReason)
	both := withFailureMessage(environmentOnly, "model_artifact", stagingWeightsReason)
	sameReason := withFailureMessage(withFailureMessage(withEnvironmentFailed(stagingFailed), "environment_artifact", stagingWeightsReason), "model_artifact", stagingWeightsReason)
	tests := []struct {
		name     string
		response string
		retry    bool
		want     string
	}{
		{
			name:     "first failure, weights reason",
			response: weightsOnly,
			want:     stagingCopyFailed + " " + stagingWeightsReason + " To copy them again, run:\n  " + stagingRerunCommand,
		},
		{
			name:     "retry, weights reason",
			response: weightsOnly,
			retry:    true,
			want:     stagingCopyFailed + " " + stagingWeightsReason + " To copy them again, run:\n  " + stagingRerunCommand,
		},
		{
			name:     "first failure, environment reason",
			response: environmentOnly,
			want:     stagingCopyFailed + " " + envSentence + " To copy them again, run:\n  " + stagingRerunCommand + "\nIf that fails too, check that you can read " + stagingFiles,
		},
		{
			name:     "retry, environment reason",
			response: environmentOnly,
			retry:    true,
			want:     stagingCopyFailed + " " + envSentence + " Check that you can read " + stagingFiles + ", then run:\n  " + stagingRerunCommand,
		},
		{
			name:     "first failure, both reasons",
			response: both,
			want:     stagingCopyFailed + " " + stagingWeightsReason + " " + envSentence + " To copy them again, run:\n  " + stagingRerunCommand,
		},
		{
			name:     "retry, both reasons",
			response: both,
			retry:    true,
			want:     stagingCopyFailed + " " + stagingWeightsReason + " " + envSentence + " To copy them again, run:\n  " + stagingRerunCommand,
		},
		{
			name:     "first failure, the same reason for both",
			response: sameReason,
			want:     "copying the weights in /Volumes/main/models/weights/qwen3_8b into version 3 of main.models.qwen failed, and so did preparing the serving environment. " + stagingWeightsReason + " To copy them again, run:\n  " + stagingRerunCommand,
		},
		{
			name:     "retry, the same reason for both",
			response: sameReason,
			retry:    true,
			want:     "copying the weights in /Volumes/main/models/weights/qwen3_8b into version 3 of main.models.qwen failed, and so did preparing the serving environment. " + stagingWeightsReason + " To copy them again, run:\n  " + stagingRerunCommand,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := registerServer(t, tt.response)
			var buf bytes.Buffer
			assert.EqualError(t, runFlagsRegister(t, flags.OutputText, &buf, srv.URL, tt.retry), tt.want)
		})
	}
}

// The reason is text from the server. In JSON it goes in error.message, with control
// characters removed and quotes escaped, so the envelope stays valid.
func TestRegisterFailedStagingReasonInJSON(t *testing.T) {
	// The raw message holds a JSON-escaped quote, an escape sequence and a bell.
	message := `Databricks couldn't copy \"the weights\". \u001b[2mTry again\u0007 later.`
	srv, _ := registerServer(t, withFailureMessage(stagingFailed, "model_artifact", message))

	var buf bytes.Buffer
	err := runFlagsRegister(t, flags.OutputJSON, &buf, srv.URL, false)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "STAGING_FAILED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Equal(t, stagingCopyFailed+" Databricks couldn't copy \"the weights\". Try again later. To copy them again, run:\n  "+stagingRerunCommand+" -o json", got.Error.Message)
}

// A reason the server sends with a poll of the staging status is shown too.
func TestRegisterFailedStagingReasonFromThePoll(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{withFailureMessage(statusFailed, "model_artifact", stagingWeightsReason)}

	var buf bytes.Buffer
	err := runFlagsRegister(t, flags.OutputText, &buf, srv.URL, false)
	require.Error(t, err)
	assert.Len(t, fake.statusRequests, 1)
	assert.Equal(t, stagingCopyFailed+" "+stagingWeightsReason+" To copy them again, run:\n  "+stagingRerunCommand, err.Error())
}

// The serving environment's reason goes in the warning of a registration that is ready,
// and in the JSON result's environment_staging_failure_message.
func TestRegisterWarnsWithTheEnvironmentReason(t *testing.T) {
	t.Run("register response", func(t *testing.T) {
		srv, _ := registerServer(t, withFailureMessage(withEnvironmentFailed(stagingReady), "environment_artifact", stagingEnvironmentReason))

		var buf bytes.Buffer
		require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
		assert.Contains(t, buf.String(), "fail to start. "+stagingEnvironmentReason+"\n")
		assert.Contains(t, buf.String(), "Version 3 of main.models.qwen is ready.")

		buf.Reset()
		require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
		var got struct {
			Data registerResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		assert.Equal(t, "READY", got.Data.Status)
		assert.True(t, got.Data.EnvironmentStagingFailed)
		assert.Equal(t, stagingEnvironmentReason, got.Data.EnvironmentStagingFailureMessage)
	})

	t.Run("finalize response", func(t *testing.T) {
		srv, fake := registerServer(t, stagingInProgress)
		fake.statuses = []string{statusSucceeded}
		fake.finalizations = []string{withFailureMessage(strings.Replace(finalizedResponse, `"environment_artifact": {"state": "IN_PROGRESS"}`, `"environment_artifact": {"state": "FAILED"}`, 1), "environment_artifact", stagingEnvironmentReason)}

		var buf bytes.Buffer
		require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
		assert.Contains(t, buf.String(), "fail to start. "+stagingEnvironmentReason+"\n")
	})
}

// Line breaks and tabs in a reason read as spaces, so the words either side stay apart.
func TestRegisterFailedStagingReasonWithLineBreaks(t *testing.T) {
	srv, _ := registerServer(t, withFailureMessage(stagingFailed, "model_artifact", `Databricks couldn't copy the weights.\nThe volume\tis busy.`))

	var buf bytes.Buffer
	err := runFlagsRegister(t, flags.OutputText, &buf, srv.URL, false)
	assert.EqualError(t, err, stagingCopyFailed+" Databricks couldn't copy the weights. The volume is busy. To copy them again, run:\n  "+stagingRerunCommand)
}

// The server sends a failure message only for a FAILED artifact, and a message on an
// artifact that didn't fail prints nothing.
func TestRegisterIgnoresAFailureMessageOnAnArtifactThatDidNotFail(t *testing.T) {
	t.Run("ready registration", func(t *testing.T) {
		response := strings.Replace(stagingReady, `"model_artifact": {"state": "SUCCEEDED"}`, `"model_artifact": {"state": "SUCCEEDED", "failure_message": "`+stagingWeightsReason+`"}`, 1)
		response = strings.Replace(response, `"environment_artifact": {"state": "SUCCEEDED"}`, `"environment_artifact": {"state": "SUCCEEDED", "failure_message": "`+stagingEnvironmentReason+`"}`, 1)
		srv, _ := registerServer(t, response)

		var buf bytes.Buffer
		require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
		assert.NotContains(t, buf.String(), "Warning")
		assert.NotContains(t, buf.String(), stagingWeightsReason)
		assert.NotContains(t, buf.String(), stagingEnvironmentReason)

		buf.Reset()
		require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
		var got struct {
			Data registerResult `json:"data"`
		}
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		assert.False(t, got.Data.EnvironmentStagingFailed)
		assert.Empty(t, got.Data.EnvironmentStagingFailureMessage)
	})

	t.Run("environment still staging in a failed copy", func(t *testing.T) {
		response := strings.Replace(stagingFailed, `"environment_artifact": {"state": "SUCCEEDED"}`, `"environment_artifact": {"state": "IN_PROGRESS", "failure_message": "`+stagingEnvironmentReason+`"}`, 1)
		srv, _ := registerServer(t, response)

		var buf bytes.Buffer
		err := runFlagsRegister(t, flags.OutputText, &buf, srv.URL, false)
		assert.EqualError(t, err, stagingCopyFailed+" To copy them again, run:\n  "+stagingRerunCommand+"\nIf that fails too, check that you can read "+stagingFiles)
	})
}

func TestRegisterReportsRegistrationErrors(t *testing.T) {
	srv, _ := registerServer(t, conflictResponse)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1")
	assert.ErrorContains(t, err, "registering a version of main.models.qwen with idempotency key key-1 failed: The idempotency key can't be used for this registration")
}

func TestRegisterReportsErrorsAsJSON(t *testing.T) {
	srv, _ := registerServer(t, conflictResponse)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "RESOURCE_CONFLICT", got.Error.Code)
	assert.Equal(t, "PERMANENT", got.Error.Kind)
	assert.False(t, got.Error.Retryable)

	buf.Reset()
	err = runRegisterCmd(t, flags.OutputJSON, &buf, "", "model_source: /Volumes/a/b/c/w\nuc_model: x\n", "dry-run", "true")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INVALID_ARGS", got.Error.Code)
	assert.Contains(t, got.Error.Message, "uc_model must be a Unity Catalog model name")
}

func TestRegisterTimesOutWhileCopyingTheWeights(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{statusInProgress}

	// Polls are spaced as the SDK's rate limiter allows, so the deadline, not the
	// limiter, stops the wait.
	var buf bytes.Buffer
	cmd := withOutput(newRegisterCommandWithPollInterval(100*time.Millisecond), flags.OutputJSON)
	require.NoError(t, cmd.Flags().Set("file", writeConfigFile(t, "register.yaml", commandRegisterConfig)))
	require.NoError(t, cmd.Flags().Set("idempotency-key", "key-1"))
	require.NoError(t, cmd.Flags().Set("timeout", "500ms"))
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, io.Discard, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL)))
	require.ErrorIs(t, cmd.RunE(cmd, nil), root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Contains(t, got.Error.Message, "air models register timed out while registering a version of main.models.qwen. Copying the weights continues")
	// The timeout that ran out isn't repeated: it would run out again.
	assert.Contains(t, got.Error.Message, " --idempotency-key key-1 --timeout 1h0m0s -o json")
	assert.Len(t, fake.requests(), 1)
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterFinalizeFailureSaysHowToRetry(t *testing.T) {
	srv, fake := registerServer(t, stagingSucceeded)
	fake.finalizations = []string{notFinalizableResponse}

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "finalizing version 3 of main.models.qwen failed: Version 3 of model main.models.qwen can't be finalized yet")
	assert.Contains(t, err.Error(), "To try again, run:\n  databricks air models register -f ")
	assert.Contains(t, err.Error(), " --idempotency-key key-1")
}

func TestRegisterRetryableRegistrationFailureSaysHowToRetry(t *testing.T) {
	srv, fake := registerServer(t, serverErrorResponse)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed: Something went wrong.\n\nTo try again, run:\n  databricks air models register -f ")
	assert.Contains(t, err.Error(), " --idempotency-key key-1")
	assert.Len(t, fake.requests(), retry.MaxRetries+1)
}

func TestRegisterDryRunNeedsNoWorkspace(t *testing.T) {
	cmd := newRegisterCommand()
	require.NoError(t, cmd.Flags().Set("dry-run", "true"))
	assert.NoError(t, cmd.PreRunE(cmd, nil))

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, "", commandRegisterConfig, "dry-run", "true"))
	out := buf.String()
	assert.Contains(t, out, "Dry run: would register a new version of main.models.qwen from /Volumes/main/models/weights/qwen3_8b, served by its command:")
	assert.Contains(t, out, `"command": "python -m vllm.entrypoints.openai.api_server --model qwen3_8b --port 8080"`)
	assert.Contains(t, out, "Dry run: configuration is valid; nothing was changed.")

	buf.Reset()
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, "", dedicatedRegisterConfig, "dry-run", "true"))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "DRY_RUN_OK", got.Data.Status)
	assert.Equal(t, &registerPlan{Variant: "dedicated", Request: registerModelPackageRequest{ModelSource: "/Volumes/main/models/weights/qwen3_8b", UCModel: "main.models.qwen"}}, got.Data.Plan)
}

func TestRegisterDryRunOfALoggedModel(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, "", loggedModelRegisterConfig, "dry-run", "true"))
	assert.Contains(t, buf.String(), "Dry run: would register a new version of main.models.fraud from models:/m-0123456789abcdef0123456789abcdef, served by its own MLmodel:")
}

// Responses for a logged model, shaped as the server sends them: the serving
// environment's state is reported alongside the files' state.
const (
	loggedModelStagingInProgress = `{"model_id": "m-1", "uc_model": "main.models.fraud", "model_version": "1", "ready": false,
		"staging_status": {"state": "IN_PROGRESS", "model_artifact": {"state": "IN_PROGRESS"}, "environment_artifact": {"state": "IN_PROGRESS"}}}`
	loggedModelStagingFailed = `{"model_id": "m-1", "uc_model": "main.models.fraud", "model_version": "1", "ready": false,
		"staging_status": {"state": "FAILED", "model_artifact": {"state": "FAILED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`
	loggedModelFinalized = `{"model_id": "m-1", "uc_model": "main.models.fraud", "model_version": "1",
		"staging_status": {"state": "IN_PROGRESS", "model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "IN_PROGRESS"}}}`
)

func TestRegisterLoggedModelSendsNoEngine(t *testing.T) {
	srv, fake := registerServer(t, loggedModelStagingInProgress)
	fake.finalizations = []string{loggedModelFinalized}

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, loggedModelRegisterConfig, "idempotency-key", "key-1"))
	bodies := fake.requests()
	require.Len(t, bodies, 1)
	assert.Nil(t, bodies[0].Engine)
	assert.Equal(t, "models:/m-0123456789abcdef0123456789abcdef", bodies[0].ModelSource)
	assert.Equal(t, "main.models.fraud", bodies[0].UCModel)
	assert.Equal(t, "key-1", bodies[0].IdempotencyKey)
	// A logged model has no folder to look at.
	assert.Equal(t, 0, fake.listings())
}

func TestRegisterLoggedModelAcceptsItsStagingStatus(t *testing.T) {
	srv, fake := registerServer(t, loggedModelStagingInProgress)
	fake.finalizations = []string{loggedModelFinalized}

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, loggedModelRegisterConfig, "idempotency-key", "key-1"))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, registerResult{
		Status:         "READY",
		UCModel:        "main.models.fraud",
		ModelVersion:   "1",
		ModelID:        "m-1",
		IdempotencyKey: "key-1",
	}, got.Data)
	assert.Equal(t, []finalizeModelPackageRequest{{UCModel: "main.models.fraud", ModelVersion: "1"}}, fake.finalizeRequests)
}

func TestRegisterLoggedModelFailedStagingSaysHowToRetry(t *testing.T) {
	srv, _ := registerServer(t, loggedModelStagingFailed)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, loggedModelRegisterConfig, "idempotency-key", "key-1")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "copying the files of models:/m-0123456789abcdef0123456789abcdef into version 1 of main.models.fraud failed")
	assert.Contains(t, err.Error(), "failed. To copy them again, run:\n  databricks air models register ")
	assert.Contains(t, err.Error(), " --idempotency-key key-1 --retry-failed-staging")
	assert.Contains(t, err.Error(), "\nIf that fails too, check that you can read the logged model's files")
	assert.NotContains(t, err.Error(), "requirements")

	// A retry that fails too says to check the files before the next one.
	err = runRegisterCmd(t, flags.OutputText, &buf, srv.URL, loggedModelRegisterConfig, "idempotency-key", "key-1", "retry-failed-staging", "true")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "into version 1 of main.models.fraud failed. Check that you can read the logged model's files, then run:\n  databricks air models register ")
	assert.Contains(t, err.Error(), " --idempotency-key key-1 --retry-failed-staging")
	assert.NotContains(t, err.Error(), "If that fails too")
}

// A logged model's files get the same reasons as a checkpoint's weights, and the error
// names the files.
func TestRegisterLoggedModelFailedStagingSaysTheServersReason(t *testing.T) {
	const (
		copyFailed = "copying the files of models:/m-0123456789abcdef0123456789abcdef into version 1 of main.models.fraud failed"
		command    = "databricks air models register --model-source models:/m-0123456789abcdef0123456789abcdef --uc-model main.models.fraud --idempotency-key key-1 --retry-failed-staging"
	)
	environmentFailed := withEnvironmentFailed(loggedModelStagingFailed)
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{
			name:     "reason for the files",
			response: withFailureMessage(loggedModelStagingFailed, "model_artifact", stagingWeightsReason),
			want:     copyFailed + ". " + stagingWeightsReason + " To copy them again, run:\n  " + command,
		},
		{
			name:     "the same reason for both",
			response: withFailureMessage(withFailureMessage(environmentFailed, "environment_artifact", stagingWeightsReason), "model_artifact", stagingWeightsReason),
			want:     copyFailed + ", and so did preparing the serving environment. " + stagingWeightsReason + " To copy them again, run:\n  " + command,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := registerServer(t, tt.response)
			var buf bytes.Buffer
			err := runModelCmd(t, newRegisterCommandWithPollInterval(time.Millisecond), flags.OutputText, &buf, srv.URL,
				"model-source", "models:/m-0123456789abcdef0123456789abcdef", "uc-model", "main.models.fraud", "idempotency-key", "key-1")
			assert.EqualError(t, err, tt.want)
		})
	}
}

func TestRegisterLoggedModelTimesOutWhileStaging(t *testing.T) {
	srv, fake := registerServer(t, loggedModelStagingInProgress)
	fake.statuses = []string{statusInProgress}

	var buf bytes.Buffer
	err := runModelCmd(t, newRegisterCommandWithPollInterval(100*time.Millisecond), flags.OutputJSON, &buf, srv.URL,
		"file", writeConfigFile(t, "register.yaml", loggedModelRegisterConfig), "idempotency-key", "key-1", "timeout", "500ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Contains(t, got.Error.Message, "air models register timed out while registering a version of main.models.fraud. Staging the model continues meanwhile. To continue, run:")
	assert.Contains(t, got.Error.Message, " --idempotency-key key-1")
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterLoggedModelTimesOutAfterStaging(t *testing.T) {
	fake := newFakeModelServing(t, loggedModelStagingInProgress)
	fake.statuses = []string{statusSucceeded}
	// The finalize request hangs until the client gives up, so the deadline ends the
	// wait once staging is done. The body is read first: the server notices the client
	// going away only once the body is consumed.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == finalizeModelPackagePath {
			_, _ = io.ReadAll(r.Body)
			<-r.Context().Done()
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	err := runModelCmd(t, newRegisterCommandWithPollInterval(100*time.Millisecond), flags.OutputJSON, &buf, srv.URL,
		"file", writeConfigFile(t, "register.yaml", loggedModelRegisterConfig), "idempotency-key", "key-1", "timeout", "500ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Contains(t, got.Error.Message, "air models register timed out while registering a version of main.models.fraud. The model is staged, so continuing finalizes the version. To continue, run:")
}

func TestRegistrationProgressForLoggedModel(t *testing.T) {
	logged := &registerConfig{ModelSource: "models:/m-0123456789abcdef0123456789abcdef", UCModel: "main.models.fraud"}
	checkpoint := &registerConfig{ModelSource: "/Volumes/main/models/weights/qwen3_8b", UCModel: "main.models.qwen"}
	tests := []struct {
		name string
		cfg  *registerConfig
		resp *registerModelPackageResponse
		want string
	}{
		{
			name: "logged model files in progress",
			cfg:  logged,
			resp: &registerModelPackageResponse{ModelVersion: "1", StagingStatus: &modelStagingStatus{ModelArtifact: &artifactStagingStatus{State: stagingStateInProgress}}},
			want: "Staging version 1 of main.models.fraud (IN_PROGRESS)…",
		},
		{
			name: "checkpoint weights in progress",
			cfg:  checkpoint,
			resp: &registerModelPackageResponse{ModelVersion: "3", StagingStatus: &modelStagingStatus{ModelArtifact: &artifactStagingStatus{State: stagingStateInProgress}}},
			want: "Copying the weights into version 3 of main.models.qwen (IN_PROGRESS)…",
		},
		{
			name: "logged model files staged",
			cfg:  logged,
			resp: &registerModelPackageResponse{ModelVersion: "1", StagingStatus: &modelStagingStatus{ModelArtifact: &artifactStagingStatus{State: stagingStateSucceeded}}},
			want: "Finalizing version 1 of main.models.fraud…",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, registrationProgress(tt.cfg, tt.resp))
		})
	}
}

func TestRegisterFlagValidation(t *testing.T) {
	tests := []struct {
		name       string
		flagValues []string
		wantErr    string
	}{
		{
			name:       "zero timeout",
			flagValues: []string{"timeout", "0s"},
			wantErr:    "--timeout must be positive",
		},
		{
			name:       "bad key",
			flagValues: []string{"idempotency-key", "a/b"},
			wantErr:    "--idempotency-key must be 1 to 128 letters",
		},
		{
			name:       "empty key",
			flagValues: []string{"idempotency-key", ""},
			wantErr:    `--idempotency-key must be 1 to 128 letters, digits, '.', '_' or '-', got ""`,
		},
		{
			name:       "retry without a key",
			flagValues: []string{"retry-failed-staging", "true"},
			wantErr:    "--retry-failed-staging needs --idempotency-key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := runRegisterCmd(t, flags.OutputText, &buf, "", commandRegisterConfig, append(tt.flagValues, "dry-run", "true")...)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestRegisterRefusesAnEmptyModelSourceFlag(t *testing.T) {
	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, "", commandRegisterConfig, "model-source", "", "dry-run", "true")
	assert.ErrorContains(t, err, "--model-source cannot be empty")
}

func TestRegisterResumeCommand(t *testing.T) {
	abs, err := filepath.Abs("my register.yaml")
	require.NoError(t, err)
	opts := registerOptions{file: "my register.yaml", overrides: []string{"engine.task=llm/v1/chat"}, ucModel: "main.models.other"}
	assert.Equal(t,
		"databricks air models register -f "+shellquote.BashArg(filepath.ToSlash(abs))+" --override 'engine.task=llm/v1/chat' --uc-model main.models.other --idempotency-key k-1 -p dev",
		registerResumeCommand("dev", opts, "k-1", false, nil))

	assert.Equal(t,
		"databricks air models register --model-source /Volumes/a/b/c/w --uc-model a.b.c --idempotency-key k-2",
		registerResumeCommand("", registerOptions{modelSource: "/Volumes/a/b/c/w", ucModel: "a.b.c", timeout: defaultRegisterTimeout}, "k-2", false, nil))
}

func TestRegisterResumeCommandKeepsRetryTimeoutAndOutput(t *testing.T) {
	opts := registerOptions{modelSource: "/Volumes/a/b/c/w", ucModel: "a.b.c", retryFailedStaging: true, timeout: 3 * time.Hour}
	assert.Equal(t,
		"databricks air models register --model-source /Volumes/a/b/c/w --uc-model a.b.c --idempotency-key k-3 --retry-failed-staging --timeout 3h0m0s -o json -p dev",
		registerResumeCommand("dev", opts, "k-3", true, nil))
}

func TestRegisterDryRunShowsTheKeyAndRetry(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, "", dedicatedRegisterConfig, "dry-run", "true", "idempotency-key", "key-1", "retry-failed-staging", "true"))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "key-1", got.Data.Plan.Request.IdempotencyKey)
	assert.True(t, got.Data.Plan.Request.RetryFailedStaging)
}

func TestRegisterHelpDocumentsAField(t *testing.T) {
	var out strings.Builder
	cmd := newRegisterCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h", "config.model_source"})
	require.NoError(t, cmd.Execute())
	assert.Contains(t, out.String(), "config.model_source\n  Unity Catalog volume directory")
	assert.Contains(t, out.String(), "Required: yes")

	out.Reset()
	cmd = newRegisterCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h", "config"})
	require.NoError(t, cmd.Execute())
	// The coding agent skill writes run YAML, so the register help leaves it out.
	assert.NotContains(t, out.String(), "databricks-ai-runtime")
}

func TestRegisterHelpNamesTheVersionsType(t *testing.T) {
	var out strings.Builder
	cmd := newRegisterCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"-h", "config.engine.environment.version"})
	require.NoError(t, cmd.Execute())
	// version is a *stringOrInt, which documents as its union, not as an object.
	assert.Contains(t, out.String(), "string or int")
	assert.NotContains(t, out.String(), "object")
}

func TestModelsGroupsTheRegisterCommand(t *testing.T) {
	cmd := newModelsCommand()
	assert.True(t, cmd.Hidden)
	var names []string
	for _, c := range cmd.Commands() {
		names = append(names, c.Name())
		assert.False(t, c.Hidden, c.Name())
	}
	assert.Equal(t, []string{"register"}, names)
}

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
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, registerResult{
		Status:       "READY",
		UCModel:      "main.models.qwen",
		ModelVersion: "3",
		ModelID:      "m-1",
	}, got.Data)
	// The key is the request's alone: the user is never shown one.
	assert.NotContains(t, buf.String(), "idempotency")

	bodies := fake.requests()
	require.Len(t, bodies, 1)
	assert.Equal(t, "/Volumes/main/models/weights/qwen3_8b", bodies[0].ModelSource)
	assert.Equal(t, []finalizeModelPackageRequest{{UCModel: "main.models.qwen", ModelVersion: "3"}}, fake.finalizeRequests)
}

func TestRegisterCommandText(t *testing.T) {
	srv, _ := registerServer(t, stagingReady)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	out := buf.String()
	assert.Contains(t, out, "Version 3 of main.models.qwen is ready. To serve it, run:\n  databricks air serve --uc-model main.models.qwen --endpoint-name <endpoint> --model-version 3\n")
	assert.NotContains(t, out, "Warning")
	assert.NotContains(t, out, "idempotency")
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

// A listing that outlasts --timeout ends the command before it registers anything.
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

// Each run sends a key of its own, so a checkpoint registered twice gets two
// versions, and the key follows the server's rule for one.
func TestRegisterSendsANewKeyEachRun(t *testing.T) {
	srv, fake := registerServer(t, stagingReady)

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
	bodies := fake.requests()
	require.Len(t, bodies, 2)
	assert.Regexp(t, `^[A-Za-z0-9._-]{1,128}$`, bodies[0].IdempotencyKey)
	assert.NotEqual(t, bodies[0].IdempotencyKey, bodies[1].IdempotencyKey)
}

// The flags that continued a registration are gone: every run registers a new version.
func TestRegisterHasNoFlagToContinueARegistration(t *testing.T) {
	cmd := newRegisterCommand()
	assert.Nil(t, cmd.Flags().Lookup("idempotency-key"))
	assert.Nil(t, cmd.Flags().Lookup("retry-failed-staging"))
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
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig)))

	lines := progressLines(stderr.String())
	require.GreaterOrEqual(t, len(lines), 2, "stderr: %s", stderr.String())
	// A tick before the first response shows the initial state, so any line may
	// be the first; the wait's state shows on some of them.
	assert.Contains(t, stderr.String(), "Copying the weights into version 3 of main.models.qwen (IN_PROGRESS), ")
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
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig)))

	lines := progressLines(stderr.String())
	require.GreaterOrEqual(t, len(lines), 2, "stderr: %s", stderr.String())
	// A tick before the first response shows the initial state, so any line may
	// be the first; the wait's state shows on some of them.
	assert.Contains(t, stderr.String(), "Copying the weights into version 3 of main.models.qwen (IN_PROGRESS), ")
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
	assert.Equal(t, registerResult{
		Status:       "READY",
		UCModel:      "main.models.qwen",
		ModelVersion: "3",
		ModelID:      "m-1",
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
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig)))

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
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig)))

	assert.Empty(t, progressLines(stderr.String()))
	assert.Contains(t, stdout.String(), "Version 3 of main.models.qwen is ready.")
}

func TestRegisterFailedStagingSaysToRegisterAgain(t *testing.T) {
	srv, _ := registerServer(t, stagingFailed)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "STAGING_FAILED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Equal(t, "copying the weights in /Volumes/main/models/weights/qwen3_8b into version 3 of main.models.qwen failed. Run the command again to register a new version. If that fails too, check that you can read every file in /Volumes/main/models/weights/qwen3_8b", got.Error.Message)
}

// The reasons the server gives for a staging failure, and the copy and files that a
// failed copy's error names for the checkpoint registered from the config file.
const (
	stagingWeightsReason     = "Databricks couldn't find capacity to copy the weights. Try again in a few minutes."
	stagingEnvironmentReason = "Databricks couldn't find capacity to prepare the serving environment. Try again in a few minutes."
	stagingCopyFailed        = "copying the weights in /Volumes/main/models/weights/qwen3_8b into version 3 of main.models.qwen failed"
	stagingFiles             = "every file in /Volumes/main/models/weights/qwen3_8b"
)

// withFailureMessage returns response with the artifact's status carrying message, the
// reason the server sends for a failed artifact.
func withFailureMessage(t *testing.T, response, artifact, message string) string {
	t.Helper()
	failed := `"` + artifact + `": {"state": "FAILED"}`
	// A fixture whose spacing changed would otherwise pass through unchanged, and a test of
	// output without a reason would then pass without testing anything.
	require.Contains(t, response, failed)
	return strings.Replace(response, failed, `"`+artifact+`": {"state": "FAILED", "failure_message": "`+message+`"}`, 1)
}

// withEnvironmentFailed returns response with the serving environment failed.
func withEnvironmentFailed(t *testing.T, response string) string {
	t.Helper()
	succeeded := `"environment_artifact": {"state": "SUCCEEDED"}`
	require.Contains(t, response, succeeded)
	return strings.Replace(response, succeeded, `"environment_artifact": {"state": "FAILED"}`, 1)
}

// Without a reason for the copy, a blank one is no reason either: the error is the one
// without reasons.
func TestRegisterFailedStagingWithoutAReasonIsUnchanged(t *testing.T) {
	const want = stagingCopyFailed + ". Run the command again to register a new version. If that fails too, check that you can read " + stagingFiles
	tests := []struct {
		name     string
		response string
	}{
		{
			name:     "no message",
			response: stagingFailed,
		},
		{
			name:     "blank message",
			response: withFailureMessage(t, stagingFailed, "model_artifact", "  "),
		},
		{
			name:     "message of only control characters",
			response: withFailureMessage(t, stagingFailed, "model_artifact", `\u001b[2J\u0007`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := registerServer(t, tt.response)
			var buf bytes.Buffer
			assert.EqualError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig), want)
		})
	}
}

// With the server's reason for the copy, the error says it and nothing about running the
// command again or checking the files: the reason says what to do. The serving
// environment's reason is said after it, introduced by name.
func TestRegisterFailedStagingSaysTheServersReason(t *testing.T) {
	const environmentSentence = "Preparing the serving environment failed too. " + stagingEnvironmentReason
	environmentOnly := withFailureMessage(t, withEnvironmentFailed(t, stagingFailed), "environment_artifact", stagingEnvironmentReason)
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{
			name:     "weights reason",
			response: withFailureMessage(t, stagingFailed, "model_artifact", stagingWeightsReason),
			want:     stagingCopyFailed + ". " + stagingWeightsReason,
		},
		{
			name:     "reason with no full stop",
			response: withFailureMessage(t, stagingFailed, "model_artifact", "Quota exceeded"),
			want:     stagingCopyFailed + ". Quota exceeded.",
		},
		{
			name:     "environment reason only",
			response: environmentOnly,
			want:     stagingCopyFailed + ". " + environmentSentence + " Run the command again to register a new version. If that fails too, check that you can read " + stagingFiles,
		},
		{
			name:     "weights and environment reasons",
			response: withFailureMessage(t, environmentOnly, "model_artifact", stagingWeightsReason),
			want:     stagingCopyFailed + ". " + stagingWeightsReason + " " + environmentSentence,
		},
		{
			name:     "the same reason for both",
			response: withFailureMessage(t, withFailureMessage(t, withEnvironmentFailed(t, stagingFailed), "environment_artifact", stagingWeightsReason), "model_artifact", stagingWeightsReason),
			want:     stagingCopyFailed + ", and so did preparing the serving environment. " + stagingWeightsReason,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := registerServer(t, tt.response)
			var buf bytes.Buffer
			assert.EqualError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig), tt.want)
		})
	}
}

// The reason is text from the server. In JSON it goes in error.message, with control
// characters escaped and quotes escaped, so the envelope stays valid.
func TestRegisterFailedStagingReasonInJSON(t *testing.T) {
	// The raw message holds a JSON-escaped quote, an escape sequence and a bell.
	message := `Databricks couldn't copy \"the weights\". \u001b[2mTry again\u0007 later.`
	srv, _ := registerServer(t, withFailureMessage(t, stagingFailed, "model_artifact", message))

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "STAGING_FAILED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Equal(t, stagingCopyFailed+`. Databricks couldn't copy "the weights". \u001b[2mTry again\u0007 later.`, got.Error.Message)
}

// A reason the server sends with a poll of the staging status is shown too.
func TestRegisterFailedStagingReasonFromThePoll(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{withFailureMessage(t, statusFailed, "model_artifact", stagingWeightsReason)}

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
	require.Error(t, err)
	assert.Len(t, fake.statusRequests, 1)
	assert.Equal(t, stagingCopyFailed+". "+stagingWeightsReason, err.Error())
}

// The serving environment's reason goes in the warning of a registration that is ready,
// and in the JSON result's environment_staging_failure_message.
func TestRegisterWarnsWithTheEnvironmentReason(t *testing.T) {
	t.Run("register response", func(t *testing.T) {
		srv, _ := registerServer(t, withFailureMessage(t, withEnvironmentFailed(t, stagingReady), "environment_artifact", stagingEnvironmentReason))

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
		fake.finalizations = []string{withFailureMessage(t, strings.Replace(finalizedResponse, `"environment_artifact": {"state": "IN_PROGRESS"}`, `"environment_artifact": {"state": "FAILED"}`, 1), "environment_artifact", stagingEnvironmentReason)}

		var buf bytes.Buffer
		require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
		assert.Contains(t, buf.String(), "fail to start. "+stagingEnvironmentReason+"\n")
	})
}

// Line breaks and tabs in a reason read as spaces, so the words either side stay apart.
func TestRegisterFailedStagingReasonWithLineBreaks(t *testing.T) {
	srv, _ := registerServer(t, withFailureMessage(t, stagingFailed, "model_artifact", `Databricks couldn't copy the weights.\nThe volume\tis busy.`))

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
	assert.EqualError(t, err, stagingCopyFailed+". Databricks couldn't copy the weights. The volume is busy.")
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
		err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
		assert.EqualError(t, err, stagingCopyFailed+". Run the command again to register a new version. If that fails too, check that you can read "+stagingFiles)
	})
}

func TestRegisterReportsRegistrationErrors(t *testing.T) {
	srv, _ := registerServer(t, conflictResponse)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
	assert.ErrorContains(t, err, "registering a version of main.models.qwen failed: The idempotency key can't be used for this registration")
	// The server's answer is final, so the error doesn't say to run again.
	assert.NotContains(t, err.Error(), "Run the command again")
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
	require.NoError(t, cmd.Flags().Set("timeout", "500ms"))
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, io.Discard, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, newTestWorkspaceClient(t, srv.URL)))
	require.ErrorIs(t, cmd.RunE(cmd, nil), root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	// Nothing finalizes the version once the command stops waiting for its weights.
	assert.Equal(t, "air models register timed out while registering version 3 of main.models.qwen, which stays pending and can't be served. Run the command again with a longer --timeout to register a new version.", got.Error.Message)
	assert.Len(t, fake.requests(), 1)
	assert.Empty(t, fake.finalizeRequests)
}

// A failed finalize says what becomes of the version. The server's refusal gets
// no advice; a failure that may have finalized the version doesn't call it pending.
func TestRegisterReportsAFinalizeFailure(t *testing.T) {
	tests := []struct {
		name     string
		finalize string
		want     string
	}{
		{
			name:     "refused",
			finalize: notFinalizableResponse,
			want:     "finalizing version 3 of main.models.qwen failed: Version 3 of model main.models.qwen can't be finalized yet: the checkpoint's weights haven't been copied into it.\n\nThe version stays pending and can't be served.",
		},
		{
			name:     "server error",
			finalize: serverErrorResponse,
			want:     "finalizing version 3 of main.models.qwen failed: Something went wrong.\n\nUnless the version is ready, it stays pending and can't be served. Run the command again to register a new version.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, fake := registerServer(t, stagingSucceeded)
			fake.finalizations = []string{tt.finalize}

			var buf bytes.Buffer
			err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
			require.Error(t, err)
			assert.Equal(t, tt.want, err.Error())
		})
	}
}

func TestRegisterRetryableRegistrationFailureSaysToRegisterAgain(t *testing.T) {
	srv, fake := registerServer(t, serverErrorResponse)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "registering a version of main.models.qwen failed: Something went wrong.\n\nThe request may still have registered a version, which stays pending. Run the command again to register a new version.")
	// A request is repeated with its run's key, so a checkpoint is registered once.
	bodies := fake.requests()
	require.Len(t, bodies, retry.MaxRetries+1)
	for _, body := range bodies {
		assert.Equal(t, bodies[0].IdempotencyKey, body.IdempotencyKey)
	}
}

// Once a version is registered, an error names it: nothing finalizes it later.
func TestRegisterNamesTheVersionWhenCheckingOnItsCopyFails(t *testing.T) {
	srv, fake := registerServer(t, stagingInProgress)
	fake.statuses = []string{conflictResponse}

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "version 3 of main.models.qwen was registered and stays pending, because checking on its copy failed: ")
	assert.Empty(t, fake.finalizeRequests)
}

// A stop during the register request has no version to name: the request may not
// have registered one.
func TestRegisterTimesOutDuringTheRegisterRequest(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	// The body is read first: the server notices the client going away only once the
	// body is consumed.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == registerModelPackagePath {
			_, _ = io.ReadAll(r.Body)
			<-r.Context().Done()
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	err := runModelCmd(t, newRegisterCommandWithPollInterval(100*time.Millisecond), flags.OutputJSON, &buf, srv.URL,
		"file", writeConfigFile(t, "register.yaml", commandRegisterConfig), "timeout", "500ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Equal(t, "air models register timed out while registering a version of main.models.qwen. Run the command again with a longer --timeout to register a new version.", got.Error.Message)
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

// A model name the server refuses fails the dry run, from the flag, the file or
// --override, before any version is registered.
func TestRegisterDryRunRefusesAModelNameTheServerRefuses(t *testing.T) {
	tests := []struct {
		name    string
		flags   []string
		wantErr string
	}{
		{
			name:    "flag with a colon",
			flags:   []string{"uc-model", "main.default.air_caj:v1"},
			wantErr: `--uc-model can't have ':' in its model name, which Unity Catalog reserves: remove it, got "main.default.air_caj:v1"`,
		},
		{
			name:    "override with an at sign",
			flags:   []string{"override", "uc_model=main.default.air@caj"},
			wantErr: `uc_model can't have '@' in its model name, which Unity Catalog reserves: remove it, got "main.default.air@caj"`,
		},
		{
			name:    "flag with a control character",
			flags:   []string{"uc-model", "main.default.air\x01caj"},
			wantErr: `--uc-model must be a Unity Catalog model name as <catalog>.<schema>.<model>, got "main.default.air\x01caj"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := runRegisterCmd(t, flags.OutputJSON, &buf, "", commandRegisterConfig, append(tt.flags, "dry-run", "true")...)
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INVALID_ARGS", got.Error.Code)
			assert.Contains(t, got.Error.Message, tt.wantErr)
		})
	}
}

// A copied source with a space or newline at its end fails the dry run, from the
// flag or --override, before anything is sent.
func TestRegisterDryRunRefusesAModelSourceWithWhitespaceAtAnEnd(t *testing.T) {
	tests := []struct {
		name    string
		flags   []string
		wantErr string
	}{
		{
			name:    "flag with a trailing space",
			flags:   []string{"model-source", "/Volumes/main/models/weights/qwen3_8b "},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got "/Volumes/main/models/weights/qwen3_8b "`,
		},
		{
			name:    "logged model with a trailing newline",
			flags:   []string{"model-source", "models:/m-0123456789abcdef0123456789abcdef\n"},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got "models:/m-0123456789abcdef0123456789abcdef\n"`,
		},
		{
			name:    "quoted override with a trailing space",
			flags:   []string{"override", `model_source="/Volumes/main/models/weights/qwen3_8b "`},
			wantErr: `model_source can't start or end with whitespace, such as a space or newline: remove it, got "/Volumes/main/models/weights/qwen3_8b "`,
		},
		{
			name:    "flag with a slash after a trailing space",
			flags:   []string{"model-source", "/Volumes/main/models/weights/qwen3_8b /"},
			wantErr: `the folder name "qwen3_8b " in --model-source can't start or end with whitespace, such as a space or newline: remove it`,
		},
		{
			name:    "flag with a leading space in the last folder",
			flags:   []string{"model-source", "/Volumes/main/models/weights/ qwen3_8b"},
			wantErr: `the folder name " qwen3_8b" in --model-source can't start or end with whitespace, such as a space or newline: remove it`,
		},
		{
			name:    "flag with a leading space",
			flags:   []string{"model-source", " /Volumes/main/models/weights/qwen3_8b"},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got " /Volumes/main/models/weights/qwen3_8b"`,
		},
		{
			name:    "flag with a leading tab",
			flags:   []string{"model-source", "\t/Volumes/main/models/weights/qwen3_8b"},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got "\t/Volumes/main/models/weights/qwen3_8b"`,
		},
		{
			name:    "flag with a trailing newline on a volume path",
			flags:   []string{"model-source", "/Volumes/main/models/weights/qwen3_8b\n"},
			wantErr: `--model-source can't start or end with whitespace, such as a space or newline: remove it, got "/Volumes/main/models/weights/qwen3_8b\n"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := runRegisterCmd(t, flags.OutputJSON, &buf, "", commandRegisterConfig, append(tt.flags, "dry-run", "true")...)
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "INVALID_ARGS", got.Error.Code)
			assert.Contains(t, got.Error.Message, tt.wantErr)
		})
	}

	// A folder in the middle of the path may end in a space, so its dry run passes.
	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, "", commandRegisterConfig, "model-source", "/Volumes/main/models/weights/qwen3_8b /base", "dry-run", "true"))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "DRY_RUN_OK", got.Data.Status)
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
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, loggedModelRegisterConfig))
	bodies := fake.requests()
	require.Len(t, bodies, 1)
	assert.Nil(t, bodies[0].Engine)
	assert.Equal(t, "models:/m-0123456789abcdef0123456789abcdef", bodies[0].ModelSource)
	assert.Equal(t, "main.models.fraud", bodies[0].UCModel)
	// A logged model has no folder to look at.
	assert.Equal(t, 0, fake.listings())
}

func TestRegisterLoggedModelAcceptsItsStagingStatus(t *testing.T) {
	srv, fake := registerServer(t, loggedModelStagingInProgress)
	fake.finalizations = []string{loggedModelFinalized}

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, loggedModelRegisterConfig))
	var got struct {
		Data registerResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, registerResult{
		Status:       "READY",
		UCModel:      "main.models.fraud",
		ModelVersion: "1",
		ModelID:      "m-1",
	}, got.Data)
	assert.Equal(t, []finalizeModelPackageRequest{{UCModel: "main.models.fraud", ModelVersion: "1"}}, fake.finalizeRequests)
}

func TestRegisterLoggedModelFailedStagingSaysToRegisterAgain(t *testing.T) {
	srv, _ := registerServer(t, loggedModelStagingFailed)

	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, loggedModelRegisterConfig)
	assert.ErrorContains(t, err, "copying the files of models:/m-0123456789abcdef0123456789abcdef into version 1 of main.models.fraud failed. Run the command again to register a new version. If that fails too, check that you can read the logged model's files")
}

// A logged model's registration isn't idempotent, so a request whose answer is lost
// or is an error isn't repeated: a repeat could register a second version. That
// holds for an answer the SDK repeats other requests after, too.
func TestRegisterLoggedModelSendsItsRegistrationOnce(t *testing.T) {
	tests := []struct {
		name     string
		response string
		// failure is the server's message, where the response has one.
		failure string
	}{
		{
			name:     "dropped response",
			response: cutOffResponse,
		},
		{
			name:     "server error",
			response: serverErrorResponse,
			failure:  "Something went wrong.",
		},
		{
			name:     "unavailable",
			response: unavailableResponse,
			failure:  "The service is temporarily unavailable.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, fake := registerServer(t, tt.response, loggedModelStagingInProgress)

			var buf bytes.Buffer
			err := runRegisterCmd(t, flags.OutputText, &buf, srv.URL, loggedModelRegisterConfig)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "registering a version of main.models.fraud failed: ")
			// The failure is reported as the server gave it, with nothing of the SDK's.
			assert.Contains(t, err.Error(), tt.failure+"\n\nThe request may still have registered a version, which stays pending. Run the command again to register a new version.")
			assert.Len(t, fake.requests(), 1)
		})
	}
}

// A logged model's files get the same reasons as a checkpoint's weights, and the error
// names the files.
func TestRegisterLoggedModelFailedStagingSaysTheServersReason(t *testing.T) {
	const copyFailed = "copying the files of models:/m-0123456789abcdef0123456789abcdef into version 1 of main.models.fraud failed"
	environmentFailed := withEnvironmentFailed(t, loggedModelStagingFailed)
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{
			name:     "reason for the files",
			response: withFailureMessage(t, loggedModelStagingFailed, "model_artifact", stagingWeightsReason),
			want:     copyFailed + ". " + stagingWeightsReason,
		},
		{
			name:     "reason for the environment only",
			response: withFailureMessage(t, environmentFailed, "environment_artifact", stagingEnvironmentReason),
			want:     copyFailed + ". Preparing the serving environment failed too. " + stagingEnvironmentReason + " Run the command again to register a new version. If that fails too, check that you can read the logged model's files",
		},
		{
			name:     "the same reason for both",
			response: withFailureMessage(t, withFailureMessage(t, environmentFailed, "environment_artifact", stagingWeightsReason), "model_artifact", stagingWeightsReason),
			want:     copyFailed + ", and so did preparing the serving environment. " + stagingWeightsReason,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := registerServer(t, tt.response)
			var buf bytes.Buffer
			assert.EqualError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, loggedModelRegisterConfig), tt.want)
		})
	}
}

func TestRegisterLoggedModelTimesOutWhileStaging(t *testing.T) {
	srv, fake := registerServer(t, loggedModelStagingInProgress)
	fake.statuses = []string{statusInProgress}

	var buf bytes.Buffer
	err := runModelCmd(t, newRegisterCommandWithPollInterval(100*time.Millisecond), flags.OutputJSON, &buf, srv.URL,
		"file", writeConfigFile(t, "register.yaml", loggedModelRegisterConfig), "timeout", "500ms")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "TIMEOUT", got.Error.Code)
	assert.Equal(t, "air models register timed out while registering version 1 of main.models.fraud, which stays pending and can't be served. Run the command again with a longer --timeout to register a new version.", got.Error.Message)
	assert.Empty(t, fake.finalizeRequests)
}

// A stop once the wait for the copy is over lands on the finalize request, which may
// have reached the server, so the version may be ready.
func TestRegisterLoggedModelTimesOutAfterStaging(t *testing.T) {
	tests := []struct {
		name       string
		registered string
	}{
		{
			name:       "copied",
			registered: loggedModelStagingInProgress,
		},
		{
			name:       "nothing to copy",
			registered: strings.ReplaceAll(loggedModelStagingInProgress, `"model_artifact": {"state": "IN_PROGRESS"}`, `"model_artifact": {"state": "NOT_STAGED"}`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeModelServing(t, tt.registered)
			fake.statuses = []string{statusSucceeded}
			// The finalize request hangs until the client gives up, so the deadline ends the
			// wait. The body is read first: the server notices the client going away only
			// once the body is consumed.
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
				"file", writeConfigFile(t, "register.yaml", loggedModelRegisterConfig), "timeout", "500ms")
			require.ErrorIs(t, err, root.ErrAlreadyPrinted)
			var got errorEnvelope
			require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
			assert.Equal(t, "TIMEOUT", got.Error.Code)
			assert.Equal(t, "air models register timed out while finalizing version 1 of main.models.fraud. Unless the version is ready, it stays pending and can't be served. Run the command again with a longer --timeout to register a new version.", got.Error.Message)
		})
	}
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

func TestRegisterRefusesAZeroTimeout(t *testing.T) {
	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, "", commandRegisterConfig, "timeout", "0s", "dry-run", "true")
	assert.ErrorContains(t, err, "--timeout must be positive")
}

func TestRegisterRefusesAnEmptyModelSourceFlag(t *testing.T) {
	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputText, &buf, "", commandRegisterConfig, "model-source", "", "dry-run", "true")
	assert.ErrorContains(t, err, "--model-source cannot be empty")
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

// A serving environment reason of only control characters is no reason: a ready version
// warns without one, and JSON has no environment_staging_failure_message.
func TestRegisterWarnsWithoutAControlOnlyEnvironmentReason(t *testing.T) {
	srv, _ := registerServer(t, withFailureMessage(t, withEnvironmentFailed(t, stagingReady), "environment_artifact", `\u0007`))

	var buf bytes.Buffer
	require.NoError(t, runRegisterCmd(t, flags.OutputText, &buf, srv.URL, commandRegisterConfig))
	assert.Contains(t, buf.String(), "Version 3 of main.models.qwen is ready.")
	assert.NotContains(t, buf.String(), `\u0007`)

	buf.Reset()
	require.NoError(t, runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig))
	assert.NotContains(t, buf.String(), "environment_staging_failure_message")
}

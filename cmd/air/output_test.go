package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderEnvelope(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	require.NoError(t, renderEnvelope(ctx, getData{RunID: "1", Status: "RUNNING"}))
}

// withOutput registers the --output flag on cmd and sets it, mirroring how the
// root command wires output mode in production. Subcommand unit tests need it
// because they invoke RunE without going through the root command.
// withOutput adds the flags the root command gives every command: the output format and
// the profile, which a dry run reads.
func withOutput(cmd *cobra.Command, output flags.Output) *cobra.Command {
	cmd.Flags().Var(&output, "output", "")
	cmd.Flags().String("profile", "", "")
	return cmd
}

func TestRenderErrorJSON(t *testing.T) {
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
	cmd := withOutput(&cobra.Command{}, flags.OutputJSON)

	err := renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false, errors.New("run 1 not found"))
	// JSON mode prints the envelope, so Cobra must stay silent but still exit non-zero.
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	// The envelope must match the Python air CLI's print_json_error shape exactly.
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, 1, got.V)
	assert.NotEmpty(t, got.TS)
	assert.Equal(t, jsonError{Code: "NOT_FOUND", Kind: "NOT_FOUND", Message: "run 1 not found"}, got.Error)
}

func TestRenderErrorText(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	cmd := withOutput(&cobra.Command{}, flags.OutputText)
	want := errors.New("run 1 not found")
	require.Equal(t, want, renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false, want))
}

func TestRenderErrorKeepsExitStatusOfCause(t *testing.T) {
	for _, output := range []flags.Output{flags.OutputText, flags.OutputJSON} {
		ctx := cmdio.MockDiscard(t.Context())
		cmd := withOutput(&cobra.Command{}, output)
		err := renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, fs.ErrNotExist)
		assert.Equal(t, exitcode.FileSystem, root.ExitStatus(err), output)
	}
}

func TestRenderAPIErrorRetryableOnlyIfTransient(t *testing.T) {
	for status, retryable := range map[int]bool{400: false, 403: false, 503: true} {
		var buf bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
		cmd := withOutput(&cobra.Command{}, flags.OutputJSON)
		_ = renderAPIError(ctx, cmd, &apierr.APIError{StatusCode: status, Message: "m"})
		var got errorEnvelope
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		assert.Equal(t, retryable, got.Error.Retryable, status)
	}
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
	_ = renderAPIError(ctx, withOutput(&cobra.Command{}, flags.OutputJSON), errors.New("unknown"))
	var unknown errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &unknown))
	assert.True(t, unknown.Error.Retryable)
}

func TestAirAuthFailuresExit4AndArePermanent(t *testing.T) {
	render := func(f func(context.Context, *cobra.Command) error) (jsonError, error) {
		var buf bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &buf, &buf, "", ""))
		err := f(ctx, withOutput(&cobra.Command{}, flags.OutputJSON))
		var got errorEnvelope
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		return got.Error, err
	}

	// No credentials: the message names the fix, and the cause sets the exit code.
	got, err := render(func(ctx context.Context, cmd *cobra.Command) error {
		return authError(ctx, cmd, config.ErrCannotConfigureDefault)
	})
	assert.Equal(t, errNoProfile.Error(), got.Message)
	assert.Equal(t, exitcode.Auth, root.ExitStatus(err))

	// A missing login is not retryable.
	got, err = render(func(ctx context.Context, cmd *cobra.Command) error {
		return renderAPIError(ctx, cmd, fmt.Errorf("token: %w", u2m.ErrMissingRefreshToken))
	})
	assert.False(t, got.Retryable)
	assert.Equal(t, exitcode.Auth, root.ExitStatus(err))
}

// bundleDiagnosticsCmd returns a command whose context holds two logged bundle
// errors, as root.MustWorkspaceClient leaves it, with the JSON envelope going to stdout.
func bundleDiagnosticsCmd(t *testing.T, output flags.Output, stdout *bytes.Buffer) *cobra.Command {
	var stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), output, nil, stdout, &stderr, "", ""))
	ctx = logdiag.InitContext(ctx)
	logdiag.LogDiag(ctx, diag.Diagnostic{
		Severity:  diag.Error,
		Summary:   "first error",
		Detail:    "details stay on stderr",
		Locations: []diag.Location{{File: "databricks.yml", Line: 4, Column: 5}},
	})
	logdiag.LogDiag(ctx, diag.Diagnostic{Severity: diag.Error, Summary: "second error"})
	cmd := withOutput(&cobra.Command{}, output)
	cmd.SetContext(ctx)
	return cmd
}

func TestRenderBundleDiagnosticsErrorJSON(t *testing.T) {
	var stdout bytes.Buffer
	cmd := bundleDiagnosticsCmd(t, flags.OutputJSON, &stdout)

	err := renderBundleDiagnosticsError(cmd, root.ErrAlreadyPrinted)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	var got errorEnvelope
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &got))
	assert.Equal(t, jsonError{Code: "INVALID_ARGS", Kind: "PERMANENT", Message: "first error (in databricks.yml:4:5); 1 more error"}, got.Error)
}

func TestRenderBundleDiagnosticsErrorPassesThrough(t *testing.T) {
	// Text mode: the diagnostics on stderr are the whole report.
	var stdout bytes.Buffer
	cmd := bundleDiagnosticsCmd(t, flags.OutputText, &stdout)
	require.Equal(t, root.ErrAlreadyPrinted, renderBundleDiagnosticsError(cmd, root.ErrAlreadyPrinted))
	assert.Empty(t, stdout.String())

	// Any other error is the caller's to render.
	cmd = bundleDiagnosticsCmd(t, flags.OutputJSON, &stdout)
	want := errors.New("no credentials")
	require.Equal(t, want, renderBundleDiagnosticsError(cmd, want))
	require.NoError(t, renderBundleDiagnosticsError(cmd, nil))
	assert.Empty(t, stdout.String())
}

func TestBundleDiagnosticsMessage(t *testing.T) {
	assert.Equal(t, "only error", bundleDiagnosticsMessage(logdiag.LogDiagData{Errors: 1, FirstErrorSummary: "only error"}))
	assert.Equal(t, "first error (in a.yml:1:2); 2 more errors", bundleDiagnosticsMessage(logdiag.LogDiagData{
		Errors:             3,
		FirstErrorSummary:  "first error",
		FirstErrorLocation: diag.Location{File: "a.yml", Line: 1, Column: 2},
	}))
}

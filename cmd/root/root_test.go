package root

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	stdlog "log" //nolint:depguard // checks the standard log package that slog.SetDefault redirects
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecuteEnrichesAuthErrors(t *testing.T) {
	ctx := t.Context()
	stderr := &bytes.Buffer{}

	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return &apierr.APIError{
				StatusCode: 403,
				ErrorCode:  "PERMISSION_DENIED",
				Message:    "no access",
			}
		},
	}
	cmd.SetErr(stderr)

	// Simulate MustWorkspaceClient setting config in context via PersistentPreRunE.
	cmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		cfg := &config.Config{
			Host:     "https://test.cloud.databricks.com",
			Profile:  "test-profile",
			AuthType: "pat",
		}
		ctx := cmdctx.SetConfigUsed(cmd.Context(), cfg)
		cmd.SetContext(ctx)
		return nil
	}

	err := execute(ctx, cmd, nil)
	require.Error(t, err)

	output := stderr.String()
	assert.Contains(t, output, "no access")
	assert.Contains(t, output, "Next steps:")
}

func TestExecuteNoEnrichmentWithoutConfigUsed(t *testing.T) {
	ctx := t.Context()
	stderr := &bytes.Buffer{}

	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return &apierr.APIError{
				StatusCode: 403,
				ErrorCode:  "PERMISSION_DENIED",
				Message:    "no access",
			}
		},
	}
	cmd.SetErr(stderr)

	err := execute(ctx, cmd, nil)
	require.Error(t, err)

	output := stderr.String()
	assert.Contains(t, output, "no access")
	assert.NotContains(t, output, "Profile:")
	assert.NotContains(t, output, "Next steps:")
}

func TestExecuteDescribesAndEnrichesSDKGoErrors(t *testing.T) {
	ctx := t.Context()
	stderr := &bytes.Buffer{}

	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return sdkgoapierr.FromHTTP(sdkgoapierr.HTTPInput{
				StatusCode: http.StatusForbidden,
				Body:       []byte(`{"error_code": "PERMISSION_DENIED", "message": "User does not have READ VOLUME."}`),
			})
		},
	}
	cmd.SetErr(stderr)
	cmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		cfg := &config.Config{
			Host:     "https://example.test",
			Profile:  "test-profile",
			AuthType: "pat",
		}
		cmd.SetContext(cmdctx.SetConfigUsed(cmd.Context(), cfg))
		return nil
	}

	err := execute(ctx, cmd, nil)
	require.Error(t, err)

	output := stderr.String()
	assert.True(t, strings.HasPrefix(output, "Error: User does not have READ VOLUME.\n"), "got: %s", output)
	assert.NotContains(t, output, "databricks-api error:")
	assert.Contains(t, output, "Host:      https://example.test")
	assert.Contains(t, output, "Next steps:")
}

func TestExecuteAppendsAccountHostHint(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(ctx context.Context) context.Context
		wantHint bool
	}{
		{
			name: "workspace client on account console host",
			setup: func(ctx context.Context) context.Context {
				cfg := &config.Config{Host: "https://accounts.test", Profile: "acc"}
				ctx = cmdctx.SetConfigUsed(ctx, cfg)
				return cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{Config: cfg})
			},
			wantHint: true,
		},
		{
			name: "workspace client on workspace host",
			setup: func(ctx context.Context) context.Context {
				cfg := &config.Config{Host: "https://adb-123.test", Profile: "ws"}
				ctx = cmdctx.SetConfigUsed(ctx, cfg)
				return cmdctx.SetWorkspaceClient(ctx, &databricks.WorkspaceClient{Config: cfg})
			},
			wantHint: false,
		},
		{
			// `databricks account ...` commands configure an account client,
			// not a workspace client, so the hint must stay silent.
			name: "account client on account console host",
			setup: func(ctx context.Context) context.Context {
				cfg := &config.Config{Host: "https://accounts.test", Profile: "acc"}
				ctx = cmdctx.SetConfigUsed(ctx, cfg)
				return cmdctx.SetAccountClient(ctx, &databricks.AccountClient{Config: cfg})
			},
			wantHint: false,
		},
		{
			name: "no client on account console host",
			setup: func(ctx context.Context) context.Context {
				cfg := &config.Config{Host: "https://accounts.test", Profile: "acc"}
				return cmdctx.SetConfigUsed(ctx, cfg)
			},
			wantHint: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr := &bytes.Buffer{}
			cmd := &cobra.Command{
				Use:           "test",
				SilenceUsage:  true,
				SilenceErrors: true,
				RunE: func(cmd *cobra.Command, args []string) error {
					// The account console returns unstructured junk for
					// workspace API paths; this is one real example.
					return errors.New("received HTML response instead of JSON")
				},
			}
			cmd.SetErr(stderr)
			cmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
				cmd.SetContext(tt.setup(cmd.Context()))
				return nil
			}

			err := execute(t.Context(), cmd, nil)
			require.Error(t, err)

			output := stderr.String()
			assert.Contains(t, output, "received HTML response instead of JSON")
			if tt.wantHint {
				assert.Contains(t, output, "account console host")
				assert.Contains(t, output, "databricks auth login --host")
			} else {
				assert.NotContains(t, output, "account console host")
			}
		})
	}
}

func TestExecuteErrAlreadyPrintedNotEnriched(t *testing.T) {
	ctx := t.Context()
	stderr := &bytes.Buffer{}

	cmd := &cobra.Command{
		Use:           "test",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return ErrAlreadyPrinted
		},
	}
	cmd.SetErr(stderr)

	err := execute(ctx, cmd, nil)
	require.Error(t, err)
	assert.Empty(t, stderr.String())
}

func TestExecuteWithNilArgsRunsWithoutArgs(t *testing.T) {
	processArgs := os.Args
	t.Cleanup(func() { os.Args = processArgs })
	os.Args = []string{"databricks", "process-arg"}

	var got []string
	cmd := &cobra.Command{
		Use: "test",
		RunE: func(cmd *cobra.Command, args []string) error {
			got = args
			return nil
		},
	}
	require.NoError(t, execute(t.Context(), cmd, nil))
	assert.NotNil(t, got, "RunE did not run")
	assert.Empty(t, got)
}

func TestExecuteLogsExitStatus(t *testing.T) {
	keepDefaultLogger(t)
	logFile := filepath.Join(t.TempDir(), "run.log")
	cmd := newRootCommand(t.Context())
	cmd.AddCommand(&cobra.Command{
		Use: "fail",
		RunE: func(*cobra.Command, []string) error {
			return &ExitStatusError{Status: 2, Err: errors.New("binding failed")}
		},
	})
	cmd.SetErr(io.Discard)

	err := execute(t.Context(), cmd, []string{"fail", "--log-file", logFile, "--log-level", "info", "--log-format", "json"})
	require.Error(t, err)
	assert.Equal(t, 2, ExitStatus(err))

	content, readErr := os.ReadFile(logFile)
	require.NoError(t, readErr)
	var failed map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(string(content)), "\n") {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if rec["msg"] == "failed execution" {
			failed = rec
		}
	}
	require.NotNil(t, failed, "no failed execution record in %s", logFile)
	assert.Equal(t, "2", failed["exit_code"])
}

// TestExecuteRestoresStdLogOutput checks that the standard log package writes where it did before Execute, not to the
// log file that Execute closes. slog.SetDefault redirects the standard log package to a non-default handler.
func TestExecuteRestoresStdLogOutput(t *testing.T) {
	keepDefaultLogger(t)
	var out bytes.Buffer
	prevWriter, prevFlags := stdlog.Writer(), stdlog.Flags()
	stdlog.SetOutput(&out)
	t.Cleanup(func() {
		stdlog.SetOutput(prevWriter)
		stdlog.SetFlags(prevFlags)
	})

	logFile := filepath.Join(t.TempDir(), "run.log")
	cmd := newRootCommand(t.Context())
	cmd.AddCommand(&cobra.Command{
		Use:  "ok",
		RunE: func(*cobra.Command, []string) error { return nil },
	})
	cmd.SetErr(io.Discard)
	require.NoError(t, execute(t.Context(), cmd, []string{"ok", "--log-file", logFile, "--log-level", "debug"}))

	stdlog.Print("after execute")
	assert.Equal(t, prevFlags, stdlog.Flags())
	assert.Contains(t, out.String(), "after execute")
}

// A signal that auto-install caught ends the CLI only after the telemetry is
// uploaded and the log file is closed.
func TestExecuteRaisesTheSignalAutoInstallCaught(t *testing.T) {
	keepDefaultLogger(t)
	prevRun, prevRaise := autoinstall.Run, raise
	t.Cleanup(func() { autoinstall.Run, raise = prevRun, prevRaise })
	autoinstall.Run = func(*cobra.Command) os.Signal { return os.Interrupt }
	logFile := filepath.Join(t.TempDir(), "run.log")
	var raised []os.Signal
	var logged string
	raise = func(sig os.Signal) {
		raised = append(raised, sig)
		content, err := os.ReadFile(logFile)
		require.NoError(t, err)
		logged = string(content)
	}

	cmd := newRootCommand(t.Context())
	cmd.AddCommand(&cobra.Command{
		Use:  "ok",
		RunE: func(*cobra.Command, []string) error { return nil },
	})
	cmd.SetErr(io.Discard)
	require.NoError(t, execute(t.Context(), cmd, []string{"ok", "--log-file", logFile, "--log-level", "debug"}))

	assert.Equal(t, []os.Signal{os.Interrupt}, raised)
	assert.Contains(t, logged, "no telemetry logs to upload", "the telemetry upload runs before the CLI ends")
}

// A signal that a command caught to report its progress ends the CLI only after
// the command's error is printed and the telemetry is uploaded.
func TestExecuteRaisesTheSignalACommandCaught(t *testing.T) {
	keepDefaultLogger(t)
	prevRaise := raise
	t.Cleanup(func() { raise = prevRaise })
	logFile := filepath.Join(t.TempDir(), "run.log")
	var stderr bytes.Buffer
	var raised []os.Signal
	var printed, logged string
	raise = func(sig os.Signal) {
		raised = append(raised, sig)
		printed = stderr.String()
		content, err := os.ReadFile(logFile)
		require.NoError(t, err)
		logged = string(content)
	}

	cmd := newRootCommand(t.Context())
	cmd.AddCommand(&cobra.Command{
		Use: "stopped",
		RunE: func(cmd *cobra.Command, _ []string) error {
			SetCaughtSignal(cmd.Context(), os.Interrupt)
			return errors.New("records 1-10 written; the command was interrupted")
		},
	})
	cmd.SetErr(&stderr)
	require.Error(t, execute(t.Context(), cmd, []string{"stopped", "--log-file", logFile, "--log-level", "debug"}))

	assert.Equal(t, []os.Signal{os.Interrupt}, raised)
	assert.Contains(t, printed, "Error: records 1-10 written; the command was interrupted")
	assert.Contains(t, logged, "no telemetry logs to upload", "the telemetry upload runs before the CLI ends")
}

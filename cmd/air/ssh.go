package aircmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
)

// The in-job launcher reads these to start this CLI's own `ssh server` under the session name
// the client waits on, from the binaries this client uploads for its version.
const (
	sshSessionIDEnvVar  = "DATABRICKS_AIR_SSH_SESSION_ID"
	sshCLIVersionEnvVar = "DATABRICKS_AIR_SSH_CLI_VERSION"
)

// interactiveSettings is the ai_runtime_task.interactive block of an `air ssh` run.
type interactiveSettings struct {
	// Zero leaves the time limit to the server, which owns the default and the maximum.
	timeLimitMinutes int64
}

func (s *interactiveSettings) body() map[string]any {
	if s.timeLimitMinutes == 0 {
		return map[string]any{}
	}
	return map[string]any{"time_limit_minutes": s.timeLimitMinutes}
}

// SSHTunnel is the SSH tunnel client `air ssh` connects with. cmd/cmd.go supplies it from
// experimental/ssh, which cmd/air may not import.
type SSHTunnel struct {
	// Prepare checks s, uploads this CLI version's server binaries, then creates the session's
	// secret scope and client key. It returns the scope so a caller can delete it if the server
	// never starts.
	Prepare func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) (string, error)
	// Connect waits for the server started under the session name and connects to it.
	Connect func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error
}

// SSHServer is the server inside an `air ssh` run, as the tunnel client waits for it.
type SSHServer struct {
	Session string
	// Returns an error once the run has ended and the server can no longer start.
	Check   func(ctx context.Context) error
	Timeout time.Duration
	IDE     string
	Args    []string
	// Don't check or update the IDE's settings, as `ssh connect --skip-settings-check`.
	SkipSettingsCheck bool
}

// NewSSHCommand returns `air ssh`. It is added from cmd/cmd.go, which can supply the tunnel.
func NewSSHCommand(tunnel SSHTunnel) *cobra.Command {
	var (
		file           string
		overrides      []string
		timeLimit      time.Duration
		startupTimeout time.Duration
		ide            string
		skipSettings   bool
	)
	cmd := &cobra.Command{
		Use:   "ssh -f FILE [-- SSH_ARGS...]",
		Short: "Start an interactive run and open an SSH session to it",
		Long: `Start an interactive run from a workload YAML config and connect to it over SSH.

The run's node stays up after its command finishes, until the time limit or until
the run is cancelled. Arguments after -- are passed to the ssh client.`,
		Hidden:  true,
		GroupID: runGroupID,
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to the workload YAML config")
	cmd.Flags().StringArrayVar(&overrides, "override", nil, "Override a YAML field, e.g. compute.num_accelerators=8 (repeatable)")
	cmd.Flags().DurationVar(&timeLimit, "time-limit", 0, "How long the session may run, e.g. 2h (default: set by the server)")
	cmd.Flags().DurationVar(&startupTimeout, "startup-timeout", time.Hour, "How long to wait for compute and the SSH server to start")
	cmd.Flags().StringVar(&ide, "ide", "", "Open a remote IDE window instead of a terminal: vscode or cursor")
	cmd.Flags().BoolVar(&skipSettings, "skip-settings-check", false, "Skip checking and updating the IDE's settings, as for ssh connect")
	_ = cmd.MarkFlagRequired("file")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		// As in ssh connect: the IDE's reconnects run outside any bundle, so auth must not come
		// from one.
		cmd.SetContext(root.SkipLoadBundle(cmd.Context()))
		if err := root.MustWorkspaceClient(cmd, args); err != nil {
			return renderWorkspaceClientError(cmd.Context(), cmd, err)
		}
		return nil
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		// Only the IDE path has settings to check.
		if skipSettings && ide == "" {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, errors.New("--skip-settings-check can only be used with --ide"))
		}
		cfg, err := loadRunConfigWithOverrides(ctx, file, overrides)
		if err != nil {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
		}
		session, err := newSSHSessionName()
		if err != nil {
			return err
		}
		if err := makeInteractive(cfg, session, build.GetInfo().Version, timeLimit, startupTimeout); err != nil {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
		}

		w := cmdctx.WorkspaceClient(ctx)
		var runID int64
		server := SSHServer{
			Session: session,
			// Called only while connecting, after submit has set runID.
			Check:             func(ctx context.Context) error { return runAliveCheck(w, runID)(ctx) },
			Timeout:           startupTimeout,
			IDE:               ide,
			Args:              args,
			SkipSettingsCheck: skipSettings,
		}
		// Before submit, so bad options fail before a run starts, and the server finds its key
		// and binaries as soon as the run does.
		if _, err := tunnel.Prepare(ctx, w, server); err != nil {
			return err
		}
		cmdio.LogString(ctx, "Submitting interactive run: "+cfg.ExperimentName)
		runID, dashboardURL, err := submitWorkload(ctx, w, cfg, file, "", true)
		if err != nil {
			// Same as air run. Only here: a session's own exit status is not a CLI error.
			return withDebugErrorTip(cmd, err)
		}
		printSubmitResult(ctx, cmd.OutOrStdout(), strconv.FormatInt(runID, 10), dashboardURL)
		grantSubmittedPermissions(ctx, w, runID, cfg.Permissions, true)

		return tunnel.Connect(ctx, w, server)
	}
	return cmd
}

// makeInteractive turns cfg into an `air ssh` run: the interactive block, plus the env vars that
// tell the in-job launcher which session and CLI version to start the server with.
func makeInteractive(cfg *runConfig, session, version string, timeLimit, startupTimeout time.Duration) error {
	if timeLimit < 0 {
		return fmt.Errorf("--time-limit cannot be negative, got %s", timeLimit)
	}
	if startupTimeout <= 0 {
		return fmt.Errorf("--startup-timeout must be positive, got %s", startupTimeout)
	}
	// Jobs returns the existing run for a repeated token, and that run waits under its own,
	// older session name, so this client would never find its server.
	if cfg.IdempotencyToken != nil {
		return errors.New("idempotency_token cannot be used with air ssh: each launch starts a new session")
	}
	for _, name := range []string{sshSessionIDEnvVar, sshCLIVersionEnvVar} {
		if _, ok := cfg.EnvVariables[name]; ok {
			return fmt.Errorf("env_variables cannot set %s: air ssh sets it", name)
		}
		if _, ok := cfg.Secrets[name]; ok {
			return fmt.Errorf("secrets cannot set %s: air ssh sets it", name)
		}
		// A container's own variables override the run's, so the server would start under a
		// session the client isn't waiting for.
		for i, c := range cfg.Containers {
			if c.EnvironmentVariables == nil {
				continue
			}
			if _, ok := c.EnvironmentVariables.Variables[name]; ok {
				return fmt.Errorf("containers[%d].environment_variables cannot set %s: air ssh sets it", i, name)
			}
		}
	}
	if cfg.EnvVariables == nil {
		cfg.EnvVariables = map[string]string{}
	}
	cfg.EnvVariables[sshSessionIDEnvVar] = session
	cfg.EnvVariables[sshCLIVersionEnvVar] = version
	// Rounded up, so a limit under a minute still asks for a session.
	cfg.interactive = &interactiveSettings{timeLimitMinutes: int64(math.Ceil(timeLimit.Minutes()))}
	return nil
}

// newSSHSessionName returns a fresh connection name. It must never repeat: the client accepts
// the first server it finds under the name, so a reused name could reach an earlier session.
func newSSHSessionName() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "air-ssh-" + hex.EncodeToString(b), nil
}

// runAliveCheck reports an error once the run has ended, so the client stops waiting for a
// server that will never start.
func runAliveCheck(w *databricks.WorkspaceClient, runID int64) func(context.Context) error {
	return func(ctx context.Context) error {
		run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
		// Rejected credentials, a lost permission or a missing run won't fix themselves.
		if errors.Is(err, apierr.ErrUnauthenticated) || errors.Is(err, apierr.ErrPermissionDenied) || errors.Is(err, apierr.ErrNotFound) {
			return fmt.Errorf("cannot read run %d: %w", runID, err)
		}
		if err != nil {
			// Any other failed status read says nothing about the run, so it doesn't end the wait.
			log.Debugf(ctx, "Failed to read the state of run %d: %v", runID, err)
			return nil //nolint:nilerr // see above
		}
		return runEndedError(run)
	}
}

func runEndedError(run *jobs.Run) error {
	if run.State == nil || !isTerminalState(run.State) {
		return nil
	}
	// A run cancelled or failed before its server came up often has no state message.
	if run.State.StateMessage == "" {
		return fmt.Errorf("run %d ended (%s)", run.RunId, displayRunStatus(run))
	}
	return fmt.Errorf("run %d ended (%s): %s", run.RunId, displayRunStatus(run), run.State.StateMessage)
}

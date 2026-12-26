package aircmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	sshcmd "github.com/databricks/cli/libs/ssh/cmd"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

// The in-job launcher reads these to start this CLI's own `ssh server` under the session name
// the client waits on, from the binaries this client uploads for its version.
const (
	sshSessionIDEnvVar  = "DATABRICKS_AIR_SSH_SESSION_ID"
	sshCLIVersionEnvVar = "DATABRICKS_AIR_SSH_CLI_VERSION"
	// Set only without --time-limit: how long the server waits after its last client disconnects
	// before it shuts down, which ends the run, as `ssh connect`'s server does.
	sshShutdownDelayEnvVar = "DATABRICKS_AIR_SSH_SHUTDOWN_DELAY_SECONDS"
	// Tells the launcher this CLI's server can serve a multi-node session: it passes a connection
	// on to the node asked for, and only node 0 creates the host key. The launcher refuses a
	// multi-node session without it, since an older server can do neither.
	sshMultiNodeEnvVar = "DATABRICKS_AIR_SSH_MULTI_NODE"
)

// sshSetupCommand is the command.sh an `air ssh` run uploads and submits. It runs on the node as
// the session's setup, before the SSH server starts, and does nothing: users run their commands
// over SSH. Sending it as command_path makes the upload stage the run's env vars and secrets
// next to it, as for an `air run`.
const sshSetupCommand = "#!/bin/bash\n# air ssh: this session has no setup of its own; run commands over SSH.\nexit 0\n"

const runCleanupTimeout = 30 * time.Second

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

// SSHTunnel is the SSH tunnel client `air ssh` connects with: libs/ssh's attach hook, or a fake
// in tests. Each step logs its own failure to the SSH tunnel's telemetry.
type SSHTunnel struct {
	// Check checks s and runs the checks `ssh connect` makes before it starts any compute:
	// serverless port forwarding, the IDE with its extension and settings, or ssh on PATH.
	Check func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error
	// Upload uploads this CLI version's server binaries, which the server in the run executes.
	Upload func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error
	// CreateKeys creates the session's secret scope, always a new one, and its client key, and
	// returns the scope. If the key fails, it deletes the scope itself.
	CreateKeys func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) (string, error)
	// Connect waits for the server started under the session name and connects to it.
	Connect func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error
	// DeleteScope deletes a scope CreateKeys created, best effort.
	DeleteScope func(ctx context.Context, w *databricks.WorkspaceClient, scope string)
	// NotConnected reports whether a Connect error came before a session was established.
	NotConnected func(err error) bool
	// RecordRun stores the session's run ID in its scope, for CleanupEnded.
	RecordRun func(ctx context.Context, w *databricks.WorkspaceClient, scope string, runID int64) error
	// DeleteLocal deletes the files this machine wrote for a session, best effort.
	DeleteLocal func(ctx context.Context, session string)
	// CleanupEnded deletes the scopes and local files of earlier sessions whose runs have ended, and
	// of those that recorded no run and are older than unrecordedAfter.
	CleanupEnded func(ctx context.Context, w *databricks.WorkspaceClient, unrecordedAfter time.Duration)
}

// SSHServer is the server inside an `air ssh` run, as the tunnel client waits for it.
type SSHServer struct {
	Session string
	// Returns an error once the run has ended and the server can no longer start, and a status to
	// show instead of the default wait text: AIR's status message while it has one, else a
	// neutral one until the run starts, else empty.
	Check   func(ctx context.Context) (string, error)
	Timeout time.Duration
	IDE     string
	Args    []string
	// Local server binaries to upload instead of the published release, for dev builds.
	ReleasesDir string
	// Apply IDE settings updates and install the IDE's SSH extension without asking.
	AutoApprove bool
	// Don't check or update the IDE's settings, as `ssh connect --skip-settings-check`.
	SkipSettingsCheck bool
	// The user set --time-limit, so the run stays up until then rather than ending once its
	// server has had no client for the idle delay.
	TimeLimitSet bool
	// The CLI version the server runs, for a reconnect to a server a run already started.
	Version string
	// The server was started by an earlier session, whose stored key pair it authorized.
	Reconnect bool
	// The node of a multi-node session to connect to. ChooseNode, when set, picks it instead once
	// the server reports more than one node; otherwise this node is used as it is.
	Node       int
	ChooseNode func(ctx context.Context, nodeCount int) (int, error)
}

// libsSSHTunnel is the tunnel `air ssh` uses: the attach hook in libs/ssh.
func libsSSHTunnel() SSHTunnel {
	return SSHTunnel{
		Check: func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error {
			return sshcmd.CheckAttach(ctx, w, attachOptions(s))
		},
		Upload: func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error {
			return sshcmd.UploadServerBinaries(ctx, w, attachOptions(s), s.ReleasesDir)
		},
		CreateKeys: func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) (string, error) {
			return sshcmd.CreateSessionKeys(ctx, w, attachOptions(s))
		},
		Connect: func(ctx context.Context, w *databricks.WorkspaceClient, s SSHServer) error {
			return sshcmd.Attach(ctx, w, attachOptions(s))
		},
		DeleteScope:  sshcmd.DeleteSessionScope,
		NotConnected: sshcmd.IsNotConnected,
		RecordRun:    sshcmd.RecordSessionRun,
		DeleteLocal:  sshcmd.DeleteSessionLocalFiles,
		CleanupEnded: func(ctx context.Context, w *databricks.WorkspaceClient, unrecordedAfter time.Duration) {
			sshcmd.CleanupEndedSessions(ctx, w, sshSessionPrefix, unrecordedAfter, func(ctx context.Context, runID int64) bool {
				return runEnded(ctx, w, runID)
			})
		},
	}
}

func attachOptions(s SSHServer) sshcmd.AttachOptions {
	return sshcmd.AttachOptions{
		ConnectionName:    s.Session,
		Check:             s.Check,
		Timeout:           s.Timeout,
		IDE:               s.IDE,
		AdditionalArgs:    s.Args,
		AutoApprove:       s.AutoApprove,
		SkipSettingsCheck: s.SkipSettingsCheck,
		ServerVersion:     s.Version,
		Reconnect:         s.Reconnect,
		Node:              s.Node,
		ChooseNode:        s.ChooseNode,
	}
}

// newSSHCommand returns `air ssh`, connecting with tunnel.
func newSSHCommand(tunnel SSHTunnel) *cobra.Command {
	var (
		file           string
		runID          int64
		overrides      []string
		timeLimit      time.Duration
		startupTimeout time.Duration
		ide            string
		skipSettings   bool
		releasesDir    string
		autoApprove    bool
		node           int
	)
	cmd := &cobra.Command{
		Use:   "ssh (-f FILE | --run RUN_ID) [-- SSH_ARGS...]",
		Short: "[Experimental] Start an interactive run and open an SSH session to it",
		Long: fmt.Sprintf(`EXPERIMENTAL: air ssh is an experimental command. Its behavior, flags and config
fields may change or be removed without notice, and it is available only in
workspaces where interactive sessions are enabled.

Start an interactive run from a workload YAML config and connect to it over SSH.

The config uses air run's fields, and its compute, environment dependencies,
env_variables and secrets reach the session's node. It takes no command, no
timeout_minutes, no containers, no idempotency_token and no max_retries above 0:
the session runs no command of its own, and its length is --time-limit (within
the workspace's limits; the default is set by the server).

As with ssh connect, leaving a session doesn't stop its run. Without --time-limit,
the run ends once no ssh client has been connected for %d minutes, and connecting
again within that time keeps it. With --time-limit, the run's node stays up until
that limit, even after the ssh client exits. Arguments after -- are passed to the
ssh client.

To reconnect to a session whose run is still up, pass its run ID with --run. This
starts no run, so --time-limit, --override and --releases-dir do not apply. The
reconnect works from any machine logged in as the user who started the run.

Examples:
  # Open a terminal on the session's node.
  databricks air ssh -f session.yaml

  # Run one command on the node and print its output.
  databricks air ssh -f session.yaml -- nvidia-smi

  # A two-hour session in VS Code.
  databricks air ssh -f session.yaml --time-limit 2h --ide vscode

  # Change a config field for this session only.
  databricks air ssh -f session.yaml --override compute.num_accelerators=8

  # Reconnect to a session whose run is still up.
  databricks air ssh --run RUN_ID

A run that stays up ends at its time limit; cancel it sooner with:
  databricks air cancel RUN_ID`, int(sshcmd.DefaultShutdownDelay.Minutes())),
		Hidden:  true,
		GroupID: runGroupID,
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to the workload YAML config")
	cmd.Flags().Int64Var(&runID, "run", 0, "Reconnect, instead of starting a session, to an air ssh run you started in this workspace that is still running, by its run ID")
	cmd.Flags().StringArrayVar(&overrides, "override", nil, "Override a YAML field, e.g. compute.num_accelerators=8 (repeatable)")
	cmd.Flags().DurationVar(&timeLimit, "time-limit", 0, "How long the session may run, e.g. 2h; the run stays up until then (default: set by the server, and the run ends once no client has been connected for a while)")
	cmd.Flags().DurationVar(&startupTimeout, "startup-timeout", time.Hour, "How long to wait for compute and the SSH server to start")
	cmd.Flags().StringVar(&ide, "ide", "", "Open a remote IDE window instead of a terminal: vscode or cursor")
	cmd.Flags().BoolVar(&skipSettings, "skip-settings-check", false, "Skip checking and updating the IDE's settings, as for ssh connect")
	cmd.Flags().StringVar(&releasesDir, "releases-dir", "", "Directory with locally built server binaries to upload, as for ssh connect")
	_ = cmd.Flags().MarkHidden("releases-dir")
	cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip confirmation prompts, installing IDE extensions and applying IDE settings without asking")
	cmd.Flags().IntVar(&node, "node", 0, "Node of a multi-node session to connect to, numbered as in air logs --node")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		// Checked here rather than as a cobra flag group, whose message names neither use.
		if cmd.Flags().Changed("file") == cmd.Flags().Changed("run") {
			return exitcode.AsUsage(errors.New("pass either -f FILE to start a session or --run RUN_ID to reconnect to one"))
		}
		// As in ssh connect: the IDE's reconnects run outside any bundle, so auth must not come
		// from one.
		cmd.SetContext(root.SkipLoadBundle(cmd.Context()))
		// Before auth, so a JSON caller gets this answer rather than an auth error.
		if root.OutputType(cmd) == flags.OutputJSON {
			return renderError(cmd.Context(), cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(errors.New("air ssh does not support --output json: the session is an interactive terminal or IDE")))
		}
		if err := root.MustWorkspaceClient(cmd, args); err != nil {
			return renderWorkspaceClientError(cmd.Context(), cmd, err)
		}
		return nil
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		cmdio.LogString(ctx, experimentalWarning)
		// Only the IDE path has prompts for --auto-approve to answer.
		if autoApprove && ide == "" {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(errors.New("--auto-approve can only be used with --ide")))
		}
		// Only the IDE path has settings to check.
		if skipSettings && ide == "" {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(errors.New("--skip-settings-check can only be used with --ide")))
		}
		// Before the config check, which reaches the workspace: this one needs no answer from it.
		if ide != "" && len(args) > 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(sshcmd.ErrArgsWithIDE))
		}
		if node < 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(fmt.Errorf("--node must not be negative, got %d", node)))
		}
		if cmd.Flags().Changed("run") {
			if err := checkReconnectFlags(cmd, runID, startupTimeout); err != nil {
				return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(err))
			}
			// As for a first session: a Ctrl-C ends the attach, and the run is left up.
			ctx, stopInterrupt := notifyInterrupt(ctx, syscall.SIGHUP, syscall.SIGTERM)
			defer stopInterrupt()
			return reconnectRun(ctx, cmdctx.WorkspaceClient(ctx), tunnel, runID, SSHServer{
				Timeout:           startupTimeout,
				IDE:               ide,
				Args:              args,
				AutoApprove:       autoApprove,
				SkipSettingsCheck: skipSettings,
				Node:              node,
				ChooseNode:        nodeChooser(cmd, args),
			})
		}
		cfg, err := loadSSHRunConfig(ctx, file, overrides)
		if err != nil {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
		}
		session, err := newSSHSessionName()
		if err != nil {
			return err
		}
		// Its checks are of flags and of names the config must not set, both input to fix.
		if err := makeInteractive(cfg, session, build.GetInfo().Version, timeLimit, startupTimeout); err != nil {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, exitcode.AsUsage(err))
		}
		if msg := missingTorchWarning(ctx, cfg, newCodeSourceScan(cfg, file)); msg != "" {
			cmdio.LogString(ctx, msg)
		}

		w := cmdctx.WorkspaceClient(ctx)
		server := SSHServer{
			Session:           session,
			Timeout:           startupTimeout,
			IDE:               ide,
			Args:              args,
			ReleasesDir:       releasesDir,
			AutoApprove:       autoApprove,
			SkipSettingsCheck: skipSettings,
			Node:              node,
			ChooseNode:        nodeChooser(cmd, args),
			// Zero leaves the limit to the server and sends the idle delay, as when unset.
			TimeLimitSet: timeLimit > 0,
		}
		// From here a Ctrl-C, a closed terminal or a kill must not just end the process: the scope
		// and, after submit, the run have to be cleaned up. The root command installs no handler,
		// and client.Run installs its own only once Connect starts.
		ctx, stopInterrupt := notifyInterrupt(ctx, syscall.SIGHUP, syscall.SIGTERM)
		defer stopInterrupt()
		return runSSHSession(ctx, w, tunnel, server, sshSubmit{
			preflight: func(ctx context.Context) error {
				// The same check submit makes, with the same answer for a workspace where
				// interactive sessions are off.
				_, funcDir, commandPath, err := prospectiveLaunchPaths(ctx, w, cfg)
				if err != nil {
					return err
				}
				_, err = preflightValidate(ctx, w, cfg, commandPath, submittedContainers(cfg, funcDir), effectiveIdempotencyToken("", cfg.IdempotencyToken))
				return withDebugErrorTip(cmd, sshSubmitError(err))
			},
			submit: func(ctx context.Context) (int64, string, error) {
				cmdio.LogString(ctx, "Submitting interactive run: "+cfg.ExperimentName)
				runID, dashboardURL, err := submitWorkload(ctx, w, cfg, file, "", true)
				err = sshSubmitError(err)
				// Same as air run. Only here: a session's own exit status is not a CLI error.
				return runID, dashboardURL, withDebugErrorTip(cmd, err)
			},
			submitted: func(ctx context.Context, runID int64, dashboardURL string) {
				// To stderr: stdout is the session's, so `-- cmd > file` captures the command's
				// output alone.
				printSubmitResult(ctx, cmd.ErrOrStderr(), strconv.FormatInt(runID, 10), dashboardURL)
				// Said before SSH opens, so a user knows the run outlives the session.
				fmt.Fprintln(cmd.ErrOrStderr(), reservationHint(w.Config.Profile, runID, server.TimeLimitSet))
				grantSubmittedPermissions(ctx, w, runID, cfg.Permissions, true)
			},
		})
	}
	return cmd
}

const (
	interruptedBeforeSubmit  = "Interrupted before the run was submitted."
	interruptedBeforeConnect = "Interrupted before connecting."
)

// sshSubmit submits an `air ssh` run and reports it, apart from runSSHSession so a test can
// drive its cleanup paths without staging a workload.
type sshSubmit struct {
	// Checks the config with the backend before anything is created, so a workspace where
	// interactive sessions are off, or a config it refuses, fails before the binary upload and
	// the scope. An unavailable check doesn't block: submit checks again.
	preflight func(ctx context.Context) error
	// Submits the run. A Ctrl-C stops staging; the submit request itself is not interrupted, so
	// a run it created always comes back with its ID.
	submit func(ctx context.Context) (runID int64, dashboardURL string, err error)
	// Reports a submitted run, once it is known that a session will be attempted.
	submitted func(ctx context.Context, runID int64, dashboardURL string)
}

// runSSHSession checks the config, prepares the server, submits its run and connects, and cleans
// up whatever no session will use: the scope when the run was never submitted, and the run too
// when nobody connected. ctx is canceled by an interrupt.
func runSSHSession(ctx context.Context, w *databricks.WorkspaceClient, tunnel SSHTunnel, server SSHServer, sub sshSubmit) error {
	if err := sub.preflight(ctx); err != nil {
		if ctx.Err() != nil {
			cmdio.LogString(ctx, interruptedBeforeSubmit)
			return root.ErrAlreadyPrinted
		}
		return err
	}
	// Each launch leaves a scope and local files behind for its session; this bounds them to the
	// sessions whose runs are still up.
	// A session records its run right after submit, so one with no run that is older than a
	// startup timeout was cut short before it could.
	tunnel.CleanupEnded(ctx, w, server.Timeout)
	var runID int64
	// Called only while connecting, after submit has set runID. Built on the first call, since the
	// check keeps its last status between polls.
	var check func(context.Context) (string, error)
	server.Check = func(ctx context.Context) (string, error) {
		if check == nil {
			check = runAliveCheck(w, runID, false)
		}
		return check(ctx)
	}
	// Before submit, so bad options fail before a run starts, and the server finds its key
	// and binaries as soon as the run does.
	scope, err := prepareSSHServer(ctx, w, tunnel, server)
	if err != nil {
		// Nothing is left behind: CreateKeys deletes its scope when the key fails.
		if ctx.Err() != nil {
			cmdio.LogString(ctx, interruptedBeforeSubmit)
			return root.ErrAlreadyPrinted
		}
		return err
	}
	if ctx.Err() != nil {
		tunnel.DeleteScope(ctx, w, scope)
		cmdio.LogString(ctx, interruptedBeforeSubmit)
		return root.ErrAlreadyPrinted
	}
	runID, dashboardURL, err := sub.submit(ctx)
	if err != nil {
		tunnel.DeleteScope(ctx, w, scope)
		// A Ctrl-C during staging ends submit with context.Canceled.
		if ctx.Err() != nil {
			cmdio.LogString(ctx, interruptedBeforeSubmit)
			return root.ErrAlreadyPrinted
		}
		return err
	}
	if ctx.Err() != nil {
		// A run that couldn't be canceled keeps its scope, so its server can still start, and the
		// scope records the run, so a later cleanup finds it once the run ends.
		if cancelSessionRun(ctx, w, runID, "which no session connected to", server.TimeLimitSet) {
			tunnel.DeleteScope(ctx, w, scope)
		} else if err := recordSessionRun(ctx, w, tunnel, scope, runID); err != nil {
			log.Warnf(ctx, "Failed to record run %d in secret scope %s: %v", runID, scope, err)
		}
		cmdio.LogString(ctx, interruptedBeforeConnect)
		return root.ErrAlreadyPrinted
	}
	// A session the cleanup can't see would keep its scope past its run, or lose it to the age rule
	// while it still runs, so a run that can't be recorded is stopped before anyone connects.
	if err := recordSessionRun(ctx, w, tunnel, scope, runID); err != nil {
		if cancelSessionRun(ctx, w, runID, "whose session could not be recorded", server.TimeLimitSet) {
			tunnel.DeleteScope(ctx, w, scope)
		}
		return fmt.Errorf("failed to record run %d in secret scope %s: %w", runID, scope, err)
	}
	sub.submitted(ctx, runID, dashboardURL)

	recordPickedNode(&server)
	err = tunnel.Connect(ctx, w, server)
	if err != nil && tunnel.NotConnected(err) {
		// Nobody reached the session, so don't leave its GPUs up until the time limit, or its
		// scope behind. A run that already ended, for example one whose server could not start,
		// has nothing to cancel. The connect may have ended on Ctrl-C; these calls detach from
		// ctx's cancellation.
		if runKnownEnded(ctx, w, runID) || cancelSessionRun(ctx, w, runID, "which no session connected to", server.TimeLimitSet) {
			tunnel.DeleteScope(ctx, w, scope)
			tunnel.DeleteLocal(ctx, server.Session)
		}
		if interrupted(ctx, err) {
			cmdio.LogString(ctx, interruptedBeforeConnect)
			return root.ErrAlreadyPrinted
		}
		return err
	}
	// As with `ssh connect`, leaving cancels nothing: the run ends at its time limit or, with no
	// --time-limit, when its server has had no client for the idle delay.
	reportRunStillUp(ctx, w, runID, server.IDE, server.TimeLimitSet, server.Node)
	return err
}

// recordPickedNode makes the node server.ChooseNode picks also server.Node, so the reconnect hint
// printed after the session names the node the user picked, not node 0.
func recordPickedNode(server *SSHServer) {
	choose := server.ChooseNode
	if choose == nil {
		return
	}
	server.ChooseNode = func(ctx context.Context, nodeCount int) (int, error) {
		node, err := choose(ctx, nodeCount)
		if err == nil {
			server.Node = node
		}
		return node, err
	}
}

// reportRunStillUp says how to stop a run that is still up, and how to reconnect to it, and
// reports whether the run is up. As with `ssh connect`, the run outlives the session. Only worth
// saying while it is up.
// ide is the session's IDE, or empty for a terminal.
func reportRunStillUp(ctx context.Context, w *databricks.WorkspaceClient, runID int64, ide string, timeLimitSet bool, node int) {
	if runStillUp(ctx, w, runID) {
		printRunStillUp(ctx, w, runID, ide, timeLimitSet, node)
	}
}

// printRunStillUp prints how to stop a run known to be up, and how to reconnect to it. The
// reconnect command names node when it isn't 0, so it reaches the node the session was on.
func printRunStillUp(ctx context.Context, w *databricks.WorkspaceClient, runID int64, ide string, timeLimitSet bool, node int) {
	id := strconv.FormatInt(runID, 10)
	cmdio.LogString(ctx, runStaysUpHint(timeLimitSet)+" To stop it now: "+airCancelCommand(w.Config.Profile, id))
	args := []string{"--run", id}
	if node > 0 {
		args = append(args, "--node", strconv.Itoa(node))
	}
	reconnect := "To reconnect: " + airSSHCommand(w.Config.Profile, args...)
	if ide != "" {
		// The IDE reconnects through its own ProxyCommand; --run with no --ide opens a terminal.
		reconnect = "To reconnect, open the IDE again. For a terminal: " + airSSHCommand(w.Config.Profile, args...)
	}
	cmdio.LogString(ctx, reconnect)
}

// checkReconnectFlags rejects the flags that shape a new run, which --run starts none of, and an
// ID that is no run. The startup timeout is checked as makeInteractive checks it for a new session.
func checkReconnectFlags(cmd *cobra.Command, runID int64, startupTimeout time.Duration) error {
	if runID <= 0 {
		return fmt.Errorf("--run must be a positive run ID, got %d", runID)
	}
	if startupTimeout <= 0 {
		return fmt.Errorf("--startup-timeout must be positive, got %s", startupTimeout)
	}
	for _, rejected := range []struct{ flag, reason string }{
		{"time-limit", "the session's time limit was set when it started"},
		{"override", "--override changes the config of a new run, and --run starts none"},
		{"releases-dir", "--run uploads no binaries: the session's server already runs them"},
	} {
		if cmd.Flags().Changed(rejected.flag) {
			return fmt.Errorf("--%s cannot be used with --run: %s", rejected.flag, rejected.reason)
		}
	}
	return nil
}

// reconnectRun attaches to the session of run runID, which is still up, and starts no run. The
// session's stored key pair is the one the server authorized, which this machine reads.
func reconnectRun(ctx context.Context, w *databricks.WorkspaceClient, tunnel SSHTunnel, runID int64, server SSHServer) error {
	session, version, timeLimitSet, err := reconnectTarget(ctx, w, runID)
	if err != nil {
		// An interrupted read named no session, so it cleans nothing up; the next refused --run,
		// or a later launch's cleanup, does.
		if ctx.Err() != nil {
			cmdio.LogString(ctx, interruptedBeforeConnect)
			return root.ErrAlreadyPrinted
		}
		// An ended run names its session: this machine's copy of the session's files serves
		// nothing now, and the cleanup also deletes the session's scope.
		if session != "" {
			tunnel.DeleteLocal(ctx, session)
			tunnel.CleanupEnded(ctx, w, server.Timeout)
		}
		return err
	}
	server.Session = session
	server.Version = version
	server.Reconnect = true
	server.TimeLimitSet = timeLimitSet
	// reconnectTarget admits only a running run.
	server.Check = runAliveCheck(w, runID, true)
	cmdio.LogString(ctx, fmt.Sprintf("Reconnecting to run %d...", runID))
	if err := tunnel.Check(ctx, w, server); err != nil {
		if ctx.Err() != nil {
			cmdio.LogString(ctx, interruptedBeforeConnect)
			return root.ErrAlreadyPrinted
		}
		return err
	}
	// Unlike a first session, a reconnect never cancels its run, whether it connected or not:
	// another session, an IDE window or a terminal elsewhere, may still be using it.
	recordPickedNode(&server)
	err = tunnel.Connect(ctx, w, server)
	// As in runSSHSession, an interrupt before anything connected is reported as such.
	if err != nil && tunnel.NotConnected(err) && interrupted(ctx, err) {
		cmdio.LogString(ctx, interruptedBeforeConnect)
		return root.ErrAlreadyPrinted
	}
	if sshcmd.IsCannotReconnect(err) {
		err = fmt.Errorf("%w\nStop the session: %s\nThen start a new one, which gets a new key pair: %s", err,
			airCancelCommand(w.Config.Profile, strconv.FormatInt(runID, 10)), airSSHCommand(w.Config.Profile, "-f", "FILE"))
	}
	up, over := runUpOrOver(ctx, w, runID)
	// The hints are for a run a session reached and that is still up; a reconnect that never
	// connected (no key pair in the session's scope, a refused check) ends with its error alone.
	if up && (err == nil || !tunnel.NotConnected(err)) {
		printRunStillUp(ctx, w, runID, server.IDE, server.TimeLimitSet, server.Node)
	}
	// Once the run is over, this machine's copy of the session's key pair, known_hosts file and SSH
	// config host serves nothing. A later cleanup here could miss them: whichever machine launches
	// next deletes the session's scope, and the cleanup only removes files of a scope it finds.
	if over {
		tunnel.DeleteLocal(ctx, session)
	}
	return err
}

// runStaysUpHint says how long a run outlives its session: until its time limit, or, with no
// --time-limit, until its server has had no client for ssh connect's idle delay.
func runStaysUpHint(timeLimitSet bool) string {
	if timeLimitSet {
		return "The run stays up until its time limit."
	}
	return fmt.Sprintf("The run ends once no client has been connected for %d minutes, or at its time limit.", int(sshcmd.DefaultShutdownDelay.Minutes()))
}

// reservationHint says, before a session opens, how long its run stays allocated and how to stop
// it sooner.
func reservationHint(profile string, runID int64, timeLimitSet bool) string {
	stays := fmt.Sprintf("This workload stays allocated until no client has been connected for %d minutes, or until its time limit, even after you disconnect.", int(sshcmd.DefaultShutdownDelay.Minutes()))
	if timeLimitSet {
		stays = "This workload stays allocated until its time limit, even after you disconnect."
	}
	return stays + " To stop it sooner: " + airCancelCommand(profile, strconv.FormatInt(runID, 10))
}

// recordSessionRun stores runID in the session's scope for a later cleanup. It runs on its own
// bounded context, so a Ctrl-C right after submit doesn't lose it.
func recordSessionRun(ctx context.Context, w *databricks.WorkspaceClient, tunnel SSHTunnel, scope string, runID int64) error {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runCleanupTimeout)
	defer cancel()
	return tunnel.RecordRun(recordCtx, w, scope, runID)
}

// sessionOfOverRun returns the session name of an air ssh run that is over, or "" when it can't be
// read or is no session this CLI starts.
func sessionOfOverRun(ctx context.Context, w *databricks.WorkspaceClient, run *jobs.Run) string {
	session, _, _, err := sshSessionOfRun(ctx, w, run)
	if err != nil {
		log.Debugf(ctx, "Not cleaning up after run %d: %v", run.RunId, err)
		return ""
	}
	return session
}

// reconnectTarget checks that run runID can be reconnected to and returns its session, the CLI
// version its server runs and whether it was started with --time-limit. Each refusal says what is wrong.
func reconnectTarget(ctx context.Context, w *databricks.WorkspaceClient, runID int64) (string, string, bool, error) {
	run, err := fetchJobRun(ctx, w, runID)
	if errors.Is(err, apierr.ErrNotFound) {
		return "", "", false, fmt.Errorf("run %d does not exist", runID)
	}
	if err != nil {
		return "", "", false, err
	}
	if !isAirRun(run) {
		return "", "", false, fmt.Errorf("run %d is not an AI Runtime run", runID)
	}
	me, err := w.CurrentUser.Me(ctx, iam.MeRequest{})
	if err != nil {
		return "", "", false, fmt.Errorf("failed to get current user: %w", err)
	}
	if !strings.EqualFold(run.CreatorUserName, me.UserName) {
		return "", "", false, fmt.Errorf("run %d was started by %s, not by you", runID, run.CreatorUserName)
	}
	// An ended run is refused, but its session is still named, so the caller can remove what is
	// left of it.
	if err := runEndedError(run); err != nil {
		return sessionOfOverRun(ctx, w, run), "", false, fmt.Errorf("cannot reconnect: %w", err)
	}
	// A terminating run is on its way out: its server stops with it, so it is refused as ended.
	if runTerminating(run) {
		// Its session isn't named: a terminating run's server still serves clients until it ends,
		// such as an IDE window on this machine, whose files must stay until then. A --run after it
		// ended, or a later launch's cleanup while the scope still exists, removes them.
		return "", "", false, fmt.Errorf("cannot reconnect: run %d is terminating", runID)
	}
	// A run that is still starting has a first session waiting on it, which cancels the run if it
	// doesn't connect. Joining it from here could see that session take the run away. This narrows
	// that window but doesn't close it: a RUNNING run's server can still be starting.
	if run.State == nil {
		return "", "", false, fmt.Errorf("cannot reconnect: the state of run %d is unknown", runID)
	}
	if run.State.LifeCycleState != jobs.RunLifeCycleStateRunning {
		return "", "", false, fmt.Errorf("cannot reconnect: run %d is %s, not running yet; connect from the session that started it, or stop the run: %s",
			runID, run.State.LifeCycleState, airCancelCommand(w.Config.Profile, strconv.FormatInt(runID, 10)))
	}
	return sshSessionOfRun(ctx, w, run)
}

// sshSessionOfRun returns the session name and CLI version the run's launcher starts its server
// with, and whether the run was started with --time-limit. They are the run's staged env vars, next to its command.sh. A run without them is not an
// air ssh session.
func sshSessionOfRun(ctx context.Context, w *databricks.WorkspaceClient, run *jobs.Run) (string, string, bool, error) {
	notSSH := fmt.Errorf("run %d is not an air ssh session", run.RunId)
	task := aiRuntimeTaskOf(run)
	if task == nil || len(task.Deployments) == 0 || task.Deployments[0].CommandPath == "" {
		return "", "", false, notSSH
	}
	fc, err := filer.NewWorkspaceFilesClient(w, path.Dir(task.Deployments[0].CommandPath))
	if err != nil {
		return "", "", false, err
	}
	reader, err := fc.Read(ctx, envVarsName)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", false, notSSH
	}
	if err != nil {
		return "", "", false, fmt.Errorf("failed to read the env vars of run %d: %w", run.RunId, err)
	}
	defer reader.Close()
	var entries []envVarEntry
	if err := json.NewDecoder(reader).Decode(&entries); err != nil {
		return "", "", false, fmt.Errorf("failed to read the env vars of run %d: %w", run.RunId, err)
	}
	env := map[string]string{}
	for _, e := range entries {
		env[e.Name] = e.Value
	}
	session, version := env[sshSessionIDEnvVar], env[sshCLIVersionEnvVar]
	if session == "" || version == "" {
		return "", "", false, notSSH
	}
	if err := checkSSHRunEnv(run.RunId, session, version); err != nil {
		return "", "", false, err
	}
	// The first session sends the idle delay only without --time-limit.
	_, idles := env[sshShutdownDelayEnvVar]
	return session, version, !idles, nil
}

// checkSSHRunEnv refuses a session name that this CLI does not start, and a CLI version that is
// not a semver string. Both become path elements of the local key folder and the workspace folder,
// so anything else could reach outside them.
func checkSSHRunEnv(runID int64, session, version string) error {
	if !validSSHSessionName(session) {
		return fmt.Errorf("run %d names an invalid session %q in its env vars: it must be %s followed by %d lowercase hex digits", runID, session, sshSessionPrefix, 2*sshSessionRandomBytes)
	}
	if !semver.IsValid("v" + version) {
		return fmt.Errorf("run %d names an invalid CLI version %q in its env vars", runID, version)
	}
	return nil
}

// prepareSSHServer readies what the server needs before its run starts: the checks first, so a
// session that can't work fails before anything is created; then the binaries, the step most
// likely to fail, before the scope exists; then the scope with the client key.
func prepareSSHServer(ctx context.Context, w *databricks.WorkspaceClient, tunnel SSHTunnel, server SSHServer) (string, error) {
	if err := tunnel.Check(ctx, w, server); err != nil {
		return "", err
	}
	if err := tunnel.Upload(ctx, w, server); err != nil {
		return "", err
	}
	return tunnel.CreateKeys(ctx, w, server)
}

// refuseSSHRunFields refuses the run fields an air ssh session can't use.
func refuseSSHRunFields(cfg *runConfig) error {
	// Jobs returns the existing run for a repeated token, and that run waits under its own,
	// older session name, so this client would never find its server.
	if cfg.IdempotencyToken != nil {
		return errors.New("idempotency_token cannot be used with air ssh: each launch starts a new session")
	}
	// A retry would start the same session's server again after the client gave up on it, and a
	// run timeout would cut the session short of its time limit.
	if cfg.MaxRetries != nil && *cfg.MaxRetries != 0 {
		return errors.New("max_retries must be 0 with air ssh: an interactive session is never retried")
	}
	if cfg.TimeoutMinutes != nil {
		return errors.New("timeout_minutes cannot be used with air ssh: use --time-limit")
	}
	return nil
}

// makeInteractive turns cfg into an `air ssh` run: the interactive block, the env vars that tell
// the in-job launcher which session and CLI version to start the server with, and the no-op setup
// command that the run's env vars and secrets are staged beside.
func makeInteractive(cfg *runConfig, session, version string, timeLimit, startupTimeout time.Duration) error {
	if timeLimit < 0 {
		return fmt.Errorf("--time-limit cannot be negative, got %s", timeLimit)
	}
	if startupTimeout <= 0 {
		return fmt.Errorf("--startup-timeout must be positive, got %s", startupTimeout)
	}
	for _, name := range []string{sshSessionIDEnvVar, sshCLIVersionEnvVar, sshShutdownDelayEnvVar, sshMultiNodeEnvVar} {
		if _, ok := cfg.EnvVariables[name]; ok {
			return fmt.Errorf("env_variables cannot set %s: air ssh sets it", name)
		}
		if _, ok := cfg.Secrets[name]; ok {
			return fmt.Errorf("secrets cannot set %s: air ssh sets it", name)
		}
	}
	cfg.MaxRetries = new(0)
	// The user's command is refused at load, so this is the only command the run has.
	cfg.Command = new(sshSetupCommand)
	if cfg.EnvVariables == nil {
		cfg.EnvVariables = map[string]string{}
	}
	cfg.EnvVariables[sshSessionIDEnvVar] = session
	cfg.EnvVariables[sshCLIVersionEnvVar] = version
	cfg.EnvVariables[sshMultiNodeEnvVar] = "1"
	if timeLimit == 0 {
		cfg.EnvVariables[sshShutdownDelayEnvVar] = strconv.Itoa(int(sshcmd.DefaultShutdownDelay.Seconds()))
	}
	// Rounded up, so a limit under a minute still asks for a session.
	cfg.interactive = &interactiveSettings{timeLimitMinutes: int64(math.Ceil(timeLimit.Minutes()))}
	return nil
}

// sshSessionPrefix and sshSessionRandomBytes shape a session name, which newSSHSessionName
// generates and validSSHSessionName checks against. The prefix also marks what CleanupEnded may
// delete.
const (
	sshSessionPrefix      = "air-ssh-"
	sshSessionRandomBytes = 8
)

// newSSHSessionName returns a fresh connection name. It must never repeat: the client accepts
// the first server it finds under the name, so a reused name could reach an earlier session.
func newSSHSessionName() (string, error) {
	b := make([]byte, sshSessionRandomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return sshSessionPrefix + hex.EncodeToString(b), nil
}

// validSSHSessionName reports whether name has the shape newSSHSessionName returns. Lowercase is
// required: re-encoding the decoded digits must give the same text.
func validSSHSessionName(name string) bool {
	digits, ok := strings.CutPrefix(name, sshSessionPrefix)
	if !ok {
		return false
	}
	b, err := hex.DecodeString(digits)
	return err == nil && len(b) == sshSessionRandomBytes && hex.EncodeToString(b) == digits
}

// attemptStarted reports whether run and its latest attempt, by attempt number as `air run --watch`
// picks it, have started, so the wait is for the SSH server. Any other state that hasn't ended,
// a queued or blocked run included, is still a wait for the run.
func attemptStarted(run *jobs.Run) bool {
	s := projectRunStatus(run)
	return startedState(s.lifeCycleState) && startedState(s.latestTaskLifeCycleState)
}

// startedState reports whether a Jobs lifecycle state is one a started run or task is in.
func startedState(state string) bool {
	return state == string(jobs.RunLifeCycleStateRunning) || state == string(jobs.RunLifeCycleStateTerminating)
}

// statusMessageReadTimeout bounds runAliveCheck's read of AIR's status message to about one poll
// of the server wait, which waits for the check.
const statusMessageReadTimeout = 2 * time.Second

// runAliveCheck returns an error once the run has ended, so the client stops waiting for a server
// that will never start. It returns AIR's status message while AIR has one; otherwise a neutral
// status until the run has started, and "" after. running says the caller already knows the
// run is running, as a reconnect does.
func runAliveCheck(w *databricks.WorkspaceClient, runID int64, running bool) func(context.Context) (string, error) {
	// status is the last status returned, kept while a read fails, since a failed read says
	// nothing about whether the run started. A run not known to be running starts neutral, so a
	// failed first read doesn't blame SSH.
	status := waitingForWorkloadStatus
	if running {
		status = ""
	}
	// message is AIR's last status message, read from task run taskRunID; started is whether the
	// run had started at that read.
	var message string
	var taskRunID int64
	started := running
	polls := 0
	// A reconnect's run is running and its server normally up, so its first poll reads no status;
	// the next one does, in case AIR still waits for capacity under a run Jobs reads as RUNNING.
	skipFirstRead := running
	// retryRead makes the next poll that reads the run read the status once more after a failed
	// read at a change, so a run that started while AIR still waits for capacity doesn't show the
	// SSH wait for a whole refresh.
	retryRead := false
	return func(ctx context.Context) (string, error) {
		run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
		// Rejected credentials, a lost permission or a missing run won't fix themselves.
		if errors.Is(err, apierr.ErrUnauthenticated) || errors.Is(err, apierr.ErrPermissionDenied) || errors.Is(err, apierr.ErrNotFound) {
			return "", fmt.Errorf("cannot read run %d: %w", runID, err)
		}
		if err != nil {
			// Any other failed status read says nothing about the run, so it doesn't end the wait.
			log.Debugf(ctx, "Failed to read the state of run %d: %v", runID, err)
			return status, nil //nolint:nilerr // see above
		}
		if err := runEndedError(run); err != nil {
			return "", err
		}
		// A run that started or went back to waiting, or a preempted attempt requeued as a new
		// task run (an `air ssh` run never retries), has a new status: read it at once.
		latest, nowStarted := latestTaskRunID(run.Tasks), attemptStarted(run)
		if skipFirstRead {
			skipFirstRead, taskRunID = false, latest
			if nowStarted == started {
				return status, nil
			}
		}
		if latest != taskRunID || nowStarted != started {
			// The old message belongs to the old state, even if the read below fails.
			// A new change gets its own retry, so a retry pending from the last one is dropped.
			taskRunID, started, message, polls, retryRead = latest, nowStarted, "", 0, false
		}
		if retryRead || shouldReadStatusMessage(polls, started, message) {
			// Display text only, so a slow read delays the wait by one poll at most. A failed
			// one keeps the last message and is retried at the next refresh; a failed read at
			// a change is retried once on the next poll.
			readCtx, cancel := context.WithTimeout(ctx, statusMessageReadTimeout)
			msg, err := runStatusMessage(readCtx, w, run)
			cancel()
			if err == nil {
				message = msg
			}
			retryRead = err != nil && polls == 0 && !retryRead
		}
		polls++
		status = currentStatus(message, started)
		return status, nil
	}
}

// shouldReadStatusMessage reports whether the poll counted polls since the run's last change reads
// AIR's status message. The first poll after a change does. After that it is every few polls,
// since the wait can be long: with this wait's 2 s poll that is about every 10 s, against about
// 5 s in `air run --watch`. A message under a started run is AIR still waiting for capacity, which
// it clears the moment the GPU arrives, so it is re-read more often, at about `air run --watch`'s
// rate: each read also costs the backend a workload lookup.
func shouldReadStatusMessage(polls int, started bool, message string) bool {
	if started && message != "" {
		return polls%startedStatusMessageRefreshEveryNPolls == 0
	}
	return polls%statusMessageRefreshEveryNPolls == 0
}

// startedStatusMessageRefreshEveryNPolls is shouldReadStatusMessage's rate for a message under a
// started run.
const startedStatusMessageRefreshEveryNPolls = 2

// currentStatus is the status to show for AIR's message and whether the run has started. AIR's
// own status wins in any state: the Jobs run can read RUNNING while AIR still waits for GPU
// capacity, and AIR clears the message once the workload runs.
func currentStatus(message string, started bool) string {
	switch {
	case message != "":
		return message
	case started:
		return ""
	default:
		return waitingForWorkloadStatus
	}
}

// runStillUp reports whether the run is known to be still running. It reads the run on its own
// bounded context, since a session ended by Ctrl-C leaves ctx canceled, and a failed read
// counts as not known. A terminating run is not still up.
func runStillUp(ctx context.Context, w *databricks.WorkspaceClient, runID int64) bool {
	up, _ := runUpOrOver(ctx, w, runID)
	return up
}

// runUpOrOver reads the run once and reports whether it is known to be up, and whether it is known
// to be over: gone or ended. A terminating run is neither: its server still serves clients until
// it ends. A failed read is neither. It reads on its own bounded context, since a session ended by
// Ctrl-C leaves ctx canceled.
func runUpOrOver(ctx context.Context, w *databricks.WorkspaceClient, runID int64) (up, over bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runCleanupTimeout)
	defer cancel()
	run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
	if errors.Is(err, apierr.ErrNotFound) {
		return false, true
	}
	if err != nil {
		return false, false
	}
	over = runEndedError(run) != nil
	return !over && !runTerminating(run), over
}

// runTerminating reports whether the run is shutting down. It is not yet terminal, so
// runEndedError does not report it.
func runTerminating(run *jobs.Run) bool {
	return run.State != nil && run.State.LifeCycleState == jobs.RunLifeCycleStateTerminating
}

// runKnownEnded is runEnded on its own bounded context, like runStillUp, for use after a Ctrl-C.
func runKnownEnded(ctx context.Context, w *databricks.WorkspaceClient, runID int64) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runCleanupTimeout)
	defer cancel()
	return runEnded(ctx, w, runID)
}

// runEnded reports whether the run is known to have ended: it is gone, or in a terminal state. A
// failed read counts as not known.
func runEnded(ctx context.Context, w *databricks.WorkspaceClient, runID int64) bool {
	run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
	if errors.Is(err, apierr.ErrNotFound) {
		return true
	}
	return err == nil && runEndedError(run) != nil
}

// cancelSessionRun cancels a run that nothing will use and reports whether the cancel was
// accepted. which says why, for example "which no session connected to". It is best effort, and
// since it often follows a Ctrl-C, it detaches from ctx's cancellation and bounds itself.
func cancelSessionRun(ctx context.Context, w *databricks.WorkspaceClient, runID int64, which string, timeLimitSet bool) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runCleanupTimeout)
	defer cancel()
	if err := cancelRun(ctx, w, strconv.FormatInt(runID, 10), true); err != nil {
		cmdio.LogString(ctx, fmt.Sprintf("Failed to cancel run %d, %s: %v\n%s To stop it: %s", runID, which, err, runStaysUpHint(timeLimitSet), airCancelCommand(w.Config.Profile, strconv.FormatInt(runID, 10))))
		return false
	}
	cmdio.LogString(ctx, fmt.Sprintf("Requested cancellation of run %d, %s.", runID, which))
	return true
}

func runEndedError(run *jobs.Run) error {
	if run.State == nil || !isTerminalState(run.State) {
		return nil
	}
	// The backend's termination message comes first: a server that can't start (for example an
	// image without sshd) says there what to fix, and it is printed as is.
	message := strings.TrimSpace(run.State.StateMessage)
	if reason := terminationReason(run); reason != nil {
		message = *reason
	}
	// A run canceled or failed before its server came up often has no message.
	if message == "" {
		return fmt.Errorf("run %d ended (%s)", run.RunId, displayRunStatus(run))
	}
	return fmt.Errorf("run %d ended (%s): %s", run.RunId, displayRunStatus(run), message)
}

// experimentalWarning is printed on every air ssh run, before anything starts.
const experimentalWarning = "Warning: air ssh is experimental and may change or be removed without notice."

// sshNotEnabledMessage replaces the server's answer when interactive sessions are off for the
// workspace: that answer tells an air run user to remove `interactive`, which air ssh sets itself.
const sshNotEnabledMessage = "air ssh is not enabled for this workspace. It is an experimental feature; ask your Databricks account team about access"

// sshSubmitError explains a submit error for an air ssh user. Which workspaces have interactive
// sessions is the server's decision; only its answer is matched here. Any other field errors in
// the same answer are kept.
func sshSubmitError(err error) error {
	validation, ok := errors.AsType[*configValidationError](err)
	if !ok {
		return err
	}
	disabled := false
	var others []configFieldError
	for _, fieldError := range validation.fieldErrors {
		if fieldError.Path == "interactive" && fieldError.Code == "UNSUPPORTED" {
			disabled = true
		} else {
			others = append(others, fieldError)
		}
	}
	if !disabled {
		return err
	}
	if len(others) == 0 {
		return errors.New(sshNotEnabledMessage)
	}
	return errors.New(sshNotEnabledMessage + "\n\n" + formatConfigErrors(others))
}

package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
)

// dryRunValidationTimeout bounds only the config:validate request.
const dryRunValidationTimeout = 15 * time.Second

// Bounds the workspace lookup performed by config help.
const computeOptionsHelpTimeout = 3 * time.Second

// runResult is the JSON payload for `air run`.
type runResult struct {
	Status string `json:"status"`
	DryRun bool   `json:"dry_run,omitempty"`
	// SnapshotFileCount is set on a dry run whose config has a code_source snapshot.
	SnapshotFileCount *int `json:"snapshot_file_count,omitempty"`
	// Note is set on a dry run: what was validated and what was not.
	Note         string `json:"note,omitempty"`
	RunID        string `json:"run_id,omitempty"`
	DashboardURL string `json:"dashboard_url,omitempty"`
}

const experimentalContainersWarning = `+--------------------------------------------------------------------+
| WARNING: EXPERIMENTAL FEATURE                                      |
|                                                                    |
| This feature is experimental and may change without notice,        |
| including changes that could break existing workflows.             |
| Use it only if you accept these risks.                             |
+--------------------------------------------------------------------+`

func warnExperimentalContainers(ctx context.Context, cfg *runConfig) {
	if len(cfg.Containers) > 0 {
		cmdio.LogString(ctx, experimentalContainersWarning)
	}
}

// validateDryRunInWorkspace keeps caller errors distinct from service failures.
func validateDryRunInWorkspace(ctx context.Context, cmd *cobra.Command, args []string, cfg *runConfig, idempotencyToken string, timeout time.Duration) (context.Context, error) {
	if !cmdctx.HasWorkspaceClient(ctx) {
		if err := root.MustWorkspaceClient(cmd, args); err != nil {
			return ctx, &workspaceClientError{err}
		}
		ctx = cmd.Context()
	}

	w := cmdctx.WorkspaceClient(ctx)
	_, funcDir, commandPath, err := prospectiveLaunchPaths(ctx, w, cfg)
	if err != nil {
		unavailable, retryable := classifyValidationFailure(err)
		if !unavailable {
			// The current-user lookup rejects only bad credentials, even with a 403.
			if errors.Is(err, apierr.ErrUnauthenticated) || errors.Is(err, apierr.ErrPermissionDenied) {
				return ctx, &validationAuthenticationError{err}
			}
			return ctx, err
		}
		return ctx, asValidationUnavailable(err, retryable)
	}

	return ctx, validateDryRunConfig(ctx, w, cfg, commandPath, submittedContainers(cfg, funcDir), idempotencyToken, timeout)
}

// workspaceClientError marks a --dry-run failure to build the workspace client,
// so RunE classifies it with renderWorkspaceClientError rather than as a
// validation error.
type workspaceClientError struct {
	err error
}

func (e *workspaceClientError) Error() string { return e.err.Error() }
func (e *workspaceClientError) Unwrap() error { return e.err }

// renderWorkspaceClientError renders a failure to build the workspace client.
// Bundle diagnostics that were already printed pass through, as in air get. A
// missing profile, rejected credentials, or a failure that may pass on retry
// (network, timeout, 429, 5xx) go through authError, and an expired login is
// UNAUTHENTICATED. Any other setup failure (an unknown or account-only profile,
// for example) is a config mistake that a retry can't fix, so it is
// INVALID_ARGS rather than authError's retryable fallback. Text mode keeps the
// original error.
func renderWorkspaceClientError(ctx context.Context, cmd *cobra.Command, err error) error {
	_, transient := classifyValidationFailure(err)
	_, expiredLogin := errors.AsType[*u2m.InvalidRefreshTokenError](err)
	switch {
	case errors.Is(err, root.ErrAlreadyPrinted), root.OutputType(cmd) != flags.OutputJSON:
		return err
	case expiredLogin:
		return renderError(ctx, cmd, "UNAUTHENTICATED", "PERMANENT", false, err)
	case errors.Is(err, config.ErrCannotConfigureDefault), errors.Is(err, apierr.ErrUnauthenticated), errors.Is(err, apierr.ErrPermissionDenied), transient:
		return authError(ctx, cmd, err)
	}
	return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
}

// renderDryRunCallerError renders a --dry-run failure that is the caller's to
// fix, keeping credential and permission failures apart from config errors so
// agents don't edit a valid config. A 401 or 403 from the current-user lookup
// and a 401 from config:validate go through authError, as in air get. A 403
// from config:validate is PERMISSION_DENIED: the same credentials just passed the
// current-user lookup. Text mode keeps the original error.
func renderDryRunCallerError(ctx context.Context, cmd *cobra.Command, err error) error {
	_, credentialsRejected := errors.AsType[*validationAuthenticationError](err)
	switch {
	case root.OutputType(cmd) != flags.OutputJSON:
		return err
	case credentialsRejected || errors.Is(err, apierr.ErrUnauthenticated):
		return authError(ctx, cmd, err)
	case errors.Is(err, apierr.ErrPermissionDenied):
		return renderError(ctx, cmd, "PERMISSION_DENIED", "PERMANENT", false, err)
	}
	return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
}

// dryRunSuccessNote states what a --dry-run validated and what it did not do.
// Text output wraps it in "Dry run: ... Not submitting."; JSON prints it as data.note.
func dryRunSuccessNote(experimentName, file string, withOverrides bool) string {
	source := filepath.ToSlash(file)
	if withOverrides {
		source += " with overrides"
	}
	return fmt.Sprintf("configuration for %q (%s) passed static and workspace validation; dependencies were not installed and code was not run.", experimentName, source)
}

// runLong is the run help text without the skill pointer. It is used alone when
// DATABRICKS_CLI_DISABLE_AGENT_FEATURES is set; otherwise runSkillLong is appended.
const runLong = `Submit a workload to Databricks serverless GPU compute.

The workload is described by a YAML file (see --file). To look up a YAML
field, pass its path to -h as a separate argument:

  databricks air run -h config                            all fields
  databricks air run -h config.compute                    one section
  databricks air run -h config.compute.accelerator_type   one field

With --wrap-up-2026, nothing is submitted: the command generates your 2026 AI
Runtime recap as shareable PNG cards and saves them to a new folder in your
workspace home.
`

const runSkillLong = `
To have a coding agent write the YAML and follow the run, install the
databricks-ai-runtime skill:

  ` + skillInstallCommand

// newRunCommand builds the run command. agentSkill adds the agent skill install
// pointer to its help and to the config help.
func newRunCommand(agentSkill bool) *cobra.Command {
	return newRunCommandWithValidationTimeout(dryRunValidationTimeout, agentSkill)
}

func newRunCommandWithValidationTimeout(validationTimeout time.Duration, agentSkill bool) *cobra.Command {
	var (
		file           string
		watch          bool
		overrides      []string
		dryRun         bool
		idempotencyKey string
		wrapUp         bool
		wrapStatsFile  string
	)

	long := runLong
	if agentSkill {
		long += runSkillLong
	}

	cmd := &cobra.Command{
		Use:   "run",
		Args:  root.NoArgs,
		Short: "Submit a workload from a YAML config",
		Long:  long,
		Example: `  # Submit and stream logs until the run finishes
  databricks air run -f workload.yaml --watch

  # Validate the config against the workspace without submitting
  databricks air run -f workload.yaml --dry-run

  # Try a different GPU without editing the file
  databricks air run -f workload.yaml --override compute.accelerator_type=GPU_1xH100

  # See your 2026 on AI Runtime as shareable cards
  databricks air run --wrap-up-2026`,
	}

	// cobra passes -h's positional args to the help func before Args/required-flag
	// validation, so a config path documents a field without needing -f.
	cmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		fields := c.Flags().Args()
		if len(fields) == 0 {
			// Parent() is nil for a detached command (unit tests).
			if parent := c.Parent(); parent != nil {
				parent.HelpFunc()(c, args)
				return
			}
			_ = c.Usage()
			return
		}
		field, err := resolveConfigField(fields[0])
		if err != nil {
			c.PrintErrln("Error:", err)
			return
		}

		var computeOptions []computeOption
		if fieldUsesComputeOptions(field.path) {
			computeOptions = loadComputeOptionsForHelp(c, args)
		}
		renderConfigField(c.OutOrStdout(), field, computeOptions, agentSkill)
		root.WriteSkillsHint(c)
	})

	// List flags in declaration order (most used first) rather than alphabetically.
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVarP(&file, "file", "f", "", "Path to the workload YAML config")
	cmd.Flags().BoolVar(&watch, "watch", false, "Stream logs until the run completes")
	cmd.Flags().StringArrayVar(&overrides, "override", nil, "Override a YAML field, e.g. compute.num_accelerators=8 (repeatable)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Validate the config against the workspace without submitting a run")
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "Return the existing run if this key was already used (max 64 characters)")
	addWrapUpFlags(cmd, &wrapUp, &wrapStatsFile)

	// --dry-run authenticates after local parsing and validation so syntax, unknown
	// fields, and invalid overrides remain actionable without valid credentials.
	// Submission and --wrap-up-2026 authenticate here.
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if wrapUp {
			if err := validateWrapUpFlags(cmd); err != nil {
				return err
			}
			if err := root.MustWorkspaceClient(cmd, args); err != nil {
				return renderWorkspaceClientError(cmd.Context(), cmd, err)
			}
			return nil
		}
		if err := rejectWrapOnlyFlags(cmd); err != nil {
			return err
		}
		if !dryRun {
			if err := root.MustWorkspaceClient(cmd, args); err != nil {
				return renderWorkspaceClientError(cmd.Context(), cmd, err)
			}
		}
		return requireFileFlag(cmd)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()

		if wrapUp {
			w := cmdctx.WorkspaceClient(ctx)
			return runWrapUp(ctx, cmd, w, wrapStatsClientFor(w, wrapStatsFile), time.Now())
		}

		cfg, err := loadRunConfigWithOverrides(ctx, file, overrides)
		if err != nil {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
		}

		if msg := missingTorchWarning(ctx, cfg, file); msg != "" {
			cmdio.LogString(ctx, msg)
		}
		if msg := trainerMLflowRunWarning(ctx, cfg, file); msg != "" {
			cmdio.LogString(ctx, msg)
		}

		if dryRun {
			// Local and credential-free, so it runs before workspace validation.
			var snapshotFileCount *int
			if cfg.CodeSource != nil && cfg.CodeSource.Snapshot != nil {
				count, err := countSnapshotFiles(ctx, cfg.CodeSource.Snapshot, file)
				if err != nil {
					return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
				}
				snapshotFileCount = &count
			}
			idempotencyToken := effectiveIdempotencyToken(idempotencyKey, cfg)
			ctx, validationErr := validateDryRunInWorkspace(ctx, cmd, args, cfg, idempotencyToken, validationTimeout)
			if err := validateIdempotencyToken(idempotencyToken); err != nil {
				return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
			}
			if clientErr, ok := errors.AsType[*workspaceClientError](validationErr); ok {
				return renderWorkspaceClientError(ctx, cmd, clientErr.err)
			}
			if validationErr != nil {
				unavailable, ok := validationUnavailable(validationErr)
				if !ok {
					return renderDryRunCallerError(ctx, cmd, validationErr)
				}
				kind := "PERMANENT"
				if unavailable.retryable {
					kind = "TRANSIENT"
				}
				return renderError(ctx, cmd, "VALIDATION_UNAVAILABLE", kind, unavailable.retryable, validationErr)
			}
			note := dryRunSuccessNote(cfg.ExperimentName, file, len(overrides) > 0)
			if root.OutputType(cmd) == flags.OutputText {
				if snapshotFileCount != nil {
					cmdio.LogString(ctx, fmt.Sprintf("Dry run: code_source snapshot would include %d file(s).", *snapshotFileCount))
				}
				cmdio.LogString(ctx, "Dry run: "+note+" Not submitting.")
				return nil
			}
			return renderEnvelope(ctx, runResult{Status: "DRY_RUN_OK", DryRun: true, SnapshotFileCount: snapshotFileCount, Note: note})
		}

		warnExperimentalContainers(ctx, cfg)

		jsonOut := root.OutputType(cmd) == flags.OutputJSON

		// Announce the experiment before uploading; skipped in JSON mode to keep
		// stdout a clean envelope stream.
		if !jsonOut {
			cmdio.LogString(ctx, "Submitting experiment: "+cfg.ExperimentName)
		}

		w := cmdctx.WorkspaceClient(ctx)
		runID, dashboardURL, err := submitWorkload(ctx, w, cfg, file, idempotencyKey, !jsonOut)
		if err != nil {
			return err
		}

		runIDStr := strconv.FormatInt(runID, 10)

		if !watch {
			if !jsonOut {
				out := cmd.OutOrStdout()
				printSubmitResult(ctx, out, runIDStr, dashboardURL)
				printPostSubmitGuidance(out, w.Config.Profile, runIDStr)
				grantSubmittedPermissions(ctx, w, runID, cfg.Permissions, true)
				printWrapUpHint(ctx)
				return nil
			}
			// PENDING is the submit status, distinct from the --watch JSONL
			// SUBMITTED event type below.
			if err := renderEnvelope(ctx, runResult{Status: "PENDING", RunID: runIDStr, DashboardURL: dashboardURL}); err != nil {
				return err
			}
			grantSubmittedPermissions(ctx, w, runID, cfg.Permissions, false)
			return nil
		}

		// --watch: stream the submitted run's logs until it reaches a terminal
		// state, then exit with the run's outcome. This is the same pipeline as
		// `air logs <run>` (Bricklens with MLflow fallback).
		maxRetries := cfg.maxRetries()
		req := logRequest{
			runID:        runID,
			runURL:       dashboardURL,
			attempt:      -1,
			tailLines:    -1,
			jsonOutput:   jsonOut,
			maxRetries:   &maxRetries,
			retryTracker: newRetryTracker(logRunStatus{}),
		}

		watchCtx, stop := notifyInterrupt(ctx)
		defer stop()

		if !jsonOut {
			out := cmd.OutOrStdout()
			perNode, err := gpusPerNode(gpuType(cfg.Compute.AcceleratorType))
			if err != nil {
				return err
			}
			monitoringMessage := "Monitoring run and streaming logs..."
			if cfg.Compute.NumAccelerators > perNode {
				monitoringMessage = fmt.Sprintf("Monitoring run and streaming logs from node 0 of %d...", cfg.Compute.NumAccelerators/perNode)
			}
			// The MLflow links stream in via the logs below, so don't poll here.
			printSubmitResult(ctx, out, runIDStr, dashboardURL)
			grantSubmittedPermissions(ctx, w, runID, cfg.Permissions, true)
			printWrapUpHint(ctx)
			// Separate the submit summary from the streamed logs.
			fmt.Fprintln(out)
			fmt.Fprintln(out, monitoringMessage)
			printLogsDivider(ctx, out)
			return handleWatchResult(out, w.Config.Profile, runIDStr, runLogs(watchCtx, cmd, req))
		}

		// --json: emit SUBMITTED first (so a consumer sees the run id immediately),
		// STATUS events on each lifecycle transition, and a closing terminal-status
		// envelope after streaming.
		out := cmd.OutOrStdout()
		printSubmittedEvent(out, runIDStr, dashboardURL)
		grantSubmittedPermissions(ctx, w, runID, cfg.Permissions, false)
		req.onStatusChange = newStatusTransitionReporter(func(current, previous string) {
			printStatusEvent(out, current, previous)
		})
		err = runLogs(watchCtx, cmd, req)

		// Re-resolve the run for the closing envelope. STATUS events only fire on
		// the Bricklens path, so the terminal status must come from the run's
		// actual state — correct whether Bricklens or the MLflow fallback served
		// the logs.
		printTerminalEvent(out, runIDStr, watchTerminalStatus(ctx, w, runID), dashboardURL)
		return err
	}

	return cmd
}

func loadComputeOptionsForHelp(cmd *cobra.Command, args []string) []computeOption {
	ctx, cancel := context.WithTimeout(cmd.Context(), computeOptionsHelpTimeout)
	defer cancel()
	cmd.SetContext(root.SkipPrompt(ctx))

	if !cmdctx.HasWorkspaceClient(cmd.Context()) {
		if err := root.MustWorkspaceClient(cmd, args); err != nil {
			cmd.PrintErrf("Warning: couldn't resolve a workspace to list accelerator types: %v\n", err)
			return nil
		}
	}

	// On failure the help omits the list: the CLI has no workspace-accurate one to show.
	options, err := listWorkspaceComputeOptions(cmd.Context(), cmdctx.WorkspaceClient(cmd.Context()))
	if err != nil {
		cmd.PrintErrln("Warning: couldn't fetch the accelerator types available in this workspace.")
		return nil
	}
	if options == nil {
		return []computeOption{}
	}
	return options
}

// requireFileFlag stands in for MarkFlagRequired("file"), which can't express
// that --wrap-up-2026 runs without a config. Cobra checks required flags right
// after PreRunE, so calling this last in PreRunE keeps the order and message.
func requireFileFlag(cmd *cobra.Command) error {
	if !cmd.Flags().Changed("file") {
		return errors.New(`required flag(s) "file" not set`)
	}
	return nil
}

func airLogsCommand(profile, runID string) string {
	args := []string{"databricks", "air", "logs", shellquote.BashArg(runID), "--follow"}
	if profile != "" {
		args = append(args, "-p", shellquote.BashArg(profile))
	}
	return strings.Join(args, " ")
}

func airGetCommand(profile, runID string) string {
	args := []string{"databricks", "air", "get", shellquote.BashArg(runID)}
	if profile != "" {
		args = append(args, "-p", shellquote.BashArg(profile))
	}
	return strings.Join(args, " ")
}

func printPostSubmitGuidance(out io.Writer, profile, runID string) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Tip: use --watch when submitting a run to stream logs to your terminal.")
	fmt.Fprintln(out, "Stream logs after submission using:")
	fmt.Fprintln(out, "  "+airLogsCommand(profile, runID))
}

// notifyInterrupt returns a context cancelled on the first interrupt (Ctrl-C),
// which lets the log stream unwind and print resume guidance via
// handleWatchResult; the CLI root installs no signal handler of its own. The
// caller must defer the returned stop.
//
// signal.Notify disables the default SIGINT disposition process-wide for as long
// as the channel stays registered, so a second Ctrl-C would merely be buffered
// and dropped, leaving no way to abort a hung teardown. Calling signal.Stop
// before cancel restores SIG_DFL first, so the cancellation is only observable
// once a second signal is guaranteed to terminate the process.
func notifyInterrupt(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	go func() {
		// Selecting on ctx.Done() too lets the goroutine exit on the normal (no
		// signal) path rather than parking on sigCh for the life of the process.
		select {
		case <-sigCh:
			signal.Stop(sigCh)
			cancel()
		case <-ctx.Done():
			signal.Stop(sigCh)
		}
	}()
	return ctx, cancel
}

func handleWatchResult(out io.Writer, profile, runID string, err error) error {
	if !errors.Is(err, context.Canceled) {
		return err
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "Streaming logs interrupted.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "To check status:")
	fmt.Fprintln(out, airGetCommand(profile, runID))
	fmt.Fprintln(out)
	fmt.Fprintln(out, "To resume streaming logs:")
	fmt.Fprintln(out, airLogsCommand(profile, runID))
	return root.ErrAlreadyPrinted
}

// printSubmitResult writes the green success line and Job Run link. The link is
// styled (blue, underlined) and clickable, matching the `air get` view, and
// degrades to plain text on non-rich terminals.
func printSubmitResult(ctx context.Context, out io.Writer, runIDStr, dashboardURL string) {
	renderer, colorOn := cmdio.NewRenderer(ctx, out)
	p := newPalette(renderer)

	fmt.Fprintln(out, p.green.Render("Submitted workload with Job Run ID: "+runIDStr))
	fmt.Fprintln(out, "View job run at: "+link(colorOn, p.blue, dashboardURL, dashboardURL))
}

// logsDividerWidth is the total display width of the --watch logs divider.
const logsDividerWidth = 60

// printLogsDivider prints a centered "Logs" rule marking where the streamed
// --watch logs begin, separating them from the submit summary. The dim color is
// dropped on non-rich terminals; the rule characters are always printed.
func printLogsDivider(ctx context.Context, out io.Writer) {
	renderer, _ := cmdio.NewRenderer(ctx, out)
	p := newPalette(renderer)

	const label = " Logs "
	side := max((logsDividerWidth-utf8.RuneCountInString(label))/2, 0)
	rule := strings.Repeat("─", side) + label + strings.Repeat("─", side)
	fmt.Fprintln(out, p.n7.Render(rule))
}

// watchTerminalStatus resolves a watched run's final display state for the
// closing --watch envelope. The run is terminal once streaming returns; if the
// status can't be re-fetched, "UNKNOWN" is reported rather than guessing.
func watchTerminalStatus(ctx context.Context, w *databricks.WorkspaceClient, runID int64) string {
	status, err := resolveRunStatus(ctx, w, runID)
	if err != nil {
		return "UNKNOWN"
	}
	return status.displayState()
}

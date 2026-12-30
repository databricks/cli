package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
)

func newLogsCommand() *cobra.Command {
	var (
		node       int
		tail       int
		minutes    int
		retry      int
		downloadTo string
		review     bool
		follow     bool
	)

	cmd := &cobra.Command{
		Use:   "logs JOB_RUN_ID",
		Args:  root.ExactArgs(1),
		Short: "Print or follow a run's logs",
		Long: `Print a run's logs and exit, or follow an active run with --follow. Shows logs from node 0 by default.

JOB_RUN_ID is the job run ID returned by "databricks air run". By default this
prints the logs available now: the last 10000 lines, or --tail N lines. With
--follow it prints them and then streams new lines until the run completes.`,
		Example: `  databricks air logs 123456789
  databricks air logs 123456789 --tail 50
  databricks air logs 123456789 --follow
  databricks air logs 123456789 --node 1 --retry 0
  databricks air logs 123456789 --download-to ./run-123456789`,
	}

	cmd.Flags().IntVar(&node, "node", 0, "Fetch logs from this node")
	cmd.Flags().IntVar(&tail, "tail", 0, "Print the last N lines (default 10000); with --follow, before streaming new ones")
	cmd.Flags().IntVar(&minutes, "minutes", 0, "Fetch only logs from the last N minutes")
	cmd.Flags().IntVar(&retry, "retry", -1, "View logs from a specific attempt; numbers include preemptions, -1 means latest")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Stream new lines until the run completes")
	cmd.Flags().StringVar(&downloadTo, "download-to", "", "Download all node logs to `DIR`/logs/node_<N>.log instead of printing; not combinable with --tail, --minutes, or --follow")
	cmd.Flags().BoolVar(&review, "review", false, "Download logs from all nodes and filter for error signatures")
	cmd.Flags().MarkHidden("review")

	// In -o json mode an auth failure should be a JSON error envelope, not a bare
	// error; already-printed bundle diagnostics get one of their own.
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		err := root.MustWorkspaceClient(cmd, args)
		if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
			return renderBundleDiagnosticsError(cmd, err)
		}
		return authError(cmd.Context(), cmd, err)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()

		// --review is not yet implemented; reject rather than silently ignore.
		if review {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				errors.New("--review is not implemented yet"))
		}

		// A download always writes the full log, so a tail or time window would be
		// silently dropped.
		if downloadTo != "" && (cmd.Flags().Changed("tail") || minutes > 0) {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				errors.New("--download-to writes complete logs, so it cannot be combined with --tail or --minutes"))
		}

		if downloadTo != "" && follow {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				errors.New("--download-to writes the logs available now, so it cannot be combined with --follow"))
		}

		// --tail (line tail) and --minutes (time window) answer the same question
		// two ways, so reject both together rather than silently honoring one.
		if tail > 0 && minutes > 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				errors.New("cannot combine --tail with --minutes: --tail selects by line count, --minutes by time window"))
		}
		if cmd.Flags().Changed("tail") && tail <= 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				fmt.Errorf("invalid --tail %d: must be positive", tail))
		}
		if minutes < 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				fmt.Errorf("invalid --minutes %d: must be positive", minutes))
		}
		if node < 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				fmt.Errorf("invalid --node %d: must not be negative", node))
		}
		if retry < -1 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				fmt.Errorf("invalid --retry %d: must be -1 or greater", retry))
		}

		runID, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || runID <= 0 {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
				fmt.Errorf("invalid JOB_RUN_ID %q: must be a positive integer", args[0]))
		}

		// -1 signals "unset" (use the default cap).
		tailLines := -1
		if cmd.Flags().Changed("tail") {
			tailLines = tail
		}

		// Only follow catches Ctrl-C so it can print resume guidance.
		streamCtx := ctx
		if follow {
			var stop context.CancelFunc
			streamCtx, stop = notifyInterrupt(ctx)
			defer stop()
		}

		req := logRequest{
			runID:            runID,
			node:             node,
			nodeSet:          cmd.Flags().Changed("node"),
			attempt:          retry,
			windowMinutes:    minutes,
			tailLines:        tailLines,
			boundInitialLogs: minutes == 0,
			printNodeScope:   true,
			downloadTo:       downloadTo,
			jsonOutput:       root.OutputType(cmd) == flags.OutputJSON,
			printOnce:        !follow,
			profile:          cmdctx.WorkspaceClient(ctx).Config.Profile,
		}
		err = runLogs(streamCtx, cmd, req)
		if req.interrupted(err) {
			return printLogInterruption(cmd.OutOrStdout(), req.profile, req, cmd.Flags().Changed("retry"))
		}
		if downloadTo != "" || req.jsonOutput {
			return err
		}
		return handleWatchResult(cmd.OutOrStdout(), req.profile, args[0], err)
	}

	return cmd
}

// runLogs resolves the run, validates --retry, and fetches logs. It handles error
// reporting except for JSON stream cancellation, which the caller reports.
func runLogs(ctx context.Context, cmd *cobra.Command, req logRequest) error {
	w := cmdctx.WorkspaceClient(ctx)

	run, err := w.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: req.runID})
	if err != nil {
		if req.interrupted(err) {
			return err
		}
		if credErr := credentialError(ctx, w, err); credErr != nil {
			if req.interrupted(credErr) {
				return credErr
			}
			return authError(ctx, cmd, credErr)
		}
		if errors.Is(err, apierr.ErrResourceDoesNotExist) {
			return renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false,
				fmt.Errorf("run %d not found: check the run ID and that it is a job run ID", req.runID))
		}
		return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true,
			fmt.Errorf("failed to get status for run %d: %w", req.runID, err))
	}
	status := projectRunStatus(run)

	numNodes, nodeCountErr := nodeCountForRetry(run, req.attempt)
	if req.nodeSet && nodeCountErr == nil {
		if err := validateNodeIndex(req.node, numNodes); err != nil {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
		}
	}

	// -1 (default) means latest; reject an attempt past the newest.
	if req.attempt >= 0 && req.attempt > status.latestAttempt {
		return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
			fmt.Errorf("invalid retry %d: available retries are 0 to %d", req.attempt, status.latestAttempt))
	}

	if req.preemptionTracker == nil {
		req.preemptionTracker = newLogPreemptionTracker(w)
	}
	status = req.preemptionTracker.project(ctx, run)

	// --download-to writes each node's logs to disk instead of streaming.
	if req.downloadTo != "" {
		success, err := downloadLogs(ctx, w, cmd.OutOrStdout(), req, status, run)
		if err != nil {
			return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true,
				fmt.Errorf("failed to download logs for run %d: %w", req.runID, err))
		}
		if !success {
			return root.ErrAlreadyPrinted
		}
		return nil
	}

	// Without --follow an active run's logs print once. A past retry of an active
	// run has immutable logs, so it renders once either way. A completed run keeps
	// the regular path, which already prints and exits.
	pastRetry := req.attempt >= 0 && req.attempt < status.latestAttempt
	if (req.printOnce || pastRetry) && !status.terminal() {
		req.staticView = true
	}

	streaming := !req.staticView && !status.terminal()
	out := cmd.OutOrStdout()
	if req.printNodeScope && !req.jsonOutput && nodeCountErr == nil && numNodes > 1 {
		action := "Showing"
		if streaming {
			action = "Streaming"
		}
		fmt.Fprintf(out, "%s logs from node %d of %d...\n", action, req.node, numNodes)
	}
	if !req.jsonOutput && streaming {
		runURL := req.runURL
		if runURL == "" {
			workspaceID, _ := strconv.ParseInt(w.Config.WorkspaceID, 10, 64)
			runURL = dashboardURL(w.Config.Host, req.runID, workspaceID)
		}
		defer printJobRunLink(ctx, out, runURL)
	}
	success, err := fetchLogs(ctx, w, out, req, status)
	if err != nil {
		if req.interrupted(err) {
			return err
		}
		if errors.Is(err, apierr.ErrResourceDoesNotExist) {
			return renderError(ctx, cmd, "NOT_FOUND", "NOT_FOUND", false,
				fmt.Errorf("run %d not found: check the run ID and that it is a job run ID", req.runID))
		}
		return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true,
			fmt.Errorf("failed to fetch logs for run %d: %w", req.runID, err))
	}

	// A run that finished unsuccessfully exits non-zero; output was already
	// written, so don't reprint via Cobra.
	if !success {
		return root.ErrAlreadyPrinted
	}
	return nil
}

func (req logRequest) interrupted(err error) bool {
	return req.jsonOutput && !req.printOnce && errors.Is(err, context.Canceled)
}

func resolveLogAttempt(run *jobs.Run, requested int) (int, int64, error) {
	if requested < -1 {
		return 0, 0, fmt.Errorf("invalid retry %d: must be -1 or greater", requested)
	}
	if len(run.Tasks) == 0 {
		return 0, 0, nil
	}
	latest := latestAttemptNumber(run)
	attempt := requested
	if attempt < 0 {
		attempt = latest
	}
	if attempt > latest {
		return 0, 0, fmt.Errorf("invalid retry %d: available retries are 0 to %d", requested, latest)
	}
	for _, v := range slices.Backward(run.Tasks) {
		if v.AttemptNumber == attempt {
			return attempt, v.RunId, nil
		}
	}
	return 0, 0, fmt.Errorf("run %d has no task for retry %d", run.RunId, attempt)
}

// fetchLogs serves logs from Bricklens, falling back to MLflow when Bricklens
// returns errBricklensFeatureDisabled.
func fetchLogs(ctx context.Context, w *databricks.WorkspaceClient, out io.Writer, req logRequest, status logRunStatus) (bool, error) {
	if req.attempt < 0 && !status.terminal() && req.retryTracker == nil {
		req.retryTracker = newRetryTracker(status)
	}
	success, latest, err := streamBricklensLogsWithLatestStatus(ctx, w, out, req, status)
	if errors.Is(err, errBricklensFeatureDisabled) {
		return mlflowLogFallbackReporting(ctx, w, out, req, status, latest)
	}
	return success, err
}

// printJobRunLink leaves the run link below the streamed output, including on failure.
func printJobRunLink(ctx context.Context, out io.Writer, runURL string) {
	p, out, colorOn := newPalette(ctx, out)
	fmt.Fprintln(out)
	fmt.Fprintln(out, "View job run at: "+link(colorOn, p.Blue, runURL, runURL))
}

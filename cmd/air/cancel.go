package aircmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
)

// cancelData is the JSON payload printed by `air cancel`. `all` is set only for
// --all, `workspace` only when --all finds no active runs, and `failed` only
// when a run could not be canceled.
type cancelData struct {
	Canceled  []string        `json:"cancelled"` //nolint:misspell // released JSON output key; renaming it would break callers
	All       bool            `json:"all,omitempty"`
	Workspace string          `json:"workspace,omitempty"`
	Failed    []cancelFailure `json:"failed,omitempty"`
}

type cancelFailure struct {
	RunID string `json:"run_id"`
	Error string `json:"error"`
}

func newCancelCommand() *cobra.Command {
	var (
		all bool
		yes bool
	)

	cmd := &cobra.Command{
		Use:   "cancel [JOB_RUN_ID...]",
		Short: "Cancel one or more runs",
		Long: `Cancel one or more runs by job run ID, or use --all to cancel
all active runs submitted by the current user.

Canceling a run stops all of its tasks: every AI Runtime task in the job, and
any other task such as a notebook that prepares data.

--all matches every active run of the user, including runs started from other
terminals, scripts and agents. It lists the runs it matches and prompts for
confirmation; use --yes to skip the prompt. To cancel only specific runs, pass
their IDs.`,
	}

	cmd.Flags().BoolVar(&all, "all", false, "Cancel all of your active runs")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation prompt")

	// Require exactly one of: one or more JOB_RUN_IDs, or --all. Cobra parses flags
	// before running this, so `all` reflects the user's input.
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		switch {
		case all && len(args) > 0:
			return &root.InvalidArgsError{Command: cmd, Message: "cannot combine JOB_RUN_ID arguments with --all"}
		case !all && len(args) == 0:
			return &root.InvalidArgsError{Command: cmd, Message: "provide at least one JOB_RUN_ID, or use --all"}
		}
		return nil
	}

	// In -o json mode an auth failure should be a JSON error envelope, not a bare
	// error; already-printed bundle diagnostics get one of their own.
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		err := root.MustWorkspaceClient(cmd, args)
		if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
			return renderBundleDiagnosticsError(cmd, err)
		}
		return renderError(cmd.Context(), cmd, "INTERNAL_ERROR", "TRANSIENT", true, err)
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		jsonOut := root.OutputType(cmd) == flags.OutputJSON

		runIDs := args
		data := cancelData{Canceled: []string{}}

		if all {
			data.All = true

			me, err := iamutil.GetUserPrincipal(ctx, w)
			if errors.Is(err, iamutil.ErrGroupPrincipal) {
				return renderGroupPrincipalError(ctx, cmd, err)
			}
			if err != nil {
				return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true,
					fmt.Errorf("failed to resolve current user: %w", err))
			}
			userName := strings.TrimSpace(me.UserName)
			if userName == "" {
				// --all matches runs by their creator, so an empty user name would
				// turn the filter off and cancel every active run the caller can see.
				return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false,
					errors.New("the credentials resolve to a principal without a user name, so --all cannot tell which runs are yours; authenticate as a user or service principal with a user name"))
			}
			host := strings.TrimRight(w.Config.Host, "/")

			if !jsonOut {
				cmdio.LogString(ctx, fmt.Sprintf("Searching active runs for %s in %s...", userName, host))
			}

			// Fetch every active run (up to the scan bound) so --all cancels all
			// of them, not just the first page.
			fetcher := newRunFetcher(ctx, w, listQuery{activeOnly: true, userFilter: userName})
			runs, err := fetcher.nextRuns(maxListScan)
			if err != nil {
				return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true,
					fmt.Errorf("failed to list active runs: %w", err))
			}

			// A job with several AI runtime tasks lists one row per task; the
			// run is canceled (and previewed) once, naming all its tasks.
			rows, taskKeys := cancelPreviewRows(runs)
			runIDs = make([]string, 0, len(rows))
			for i := range rows {
				if rows[i].RunID != "" {
					runIDs = append(runIDs, rows[i].RunID)
				}
			}

			if len(runIDs) == 0 {
				if jsonOut {
					data.Workspace = host
					return renderEnvelope(ctx, data)
				}
				cmdio.LogString(ctx, "No active runs found.")
				return nil
			}

			// List the matched runs even with --yes, so a script or agent can see
			// which runs it canceled, including ones it did not start. The list
			// goes to stderr, so it also precedes the prompt under -o json.
			if !jsonOut || !yes {
				displayCancelPreview(ctx, rows, taskKeys, host)
			}
			if !yes {
				confirmed, err := cmdio.AskYesOrNo(ctx, fmt.Sprintf("Cancel %d run(s) in %s?", len(runIDs), host))
				if err != nil {
					return err
				}
				if !confirmed {
					cmdio.LogString(ctx, "Cancellation aborted.")
					return root.ErrAlreadyPrinted
				}
			}
		}

		for _, rid := range runIDs {
			// --all only lists AIR runs, so they don't need re-checking.
			err := cancelRun(ctx, w, rid, all)
			if err != nil {
				data.Failed = append(data.Failed, cancelFailure{RunID: rid, Error: err.Error()})
				if !jsonOut {
					if runNotFound(err) {
						cmdio.LogString(ctx, fmt.Sprintf("Run %s not found. Please check the run ID and ensure you're using a Job Run ID.", rid))
					} else {
						cmdio.LogString(ctx, fmt.Sprintf("Failed to cancel run %s: %s", rid, err))
					}
				}
				continue
			}
			data.Canceled = append(data.Canceled, rid)
			if !jsonOut {
				cmdio.LogString(ctx, "Successfully requested cancellation for run "+rid)
			}
		}

		if jsonOut {
			if err := renderEnvelope(ctx, data); err != nil {
				return err
			}
			// Print the envelope, but still exit non-zero on any failure.
			if len(data.Failed) > 0 {
				return root.ErrAlreadyPrinted
			}
			return nil
		}

		if len(data.Failed) > 0 {
			cmdio.LogString(ctx, fmt.Sprintf("%d run(s) failed to cancel.", len(data.Failed)))
			return root.ErrAlreadyPrinted
		}
		if all || len(data.Canceled) > 1 {
			cmdio.LogString(ctx, fmt.Sprintf("Successfully requested cancellation for %d run(s).", len(data.Canceled)))
		}
		return nil
	}

	return cmd
}

// runNotFound reports whether err means the run does not exist. The cancel
// endpoint returns 400 INVALID_PARAMETER_VALUE ("Run <id> does not exist") for
// an unknown run, and the SDK only remaps that to ErrResourceDoesNotExist for
// the runs/get path, not cancel — so we also detect the raw code here.
func runNotFound(err error) bool {
	if errors.Is(err, apierr.ErrResourceDoesNotExist) {
		return true
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode == http.StatusBadRequest && apiErr.ErrorCode == "INVALID_PARAMETER_VALUE"
	}
	return false
}

// cancelRun requests cancellation of a single job run. Unless skipAirCheck is
// set, it first verifies the run is an AI Runtime run, so a mistyped but valid
// ID can't cancel an unrelated Jobs run. The cancel is async, so the returned
// waiter is ignored.
func cancelRun(ctx context.Context, w *databricks.WorkspaceClient, rid string, skipAirCheck bool) error {
	runID, err := strconv.ParseInt(rid, 10, 64)
	if err != nil || runID <= 0 {
		return fmt.Errorf("invalid run ID %q: must be a positive integer", rid)
	}
	if !skipAirCheck {
		run, err := fetchJobRun(ctx, w, runID)
		if err != nil {
			return err
		}
		if !isAirRun(run) {
			return fmt.Errorf("run %d is not an AI Runtime run; use \"databricks jobs cancel-run %d\" to cancel other Jobs runs", runID, runID)
		}
	}
	_, err = w.Jobs.CancelRun(ctx, jobs.CancelRun{RunId: runID})
	return err
}

// cancelPreviewRows returns the first row of each run, for the preview and the
// cancel, and the AI runtime task keys of each run by run id.
func cancelPreviewRows(runs [][]listRow) ([]listRow, map[string][]string) {
	rows := make([]listRow, 0, len(runs))
	taskKeys := make(map[string][]string, len(runs))
	for _, run := range runs {
		rows = append(rows, run[0])
		for _, r := range run {
			if k := r.taskKey(); k != "" {
				taskKeys[r.RunID] = append(taskKeys[r.RunID], k)
			}
		}
	}
	return rows, taskKeys
}

// displayCancelPreview shows the runs that `cancel --all` is about to terminate.
func displayCancelPreview(ctx context.Context, rows []listRow, taskKeys map[string][]string, host string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "\nWorkspace: %s\n", host)
	fmt.Fprintf(&sb, "Found %d active run(s) to cancel:\n\n", len(rows))

	tw := tabwriter.NewWriter(&sb, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Run ID\tExperiment\tAI Runtime tasks\tStarted")
	for i := range rows {
		experiment := orNA(rows[i].Experiment)
		started := na
		if rows[i].StartedAt != nil {
			started = *rows[i].StartedAt
		}
		tasks := orNA(strings.Join(taskKeys[rows[i].RunID], ", "))
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", rows[i].RunID, experiment, tasks, started)
	}
	tw.Flush()

	// End with a blank line, which separates the table from the prompt or, with
	// --yes, from the cancellation lines.
	cmdio.LogString(ctx, strings.TrimRight(sb.String(), "\n")+"\n")
}

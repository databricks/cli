package pipelines

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/run"
	"github.com/databricks/cli/bundle/run/progress"
	pipelinesCli "github.com/databricks/cli/cmd/pipelines"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
)

func init() {
	cmdOverrides = append(cmdOverrides, func(cli *cobra.Command) {
		// all auto-generated commands apart from nonManagementCommands go into 'management' group
		nonManagementCommands := []string{
			// 'stop' command is overloaded as Pipelines API and Pipelines CLI command
			"stop",
			// permission commands are assigned into "permission" group in cmd/cmd.go
			// only if they don't have GroupID set
			"get-permission-levels",
			"get-permissions",
			"set-permissions",
			"update-permissions",
		}

		for _, subCmd := range cli.Commands() {
			if slices.Contains(nonManagementCommands, subCmd.Name()) {
				continue
			}

			if subCmd.GroupID == "" {
				subCmd.GroupID = pipelinesCli.ManagementGroupID
			}
		}

		// main section is populated with commands from Pipelines CLI
		for _, pipelinesCmd := range pipelinesCli.Commands() {
			cli.AddCommand(pipelinesCmd)
		}

		// Add --var flag support (from cli/pipelines/variables.go)
		cli.PersistentFlags().StringSlice("var", []string{}, `set values for variables defined in project config. Example: --var="foo=bar"`)
	})

	// 'stop' command is different in context of bundle vs. management command
	stopOverrides = append(stopOverrides, func(cmd *cobra.Command, req *pipelines.StopRequest) {
		originalRunE := cmd.RunE
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			// For compatibility, if argument looks like pipeline ID, use API
			if len(args) > 0 && looksLikeUUID(args[0]) {
				return originalRunE(cmd, args)
			}
			// Looks like a bundle key or no args - use Lakeflow stop

			// context is already initialized by workspace command group
			// if we initialize it again, CLI crashes
			opts := pipelinesCli.StopCommandOpts{SkipInitContext: true}

			// The flags are those of the API command; with a KEY they mean the same.
			noWait, err := cmd.Flags().GetBool("no-wait")
			if err != nil {
				return err
			}
			opts.NoWait = noWait
			// The API command's default timeout is not applied, to keep the runner's own limit.
			if cmd.Flags().Changed("timeout") {
				timeout, err := cmd.Flags().GetDuration("timeout")
				if err != nil {
					return err
				}
				if timeout <= 0 {
					return errors.New("--timeout must be positive")
				}
				// The timeout would bound only the stop request, which --no-wait doesn't wait past.
				if noWait {
					return errors.New("--timeout cannot be used with --no-wait")
				}
				opts.Timeout = timeout
			}

			return pipelinesCli.StopCommand(opts).RunE(cmd, args)
		}

		// Update usage to reflect dual nature
		cmd.Use = "stop [KEY|PIPELINE_ID]"
		cmd.Short = "Stop a pipeline"
		cmd.Long = `Stop a pipeline.

With a bundle KEY: Stops the pipeline identified by KEY from your databricks.yml.
If there is only one pipeline in the bundle, KEY is optional.

With a PIPELINE_ID: Stops the pipeline identified by the UUID using the API.

With a KEY, --no-wait and --timeout work as they do with a PIPELINE_ID, except:
  - --timeout bounds the stop request as well as the wait;
  - --timeout must be positive and cannot be combined with --no-wait;
  - without --timeout, the wait is bounded by the resource's own limit (24 hours
    for pipelines and jobs, 20 minutes for apps) instead of the 20-minute default.`
	})

	startUpdateOverrides = append(startUpdateOverrides, startUpdateOverride)
}

// startUpdateOverride adds --wait, which blocks until the started update ends and
// returns an error if the update fails or is canceled.
func startUpdateOverride(cmd *cobra.Command, req *pipelines.StartUpdate) {
	var wait bool
	var noWait bool
	var timeout time.Duration
	cmd.Flags().BoolVar(&wait, "wait", false, "Wait for the update to complete. Fails if the update fails or is canceled.")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Return as soon as the update starts. This is the default.")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "With --wait, stop waiting after this duration, for example 100s. The update keeps running. Defaults to no limit.")
	cmd.MarkFlagsMutuallyExclusive("wait", "no-wait")

	cmd.Long += `

  With --wait, the command logs the update's progress until it ends, and fails
  if the update fails or is canceled. Set --timeout to bound the wait below the
  time limit of the caller, for example --wait --timeout 100s for a 2 minute
  limit.`

	// A usage error comes before the authentication in the generated PreRunE. Cobra checks the
	// flag groups only after PreRunE, so they are checked here as well.
	originalPreRunE := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if err := cmd.ValidateFlagGroups(); err != nil {
			return err
		}
		if timeout < 0 {
			return errors.New("--timeout must not be negative")
		}
		if !wait && cmd.Flags().Changed("timeout") {
			return errors.New("--timeout requires --wait")
		}
		return originalPreRunE(cmd, args)
	}

	originalRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if !wait {
			return originalRunE(cmd, args)
		}

		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		recorder := &startUpdateRecorder{PipelinesInterface: w.Pipelines}
		w.Pipelines = recorder
		err := originalRunE(cmd, args)
		if err != nil {
			return err
		}
		cmdio.Log(ctx, progress.NewPipelineUpdateUrlEvent(w.Config.Host, recorder.updateID, req.PipelineId))
		return waitForStartedUpdate(ctx, w, req.PipelineId, recorder.updateID, timeout, checkStateHint(cmd, runtime.GOOS, req.PipelineId, recorder.updateID))
	}
}

// checkStateHint tells the user how to read the state of the update from the workspace that cmd
// used. The command it prints is quoted for the shell of a user on goos. A workspace flag whose
// value cannot be quoted safely for that shell is left out and named instead.
func checkStateHint(cmd *cobra.Command, goos, pipelineID, updateID string) string {
	getUpdate := cmd.Parent().CommandPath() + " get-update"
	parts := []string{getUpdate}
	for _, id := range []string{pipelineID, updateID} {
		quoted, ok := shellquote.Arg(goos, id)
		if !ok {
			return "Check its state with " + getUpdate
		}
		parts = append(parts, quoted)
	}
	var unquotable []string
	flags := root.WorkspaceFlags(cmd)
	for i := 0; i < len(flags); i += 2 {
		value, ok := shellquote.Arg(goos, flags[i+1])
		if !ok {
			unquotable = append(unquotable, flags[i])
			continue
		}
		parts = append(parts, flags[i], value)
	}
	hint := "Check its state with: " + strings.Join(parts, " ")
	if len(unquotable) > 0 {
		hint += ", adding the " + strings.Join(unquotable, " and ") + " of this command"
	}
	return hint
}

// startUpdateRecorder records the ID of the update that the generated command starts,
// so that --wait keeps the generated request handling and output.
type startUpdateRecorder struct {
	pipelines.PipelinesInterface
	updateID string
}

func (r *startUpdateRecorder) StartUpdate(ctx context.Context, req pipelines.StartUpdate) (*pipelines.StartUpdateResponse, error) {
	res, err := r.PipelinesInterface.StartUpdate(ctx, req)
	if err == nil {
		r.updateID = res.UpdateId
	}
	return res, err
}

// waitForStartedUpdate waits for the update to end, or until the timeout passes. The timeout
// error ends with checkHint.
func waitForStartedUpdate(ctx context.Context, w *databricks.WorkspaceClient, pipelineID, updateID string, timeout time.Duration, checkHint string) error {
	ctx, stop := pipelinesCli.WithWaitTimeout(ctx, timeout)
	state, err := run.WaitForPipelineUpdate(ctx, w, pipelineID, updateID, run.WaitOptions{KeepWaitingOnEventsError: true})
	// Stopping the timer here keeps it from relabeling a real error that it did not cause.
	stop()

	// A failure or cancellation that the wait saw stands, even if the timeout passed right after.
	if errors.Is(err, run.ErrUpdateFailed) || errors.Is(err, run.ErrUpdateCanceled) {
		return err
	}
	// The error of a read that the timeout cut off need not wrap context.Canceled: the SDK
	// returns the last API error when the timeout fires during its retry backoff.
	if err == nil || !errors.Is(context.Cause(ctx), pipelinesCli.ErrWaitTimeout) {
		return err
	}
	if state == pipelines.UpdateInfoStateFailed {
		return fmt.Errorf("update %s failed; its error details could not be retrieved within the %s timeout", updateID, timeout)
	}
	return fmt.Errorf("stopped waiting for update %s after %s; the update was not canceled. %s", updateID, timeout, checkHint)
}

var uuidRegex = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// looksLikeUUID checks if a string matches the UUID format with lowercase hex digits
func looksLikeUUID(s string) bool {
	return uuidRegex.MatchString(s)
}

package pipelines

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"regexp"
	"slices"
	"time"

	"github.com/databricks/cli/bundle/run"
	"github.com/databricks/cli/bundle/run/progress"
	pipelinesCli "github.com/databricks/cli/cmd/pipelines"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/pipelineevents"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	pipelinesv2 "github.com/databricks/sdk-go/pipelines/v2"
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

			return pipelinesCli.StopCommand(opts).RunE(cmd, args)
		}

		// Update usage to reflect dual nature
		cmd.Use = "stop [KEY|PIPELINE_ID]"
		cmd.Short = "Stop a pipeline"
		cmd.Long = `Stop a pipeline.

With a bundle KEY: Stops the pipeline identified by KEY from your databricks.yml.
If there is only one pipeline in the bundle, KEY is optional.

With a PIPELINE_ID: Stops the pipeline identified by the UUID using the API.`
	})

	startUpdateOverrides = append(startUpdateOverrides, startUpdateOverride)
	listPipelineEventsOverrides = append(listPipelineEventsOverrides,
		listPipelineEventsOverride)
	listPipelineEventsModularOverrides = append(listPipelineEventsModularOverrides,
		listPipelineEventsModularOverride)
}

// listPipelineEventsOverride lists the events with pipelineevents.Iterator: the classic
// SDK's iterator sends the first request's filter again with the next page's token, which
// the API rejects.
func listPipelineEventsOverride(cmd *cobra.Command, _ *pipelines.ListPipelineEventsRequest) {
	originalRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		w := cmdctx.WorkspaceClient(cmd.Context())
		apiClient, err := client.New(w.Config)
		if err != nil {
			return err
		}
		w.Pipelines = &eventsPager{PipelinesInterface: w.Pipelines, apiClient: apiClient}
		return originalRunE(cmd, args)
	}
}

// eventsPager pages ListPipelineEvents as the API requires and passes every other call
// through.
type eventsPager struct {
	pipelines.PipelinesInterface
	apiClient *client.DatabricksClient
}

func (p *eventsPager) ListPipelineEvents(
	_ context.Context,
	req pipelines.ListPipelineEventsRequest,
) listing.Iterator[pipelines.PipelineEvent] {
	return pipelineevents.Iterator[pipelines.PipelineEvent](p.apiClient, req)
}

// listPipelineEventsModularOverride lists the events with modularEvents: sdk-go's
// EventsIter sends the first request's filter again with the next page's token, which the
// API rejects. Its RunE is a copy of the one newListPipelineEventsModular generates, with
// only that call changed, so a change to the generated RunE must be copied here. The
// override can go once EventsIter sends only page_token and max_results after the first
// page.
func listPipelineEventsModularOverride(
	cmd *cobra.Command,
	req *pipelinesv2.ListPipelineEventsRequest,
) {
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, pipelinesv2.NewClient)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			sp := cmdio.NewSpinner(ctx)
			sp.Update("No PIPELINE_ID argument specified. Loading names for Pipelines drop-down.")
			list := func(ctx context.Context) iter.Seq2[*pipelinesv2.PipelineStateInfo, error] {
				ctx = sdkgo.WithPaginationUserAgent(ctx)
				return c.ListIter(ctx, pipelinesv2.ListPipelinesRequest{})
			}
			name := func(item *pipelinesv2.PipelineStateInfo) *string { return item.Name }
			id := func(item *pipelinesv2.PipelineStateInfo) *string { return item.PipelineId }
			names, err := sdkgo.NameToIDMap(ctx, list, name, id, "Name")
			sp.Close()
			if err != nil {
				return fmt.Errorf("failed to load names for Pipelines drop-down. "+
					"Please manually specify required arguments. Original error: %w", err)
			}
			selected, err := cmdio.Select(ctx, names, "The pipeline to return events for")
			if err != nil {
				return err
			}
			args = append(args, selected)
		}
		if len(args) != 1 {
			return errors.New("expected to have the pipeline to return events for")
		}
		req.PipelineId = &args[0]

		limit, err := cmd.Flags().GetInt("limit")
		if err != nil {
			return err
		}
		if limit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", limit)
		}
		if limit > 0 {
			ctx = cmdio.WithLimit(ctx, limit)
		}
		items := modularEvents(sdkgo.WithPaginationUserAgent(ctx), c, *req)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}
}

// modularEvents yields the events that req selects, reading one page at a time with
// sdk-go's Events. Each request after the first sends only page_token and max_results,
// since the token carries the first request's filter and order_by.
// pipelineevents.Iterator pages the classic SDK's requests by the same rule, so a change
// to it belongs in both.
func modularEvents(
	ctx context.Context,
	c *pipelinesv2.Client,
	req pipelinesv2.ListPipelineEventsRequest,
) iter.Seq2[*pipelinesv2.PipelineEvent, error] {
	return func(yield func(*pipelinesv2.PipelineEvent, error) bool) {
		pageReq := req
		for {
			resp, err := c.Events(ctx, pageReq)
			if err != nil {
				yield(nil, err)
				return
			}
			for i := range resp.Events {
				if !yield(&resp.Events[i], nil) {
					return
				}
			}
			// A page can be empty and still have a next page, so only the token ends
			// the read.
			if resp.NextPageToken == nil || *resp.NextPageToken == "" {
				return
			}
			pageReq = pipelinesv2.ListPipelineEventsRequest{
				PipelineId: req.PipelineId,
				PageToken:  resp.NextPageToken,
				MaxResults: req.MaxResults,
			}
		}
	}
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

	originalRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if timeout < 0 {
			return errors.New("--timeout must not be negative")
		}
		if !wait {
			if cmd.Flags().Changed("timeout") {
				return errors.New("--timeout requires --wait")
			}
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
		return waitForStartedUpdate(ctx, w, req.PipelineId, recorder.updateID, timeout)
	}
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

// waitForStartedUpdate waits for the update to end, or until the timeout passes.
func waitForStartedUpdate(ctx context.Context, w *databricks.WorkspaceClient, pipelineID, updateID string, timeout time.Duration) error {
	ctx, stop := pipelinesCli.WithWaitTimeout(ctx, timeout)
	state, err := run.WaitForPipelineUpdate(ctx, w, pipelineID, updateID)
	// Stopping the timer here keeps it from relabeling a real error that it did not cause.
	stop()

	// The error of a read that the timeout cut off need not wrap context.Canceled: the SDK
	// returns the last API error when the timeout fires during its retry backoff.
	if err == nil || !errors.Is(context.Cause(ctx), pipelinesCli.ErrWaitTimeout) {
		return err
	}
	if state == pipelines.UpdateInfoStateFailed {
		return fmt.Errorf("update %s failed; its error details could not be retrieved within the %s timeout", updateID, timeout)
	}
	return fmt.Errorf("stopped waiting for update %s after %s; the update was not canceled. Check its state with: databricks pipelines get-update %s %s", updateID, timeout, pipelineID, updateID)
}

var uuidRegex = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// looksLikeUUID checks if a string matches the UUID format with lowercase hex digits
func looksLikeUUID(s string) bool {
	return uuidRegex.MatchString(s)
}

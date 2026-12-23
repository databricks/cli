package pipelines

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"time"

	"github.com/databricks/cli/bundle/run/progress"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	pipelinesv2 "github.com/databricks/sdk-go/pipelines/v2"
	"github.com/spf13/cobra"
)

func init() {
	startUpdateModularOverrides = append(startUpdateModularOverrides,
		startUpdateModularOverride)
}

// startUpdateModularOverride gives the modular command the --wait of startUpdateOverride.
// The generated RunE builds its own *pipelinesv2.Client, so there is no service to wrap
// as startUpdateRecorder does, and with --wait the override starts the update itself.
func startUpdateModularOverride(cmd *cobra.Command, req *pipelinesv2.StartUpdateRequest) {
	var wait bool
	var noWait bool
	var timeout time.Duration
	cmd.Flags().BoolVar(&wait, "wait", false,
		"Wait for the update to complete. Fails if the update fails or is canceled.")
	cmd.Flags().BoolVar(&noWait, "no-wait", false,
		"Return as soon as the update starts. This is the default.")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "With --wait, stop waiting after this "+
		"duration, for example 100s. The update keeps running. Defaults to no limit.")
	cmd.MarkFlagsMutuallyExclusive("wait", "no-wait")

	cmd.Long += `

  With --wait, the command logs the update's progress until it ends, and fails
  if the update fails or is canceled. Set --timeout to bound the wait below the
  time limit of the caller, for example --wait --timeout 100s for a 2 minute
  limit.`

	// The generated constructor registers --json as a *flags.JsonFlag.
	jsonFlag := cmd.Flags().Lookup("json").Value.(*flags.JsonFlag)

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

		response, err := startModularUpdate(cmd, args, req, jsonFlag)
		if err != nil {
			return err
		}
		// As in startUpdateRecorder, an update ID that the response leaves out stays empty.
		var updateID string
		if response.UpdateId != nil {
			updateID = *response.UpdateId
		}
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		pipelineID := *req.PipelineId
		if updateID == "" {
			return noStartedUpdateIDError(pipelineID)
		}
		cmdio.Log(ctx, progress.NewPipelineUpdateUrlEvent(w.Config.Host, updateID, pipelineID))
		return waitForStartedUpdate(ctx, w, pipelineID, updateID, timeout)
	}
}

// startModularUpdate starts the update and renders the response as the generated RunE
// does: it applies --json, asks for the pipeline when no argument names one, and checks
// the argument count with the same messages.
func startModularUpdate(
	cmd *cobra.Command, args []string, req *pipelinesv2.StartUpdateRequest,
	jsonFlag *flags.JsonFlag,
) (*pipelinesv2.StartUpdateResponse, error) {
	ctx := cmd.Context()
	w := cmdctx.WorkspaceClient(ctx)
	c, err := sdkgo.NewClient(ctx, w.Config, pipelinesv2.NewClient)
	if err != nil {
		return nil, err
	}
	if cmd.Flags().Changed("json") {
		diags := sdkgo.UnmarshalJSONFlag(jsonFlag, req, &climodMapping,
			"pipelines/v2.StartUpdateRequest")
		if diags.HasError() {
			return nil, diags.Error()
		}
		if len(diags) > 0 {
			err := cmdio.RenderDiagnostics(ctx, diags)
			if err != nil {
				return nil, err
			}
		}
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
			return nil, fmt.Errorf("failed to load names for Pipelines drop-down. "+
				"Please manually specify required arguments. Original error: %w", err)
		}
		selected, err := cmdio.Select(ctx, names,
			"The ID of the pipeline to start an update for")
		if err != nil {
			return nil, err
		}
		args = append(args, selected)
	}
	if len(args) != 1 {
		return nil, errors.New("expected to have the id of the pipeline to start an update for")
	}
	req.PipelineId = &args[0]

	response, err := c.Start(ctx, *req)
	if err != nil {
		return nil, err
	}
	return response, cmdio.Render(cmdio.WithSortedKeys(ctx), response)
}

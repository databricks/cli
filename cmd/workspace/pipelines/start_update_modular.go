package pipelines

import (
	"errors"
	"time"

	"github.com/databricks/cli/bundle/run/progress"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/sdkgo"
	pipelinesv2 "github.com/databricks/sdk-go/pipelines/v2"
	"github.com/spf13/cobra"
)

func init() {
	startUpdateModularOverrides = append(startUpdateModularOverrides, startUpdateModularOverride)
}

// startUpdateModularOverride gives the modular command the --wait of startUpdateOverride.
// It reads the started update's ID from the response that the generated RunE records.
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

		var response *pipelinesv2.StartUpdateResponse
		cmd.SetContext(sdkgo.WithResponse(cmd.Context(), &response))
		err := originalRunE(cmd, args)
		if err != nil {
			return err
		}
		// As in startUpdateRecorder, an update ID that the response leaves out stays empty.
		var updateID string
		if response != nil && response.UpdateId != nil {
			updateID = *response.UpdateId
		}
		// The generated RunE sets the pipeline ID from its argument.
		pipelineID := *req.PipelineId
		if updateID == "" {
			return noStartedUpdateIDError(pipelineID)
		}
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		cmdio.Log(ctx, progress.NewPipelineUpdateUrlEvent(w.Config.Host, updateID, pipelineID))
		return waitForStartedUpdate(ctx, w, pipelineID, updateID, timeout)
	}
}

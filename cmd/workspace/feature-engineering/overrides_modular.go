package feature_engineering

import (
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/sdkgo"
	features "github.com/databricks/sdk-go/features/v1"
	"github.com/spf13/cobra"
)

// Match --no-wait by preserving the server's key order in the operation's raw JSON.
func getOperationModularOverride(
	cmd *cobra.Command, req *features.GetOperationRequest,
) {
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		client, err := sdkgo.NewClient(ctx, w.Config, features.NewClient)
		if err != nil {
			return err
		}
		req.Name = &args[0]
		operation, err := client.GetOperation(ctx, *req)
		if err != nil {
			return err
		}
		return sdkgo.RenderOperation(ctx, operation)
	}
}

func init() {
	getOperationModularOverrides = append(
		getOperationModularOverrides, getOperationModularOverride,
	)
}

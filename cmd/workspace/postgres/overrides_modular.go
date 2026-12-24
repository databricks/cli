package postgres

import (
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/sdkgo"
	postgresv1 "github.com/databricks/sdk-go/postgres/v1"
	"github.com/spf13/cobra"
)

// Like --no-wait, preserve the server's key order in the operation's raw JSON.
func getOperationModularOverride(
	cmd *cobra.Command, req *postgresv1.GetOperationRequest,
) {
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		client, err := sdkgo.NewClient(ctx, w.Config, postgresv1.NewClient)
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

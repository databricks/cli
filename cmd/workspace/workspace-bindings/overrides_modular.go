package workspace_bindings

import (
	workspacebindings "github.com/databricks/sdk-go/uc/workspacebindings/v1"
	"github.com/spf13/cobra"
)

func enablePagination(
	cmd *cobra.Command, req *workspacebindings.GetWorkspaceBindingsRequest,
) {
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// The classic iterator sends zero to enable pagination. PtrVar leaves
		// MaxResults nil for both an omitted flag and an explicit zero.
		if req.MaxResults == nil {
			req.MaxResults = new(int)
		}
		return run(cmd, args)
	}
}

func init() {
	getBindingsModularOverrides = append(getBindingsModularOverrides, enablePagination)
}

package connections

import (
	connections "github.com/databricks/sdk-go/uc/connections/v1"
	"github.com/spf13/cobra"
)

func listModularOverride(cmd *cobra.Command, req *connections.ListConnectionsRequest) {
	originalRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// The classic SDK forces max_results=0 to enable server-side pagination.
		// PtrVar leaves the field nil even for an explicit --max-results 0.
		if req.MaxResults == nil {
			req.MaxResults = new(int)
		}
		return originalRunE(cmd, args)
	}
}

func init() {
	listModularOverrides = append(listModularOverrides, listModularOverride)
}

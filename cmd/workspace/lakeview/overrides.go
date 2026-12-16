package lakeview

import (
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	"github.com/spf13/cobra"
)

// The generator gives no flag to fields .codegen/cli.json marks is_computed, and it marks
// dashboard.parent_path so because the API accepts it on create only.
func createOverride(cmd *cobra.Command, req *dashboards.CreateDashboardRequest) {
	cmd.Flags().StringVar(&req.Dashboard.ParentPath, "parent-path", req.Dashboard.ParentPath, `The workspace path of the folder containing the dashboard.`)
}

func publishOverride(cmd *cobra.Command, req *dashboards.PublishRequest) {
	originalRunE := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// Force send embed_credentials even when false, otherwise the API defaults to true.
		req.ForceSendFields = append(req.ForceSendFields, "EmbedCredentials")
		return originalRunE(cmd, args)
	}
}

func init() {
	createOverrides = append(createOverrides, createOverride)
	publishOverrides = append(publishOverrides, publishOverride)
}

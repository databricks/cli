package apps

import (
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/spf13/cobra"
)

// BundleDeleteOverrideWithWrapper creates a delete override function that uses
// the provided error wrapper for API fallback errors.
func BundleDeleteOverrideWithWrapper(wrapError ErrorWrapper) func(*cobra.Command, *apps.DeleteAppRequest) {
	return func(deleteCmd *cobra.Command, deleteReq *apps.DeleteAppRequest) {
		var (
			autoApprove  bool
			forceDestroy bool
		)

		deleteCmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip interactive approvals for deleting resources and files")
		deleteCmd.Flags().BoolVar(&forceDestroy, "force-lock", false, "Force acquisition of deployment lock.")

		makeArgsOptionalAtBundleRoot(deleteCmd, "delete [NAME]")

		originalRunE := deleteCmd.RunE
		deleteCmd.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return utils.CommandBundleDestroy(cmd, args, autoApprove, forceDestroy)
			}

			err := originalRunE(cmd, args)
			return wrapError(cmd, deleteReq.Name, err)
		}

		deleteCmd.Long = `Delete an app.

When run from a Databricks Apps project directory (containing a bundle configuration file)
without a NAME argument, this command destroys all resources deployed by the project.

DATABRICKS_BUNDLE_ROOT can select a bundle directory or configuration file.
Without NAME, run from a directory containing a conventional bundle configuration,
or from the selected configuration file's directory.

When a NAME argument is provided, deletes the specified app using the API directly.

Arguments:
  NAME: The name of the app. Required unless the working directory contains a bundle
        configuration file, or is the selected configuration file's directory.
        When provided, uses API delete instead of project destroy.

Examples:
  # Destroy all project resources from a project directory
  databricks apps delete

  # Destroy project resources from a specific target
  databricks apps delete --target prod

  # Destroy project resources with auto-approval
  databricks apps delete --auto-approve

  # Delete a specific app resource using the API (even from a project directory)
  databricks apps delete my-app`
	}
}

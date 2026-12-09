package apps

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle"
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

		makeArgsOptionalWithBundle(deleteCmd, "delete [NAME]")
		originalArgs := deleteCmd.Args
		deleteCmd.Args = func(cmd *cobra.Command, args []string) error {
			if err := originalArgs(cmd, args); err != nil {
				return err
			}
			if len(args) == 0 {
				return requireCwdInsideSelectedBundle(cmd)
			}
			return nil
		}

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
Without NAME, the working directory must be inside that selected bundle.

When a NAME argument is provided, deletes the specified app using the API directly.

Arguments:
  NAME: The name of the app. Required unless the working directory contains a bundle
        configuration file or is inside a bundle selected by DATABRICKS_BUNDLE_ROOT.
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

// An explicit root must not turn deletion from an unrelated directory into a
// destroy of every resource in the selected bundle.
func requireCwdInsideSelectedBundle(cmd *cobra.Command) error {
	file, err := bundle.ConfigFileFromEnv(cmd.Context())
	if err != nil || file == "" {
		return err
	}
	root := filepath.Dir(file)
	selected, err := os.Stat(root)
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	for {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(info, selected) {
			return nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return fmt.Errorf("apps delete without NAME requires the working directory to be inside %s; change to that directory or provide NAME to delete a single app", filepath.ToSlash(root))
}

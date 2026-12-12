// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package bundle_deployments

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "bundle-deployments",
	Short:   `Service for managing bundle deployment metadata.`,
	GroupID: "bundledeployments",

	// This service is being previewed; hide from help output.
	Hidden: true,
	Build:  buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Service for managing bundle deployment metadata.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PRIVATE_PREVIEW",
		"launch_stage_display": "Private Preview",
	}

	// Add methods
	checkEnrollmentsCmd := newCheckEnrollments()
	root.RegisterGenerateSkeleton[bundledeployments.CheckEnrollmentsRequest](checkEnrollmentsCmd)
	cmd.AddCommand(checkEnrollmentsCmd)
	completeVersionCmd := newCompleteVersion()
	root.RegisterGenerateSkeleton[bundledeployments.CompleteVersionRequest](completeVersionCmd)
	cmd.AddCommand(completeVersionCmd)
	createDeploymentCmd := newCreateDeployment()
	root.RegisterGenerateSkeleton[bundledeployments.Deployment](createDeploymentCmd)
	cmd.AddCommand(createDeploymentCmd)
	createVersionCmd := newCreateVersion()
	root.RegisterGenerateSkeleton[bundledeployments.Version](createVersionCmd)
	cmd.AddCommand(createVersionCmd)
	cmd.AddCommand(newDeleteDeployment())
	cmd.AddCommand(newGetDeployment())
	cmd.AddCommand(newGetOperation())
	cmd.AddCommand(newGetResource())
	cmd.AddCommand(newGetVersion())
	cmd.AddCommand(newHeartbeat())
	cmd.AddCommand(newListDeployments())
	cmd.AddCommand(newListOperations())
	cmd.AddCommand(newListResources())
	cmd.AddCommand(newListVersions())
	updateDeploymentCmd := newUpdateDeployment()
	root.RegisterGenerateSkeleton[bundledeployments.Deployment](updateDeploymentCmd)
	cmd.AddCommand(updateDeploymentCmd)
	updateOperationCmd := newUpdateOperation()
	root.RegisterGenerateSkeleton[bundledeployments.Operation](updateOperationCmd)
	cmd.AddCommand(updateOperationCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start check-enrollments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var checkEnrollmentsOverrides []func(
	*cobra.Command,
	*bundledeployments.CheckEnrollmentsRequest,
)

func newCheckEnrollments() *cobra.Command {
	cmd := &cobra.Command{}

	var checkEnrollmentsReq bundledeployments.CheckEnrollmentsRequest
	var checkEnrollmentsJson flags.JsonFlag

	cmd.Flags().Var(&checkEnrollmentsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "check-enrollments"
	cmd.Short = `Check enrollments.`
	cmd.Long = `Check enrollments.

  Reports which of the requested features the calling workspace is enrolled in.
  If the call fails or the method is not available, treat the workspace as not
  enrolled in any feature.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := checkEnrollmentsJson.Unmarshal(&checkEnrollmentsReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}

		response, err := w.BundleDeployments.CheckEnrollments(ctx, checkEnrollmentsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range checkEnrollmentsOverrides {
		fn(cmd, &checkEnrollmentsReq)
	}

	return cmd
}

// start complete-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var completeVersionOverrides []func(
	*cobra.Command,
	*bundledeployments.CompleteVersionRequest,
)

func newCompleteVersion() *cobra.Command {
	cmd := &cobra.Command{}

	var completeVersionReq bundledeployments.CompleteVersionRequest
	var completeVersionJson flags.JsonFlag

	cmd.Flags().Var(&completeVersionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&completeVersionReq.Force, "force", completeVersionReq.Force, `If true, force-completes the version even if the caller is not the original creator.`)

	cmd.Use = "complete-version NAME COMPLETION_REASON"
	cmd.Short = `Complete a version.`
	cmd.Long = `Complete a version.

  Marks a version as complete and releases the deployment lock.

  The server atomically: 1. Sets the version status to the provided terminal
  status. 2. Sets complete_time to the current server timestamp. 3. Releases
  the lock on the parent deployment. 4. Updates the parent deployment's status
  and last_version_id.

  Arguments:
    NAME: The name of the version to complete. Format:
      deployments/{deployment_id}/versions/{version_id}
    COMPLETION_REASON: The reason for completing the version. Must be VERSION_COMPLETE_SUCCESS or
      VERSION_COMPLETE_FAILURE.
      Supported values: [VERSION_COMPLETE_FAILURE, VERSION_COMPLETE_FORCE_ABORT, VERSION_COMPLETE_LEASE_EXPIRED, VERSION_COMPLETE_SUCCESS]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'completion_reason' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := completeVersionJson.Unmarshal(&completeVersionReq)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		completeVersionReq.Name = args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &completeVersionReq.CompletionReason)
			if err != nil {
				return fmt.Errorf("invalid COMPLETION_REASON: %s", args[1])
			}

		}

		response, err := w.BundleDeployments.CompleteVersion(ctx, completeVersionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range completeVersionOverrides {
		fn(cmd, &completeVersionReq)
	}

	return cmd
}

// start create-deployment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDeploymentOverrides []func(
	*cobra.Command,
	*bundledeployments.CreateDeploymentRequest,
)

func newCreateDeployment() *cobra.Command {
	cmd := &cobra.Command{}

	var createDeploymentReq bundledeployments.CreateDeploymentRequest
	createDeploymentReq.Deployment = bundledeployments.Deployment{}
	var createDeploymentJson flags.JsonFlag

	cmd.Flags().Var(&createDeploymentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Var(&createDeploymentReq.Deployment.DeploymentMode, "deployment-mode", `Bundle target deployment mode (development or production). Supported values: [DEPLOYMENT_MODE_DEVELOPMENT, DEPLOYMENT_MODE_PRODUCTION]`)
	cmd.Flags().StringVar(&createDeploymentReq.Deployment.DisplayName, "display-name", createDeploymentReq.Deployment.DisplayName, `Human-readable name for the deployment, up to 256 characters.`)
	// TODO: complex arg: git_info
	cmd.Flags().StringVar(&createDeploymentReq.Deployment.InitialParentPath, "initial-parent-path", createDeploymentReq.Deployment.InitialParentPath, `The workspace path of the existing folder where the deployment is initially created.`)
	cmd.Flags().StringVar(&createDeploymentReq.Deployment.Name, "name", createDeploymentReq.Deployment.Name, `Resource name of the deployment.`)
	cmd.Flags().StringVar(&createDeploymentReq.Deployment.TargetName, "target-name", createDeploymentReq.Deployment.TargetName, `The bundle target name associated with this deployment.`)
	// TODO: complex arg: workspace_info

	cmd.Use = "create-deployment"
	cmd.Short = `Create a deployment.`
	cmd.Long = `Create a deployment.

  Creates a new deployment in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createDeploymentJson.Unmarshal(&createDeploymentReq.Deployment)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}

		response, err := w.BundleDeployments.CreateDeployment(ctx, createDeploymentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDeploymentOverrides {
		fn(cmd, &createDeploymentReq)
	}

	return cmd
}

// start create-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createVersionOverrides []func(
	*cobra.Command,
	*bundledeployments.CreateVersionRequest,
)

func newCreateVersion() *cobra.Command {
	cmd := &cobra.Command{}

	var createVersionReq bundledeployments.CreateVersionRequest
	createVersionReq.Version = bundledeployments.Version{}
	var createVersionJson flags.JsonFlag

	cmd.Flags().Var(&createVersionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Var(&createVersionReq.Version.DeploymentMode, "deployment-mode", `Bundle target deployment mode (development or production), captured at the time of this version. Supported values: [DEPLOYMENT_MODE_DEVELOPMENT, DEPLOYMENT_MODE_PRODUCTION]`)
	cmd.Flags().StringVar(&createVersionReq.Version.DisplayName, "display-name", createVersionReq.Version.DisplayName, `Display name for the deployment, captured at the time of this version.`)
	// TODO: complex arg: git_info
	cmd.Flags().StringVar(&createVersionReq.Version.Name, "name", createVersionReq.Version.Name, `Resource name of the version.`)
	// TODO: array: operations
	cmd.Flags().StringVar(&createVersionReq.Version.PreviousVersionId, "previous-version-id", createVersionReq.Version.PreviousVersionId, `The version_id this version was created on top of — the deployment's most recent version at creation time.`)
	cmd.Flags().StringVar(&createVersionReq.Version.TargetName, "target-name", createVersionReq.Version.TargetName, `Target name of the deployment, captured at the time of this version.`)
	// TODO: complex arg: workspace_info

	cmd.Use = "create-version PARENT VERSION_ID CLI_VERSION VERSION_TYPE"
	cmd.Short = `Create a version.`
	cmd.Long = `Create a version.

  Creates a new version under a deployment.

  Creating a version acquires an exclusive lock on the deployment, preventing
  concurrent deploys. The caller provides a version_id, a numeric string that
  must be numerically greater than the deployment's most recent version, and
  sets the version's previous_version_id to the deployment's most recent
  version (leaving it unset for the first version), which the server validates
  to detect concurrent deploys.

  The caller also provides the full set of operations planned for this
  version, each identified by a resource_key and an action_type. The server
  records one operation per resource in OPERATION_STATUS_PENDING in the same
  transaction as the version, so the plan is captured atomically. The outcome of
  each operation is recorded later via UpdateOperation as the resource is
  applied; the set of operations cannot be changed after the version is created.

  Arguments:
    PARENT: The parent deployment where this version will be created. Format:
      deployments/{deployment_id}
    VERSION_ID: The ID to use for the version, which becomes the final component of the
      version's resource name. A numeric string (base-10, fits in a signed
      64-bit integer) chosen by the caller; must be greater than or equal to 1.
      Must be numerically greater than the deployment's most recent version (see
      version.previous_version_id); it does not need to start at 1 or increase
      by exactly 1. If the value is not numerically greater, the server returns
      INVALID_PARAMETER_VALUE.
    CLI_VERSION: CLI version used to initiate the version.
    VERSION_TYPE: Type of version (deploy or destroy).
      Supported values: [VERSION_TYPE_DEPLOY, VERSION_TYPE_DESTROY]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, VERSION_ID as positional arguments. Provide 'cli_version', 'version_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createVersionJson.Unmarshal(&createVersionReq.Version)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		}
		createVersionReq.Parent = args[0]
		createVersionReq.VersionId = args[1]
		if !cmd.Flags().Changed("json") {
			createVersionReq.Version.CliVersion = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createVersionReq.Version.VersionType)
			if err != nil {
				return fmt.Errorf("invalid VERSION_TYPE: %s", args[3])
			}

		}

		response, err := w.BundleDeployments.CreateVersion(ctx, createVersionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createVersionOverrides {
		fn(cmd, &createVersionReq)
	}

	return cmd
}

// start delete-deployment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDeploymentOverrides []func(
	*cobra.Command,
	*bundledeployments.DeleteDeploymentRequest,
)

func newDeleteDeployment() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDeploymentReq bundledeployments.DeleteDeploymentRequest

	cmd.Use = "delete-deployment NAME"
	cmd.Short = `Delete a deployment.`
	cmd.Long = `Delete a deployment.

  Deletes a deployment.

  Arguments:
    NAME: Resource name of the deployment to delete. Format:
      deployments/{deployment_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteDeploymentReq.Name = args[0]

		err = w.BundleDeployments.DeleteDeployment(ctx, deleteDeploymentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDeploymentOverrides {
		fn(cmd, &deleteDeploymentReq)
	}

	return cmd
}

// start get-deployment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDeploymentOverrides []func(
	*cobra.Command,
	*bundledeployments.GetDeploymentRequest,
)

func newGetDeployment() *cobra.Command {
	cmd := &cobra.Command{}

	var getDeploymentReq bundledeployments.GetDeploymentRequest

	cmd.Use = "get-deployment NAME"
	cmd.Short = `Get a deployment.`
	cmd.Long = `Get a deployment.

  Retrieves a deployment by its resource name.

  Arguments:
    NAME: Resource name of the deployment to retrieve. Format:
      deployments/{deployment_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getDeploymentReq.Name = args[0]

		response, err := w.BundleDeployments.GetDeployment(ctx, getDeploymentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDeploymentOverrides {
		fn(cmd, &getDeploymentReq)
	}

	return cmd
}

// start get-operation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOperationOverrides []func(
	*cobra.Command,
	*bundledeployments.GetOperationRequest,
)

func newGetOperation() *cobra.Command {
	cmd := &cobra.Command{}

	var getOperationReq bundledeployments.GetOperationRequest

	cmd.Use = "get-operation NAME"
	cmd.Short = `Get an operation.`
	cmd.Long = `Get an operation.

  Retrieves a resource operation by its resource name.

  Arguments:
    NAME: The name of the resource operation to retrieve. Format:
      deployments/{deployment_id}/versions/{version_id}/operations/{resource_key}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getOperationReq.Name = args[0]

		response, err := w.BundleDeployments.GetOperation(ctx, getOperationReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOperationOverrides {
		fn(cmd, &getOperationReq)
	}

	return cmd
}

// start get-resource command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getResourceOverrides []func(
	*cobra.Command,
	*bundledeployments.GetResourceRequest,
)

func newGetResource() *cobra.Command {
	cmd := &cobra.Command{}

	var getResourceReq bundledeployments.GetResourceRequest

	cmd.Use = "get-resource NAME"
	cmd.Short = `Get a resource.`
	cmd.Long = `Get a resource.

  Retrieves a deployment resource by its resource name.

  Arguments:
    NAME: The name of the resource to retrieve. Format:
      deployments/{deployment_id}/resources/{resource_key}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getResourceReq.Name = args[0]

		response, err := w.BundleDeployments.GetResource(ctx, getResourceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getResourceOverrides {
		fn(cmd, &getResourceReq)
	}

	return cmd
}

// start get-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getVersionOverrides []func(
	*cobra.Command,
	*bundledeployments.GetVersionRequest,
)

func newGetVersion() *cobra.Command {
	cmd := &cobra.Command{}

	var getVersionReq bundledeployments.GetVersionRequest

	cmd.Use = "get-version NAME"
	cmd.Short = `Get a version.`
	cmd.Long = `Get a version.

  Retrieves a version by its resource name.

  Arguments:
    NAME: The name of the version to retrieve. Format:
      deployments/{deployment_id}/versions/{version_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getVersionReq.Name = args[0]

		response, err := w.BundleDeployments.GetVersion(ctx, getVersionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getVersionOverrides {
		fn(cmd, &getVersionReq)
	}

	return cmd
}

// start heartbeat command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var heartbeatOverrides []func(
	*cobra.Command,
	*bundledeployments.HeartbeatRequest,
)

func newHeartbeat() *cobra.Command {
	cmd := &cobra.Command{}

	var heartbeatReq bundledeployments.HeartbeatRequest

	cmd.Use = "heartbeat NAME"
	cmd.Short = `Send a version heartbeat.`
	cmd.Long = `Send a version heartbeat.

  Sends a heartbeat to renew the lock held by a version.

  The server validates that the version is the active (non-terminal) version on
  the parent deployment and resets the lock expiry. If the lock has already
  expired or the version is no longer active, the server returns ABORTED.

  Arguments:
    NAME: The version whose lock to renew. Format:
      deployments/{deployment_id}/versions/{version_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		heartbeatReq.Name = args[0]

		response, err := w.BundleDeployments.Heartbeat(ctx, heartbeatReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range heartbeatOverrides {
		fn(cmd, &heartbeatReq)
	}

	return cmd
}

// start list-deployments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDeploymentsOverrides []func(
	*cobra.Command,
	*bundledeployments.ListDeploymentsRequest,
)

func newListDeployments() *cobra.Command {
	cmd := &cobra.Command{}

	var listDeploymentsReq bundledeployments.ListDeploymentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDeploymentsLimit int

	cmd.Flags().IntVar(&listDeploymentsReq.PageSize, "page-size", listDeploymentsReq.PageSize, `The maximum number of deployments to return.`)
	cmd.Flags().BoolVar(&listDeploymentsReq.ShowDeleted, "show-deleted", listDeploymentsReq.ShowDeleted, `Whether to include soft-deleted deployments in the response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDeploymentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDeploymentsReq.PageToken, "page-token", listDeploymentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-deployments"
	cmd.Short = `List deployments.`
	cmd.Long = `List deployments.

  Lists deployments in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.BundleDeployments.ListDeployments(ctx, listDeploymentsReq)
		if listDeploymentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDeploymentsLimit)
		}
		if listDeploymentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDeploymentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDeploymentsOverrides {
		fn(cmd, &listDeploymentsReq)
	}

	return cmd
}

// start list-operations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOperationsOverrides []func(
	*cobra.Command,
	*bundledeployments.ListOperationsRequest,
)

func newListOperations() *cobra.Command {
	cmd := &cobra.Command{}

	var listOperationsReq bundledeployments.ListOperationsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listOperationsLimit int

	cmd.Flags().IntVar(&listOperationsReq.PageSize, "page-size", listOperationsReq.PageSize, `The maximum number of operations to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listOperationsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listOperationsReq.PageToken, "page-token", listOperationsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-operations PARENT"
	cmd.Short = `List operations.`
	cmd.Long = `List operations.

  Lists resource operations under a version.

  Arguments:
    PARENT: The parent version. Format:
      deployments/{deployment_id}/versions/{version_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listOperationsReq.Parent = args[0]

		response := w.BundleDeployments.ListOperations(ctx, listOperationsReq)
		if listOperationsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listOperationsLimit)
		}
		if listOperationsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listOperationsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listOperationsOverrides {
		fn(cmd, &listOperationsReq)
	}

	return cmd
}

// start list-resources command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listResourcesOverrides []func(
	*cobra.Command,
	*bundledeployments.ListResourcesRequest,
)

func newListResources() *cobra.Command {
	cmd := &cobra.Command{}

	var listResourcesReq bundledeployments.ListResourcesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listResourcesLimit int

	cmd.Flags().IntVar(&listResourcesReq.PageSize, "page-size", listResourcesReq.PageSize, `The maximum number of resources to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listResourcesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listResourcesReq.PageToken, "page-token", listResourcesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-resources PARENT"
	cmd.Short = `List resources.`
	cmd.Long = `List resources.

  Lists resources under a deployment.

  Arguments:
    PARENT: The parent deployment. Format: deployments/{deployment_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listResourcesReq.Parent = args[0]

		response := w.BundleDeployments.ListResources(ctx, listResourcesReq)
		if listResourcesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listResourcesLimit)
		}
		if listResourcesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listResourcesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listResourcesOverrides {
		fn(cmd, &listResourcesReq)
	}

	return cmd
}

// start list-versions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listVersionsOverrides []func(
	*cobra.Command,
	*bundledeployments.ListVersionsRequest,
)

func newListVersions() *cobra.Command {
	cmd := &cobra.Command{}

	var listVersionsReq bundledeployments.ListVersionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listVersionsLimit int

	cmd.Flags().IntVar(&listVersionsReq.PageSize, "page-size", listVersionsReq.PageSize, `The maximum number of versions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listVersionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listVersionsReq.PageToken, "page-token", listVersionsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-versions PARENT"
	cmd.Short = `List versions.`
	cmd.Long = `List versions.

  Lists versions under a deployment, ordered numerically by version_id
  descending (most recent first).

  Arguments:
    PARENT: The parent deployment. Format: deployments/{deployment_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listVersionsReq.Parent = args[0]

		response := w.BundleDeployments.ListVersions(ctx, listVersionsReq)
		if listVersionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listVersionsLimit)
		}
		if listVersionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listVersionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listVersionsOverrides {
		fn(cmd, &listVersionsReq)
	}

	return cmd
}

// start update-deployment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDeploymentOverrides []func(
	*cobra.Command,
	*bundledeployments.UpdateDeploymentRequest,
)

func newUpdateDeployment() *cobra.Command {
	cmd := &cobra.Command{}

	var updateDeploymentReq bundledeployments.UpdateDeploymentRequest
	updateDeploymentReq.Deployment = bundledeployments.Deployment{}
	var updateDeploymentJson flags.JsonFlag

	cmd.Flags().Var(&updateDeploymentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-deployment NAME"
	cmd.Short = `Update a deployment.`
	cmd.Long = `Update a deployment.

  Updates a deployment.

  Arguments:
    NAME: Resource name of the deployment. Format: deployments/{deployment_id}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateDeploymentJson.Unmarshal(&updateDeploymentReq.Deployment)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		updateDeploymentReq.Name = args[0]

		response, err := w.BundleDeployments.UpdateDeployment(ctx, updateDeploymentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateDeploymentOverrides {
		fn(cmd, &updateDeploymentReq)
	}

	return cmd
}

// start update-operation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOperationOverrides []func(
	*cobra.Command,
	*bundledeployments.UpdateOperationRequest,
)

func newUpdateOperation() *cobra.Command {
	cmd := &cobra.Command{}

	var updateOperationReq bundledeployments.UpdateOperationRequest
	updateOperationReq.Operation = bundledeployments.Operation{}
	var updateOperationJson flags.JsonFlag

	cmd.Flags().Var(&updateOperationJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-operation NAME"
	cmd.Short = `Update an operation.`
	cmd.Long = `Update an operation.

  Updates a resource operation's mutable fields.

  state, error_message, resource_id, status, and dashboard_metadata
  may be updated, independently; update_mask must contain only those paths.
  All other fields are immutable. The update is guarded by an
  optimistic-concurrency check: the caller sets operation.sequence_id to the
  value it last observed, and the server rejects the update with ABORTED if
  the operation has been modified since. On success the server increments
  sequence_id; updates to state, resource_id, and dashboard_metadata are
  mirrored onto the corresponding deployment-level resource. Listing state in
  update_mask with no value clears it, which removes the tracked resource, so
  a delete or unbind that succeeds must clear state. The parent version must
  be in progress, and after the update is applied a succeeded operation cannot
  carry an error_message. See the state and resource_id fields for the
  rest.

  Arguments:
    NAME: Resource name of the operation. Format:
      deployments/{deployment_id}/versions/{version_id}/operations/{resource_key}`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateOperationJson.Unmarshal(&updateOperationReq.Operation)
			if diags.HasError() {
				return diags.Error()
			}
			if len(diags) > 0 {
				err := cmdio.RenderDiagnostics(ctx, diags)
				if err != nil {
					return err
				}
			}
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		updateOperationReq.Name = args[0]

		response, err := w.BundleDeployments.UpdateOperation(ctx, updateOperationReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateOperationOverrides {
		fn(cmd, &updateOperationReq)
	}

	return cmd
}

// end service BundleDeployments

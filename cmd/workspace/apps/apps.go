// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package apps

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/experimental/api"
	"github.com/databricks/databricks-sdk-go/service/apps"
	appsv1 "github.com/databricks/sdk-go/apps/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "apps",
	Short:   `Apps run directly on a customer's Databricks instance, integrate with their data, use and extend Databricks services, and enable users to interact through single sign-on.`,
	GroupID: "apps",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Apps run directly on a customer's Databricks instance, integrate with their
  data, use and extend Databricks services, and enable users to interact through
  single sign-on.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreate())
	cmd.AddCommand(newCreateSpace(ctx))
	cmd.AddCommand(newCreateUpdate())
	cmd.AddCommand(newDelete())
	cmd.AddCommand(newDeleteAppThumbnail(ctx))
	cmd.AddCommand(newDeleteSpace(ctx))
	cmd.AddCommand(newDeploy())
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newGetAppDeploymentScanFinding(ctx))
	cmd.AddCommand(newGetDeployment(ctx))
	cmd.AddCommand(newGetPermissionLevels())
	cmd.AddCommand(newGetPermissions())
	cmd.AddCommand(newGetSpace(ctx))
	cmd.AddCommand(newGetSpaceOperation(ctx))
	cmd.AddCommand(newGetUpdate(ctx))
	cmd.AddCommand(newList())
	cmd.AddCommand(newListAppDeploymentScanFindings(ctx))
	cmd.AddCommand(newListDeployments())
	cmd.AddCommand(newListSpaces(ctx))
	cmd.AddCommand(newRollback())
	cmd.AddCommand(newSetPermissions())
	cmd.AddCommand(newStart())
	cmd.AddCommand(newStop())
	cmd.AddCommand(newUpdate())
	cmd.AddCommand(newUpdateAppDeploymentScanFinding())
	cmd.AddCommand(newUpdateAppThumbnail(ctx))
	cmd.AddCommand(newUpdatePermissions())
	cmd.AddCommand(newUpdateSpace())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createOverrides []func(
	*cobra.Command,
	*apps.CreateAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*appsv1.CreateAppRequest,
)

func newCreate() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq apps.CreateAppRequest
	createReq.App = apps.App{}
	var createJson flags.JsonFlag

	var createSkipWait bool
	var createTimeout time.Duration

	cmd.Flags().BoolVar(&createSkipWait, "no-wait", createSkipWait, `do not wait to reach ACTIVE state`)
	cmd.Flags().DurationVar(&createTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach ACTIVE state`)

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createReq.NoCompute, "no-compute", createReq.NoCompute, `If true, the app will not be started after creation.`)
	// TODO: complex arg: active_deployment
	// TODO: complex arg: app_status
	cmd.Flags().StringVar(&createReq.App.BudgetPolicyId, "budget-policy-id", createReq.App.BudgetPolicyId, `ID of the serverless budget policy that the app's compute usage is attributed to.`)
	cmd.Flags().IntVar(&createReq.App.ComputeMaxInstances, "compute-max-instances", createReq.App.ComputeMaxInstances, `Maximum number of app instances the app is configured to run.`)
	cmd.Flags().IntVar(&createReq.App.ComputeMinInstances, "compute-min-instances", createReq.App.ComputeMinInstances, `Minimum number of app instances the app is configured to run.`)
	cmd.Flags().Var(&createReq.App.ComputeSize, "compute-size", `Size of the compute instances the app runs on. Supported values: [LARGE, MEDIUM, XLARGE]`)
	// TODO: complex arg: compute_status
	cmd.Flags().Var(&createReq.App.ComputeType, "compute-type", `The kind of compute the app asks for. Supported values: [LIQUID, PROVISIONED]`)
	// TODO: complex arg: default_git_source
	cmd.Flags().StringVar(&createReq.App.Description, "description", createReq.App.Description, `The description of the app.`)
	// TODO: array: effective_resources
	// TODO: array: effective_user_api_scopes
	cmd.Flags().BoolVar(&createReq.App.ForwardUserAccessToken, "forward-user-access-token", createReq.App.ForwardUserAccessToken, `Forward the user's access token to the app.`)
	// TODO: complex arg: git_repository
	// TODO: complex arg: git_source
	// TODO: complex arg: pending_deployment
	// TODO: array: resources
	cmd.Flags().StringVar(&createReq.App.SourceCodePath, "source-code-path", createReq.App.SourceCodePath, `Workspace file system path of the app source code.`)
	cmd.Flags().StringVar(&createReq.App.Space, "space", createReq.App.Space, `Name of the space this app belongs to.`)
	// TODO: array: telemetry_export_destinations
	cmd.Flags().StringVar(&createReq.App.UsagePolicyId, "usage-policy-id", createReq.App.UsagePolicyId, `ID of the usage policy that the app's compute usage is attributed to.`)
	// TODO: array: user_api_scopes

	cmd.Use = "create NAME"
	cmd.Short = `Create an app.`
	cmd.Long = `Create an app.

  Creates a new app.

  Arguments:
    NAME: The name of the app. The name must contain only lowercase alphanumeric
      characters and hyphens. It must be unique within the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createJson.Unmarshal(&createReq.App)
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
		if !cmd.Flags().Changed("json") {
			createReq.App.Name = args[0]
		}

		wait, err := w.Apps.Create(ctx, createReq)
		if err != nil {
			return err
		}
		if createSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *apps.App) {
			if i.ComputeStatus == nil {
				return
			}
			status := i.ComputeStatus.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.ComputeStatus != nil {
				statusMessage = i.ComputeStatus.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(createTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createOverrides {
		fn(cmd, &createReq)
	}

	return cmd
}

// start create-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSpaceOverrides []func(
	*cobra.Command,
	*apps.CreateSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSpaceModularOverrides []func(
	*cobra.Command,
	*appsv1.CreateSpaceRequest,
)

func newCreateSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newCreateSpaceLegacy, newCreateSpaceModular)
}

func newCreateSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSpaceReq apps.CreateSpaceRequest
	createSpaceReq.Space = apps.Space{}
	var createSpaceJson flags.JsonFlag

	var createSpaceSkipWait bool
	var createSpaceTimeout time.Duration

	cmd.Flags().BoolVar(&createSpaceSkipWait, "no-wait", createSpaceSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createSpaceTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSpaceReq.Space.AssumeGroupId, "assume-group-id", createSpaceReq.Space.AssumeGroupId, `The group whose permissions users assume via Role Authorization for apps in this space.`)
	cmd.Flags().StringVar(&createSpaceReq.Space.Description, "description", createSpaceReq.Space.Description, `The description of the app space.`)
	// TODO: array: effective_user_api_scopes
	// TODO: array: resources
	// TODO: complex arg: status
	cmd.Flags().StringVar(&createSpaceReq.Space.UsagePolicyId, "usage-policy-id", createSpaceReq.Space.UsagePolicyId, `The usage policy ID for managing cost at the space level.`)
	// TODO: array: user_api_scopes

	cmd.Use = "create-space NAME"
	cmd.Short = `*Beta* Create an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an app space.

  Creates a new app space.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-space-operation command.

  Arguments:
    NAME: The name of the app space. The name must contain only lowercase
      alphanumeric characters and hyphens. It must be unique within the
      workspace. It can't start or end with a hyphen, and it can't be changed
      after the space is created.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createSpaceJson.Unmarshal(&createSpaceReq.Space)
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
		if !cmd.Flags().Changed("json") {
			createSpaceReq.Space.Name = args[0]
		}

		// Determine which mode to execute based on flags.
		switch {
		case createSpaceSkipWait:
			wait, err := w.Apps.CreateSpace(ctx, createSpaceReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Apps.GetSpaceOperation(ctx, apps.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Apps.CreateSpace(ctx, createSpaceReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for create-space to complete...")

			// Wait for completion.
			opts := api.WithTimeout(createSpaceTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSpaceOverrides {
		fn(cmd, &createSpaceReq)
	}

	return cmd
}

func newCreateSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSpaceReq appsv1.CreateSpaceRequest
	createSpaceReq.Space = &appsv1.Space{}
	var createSpaceJson flags.JsonFlag

	var createSpaceSkipWait bool
	var createSpaceTimeout time.Duration

	cmd.Flags().BoolVar(&createSpaceSkipWait, "no-wait", createSpaceSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&createSpaceTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&createSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSpaceReq.Space.AssumeGroupId, "assume-group-id", `The group whose permissions users assume via Role Authorization for apps in this space.`)
	flags.PtrVar(cmd.Flags(), &createSpaceReq.Space.Description, "description", `The description of the app space.`)
	flags.PtrVar(cmd.Flags(), &createSpaceReq.Space.UsagePolicyId, "usage-policy-id", `The usage policy ID for managing cost at the space level.`)

	cmd.Use = "create-space NAME"
	cmd.Short = `*Beta* Create an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an app space.

  Creates a new app space.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-space-operation command.

  Arguments:
    NAME: The name of the app space. The name must contain only lowercase
      alphanumeric characters and hyphens. It must be unique within the
      workspace. It can't start or end with a hyphen, and it can't be changed
      after the space is created.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSpaceJson, createSpaceReq.Space, &climodMapping, "apps/v1.Space")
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
		if !cmd.Flags().Changed("json") {
			createSpaceReq.Space.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createSpaceReq.Space.Name == nil {
			createSpaceReq.Space.Name = new(string)
		}

		wait, err := c.CreateSpace(ctx, createSpaceReq)
		if err != nil {
			return err
		}
		if createSpaceSkipWait {
			operation, err := c.GetSpaceOperation(ctx, appsv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		response, err := sdkgo.WaitOperation(ctx, "create-space", createSpaceTimeout, wait.Wait)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSpaceModularOverrides {
		fn(cmd, &createSpaceReq)
	}

	return cmd
}

// start create-update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createUpdateOverrides []func(
	*cobra.Command,
	*apps.AsyncUpdateAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createUpdateModularOverrides []func(
	*cobra.Command,
	*appsv1.AsyncUpdateAppRequest,
)

func newCreateUpdate() *cobra.Command {
	cmd := &cobra.Command{}

	var createUpdateReq apps.AsyncUpdateAppRequest
	var createUpdateJson flags.JsonFlag

	var createUpdateSkipWait bool
	var createUpdateTimeout time.Duration

	cmd.Flags().BoolVar(&createUpdateSkipWait, "no-wait", createUpdateSkipWait, `do not wait to reach SUCCEEDED state`)
	cmd.Flags().DurationVar(&createUpdateTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach SUCCEEDED state`)

	cmd.Flags().Var(&createUpdateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: app

	cmd.Use = "create-update APP_NAME UPDATE_MASK"
	cmd.Short = `Create an app update.`
	cmd.Long = `Create an app update.

  Creates an app update and starts the update process. The update process is
  asynchronous and the status of the update can be checked with the GetAppUpdate
  method.

  Arguments:
    APP_NAME: The name of the app to update.
    UPDATE_MASK: Comma-separated names of the app fields to update, such as description
      or resources. A field named in the mask but absent from app is
      cleared, except compute_size, which resets to MEDIUM. Sent in the
      request body together with app. Name custom_domains explicitly to
      update it; a * mask excludes it. Apps in a space can update
      description and, when supported by the space, resources.

      The field mask must be a single string, with multiple fields separated by
      commas (no spaces). The field path is relative to the resource object,
      using a dot (.) to navigate sub-fields (e.g., author.given_name).
      Specification of elements in sequence or map fields is not allowed, as
      only the entire collection field can be specified. Field names must
      exactly match the resource field names.

      A field mask of * indicates full replacement. It’s recommended to
      always explicitly list the fields being updated and avoid using *
      wildcards, as it can lead to unintended results if the API changes in the
      future.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only APP_NAME as positional arguments. Provide 'update_mask' in your JSON input")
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
			diags := createUpdateJson.Unmarshal(&createUpdateReq)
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
		createUpdateReq.AppName = args[0]
		if !cmd.Flags().Changed("json") {
			createUpdateReq.UpdateMask = args[1]
		}

		wait, err := w.Apps.CreateUpdate(ctx, createUpdateReq)
		if err != nil {
			return err
		}
		if createUpdateSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *apps.AppUpdate) {
			if i.Status == nil {
				return
			}
			status := i.Status.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.Status != nil {
				statusMessage = i.Status.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(createUpdateTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createUpdateOverrides {
		fn(cmd, &createUpdateReq)
	}

	return cmd
}

// start delete command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteOverrides []func(
	*cobra.Command,
	*apps.DeleteAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*appsv1.DeleteAppRequest,
)

func newDelete() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq apps.DeleteAppRequest

	cmd.Use = "delete NAME"
	cmd.Short = `Delete an app.`
	cmd.Long = `Delete an app.

  Deletes an app and the dedicated service principal created for it.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteReq.Name = args[0]

		response, err := w.Apps.Delete(ctx, deleteReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteOverrides {
		fn(cmd, &deleteReq)
	}

	return cmd
}

// start delete-app-thumbnail command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteAppThumbnailOverrides []func(
	*cobra.Command,
	*apps.DeleteAppThumbnailRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteAppThumbnailModularOverrides []func(
	*cobra.Command,
	*appsv1.DeleteAppThumbnailRequest,
)

func newDeleteAppThumbnail(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newDeleteAppThumbnailLegacy, newDeleteAppThumbnailModular)
}

func newDeleteAppThumbnailLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteAppThumbnailReq apps.DeleteAppThumbnailRequest

	cmd.Use = "delete-app-thumbnail NAME"
	cmd.Short = `Delete an app thumbnail.`
	cmd.Long = `Delete an app thumbnail.

  Deletes the thumbnail for an app. Requires the CAN MANAGE permission on the
  app.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteAppThumbnailReq.Name = args[0]

		err = w.Apps.DeleteAppThumbnail(ctx, deleteAppThumbnailReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteAppThumbnailOverrides {
		fn(cmd, &deleteAppThumbnailReq)
	}

	return cmd
}

func newDeleteAppThumbnailModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteAppThumbnailReq appsv1.DeleteAppThumbnailRequest

	cmd.Use = "delete-app-thumbnail NAME"
	cmd.Short = `Delete an app thumbnail.`
	cmd.Long = `Delete an app thumbnail.

  Deletes the thumbnail for an app. Requires the CAN MANAGE permission on the
  app.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		deleteAppThumbnailReq.Name = &args[0]

		err = c.DeleteAppThumbnail(ctx, deleteAppThumbnailReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteAppThumbnailModularOverrides {
		fn(cmd, &deleteAppThumbnailReq)
	}

	return cmd
}

// start delete-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSpaceOverrides []func(
	*cobra.Command,
	*apps.DeleteSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSpaceModularOverrides []func(
	*cobra.Command,
	*appsv1.DeleteSpaceRequest,
)

func newDeleteSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newDeleteSpaceLegacy, newDeleteSpaceModular)
}

func newDeleteSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSpaceReq apps.DeleteSpaceRequest

	var deleteSpaceSkipWait bool
	var deleteSpaceTimeout time.Duration

	cmd.Flags().BoolVar(&deleteSpaceSkipWait, "no-wait", deleteSpaceSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteSpaceTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-space NAME"
	cmd.Short = `*Beta* Delete an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an app space.

  Deletes the app space with the supplied name. Spaces are identified by name,
  not by id. The workspace's default space can't be deleted.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-space-operation command.

  Arguments:
    NAME: The name of the app space.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteSpaceReq.Name = args[0]

		// Determine which mode to execute based on flags.
		switch {
		case deleteSpaceSkipWait:
			wait, err := w.Apps.DeleteSpace(ctx, deleteSpaceReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Apps.GetSpaceOperation(ctx, apps.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Apps.DeleteSpace(ctx, deleteSpaceReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for delete-space to complete...")

			// Wait for completion.
			opts := api.WithTimeout(deleteSpaceTimeout)

			err = wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return nil
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSpaceOverrides {
		fn(cmd, &deleteSpaceReq)
	}

	return cmd
}

func newDeleteSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSpaceReq appsv1.DeleteSpaceRequest

	var deleteSpaceSkipWait bool
	var deleteSpaceTimeout time.Duration

	cmd.Flags().BoolVar(&deleteSpaceSkipWait, "no-wait", deleteSpaceSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&deleteSpaceTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Use = "delete-space NAME"
	cmd.Short = `*Beta* Delete an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an app space.

  Deletes the app space with the supplied name. Spaces are identified by name,
  not by id. The workspace's default space can't be deleted.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-space-operation command.

  Arguments:
    NAME: The name of the app space.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		deleteSpaceReq.Name = &args[0]

		wait, err := c.DeleteSpace(ctx, deleteSpaceReq)
		if err != nil {
			return err
		}
		if deleteSpaceSkipWait {
			operation, err := c.GetSpaceOperation(ctx, appsv1.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return sdkgo.RenderOperation(ctx, operation)
		}
		return sdkgo.WaitOperationDone(ctx, "delete-space", deleteSpaceTimeout, wait.Wait)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSpaceModularOverrides {
		fn(cmd, &deleteSpaceReq)
	}

	return cmd
}

// start deploy command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deployOverrides []func(
	*cobra.Command,
	*apps.CreateAppDeploymentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deployModularOverrides []func(
	*cobra.Command,
	*appsv1.CreateAppDeploymentRequest,
)

func newDeploy() *cobra.Command {
	cmd := &cobra.Command{}

	var deployReq apps.CreateAppDeploymentRequest
	deployReq.AppDeployment = apps.AppDeployment{}
	var deployJson flags.JsonFlag

	var deploySkipWait bool
	var deployTimeout time.Duration

	cmd.Flags().BoolVar(&deploySkipWait, "no-wait", deploySkipWait, `do not wait to reach SUCCEEDED state`)
	cmd.Flags().DurationVar(&deployTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach SUCCEEDED state`)

	cmd.Flags().Var(&deployJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: command
	// TODO: complex arg: deployment_artifacts
	cmd.Flags().StringVar(&deployReq.AppDeployment.DeploymentId, "deployment-id", deployReq.AppDeployment.DeploymentId, `The unique ID of the deployment.`)
	// TODO: array: env_vars
	// TODO: complex arg: git_source
	// TODO: complex arg: health_check
	cmd.Flags().Var(&deployReq.AppDeployment.Mode, "mode", `The mode in which the deployment manages the source code. Supported values: [AUTO_SYNC, SNAPSHOT]`)
	cmd.Flags().StringVar(&deployReq.AppDeployment.SourceCodePath, "source-code-path", deployReq.AppDeployment.SourceCodePath, `The workspace file system path of the source code used to create the app deployment.`)
	// TODO: complex arg: status

	cmd.Use = "deploy APP_NAME"
	cmd.Short = `Create an app deployment.`
	cmd.Long = `Create an app deployment.

  Creates an app deployment for the app with the supplied name. The call returns
  while the deployment is still IN_PROGRESS; poll the deployment until it
  reaches a terminal state. The request fails with RESOURCE_CONFLICT if another
  deployment of the same app is still pending and has not timed out.

  Arguments:
    APP_NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := deployJson.Unmarshal(&deployReq.AppDeployment)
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
		deployReq.AppName = args[0]

		wait, err := w.Apps.Deploy(ctx, deployReq)
		if err != nil {
			return err
		}
		if deploySkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *apps.AppDeployment) {
			if i.Status == nil {
				return
			}
			status := i.Status.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.Status != nil {
				statusMessage = i.Status.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(deployTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deployOverrides {
		fn(cmd, &deployReq)
	}

	return cmd
}

// start get command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOverrides []func(
	*cobra.Command,
	*apps.GetAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*appsv1.GetAppRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq apps.GetAppRequest

	cmd.Use = "get NAME"
	cmd.Short = `Get an app.`
	cmd.Long = `Get an app.

  Retrieves information for the app with the supplied name.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getReq.Name = args[0]

		response, err := w.Apps.Get(ctx, getReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getOverrides {
		fn(cmd, &getReq)
	}

	return cmd
}

func newGetModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq appsv1.GetAppRequest

	cmd.Use = "get NAME"
	cmd.Short = `Get an app.`
	cmd.Long = `Get an app.

  Retrieves information for the app with the supplied name.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getReq.Name = &args[0]

		response, err := c.GetApp(ctx, getReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModularOverrides {
		fn(cmd, &getReq)
	}

	return cmd
}

// start get-app-deployment-scan-finding command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAppDeploymentScanFindingOverrides []func(
	*cobra.Command,
	*apps.GetAppDeploymentScanFindingRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAppDeploymentScanFindingModularOverrides []func(
	*cobra.Command,
	*appsv1.GetAppDeploymentScanFindingRequest,
)

func newGetAppDeploymentScanFinding(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newGetAppDeploymentScanFindingLegacy, newGetAppDeploymentScanFindingModular)
}

func newGetAppDeploymentScanFindingLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getAppDeploymentScanFindingReq apps.GetAppDeploymentScanFindingRequest

	cmd.Use = "get-app-deployment-scan-finding NAME"
	cmd.Short = `*Beta* Get an app deployment scan finding.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an app deployment scan finding.

  Retrieves a single security scan finding for an app deployment.

  Arguments:
    NAME: The resource name of the finding, in the form
      apps/{app}/deployments/{deployment}/scanFindings/{finding_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getAppDeploymentScanFindingReq.Name = args[0]

		response, err := w.Apps.GetAppDeploymentScanFinding(ctx, getAppDeploymentScanFindingReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAppDeploymentScanFindingOverrides {
		fn(cmd, &getAppDeploymentScanFindingReq)
	}

	return cmd
}

func newGetAppDeploymentScanFindingModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getAppDeploymentScanFindingReq appsv1.GetAppDeploymentScanFindingRequest

	cmd.Use = "get-app-deployment-scan-finding NAME"
	cmd.Short = `*Beta* Get an app deployment scan finding.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an app deployment scan finding.

  Retrieves a single security scan finding for an app deployment.

  Arguments:
    NAME: The resource name of the finding, in the form
      apps/{app}/deployments/{deployment}/scanFindings/{finding_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getAppDeploymentScanFindingReq.Name = &args[0]

		response, err := c.GetAppDeploymentScanFinding(ctx, getAppDeploymentScanFindingReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAppDeploymentScanFindingModularOverrides {
		fn(cmd, &getAppDeploymentScanFindingReq)
	}

	return cmd
}

// start get-deployment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDeploymentOverrides []func(
	*cobra.Command,
	*apps.GetAppDeploymentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDeploymentModularOverrides []func(
	*cobra.Command,
	*appsv1.GetAppDeploymentRequest,
)

func newGetDeployment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newGetDeploymentLegacy, newGetDeploymentModular)
}

func newGetDeploymentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getDeploymentReq apps.GetAppDeploymentRequest

	cmd.Use = "get-deployment APP_NAME DEPLOYMENT_ID"
	cmd.Short = `Get an app deployment.`
	cmd.Long = `Get an app deployment.

  Retrieves information for the app deployment with the supplied name and
  deployment id.

  Arguments:
    APP_NAME: The name of the app.
    DEPLOYMENT_ID: The unique id of the deployment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getDeploymentReq.AppName = args[0]
		getDeploymentReq.DeploymentId = args[1]

		response, err := w.Apps.GetDeployment(ctx, getDeploymentReq)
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

func newGetDeploymentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getDeploymentReq appsv1.GetAppDeploymentRequest

	cmd.Use = "get-deployment APP_NAME DEPLOYMENT_ID"
	cmd.Short = `Get an app deployment.`
	cmd.Long = `Get an app deployment.

  Retrieves information for the app deployment with the supplied name and
  deployment id.

  Arguments:
    APP_NAME: The name of the app.
    DEPLOYMENT_ID: The unique id of the deployment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getDeploymentReq.AppName = &args[0]
		getDeploymentReq.DeploymentId = &args[1]

		response, err := c.GetAppDeployment(ctx, getDeploymentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDeploymentModularOverrides {
		fn(cmd, &getDeploymentReq)
	}

	return cmd
}

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*apps.GetAppPermissionLevelsRequest,
)

func newGetPermissionLevels() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq apps.GetAppPermissionLevelsRequest

	cmd.Use = "get-permission-levels APP_NAME"
	cmd.Short = `Get app permission levels.`
	cmd.Long = `Get app permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    APP_NAME: The app for which to get or manage permissions.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getPermissionLevelsReq.AppName = args[0]

		response, err := w.Apps.GetPermissionLevels(ctx, getPermissionLevelsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionLevelsOverrides {
		fn(cmd, &getPermissionLevelsReq)
	}

	return cmd
}

// start get-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionsOverrides []func(
	*cobra.Command,
	*apps.GetAppPermissionsRequest,
)

func newGetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq apps.GetAppPermissionsRequest

	cmd.Use = "get-permissions APP_NAME"
	cmd.Short = `Get app permissions.`
	cmd.Long = `Get app permissions.

  Gets the permissions of an app. Apps can inherit permissions from their root
  object.

  Arguments:
    APP_NAME: The app for which to get or manage permissions.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getPermissionsReq.AppName = args[0]

		response, err := w.Apps.GetPermissions(ctx, getPermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionsOverrides {
		fn(cmd, &getPermissionsReq)
	}

	return cmd
}

// start get-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceOverrides []func(
	*cobra.Command,
	*apps.GetSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceModularOverrides []func(
	*cobra.Command,
	*appsv1.GetSpaceRequest,
)

func newGetSpace(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newGetSpaceLegacy, newGetSpaceModular)
}

func newGetSpaceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSpaceReq apps.GetSpaceRequest

	cmd.Use = "get-space NAME"
	cmd.Short = `*Beta* Get an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an app space.

  Retrieves information for the app space with the supplied name. Spaces are
  identified by name, not by id.

  Arguments:
    NAME: The name of the app space.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getSpaceReq.Name = args[0]

		response, err := w.Apps.GetSpace(ctx, getSpaceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSpaceOverrides {
		fn(cmd, &getSpaceReq)
	}

	return cmd
}

func newGetSpaceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSpaceReq appsv1.GetSpaceRequest

	cmd.Use = "get-space NAME"
	cmd.Short = `*Beta* Get an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an app space.

  Retrieves information for the app space with the supplied name. Spaces are
  identified by name, not by id.

  Arguments:
    NAME: The name of the app space.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getSpaceReq.Name = &args[0]

		response, err := c.GetSpace(ctx, getSpaceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSpaceModularOverrides {
		fn(cmd, &getSpaceReq)
	}

	return cmd
}

// start get-space-operation command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceOperationOverrides []func(
	*cobra.Command,
	*apps.GetOperationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSpaceOperationModularOverrides []func(
	*cobra.Command,
	*appsv1.GetOperationRequest,
)

func newGetSpaceOperation(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newGetSpaceOperationLegacy, newGetSpaceOperationModular)
}

func newGetSpaceOperationLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSpaceOperationReq apps.GetOperationRequest

	cmd.Use = "get-space-operation NAME"
	cmd.Short = `*Beta* Get the status of an app space operation.`
	cmd.Long = `This command is in Beta and may change without notice.

Get the status of an app space operation.

  Gets the status of an app space update operation.

  Arguments:
    NAME: The name of the operation resource.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getSpaceOperationReq.Name = args[0]

		response, err := w.Apps.GetSpaceOperation(ctx, getSpaceOperationReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSpaceOperationOverrides {
		fn(cmd, &getSpaceOperationReq)
	}

	return cmd
}

func newGetSpaceOperationModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSpaceOperationReq appsv1.GetOperationRequest

	cmd.Use = "get-space-operation NAME"
	cmd.Short = `*Beta* Get the status of an app space operation.`
	cmd.Long = `This command is in Beta and may change without notice.

Get the status of an app space operation.

  Gets the status of an app space update operation.

  Arguments:
    NAME: The name of the operation resource.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getSpaceOperationReq.Name = &args[0]

		response, err := c.GetSpaceOperation(ctx, getSpaceOperationReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSpaceOperationModularOverrides {
		fn(cmd, &getSpaceOperationReq)
	}

	return cmd
}

// start get-update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getUpdateOverrides []func(
	*cobra.Command,
	*apps.GetAppUpdateRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getUpdateModularOverrides []func(
	*cobra.Command,
	*appsv1.GetAppUpdateRequest,
)

func newGetUpdate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newGetUpdateLegacy, newGetUpdateModular)
}

func newGetUpdateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getUpdateReq apps.GetAppUpdateRequest

	cmd.Use = "get-update APP_NAME"
	cmd.Short = `Get an app update.`
	cmd.Long = `Get an app update.

  Gets the status of an app update.

  Arguments:
    APP_NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getUpdateReq.AppName = args[0]

		response, err := w.Apps.GetUpdate(ctx, getUpdateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getUpdateOverrides {
		fn(cmd, &getUpdateReq)
	}

	return cmd
}

func newGetUpdateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getUpdateReq appsv1.GetAppUpdateRequest

	cmd.Use = "get-update APP_NAME"
	cmd.Short = `Get an app update.`
	cmd.Long = `Get an app update.

  Gets the status of an app update.

  Arguments:
    APP_NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		getUpdateReq.AppName = &args[0]

		response, err := c.GetAppUpdate(ctx, getUpdateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getUpdateModularOverrides {
		fn(cmd, &getUpdateReq)
	}

	return cmd
}

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*apps.ListAppsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*appsv1.ListAppsRequest,
)

func newList() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq apps.ListAppsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, `Upper bound for items returned.`)
	cmd.Flags().StringVar(&listReq.Space, "space", listReq.Space, `Filter apps by app space name.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list"
	cmd.Short = `List apps.`
	cmd.Long = `List apps.

  Lists all apps in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.Apps.List(ctx, listReq)
		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listOverrides {
		fn(cmd, &listReq)
	}

	return cmd
}

// start list-app-deployment-scan-findings command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAppDeploymentScanFindingsOverrides []func(
	*cobra.Command,
	*apps.ListAppDeploymentScanFindingsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAppDeploymentScanFindingsModularOverrides []func(
	*cobra.Command,
	*appsv1.ListAppDeploymentScanFindingsRequest,
)

func newListAppDeploymentScanFindings(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newListAppDeploymentScanFindingsLegacy, newListAppDeploymentScanFindingsModular)
}

func newListAppDeploymentScanFindingsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listAppDeploymentScanFindingsReq apps.ListAppDeploymentScanFindingsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listAppDeploymentScanFindingsLimit int

	cmd.Flags().IntVar(&listAppDeploymentScanFindingsReq.PageSize, "page-size", listAppDeploymentScanFindingsReq.PageSize, `Upper bound for the number of findings returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAppDeploymentScanFindingsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listAppDeploymentScanFindingsReq.PageToken, "page-token", listAppDeploymentScanFindingsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-app-deployment-scan-findings PARENT"
	cmd.Short = `*Beta* List app deployment scan findings.`
	cmd.Long = `This command is in Beta and may change without notice.

List app deployment scan findings.

  Lists the security scan findings for an app deployment.

  Arguments:
    PARENT: The parent deployment whose findings to list, in the form
      apps/{app}/deployments/{deployment}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listAppDeploymentScanFindingsReq.Parent = args[0]

		response := w.Apps.ListAppDeploymentScanFindings(ctx, listAppDeploymentScanFindingsReq)
		if listAppDeploymentScanFindingsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAppDeploymentScanFindingsLimit)
		}
		if listAppDeploymentScanFindingsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAppDeploymentScanFindingsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAppDeploymentScanFindingsOverrides {
		fn(cmd, &listAppDeploymentScanFindingsReq)
	}

	return cmd
}

func newListAppDeploymentScanFindingsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listAppDeploymentScanFindingsReq appsv1.ListAppDeploymentScanFindingsRequest
	var listAppDeploymentScanFindingsLimit int
	flags.PtrVar(cmd.Flags(), &listAppDeploymentScanFindingsReq.PageSize, "page-size", `Upper bound for the number of findings returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listAppDeploymentScanFindingsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listAppDeploymentScanFindingsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-app-deployment-scan-findings PARENT"
	cmd.Short = `*Beta* List app deployment scan findings.`
	cmd.Long = `This command is in Beta and may change without notice.

List app deployment scan findings.

  Lists the security scan findings for an app deployment.

  Arguments:
    PARENT: The parent deployment whose findings to list, in the form
      apps/{app}/deployments/{deployment}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		listAppDeploymentScanFindingsReq.Parent = &args[0]

		if listAppDeploymentScanFindingsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listAppDeploymentScanFindingsLimit)
		}
		if listAppDeploymentScanFindingsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listAppDeploymentScanFindingsLimit)
		}
		items := c.ListAppDeploymentScanFindingsIter(sdkgo.WithPaginationUserAgent(ctx), listAppDeploymentScanFindingsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAppDeploymentScanFindingsModularOverrides {
		fn(cmd, &listAppDeploymentScanFindingsReq)
	}

	return cmd
}

// start list-deployments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDeploymentsOverrides []func(
	*cobra.Command,
	*apps.ListAppDeploymentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDeploymentsModularOverrides []func(
	*cobra.Command,
	*appsv1.ListAppDeploymentsRequest,
)

func newListDeployments() *cobra.Command {
	cmd := &cobra.Command{}

	var listDeploymentsReq apps.ListAppDeploymentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDeploymentsLimit int

	cmd.Flags().IntVar(&listDeploymentsReq.PageSize, "page-size", listDeploymentsReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDeploymentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDeploymentsReq.PageToken, "page-token", listDeploymentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-deployments APP_NAME"
	cmd.Short = `List app deployments.`
	cmd.Long = `List app deployments.

  Lists all app deployments for the app with the supplied name. The history
  holds only the app's most recent deployments.

  Arguments:
    APP_NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listDeploymentsReq.AppName = args[0]

		response := w.Apps.ListDeployments(ctx, listDeploymentsReq)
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

// start list-spaces command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSpacesOverrides []func(
	*cobra.Command,
	*apps.ListSpacesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSpacesModularOverrides []func(
	*cobra.Command,
	*appsv1.ListSpacesRequest,
)

func newListSpaces(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newListSpacesLegacy, newListSpacesModular)
}

func newListSpacesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSpacesReq apps.ListSpacesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSpacesLimit int

	cmd.Flags().IntVar(&listSpacesReq.PageSize, "page-size", listSpacesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSpacesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSpacesReq.PageToken, "page-token", listSpacesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-spaces"
	cmd.Short = `*Beta* List app spaces.`
	cmd.Long = `This command is in Beta and may change without notice.

List app spaces.

  Lists all app spaces in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.Apps.ListSpaces(ctx, listSpacesReq)
		if listSpacesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSpacesLimit)
		}
		if listSpacesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSpacesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSpacesOverrides {
		fn(cmd, &listSpacesReq)
	}

	return cmd
}

func newListSpacesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSpacesReq appsv1.ListSpacesRequest
	var listSpacesLimit int
	flags.PtrVar(cmd.Flags(), &listSpacesReq.PageSize, "page-size", `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSpacesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSpacesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-spaces"
	cmd.Short = `*Beta* List app spaces.`
	cmd.Long = `This command is in Beta and may change without notice.

List app spaces.

  Lists all app spaces in the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}

		if listSpacesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSpacesLimit)
		}
		if listSpacesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSpacesLimit)
		}
		items := c.ListSpacesIter(sdkgo.WithPaginationUserAgent(ctx), listSpacesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSpacesModularOverrides {
		fn(cmd, &listSpacesReq)
	}

	return cmd
}

// start rollback command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var rollbackOverrides []func(
	*cobra.Command,
	*apps.RollbackAppDeploymentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var rollbackModularOverrides []func(
	*cobra.Command,
	*appsv1.RollbackAppDeploymentRequest,
)

func newRollback() *cobra.Command {
	cmd := &cobra.Command{}

	var rollbackReq apps.RollbackAppDeploymentRequest
	var rollbackJson flags.JsonFlag

	var rollbackSkipWait bool
	var rollbackTimeout time.Duration

	cmd.Flags().BoolVar(&rollbackSkipWait, "no-wait", rollbackSkipWait, `do not wait to reach SUCCEEDED state`)
	cmd.Flags().DurationVar(&rollbackTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach SUCCEEDED state`)

	cmd.Flags().Var(&rollbackJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "rollback NAME DEPLOYMENT_ID"
	cmd.Short = `Roll back an app to a previous deployment.`
	cmd.Long = `Roll back an app to a previous deployment.

  Rolls back an app to a previously succeeded deployment. For scalable/container
  apps this relaunches the image the target deployment already built, skipping
  the source download and build phases, so a rollback is significantly faster
  than a fresh deployment.

  Arguments:
    NAME: The name of the app to roll back.
    DEPLOYMENT_ID: The id of the succeeded deployment to roll back to.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'deployment_id' in your JSON input")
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
			diags := rollbackJson.Unmarshal(&rollbackReq)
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
		rollbackReq.Name = args[0]
		if !cmd.Flags().Changed("json") {
			rollbackReq.DeploymentId = args[1]
		}

		wait, err := w.Apps.Rollback(ctx, rollbackReq)
		if err != nil {
			return err
		}
		if rollbackSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *apps.AppDeployment) {
			if i.Status == nil {
				return
			}
			status := i.Status.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.Status != nil {
				statusMessage = i.Status.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(rollbackTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range rollbackOverrides {
		fn(cmd, &rollbackReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*apps.AppPermissionsRequest,
)

func newSetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq apps.AppPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions APP_NAME"
	cmd.Short = `Set app permissions.`
	cmd.Long = `Set app permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    APP_NAME: The app for which to get or manage permissions.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := setPermissionsJson.Unmarshal(&setPermissionsReq)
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
		setPermissionsReq.AppName = args[0]

		response, err := w.Apps.SetPermissions(ctx, setPermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setPermissionsOverrides {
		fn(cmd, &setPermissionsReq)
	}

	return cmd
}

// start start command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startOverrides []func(
	*cobra.Command,
	*apps.StartAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startModularOverrides []func(
	*cobra.Command,
	*appsv1.StartAppRequest,
)

func newStart() *cobra.Command {
	cmd := &cobra.Command{}

	var startReq apps.StartAppRequest

	var startSkipWait bool
	var startTimeout time.Duration

	cmd.Flags().BoolVar(&startSkipWait, "no-wait", startSkipWait, `do not wait to reach ACTIVE state`)
	cmd.Flags().DurationVar(&startTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach ACTIVE state`)

	cmd.Use = "start NAME"
	cmd.Short = `Start an app.`
	cmd.Long = `Start an app.

  Start the last active deployment of the app in the workspace.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		startReq.Name = args[0]

		wait, err := w.Apps.Start(ctx, startReq)
		if err != nil {
			return err
		}
		if startSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *apps.App) {
			if i.ComputeStatus == nil {
				return
			}
			status := i.ComputeStatus.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.ComputeStatus != nil {
				statusMessage = i.ComputeStatus.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(startTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startOverrides {
		fn(cmd, &startReq)
	}

	return cmd
}

// start stop command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var stopOverrides []func(
	*cobra.Command,
	*apps.StopAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var stopModularOverrides []func(
	*cobra.Command,
	*appsv1.StopAppRequest,
)

func newStop() *cobra.Command {
	cmd := &cobra.Command{}

	var stopReq apps.StopAppRequest

	var stopSkipWait bool
	var stopTimeout time.Duration

	cmd.Flags().BoolVar(&stopSkipWait, "no-wait", stopSkipWait, `do not wait to reach STOPPED state`)
	cmd.Flags().DurationVar(&stopTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach STOPPED state`)

	cmd.Use = "stop NAME"
	cmd.Short = `Stop an app.`
	cmd.Long = `Stop an app.

  Stops the active deployment of the app in the workspace.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		stopReq.Name = args[0]

		wait, err := w.Apps.Stop(ctx, stopReq)
		if err != nil {
			return err
		}
		if stopSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *apps.App) {
			if i.ComputeStatus == nil {
				return
			}
			status := i.ComputeStatus.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			if i.ComputeStatus != nil {
				statusMessage = i.ComputeStatus.Message
			}
			sp.Update(statusMessage)
		}).GetWithTimeout(stopTimeout)
		sp.Close()
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, info)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range stopOverrides {
		fn(cmd, &stopReq)
	}

	return cmd
}

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*apps.UpdateAppRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*appsv1.UpdateAppRequest,
)

func newUpdate() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq apps.UpdateAppRequest
	updateReq.App = apps.App{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: active_deployment
	// TODO: complex arg: app_status
	cmd.Flags().StringVar(&updateReq.App.BudgetPolicyId, "budget-policy-id", updateReq.App.BudgetPolicyId, `ID of the serverless budget policy that the app's compute usage is attributed to.`)
	cmd.Flags().IntVar(&updateReq.App.ComputeMaxInstances, "compute-max-instances", updateReq.App.ComputeMaxInstances, `Maximum number of app instances the app is configured to run.`)
	cmd.Flags().IntVar(&updateReq.App.ComputeMinInstances, "compute-min-instances", updateReq.App.ComputeMinInstances, `Minimum number of app instances the app is configured to run.`)
	cmd.Flags().Var(&updateReq.App.ComputeSize, "compute-size", `Size of the compute instances the app runs on. Supported values: [LARGE, MEDIUM, XLARGE]`)
	// TODO: complex arg: compute_status
	cmd.Flags().Var(&updateReq.App.ComputeType, "compute-type", `The kind of compute the app asks for. Supported values: [LIQUID, PROVISIONED]`)
	// TODO: complex arg: default_git_source
	cmd.Flags().StringVar(&updateReq.App.Description, "description", updateReq.App.Description, `The description of the app.`)
	// TODO: array: effective_resources
	// TODO: array: effective_user_api_scopes
	cmd.Flags().BoolVar(&updateReq.App.ForwardUserAccessToken, "forward-user-access-token", updateReq.App.ForwardUserAccessToken, `Forward the user's access token to the app.`)
	// TODO: complex arg: git_repository
	// TODO: complex arg: git_source
	// TODO: complex arg: pending_deployment
	// TODO: array: resources
	cmd.Flags().StringVar(&updateReq.App.SourceCodePath, "source-code-path", updateReq.App.SourceCodePath, `Workspace file system path of the app source code.`)
	cmd.Flags().StringVar(&updateReq.App.Space, "space", updateReq.App.Space, `Name of the space this app belongs to.`)
	// TODO: array: telemetry_export_destinations
	cmd.Flags().StringVar(&updateReq.App.UsagePolicyId, "usage-policy-id", updateReq.App.UsagePolicyId, `ID of the usage policy that the app's compute usage is attributed to.`)
	// TODO: array: user_api_scopes

	cmd.Use = "update NAME"
	cmd.Short = `Update an app.`
	cmd.Long = `Update an app.

  Updates the app with the supplied name. Omitted description, resources,
  user_api_scopes, telemetry_export_destinations, and git_repository are
  cleared. Include their current values to preserve them. Clearing
  git_repository also resets the default git source and source code path, and
  the request is rejected when git-backed apps are enforced for the workspace.
  Omission behavior for other fields is field-specific. For partial updates, use
  the Create an app update API (POST /api/2.0/apps/{app_name}/update) with an
  explicit update_mask.

  Arguments:
    NAME: The name of the app. The name must contain only lowercase alphanumeric
      characters and hyphens. It must be unique within the workspace.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateJson.Unmarshal(&updateReq.App)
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
		updateReq.Name = args[0]

		response, err := w.Apps.Update(ctx, updateReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateOverrides {
		fn(cmd, &updateReq)
	}

	return cmd
}

// start update-app-deployment-scan-finding command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAppDeploymentScanFindingOverrides []func(
	*cobra.Command,
	*apps.UpdateAppDeploymentScanFindingRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAppDeploymentScanFindingModularOverrides []func(
	*cobra.Command,
	*appsv1.UpdateAppDeploymentScanFindingRequest,
)

func newUpdateAppDeploymentScanFinding() *cobra.Command {
	cmd := &cobra.Command{}

	var updateAppDeploymentScanFindingReq apps.UpdateAppDeploymentScanFindingRequest
	updateAppDeploymentScanFindingReq.AppDeploymentScanFinding = apps.AppDeploymentScanFinding{}
	var updateAppDeploymentScanFindingJson flags.JsonFlag

	cmd.Flags().Var(&updateAppDeploymentScanFindingJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: aliases
	cmd.Flags().Var(&updateAppDeploymentScanFindingReq.AppDeploymentScanFinding.Status, "status", `The triage status of the finding. Supported values: [SCAN_FINDING_STATUS_IGNORED, SCAN_FINDING_STATUS_IN_PROGRESS, SCAN_FINDING_STATUS_RESOLVED]`)

	cmd.Use = "update-app-deployment-scan-finding NAME UPDATE_MASK"
	cmd.Short = `*Beta* Update an app deployment scan finding.`
	cmd.Long = `This command is in Beta and may change without notice.

Update an app deployment scan finding.

  Updates the triage status (resolved / ignored / in-progress) of a single scan
  finding.

  Arguments:
    NAME: The resource name of the finding, in the form
      apps/{app}/deployments/{deployment}/scanFindings/{finding_id}.
    UPDATE_MASK: The fields to update. Must be exactly status, the only updatable field
      on a scan finding.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateAppDeploymentScanFindingJson.Unmarshal(&updateAppDeploymentScanFindingReq.AppDeploymentScanFinding)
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
		updateAppDeploymentScanFindingReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateAppDeploymentScanFindingReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.Apps.UpdateAppDeploymentScanFinding(ctx, updateAppDeploymentScanFindingReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateAppDeploymentScanFindingOverrides {
		fn(cmd, &updateAppDeploymentScanFindingReq)
	}

	return cmd
}

// start update-app-thumbnail command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAppThumbnailOverrides []func(
	*cobra.Command,
	*apps.UpdateAppThumbnailRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateAppThumbnailModularOverrides []func(
	*cobra.Command,
	*appsv1.UpdateAppThumbnailRequest,
)

func newUpdateAppThumbnail(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "apps", newUpdateAppThumbnailLegacy, newUpdateAppThumbnailModular)
}

func newUpdateAppThumbnailLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateAppThumbnailReq apps.UpdateAppThumbnailRequest
	var updateAppThumbnailJson flags.JsonFlag

	cmd.Flags().Var(&updateAppThumbnailJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: app_thumbnail

	cmd.Use = "update-app-thumbnail NAME"
	cmd.Short = `Update an app thumbnail.`
	cmd.Long = `Update an app thumbnail.

  Sets or replaces the thumbnail for an app. Requires the CAN MANAGE permission
  on the app. The response is an empty object and does not include the stored
  image.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateAppThumbnailJson.Unmarshal(&updateAppThumbnailReq)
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
		updateAppThumbnailReq.Name = args[0]

		response, err := w.Apps.UpdateAppThumbnail(ctx, updateAppThumbnailReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateAppThumbnailOverrides {
		fn(cmd, &updateAppThumbnailReq)
	}

	return cmd
}

func newUpdateAppThumbnailModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateAppThumbnailReq appsv1.UpdateAppThumbnailRequest
	var updateAppThumbnailJson flags.JsonFlag

	cmd.Flags().Var(&updateAppThumbnailJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-app-thumbnail NAME"
	cmd.Short = `Update an app thumbnail.`
	cmd.Long = `Update an app thumbnail.

  Sets or replaces the thumbnail for an app. Requires the CAN MANAGE permission
  on the app. The response is an empty object and does not include the stored
  image.

  Arguments:
    NAME: The name of the app.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, appsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateAppThumbnailJson, &updateAppThumbnailReq, &climodMapping, "apps/v1.UpdateAppThumbnailRequest")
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
		updateAppThumbnailReq.Name = &args[0]

		response, err := c.UpdateAppThumbnail(ctx, updateAppThumbnailReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateAppThumbnailModularOverrides {
		fn(cmd, &updateAppThumbnailReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*apps.AppPermissionsRequest,
)

func newUpdatePermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq apps.AppPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions APP_NAME"
	cmd.Short = `Update app permissions.`
	cmd.Long = `Update app permissions.

  Updates the permissions on an app. Apps can inherit permissions from their
  root object.

  Arguments:
    APP_NAME: The app for which to get or manage permissions.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updatePermissionsJson.Unmarshal(&updatePermissionsReq)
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
		updatePermissionsReq.AppName = args[0]

		response, err := w.Apps.UpdatePermissions(ctx, updatePermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePermissionsOverrides {
		fn(cmd, &updatePermissionsReq)
	}

	return cmd
}

// start update-space command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSpaceOverrides []func(
	*cobra.Command,
	*apps.UpdateSpaceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSpaceModularOverrides []func(
	*cobra.Command,
	*appsv1.UpdateSpaceRequest,
)

func newUpdateSpace() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSpaceReq apps.UpdateSpaceRequest
	updateSpaceReq.Space = apps.Space{}
	var updateSpaceJson flags.JsonFlag

	var updateSpaceSkipWait bool
	var updateSpaceTimeout time.Duration

	cmd.Flags().BoolVar(&updateSpaceSkipWait, "no-wait", updateSpaceSkipWait, `do not wait to reach DONE state`)
	cmd.Flags().DurationVar(&updateSpaceTimeout, "timeout", 0, `maximum amount of time to reach DONE state`)

	cmd.Flags().Var(&updateSpaceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSpaceReq.Space.AssumeGroupId, "assume-group-id", updateSpaceReq.Space.AssumeGroupId, `The group whose permissions users assume via Role Authorization for apps in this space.`)
	cmd.Flags().StringVar(&updateSpaceReq.Space.Description, "description", updateSpaceReq.Space.Description, `The description of the app space.`)
	// TODO: array: effective_user_api_scopes
	// TODO: array: resources
	// TODO: complex arg: status
	cmd.Flags().StringVar(&updateSpaceReq.Space.UsagePolicyId, "usage-policy-id", updateSpaceReq.Space.UsagePolicyId, `The usage policy ID for managing cost at the space level.`)
	// TODO: array: user_api_scopes

	cmd.Use = "update-space NAME UPDATE_MASK"
	cmd.Short = `*Beta* Update an app space.`
	cmd.Long = `This command is in Beta and may change without notice.

Update an app space.

  Updates the app space with the supplied name. Spaces are identified by name,
  not by id. The workspace's default space can't be updated. The update process
  is asynchronous and the status of the update can be checked with the
  GetSpaceOperation method.

  This is a long-running operation. By default, the command waits for the
  operation to complete. Use --no-wait to return immediately with the raw
  operation details. The operation's 'name' field can then be used to poll for
  completion using the get-space-operation command.

  Arguments:
    NAME: The name of the app space. The name must contain only lowercase
      alphanumeric characters and hyphens. It must be unique within the
      workspace. It can't start or end with a hyphen, and it can't be changed
      after the space is created.
    UPDATE_MASK: Comma-separated names of the space fields to update, such as
      description or resources. A field named in the mask but absent from
      space is cleared. Sent as a query parameter, not in the space body.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateSpaceJson.Unmarshal(&updateSpaceReq.Space)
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
		updateSpaceReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSpaceReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		// Determine which mode to execute based on flags.
		switch {
		case updateSpaceSkipWait:
			wait, err := w.Apps.UpdateSpace(ctx, updateSpaceReq)
			if err != nil {
				return err
			}

			// Return operation immediately without waiting.
			operation, err := w.Apps.GetSpaceOperation(ctx, apps.GetOperationRequest{
				Name: wait.Name(),
			})
			if err != nil {
				return err
			}
			return cmdio.Render(ctx, operation)

		default:
			wait, err := w.Apps.UpdateSpace(ctx, updateSpaceReq)
			if err != nil {
				return err
			}

			// Show spinner while waiting for completion.
			sp := cmdio.NewSpinner(ctx)
			sp.Update("Waiting for update-space to complete...")

			// Wait for completion.
			opts := api.WithTimeout(updateSpaceTimeout)
			response, err := wait.Wait(ctx, opts)
			if err != nil {
				return err
			}
			sp.Close()
			return cmdio.Render(ctx, response)
		}
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSpaceOverrides {
		fn(cmd, &updateSpaceReq)
	}

	return cmd
}

// end service Apps

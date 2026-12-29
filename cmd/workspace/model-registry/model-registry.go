// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package model_registry

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/ml"
	modelregistry "github.com/databricks/sdk-go/modelregistry/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "model-registry",
	Short:   `Note: This API reference documents APIs for the Workspace Model Registry.`,
	GroupID: "ml",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Note: This API reference documents APIs for the Workspace Model Registry.
  Databricks recommends using [Models in Unity
  Catalog](/api/workspace/registeredmodels) instead. Models in Unity Catalog
  provides centralized model governance, cross-workspace access, lineage, and
  deployment. Workspace Model Registry will be deprecated in the future.

  The Workspace Model Registry is a centralized model repository and a UI and
  set of APIs that enable you to manage the full lifecycle of MLflow Models.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newApproveTransitionRequest(ctx))
	cmd.AddCommand(newCreateComment(ctx))
	cmd.AddCommand(newCreateModel(ctx))
	cmd.AddCommand(newCreateModelVersion(ctx))
	cmd.AddCommand(newCreateTransitionRequest(ctx))
	cmd.AddCommand(newCreateWebhook(ctx))
	cmd.AddCommand(newDeleteComment(ctx))
	cmd.AddCommand(newDeleteModel(ctx))
	cmd.AddCommand(newDeleteModelTag(ctx))
	cmd.AddCommand(newDeleteModelVersion(ctx))
	cmd.AddCommand(newDeleteModelVersionTag(ctx))
	cmd.AddCommand(newDeleteTransitionRequest(ctx))
	cmd.AddCommand(newDeleteWebhook(ctx))
	cmd.AddCommand(newGetLatestVersions(ctx))
	cmd.AddCommand(newGetModel(ctx))
	cmd.AddCommand(newGetModelVersion(ctx))
	cmd.AddCommand(newGetModelVersionDownloadUri(ctx))
	cmd.AddCommand(newGetPermissionLevels())
	cmd.AddCommand(newGetPermissions())
	cmd.AddCommand(newListModels(ctx))
	cmd.AddCommand(newListTransitionRequests(ctx))
	cmd.AddCommand(newListWebhooks(ctx))
	cmd.AddCommand(newRejectTransitionRequest(ctx))
	cmd.AddCommand(newRenameModel(ctx))
	cmd.AddCommand(newSearchModelVersions(ctx))
	cmd.AddCommand(newSearchModels(ctx))
	cmd.AddCommand(newSetModelTag(ctx))
	cmd.AddCommand(newSetModelVersionTag(ctx))
	cmd.AddCommand(newSetPermissions())
	cmd.AddCommand(newTestRegistryWebhook(ctx))
	cmd.AddCommand(newTransitionStage(ctx))
	cmd.AddCommand(newUpdateComment(ctx))
	cmd.AddCommand(newUpdateModel(ctx))
	cmd.AddCommand(newUpdateModelVersion(ctx))
	cmd.AddCommand(newUpdatePermissions())
	cmd.AddCommand(newUpdateWebhook(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start approve-transition-request command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var approveTransitionRequestOverrides []func(
	*cobra.Command,
	*ml.ApproveTransitionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var approveTransitionRequestModularOverrides []func(
	*cobra.Command,
	*modelregistry.ApproveTransitionRequest,
)

func newApproveTransitionRequest(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newApproveTransitionRequestLegacy, newApproveTransitionRequestModular)
}

func newApproveTransitionRequestLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var approveTransitionRequestReq ml.ApproveTransitionRequest
	var approveTransitionRequestJson flags.JsonFlag

	cmd.Flags().Var(&approveTransitionRequestJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&approveTransitionRequestReq.Comment, "comment", approveTransitionRequestReq.Comment, `User-provided comment on the action.`)

	cmd.Use = "approve-transition-request NAME VERSION STAGE ARCHIVE_EXISTING_VERSIONS"
	cmd.Short = `Approve transition request.`
	cmd.Long = `Approve transition request.

  Approves a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.
    ARCHIVE_EXISTING_VERSIONS: Specifies whether to archive all current model versions in the target
      stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage', 'archive_existing_versions' in your JSON input")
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
			diags := approveTransitionRequestJson.Unmarshal(&approveTransitionRequestReq)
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
			approveTransitionRequestReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			approveTransitionRequestReq.Version = args[1]
		}
		if !cmd.Flags().Changed("json") {
			approveTransitionRequestReq.Stage = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &approveTransitionRequestReq.ArchiveExistingVersions)
			if err != nil {
				return fmt.Errorf("invalid ARCHIVE_EXISTING_VERSIONS: %s", args[3])
			}

		}

		response, err := w.ModelRegistry.ApproveTransitionRequest(ctx, approveTransitionRequestReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range approveTransitionRequestOverrides {
		fn(cmd, &approveTransitionRequestReq)
	}

	return cmd
}

func newApproveTransitionRequestModular() *cobra.Command {
	cmd := &cobra.Command{}

	var approveTransitionRequestReq modelregistry.ApproveTransitionRequest
	var approveTransitionRequestJson flags.JsonFlag

	cmd.Flags().Var(&approveTransitionRequestJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &approveTransitionRequestReq.Comment, "comment", `User-provided comment on the action.`)

	cmd.Use = "approve-transition-request NAME VERSION STAGE ARCHIVE_EXISTING_VERSIONS"
	cmd.Short = `Approve transition request.`
	cmd.Long = `Approve transition request.

  Approves a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.
    ARCHIVE_EXISTING_VERSIONS: Specifies whether to archive all current model versions in the target
      stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage', 'archive_existing_versions' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&approveTransitionRequestJson, &approveTransitionRequestReq, &climodMapping, "modelregistry/v1.ApproveTransitionRequest")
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
			approveTransitionRequestReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			approveTransitionRequestReq.Version = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			approveTransitionRequestReq.Stage = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			var archiveExistingVersionsArg bool
			_, err = fmt.Sscan(args[3], &archiveExistingVersionsArg)
			if err != nil {
				return fmt.Errorf("invalid ARCHIVE_EXISTING_VERSIONS: %s", args[3])
			}
			approveTransitionRequestReq.ArchiveExistingVersions = &archiveExistingVersionsArg
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if approveTransitionRequestReq.ArchiveExistingVersions == nil {
			approveTransitionRequestReq.ArchiveExistingVersions = new(bool)
		}
		if approveTransitionRequestReq.Name == nil {
			approveTransitionRequestReq.Name = new(string)
		}
		if approveTransitionRequestReq.Stage == nil {
			approveTransitionRequestReq.Stage = new(string)
		}
		if approveTransitionRequestReq.Version == nil {
			approveTransitionRequestReq.Version = new(string)
		}

		response, err := c.ApproveTransitionRequest(ctx, approveTransitionRequestReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range approveTransitionRequestModularOverrides {
		fn(cmd, &approveTransitionRequestReq)
	}

	return cmd
}

// start create-comment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCommentOverrides []func(
	*cobra.Command,
	*ml.CreateComment,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCommentModularOverrides []func(
	*cobra.Command,
	*modelregistry.CreateCommentRequest,
)

func newCreateComment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newCreateCommentLegacy, newCreateCommentModular)
}

func newCreateCommentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCommentReq ml.CreateComment
	var createCommentJson flags.JsonFlag

	cmd.Flags().Var(&createCommentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-comment NAME VERSION COMMENT"
	cmd.Short = `Post a comment.`
	cmd.Long = `Post a comment.

  Posts a comment on a model version. A comment can be submitted either by a
  user or programmatically to display relevant information about the model. For
  example, test results or deployment errors.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    COMMENT: User-provided comment on the action.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'comment' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createCommentJson.Unmarshal(&createCommentReq)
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
			createCommentReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createCommentReq.Version = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createCommentReq.Comment = args[2]
		}

		response, err := w.ModelRegistry.CreateComment(ctx, createCommentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCommentOverrides {
		fn(cmd, &createCommentReq)
	}

	return cmd
}

func newCreateCommentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCommentReq modelregistry.CreateCommentRequest
	var createCommentJson flags.JsonFlag

	cmd.Flags().Var(&createCommentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-comment NAME VERSION COMMENT"
	cmd.Short = `Post a comment.`
	cmd.Long = `Post a comment.

  Posts a comment on a model version. A comment can be submitted either by a
  user or programmatically to display relevant information about the model. For
  example, test results or deployment errors.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    COMMENT: User-provided comment on the action.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'comment' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCommentJson, &createCommentReq, &climodMapping, "modelregistry/v1.CreateCommentRequest")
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
			createCommentReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createCommentReq.Version = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createCommentReq.Comment = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createCommentReq.Comment == nil {
			createCommentReq.Comment = new(string)
		}
		if createCommentReq.Name == nil {
			createCommentReq.Name = new(string)
		}
		if createCommentReq.Version == nil {
			createCommentReq.Version = new(string)
		}

		response, err := c.CreateComment(ctx, createCommentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCommentModularOverrides {
		fn(cmd, &createCommentReq)
	}

	return cmd
}

// start create-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModelOverrides []func(
	*cobra.Command,
	*ml.CreateModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModelModularOverrides []func(
	*cobra.Command,
	*modelregistry.CreateRegisteredModelRequest,
)

func newCreateModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newCreateModelLegacy, newCreateModelModular)
}

func newCreateModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createModelReq ml.CreateModelRequest
	var createModelJson flags.JsonFlag

	cmd.Flags().Var(&createModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createModelReq.Description, "description", createModelReq.Description, `Optional description for registered model.`)
	// TODO: array: tags

	cmd.Use = "create-model NAME"
	cmd.Short = `Create a model.`
	cmd.Long = `Create a model.

  Creates a new registered model with the name specified in the request body.
  Throws RESOURCE_ALREADY_EXISTS if a registered model with the given name
  exists.

  Arguments:
    NAME: Register models under this name`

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
			diags := createModelJson.Unmarshal(&createModelReq)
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
			createModelReq.Name = args[0]
		}

		response, err := w.ModelRegistry.CreateModel(ctx, createModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createModelOverrides {
		fn(cmd, &createModelReq)
	}

	return cmd
}

func newCreateModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createModelReq modelregistry.CreateRegisteredModelRequest
	var createModelJson flags.JsonFlag

	cmd.Flags().Var(&createModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createModelReq.Description, "description", `Optional description for registered model.`)

	cmd.Use = "create-model NAME"
	cmd.Short = `Create a model.`
	cmd.Long = `Create a model.

  Creates a new registered model with the name specified in the request body.
  Throws RESOURCE_ALREADY_EXISTS if a registered model with the given name
  exists.

  Arguments:
    NAME: Register models under this name`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createModelJson, &createModelReq, &climodMapping, "modelregistry/v1.CreateRegisteredModelRequest")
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
			createModelReq.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createModelReq.Name == nil {
			createModelReq.Name = new(string)
		}

		response, err := c.CreateRegisteredModel(ctx, createModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createModelModularOverrides {
		fn(cmd, &createModelReq)
	}

	return cmd
}

// start create-model-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModelVersionOverrides []func(
	*cobra.Command,
	*ml.CreateModelVersionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModelVersionModularOverrides []func(
	*cobra.Command,
	*modelregistry.CreateModelVersionRequest,
)

func newCreateModelVersion(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newCreateModelVersionLegacy, newCreateModelVersionModular)
}

func newCreateModelVersionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createModelVersionReq ml.CreateModelVersionRequest
	var createModelVersionJson flags.JsonFlag

	cmd.Flags().Var(&createModelVersionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createModelVersionReq.Description, "description", createModelVersionReq.Description, `Description of the model version.`)
	cmd.Flags().StringVar(&createModelVersionReq.RunId, "run-id", createModelVersionReq.RunId, `ID of the MLflow run that produced the model artifacts, if source comes from a run in the MLflow tracking server.`)
	cmd.Flags().StringVar(&createModelVersionReq.RunLink, "run-link", createModelVersionReq.RunLink, `MLflow run link - this is the exact link of the run that generated this model version, potentially hosted at another instance of MLflow.`)
	// TODO: array: tags

	cmd.Use = "create-model-version NAME SOURCE"
	cmd.Short = `Create a model version.`
	cmd.Long = `Create a model version.

  Creates a model version.

  Arguments:
    NAME: Name of the existing registered model to create the version under.
    SOURCE: URI of the model artifacts to register, such as the artifact path of an
      MLflow run or a models:/<model_name>/<version> URI of an existing
      READY model version. The registry copies the artifacts asynchronously,
      so the new version starts in PENDING_REGISTRATION status.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'source' in your JSON input")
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
			diags := createModelVersionJson.Unmarshal(&createModelVersionReq)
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
			createModelVersionReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createModelVersionReq.Source = args[1]
		}

		response, err := w.ModelRegistry.CreateModelVersion(ctx, createModelVersionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createModelVersionOverrides {
		fn(cmd, &createModelVersionReq)
	}

	return cmd
}

func newCreateModelVersionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createModelVersionReq modelregistry.CreateModelVersionRequest
	var createModelVersionJson flags.JsonFlag

	cmd.Flags().Var(&createModelVersionJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createModelVersionReq.Description, "description", `Description of the model version.`)
	flags.PtrVar(cmd.Flags(), &createModelVersionReq.RunId, "run-id", `ID of the MLflow run that produced the model artifacts, if source comes from a run in the MLflow tracking server.`)
	flags.PtrVar(cmd.Flags(), &createModelVersionReq.RunLink, "run-link", `MLflow run link - this is the exact link of the run that generated this model version, potentially hosted at another instance of MLflow.`)

	cmd.Use = "create-model-version NAME SOURCE"
	cmd.Short = `Create a model version.`
	cmd.Long = `Create a model version.

  Creates a model version.

  Arguments:
    NAME: Name of the existing registered model to create the version under.
    SOURCE: URI of the model artifacts to register, such as the artifact path of an
      MLflow run or a models:/<model_name>/<version> URI of an existing
      READY model version. The registry copies the artifacts asynchronously,
      so the new version starts in PENDING_REGISTRATION status.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'source' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createModelVersionJson, &createModelVersionReq, &climodMapping, "modelregistry/v1.CreateModelVersionRequest")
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
			createModelVersionReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createModelVersionReq.Source = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createModelVersionReq.Name == nil {
			createModelVersionReq.Name = new(string)
		}
		if createModelVersionReq.Source == nil {
			createModelVersionReq.Source = new(string)
		}

		response, err := c.CreateModelVersion(ctx, createModelVersionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createModelVersionModularOverrides {
		fn(cmd, &createModelVersionReq)
	}

	return cmd
}

// start create-transition-request command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createTransitionRequestOverrides []func(
	*cobra.Command,
	*ml.CreateTransitionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createTransitionRequestModularOverrides []func(
	*cobra.Command,
	*modelregistry.CreateTransitionRequest,
)

func newCreateTransitionRequest(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newCreateTransitionRequestLegacy, newCreateTransitionRequestModular)
}

func newCreateTransitionRequestLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createTransitionRequestReq ml.CreateTransitionRequest
	var createTransitionRequestJson flags.JsonFlag

	cmd.Flags().Var(&createTransitionRequestJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createTransitionRequestReq.Comment, "comment", createTransitionRequestReq.Comment, `User-provided comment on the action.`)

	cmd.Use = "create-transition-request NAME VERSION STAGE"
	cmd.Short = `Make a transition request.`
	cmd.Long = `Make a transition request.

  Creates a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createTransitionRequestJson.Unmarshal(&createTransitionRequestReq)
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
			createTransitionRequestReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createTransitionRequestReq.Version = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createTransitionRequestReq.Stage = args[2]
		}

		response, err := w.ModelRegistry.CreateTransitionRequest(ctx, createTransitionRequestReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createTransitionRequestOverrides {
		fn(cmd, &createTransitionRequestReq)
	}

	return cmd
}

func newCreateTransitionRequestModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createTransitionRequestReq modelregistry.CreateTransitionRequest
	var createTransitionRequestJson flags.JsonFlag

	cmd.Flags().Var(&createTransitionRequestJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createTransitionRequestReq.Comment, "comment", `User-provided comment on the action.`)

	cmd.Use = "create-transition-request NAME VERSION STAGE"
	cmd.Short = `Make a transition request.`
	cmd.Long = `Make a transition request.

  Creates a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createTransitionRequestJson, &createTransitionRequestReq, &climodMapping, "modelregistry/v1.CreateTransitionRequest")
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
			createTransitionRequestReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createTransitionRequestReq.Version = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createTransitionRequestReq.Stage = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createTransitionRequestReq.Name == nil {
			createTransitionRequestReq.Name = new(string)
		}
		if createTransitionRequestReq.Stage == nil {
			createTransitionRequestReq.Stage = new(string)
		}
		if createTransitionRequestReq.Version == nil {
			createTransitionRequestReq.Version = new(string)
		}

		response, err := c.CreateTransitionRequest(ctx, createTransitionRequestReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createTransitionRequestModularOverrides {
		fn(cmd, &createTransitionRequestReq)
	}

	return cmd
}

// start create-webhook command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createWebhookOverrides []func(
	*cobra.Command,
	*ml.CreateRegistryWebhook,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createWebhookModularOverrides []func(
	*cobra.Command,
	*modelregistry.CreateRegistryWebhookRequest,
)

func newCreateWebhook(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newCreateWebhookLegacy, newCreateWebhookModular)
}

func newCreateWebhookLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createWebhookReq ml.CreateRegistryWebhook
	var createWebhookJson flags.JsonFlag

	cmd.Flags().Var(&createWebhookJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createWebhookReq.Description, "description", createWebhookReq.Description, `User-specified description for the webhook.`)
	// TODO: complex arg: http_url_spec
	// TODO: complex arg: job_spec
	cmd.Flags().StringVar(&createWebhookReq.ModelName, "model-name", createWebhookReq.ModelName, `If model name is not specified, a registry-wide webhook is created that listens for the specified events across all versions of all registered models.`)
	cmd.Flags().Var(&createWebhookReq.Status, "status", `Enable or disable triggering the webhook, or put the webhook into test mode. Supported values: [ACTIVE, DISABLED, TEST_MODE]`)

	cmd.Use = "create-webhook"
	cmd.Short = `Create a webhook.`
	cmd.Long = `Create a webhook.

  **NOTE:** This endpoint is in Public Preview. Creates a registry webhook.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createWebhookJson.Unmarshal(&createWebhookReq)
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

		response, err := w.ModelRegistry.CreateWebhook(ctx, createWebhookReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createWebhookOverrides {
		fn(cmd, &createWebhookReq)
	}

	return cmd
}

func newCreateWebhookModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createWebhookReq modelregistry.CreateRegistryWebhookRequest
	var createWebhookJson flags.JsonFlag

	cmd.Flags().Var(&createWebhookJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createWebhookReq.Description, "description", `User-specified description for the webhook.`)
	flags.PtrVar(cmd.Flags(), &createWebhookReq.ModelName, "model-name", `If model name is not specified, a registry-wide webhook is created that listens for the specified events across all versions of all registered models.`)
	flags.EnumVar(cmd.Flags(), &createWebhookReq.Status, "status", "RegistryWebhookStatus", `Enable or disable triggering the webhook, or put the webhook into test mode. Supported values: [ACTIVE, DISABLED, TEST_MODE]`, "ACTIVE", "DISABLED", "TEST_MODE")

	cmd.Use = "create-webhook"
	cmd.Short = `Create a webhook.`
	cmd.Long = `Create a webhook.

  **NOTE:** This endpoint is in Public Preview. Creates a registry webhook.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createWebhookJson, &createWebhookReq, &climodMapping, "modelregistry/v1.CreateRegistryWebhookRequest")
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

		response, err := c.CreateRegistryWebhook(ctx, createWebhookReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createWebhookModularOverrides {
		fn(cmd, &createWebhookReq)
	}

	return cmd
}

// start delete-comment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCommentOverrides []func(
	*cobra.Command,
	*ml.DeleteCommentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCommentModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteCommentRequest,
)

func newDeleteComment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteCommentLegacy, newDeleteCommentModular)
}

func newDeleteCommentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCommentReq ml.DeleteCommentRequest

	cmd.Use = "delete-comment ID"
	cmd.Short = `Delete a comment.`
	cmd.Long = `Delete a comment.

  Deletes a comment on a model version.

  Arguments:
    ID: Unique identifier of an activity`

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

		deleteCommentReq.Id = args[0]

		err = w.ModelRegistry.DeleteComment(ctx, deleteCommentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCommentOverrides {
		fn(cmd, &deleteCommentReq)
	}

	return cmd
}

func newDeleteCommentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCommentReq modelregistry.DeleteCommentRequest

	cmd.Use = "delete-comment ID"
	cmd.Short = `Delete a comment.`
	cmd.Long = `Delete a comment.

  Deletes a comment on a model version.

  Arguments:
    ID: Unique identifier of an activity`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteCommentReq.Id = &args[0]

		_, err = c.DeleteComment(ctx, deleteCommentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCommentModularOverrides {
		fn(cmd, &deleteCommentReq)
	}

	return cmd
}

// start delete-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelOverrides []func(
	*cobra.Command,
	*ml.DeleteModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteRegisteredModelRequest,
)

func newDeleteModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteModelLegacy, newDeleteModelModular)
}

func newDeleteModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelReq ml.DeleteModelRequest

	cmd.Use = "delete-model NAME"
	cmd.Short = `Delete a model.`
	cmd.Long = `Delete a model.

  Deletes a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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

		deleteModelReq.Name = args[0]

		err = w.ModelRegistry.DeleteModel(ctx, deleteModelReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelOverrides {
		fn(cmd, &deleteModelReq)
	}

	return cmd
}

func newDeleteModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelReq modelregistry.DeleteRegisteredModelRequest

	cmd.Use = "delete-model NAME"
	cmd.Short = `Delete a model.`
	cmd.Long = `Delete a model.

  Deletes a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteModelReq.Name = &args[0]

		_, err = c.DeleteRegisteredModel(ctx, deleteModelReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelModularOverrides {
		fn(cmd, &deleteModelReq)
	}

	return cmd
}

// start delete-model-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelTagOverrides []func(
	*cobra.Command,
	*ml.DeleteModelTagRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelTagModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteRegisteredModelTagRequest,
)

func newDeleteModelTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteModelTagLegacy, newDeleteModelTagModular)
}

func newDeleteModelTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelTagReq ml.DeleteModelTagRequest

	cmd.Use = "delete-model-tag NAME KEY"
	cmd.Short = `Delete a model tag.`
	cmd.Long = `Delete a model tag.

  Deletes the tag for a registered model.

  Arguments:
    NAME: Name of the registered model that the tag was logged under.
    KEY: Name of the tag. The name must be an exact match; wild-card deletion is
      not supported. Maximum size is 250 bytes.`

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

		deleteModelTagReq.Name = args[0]
		deleteModelTagReq.Key = args[1]

		err = w.ModelRegistry.DeleteModelTag(ctx, deleteModelTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelTagOverrides {
		fn(cmd, &deleteModelTagReq)
	}

	return cmd
}

func newDeleteModelTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelTagReq modelregistry.DeleteRegisteredModelTagRequest

	cmd.Use = "delete-model-tag NAME KEY"
	cmd.Short = `Delete a model tag.`
	cmd.Long = `Delete a model tag.

  Deletes the tag for a registered model.

  Arguments:
    NAME: Name of the registered model that the tag was logged under.
    KEY: Name of the tag. The name must be an exact match; wild-card deletion is
      not supported. Maximum size is 250 bytes.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteModelTagReq.Name = &args[0]
		deleteModelTagReq.Key = &args[1]

		_, err = c.DeleteRegisteredModelTag(ctx, deleteModelTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelTagModularOverrides {
		fn(cmd, &deleteModelTagReq)
	}

	return cmd
}

// start delete-model-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelVersionOverrides []func(
	*cobra.Command,
	*ml.DeleteModelVersionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelVersionModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteModelVersionRequest,
)

func newDeleteModelVersion(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteModelVersionLegacy, newDeleteModelVersionModular)
}

func newDeleteModelVersionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelVersionReq ml.DeleteModelVersionRequest

	cmd.Use = "delete-model-version NAME VERSION"
	cmd.Short = `Delete a model version.`
	cmd.Long = `Delete a model version.

  Deletes a model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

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

		deleteModelVersionReq.Name = args[0]
		deleteModelVersionReq.Version = args[1]

		err = w.ModelRegistry.DeleteModelVersion(ctx, deleteModelVersionReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelVersionOverrides {
		fn(cmd, &deleteModelVersionReq)
	}

	return cmd
}

func newDeleteModelVersionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelVersionReq modelregistry.DeleteModelVersionRequest

	cmd.Use = "delete-model-version NAME VERSION"
	cmd.Short = `Delete a model version.`
	cmd.Long = `Delete a model version.

  Deletes a model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteModelVersionReq.Name = &args[0]
		deleteModelVersionReq.Version = &args[1]

		_, err = c.DeleteModelVersion(ctx, deleteModelVersionReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelVersionModularOverrides {
		fn(cmd, &deleteModelVersionReq)
	}

	return cmd
}

// start delete-model-version-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelVersionTagOverrides []func(
	*cobra.Command,
	*ml.DeleteModelVersionTagRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModelVersionTagModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteModelVersionTagRequest,
)

func newDeleteModelVersionTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteModelVersionTagLegacy, newDeleteModelVersionTagModular)
}

func newDeleteModelVersionTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelVersionTagReq ml.DeleteModelVersionTagRequest

	cmd.Use = "delete-model-version-tag NAME VERSION KEY"
	cmd.Short = `Delete a model version tag.`
	cmd.Long = `Delete a model version tag.

  Deletes a model version tag.

  Arguments:
    NAME: Name of the registered model that the tag was logged under.
    VERSION: Model version number that the tag was logged under.
    KEY: Name of the tag. The name must be an exact match; wild-card deletion is
      not supported. Maximum size is 250 bytes.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteModelVersionTagReq.Name = args[0]
		deleteModelVersionTagReq.Version = args[1]
		deleteModelVersionTagReq.Key = args[2]

		err = w.ModelRegistry.DeleteModelVersionTag(ctx, deleteModelVersionTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelVersionTagOverrides {
		fn(cmd, &deleteModelVersionTagReq)
	}

	return cmd
}

func newDeleteModelVersionTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteModelVersionTagReq modelregistry.DeleteModelVersionTagRequest

	cmd.Use = "delete-model-version-tag NAME VERSION KEY"
	cmd.Short = `Delete a model version tag.`
	cmd.Long = `Delete a model version tag.

  Deletes a model version tag.

  Arguments:
    NAME: Name of the registered model that the tag was logged under.
    VERSION: Model version number that the tag was logged under.
    KEY: Name of the tag. The name must be an exact match; wild-card deletion is
      not supported. Maximum size is 250 bytes.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteModelVersionTagReq.Name = &args[0]
		deleteModelVersionTagReq.Version = &args[1]
		deleteModelVersionTagReq.Key = &args[2]

		_, err = c.DeleteModelVersionTag(ctx, deleteModelVersionTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModelVersionTagModularOverrides {
		fn(cmd, &deleteModelVersionTagReq)
	}

	return cmd
}

// start delete-transition-request command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTransitionRequestOverrides []func(
	*cobra.Command,
	*ml.DeleteTransitionRequestRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTransitionRequestModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteTransitionRequest,
)

func newDeleteTransitionRequest(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteTransitionRequestLegacy, newDeleteTransitionRequestModular)
}

func newDeleteTransitionRequestLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTransitionRequestReq ml.DeleteTransitionRequestRequest

	cmd.Flags().StringVar(&deleteTransitionRequestReq.Comment, "comment", deleteTransitionRequestReq.Comment, `User-provided comment on the action.`)

	cmd.Use = "delete-transition-request NAME VERSION STAGE CREATOR"
	cmd.Short = `Delete a transition request.`
	cmd.Long = `Delete a transition request.

  Cancels a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition request. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.
    CREATOR: Username of the user who created this request. Of the transition requests
      matching the specified details, only the one transition created by this
      user will be deleted.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteTransitionRequestReq.Name = args[0]
		deleteTransitionRequestReq.Version = args[1]
		deleteTransitionRequestReq.Stage = args[2]
		deleteTransitionRequestReq.Creator = args[3]

		response, err := w.ModelRegistry.DeleteTransitionRequest(ctx, deleteTransitionRequestReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTransitionRequestOverrides {
		fn(cmd, &deleteTransitionRequestReq)
	}

	return cmd
}

func newDeleteTransitionRequestModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTransitionRequestReq modelregistry.DeleteTransitionRequest
	flags.PtrVar(cmd.Flags(), &deleteTransitionRequestReq.Comment, "comment", `User-provided comment on the action.`)

	cmd.Use = "delete-transition-request NAME VERSION STAGE CREATOR"
	cmd.Short = `Delete a transition request.`
	cmd.Long = `Delete a transition request.

  Cancels a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition request. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.
    CREATOR: Username of the user who created this request. Of the transition requests
      matching the specified details, only the one transition created by this
      user will be deleted.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteTransitionRequestReq.Name = &args[0]
		deleteTransitionRequestReq.Version = &args[1]
		deleteTransitionRequestReq.Stage = &args[2]
		deleteTransitionRequestReq.Creator = &args[3]

		response, err := c.DeleteTransitionRequest(ctx, deleteTransitionRequestReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTransitionRequestModularOverrides {
		fn(cmd, &deleteTransitionRequestReq)
	}

	return cmd
}

// start delete-webhook command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteWebhookOverrides []func(
	*cobra.Command,
	*ml.DeleteWebhookRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteWebhookModularOverrides []func(
	*cobra.Command,
	*modelregistry.DeleteRegistryWebhookRequest,
)

func newDeleteWebhook(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newDeleteWebhookLegacy, newDeleteWebhookModular)
}

func newDeleteWebhookLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteWebhookReq ml.DeleteWebhookRequest

	cmd.Use = "delete-webhook ID"
	cmd.Short = `Delete a webhook.`
	cmd.Long = `Delete a webhook.

  **NOTE:** This endpoint is in Public Preview. Deletes a registry webhook.

  Arguments:
    ID: Webhook ID required to delete a registry webhook.`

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

		deleteWebhookReq.Id = args[0]

		err = w.ModelRegistry.DeleteWebhook(ctx, deleteWebhookReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteWebhookOverrides {
		fn(cmd, &deleteWebhookReq)
	}

	return cmd
}

func newDeleteWebhookModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteWebhookReq modelregistry.DeleteRegistryWebhookRequest

	cmd.Use = "delete-webhook ID"
	cmd.Short = `Delete a webhook.`
	cmd.Long = `Delete a webhook.

  **NOTE:** This endpoint is in Public Preview. Deletes a registry webhook.

  Arguments:
    ID: Webhook ID required to delete a registry webhook.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		deleteWebhookReq.Id = &args[0]

		_, err = c.DeleteRegistryWebhook(ctx, deleteWebhookReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteWebhookModularOverrides {
		fn(cmd, &deleteWebhookReq)
	}

	return cmd
}

// start get-latest-versions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getLatestVersionsOverrides []func(
	*cobra.Command,
	*ml.GetLatestVersionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getLatestVersionsModularOverrides []func(
	*cobra.Command,
	*modelregistry.ListLatestVersionsRequest,
)

func newGetLatestVersions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newGetLatestVersionsLegacy, newGetLatestVersionsModular)
}

func newGetLatestVersionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getLatestVersionsReq ml.GetLatestVersionsRequest
	var getLatestVersionsJson flags.JsonFlag
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var getLatestVersionsLimit int

	cmd.Flags().Var(&getLatestVersionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: stages

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&getLatestVersionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).

	cmd.Use = "get-latest-versions NAME"
	cmd.Short = `Get the latest version.`
	cmd.Long = `Get the latest version.

  Gets the latest version of a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
			diags := getLatestVersionsJson.Unmarshal(&getLatestVersionsReq)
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
			getLatestVersionsReq.Name = args[0]
		}

		response := w.ModelRegistry.GetLatestVersions(ctx, getLatestVersionsReq)
		if getLatestVersionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", getLatestVersionsLimit)
		}
		if getLatestVersionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, getLatestVersionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getLatestVersionsOverrides {
		fn(cmd, &getLatestVersionsReq)
	}

	return cmd
}

func newGetLatestVersionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getLatestVersionsReq modelregistry.ListLatestVersionsRequest
	var getLatestVersionsJson flags.JsonFlag
	var getLatestVersionsLimit int

	cmd.Flags().Var(&getLatestVersionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&getLatestVersionsLimit, "limit", 0, `Maximum number of results to return.`)

	cmd.Use = "get-latest-versions NAME"
	cmd.Short = `Get the latest version.`
	cmd.Long = `Get the latest version.

  Gets the latest version of a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&getLatestVersionsJson, &getLatestVersionsReq, &climodMapping, "modelregistry/v1.ListLatestVersionsRequest")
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
			getLatestVersionsReq.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if getLatestVersionsReq.Name == nil {
			getLatestVersionsReq.Name = new(string)
		}

		if getLatestVersionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", getLatestVersionsLimit)
		}
		if getLatestVersionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, getLatestVersionsLimit)
		}
		// Fetch on the first pull so the pager can show its spinner during the request.
		items := func(
			yield func(*modelregistry.ModelVersion, error) bool,
		) {
			response, err := c.ListLatestVersions(
				sdkgo.WithPaginationUserAgent(ctx), getLatestVersionsReq,
			)
			page := sdkgo.Page(response, err, func(
				r *modelregistry.GetLatestVersionsResponse,
			) []modelregistry.ModelVersion {
				return r.ModelVersions
			})
			page(yield)
		}
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getLatestVersionsModularOverrides {
		fn(cmd, &getLatestVersionsReq)
	}

	return cmd
}

// start get-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModelOverrides []func(
	*cobra.Command,
	*ml.GetModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModelModularOverrides []func(
	*cobra.Command,
	*modelregistry.GetRegisteredModelDatabricksRequest,
)

func newGetModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newGetModelLegacy, newGetModelModular)
}

func newGetModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getModelReq ml.GetModelRequest

	cmd.Use = "get-model NAME"
	cmd.Short = `Get model.`
	cmd.Long = `Get model.

  Get the details of a model. This is a Databricks workspace version of the
  [MLflow endpoint] that also returns the model's Databricks workspace ID and
  the permission level of the requesting user on the model.

  [MLflow endpoint]: https://www.mlflow.org/docs/latest/rest-api.html#get-registeredmodel

  Arguments:
    NAME: Registered model unique name identifier.`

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

		getModelReq.Name = args[0]

		response, err := w.ModelRegistry.GetModel(ctx, getModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModelOverrides {
		fn(cmd, &getModelReq)
	}

	return cmd
}

func newGetModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getModelReq modelregistry.GetRegisteredModelDatabricksRequest

	cmd.Use = "get-model NAME"
	cmd.Short = `Get model.`
	cmd.Long = `Get model.

  Get the details of a model. This is a Databricks workspace version of the
  [MLflow endpoint] that also returns the model's Databricks workspace ID and
  the permission level of the requesting user on the model.

  [MLflow endpoint]: https://www.mlflow.org/docs/latest/rest-api.html#get-registeredmodel

  Arguments:
    NAME: Registered model unique name identifier.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		getModelReq.Name = &args[0]

		response, err := c.GetRegisteredModelDatabricks(ctx, getModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModelModularOverrides {
		fn(cmd, &getModelReq)
	}

	return cmd
}

// start get-model-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModelVersionOverrides []func(
	*cobra.Command,
	*ml.GetModelVersionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModelVersionModularOverrides []func(
	*cobra.Command,
	*modelregistry.GetModelVersionRequest,
)

func newGetModelVersion(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newGetModelVersionLegacy, newGetModelVersionModular)
}

func newGetModelVersionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getModelVersionReq ml.GetModelVersionRequest

	cmd.Use = "get-model-version NAME VERSION"
	cmd.Short = `Get a model version.`
	cmd.Long = `Get a model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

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

		getModelVersionReq.Name = args[0]
		getModelVersionReq.Version = args[1]

		response, err := w.ModelRegistry.GetModelVersion(ctx, getModelVersionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModelVersionOverrides {
		fn(cmd, &getModelVersionReq)
	}

	return cmd
}

func newGetModelVersionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getModelVersionReq modelregistry.GetModelVersionRequest

	cmd.Use = "get-model-version NAME VERSION"
	cmd.Short = `Get a model version.`
	cmd.Long = `Get a model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		getModelVersionReq.Name = &args[0]
		getModelVersionReq.Version = &args[1]

		response, err := c.GetModelVersion(ctx, getModelVersionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModelVersionModularOverrides {
		fn(cmd, &getModelVersionReq)
	}

	return cmd
}

// start get-model-version-download-uri command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModelVersionDownloadUriOverrides []func(
	*cobra.Command,
	*ml.GetModelVersionDownloadUriRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModelVersionDownloadUriModularOverrides []func(
	*cobra.Command,
	*modelregistry.GetModelVersionDownloadUriRequest,
)

func newGetModelVersionDownloadUri(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newGetModelVersionDownloadUriLegacy, newGetModelVersionDownloadUriModular)
}

func newGetModelVersionDownloadUriLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getModelVersionDownloadUriReq ml.GetModelVersionDownloadUriRequest

	cmd.Use = "get-model-version-download-uri NAME VERSION"
	cmd.Short = `Get a model version URI.`
	cmd.Long = `Get a model version URI.

  Gets a URI to download the model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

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

		getModelVersionDownloadUriReq.Name = args[0]
		getModelVersionDownloadUriReq.Version = args[1]

		response, err := w.ModelRegistry.GetModelVersionDownloadUri(ctx, getModelVersionDownloadUriReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModelVersionDownloadUriOverrides {
		fn(cmd, &getModelVersionDownloadUriReq)
	}

	return cmd
}

func newGetModelVersionDownloadUriModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getModelVersionDownloadUriReq modelregistry.GetModelVersionDownloadUriRequest

	cmd.Use = "get-model-version-download-uri NAME VERSION"
	cmd.Short = `Get a model version URI.`
	cmd.Long = `Get a model version URI.

  Gets a URI to download the model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		getModelVersionDownloadUriReq.Name = &args[0]
		getModelVersionDownloadUriReq.Version = &args[1]

		response, err := c.GetModelVersionDownloadUri(ctx, getModelVersionDownloadUriReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getModelVersionDownloadUriModularOverrides {
		fn(cmd, &getModelVersionDownloadUriReq)
	}

	return cmd
}

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*ml.GetRegisteredModelPermissionLevelsRequest,
)

func newGetPermissionLevels() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq ml.GetRegisteredModelPermissionLevelsRequest

	cmd.Use = "get-permission-levels REGISTERED_MODEL_ID"
	cmd.Short = `Get registered model permission levels.`
	cmd.Long = `Get registered model permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    REGISTERED_MODEL_ID: The registered model for which to get or manage permissions.`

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

		getPermissionLevelsReq.RegisteredModelId = args[0]

		response, err := w.ModelRegistry.GetPermissionLevels(ctx, getPermissionLevelsReq)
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
	*ml.GetRegisteredModelPermissionsRequest,
)

func newGetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq ml.GetRegisteredModelPermissionsRequest

	cmd.Use = "get-permissions REGISTERED_MODEL_ID"
	cmd.Short = `Get registered model permissions.`
	cmd.Long = `Get registered model permissions.

  Gets the permissions of a registered model. Registered models can inherit
  permissions from their root object.

  Arguments:
    REGISTERED_MODEL_ID: The registered model for which to get or manage permissions.`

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

		getPermissionsReq.RegisteredModelId = args[0]

		response, err := w.ModelRegistry.GetPermissions(ctx, getPermissionsReq)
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

// start list-models command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModelsOverrides []func(
	*cobra.Command,
	*ml.ListModelsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModelsModularOverrides []func(
	*cobra.Command,
	*modelregistry.ListRegisteredModelsRequest,
)

func newListModels(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newListModelsLegacy, newListModelsModular)
}

func newListModelsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listModelsReq ml.ListModelsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listModelsLimit int

	cmd.Flags().Int64Var(&listModelsReq.MaxResults, "max-results", listModelsReq.MaxResults, `Maximum number of registered models desired.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listModelsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listModelsReq.PageToken, "page-token", listModelsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-models"
	cmd.Short = `List models.`
	cmd.Long = `List models.

  Lists all available registered models, up to the limit specified in
  __max_results__.`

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

		response := w.ModelRegistry.ListModels(ctx, listModelsReq)
		if listModelsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listModelsLimit)
		}
		if listModelsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listModelsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listModelsOverrides {
		fn(cmd, &listModelsReq)
	}

	return cmd
}

func newListModelsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listModelsReq modelregistry.ListRegisteredModelsRequest
	var listModelsLimit int
	flags.PtrVar(cmd.Flags(), &listModelsReq.MaxResults, "max-results", `Maximum number of registered models desired.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listModelsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listModelsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-models"
	cmd.Short = `List models.`
	cmd.Long = `List models.

  Lists all available registered models, up to the limit specified in
  __max_results__.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}

		if listModelsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listModelsLimit)
		}
		if listModelsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listModelsLimit)
		}
		items := c.ListRegisteredModelsIter(sdkgo.WithPaginationUserAgent(ctx), listModelsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listModelsModularOverrides {
		fn(cmd, &listModelsReq)
	}

	return cmd
}

// start list-transition-requests command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listTransitionRequestsOverrides []func(
	*cobra.Command,
	*ml.ListTransitionRequestsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listTransitionRequestsModularOverrides []func(
	*cobra.Command,
	*modelregistry.ListTransitionRequest,
)

func newListTransitionRequests(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newListTransitionRequestsLegacy, newListTransitionRequestsModular)
}

func newListTransitionRequestsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listTransitionRequestsReq ml.ListTransitionRequestsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listTransitionRequestsLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listTransitionRequestsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).

	cmd.Use = "list-transition-requests NAME VERSION"
	cmd.Short = `List transition requests.`
	cmd.Long = `List transition requests.

  Gets a list of all open stage transition requests for the model version.

  Arguments:
    NAME: Name of the registered model.
    VERSION: Version of the model.`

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

		listTransitionRequestsReq.Name = args[0]
		listTransitionRequestsReq.Version = args[1]

		response := w.ModelRegistry.ListTransitionRequests(ctx, listTransitionRequestsReq)
		if listTransitionRequestsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listTransitionRequestsLimit)
		}
		if listTransitionRequestsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listTransitionRequestsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listTransitionRequestsOverrides {
		fn(cmd, &listTransitionRequestsReq)
	}

	return cmd
}

func newListTransitionRequestsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listTransitionRequestsReq modelregistry.ListTransitionRequest
	var listTransitionRequestsLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listTransitionRequestsLimit, "limit", 0, `Maximum number of results to return.`)

	cmd.Use = "list-transition-requests NAME VERSION"
	cmd.Short = `List transition requests.`
	cmd.Long = `List transition requests.

  Gets a list of all open stage transition requests for the model version.

  Arguments:
    NAME: Name of the registered model.
    VERSION: Version of the model.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		listTransitionRequestsReq.Name = &args[0]
		listTransitionRequestsReq.Version = &args[1]

		if listTransitionRequestsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listTransitionRequestsLimit)
		}
		if listTransitionRequestsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listTransitionRequestsLimit)
		}
		// Fetch on the first pull so the pager can show its spinner during the request.
		items := func(
			yield func(*modelregistry.Activity, error) bool,
		) {
			response, err := c.ListTransitionRequests(
				sdkgo.WithPaginationUserAgent(ctx), listTransitionRequestsReq,
			)
			page := sdkgo.Page(response, err, func(
				r *modelregistry.ListTransitionResponse,
			) []modelregistry.Activity {
				return r.Requests
			})
			page(yield)
		}
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listTransitionRequestsModularOverrides {
		fn(cmd, &listTransitionRequestsReq)
	}

	return cmd
}

// start list-webhooks command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listWebhooksOverrides []func(
	*cobra.Command,
	*ml.ListWebhooksRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listWebhooksModularOverrides []func(
	*cobra.Command,
	*modelregistry.ListRegistryWebhooksRequest,
)

func newListWebhooks(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newListWebhooksLegacy, newListWebhooksModular)
}

func newListWebhooksLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listWebhooksReq ml.ListWebhooksRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listWebhooksLimit int

	// TODO: array: events
	cmd.Flags().Int64Var(&listWebhooksReq.MaxResults, "max-results", listWebhooksReq.MaxResults, ``)
	cmd.Flags().StringVar(&listWebhooksReq.ModelName, "model-name", listWebhooksReq.ModelName, `Registered model name If not specified, all webhooks associated with the specified events are listed, regardless of their associated model.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listWebhooksLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listWebhooksReq.PageToken, "page-token", listWebhooksReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-webhooks"
	cmd.Short = `List registry webhooks.`
	cmd.Long = `List registry webhooks.

  **NOTE:** This endpoint is in Public Preview. Lists all registry webhooks.`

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

		response := w.ModelRegistry.ListWebhooks(ctx, listWebhooksReq)
		if listWebhooksLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listWebhooksLimit)
		}
		if listWebhooksLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listWebhooksLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listWebhooksOverrides {
		fn(cmd, &listWebhooksReq)
	}

	return cmd
}

func newListWebhooksModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listWebhooksReq modelregistry.ListRegistryWebhooksRequest
	var listWebhooksLimit int
	flags.PtrVar(cmd.Flags(), &listWebhooksReq.MaxResults, "max-results", ``)
	flags.PtrVar(cmd.Flags(), &listWebhooksReq.ModelName, "model-name", `Registered model name If not specified, all webhooks associated with the specified events are listed, regardless of their associated model.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listWebhooksLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listWebhooksReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-webhooks"
	cmd.Short = `List registry webhooks.`
	cmd.Long = `List registry webhooks.

  **NOTE:** This endpoint is in Public Preview. Lists all registry webhooks.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}

		if listWebhooksLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listWebhooksLimit)
		}
		if listWebhooksLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listWebhooksLimit)
		}
		items := c.ListRegistryWebhooksIter(sdkgo.WithPaginationUserAgent(ctx), listWebhooksReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listWebhooksModularOverrides {
		fn(cmd, &listWebhooksReq)
	}

	return cmd
}

// start reject-transition-request command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var rejectTransitionRequestOverrides []func(
	*cobra.Command,
	*ml.RejectTransitionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var rejectTransitionRequestModularOverrides []func(
	*cobra.Command,
	*modelregistry.RejectTransitionRequest,
)

func newRejectTransitionRequest(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newRejectTransitionRequestLegacy, newRejectTransitionRequestModular)
}

func newRejectTransitionRequestLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var rejectTransitionRequestReq ml.RejectTransitionRequest
	var rejectTransitionRequestJson flags.JsonFlag

	cmd.Flags().Var(&rejectTransitionRequestJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&rejectTransitionRequestReq.Comment, "comment", rejectTransitionRequestReq.Comment, `User-provided comment on the action.`)

	cmd.Use = "reject-transition-request NAME VERSION STAGE"
	cmd.Short = `Reject a transition request.`
	cmd.Long = `Reject a transition request.

  Rejects a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := rejectTransitionRequestJson.Unmarshal(&rejectTransitionRequestReq)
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
			rejectTransitionRequestReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			rejectTransitionRequestReq.Version = args[1]
		}
		if !cmd.Flags().Changed("json") {
			rejectTransitionRequestReq.Stage = args[2]
		}

		response, err := w.ModelRegistry.RejectTransitionRequest(ctx, rejectTransitionRequestReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range rejectTransitionRequestOverrides {
		fn(cmd, &rejectTransitionRequestReq)
	}

	return cmd
}

func newRejectTransitionRequestModular() *cobra.Command {
	cmd := &cobra.Command{}

	var rejectTransitionRequestReq modelregistry.RejectTransitionRequest
	var rejectTransitionRequestJson flags.JsonFlag

	cmd.Flags().Var(&rejectTransitionRequestJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &rejectTransitionRequestReq.Comment, "comment", `User-provided comment on the action.`)

	cmd.Use = "reject-transition-request NAME VERSION STAGE"
	cmd.Short = `Reject a transition request.`
	cmd.Long = `Reject a transition request.

  Rejects a model version stage transition request.

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&rejectTransitionRequestJson, &rejectTransitionRequestReq, &climodMapping, "modelregistry/v1.RejectTransitionRequest")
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
			rejectTransitionRequestReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			rejectTransitionRequestReq.Version = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			rejectTransitionRequestReq.Stage = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if rejectTransitionRequestReq.Name == nil {
			rejectTransitionRequestReq.Name = new(string)
		}
		if rejectTransitionRequestReq.Stage == nil {
			rejectTransitionRequestReq.Stage = new(string)
		}
		if rejectTransitionRequestReq.Version == nil {
			rejectTransitionRequestReq.Version = new(string)
		}

		response, err := c.RejectTransitionRequest(ctx, rejectTransitionRequestReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range rejectTransitionRequestModularOverrides {
		fn(cmd, &rejectTransitionRequestReq)
	}

	return cmd
}

// start rename-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var renameModelOverrides []func(
	*cobra.Command,
	*ml.RenameModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var renameModelModularOverrides []func(
	*cobra.Command,
	*modelregistry.RenameRegisteredModelRequest,
)

func newRenameModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newRenameModelLegacy, newRenameModelModular)
}

func newRenameModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var renameModelReq ml.RenameModelRequest
	var renameModelJson flags.JsonFlag

	cmd.Flags().Var(&renameModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&renameModelReq.NewName, "new-name", renameModelReq.NewName, `If provided, updates the name for this registered_model.`)

	cmd.Use = "rename-model NAME"
	cmd.Short = `Rename a model.`
	cmd.Long = `Rename a model.

  Renames a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
			diags := renameModelJson.Unmarshal(&renameModelReq)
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
			renameModelReq.Name = args[0]
		}

		response, err := w.ModelRegistry.RenameModel(ctx, renameModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range renameModelOverrides {
		fn(cmd, &renameModelReq)
	}

	return cmd
}

func newRenameModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var renameModelReq modelregistry.RenameRegisteredModelRequest
	var renameModelJson flags.JsonFlag

	cmd.Flags().Var(&renameModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &renameModelReq.NewName, "new-name", `If provided, updates the name for this registered_model.`)

	cmd.Use = "rename-model NAME"
	cmd.Short = `Rename a model.`
	cmd.Long = `Rename a model.

  Renames a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&renameModelJson, &renameModelReq, &climodMapping, "modelregistry/v1.RenameRegisteredModelRequest")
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
			renameModelReq.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if renameModelReq.Name == nil {
			renameModelReq.Name = new(string)
		}

		response, err := c.RenameRegisteredModel(ctx, renameModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range renameModelModularOverrides {
		fn(cmd, &renameModelReq)
	}

	return cmd
}

// start search-model-versions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchModelVersionsOverrides []func(
	*cobra.Command,
	*ml.SearchModelVersionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchModelVersionsModularOverrides []func(
	*cobra.Command,
	*modelregistry.SearchModelVersionsRequest,
)

func newSearchModelVersions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newSearchModelVersionsLegacy, newSearchModelVersionsModular)
}

func newSearchModelVersionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchModelVersionsReq ml.SearchModelVersionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var searchModelVersionsLimit int

	cmd.Flags().StringVar(&searchModelVersionsReq.Filter, "filter", searchModelVersionsReq.Filter, `Filter condition on name, run_id, source or tags.<key>.`)
	cmd.Flags().Int64Var(&searchModelVersionsReq.MaxResults, "max-results", searchModelVersionsReq.MaxResults, `Maximum number of models desired.`)
	// TODO: array: order_by

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchModelVersionsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&searchModelVersionsReq.PageToken, "page-token", searchModelVersionsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-model-versions"
	cmd.Short = `Search model versions.`
	cmd.Long = `Search model versions.

  Searches for specific model versions based on the supplied __filter__.`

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

		response := w.ModelRegistry.SearchModelVersions(ctx, searchModelVersionsReq)
		if searchModelVersionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchModelVersionsLimit)
		}
		if searchModelVersionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchModelVersionsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchModelVersionsOverrides {
		fn(cmd, &searchModelVersionsReq)
	}

	return cmd
}

func newSearchModelVersionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchModelVersionsReq modelregistry.SearchModelVersionsRequest
	var searchModelVersionsLimit int
	flags.PtrVar(cmd.Flags(), &searchModelVersionsReq.Filter, "filter", `Filter condition on name, run_id, source or tags.<key>.`)
	flags.PtrVar(cmd.Flags(), &searchModelVersionsReq.MaxResults, "max-results", `Maximum number of models desired.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchModelVersionsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &searchModelVersionsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-model-versions"
	cmd.Short = `Search model versions.`
	cmd.Long = `Search model versions.

  Searches for specific model versions based on the supplied __filter__.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}

		if searchModelVersionsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchModelVersionsLimit)
		}
		if searchModelVersionsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchModelVersionsLimit)
		}
		items := c.SearchModelVersionsIter(sdkgo.WithPaginationUserAgent(ctx), searchModelVersionsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchModelVersionsModularOverrides {
		fn(cmd, &searchModelVersionsReq)
	}

	return cmd
}

// start search-models command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchModelsOverrides []func(
	*cobra.Command,
	*ml.SearchModelsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var searchModelsModularOverrides []func(
	*cobra.Command,
	*modelregistry.SearchRegisteredModelsRequest,
)

func newSearchModels(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newSearchModelsLegacy, newSearchModelsModular)
}

func newSearchModelsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var searchModelsReq ml.SearchModelsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var searchModelsLimit int

	cmd.Flags().StringVar(&searchModelsReq.Filter, "filter", searchModelsReq.Filter, `String filter condition, like "name LIKE 'my-model-name'".`)
	cmd.Flags().Int64Var(&searchModelsReq.MaxResults, "max-results", searchModelsReq.MaxResults, `Maximum number of models desired.`)
	// TODO: array: order_by

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchModelsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&searchModelsReq.PageToken, "page-token", searchModelsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-models"
	cmd.Short = `Search models.`
	cmd.Long = `Search models.

  Search for registered models based on the specified __filter__.`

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

		response := w.ModelRegistry.SearchModels(ctx, searchModelsReq)
		if searchModelsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchModelsLimit)
		}
		if searchModelsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchModelsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchModelsOverrides {
		fn(cmd, &searchModelsReq)
	}

	return cmd
}

func newSearchModelsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var searchModelsReq modelregistry.SearchRegisteredModelsRequest
	var searchModelsLimit int
	flags.PtrVar(cmd.Flags(), &searchModelsReq.Filter, "filter", `String filter condition, like "name LIKE 'my-model-name'".`)
	flags.PtrVar(cmd.Flags(), &searchModelsReq.MaxResults, "max-results", `Maximum number of models desired.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&searchModelsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &searchModelsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "search-models"
	cmd.Short = `Search models.`
	cmd.Long = `Search models.

  Search for registered models based on the specified __filter__.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}

		if searchModelsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", searchModelsLimit)
		}
		if searchModelsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, searchModelsLimit)
		}
		items := c.SearchRegisteredModelsIter(sdkgo.WithPaginationUserAgent(ctx), searchModelsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range searchModelsModularOverrides {
		fn(cmd, &searchModelsReq)
	}

	return cmd
}

// start set-model-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setModelTagOverrides []func(
	*cobra.Command,
	*ml.SetModelTagRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setModelTagModularOverrides []func(
	*cobra.Command,
	*modelregistry.SetRegisteredModelTagRequest,
)

func newSetModelTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newSetModelTagLegacy, newSetModelTagModular)
}

func newSetModelTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setModelTagReq ml.SetModelTagRequest
	var setModelTagJson flags.JsonFlag

	cmd.Flags().Var(&setModelTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-model-tag NAME KEY VALUE"
	cmd.Short = `Set a tag.`
	cmd.Long = `Set a tag.

  Sets a tag on a registered model.

  Arguments:
    NAME: Unique name of the model.
    KEY: Name of the tag. Maximum size depends on storage backend. If a tag with
      this name already exists, its preexisting value will be replaced by the
      specified value. All storage backends are guaranteed to support key
      values up to 250 bytes in size.
    VALUE: String value of the tag being logged. Maximum size depends on storage
      backend. All storage backends are guaranteed to support key values up to
      5000 bytes in size.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'key', 'value' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := setModelTagJson.Unmarshal(&setModelTagReq)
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
			setModelTagReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			setModelTagReq.Key = args[1]
		}
		if !cmd.Flags().Changed("json") {
			setModelTagReq.Value = args[2]
		}

		err = w.ModelRegistry.SetModelTag(ctx, setModelTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setModelTagOverrides {
		fn(cmd, &setModelTagReq)
	}

	return cmd
}

func newSetModelTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setModelTagReq modelregistry.SetRegisteredModelTagRequest
	var setModelTagJson flags.JsonFlag

	cmd.Flags().Var(&setModelTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-model-tag NAME KEY VALUE"
	cmd.Short = `Set a tag.`
	cmd.Long = `Set a tag.

  Sets a tag on a registered model.

  Arguments:
    NAME: Unique name of the model.
    KEY: Name of the tag. Maximum size depends on storage backend. If a tag with
      this name already exists, its preexisting value will be replaced by the
      specified value. All storage backends are guaranteed to support key
      values up to 250 bytes in size.
    VALUE: String value of the tag being logged. Maximum size depends on storage
      backend. All storage backends are guaranteed to support key values up to
      5000 bytes in size.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'key', 'value' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setModelTagJson, &setModelTagReq, &climodMapping, "modelregistry/v1.SetRegisteredModelTagRequest")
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
			setModelTagReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			setModelTagReq.Key = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			setModelTagReq.Value = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if setModelTagReq.Key == nil {
			setModelTagReq.Key = new(string)
		}
		if setModelTagReq.Name == nil {
			setModelTagReq.Name = new(string)
		}
		if setModelTagReq.Value == nil {
			setModelTagReq.Value = new(string)
		}

		_, err = c.SetRegisteredModelTag(ctx, setModelTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setModelTagModularOverrides {
		fn(cmd, &setModelTagReq)
	}

	return cmd
}

// start set-model-version-tag command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setModelVersionTagOverrides []func(
	*cobra.Command,
	*ml.SetModelVersionTagRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setModelVersionTagModularOverrides []func(
	*cobra.Command,
	*modelregistry.SetModelVersionTagRequest,
)

func newSetModelVersionTag(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newSetModelVersionTagLegacy, newSetModelVersionTagModular)
}

func newSetModelVersionTagLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var setModelVersionTagReq ml.SetModelVersionTagRequest
	var setModelVersionTagJson flags.JsonFlag

	cmd.Flags().Var(&setModelVersionTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-model-version-tag NAME VERSION KEY VALUE"
	cmd.Short = `Set a version tag.`
	cmd.Long = `Set a version tag.

  Sets a model version tag.

  Arguments:
    NAME: Unique name of the model.
    VERSION: Model version number.
    KEY: Name of the tag. Maximum size depends on storage backend. If a tag with
      this name already exists, its preexisting value will be replaced by the
      specified value. All storage backends are guaranteed to support key
      values up to 250 bytes in size.
    VALUE: String value of the tag being logged. Maximum size depends on storage
      backend. All storage backends are guaranteed to support key values up to
      5000 bytes in size.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'key', 'value' in your JSON input")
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
			diags := setModelVersionTagJson.Unmarshal(&setModelVersionTagReq)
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
			setModelVersionTagReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			setModelVersionTagReq.Version = args[1]
		}
		if !cmd.Flags().Changed("json") {
			setModelVersionTagReq.Key = args[2]
		}
		if !cmd.Flags().Changed("json") {
			setModelVersionTagReq.Value = args[3]
		}

		err = w.ModelRegistry.SetModelVersionTag(ctx, setModelVersionTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setModelVersionTagOverrides {
		fn(cmd, &setModelVersionTagReq)
	}

	return cmd
}

func newSetModelVersionTagModular() *cobra.Command {
	cmd := &cobra.Command{}

	var setModelVersionTagReq modelregistry.SetModelVersionTagRequest
	var setModelVersionTagJson flags.JsonFlag

	cmd.Flags().Var(&setModelVersionTagJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "set-model-version-tag NAME VERSION KEY VALUE"
	cmd.Short = `Set a version tag.`
	cmd.Long = `Set a version tag.

  Sets a model version tag.

  Arguments:
    NAME: Unique name of the model.
    VERSION: Model version number.
    KEY: Name of the tag. Maximum size depends on storage backend. If a tag with
      this name already exists, its preexisting value will be replaced by the
      specified value. All storage backends are guaranteed to support key
      values up to 250 bytes in size.
    VALUE: String value of the tag being logged. Maximum size depends on storage
      backend. All storage backends are guaranteed to support key values up to
      5000 bytes in size.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'key', 'value' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&setModelVersionTagJson, &setModelVersionTagReq, &climodMapping, "modelregistry/v1.SetModelVersionTagRequest")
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
			setModelVersionTagReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			setModelVersionTagReq.Version = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			setModelVersionTagReq.Key = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			setModelVersionTagReq.Value = &args[3]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if setModelVersionTagReq.Key == nil {
			setModelVersionTagReq.Key = new(string)
		}
		if setModelVersionTagReq.Name == nil {
			setModelVersionTagReq.Name = new(string)
		}
		if setModelVersionTagReq.Value == nil {
			setModelVersionTagReq.Value = new(string)
		}
		if setModelVersionTagReq.Version == nil {
			setModelVersionTagReq.Version = new(string)
		}

		_, err = c.SetModelVersionTag(ctx, setModelVersionTagReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setModelVersionTagModularOverrides {
		fn(cmd, &setModelVersionTagReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*ml.RegisteredModelPermissionsRequest,
)

func newSetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq ml.RegisteredModelPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions REGISTERED_MODEL_ID"
	cmd.Short = `Set registered model permissions.`
	cmd.Long = `Set registered model permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    REGISTERED_MODEL_ID: The registered model for which to get or manage permissions.`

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
		setPermissionsReq.RegisteredModelId = args[0]

		response, err := w.ModelRegistry.SetPermissions(ctx, setPermissionsReq)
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

// start test-registry-webhook command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var testRegistryWebhookOverrides []func(
	*cobra.Command,
	*ml.TestRegistryWebhookRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var testRegistryWebhookModularOverrides []func(
	*cobra.Command,
	*modelregistry.TestRegistryWebhookRequest,
)

func newTestRegistryWebhook(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newTestRegistryWebhookLegacy, newTestRegistryWebhookModular)
}

func newTestRegistryWebhookLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var testRegistryWebhookReq ml.TestRegistryWebhookRequest
	var testRegistryWebhookJson flags.JsonFlag

	cmd.Flags().Var(&testRegistryWebhookJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().Var(&testRegistryWebhookReq.Event, "event", `If event is specified, the test trigger uses the specified event. Supported values: [
  COMMENT_CREATED,
  MODEL_VERSION_CREATED,
  MODEL_VERSION_TAG_SET,
  MODEL_VERSION_TRANSITIONED_STAGE,
  MODEL_VERSION_TRANSITIONED_TO_ARCHIVED,
  MODEL_VERSION_TRANSITIONED_TO_PRODUCTION,
  MODEL_VERSION_TRANSITIONED_TO_STAGING,
  REGISTERED_MODEL_CREATED,
  TRANSITION_REQUEST_CREATED,
  TRANSITION_REQUEST_TO_ARCHIVED_CREATED,
  TRANSITION_REQUEST_TO_PRODUCTION_CREATED,
  TRANSITION_REQUEST_TO_STAGING_CREATED,
]`)

	cmd.Use = "test-registry-webhook ID"
	cmd.Short = `Test a webhook.`
	cmd.Long = `Test a webhook.

  **NOTE:** This endpoint is in Public Preview. Tests a registry webhook.

  Arguments:
    ID: Webhook ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'id' in your JSON input")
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
			diags := testRegistryWebhookJson.Unmarshal(&testRegistryWebhookReq)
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
			testRegistryWebhookReq.Id = args[0]
		}

		response, err := w.ModelRegistry.TestRegistryWebhook(ctx, testRegistryWebhookReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range testRegistryWebhookOverrides {
		fn(cmd, &testRegistryWebhookReq)
	}

	return cmd
}

func newTestRegistryWebhookModular() *cobra.Command {
	cmd := &cobra.Command{}

	var testRegistryWebhookReq modelregistry.TestRegistryWebhookRequest
	var testRegistryWebhookJson flags.JsonFlag

	cmd.Flags().Var(&testRegistryWebhookJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.EnumVar(cmd.Flags(), &testRegistryWebhookReq.Event, "event", "RegistryWebhookEvent", `If event is specified, the test trigger uses the specified event. Supported values: [
  COMMENT_CREATED,
  MODEL_VERSION_CREATED,
  MODEL_VERSION_TAG_SET,
  MODEL_VERSION_TRANSITIONED_STAGE,
  MODEL_VERSION_TRANSITIONED_TO_ARCHIVED,
  MODEL_VERSION_TRANSITIONED_TO_PRODUCTION,
  MODEL_VERSION_TRANSITIONED_TO_STAGING,
  REGISTERED_MODEL_CREATED,
  TRANSITION_REQUEST_CREATED,
  TRANSITION_REQUEST_TO_ARCHIVED_CREATED,
  TRANSITION_REQUEST_TO_PRODUCTION_CREATED,
  TRANSITION_REQUEST_TO_STAGING_CREATED,
]`, "COMMENT_CREATED", "MODEL_VERSION_CREATED", "MODEL_VERSION_TAG_SET", "MODEL_VERSION_TRANSITIONED_STAGE", "MODEL_VERSION_TRANSITIONED_TO_ARCHIVED", "MODEL_VERSION_TRANSITIONED_TO_PRODUCTION", "MODEL_VERSION_TRANSITIONED_TO_STAGING", "REGISTERED_MODEL_CREATED", "TRANSITION_REQUEST_CREATED", "TRANSITION_REQUEST_TO_ARCHIVED_CREATED", "TRANSITION_REQUEST_TO_PRODUCTION_CREATED", "TRANSITION_REQUEST_TO_STAGING_CREATED")

	cmd.Use = "test-registry-webhook ID"
	cmd.Short = `Test a webhook.`
	cmd.Long = `Test a webhook.

  **NOTE:** This endpoint is in Public Preview. Tests a registry webhook.

  Arguments:
    ID: Webhook ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&testRegistryWebhookJson, &testRegistryWebhookReq, &climodMapping, "modelregistry/v1.TestRegistryWebhookRequest")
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
			testRegistryWebhookReq.Id = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if testRegistryWebhookReq.Id == nil {
			testRegistryWebhookReq.Id = new(string)
		}

		response, err := c.TestRegistryWebhook(ctx, testRegistryWebhookReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range testRegistryWebhookModularOverrides {
		fn(cmd, &testRegistryWebhookReq)
	}

	return cmd
}

// start transition-stage command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var transitionStageOverrides []func(
	*cobra.Command,
	*ml.TransitionModelVersionStageDatabricks,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var transitionStageModularOverrides []func(
	*cobra.Command,
	*modelregistry.TransitionModelVersionStageDatabricksRequest,
)

func newTransitionStage(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newTransitionStageLegacy, newTransitionStageModular)
}

func newTransitionStageLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var transitionStageReq ml.TransitionModelVersionStageDatabricks
	var transitionStageJson flags.JsonFlag

	cmd.Flags().Var(&transitionStageJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&transitionStageReq.Comment, "comment", transitionStageReq.Comment, `User-provided comment on the action.`)

	cmd.Use = "transition-stage NAME VERSION STAGE ARCHIVE_EXISTING_VERSIONS"
	cmd.Short = `Transition a stage.`
	cmd.Long = `Transition a stage.

  Transition a model version's stage. This is a Databricks workspace version of
  the [MLflow endpoint] that also accepts a comment associated with the
  transition to be recorded.

  [MLflow endpoint]: https://www.mlflow.org/docs/latest/rest-api.html#transition-modelversion-stage

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.
    ARCHIVE_EXISTING_VERSIONS: Specifies whether to archive all current model versions in the target
      stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage', 'archive_existing_versions' in your JSON input")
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
			diags := transitionStageJson.Unmarshal(&transitionStageReq)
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
			transitionStageReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			transitionStageReq.Version = args[1]
		}
		if !cmd.Flags().Changed("json") {
			transitionStageReq.Stage = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &transitionStageReq.ArchiveExistingVersions)
			if err != nil {
				return fmt.Errorf("invalid ARCHIVE_EXISTING_VERSIONS: %s", args[3])
			}

		}

		response, err := w.ModelRegistry.TransitionStage(ctx, transitionStageReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range transitionStageOverrides {
		fn(cmd, &transitionStageReq)
	}

	return cmd
}

func newTransitionStageModular() *cobra.Command {
	cmd := &cobra.Command{}

	var transitionStageReq modelregistry.TransitionModelVersionStageDatabricksRequest
	var transitionStageJson flags.JsonFlag

	cmd.Flags().Var(&transitionStageJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &transitionStageReq.Comment, "comment", `User-provided comment on the action.`)

	cmd.Use = "transition-stage NAME VERSION STAGE ARCHIVE_EXISTING_VERSIONS"
	cmd.Short = `Transition a stage.`
	cmd.Long = `Transition a stage.

  Transition a model version's stage. This is a Databricks workspace version of
  the [MLflow endpoint] that also accepts a comment associated with the
  transition to be recorded.

  [MLflow endpoint]: https://www.mlflow.org/docs/latest/rest-api.html#transition-modelversion-stage

  Arguments:
    NAME: Name of the model.
    VERSION: Version of the model.
    STAGE: Target stage of the transition. Valid values are:

      * None: The initial stage of a model version.

      * Staging: Staging or pre-production stage.

      * Production: Production stage.

      * Archived: Archived stage.
    ARCHIVE_EXISTING_VERSIONS: Specifies whether to archive all current model versions in the target
      stage.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version', 'stage', 'archive_existing_versions' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&transitionStageJson, &transitionStageReq, &climodMapping, "modelregistry/v1.TransitionModelVersionStageDatabricksRequest")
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
			transitionStageReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			transitionStageReq.Version = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			transitionStageReq.Stage = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			var archiveExistingVersionsArg bool
			_, err = fmt.Sscan(args[3], &archiveExistingVersionsArg)
			if err != nil {
				return fmt.Errorf("invalid ARCHIVE_EXISTING_VERSIONS: %s", args[3])
			}
			transitionStageReq.ArchiveExistingVersions = &archiveExistingVersionsArg
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if transitionStageReq.ArchiveExistingVersions == nil {
			transitionStageReq.ArchiveExistingVersions = new(bool)
		}
		if transitionStageReq.Name == nil {
			transitionStageReq.Name = new(string)
		}
		if transitionStageReq.Stage == nil {
			transitionStageReq.Stage = new(string)
		}
		if transitionStageReq.Version == nil {
			transitionStageReq.Version = new(string)
		}

		response, err := c.TransitionModelVersionStageDatabricks(ctx, transitionStageReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range transitionStageModularOverrides {
		fn(cmd, &transitionStageReq)
	}

	return cmd
}

// start update-comment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCommentOverrides []func(
	*cobra.Command,
	*ml.UpdateComment,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCommentModularOverrides []func(
	*cobra.Command,
	*modelregistry.UpdateCommentRequest,
)

func newUpdateComment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newUpdateCommentLegacy, newUpdateCommentModular)
}

func newUpdateCommentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCommentReq ml.UpdateComment
	var updateCommentJson flags.JsonFlag

	cmd.Flags().Var(&updateCommentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-comment ID COMMENT"
	cmd.Short = `Update a comment.`
	cmd.Long = `Update a comment.

  Post an edit to a comment on a model version.

  Arguments:
    ID: Unique identifier of an activity
    COMMENT: User-provided comment on the action.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'id', 'comment' in your JSON input")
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
			diags := updateCommentJson.Unmarshal(&updateCommentReq)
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
			updateCommentReq.Id = args[0]
		}
		if !cmd.Flags().Changed("json") {
			updateCommentReq.Comment = args[1]
		}

		response, err := w.ModelRegistry.UpdateComment(ctx, updateCommentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCommentOverrides {
		fn(cmd, &updateCommentReq)
	}

	return cmd
}

func newUpdateCommentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCommentReq modelregistry.UpdateCommentRequest
	var updateCommentJson flags.JsonFlag

	cmd.Flags().Var(&updateCommentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-comment ID COMMENT"
	cmd.Short = `Update a comment.`
	cmd.Long = `Update a comment.

  Post an edit to a comment on a model version.

  Arguments:
    ID: Unique identifier of an activity
    COMMENT: User-provided comment on the action.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'id', 'comment' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateCommentJson, &updateCommentReq, &climodMapping, "modelregistry/v1.UpdateCommentRequest")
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
			updateCommentReq.Id = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			updateCommentReq.Comment = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateCommentReq.Comment == nil {
			updateCommentReq.Comment = new(string)
		}
		if updateCommentReq.Id == nil {
			updateCommentReq.Id = new(string)
		}

		response, err := c.UpdateComment(ctx, updateCommentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCommentModularOverrides {
		fn(cmd, &updateCommentReq)
	}

	return cmd
}

// start update-model command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModelOverrides []func(
	*cobra.Command,
	*ml.UpdateModelRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModelModularOverrides []func(
	*cobra.Command,
	*modelregistry.UpdateRegisteredModelRequest,
)

func newUpdateModel(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newUpdateModelLegacy, newUpdateModelModular)
}

func newUpdateModelLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateModelReq ml.UpdateModelRequest
	var updateModelJson flags.JsonFlag

	cmd.Flags().Var(&updateModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateModelReq.Description, "description", updateModelReq.Description, `If provided, updates the description for this registered_model.`)

	cmd.Use = "update-model NAME"
	cmd.Short = `Update model.`
	cmd.Long = `Update model.

  Updates a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
			diags := updateModelJson.Unmarshal(&updateModelReq)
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
			updateModelReq.Name = args[0]
		}

		response, err := w.ModelRegistry.UpdateModel(ctx, updateModelReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateModelOverrides {
		fn(cmd, &updateModelReq)
	}

	return cmd
}

func newUpdateModelModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateModelReq modelregistry.UpdateRegisteredModelRequest
	var updateModelJson flags.JsonFlag

	cmd.Flags().Var(&updateModelJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateModelReq.Description, "description", `If provided, updates the description for this registered_model.`)

	cmd.Use = "update-model NAME"
	cmd.Short = `Update model.`
	cmd.Long = `Update model.

  Updates a registered model.

  Arguments:
    NAME: Registered model unique name identifier.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateModelJson, &updateModelReq, &climodMapping, "modelregistry/v1.UpdateRegisteredModelRequest")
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
			updateModelReq.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateModelReq.Name == nil {
			updateModelReq.Name = new(string)
		}

		response, err := c.UpdateRegisteredModel(ctx, updateModelReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateModelModularOverrides {
		fn(cmd, &updateModelReq)
	}

	return cmd
}

// start update-model-version command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModelVersionOverrides []func(
	*cobra.Command,
	*ml.UpdateModelVersionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModelVersionModularOverrides []func(
	*cobra.Command,
	*modelregistry.UpdateModelVersionRequest,
)

func newUpdateModelVersion(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newUpdateModelVersionLegacy, newUpdateModelVersionModular)
}

func newUpdateModelVersionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateModelVersionReq ml.UpdateModelVersionRequest
	var updateModelVersionJson flags.JsonFlag

	cmd.Flags().Var(&updateModelVersionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateModelVersionReq.Description, "description", updateModelVersionReq.Description, `New description for the model version.`)

	cmd.Use = "update-model-version NAME VERSION"
	cmd.Short = `Update model version.`
	cmd.Long = `Update model version.

  Updates the description of a model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version' in your JSON input")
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
			diags := updateModelVersionJson.Unmarshal(&updateModelVersionReq)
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
			updateModelVersionReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			updateModelVersionReq.Version = args[1]
		}

		response, err := w.ModelRegistry.UpdateModelVersion(ctx, updateModelVersionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateModelVersionOverrides {
		fn(cmd, &updateModelVersionReq)
	}

	return cmd
}

func newUpdateModelVersionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateModelVersionReq modelregistry.UpdateModelVersionRequest
	var updateModelVersionJson flags.JsonFlag

	cmd.Flags().Var(&updateModelVersionJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateModelVersionReq.Description, "description", `New description for the model version.`)

	cmd.Use = "update-model-version NAME VERSION"
	cmd.Short = `Update model version.`
	cmd.Long = `Update model version.

  Updates the description of a model version.

  Arguments:
    NAME: Name of the registered model
    VERSION: Model version number`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'version' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateModelVersionJson, &updateModelVersionReq, &climodMapping, "modelregistry/v1.UpdateModelVersionRequest")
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
			updateModelVersionReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			updateModelVersionReq.Version = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateModelVersionReq.Name == nil {
			updateModelVersionReq.Name = new(string)
		}
		if updateModelVersionReq.Version == nil {
			updateModelVersionReq.Version = new(string)
		}

		response, err := c.UpdateModelVersion(ctx, updateModelVersionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateModelVersionModularOverrides {
		fn(cmd, &updateModelVersionReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*ml.RegisteredModelPermissionsRequest,
)

func newUpdatePermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq ml.RegisteredModelPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions REGISTERED_MODEL_ID"
	cmd.Short = `Update registered model permissions.`
	cmd.Long = `Update registered model permissions.

  Updates the permissions on a registered model. Registered models can inherit
  permissions from their root object.

  Arguments:
    REGISTERED_MODEL_ID: The registered model for which to get or manage permissions.`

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
		updatePermissionsReq.RegisteredModelId = args[0]

		response, err := w.ModelRegistry.UpdatePermissions(ctx, updatePermissionsReq)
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

// start update-webhook command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateWebhookOverrides []func(
	*cobra.Command,
	*ml.UpdateRegistryWebhook,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateWebhookModularOverrides []func(
	*cobra.Command,
	*modelregistry.UpdateRegistryWebhookRequest,
)

func newUpdateWebhook(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "model-registry", newUpdateWebhookLegacy, newUpdateWebhookModular)
}

func newUpdateWebhookLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateWebhookReq ml.UpdateRegistryWebhook
	var updateWebhookJson flags.JsonFlag

	cmd.Flags().Var(&updateWebhookJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateWebhookReq.Description, "description", updateWebhookReq.Description, `User-specified description for the webhook.`)
	// TODO: array: events
	// TODO: complex arg: http_url_spec
	// TODO: complex arg: job_spec
	cmd.Flags().Var(&updateWebhookReq.Status, "status", `Supported values: [ACTIVE, DISABLED, TEST_MODE]`)

	cmd.Use = "update-webhook ID"
	cmd.Short = `Update a webhook.`
	cmd.Long = `Update a webhook.

  **NOTE:** This endpoint is in Public Preview. Updates a registry webhook.

  Arguments:
    ID: Webhook ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'id' in your JSON input")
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
			diags := updateWebhookJson.Unmarshal(&updateWebhookReq)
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
			updateWebhookReq.Id = args[0]
		}

		response, err := w.ModelRegistry.UpdateWebhook(ctx, updateWebhookReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateWebhookOverrides {
		fn(cmd, &updateWebhookReq)
	}

	return cmd
}

func newUpdateWebhookModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateWebhookReq modelregistry.UpdateRegistryWebhookRequest
	var updateWebhookJson flags.JsonFlag

	cmd.Flags().Var(&updateWebhookJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateWebhookReq.Description, "description", `User-specified description for the webhook.`)
	flags.EnumVar(cmd.Flags(), &updateWebhookReq.Status, "status", "RegistryWebhookStatus", `Supported values: [ACTIVE, DISABLED, TEST_MODE]`, "ACTIVE", "DISABLED", "TEST_MODE")

	cmd.Use = "update-webhook ID"
	cmd.Short = `Update a webhook.`
	cmd.Long = `Update a webhook.

  **NOTE:** This endpoint is in Public Preview. Updates a registry webhook.

  Arguments:
    ID: Webhook ID`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, modelregistry.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateWebhookJson, &updateWebhookReq, &climodMapping, "modelregistry/v1.UpdateRegistryWebhookRequest")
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
			updateWebhookReq.Id = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateWebhookReq.Id == nil {
			updateWebhookReq.Id = new(string)
		}

		response, err := c.UpdateRegistryWebhook(ctx, updateWebhookReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateWebhookModularOverrides {
		fn(cmd, &updateWebhookReq)
	}

	return cmd
}

// end service ModelRegistry

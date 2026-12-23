// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package clean_room_assets

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
	cleanroomsv1 "github.com/databricks/sdk-go/cleanrooms/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "clean-room-assets",
	Short:   `Clean room assets are data and code objects — Tables, volumes, and notebooks that are shared with the clean room.`,
	GroupID: "cleanrooms",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Clean room assets are data and code objects — Tables, volumes, and notebooks
  that are shared with the clean room.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreate())
	cmd.AddCommand(newCreateCleanRoomAssetReview(ctx))
	cmd.AddCommand(newDelete(ctx))
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newList(ctx))
	cmd.AddCommand(newUpdate(ctx))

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
	*cleanrooms.CreateCleanRoomAssetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.CreateCleanRoomAssetRequest,
)

func newCreate() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq cleanrooms.CreateCleanRoomAssetRequest
	createReq.Asset = cleanrooms.CleanRoomAsset{}
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createReq.Asset.CleanRoomName, "clean-room-name", createReq.Asset.CleanRoomName, `The name of the clean room this asset belongs to.`)
	// TODO: complex arg: foreign_table
	// TODO: complex arg: foreign_table_local_details
	// TODO: complex arg: jar_analysis
	// TODO: complex arg: notebook
	// TODO: complex arg: table
	// TODO: complex arg: table_local_details
	// TODO: complex arg: view
	// TODO: complex arg: view_local_details
	// TODO: complex arg: volume_local_details

	cmd.Use = "create CLEAN_ROOM_NAME NAME ASSET_TYPE"
	cmd.Short = `Create an asset.`
	cmd.Long = `Create an asset.

  Create a clean room asset —share an asset like a notebook or table into the
  clean room. For each UC asset that is added through this method, the clean
  room owner must also have enough privilege on the asset to consume it. The
  privilege must be maintained indefinitely for the clean room to be able to
  access the asset. Typically, you should use a group as the clean room owner.

  Arguments:
    CLEAN_ROOM_NAME: The name of the clean room this asset belongs to. This field is required
      for create operations and populated by the server for responses.
    NAME: A fully qualified name that uniquely identifies the asset within the clean
      room. This is also the name displayed in the clean room UI.

      For UC securable assets (tables, volumes, etc.), the format is
      *shared_catalog*.*shared_schema*.*asset_name*

      For notebooks, the name is the notebook file name. For jar analyses, the
      name is the jar analysis name. For Genie spaces, the name is derived from
      the clean room; the caller does not choose it.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only CLEAN_ROOM_NAME as positional arguments. Provide 'name', 'asset_type' in your JSON input")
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
			diags := createJson.Unmarshal(&createReq.Asset)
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
		createReq.CleanRoomName = args[0]
		if !cmd.Flags().Changed("json") {
			createReq.Asset.Name = args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createReq.Asset.AssetType)
			if err != nil {
				return fmt.Errorf("invalid ASSET_TYPE: %s", args[2])
			}

		}

		response, err := w.CleanRoomAssets.Create(ctx, createReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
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

// start create-clean-room-asset-review command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCleanRoomAssetReviewOverrides []func(
	*cobra.Command,
	*cleanrooms.CreateCleanRoomAssetReviewRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCleanRoomAssetReviewModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.CreateCleanRoomAssetReviewRequest,
)

func newCreateCleanRoomAssetReview(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-assets", newCreateCleanRoomAssetReviewLegacy, newCreateCleanRoomAssetReviewModular)
}

func newCreateCleanRoomAssetReviewLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCleanRoomAssetReviewReq cleanrooms.CreateCleanRoomAssetReviewRequest
	var createCleanRoomAssetReviewJson flags.JsonFlag

	cmd.Flags().Var(&createCleanRoomAssetReviewJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: jar_analysis_review
	// TODO: complex arg: notebook_review

	cmd.Use = "create-clean-room-asset-review CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `*Beta* Create a review (e.g. approval) for an asset.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a review (e.g. approval) for an asset.

  Submit a review of the latest asset version on behalf of the caller's
  collaborator. The caller must have the MODIFY CLEAN ROOM privilege. The review
  etag must match the latest version; reviews of earlier versions are rejected.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the asset.
    ASSET_TYPE: Reviews support NOTEBOOK_FILE and JAR_ANALYSIS assets.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The name identifies the asset within the clean room. For notebooks, this
      is the notebook file name.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createCleanRoomAssetReviewJson.Unmarshal(&createCleanRoomAssetReviewReq)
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
		createCleanRoomAssetReviewReq.CleanRoomName = args[0]
		_, err = fmt.Sscan(args[1], &createCleanRoomAssetReviewReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}

		createCleanRoomAssetReviewReq.Name = args[2]

		response, err := w.CleanRoomAssets.CreateCleanRoomAssetReview(ctx, createCleanRoomAssetReviewReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCleanRoomAssetReviewOverrides {
		fn(cmd, &createCleanRoomAssetReviewReq)
	}

	return cmd
}

func newCreateCleanRoomAssetReviewModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCleanRoomAssetReviewReq cleanroomsv1.CreateCleanRoomAssetReviewRequest
	var createCleanRoomAssetReviewJson flags.JsonFlag

	cmd.Flags().Var(&createCleanRoomAssetReviewJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-clean-room-asset-review CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `*Beta* Create a review (e.g. approval) for an asset.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a review (e.g. approval) for an asset.

  Submit a review of the latest asset version on behalf of the caller's
  collaborator. The caller must have the MODIFY CLEAN ROOM privilege. The review
  etag must match the latest version; reviews of earlier versions are rejected.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the asset.
    ASSET_TYPE: Reviews support NOTEBOOK_FILE and JAR_ANALYSIS assets.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The name identifies the asset within the clean room. For notebooks, this
      is the notebook file name.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCleanRoomAssetReviewJson, &createCleanRoomAssetReviewReq, &climodMapping, "cleanrooms/v1.CreateCleanRoomAssetReviewRequest")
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
		createCleanRoomAssetReviewReq.CleanRoomName = &args[0]
		_, err = fmt.Sscan(args[1], &createCleanRoomAssetReviewReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}
		createCleanRoomAssetReviewReq.Name = &args[2]

		response, err := c.CreateCleanRoomAssetReview(ctx, createCleanRoomAssetReviewReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCleanRoomAssetReviewModularOverrides {
		fn(cmd, &createCleanRoomAssetReviewReq)
	}

	return cmd
}

// start delete command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteOverrides []func(
	*cobra.Command,
	*cleanrooms.DeleteCleanRoomAssetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.DeleteCleanRoomAssetRequest,
)

func newDelete(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-assets", newDeleteLegacy, newDeleteModular)
}

func newDeleteLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq cleanrooms.DeleteCleanRoomAssetRequest

	cmd.Use = "delete CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `Delete an asset.`
	cmd.Long = `Delete an asset.

  Delete a clean room asset - unshare/remove the asset from the clean room

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The fully qualified name of the asset, it is same as the name field in
      CleanRoomAsset.`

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

		deleteReq.CleanRoomName = args[0]
		_, err = fmt.Sscan(args[1], &deleteReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}

		deleteReq.Name = args[2]

		err = w.CleanRoomAssets.Delete(ctx, deleteReq)
		if err != nil {
			return err
		}
		return nil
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

func newDeleteModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq cleanroomsv1.DeleteCleanRoomAssetRequest

	cmd.Use = "delete CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `Delete an asset.`
	cmd.Long = `Delete an asset.

  Delete a clean room asset - unshare/remove the asset from the clean room

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The fully qualified name of the asset, it is same as the name field in
      CleanRoomAsset.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		deleteReq.CleanRoomName = &args[0]
		_, err = fmt.Sscan(args[1], &deleteReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}
		deleteReq.Name = &args[2]

		_, err = c.DeleteCleanRoomAsset(ctx, deleteReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteModularOverrides {
		fn(cmd, &deleteReq)
	}

	return cmd
}

// start get command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOverrides []func(
	*cobra.Command,
	*cleanrooms.GetCleanRoomAssetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.GetCleanRoomAssetRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-assets", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq cleanrooms.GetCleanRoomAssetRequest

	cmd.Use = "get CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `Get an asset.`
	cmd.Long = `Get an asset.

  Get the details of a clean room asset by its type and full name.

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The fully qualified name of the asset, it is same as the name field in
      CleanRoomAsset.`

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

		getReq.CleanRoomName = args[0]
		_, err = fmt.Sscan(args[1], &getReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}

		getReq.Name = args[2]

		response, err := w.CleanRoomAssets.Get(ctx, getReq)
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

	var getReq cleanroomsv1.GetCleanRoomAssetRequest

	cmd.Use = "get CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `Get an asset.`
	cmd.Long = `Get an asset.

  Get the details of a clean room asset by its type and full name.

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The fully qualified name of the asset, it is same as the name field in
      CleanRoomAsset.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		getReq.CleanRoomName = &args[0]
		_, err = fmt.Sscan(args[1], &getReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}
		getReq.Name = &args[2]

		response, err := c.GetCleanRoomAsset(ctx, getReq)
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

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*cleanrooms.ListCleanRoomAssetsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.ListCleanRoomAssetsRequest,
)

func newList(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-assets", newListLegacy, newListModular)
}

func newListLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq cleanrooms.ListCleanRoomAssetsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list CLEAN_ROOM_NAME"
	cmd.Short = `List assets.`
	cmd.Long = `List assets.

  List the assets in a clean room. Listed assets do not include their asset-type
  specific details, such as table columns or notebook content; use the get
  method to retrieve them.

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.`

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

		listReq.CleanRoomName = args[0]

		response := w.CleanRoomAssets.List(ctx, listReq)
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

func newListModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq cleanroomsv1.ListCleanRoomAssetsRequest
	var listLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list CLEAN_ROOM_NAME"
	cmd.Short = `List assets.`
	cmd.Long = `List assets.

  List the assets in a clean room. Listed assets do not include their asset-type
  specific details, such as table columns or notebook content; use the get
  method to retrieve them.

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		listReq.CleanRoomName = &args[0]

		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}
		items := c.ListCleanRoomAssetsIter(sdkgo.WithPaginationUserAgent(ctx), listReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listModularOverrides {
		fn(cmd, &listReq)
	}

	return cmd
}

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*cleanrooms.UpdateCleanRoomAssetRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*cleanroomsv1.UpdateCleanRoomAssetRequest,
)

func newUpdate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "clean-room-assets", newUpdateLegacy, newUpdateModular)
}

func newUpdateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq cleanrooms.UpdateCleanRoomAssetRequest
	updateReq.Asset = cleanrooms.CleanRoomAsset{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateReq.Asset.CleanRoomName, "clean-room-name", updateReq.Asset.CleanRoomName, `The name of the clean room this asset belongs to.`)
	// TODO: complex arg: foreign_table
	// TODO: complex arg: foreign_table_local_details
	// TODO: complex arg: jar_analysis
	// TODO: complex arg: notebook
	// TODO: complex arg: table
	// TODO: complex arg: table_local_details
	// TODO: complex arg: view
	// TODO: complex arg: view_local_details
	// TODO: complex arg: volume_local_details

	cmd.Use = "update CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `Update an asset.`
	cmd.Long = `Update an asset.

  Update a clean room asset. For example, updating the content of a notebook;
  changing the shared partitions of a table; etc.

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: A fully qualified name that uniquely identifies the asset within the clean
      room. This is also the name displayed in the clean room UI.

      For UC securable assets (tables, volumes, etc.), the format is
      *shared_catalog*.*shared_schema*.*asset_name*

      For notebooks, the name is the notebook file name. For jar analyses, the
      name is the jar analysis name. For Genie spaces, the name is derived from
      the clean room; the caller does not choose it.`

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

		if cmd.Flags().Changed("json") {
			diags := updateJson.Unmarshal(&updateReq.Asset)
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
		updateReq.CleanRoomName = args[0]
		_, err = fmt.Sscan(args[1], &updateReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}

		updateReq.Name = args[2]

		response, err := w.CleanRoomAssets.Update(ctx, updateReq)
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

func newUpdateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq cleanroomsv1.UpdateCleanRoomAssetRequest
	updateReq.Asset = &cleanroomsv1.CleanRoomAsset{}
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateReq.Asset.CleanRoomName, "clean-room-name", `The name of the clean room this asset belongs to.`)

	cmd.Use = "update CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `Update an asset.`
	cmd.Long = `Update an asset.

  Update a clean room asset. For example, updating the content of a notebook;
  changing the shared partitions of a table; etc.

  Arguments:
    CLEAN_ROOM_NAME: Name of the clean room.
    ASSET_TYPE: The type of the asset.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: A fully qualified name that uniquely identifies the asset within the clean
      room. This is also the name displayed in the clean room UI.

      For UC securable assets (tables, volumes, etc.), the format is
      *shared_catalog*.*shared_schema*.*asset_name*

      For notebooks, the name is the notebook file name. For jar analyses, the
      name is the jar analysis name. For Genie spaces, the name is derived from
      the clean room; the caller does not choose it.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, cleanroomsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateJson, updateReq.Asset, &climodMapping, "cleanrooms/v1.CleanRoomAsset")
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
		updateReq.CleanRoomName = &args[0]
		_, err = fmt.Sscan(args[1], &updateReq.Asset.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}
		updateReq.Asset.Name = &args[2]

		// The classic SDK sends a required field that nothing sets as its zero value.
		if updateReq.Asset.Name == nil {
			updateReq.Asset.Name = new(string)
		}

		response, err := c.UpdateCleanRoomAsset(ctx, updateReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateModularOverrides {
		fn(cmd, &updateReq)
	}

	return cmd
}

// end service CleanRoomAssets

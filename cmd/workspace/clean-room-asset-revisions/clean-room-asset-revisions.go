// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package clean_room_asset_revisions

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/cleanrooms"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "clean-room-asset-revisions",
	Short:   `*Beta* Clean Room Asset Revisions denote new versions of uploaded assets (e.g.`,
	GroupID: "cleanrooms",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Clean Room Asset Revisions denote new versions of uploaded assets (e.g.
  notebooks) in the clean room.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newGet())
	cmd.AddCommand(newList())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getOverrides []func(
	*cobra.Command,
	*cleanrooms.GetCleanRoomAssetRevisionRequest,
)

func newGet() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq cleanrooms.GetCleanRoomAssetRevisionRequest

	cmd.Use = "get CLEAN_ROOM_NAME ASSET_TYPE NAME ETAG"
	cmd.Short = `*Beta* Get an asset revision.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an asset revision.

  Retrieve an asset as it was stored at the revision identified by the etag. The
  request returns NOT_FOUND if the asset or etag does not exist.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the asset.
    ASSET_TYPE: The type identifies the asset whose revisions are being retrieved.
      NOTEBOOK_FILE identifies a notebook.
      Supported values: [
        FOREIGN_TABLE,
        JAR_ANALYSIS,
        NOTEBOOK_FILE,
        TABLE,
        VIEW,
        VOLUME,
      ]
    NAME: The name identifies the asset within the clean room. For notebooks, this
      is the notebook file name.
    ETAG: The opaque etag identifies the stored version to retrieve. Use an etag
      returned by the list asset revisions method.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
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
		getReq.Etag = args[3]

		response, err := w.CleanRoomAssetRevisions.Get(ctx, getReq)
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

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*cleanrooms.ListCleanRoomAssetRevisionsRequest,
)

func newList() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq cleanrooms.ListCleanRoomAssetRevisionsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, `The value limits the number of asset revisions to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list CLEAN_ROOM_NAME ASSET_TYPE NAME"
	cmd.Short = `*Beta* List asset revisions.`
	cmd.Long = `This command is in Beta and may change without notice.

List asset revisions.

  List the stored versions of an asset, ordered from newest to oldest. Each
  notebook version is identified by its etag, which can be used to retrieve that
  revision.

  Arguments:
    CLEAN_ROOM_NAME: The name identifies the clean room containing the asset.
    ASSET_TYPE: The type identifies the asset whose revisions are being retrieved.
      NOTEBOOK_FILE identifies a notebook.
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

		listReq.CleanRoomName = args[0]
		_, err = fmt.Sscan(args[1], &listReq.AssetType)
		if err != nil {
			return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
		}

		listReq.Name = args[2]

		response := w.CleanRoomAssetRevisions.List(ctx, listReq)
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

// end service CleanRoomAssetRevisions

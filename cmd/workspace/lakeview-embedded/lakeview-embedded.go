// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package lakeview_embedded

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/dashboards"
	lakeview "github.com/databricks/sdk-go/lakeview/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "lakeview-embedded",
	Short:   `Token-based Lakeview APIs for embedding dashboards in external applications.`,
	GroupID: "dashboards",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Token-based Lakeview APIs for embedding dashboards in external applications.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newGetPublishedDashboardTokenInfo(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get-published-dashboard-token-info command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublishedDashboardTokenInfoOverrides []func(
	*cobra.Command,
	*dashboards.GetPublishedDashboardTokenInfoRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPublishedDashboardTokenInfoModularOverrides []func(
	*cobra.Command,
	*lakeview.GetPublishedDashboardTokenInfoRequest,
)

func newGetPublishedDashboardTokenInfo(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "lakeview-embedded", newGetPublishedDashboardTokenInfoLegacy, newGetPublishedDashboardTokenInfoModular)
}

func newGetPublishedDashboardTokenInfoLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublishedDashboardTokenInfoReq dashboards.GetPublishedDashboardTokenInfoRequest

	cmd.Flags().StringVar(&getPublishedDashboardTokenInfoReq.ExternalValue, "external-value", getPublishedDashboardTokenInfoReq.ExternalValue, `Value to carry in the token for this viewer, such as a tenant or region key.`)
	cmd.Flags().StringVar(&getPublishedDashboardTokenInfoReq.ExternalViewerId, "external-viewer-id", getPublishedDashboardTokenInfoReq.ExternalViewerId, `Identifier of the viewer in the external application.`)
	// TODO: array: serving_endpoint_ids

	cmd.Use = "get-published-dashboard-token-info DASHBOARD_ID"
	cmd.Short = `*Public Preview* Read information of a published dashboard to mint an OAuth token.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Read information of a published dashboard to mint an OAuth token.

  Get the OAuth scope and authorization details needed to mint a token that is
  scoped to viewing the published dashboard, for example to embed it in an
  external application. Pass the response fields, with authorization_details
  serialized as a JSON string, to the workspace OAuth token endpoint with the
  client_credentials grant to mint the token. See [Embedding for external
  users].

  The caller must be a workspace user with one of the following entitlements:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [Embedding for external users]: https://docs.databricks.com/dashboards/share/embedding/external-embed

  Arguments:
    DASHBOARD_ID: UUID identifying the published dashboard.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getPublishedDashboardTokenInfoReq.DashboardId = args[0]

		response, err := w.LakeviewEmbedded.GetPublishedDashboardTokenInfo(ctx, getPublishedDashboardTokenInfoReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublishedDashboardTokenInfoOverrides {
		fn(cmd, &getPublishedDashboardTokenInfoReq)
	}

	return cmd
}

func newGetPublishedDashboardTokenInfoModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPublishedDashboardTokenInfoReq lakeview.GetPublishedDashboardTokenInfoRequest
	flags.PtrVar(cmd.Flags(), &getPublishedDashboardTokenInfoReq.ExternalValue, "external-value", `Value to carry in the token for this viewer, such as a tenant or region key.`)
	flags.PtrVar(cmd.Flags(), &getPublishedDashboardTokenInfoReq.ExternalViewerId, "external-viewer-id", `Identifier of the viewer in the external application.`)

	cmd.Use = "get-published-dashboard-token-info DASHBOARD_ID"
	cmd.Short = `*Public Preview* Read information of a published dashboard to mint an OAuth token.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Read information of a published dashboard to mint an OAuth token.

  Get the OAuth scope and authorization details needed to mint a token that is
  scoped to viewing the published dashboard, for example to embed it in an
  external application. Pass the response fields, with authorization_details
  serialized as a JSON string, to the workspace OAuth token endpoint with the
  client_credentials grant to mint the token. See [Embedding for external
  users].

  The caller must be a workspace user with one of the following entitlements:
  Workspace access, Databricks SQL access, or Consumer access.

  Account-level users who are not members of the workspace cannot call this
  endpoint, even if the dashboard has been shared with them.

  [Embedding for external users]: https://docs.databricks.com/dashboards/share/embedding/external-embed

  Arguments:
    DASHBOARD_ID: UUID identifying the published dashboard.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, lakeview.NewClient)
		if err != nil {
			return err
		}
		getPublishedDashboardTokenInfoReq.DashboardId = &args[0]

		response, err := c.GetPublishedDashboardTokenInfo(ctx, getPublishedDashboardTokenInfoReq)
		if err != nil {
			return err
		}
		sdkgo.RecordResponse(ctx, response)
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPublishedDashboardTokenInfoModularOverrides {
		fn(cmd, &getPublishedDashboardTokenInfoReq)
	}

	return cmd
}

// end service LakeviewEmbedded

// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package shares

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/sharing"
	sharingv1 "github.com/databricks/sdk-go/sharing/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "shares",
	Short:   `A share is a container instantiated with :method:shares/create.`,
	GroupID: "sharing",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `A share is a container instantiated with :method:shares/create. Once created
  you can iteratively register a collection of existing data assets defined
  within the metastore using :method:shares/update. You can register data assets
  under their original name, qualified by their original schema, or provide
  alternate exposed names.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreate(ctx))
	cmd.AddCommand(newDelete(ctx))
	cmd.AddCommand(newGet(ctx))
	cmd.AddCommand(newListAssetGlobalDistributionStatuses(ctx))
	cmd.AddCommand(newListShareGlobalDistributionRegions(ctx))
	cmd.AddCommand(newListShares(ctx))
	cmd.AddCommand(newRefreshGlobalDistribution(ctx))
	cmd.AddCommand(newSharePermissions(ctx))
	cmd.AddCommand(newUpdate(ctx))
	cmd.AddCommand(newUpdatePermissions(ctx))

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
	*sharing.CreateShare,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*sharingv1.CreateShareRequest,
)

func newCreate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newCreateLegacy, newCreateModular)
}

func newCreateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq sharing.CreateShare
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createReq.Comment, "comment", createReq.Comment, `User-provided free-form text description.`)
	cmd.Flags().StringVar(&createReq.StorageRoot, "storage-root", createReq.StorageRoot, `Cloud storage path, within an external location, under which the share stores the notebook files added to it.`)

	cmd.Use = "create NAME"
	cmd.Short = `Create a share.`
	cmd.Long = `Create a share.

  Creates a new share for data objects. Data objects can be added after creation
  with **update**. The caller must be a metastore admin or have the
  **CREATE_SHARE** privilege on the metastore.

  Arguments:
    NAME: Name of the share.`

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
			diags := createJson.Unmarshal(&createReq)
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
			createReq.Name = args[0]
		}

		response, err := w.Shares.Create(ctx, createReq)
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

func newCreateModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq sharingv1.CreateShareRequest
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createReq.Comment, "comment", `User-provided free-form text description.`)
	flags.PtrVar(cmd.Flags(), &createReq.StorageRoot, "storage-root", `Cloud storage path, within an external location, under which the share stores the notebook files added to it.`)

	cmd.Use = "create NAME"
	cmd.Short = `Create a share.`
	cmd.Long = `Create a share.

  Creates a new share for data objects. Data objects can be added after creation
  with **update**. The caller must be a metastore admin or have the
  **CREATE_SHARE** privilege on the metastore.

  Arguments:
    NAME: Name of the share.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createJson, &createReq, &climodMapping, "sharing/v1.CreateShareRequest")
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
			createReq.Name = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createReq.Name == nil {
			createReq.Name = new(string)
		}

		response, err := c.CreateShare(ctx, createReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createModularOverrides {
		fn(cmd, &createReq)
	}

	return cmd
}

// start delete command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteOverrides []func(
	*cobra.Command,
	*sharing.DeleteShareRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*sharingv1.DeleteShareRequest,
)

func newDelete(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newDeleteLegacy, newDeleteModular)
}

func newDeleteLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq sharing.DeleteShareRequest

	cmd.Use = "delete NAME"
	cmd.Short = `Delete a share.`
	cmd.Long = `Delete a share.

  Deletes a data object share from the metastore. The caller must be an owner of
  the share.

  Arguments:
    NAME: The name of the share.`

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

		err = w.Shares.Delete(ctx, deleteReq)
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

	var deleteReq sharingv1.DeleteShareRequest

	cmd.Use = "delete NAME"
	cmd.Short = `Delete a share.`
	cmd.Long = `Delete a share.

  Deletes a data object share from the metastore. The caller must be an owner of
  the share.

  Arguments:
    NAME: The name of the share.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		deleteReq.Name = &args[0]

		_, err = c.DeleteShare(ctx, deleteReq)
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
	*sharing.GetShareRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getModularOverrides []func(
	*cobra.Command,
	*sharingv1.GetShareRequest,
)

func newGet(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newGetLegacy, newGetModular)
}

func newGetLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getReq sharing.GetShareRequest

	cmd.Flags().BoolVar(&getReq.IncludeSharedData, "include-shared-data", getReq.IncludeSharedData, `Whether to include the share's data objects in the response.`)

	cmd.Use = "get NAME"
	cmd.Short = `Get a share.`
	cmd.Long = `Get a share.

  Gets a data object share from the metastore. The caller must have the
  USE_SHARE privilege on the metastore or be the owner of the share.

  Arguments:
    NAME: The name of the share.`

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

		response, err := w.Shares.Get(ctx, getReq)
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

	var getReq sharingv1.GetShareRequest
	flags.PtrVar(cmd.Flags(), &getReq.IncludeSharedData, "include-shared-data", `Whether to include the share's data objects in the response.`)

	cmd.Use = "get NAME"
	cmd.Short = `Get a share.`
	cmd.Long = `Get a share.

  Gets a data object share from the metastore. The caller must have the
  USE_SHARE privilege on the metastore or be the owner of the share.

  Arguments:
    NAME: The name of the share.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		getReq.Name = &args[0]

		response, err := c.GetShare(ctx, getReq)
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

// start list-asset-global-distribution-statuses command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAssetGlobalDistributionStatusesOverrides []func(
	*cobra.Command,
	*sharing.ListAssetGlobalDistributionStatusesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listAssetGlobalDistributionStatusesModularOverrides []func(
	*cobra.Command,
	*sharingv1.ListAssetGlobalDistributionStatusesRequest,
)

func newListAssetGlobalDistributionStatuses(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newListAssetGlobalDistributionStatusesLegacy, newListAssetGlobalDistributionStatusesModular)
}

func newListAssetGlobalDistributionStatusesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listAssetGlobalDistributionStatusesReq sharing.ListAssetGlobalDistributionStatusesRequest

	cmd.Flags().IntVar(&listAssetGlobalDistributionStatusesReq.PageSize, "page-size", listAssetGlobalDistributionStatusesReq.PageSize, `Maximum number of statuses to return, at most 100.`)
	cmd.Flags().StringVar(&listAssetGlobalDistributionStatusesReq.PageToken, "page-token", listAssetGlobalDistributionStatusesReq.PageToken, `Token from a previous response's next_page_token, used to fetch the next page.`)

	cmd.Use = "list-asset-global-distribution-statuses SHARE_NAME CLOUD REGION"
	cmd.Short = `*Beta* List asset global distribution statuses.`
	cmd.Long = `This command is in Beta and may change without notice.

List asset global distribution statuses.

  Lists the global distribution status of every asset in a share for one region.
  Requires the same privileges as GetShare.

  Arguments:
    SHARE_NAME: Name of the share.
    CLOUD: Cloud of the global distribution region: one of "aws", "azure", or "gcp".
      Case-insensitive.
    REGION: Cloud region the share is distributed to, for example "us-west-2".
      Case-insensitive.`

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

		listAssetGlobalDistributionStatusesReq.ShareName = args[0]
		listAssetGlobalDistributionStatusesReq.Cloud = args[1]
		listAssetGlobalDistributionStatusesReq.Region = args[2]

		response, err := w.Shares.ListAssetGlobalDistributionStatuses(ctx, listAssetGlobalDistributionStatusesReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAssetGlobalDistributionStatusesOverrides {
		fn(cmd, &listAssetGlobalDistributionStatusesReq)
	}

	return cmd
}

func newListAssetGlobalDistributionStatusesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listAssetGlobalDistributionStatusesReq sharingv1.ListAssetGlobalDistributionStatusesRequest
	flags.PtrVar(cmd.Flags(), &listAssetGlobalDistributionStatusesReq.PageSize, "page-size", `Maximum number of statuses to return, at most 100.`)
	flags.PtrVar(cmd.Flags(), &listAssetGlobalDistributionStatusesReq.PageToken, "page-token", `Token from a previous response's next_page_token, used to fetch the next page.`)

	cmd.Use = "list-asset-global-distribution-statuses SHARE_NAME CLOUD REGION"
	cmd.Short = `*Beta* List asset global distribution statuses.`
	cmd.Long = `This command is in Beta and may change without notice.

List asset global distribution statuses.

  Lists the global distribution status of every asset in a share for one region.
  Requires the same privileges as GetShare.

  Arguments:
    SHARE_NAME: Name of the share.
    CLOUD: Cloud of the global distribution region: one of "aws", "azure", or "gcp".
      Case-insensitive.
    REGION: Cloud region the share is distributed to, for example "us-west-2".
      Case-insensitive.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		listAssetGlobalDistributionStatusesReq.ShareName = &args[0]
		listAssetGlobalDistributionStatusesReq.Cloud = &args[1]
		listAssetGlobalDistributionStatusesReq.Region = &args[2]

		response, err := c.ListAssetGlobalDistributionStatuses(ctx, listAssetGlobalDistributionStatusesReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listAssetGlobalDistributionStatusesModularOverrides {
		fn(cmd, &listAssetGlobalDistributionStatusesReq)
	}

	return cmd
}

// start list-share-global-distribution-regions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listShareGlobalDistributionRegionsOverrides []func(
	*cobra.Command,
	*sharing.ListShareGlobalDistributionRegionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listShareGlobalDistributionRegionsModularOverrides []func(
	*cobra.Command,
	*sharingv1.ListShareGlobalDistributionRegionsRequest,
)

func newListShareGlobalDistributionRegions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newListShareGlobalDistributionRegionsLegacy, newListShareGlobalDistributionRegionsModular)
}

func newListShareGlobalDistributionRegionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listShareGlobalDistributionRegionsReq sharing.ListShareGlobalDistributionRegionsRequest

	cmd.Flags().IntVar(&listShareGlobalDistributionRegionsReq.PageSize, "page-size", listShareGlobalDistributionRegionsReq.PageSize, `Maximum number of regions to return, at most 100.`)
	cmd.Flags().StringVar(&listShareGlobalDistributionRegionsReq.PageToken, "page-token", listShareGlobalDistributionRegionsReq.PageToken, `Token from a previous response's next_page_token, used to fetch the next page.`)

	cmd.Use = "list-share-global-distribution-regions SHARE_NAME"
	cmd.Short = `*Beta* List share global distribution regions.`
	cmd.Long = `This command is in Beta and may change without notice.

List share global distribution regions.

  Lists the regions a share is distributed to. Requires the same privileges as
  GetShare.

  Arguments:
    SHARE_NAME: Name of the share.`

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

		listShareGlobalDistributionRegionsReq.ShareName = args[0]

		response, err := w.Shares.ListShareGlobalDistributionRegions(ctx, listShareGlobalDistributionRegionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listShareGlobalDistributionRegionsOverrides {
		fn(cmd, &listShareGlobalDistributionRegionsReq)
	}

	return cmd
}

func newListShareGlobalDistributionRegionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listShareGlobalDistributionRegionsReq sharingv1.ListShareGlobalDistributionRegionsRequest
	flags.PtrVar(cmd.Flags(), &listShareGlobalDistributionRegionsReq.PageSize, "page-size", `Maximum number of regions to return, at most 100.`)
	flags.PtrVar(cmd.Flags(), &listShareGlobalDistributionRegionsReq.PageToken, "page-token", `Token from a previous response's next_page_token, used to fetch the next page.`)

	cmd.Use = "list-share-global-distribution-regions SHARE_NAME"
	cmd.Short = `*Beta* List share global distribution regions.`
	cmd.Long = `This command is in Beta and may change without notice.

List share global distribution regions.

  Lists the regions a share is distributed to. Requires the same privileges as
  GetShare.

  Arguments:
    SHARE_NAME: Name of the share.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		listShareGlobalDistributionRegionsReq.ShareName = &args[0]

		response, err := c.ListShareGlobalDistributionRegions(ctx, listShareGlobalDistributionRegionsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listShareGlobalDistributionRegionsModularOverrides {
		fn(cmd, &listShareGlobalDistributionRegionsReq)
	}

	return cmd
}

// start list-shares command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSharesOverrides []func(
	*cobra.Command,
	*sharing.SharesListRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSharesModularOverrides []func(
	*cobra.Command,
	*sharingv1.ListSharesRequest,
)

func newListShares(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newListSharesLegacy, newListSharesModular)
}

func newListSharesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSharesReq sharing.SharesListRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSharesLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSharesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSharesReq.PageToken, "page-token", listSharesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true
	cmd.Flags().IntVar(&listSharesReq.MaxResults, "max-results", listSharesReq.MaxResults, `Maximum number of shares to return.`)
	cmd.Flags().Lookup("max-results").Hidden = true

	cmd.Use = "list-shares"
	cmd.Short = `List shares.`
	cmd.Long = `List shares.

  Gets an array of data object shares from the metastore. If the caller has the
  USE_SHARE privilege on the metastore, all shares are returned. Otherwise, only
  shares owned by the caller are returned. There is no guarantee of a specific
  ordering of the elements in the array.`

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

		response := w.Shares.ListShares(ctx, listSharesReq)
		if listSharesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSharesLimit)
		}
		if listSharesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSharesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSharesOverrides {
		fn(cmd, &listSharesReq)
	}

	return cmd
}

func newListSharesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSharesReq sharingv1.ListSharesRequest
	var listSharesLimit int

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSharesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSharesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true
	flags.PtrVar(cmd.Flags(), &listSharesReq.MaxResults, "max-results", `Maximum number of shares to return.`)
	cmd.Flags().Lookup("max-results").Hidden = true

	cmd.Use = "list-shares"
	cmd.Short = `List shares.`
	cmd.Long = `List shares.

  Gets an array of data object shares from the metastore. If the caller has the
  USE_SHARE privilege on the metastore, all shares are returned. Otherwise, only
  shares owned by the caller are returned. There is no guarantee of a specific
  ordering of the elements in the array.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}

		if listSharesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSharesLimit)
		}
		if listSharesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSharesLimit)
		}
		if listSharesReq.MaxResults == nil {
			listSharesReq.MaxResults = new(int)
		}
		items := c.ListSharesIter(sdkgo.WithPaginationUserAgent(ctx), listSharesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSharesModularOverrides {
		fn(cmd, &listSharesReq)
	}

	return cmd
}

// start refresh-global-distribution command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var refreshGlobalDistributionOverrides []func(
	*cobra.Command,
	*sharing.RefreshShareGlobalDistributionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var refreshGlobalDistributionModularOverrides []func(
	*cobra.Command,
	*sharingv1.RefreshShareGlobalDistributionRequest,
)

func newRefreshGlobalDistribution(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newRefreshGlobalDistributionLegacy, newRefreshGlobalDistributionModular)
}

func newRefreshGlobalDistributionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var refreshGlobalDistributionReq sharing.RefreshShareGlobalDistributionRequest

	cmd.Use = "refresh-global-distribution NAME"
	cmd.Short = `*Beta* Refresh share global distribution.`
	cmd.Long = `This command is in Beta and may change without notice.

Refresh share global distribution.

  Starts an on-demand Global Distribution refresh for a share. Returns once the
  refresh is accepted, without waiting for it to finish.

  Arguments:
    NAME: The resource name of the share, in the format shares/{share_name}.`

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

		refreshGlobalDistributionReq.Name = args[0]

		response, err := w.Shares.RefreshGlobalDistribution(ctx, refreshGlobalDistributionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range refreshGlobalDistributionOverrides {
		fn(cmd, &refreshGlobalDistributionReq)
	}

	return cmd
}

func newRefreshGlobalDistributionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var refreshGlobalDistributionReq sharingv1.RefreshShareGlobalDistributionRequest

	cmd.Use = "refresh-global-distribution NAME"
	cmd.Short = `*Beta* Refresh share global distribution.`
	cmd.Long = `This command is in Beta and may change without notice.

Refresh share global distribution.

  Starts an on-demand Global Distribution refresh for a share. Returns once the
  refresh is accepted, without waiting for it to finish.

  Arguments:
    NAME: The resource name of the share, in the format shares/{share_name}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		refreshGlobalDistributionReq.Name = &args[0]

		response, err := c.RefreshShareGlobalDistribution(ctx, refreshGlobalDistributionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range refreshGlobalDistributionModularOverrides {
		fn(cmd, &refreshGlobalDistributionReq)
	}

	return cmd
}

// start share-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var sharePermissionsOverrides []func(
	*cobra.Command,
	*sharing.SharePermissionsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var sharePermissionsModularOverrides []func(
	*cobra.Command,
	*sharingv1.ListSharePermissionsRequest,
)

func newSharePermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newSharePermissionsLegacy, newSharePermissionsModular)
}

func newSharePermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var sharePermissionsReq sharing.SharePermissionsRequest

	cmd.Flags().IntVar(&sharePermissionsReq.MaxResults, "max-results", sharePermissionsReq.MaxResults, `Maximum number of permissions to return.`)
	cmd.Flags().StringVar(&sharePermissionsReq.PageToken, "page-token", sharePermissionsReq.PageToken, `Opaque pagination token to go to next page based on previous query.`)

	cmd.Use = "share-permissions NAME"
	cmd.Short = `Get permissions.`
	cmd.Long = `Get permissions.

  Gets the permissions for a data share from the metastore. The caller must have
  the USE_SHARE privilege on the metastore or be the owner of the share.

  Arguments:
    NAME: The name of the Recipient.`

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

		sharePermissionsReq.Name = args[0]

		response, err := w.Shares.SharePermissions(ctx, sharePermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range sharePermissionsOverrides {
		fn(cmd, &sharePermissionsReq)
	}

	return cmd
}

func newSharePermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var sharePermissionsReq sharingv1.ListSharePermissionsRequest
	flags.PtrVar(cmd.Flags(), &sharePermissionsReq.MaxResults, "max-results", `Maximum number of permissions to return.`)
	flags.PtrVar(cmd.Flags(), &sharePermissionsReq.PageToken, "page-token", `Opaque pagination token to go to next page based on previous query.`)

	cmd.Use = "share-permissions NAME"
	cmd.Short = `Get permissions.`
	cmd.Long = `Get permissions.

  Gets the permissions for a data share from the metastore. The caller must have
  the USE_SHARE privilege on the metastore or be the owner of the share.

  Arguments:
    NAME: The name of the Recipient.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		sharePermissionsReq.Name = &args[0]

		response, err := c.ListSharePermissions(ctx, sharePermissionsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range sharePermissionsModularOverrides {
		fn(cmd, &sharePermissionsReq)
	}

	return cmd
}

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*sharing.UpdateShare,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*sharingv1.UpdateShareRequest,
)

func newUpdate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newUpdateLegacy, newUpdateModular)
}

func newUpdateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq sharing.UpdateShare
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateReq.Comment, "comment", updateReq.Comment, `User-provided free-form text description.`)
	cmd.Flags().StringVar(&updateReq.NewName, "new-name", updateReq.NewName, `New name for the share.`)
	cmd.Flags().StringVar(&updateReq.Owner, "owner", updateReq.Owner, `Username of current owner of share.`)
	cmd.Flags().StringVar(&updateReq.StorageRoot, "storage-root", updateReq.StorageRoot, `Cloud storage path, within an external location, under which the share stores the notebook files added to it.`)
	// TODO: array: updates

	cmd.Use = "update NAME"
	cmd.Short = `Update a share.`
	cmd.Long = `Update a share.

  Updates the share with the changes and data objects in the request. The caller
  must be the owner of the share or a metastore admin.

  When the caller is a metastore admin, only the __owner__ field can be updated.

  In the case the share name is changed, **updateShare** requires that the
  caller is the owner of the share and has the CREATE_SHARE privilege.

  If there are notebook files in the share, the __storage_root__ field cannot be
  updated.

  For each table that is added through this method, the share owner must also
  have **SELECT** privilege on the table. This privilege must be maintained
  indefinitely for recipients to be able to access the table. Typically, you
  should use a group as the share owner.

  Table removals through **update** do not require additional privileges.

  Arguments:
    NAME: The name of the share.`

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
			diags := updateJson.Unmarshal(&updateReq)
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

		response, err := w.Shares.Update(ctx, updateReq)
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

	var updateReq sharingv1.UpdateShareRequest
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateReq.Comment, "comment", `User-provided free-form text description.`)
	flags.PtrVar(cmd.Flags(), &updateReq.NewName, "new-name", `New name for the share.`)
	flags.PtrVar(cmd.Flags(), &updateReq.Owner, "owner", `Username of current owner of share.`)
	flags.PtrVar(cmd.Flags(), &updateReq.StorageRoot, "storage-root", `Cloud storage path, within an external location, under which the share stores the notebook files added to it.`)

	cmd.Use = "update NAME"
	cmd.Short = `Update a share.`
	cmd.Long = `Update a share.

  Updates the share with the changes and data objects in the request. The caller
  must be the owner of the share or a metastore admin.

  When the caller is a metastore admin, only the __owner__ field can be updated.

  In the case the share name is changed, **updateShare** requires that the
  caller is the owner of the share and has the CREATE_SHARE privilege.

  If there are notebook files in the share, the __storage_root__ field cannot be
  updated.

  For each table that is added through this method, the share owner must also
  have **SELECT** privilege on the table. This privilege must be maintained
  indefinitely for recipients to be able to access the table. Typically, you
  should use a group as the share owner.

  Table removals through **update** do not require additional privileges.

  Arguments:
    NAME: The name of the share.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateJson, &updateReq, &climodMapping, "sharing/v1.UpdateShareRequest")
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
		updateReq.NameArg = &args[0]

		response, err := c.UpdateShare(ctx, updateReq)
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

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*sharing.UpdateSharePermissions,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsModularOverrides []func(
	*cobra.Command,
	*sharingv1.UpdateSharePermissionsRequest,
)

func newUpdatePermissions(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "shares", newUpdatePermissionsLegacy, newUpdatePermissionsModular)
}

func newUpdatePermissionsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq sharing.UpdateSharePermissions
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: changes
	cmd.Flags().BoolVar(&updatePermissionsReq.OmitPermissionsList, "omit-permissions-list", updatePermissionsReq.OmitPermissionsList, `Optional.`)

	cmd.Use = "update-permissions NAME"
	cmd.Short = `Update permissions.`
	cmd.Long = `Update permissions.

  Updates the permissions for a data share in the metastore. The caller must
  have both the USE_SHARE and SET_SHARE_PERMISSION privileges on the metastore,
  or be the owner of the share.

  For new recipient grants, the user must also be the owner of the recipients.
  recipient revocations do not require additional privileges.

  Arguments:
    NAME: The name of the share.`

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
		updatePermissionsReq.Name = args[0]

		response, err := w.Shares.UpdatePermissions(ctx, updatePermissionsReq)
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

func newUpdatePermissionsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq sharingv1.UpdateSharePermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updatePermissionsReq.OmitPermissionsList, "omit-permissions-list", `Optional.`)

	cmd.Use = "update-permissions NAME"
	cmd.Short = `Update permissions.`
	cmd.Long = `Update permissions.

  Updates the permissions for a data share in the metastore. The caller must
  have both the USE_SHARE and SET_SHARE_PERMISSION privileges on the metastore,
  or be the owner of the share.

  For new recipient grants, the user must also be the owner of the recipients.
  recipient revocations do not require additional privileges.

  Arguments:
    NAME: The name of the share.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, sharingv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updatePermissionsJson, &updatePermissionsReq, &climodMapping, "sharing/v1.UpdateSharePermissionsRequest")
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
		updatePermissionsReq.Name = &args[0]

		response, err := c.UpdateSharePermissions(ctx, updatePermissionsReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePermissionsModularOverrides {
		fn(cmd, &updatePermissionsReq)
	}

	return cmd
}

// end service Shares

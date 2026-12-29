// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/knowledge"
	knowledgev1 "github.com/databricks/sdk-go/knowledge/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "knowledge",
	Short:   `Create and manage knowledge pages — business terms and concepts organized by domain and linked to tables, dashboards, notebooks, and other assets so users can discover trusted, governed definitions.`,
	GroupID: "knowledge",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Create and manage knowledge pages — business terms and concepts organized by
  domain and linked to tables, dashboards, notebooks, and other assets so users
  can discover trusted, governed definitions.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateAssetLink(ctx))
	cmd.AddCommand(newCreatePage(ctx))
	cmd.AddCommand(newDeleteAssetLink(ctx))
	cmd.AddCommand(newDeletePage(ctx))
	cmd.AddCommand(newGetAssetLink(ctx))
	cmd.AddCommand(newGetPage(ctx))
	cmd.AddCommand(newListPages(ctx))
	cmd.AddCommand(newUpdatePage())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-asset-link command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createAssetLinkOverrides []func(
	*cobra.Command,
	*knowledge.CreateAssetLinkRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createAssetLinkModularOverrides []func(
	*cobra.Command,
	*knowledgev1.CreateAssetLinkRequest,
)

func newCreateAssetLink(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newCreateAssetLinkLegacy, newCreateAssetLinkModular)
}

func newCreateAssetLinkLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createAssetLinkReq knowledge.CreateAssetLinkRequest
	createAssetLinkReq.AssetLink = knowledge.AssetLink{}
	var createAssetLinkJson flags.JsonFlag

	cmd.Flags().Var(&createAssetLinkJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createAssetLinkReq.AssetLink.Name, "name", createAssetLinkReq.AssetLink.Name, `Resource name of the link.`)

	cmd.Use = "create-asset-link PARENT ASSET_TYPE ASSET_SCOPE_ID ASSET_ID"
	cmd.Short = `Create an asset link on a page.`
	cmd.Long = `Create an asset link on a page.

  Create an asset link on a page. For REST, send AssetLink fields directly as
  the JSON request body; the parent path supplies the page and category. An
  existing target with the same asset type, scope, and resolved asset ID in that
  page/category returns the original link and creation time.

  Arguments:
    PARENT: Category collection on the page in which to create the link. Format:
      pages/{page_id}/asset-link-categories/{category}, where {category} is
      a LinkCategory value (SOURCE or RELATED_ASSETS).
    ASSET_TYPE: Kind of asset this link points to. Required on create;
      ASSET_TYPE_UNSPECIFIED is not a valid target type.
      Supported values: [
        ASSET_TYPE_ACCOUNT_PAGE,
        ASSET_TYPE_ACCOUNT_USER,
        ASSET_TYPE_EXTERNAL_URL,
        ASSET_TYPE_UC_TABLE,
        ASSET_TYPE_WORKSPACE_APP,
        ASSET_TYPE_WORKSPACE_DASHBOARD,
        ASSET_TYPE_WORKSPACE_DBSQL_QUERY,
        ASSET_TYPE_WORKSPACE_GENIE_AGENT,
        ASSET_TYPE_WORKSPACE_NOTEBOOK,
      ]
    ASSET_SCOPE_ID: Containing scope of the asset. Required on create for every asset type: -
      UC table: metastore UUID. - Workspace asset: decimal workspace ID string.
      - Account page or external URL: the calling account UUID. Pass the bare
      ID, without a resource-name prefix. Query and Genie links, dashboard UUID
      inputs, and app-name inputs require this scope to match the caller's
      workspace.
    ASSET_ID: Target identifier within asset_scope_id. Required on create. The
      accepted format depends on asset_type; see the identifier rules on each
      AssetType. For Databricks assets, pass the bare identifier rather than a
      resource name such as pages/{page_id} or queries/{query_id}. External
      assets use the full URL. Create and Get return table FQNs, app UUIDs,
      query UUIDs, and native Genie space IDs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'asset_type', 'asset_scope_id', 'asset_id' in your JSON input")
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
			diags := createAssetLinkJson.Unmarshal(&createAssetLinkReq.AssetLink)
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
		createAssetLinkReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createAssetLinkReq.AssetLink.AssetType)
			if err != nil {
				return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			createAssetLinkReq.AssetLink.AssetScopeId = args[2]
		}
		if !cmd.Flags().Changed("json") {
			createAssetLinkReq.AssetLink.AssetId = args[3]
		}

		response, err := w.Knowledge.CreateAssetLink(ctx, createAssetLinkReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createAssetLinkOverrides {
		fn(cmd, &createAssetLinkReq)
	}

	return cmd
}

func newCreateAssetLinkModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createAssetLinkReq knowledgev1.CreateAssetLinkRequest
	createAssetLinkReq.AssetLink = &knowledgev1.AssetLink{}
	var createAssetLinkJson flags.JsonFlag

	cmd.Flags().Var(&createAssetLinkJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createAssetLinkReq.AssetLink.Name, "name", `Resource name of the link.`)

	cmd.Use = "create-asset-link PARENT ASSET_TYPE ASSET_SCOPE_ID ASSET_ID"
	cmd.Short = `Create an asset link on a page.`
	cmd.Long = `Create an asset link on a page.

  Create an asset link on a page. For REST, send AssetLink fields directly as
  the JSON request body; the parent path supplies the page and category. An
  existing target with the same asset type, scope, and resolved asset ID in that
  page/category returns the original link and creation time.

  Arguments:
    PARENT: Category collection on the page in which to create the link. Format:
      pages/{page_id}/asset-link-categories/{category}, where {category} is
      a LinkCategory value (SOURCE or RELATED_ASSETS).
    ASSET_TYPE: Kind of asset this link points to. Required on create;
      ASSET_TYPE_UNSPECIFIED is not a valid target type.
      Supported values: [
        ASSET_TYPE_ACCOUNT_PAGE,
        ASSET_TYPE_ACCOUNT_USER,
        ASSET_TYPE_EXTERNAL_URL,
        ASSET_TYPE_UC_TABLE,
        ASSET_TYPE_WORKSPACE_APP,
        ASSET_TYPE_WORKSPACE_DASHBOARD,
        ASSET_TYPE_WORKSPACE_DBSQL_QUERY,
        ASSET_TYPE_WORKSPACE_GENIE_AGENT,
        ASSET_TYPE_WORKSPACE_NOTEBOOK,
      ]
    ASSET_SCOPE_ID: Containing scope of the asset. Required on create for every asset type: -
      UC table: metastore UUID. - Workspace asset: decimal workspace ID string.
      - Account page or external URL: the calling account UUID. Pass the bare
      ID, without a resource-name prefix. Query and Genie links, dashboard UUID
      inputs, and app-name inputs require this scope to match the caller's
      workspace.
    ASSET_ID: Target identifier within asset_scope_id. Required on create. The
      accepted format depends on asset_type; see the identifier rules on each
      AssetType. For Databricks assets, pass the bare identifier rather than a
      resource name such as pages/{page_id} or queries/{query_id}. External
      assets use the full URL. Create and Get return table FQNs, app UUIDs,
      query UUIDs, and native Genie space IDs.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'asset_type', 'asset_scope_id', 'asset_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createAssetLinkJson, createAssetLinkReq.AssetLink, &climodMapping, "knowledge/v1.AssetLink")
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
		createAssetLinkReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createAssetLinkReq.AssetLink.AssetType)
			if err != nil {
				return fmt.Errorf("invalid ASSET_TYPE: %s", args[1])
			}
		}
		if !cmd.Flags().Changed("json") {
			createAssetLinkReq.AssetLink.AssetScopeId = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			createAssetLinkReq.AssetLink.AssetId = &args[3]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createAssetLinkReq.AssetLink.AssetId == nil {
			createAssetLinkReq.AssetLink.AssetId = new(string)
		}
		if createAssetLinkReq.AssetLink.AssetScopeId == nil {
			createAssetLinkReq.AssetLink.AssetScopeId = new(string)
		}

		response, err := c.CreateAssetLink(ctx, createAssetLinkReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createAssetLinkModularOverrides {
		fn(cmd, &createAssetLinkReq)
	}

	return cmd
}

// start create-page command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createPageOverrides []func(
	*cobra.Command,
	*knowledge.CreatePageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createPageModularOverrides []func(
	*cobra.Command,
	*knowledgev1.CreatePageRequest,
)

func newCreatePage(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newCreatePageLegacy, newCreatePageModular)
}

func newCreatePageLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createPageReq knowledge.CreatePageRequest
	createPageReq.Page = knowledge.Page{}
	var createPageJson flags.JsonFlag

	cmd.Flags().Var(&createPageJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createPageReq.RequestId, "request-id", createPageReq.RequestId, `Optional UUIDv4 scoped to the account and caller.`)
	cmd.Flags().StringVar(&createPageReq.Page.Body, "body", createPageReq.Page.Body, `Page body as Markdown text.`)
	cmd.Flags().StringVar(&createPageReq.Page.Description, "description", createPageReq.Page.Description, `Short description of the page.`)
	cmd.Flags().StringVar(&createPageReq.Page.DisplayName, "display-name", createPageReq.Page.DisplayName, `Human-readable title, 1 to 200 characters.`)
	cmd.Flags().StringVar(&createPageReq.Page.Domain, "domain", createPageReq.Page.Domain, `Resource name of the domain this page belongs to; format domains/{domain_id}.`)
	cmd.Flags().StringVar(&createPageReq.Page.Name, "name", createPageReq.Page.Name, `Resource name in the form pages/{page_id}, where page_id is a server-generated UUID.`)
	// TODO: array: owner_ids
	cmd.Flags().Var(&createPageReq.Page.State, "state", `Lifecycle state. Supported values: [DRAFT, PUBLISHED]`)
	// TODO: array: synonyms

	cmd.Use = "create-page"
	cmd.Short = `Create a knowledge page.`
	cmd.Long = `Create a knowledge page.

  Create a knowledge page. Optional request_id makes retries idempotent while
  the page exists; without it, retries can create duplicate drafts. For REST,
  send Page fields as the JSON body and request_id as a query parameter. When
  page permissions are enforced, creating a published page or assigning another
  owner requires Page Manager or Domain Admin permissions on the domain,
  including inherited grants. Creating your own draft requires neither grant.

  Errors: INVALID_PARAMETER_VALUE (missing page/domain or field
  validation), NOT_FOUND (the referenced domain does not exist),
  ALREADY_EXISTS (a published page with the same domain and display_name
  already exists), PERMISSION_DENIED (insufficient permissions),
  RESOURCE_EXHAUSTED (rate limited), INTERNAL_ERROR (unexpected failure).`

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

		if cmd.Flags().Changed("json") {
			diags := createPageJson.Unmarshal(&createPageReq.Page)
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

		response, err := w.Knowledge.CreatePage(ctx, createPageReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createPageOverrides {
		fn(cmd, &createPageReq)
	}

	return cmd
}

func newCreatePageModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createPageReq knowledgev1.CreatePageRequest
	createPageReq.Page = &knowledgev1.Page{}
	var createPageJson flags.JsonFlag

	cmd.Flags().Var(&createPageJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createPageReq.RequestId, "request-id", `Optional UUIDv4 scoped to the account and caller.`)
	flags.PtrVar(cmd.Flags(), &createPageReq.Page.Body, "body", `Page body as Markdown text.`)
	flags.PtrVar(cmd.Flags(), &createPageReq.Page.Description, "description", `Short description of the page.`)
	flags.PtrVar(cmd.Flags(), &createPageReq.Page.DisplayName, "display-name", `Human-readable title, 1 to 200 characters.`)
	flags.PtrVar(cmd.Flags(), &createPageReq.Page.Domain, "domain", `Resource name of the domain this page belongs to; format domains/{domain_id}.`)
	flags.PtrVar(cmd.Flags(), &createPageReq.Page.Name, "name", `Resource name in the form pages/{page_id}, where page_id is a server-generated UUID.`)
	flags.EnumVar(cmd.Flags(), &createPageReq.Page.State, "state", "State", `Lifecycle state. Supported values: [DRAFT, PUBLISHED]`, "DRAFT", "PUBLISHED")

	cmd.Use = "create-page"
	cmd.Short = `Create a knowledge page.`
	cmd.Long = `Create a knowledge page.

  Create a knowledge page. Optional request_id makes retries idempotent while
  the page exists; without it, retries can create duplicate drafts. For REST,
  send Page fields as the JSON body and request_id as a query parameter. When
  page permissions are enforced, creating a published page or assigning another
  owner requires Page Manager or Domain Admin permissions on the domain,
  including inherited grants. Creating your own draft requires neither grant.

  Errors: INVALID_PARAMETER_VALUE (missing page/domain or field
  validation), NOT_FOUND (the referenced domain does not exist),
  ALREADY_EXISTS (a published page with the same domain and display_name
  already exists), PERMISSION_DENIED (insufficient permissions),
  RESOURCE_EXHAUSTED (rate limited), INTERNAL_ERROR (unexpected failure).`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createPageJson, createPageReq.Page, &climodMapping, "knowledge/v1.Page")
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

		response, err := c.CreatePage(ctx, createPageReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createPageModularOverrides {
		fn(cmd, &createPageReq)
	}

	return cmd
}

// start delete-asset-link command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteAssetLinkOverrides []func(
	*cobra.Command,
	*knowledge.DeleteAssetLinkRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteAssetLinkModularOverrides []func(
	*cobra.Command,
	*knowledgev1.DeleteAssetLinkRequest,
)

func newDeleteAssetLink(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newDeleteAssetLinkLegacy, newDeleteAssetLinkModular)
}

func newDeleteAssetLinkLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteAssetLinkReq knowledge.DeleteAssetLinkRequest

	cmd.Use = "delete-asset-link NAME"
	cmd.Short = `Delete an asset link.`
	cmd.Long = `Delete an asset link.

  Delete an asset link by its full resource name. Returns NOT_FOUND if the link
  does not exist, including when it has already been deleted.

  Arguments:
    NAME: Resource name of the link to delete. Format:
      pages/{page_id}/asset-link-categories/{category}/asset-links/{link_id}`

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

		deleteAssetLinkReq.Name = args[0]

		err = w.Knowledge.DeleteAssetLink(ctx, deleteAssetLinkReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteAssetLinkOverrides {
		fn(cmd, &deleteAssetLinkReq)
	}

	return cmd
}

func newDeleteAssetLinkModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteAssetLinkReq knowledgev1.DeleteAssetLinkRequest

	cmd.Use = "delete-asset-link NAME"
	cmd.Short = `Delete an asset link.`
	cmd.Long = `Delete an asset link.

  Delete an asset link by its full resource name. Returns NOT_FOUND if the link
  does not exist, including when it has already been deleted.

  Arguments:
    NAME: Resource name of the link to delete. Format:
      pages/{page_id}/asset-link-categories/{category}/asset-links/{link_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}
		deleteAssetLinkReq.Name = &args[0]

		err = c.DeleteAssetLink(ctx, deleteAssetLinkReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteAssetLinkModularOverrides {
		fn(cmd, &deleteAssetLinkReq)
	}

	return cmd
}

// start delete-page command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deletePageOverrides []func(
	*cobra.Command,
	*knowledge.DeletePageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deletePageModularOverrides []func(
	*cobra.Command,
	*knowledgev1.DeletePageRequest,
)

func newDeletePage(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newDeletePageLegacy, newDeletePageModular)
}

func newDeletePageLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deletePageReq knowledge.DeletePageRequest

	cmd.Use = "delete-page NAME"
	cmd.Short = `Delete a knowledge page.`
	cmd.Long = `Delete a knowledge page.

  Delete a knowledge page by resource name.

  Returns NOT_FOUND if no page with the given name exists.

  Arguments:
    NAME: Resource name of the page to delete. Format: pages/{page_id}`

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

		deletePageReq.Name = args[0]

		err = w.Knowledge.DeletePage(ctx, deletePageReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deletePageOverrides {
		fn(cmd, &deletePageReq)
	}

	return cmd
}

func newDeletePageModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deletePageReq knowledgev1.DeletePageRequest

	cmd.Use = "delete-page NAME"
	cmd.Short = `Delete a knowledge page.`
	cmd.Long = `Delete a knowledge page.

  Delete a knowledge page by resource name.

  Returns NOT_FOUND if no page with the given name exists.

  Arguments:
    NAME: Resource name of the page to delete. Format: pages/{page_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}
		deletePageReq.Name = &args[0]

		err = c.DeletePage(ctx, deletePageReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deletePageModularOverrides {
		fn(cmd, &deletePageReq)
	}

	return cmd
}

// start get-asset-link command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAssetLinkOverrides []func(
	*cobra.Command,
	*knowledge.GetAssetLinkRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getAssetLinkModularOverrides []func(
	*cobra.Command,
	*knowledgev1.GetAssetLinkRequest,
)

func newGetAssetLink(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newGetAssetLinkLegacy, newGetAssetLinkModular)
}

func newGetAssetLinkLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getAssetLinkReq knowledge.GetAssetLinkRequest

	cmd.Use = "get-asset-link NAME"
	cmd.Short = `Get an asset link.`
	cmd.Long = `Get an asset link.

  Get an asset link by its full resource name. Table links return the table's
  current FQN and require access to that table. Query and Genie links return
  native UUIDs and require access in the caller's workspace. Returns NOT_FOUND
  if the link is missing or its target identifier cannot be resolved.

  Arguments:
    NAME: Resource name of the link to retrieve. Format:
      pages/{page_id}/asset-link-categories/{category}/asset-links/{link_id}`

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

		getAssetLinkReq.Name = args[0]

		response, err := w.Knowledge.GetAssetLink(ctx, getAssetLinkReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAssetLinkOverrides {
		fn(cmd, &getAssetLinkReq)
	}

	return cmd
}

func newGetAssetLinkModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getAssetLinkReq knowledgev1.GetAssetLinkRequest

	cmd.Use = "get-asset-link NAME"
	cmd.Short = `Get an asset link.`
	cmd.Long = `Get an asset link.

  Get an asset link by its full resource name. Table links return the table's
  current FQN and require access to that table. Query and Genie links return
  native UUIDs and require access in the caller's workspace. Returns NOT_FOUND
  if the link is missing or its target identifier cannot be resolved.

  Arguments:
    NAME: Resource name of the link to retrieve. Format:
      pages/{page_id}/asset-link-categories/{category}/asset-links/{link_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}
		getAssetLinkReq.Name = &args[0]

		response, err := c.GetAssetLink(ctx, getAssetLinkReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getAssetLinkModularOverrides {
		fn(cmd, &getAssetLinkReq)
	}

	return cmd
}

// start get-page command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPageOverrides []func(
	*cobra.Command,
	*knowledge.GetPageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPageModularOverrides []func(
	*cobra.Command,
	*knowledgev1.GetPageRequest,
)

func newGetPage(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newGetPageLegacy, newGetPageModular)
}

func newGetPageLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getPageReq knowledge.GetPageRequest

	cmd.Use = "get-page NAME"
	cmd.Short = `Get a knowledge page.`
	cmd.Long = `Get a knowledge page.

  Get a knowledge page by resource name.

  Returns NOT_FOUND if no page with the given name exists.

  Arguments:
    NAME: Resource name of the page to retrieve. Format: pages/{page_id}`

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

		getPageReq.Name = args[0]

		response, err := w.Knowledge.GetPage(ctx, getPageReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPageOverrides {
		fn(cmd, &getPageReq)
	}

	return cmd
}

func newGetPageModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getPageReq knowledgev1.GetPageRequest

	cmd.Use = "get-page NAME"
	cmd.Short = `Get a knowledge page.`
	cmd.Long = `Get a knowledge page.

  Get a knowledge page by resource name.

  Returns NOT_FOUND if no page with the given name exists.

  Arguments:
    NAME: Resource name of the page to retrieve. Format: pages/{page_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}
		getPageReq.Name = &args[0]

		response, err := c.GetPage(ctx, getPageReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPageModularOverrides {
		fn(cmd, &getPageReq)
	}

	return cmd
}

// start list-pages command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listPagesOverrides []func(
	*cobra.Command,
	*knowledge.ListPagesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listPagesModularOverrides []func(
	*cobra.Command,
	*knowledgev1.ListPagesRequest,
)

func newListPages(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge", newListPagesLegacy, newListPagesModular)
}

func newListPagesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listPagesReq knowledge.ListPagesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listPagesLimit int

	cmd.Flags().StringVar(&listPagesReq.Filter, "filter", listPagesReq.Filter, `Filter clauses with double-quoted values, joined by uppercase AND.`)
	cmd.Flags().IntVar(&listPagesReq.PageSize, "page-size", listPagesReq.PageSize, `Maximum number of pages to return, from 1 to 100.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listPagesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listPagesReq.PageToken, "page-token", listPagesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-pages"
	cmd.Short = `List knowledge pages.`
	cmd.Long = `List knowledge pages.

  List visible knowledge pages in the account, optionally narrowed by domain
  and state. With a domain filter, the caller must administer that domain,
  including through inherited grants. Without a domain filter, including when
  filtering only by state, account-wide Manage Discover or Account Admin
  permission is required. List returns page metadata.`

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

		response := w.Knowledge.ListPages(ctx, listPagesReq)
		if listPagesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listPagesLimit)
		}
		if listPagesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listPagesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listPagesOverrides {
		fn(cmd, &listPagesReq)
	}

	return cmd
}

func newListPagesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listPagesReq knowledgev1.ListPagesRequest
	var listPagesLimit int
	flags.PtrVar(cmd.Flags(), &listPagesReq.Filter, "filter", `Filter clauses with double-quoted values, joined by uppercase AND.`)
	flags.PtrVar(cmd.Flags(), &listPagesReq.PageSize, "page-size", `Maximum number of pages to return, from 1 to 100.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listPagesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listPagesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-pages"
	cmd.Short = `List knowledge pages.`
	cmd.Long = `List knowledge pages.

  List visible knowledge pages in the account, optionally narrowed by domain
  and state. With a domain filter, the caller must administer that domain,
  including through inherited grants. Without a domain filter, including when
  filtering only by state, account-wide Manage Discover or Account Admin
  permission is required. List returns page metadata.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgev1.NewClient)
		if err != nil {
			return err
		}

		if listPagesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listPagesLimit)
		}
		if listPagesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listPagesLimit)
		}
		items := c.ListPagesIter(sdkgo.WithPaginationUserAgent(ctx), listPagesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listPagesModularOverrides {
		fn(cmd, &listPagesReq)
	}

	return cmd
}

// start update-page command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePageOverrides []func(
	*cobra.Command,
	*knowledge.UpdatePageRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePageModularOverrides []func(
	*cobra.Command,
	*knowledgev1.UpdatePageRequest,
)

func newUpdatePage() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePageReq knowledge.UpdatePageRequest
	updatePageReq.Page = knowledge.Page{}
	var updatePageJson flags.JsonFlag

	cmd.Flags().Var(&updatePageJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updatePageReq.Page.Body, "body", updatePageReq.Page.Body, `Page body as Markdown text.`)
	cmd.Flags().StringVar(&updatePageReq.Page.Description, "description", updatePageReq.Page.Description, `Short description of the page.`)
	cmd.Flags().StringVar(&updatePageReq.Page.DisplayName, "display-name", updatePageReq.Page.DisplayName, `Human-readable title, 1 to 200 characters.`)
	cmd.Flags().StringVar(&updatePageReq.Page.Domain, "domain", updatePageReq.Page.Domain, `Resource name of the domain this page belongs to; format domains/{domain_id}.`)
	cmd.Flags().StringVar(&updatePageReq.Page.Name, "name", updatePageReq.Page.Name, `Resource name in the form pages/{page_id}, where page_id is a server-generated UUID.`)
	// TODO: array: owner_ids
	cmd.Flags().Var(&updatePageReq.Page.State, "state", `Lifecycle state. Supported values: [DRAFT, PUBLISHED]`)
	// TODO: array: synonyms

	cmd.Use = "update-page NAME UPDATE_MASK"
	cmd.Short = `Update a knowledge page.`
	cmd.Long = `Update a knowledge page.

  Update an existing knowledge page. For REST, send Page fields directly as the
  JSON body and supply update_mask as a query parameter. The resource name
  identifies the page; omitted mask fields retain their stored values.

  Errors: INVALID_PARAMETER_VALUE (field validation or a nonexistent target
  domain), NOT_FOUND (the page does not exist), ALREADY_EXISTS (a rename or
  domain change would collide with another published page), PERMISSION_DENIED
  (insufficient permissions), RESOURCE_EXHAUSTED, ABORTED, INTERNAL_ERROR.

  Arguments:
    NAME: Resource name in the form pages/{page_id}, where page_id is a
      server-generated UUID. Omit on create; required to identify the page on
      update. Get and Delete also address pages by this full resource name.
    UPDATE_MASK: Nonempty set of Page fields to update. Supported paths are domain,
      display_name, body, synonyms, description, state, and
      owner_ids, without a page. prefix. Wildcards and server-assigned
      fields are not supported. In REST requests, pass a comma-separated query
      parameter, for example update_mask=display_name,body. There is no
      implicit update of all fields.`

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

		if cmd.Flags().Changed("json") {
			diags := updatePageJson.Unmarshal(&updatePageReq.Page)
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
		updatePageReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updatePageReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.Knowledge.UpdatePage(ctx, updatePageReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePageOverrides {
		fn(cmd, &updatePageReq)
	}

	return cmd
}

// end service Knowledge

// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package consumer_installations

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/marketplace"
	marketplaces "github.com/databricks/sdk-go/marketplaces/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "consumer-installations",
	Short:   `Installations are entities that allow consumers to interact with Databricks Marketplace listings.`,
	GroupID: "marketplace",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Installations are entities that allow consumers to interact with Databricks
  Marketplace listings.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	createCmd := newCreate(ctx)
	root.RegisterGenerateSkeleton[marketplace.CreateInstallationRequest](createCmd)
	cmd.AddCommand(createCmd)
	cmd.AddCommand(newDelete(ctx))
	cmd.AddCommand(newList(ctx))
	cmd.AddCommand(newListListingInstallations(ctx))
	updateCmd := newUpdate(ctx)
	root.RegisterGenerateSkeleton[marketplace.UpdateInstallationRequest](updateCmd)
	cmd.AddCommand(updateCmd)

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
	*marketplace.CreateInstallationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createModularOverrides []func(
	*cobra.Command,
	*marketplaces.CreateInstallationRequest,
)

func newCreate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "consumer-installations", newCreateLegacy, newCreateModular)
}

func newCreateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createReq marketplace.CreateInstallationRequest
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: accepted_consumer_terms
	cmd.Flags().StringVar(&createReq.CatalogName, "catalog-name", createReq.CatalogName, ``)
	cmd.Flags().Var(&createReq.RecipientType, "recipient-type", `Supported values: [DELTA_SHARING_RECIPIENT_TYPE_DATABRICKS, DELTA_SHARING_RECIPIENT_TYPE_OPEN]`)
	// TODO: complex arg: repo_detail
	cmd.Flags().StringVar(&createReq.ShareName, "share-name", createReq.ShareName, ``)

	cmd.Use = "create LISTING_ID"
	cmd.Short = `Install from a listing.`
	cmd.Long = `Install from a listing.

  Install payload associated with a Databricks Marketplace listing.`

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
		createReq.ListingId = args[0]

		response, err := w.ConsumerInstallations.Create(ctx, createReq)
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

	var createReq marketplaces.CreateInstallationRequest
	var createJson flags.JsonFlag

	cmd.Flags().Var(&createJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createReq.CatalogName, "catalog-name", ``)
	flags.EnumVar(cmd.Flags(), &createReq.RecipientType, "recipient-type", "DeltaSharingRecipientType", `Supported values: [DELTA_SHARING_RECIPIENT_TYPE_DATABRICKS, DELTA_SHARING_RECIPIENT_TYPE_OPEN]`, "DELTA_SHARING_RECIPIENT_TYPE_DATABRICKS", "DELTA_SHARING_RECIPIENT_TYPE_OPEN")
	flags.PtrVar(cmd.Flags(), &createReq.ShareName, "share-name", ``)

	cmd.Use = "create LISTING_ID"
	cmd.Short = `Install from a listing.`
	cmd.Long = `Install from a listing.

  Install payload associated with a Databricks Marketplace listing.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, marketplaces.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createJson, &createReq, &climodMapping, "marketplaces/v1.CreateInstallationRequest")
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
		createReq.ListingId = &args[0]

		response, err := c.InstallListing(ctx, createReq)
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
	*marketplace.DeleteInstallationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteModularOverrides []func(
	*cobra.Command,
	*marketplaces.DeleteInstallationRequest,
)

func newDelete(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "consumer-installations", newDeleteLegacy, newDeleteModular)
}

func newDeleteLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteReq marketplace.DeleteInstallationRequest

	cmd.Use = "delete LISTING_ID INSTALLATION_ID"
	cmd.Short = `Uninstall from a listing.`
	cmd.Long = `Uninstall from a listing.

  Uninstall an installation associated with a Databricks Marketplace listing.`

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

		deleteReq.ListingId = args[0]
		deleteReq.InstallationId = args[1]

		err = w.ConsumerInstallations.Delete(ctx, deleteReq)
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

	var deleteReq marketplaces.DeleteInstallationRequest

	cmd.Use = "delete LISTING_ID INSTALLATION_ID"
	cmd.Short = `Uninstall from a listing.`
	cmd.Long = `Uninstall from a listing.

  Uninstall an installation associated with a Databricks Marketplace listing.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, marketplaces.NewClient)
		if err != nil {
			return err
		}
		deleteReq.ListingId = &args[0]
		deleteReq.InstallationId = &args[1]

		_, err = c.UninstallListing(ctx, deleteReq)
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

// start list command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listOverrides []func(
	*cobra.Command,
	*marketplace.ListAllInstallationsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listModularOverrides []func(
	*cobra.Command,
	*marketplaces.ListInstallationsRequest,
)

func newList(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "consumer-installations", newListLegacy, newListModular)
}

func newListLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listReq marketplace.ListAllInstallationsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listLimit int

	cmd.Flags().IntVar(&listReq.PageSize, "page-size", listReq.PageSize, ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listReq.PageToken, "page-token", listReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list"
	cmd.Short = `List all installations.`
	cmd.Long = `List all installations.

  List all installations across all listings.`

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

		response := w.ConsumerInstallations.List(ctx, listReq)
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

	var listReq marketplaces.ListInstallationsRequest
	var listLimit int
	flags.PtrVar(cmd.Flags(), &listReq.PageSize, "page-size", ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list"
	cmd.Short = `List all installations.`
	cmd.Long = `List all installations.

  List all installations across all listings.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, marketplaces.NewClient)
		if err != nil {
			return err
		}

		if listLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listLimit)
		}
		if listLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listLimit)
		}
		items := c.ListInstallationsIter(sdkgo.WithPaginationUserAgent(ctx), listReq)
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

// start list-listing-installations command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listListingInstallationsOverrides []func(
	*cobra.Command,
	*marketplace.ListInstallationsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listListingInstallationsModularOverrides []func(
	*cobra.Command,
	*marketplaces.GetInstallationDetailsRequest,
)

func newListListingInstallations(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "consumer-installations", newListListingInstallationsLegacy, newListListingInstallationsModular)
}

func newListListingInstallationsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listListingInstallationsReq marketplace.ListInstallationsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listListingInstallationsLimit int

	cmd.Flags().IntVar(&listListingInstallationsReq.PageSize, "page-size", listListingInstallationsReq.PageSize, ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listListingInstallationsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listListingInstallationsReq.PageToken, "page-token", listListingInstallationsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-listing-installations LISTING_ID"
	cmd.Short = `List installations for a listing.`
	cmd.Long = `List installations for a listing.

  List all installations for a particular listing.`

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

		listListingInstallationsReq.ListingId = args[0]

		response := w.ConsumerInstallations.ListListingInstallations(ctx, listListingInstallationsReq)
		if listListingInstallationsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listListingInstallationsLimit)
		}
		if listListingInstallationsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listListingInstallationsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listListingInstallationsOverrides {
		fn(cmd, &listListingInstallationsReq)
	}

	return cmd
}

func newListListingInstallationsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listListingInstallationsReq marketplaces.GetInstallationDetailsRequest
	var listListingInstallationsLimit int
	flags.PtrVar(cmd.Flags(), &listListingInstallationsReq.PageSize, "page-size", ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listListingInstallationsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listListingInstallationsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-listing-installations LISTING_ID"
	cmd.Short = `List installations for a listing.`
	cmd.Long = `List installations for a listing.

  List all installations for a particular listing.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, marketplaces.NewClient)
		if err != nil {
			return err
		}
		listListingInstallationsReq.ListingId = &args[0]

		if listListingInstallationsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listListingInstallationsLimit)
		}
		if listListingInstallationsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listListingInstallationsLimit)
		}
		items := c.GetInstallationDetailsIter(sdkgo.WithPaginationUserAgent(ctx), listListingInstallationsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listListingInstallationsModularOverrides {
		fn(cmd, &listListingInstallationsReq)
	}

	return cmd
}

// start update command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateOverrides []func(
	*cobra.Command,
	*marketplace.UpdateInstallationRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateModularOverrides []func(
	*cobra.Command,
	*marketplaces.UpdateInstallationRequest,
)

func newUpdate(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "consumer-installations", newUpdateLegacy, newUpdateModular)
}

func newUpdateLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateReq marketplace.UpdateInstallationRequest
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&updateReq.RotateToken, "rotate-token", updateReq.RotateToken, ``)

	cmd.Use = "update LISTING_ID INSTALLATION_ID"
	cmd.Short = `Update an installation.`
	cmd.Long = `Update an installation.

  This is a update API that will update the part of the fields defined in the
  installation table as well as interact with external services according to the
  fields not included in the installation table 1. the token will be rotate if
  the rotateToken flag is true 2. the token will be forcibly rotate if the
  rotateToken flag is true and the tokenInfo field is empty`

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
		} else {
			return errors.New("please provide command input in JSON format by specifying the --json flag")
		}
		updateReq.ListingId = args[0]
		updateReq.InstallationId = args[1]

		response, err := w.ConsumerInstallations.Update(ctx, updateReq)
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

	var updateReq marketplaces.UpdateInstallationRequest
	var updateJson flags.JsonFlag

	cmd.Flags().Var(&updateJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateReq.RotateToken, "rotate-token", ``)

	cmd.Use = "update LISTING_ID INSTALLATION_ID"
	cmd.Short = `Update an installation.`
	cmd.Long = `Update an installation.

  This is a update API that will update the part of the fields defined in the
  installation table as well as interact with external services according to the
  fields not included in the installation table 1. the token will be rotate if
  the rotateToken flag is true 2. the token will be forcibly rotate if the
  rotateToken flag is true and the tokenInfo field is empty`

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
		c, err := sdkgo.NewClient(ctx, w.Config, marketplaces.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateJson, &updateReq, &climodMapping, "marketplaces/v1.UpdateInstallationRequest")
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
		updateReq.ListingId = &args[0]
		updateReq.InstallationId = &args[1]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if updateReq.Installation == nil {
			updateReq.Installation = new(marketplaces.InstallationDetail)
		}

		response, err := c.UpdateInstallationDetail(ctx, updateReq)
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

// end service ConsumerInstallations

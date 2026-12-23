// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package data_classification

import (
	"context"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/common/types/fieldmask"
	"github.com/databricks/databricks-sdk-go/service/dataclassification"
	dataclassificationv1 "github.com/databricks/sdk-go/dataclassification/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "data-classification",
	Short:   `Manage data classification for Unity Catalog catalogs.`,
	GroupID: "dataclassification",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Manage data classification for Unity Catalog catalogs. Data classification
  automatically identifies and tags sensitive data (PII) in Unity Catalog
  tables. Each catalog can have at most one configuration resource that controls
  scanning behavior and auto-tagging rules.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateCatalogConfig(ctx))
	cmd.AddCommand(newDeleteCatalogConfig(ctx))
	cmd.AddCommand(newGetCatalogConfig(ctx))
	cmd.AddCommand(newRescanCatalog(ctx))
	cmd.AddCommand(newUpdateCatalogConfig())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-catalog-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCatalogConfigOverrides []func(
	*cobra.Command,
	*dataclassification.CreateCatalogConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCatalogConfigModularOverrides []func(
	*cobra.Command,
	*dataclassificationv1.CreateCatalogConfigRequest,
)

func newCreateCatalogConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-classification", newCreateCatalogConfigLegacy, newCreateCatalogConfigModular)
}

func newCreateCatalogConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCatalogConfigReq dataclassification.CreateCatalogConfigRequest
	createCatalogConfigReq.CatalogConfig = dataclassification.CatalogConfig{}
	var createCatalogConfigJson flags.JsonFlag

	cmd.Flags().Var(&createCatalogConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: auto_tag_configs
	// TODO: complex arg: excluded_schemas
	// TODO: complex arg: included_schemas
	cmd.Flags().StringVar(&createCatalogConfigReq.CatalogConfig.Name, "name", createCatalogConfigReq.CatalogConfig.Name, `Resource name in the format: catalogs/{catalog_name}/config.`)

	cmd.Use = "create-catalog-config PARENT"
	cmd.Short = `Create config for a catalog.`
	cmd.Long = `Create config for a catalog.

  Create Data Classification configuration for a catalog.

  Creates a new config resource, which enables Data Classification for the
  specified catalog. The catalog must not already have a config. Creating the
  config starts a scan of the selected schemas and schedules recurring scans.

  Arguments:
    PARENT: Name of the catalog to enable, in the format catalogs/{catalog_name}.`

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
			diags := createCatalogConfigJson.Unmarshal(&createCatalogConfigReq.CatalogConfig)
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
		createCatalogConfigReq.Parent = args[0]

		response, err := w.DataClassification.CreateCatalogConfig(ctx, createCatalogConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCatalogConfigOverrides {
		fn(cmd, &createCatalogConfigReq)
	}

	return cmd
}

func newCreateCatalogConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCatalogConfigReq dataclassificationv1.CreateCatalogConfigRequest
	createCatalogConfigReq.CatalogConfig = &dataclassificationv1.CatalogConfig{}
	var createCatalogConfigJson flags.JsonFlag

	cmd.Flags().Var(&createCatalogConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createCatalogConfigReq.CatalogConfig.Name, "name", `Resource name in the format: catalogs/{catalog_name}/config.`)

	cmd.Use = "create-catalog-config PARENT"
	cmd.Short = `Create config for a catalog.`
	cmd.Long = `Create config for a catalog.

  Create Data Classification configuration for a catalog.

  Creates a new config resource, which enables Data Classification for the
  specified catalog. The catalog must not already have a config. Creating the
  config starts a scan of the selected schemas and schedules recurring scans.

  Arguments:
    PARENT: Name of the catalog to enable, in the format catalogs/{catalog_name}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataclassificationv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCatalogConfigJson, createCatalogConfigReq.CatalogConfig, &climodMapping, "dataclassification/v1.CatalogConfig")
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
		createCatalogConfigReq.Parent = &args[0]

		response, err := c.CreateCatalogConfig(ctx, createCatalogConfigReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCatalogConfigModularOverrides {
		fn(cmd, &createCatalogConfigReq)
	}

	return cmd
}

// start delete-catalog-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCatalogConfigOverrides []func(
	*cobra.Command,
	*dataclassification.DeleteCatalogConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCatalogConfigModularOverrides []func(
	*cobra.Command,
	*dataclassificationv1.DeleteCatalogConfigRequest,
)

func newDeleteCatalogConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-classification", newDeleteCatalogConfigLegacy, newDeleteCatalogConfigModular)
}

func newDeleteCatalogConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCatalogConfigReq dataclassification.DeleteCatalogConfigRequest

	cmd.Use = "delete-catalog-config NAME"
	cmd.Short = `Delete config for a catalog.`
	cmd.Long = `Delete config for a catalog.

  Delete Data Classification configuration for a catalog.

  Deleting the config disables Data Classification for the catalog and stops its
  scheduled scans. Tags that auto-tagging already applied to columns are not
  removed. Deleting a config that does not exist succeeds.

  Arguments:
    NAME: Resource name of the config, in the format catalogs/{catalog_name}/config.`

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

		deleteCatalogConfigReq.Name = args[0]

		err = w.DataClassification.DeleteCatalogConfig(ctx, deleteCatalogConfigReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCatalogConfigOverrides {
		fn(cmd, &deleteCatalogConfigReq)
	}

	return cmd
}

func newDeleteCatalogConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCatalogConfigReq dataclassificationv1.DeleteCatalogConfigRequest

	cmd.Use = "delete-catalog-config NAME"
	cmd.Short = `Delete config for a catalog.`
	cmd.Long = `Delete config for a catalog.

  Delete Data Classification configuration for a catalog.

  Deleting the config disables Data Classification for the catalog and stops its
  scheduled scans. Tags that auto-tagging already applied to columns are not
  removed. Deleting a config that does not exist succeeds.

  Arguments:
    NAME: Resource name of the config, in the format catalogs/{catalog_name}/config.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataclassificationv1.NewClient)
		if err != nil {
			return err
		}
		deleteCatalogConfigReq.Name = &args[0]

		err = c.DeleteCatalogConfig(ctx, deleteCatalogConfigReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCatalogConfigModularOverrides {
		fn(cmd, &deleteCatalogConfigReq)
	}

	return cmd
}

// start get-catalog-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCatalogConfigOverrides []func(
	*cobra.Command,
	*dataclassification.GetCatalogConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCatalogConfigModularOverrides []func(
	*cobra.Command,
	*dataclassificationv1.GetCatalogConfigRequest,
)

func newGetCatalogConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-classification", newGetCatalogConfigLegacy, newGetCatalogConfigModular)
}

func newGetCatalogConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getCatalogConfigReq dataclassification.GetCatalogConfigRequest

	cmd.Use = "get-catalog-config NAME"
	cmd.Short = `Get config for a catalog.`
	cmd.Long = `Get config for a catalog.

  Get the Data Classification configuration for a catalog.

  Arguments:
    NAME: Resource name of the config, in the format catalogs/{catalog_name}/config.`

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

		getCatalogConfigReq.Name = args[0]

		response, err := w.DataClassification.GetCatalogConfig(ctx, getCatalogConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCatalogConfigOverrides {
		fn(cmd, &getCatalogConfigReq)
	}

	return cmd
}

func newGetCatalogConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getCatalogConfigReq dataclassificationv1.GetCatalogConfigRequest

	cmd.Use = "get-catalog-config NAME"
	cmd.Short = `Get config for a catalog.`
	cmd.Long = `Get config for a catalog.

  Get the Data Classification configuration for a catalog.

  Arguments:
    NAME: Resource name of the config, in the format catalogs/{catalog_name}/config.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataclassificationv1.NewClient)
		if err != nil {
			return err
		}
		getCatalogConfigReq.Name = &args[0]

		response, err := c.GetCatalogConfig(ctx, getCatalogConfigReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCatalogConfigModularOverrides {
		fn(cmd, &getCatalogConfigReq)
	}

	return cmd
}

// start rescan-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var rescanCatalogOverrides []func(
	*cobra.Command,
	*dataclassification.RescanCatalogRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var rescanCatalogModularOverrides []func(
	*cobra.Command,
	*dataclassificationv1.RescanCatalogRequest,
)

func newRescanCatalog(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-classification", newRescanCatalogLegacy, newRescanCatalogModular)
}

func newRescanCatalogLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var rescanCatalogReq dataclassification.RescanCatalogRequest

	cmd.Use = "rescan-catalog NAME"
	cmd.Short = `*Beta* Rescan a catalog.`
	cmd.Long = `This command is in Beta and may change without notice.

Rescan a catalog.

  Rescan the tables in a catalog's Data Classification scope that changed since
  their last scan.

  The rescan uses the catalog's current classifiers, follows its schema
  selection, and skips tables and columns tagged to skip scanning. Tables with
  no commits since their last scan are skipped. Views and tables without a Delta
  commit history keep their regular rescan schedule. The call returns once the
  rescan is scheduled; scanning runs in the background. If a scan of the catalog
  is running, the call cancels it and starts a new run. - Data Classification
  must be enabled for the catalog. - The call must come from the workspace where
  Data Classification was enabled.

  Arguments:
    NAME: Resource name of the catalog, in the format: catalogs/{catalog_name}.`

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

		rescanCatalogReq.Name = args[0]

		response, err := w.DataClassification.RescanCatalog(ctx, rescanCatalogReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range rescanCatalogOverrides {
		fn(cmd, &rescanCatalogReq)
	}

	return cmd
}

func newRescanCatalogModular() *cobra.Command {
	cmd := &cobra.Command{}

	var rescanCatalogReq dataclassificationv1.RescanCatalogRequest

	cmd.Use = "rescan-catalog NAME"
	cmd.Short = `*Beta* Rescan a catalog.`
	cmd.Long = `This command is in Beta and may change without notice.

Rescan a catalog.

  Rescan the tables in a catalog's Data Classification scope that changed since
  their last scan.

  The rescan uses the catalog's current classifiers, follows its schema
  selection, and skips tables and columns tagged to skip scanning. Tables with
  no commits since their last scan are skipped. Views and tables without a Delta
  commit history keep their regular rescan schedule. The call returns once the
  rescan is scheduled; scanning runs in the background. If a scan of the catalog
  is running, the call cancels it and starts a new run. - Data Classification
  must be enabled for the catalog. - The call must come from the workspace where
  Data Classification was enabled.

  Arguments:
    NAME: Resource name of the catalog, in the format: catalogs/{catalog_name}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataclassificationv1.NewClient)
		if err != nil {
			return err
		}
		rescanCatalogReq.Name = &args[0]

		response, err := c.RescanCatalog(ctx, rescanCatalogReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range rescanCatalogModularOverrides {
		fn(cmd, &rescanCatalogReq)
	}

	return cmd
}

// start update-catalog-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCatalogConfigOverrides []func(
	*cobra.Command,
	*dataclassification.UpdateCatalogConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCatalogConfigModularOverrides []func(
	*cobra.Command,
	*dataclassificationv1.UpdateCatalogConfigRequest,
)

func newUpdateCatalogConfig() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCatalogConfigReq dataclassification.UpdateCatalogConfigRequest
	updateCatalogConfigReq.CatalogConfig = dataclassification.CatalogConfig{}
	var updateCatalogConfigJson flags.JsonFlag

	cmd.Flags().Var(&updateCatalogConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: auto_tag_configs
	// TODO: complex arg: excluded_schemas
	// TODO: complex arg: included_schemas
	cmd.Flags().StringVar(&updateCatalogConfigReq.CatalogConfig.Name, "name", updateCatalogConfigReq.CatalogConfig.Name, `Resource name in the format: catalogs/{catalog_name}/config.`)

	cmd.Use = "update-catalog-config NAME UPDATE_MASK"
	cmd.Short = `Update config for a catalog.`
	cmd.Long = `Update config for a catalog.

  Update the Data Classification configuration for a catalog.

  The config must already exist for the catalog. Only the fields named in
  update_mask change; the other fields keep their current values.

  Arguments:
    NAME: Resource name in the format: catalogs/{catalog_name}/config.
    UPDATE_MASK: Comma-separated list of the fields of catalog_config to update, for
      example included_schemas, auto_tag_configs, or mode.`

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
			diags := updateCatalogConfigJson.Unmarshal(&updateCatalogConfigReq.CatalogConfig)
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
		updateCatalogConfigReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateCatalogConfigReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.DataClassification.UpdateCatalogConfig(ctx, updateCatalogConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCatalogConfigOverrides {
		fn(cmd, &updateCatalogConfigReq)
	}

	return cmd
}

// end service DataClassification

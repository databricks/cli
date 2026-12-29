// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package data_quality

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	dataqualityv1 "github.com/databricks/sdk-go/dataquality/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "data-quality",
	Short:   `Manage the data quality of Unity Catalog objects (currently support schema and table).`,
	GroupID: "dataquality",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Manage the data quality of Unity Catalog objects (currently support schema
  and table)`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCancelRefresh(ctx))
	cmd.AddCommand(newCreateMonitor(ctx))
	cmd.AddCommand(newCreateRefresh(ctx))
	cmd.AddCommand(newDeleteMonitor(ctx))
	cmd.AddCommand(newDeleteRefresh(ctx))
	cmd.AddCommand(newGetMonitor(ctx))
	cmd.AddCommand(newGetRefresh(ctx))
	cmd.AddCommand(newListMonitor(ctx))
	cmd.AddCommand(newListRefresh(ctx))
	cmd.AddCommand(newUpdateMonitor())
	cmd.AddCommand(newUpdateRefresh())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start cancel-refresh command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelRefreshOverrides []func(
	*cobra.Command,
	*dataquality.CancelRefreshRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelRefreshModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.CancelRefreshRequest,
)

func newCancelRefresh(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newCancelRefreshLegacy, newCancelRefreshModular)
}

func newCancelRefreshLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelRefreshReq dataquality.CancelRefreshRequest

	cmd.Use = "cancel-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID"
	cmd.Short = `Cancel a refresh.`
	cmd.Long = `Cancel a refresh.

  Cancels a data quality monitor refresh. Currently only supported for the
  table object_type. The call must be made in the same workspace as where
  the monitor was created.

  The caller must have either of the following sets of permissions: 1.
  **MANAGE** and **USE_CATALOG** on the table's parent catalog. 2.
  **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.`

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

		cancelRefreshReq.ObjectType = args[0]
		cancelRefreshReq.ObjectId = args[1]
		_, err = fmt.Sscan(args[2], &cancelRefreshReq.RefreshId)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}

		response, err := w.DataQuality.CancelRefresh(ctx, cancelRefreshReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelRefreshOverrides {
		fn(cmd, &cancelRefreshReq)
	}

	return cmd
}

func newCancelRefreshModular() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelRefreshReq dataqualityv1.CancelRefreshRequest

	cmd.Use = "cancel-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID"
	cmd.Short = `Cancel a refresh.`
	cmd.Long = `Cancel a refresh.

  Cancels a data quality monitor refresh. Currently only supported for the
  table object_type. The call must be made in the same workspace as where
  the monitor was created.

  The caller must have either of the following sets of permissions: 1.
  **MANAGE** and **USE_CATALOG** on the table's parent catalog. 2.
  **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		cancelRefreshReq.ObjectType = &args[0]
		cancelRefreshReq.ObjectId = &args[1]
		var refreshIdArg int64
		_, err = fmt.Sscan(args[2], &refreshIdArg)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}
		cancelRefreshReq.RefreshId = &refreshIdArg

		response, err := c.CancelRefresh(ctx, cancelRefreshReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelRefreshModularOverrides {
		fn(cmd, &cancelRefreshReq)
	}

	return cmd
}

// start create-monitor command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMonitorOverrides []func(
	*cobra.Command,
	*dataquality.CreateMonitorRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createMonitorModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.CreateMonitorRequest,
)

func newCreateMonitor(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newCreateMonitorLegacy, newCreateMonitorModular)
}

func newCreateMonitorLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createMonitorReq dataquality.CreateMonitorRequest
	createMonitorReq.Monitor = dataquality.Monitor{}
	var createMonitorJson flags.JsonFlag

	cmd.Flags().Var(&createMonitorJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: anomaly_detection_config
	// TODO: complex arg: data_profiling_config

	cmd.Use = "create-monitor OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Create a monitor.`
	cmd.Long = `Create a monitor.

  Create a data quality monitor on a Unity Catalog object. The caller must
  provide either anomaly_detection_config for a schema monitor or
  data_profiling_config for a table monitor.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on the
  table 2. **USE_CATALOG** on the table's parent catalog, **MANAGE** and
  **USE_SCHEMA** on the table's parent schema, and **SELECT** on the table. 3.
  **USE_CATALOG** on the table's parent catalog, **USE_SCHEMA** on the table's
  parent schema, and **MANAGE** and **SELECT** on the table.

  Workspace assets, such as the dashboard, will be created in the workspace
  where this call was made.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'object_type', 'object_id' in your JSON input")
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
			diags := createMonitorJson.Unmarshal(&createMonitorReq.Monitor)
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
			createMonitorReq.Monitor.ObjectType = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createMonitorReq.Monitor.ObjectId = args[1]
		}

		response, err := w.DataQuality.CreateMonitor(ctx, createMonitorReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMonitorOverrides {
		fn(cmd, &createMonitorReq)
	}

	return cmd
}

func newCreateMonitorModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createMonitorReq dataqualityv1.CreateMonitorRequest
	createMonitorReq.Monitor = &dataqualityv1.Monitor{}
	var createMonitorJson flags.JsonFlag

	cmd.Flags().Var(&createMonitorJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-monitor OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Create a monitor.`
	cmd.Long = `Create a monitor.

  Create a data quality monitor on a Unity Catalog object. The caller must
  provide either anomaly_detection_config for a schema monitor or
  data_profiling_config for a table monitor.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on the
  table 2. **USE_CATALOG** on the table's parent catalog, **MANAGE** and
  **USE_SCHEMA** on the table's parent schema, and **SELECT** on the table. 3.
  **USE_CATALOG** on the table's parent catalog, **USE_SCHEMA** on the table's
  parent schema, and **MANAGE** and **SELECT** on the table.

  Workspace assets, such as the dashboard, will be created in the workspace
  where this call was made.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'object_type', 'object_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createMonitorJson, createMonitorReq.Monitor, &climodMapping, "dataquality/v1.Monitor")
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
			createMonitorReq.Monitor.ObjectType = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createMonitorReq.Monitor.ObjectId = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createMonitorReq.Monitor.ObjectId == nil {
			createMonitorReq.Monitor.ObjectId = new(string)
		}
		if createMonitorReq.Monitor.ObjectType == nil {
			createMonitorReq.Monitor.ObjectType = new(string)
		}

		response, err := c.CreateMonitor(ctx, createMonitorReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createMonitorModularOverrides {
		fn(cmd, &createMonitorReq)
	}

	return cmd
}

// start create-refresh command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRefreshOverrides []func(
	*cobra.Command,
	*dataquality.CreateRefreshRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRefreshModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.CreateRefreshRequest,
)

func newCreateRefresh(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newCreateRefreshLegacy, newCreateRefreshModular)
}

func newCreateRefreshLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createRefreshReq dataquality.CreateRefreshRequest
	createRefreshReq.Refresh = dataquality.Refresh{}
	var createRefreshJson flags.JsonFlag

	cmd.Flags().Var(&createRefreshJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-refresh OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Create a refresh.`
	cmd.Long = `Create a refresh.

  Creates a refresh. Currently only supported for the table object_type. The
  call must be made in the same workspace as where the monitor was created.

  The caller must have either of the following sets of permissions: 1.
  **MANAGE** and **USE_CATALOG** on the table's parent catalog. 2.
  **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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
			diags := createRefreshJson.Unmarshal(&createRefreshReq.Refresh)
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
		createRefreshReq.ObjectType = args[0]
		createRefreshReq.ObjectId = args[1]

		response, err := w.DataQuality.CreateRefresh(ctx, createRefreshReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRefreshOverrides {
		fn(cmd, &createRefreshReq)
	}

	return cmd
}

func newCreateRefreshModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createRefreshReq dataqualityv1.CreateRefreshRequest
	createRefreshReq.Refresh = &dataqualityv1.Refresh{}
	var createRefreshJson flags.JsonFlag

	cmd.Flags().Var(&createRefreshJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-refresh OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Create a refresh.`
	cmd.Long = `Create a refresh.

  Creates a refresh. Currently only supported for the table object_type. The
  call must be made in the same workspace as where the monitor was created.

  The caller must have either of the following sets of permissions: 1.
  **MANAGE** and **USE_CATALOG** on the table's parent catalog. 2.
  **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createRefreshJson, createRefreshReq.Refresh, &climodMapping, "dataquality/v1.Refresh")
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
		createRefreshReq.Refresh.ObjectType = &args[0]
		createRefreshReq.Refresh.ObjectId = &args[1]

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createRefreshReq.Refresh.ObjectId == nil {
			createRefreshReq.Refresh.ObjectId = new(string)
		}
		if createRefreshReq.Refresh.ObjectType == nil {
			createRefreshReq.Refresh.ObjectType = new(string)
		}

		response, err := c.CreateRefresh(ctx, createRefreshReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRefreshModularOverrides {
		fn(cmd, &createRefreshReq)
	}

	return cmd
}

// start delete-monitor command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMonitorOverrides []func(
	*cobra.Command,
	*dataquality.DeleteMonitorRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteMonitorModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.DeleteMonitorRequest,
)

func newDeleteMonitor(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newDeleteMonitorLegacy, newDeleteMonitorModular)
}

func newDeleteMonitorLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMonitorReq dataquality.DeleteMonitorRequest

	cmd.Use = "delete-monitor OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Delete a monitor.`
	cmd.Long = `Delete a monitor.

  Delete a data quality monitor on a Unity Catalog object.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  Note that the metric tables and dashboard will not be deleted as part of this
  call; those assets must be manually cleaned up (if desired).

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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

		deleteMonitorReq.ObjectType = args[0]
		deleteMonitorReq.ObjectId = args[1]

		err = w.DataQuality.DeleteMonitor(ctx, deleteMonitorReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMonitorOverrides {
		fn(cmd, &deleteMonitorReq)
	}

	return cmd
}

func newDeleteMonitorModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteMonitorReq dataqualityv1.DeleteMonitorRequest

	cmd.Use = "delete-monitor OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Delete a monitor.`
	cmd.Long = `Delete a monitor.

  Delete a data quality monitor on a Unity Catalog object.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  Note that the metric tables and dashboard will not be deleted as part of this
  call; those assets must be manually cleaned up (if desired).

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		deleteMonitorReq.ObjectType = &args[0]
		deleteMonitorReq.ObjectId = &args[1]

		err = c.DeleteMonitor(ctx, deleteMonitorReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteMonitorModularOverrides {
		fn(cmd, &deleteMonitorReq)
	}

	return cmd
}

// start delete-refresh command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRefreshOverrides []func(
	*cobra.Command,
	*dataquality.DeleteRefreshRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRefreshModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.DeleteRefreshRequest,
)

func newDeleteRefresh(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newDeleteRefreshLegacy, newDeleteRefreshModular)
}

func newDeleteRefreshLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRefreshReq dataquality.DeleteRefreshRequest

	cmd.Use = "delete-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID"
	cmd.Short = `Delete a refresh.`
	cmd.Long = `Delete a refresh.

  (Unimplemented) Delete a refresh

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.`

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

		deleteRefreshReq.ObjectType = args[0]
		deleteRefreshReq.ObjectId = args[1]
		_, err = fmt.Sscan(args[2], &deleteRefreshReq.RefreshId)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}

		err = w.DataQuality.DeleteRefresh(ctx, deleteRefreshReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRefreshOverrides {
		fn(cmd, &deleteRefreshReq)
	}

	return cmd
}

func newDeleteRefreshModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRefreshReq dataqualityv1.DeleteRefreshRequest

	cmd.Use = "delete-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID"
	cmd.Short = `Delete a refresh.`
	cmd.Long = `Delete a refresh.

  (Unimplemented) Delete a refresh

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		deleteRefreshReq.ObjectType = &args[0]
		deleteRefreshReq.ObjectId = &args[1]
		var refreshIdArg int64
		_, err = fmt.Sscan(args[2], &refreshIdArg)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}
		deleteRefreshReq.RefreshId = &refreshIdArg

		err = c.DeleteRefresh(ctx, deleteRefreshReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRefreshModularOverrides {
		fn(cmd, &deleteRefreshReq)
	}

	return cmd
}

// start get-monitor command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMonitorOverrides []func(
	*cobra.Command,
	*dataquality.GetMonitorRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getMonitorModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.GetMonitorRequest,
)

func newGetMonitor(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newGetMonitorLegacy, newGetMonitorModular)
}

func newGetMonitorLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getMonitorReq dataquality.GetMonitorRequest

	cmd.Use = "get-monitor OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Read a monitor.`
	cmd.Long = `Read a monitor.

  Read a data quality monitor on a Unity Catalog object.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **USE_SCHEMA**
  on the schema.

  The returned information includes configuration values on the entity and
  parent entity as well as information on assets created by the monitor. Some
  information (e.g. dashboard) may be filtered out if the caller is in a
  different workspace than where the monitor was created.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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

		getMonitorReq.ObjectType = args[0]
		getMonitorReq.ObjectId = args[1]

		response, err := w.DataQuality.GetMonitor(ctx, getMonitorReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMonitorOverrides {
		fn(cmd, &getMonitorReq)
	}

	return cmd
}

func newGetMonitorModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getMonitorReq dataqualityv1.GetMonitorRequest

	cmd.Use = "get-monitor OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Read a monitor.`
	cmd.Long = `Read a monitor.

  Read a data quality monitor on a Unity Catalog object.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **USE_SCHEMA**
  on the schema.

  The returned information includes configuration values on the entity and
  parent entity as well as information on assets created by the monitor. Some
  information (e.g. dashboard) may be filtered out if the caller is in a
  different workspace than where the monitor was created.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		getMonitorReq.ObjectType = &args[0]
		getMonitorReq.ObjectId = &args[1]

		response, err := c.GetMonitor(ctx, getMonitorReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getMonitorModularOverrides {
		fn(cmd, &getMonitorReq)
	}

	return cmd
}

// start get-refresh command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRefreshOverrides []func(
	*cobra.Command,
	*dataquality.GetRefreshRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRefreshModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.GetRefreshRequest,
)

func newGetRefresh(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newGetRefreshLegacy, newGetRefreshModular)
}

func newGetRefreshLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getRefreshReq dataquality.GetRefreshRequest

	cmd.Use = "get-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID"
	cmd.Short = `Get a refresh.`
	cmd.Long = `Get a refresh.

  Get data quality monitor refresh. The call must be made in the same workspace
  as where the monitor was created.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **USE_SCHEMA**
  on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.`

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

		getRefreshReq.ObjectType = args[0]
		getRefreshReq.ObjectId = args[1]
		_, err = fmt.Sscan(args[2], &getRefreshReq.RefreshId)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}

		response, err := w.DataQuality.GetRefresh(ctx, getRefreshReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRefreshOverrides {
		fn(cmd, &getRefreshReq)
	}

	return cmd
}

func newGetRefreshModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getRefreshReq dataqualityv1.GetRefreshRequest

	cmd.Use = "get-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID"
	cmd.Short = `Get a refresh.`
	cmd.Long = `Get a refresh.

  Get data quality monitor refresh. The call must be made in the same workspace
  as where the monitor was created.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **USE_SCHEMA**
  on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		getRefreshReq.ObjectType = &args[0]
		getRefreshReq.ObjectId = &args[1]
		var refreshIdArg int64
		_, err = fmt.Sscan(args[2], &refreshIdArg)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}
		getRefreshReq.RefreshId = &refreshIdArg

		response, err := c.GetRefresh(ctx, getRefreshReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRefreshModularOverrides {
		fn(cmd, &getRefreshReq)
	}

	return cmd
}

// start list-monitor command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMonitorOverrides []func(
	*cobra.Command,
	*dataquality.ListMonitorRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listMonitorModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.ListMonitorRequest,
)

func newListMonitor(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newListMonitorLegacy, newListMonitorModular)
}

func newListMonitorLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listMonitorReq dataquality.ListMonitorRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listMonitorLimit int

	cmd.Flags().IntVar(&listMonitorReq.PageSize, "page-size", listMonitorReq.PageSize, `The maximum number of monitors to return in one page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMonitorLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listMonitorReq.PageToken, "page-token", listMonitorReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-monitor"
	cmd.Short = `List monitors.`
	cmd.Long = `List monitors.

  (Unimplemented) List data quality monitors.`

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

		response := w.DataQuality.ListMonitor(ctx, listMonitorReq)
		if listMonitorLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMonitorLimit)
		}
		if listMonitorLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMonitorLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMonitorOverrides {
		fn(cmd, &listMonitorReq)
	}

	return cmd
}

func newListMonitorModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listMonitorReq dataqualityv1.ListMonitorRequest
	var listMonitorLimit int
	flags.PtrVar(cmd.Flags(), &listMonitorReq.PageSize, "page-size", `The maximum number of monitors to return in one page.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listMonitorLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listMonitorReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-monitor"
	cmd.Short = `List monitors.`
	cmd.Long = `List monitors.

  (Unimplemented) List data quality monitors.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}

		if listMonitorLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listMonitorLimit)
		}
		if listMonitorLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listMonitorLimit)
		}
		items := c.ListMonitorIter(sdkgo.WithPaginationUserAgent(ctx), listMonitorReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listMonitorModularOverrides {
		fn(cmd, &listMonitorReq)
	}

	return cmd
}

// start list-refresh command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listRefreshOverrides []func(
	*cobra.Command,
	*dataquality.ListRefreshRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listRefreshModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.ListRefreshRequest,
)

func newListRefresh(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "data-quality", newListRefreshLegacy, newListRefreshModular)
}

func newListRefreshLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listRefreshReq dataquality.ListRefreshRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listRefreshLimit int

	cmd.Flags().IntVar(&listRefreshReq.PageSize, "page-size", listRefreshReq.PageSize, ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listRefreshLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listRefreshReq.PageToken, "page-token", listRefreshReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-refresh OBJECT_TYPE OBJECT_ID"
	cmd.Short = `List refreshes.`
	cmd.Long = `List refreshes.

  List data quality monitor refreshes. The call must be made in the same
  workspace as where the monitor was created.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **USE_SCHEMA**
  on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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

		listRefreshReq.ObjectType = args[0]
		listRefreshReq.ObjectId = args[1]

		response := w.DataQuality.ListRefresh(ctx, listRefreshReq)
		if listRefreshLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listRefreshLimit)
		}
		if listRefreshLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listRefreshLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listRefreshOverrides {
		fn(cmd, &listRefreshReq)
	}

	return cmd
}

func newListRefreshModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listRefreshReq dataqualityv1.ListRefreshRequest
	var listRefreshLimit int
	flags.PtrVar(cmd.Flags(), &listRefreshReq.PageSize, "page-size", ``)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listRefreshLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listRefreshReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-refresh OBJECT_TYPE OBJECT_ID"
	cmd.Short = `List refreshes.`
	cmd.Long = `List refreshes.

  List data quality monitor refreshes. The call must be made in the same
  workspace as where the monitor was created.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **SELECT** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **USE_SCHEMA**
  on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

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
		c, err := sdkgo.NewClient(ctx, w.Config, dataqualityv1.NewClient)
		if err != nil {
			return err
		}
		listRefreshReq.ObjectType = &args[0]
		listRefreshReq.ObjectId = &args[1]

		if listRefreshLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listRefreshLimit)
		}
		if listRefreshLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listRefreshLimit)
		}
		items := c.ListRefreshIter(sdkgo.WithPaginationUserAgent(ctx), listRefreshReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listRefreshModularOverrides {
		fn(cmd, &listRefreshReq)
	}

	return cmd
}

// start update-monitor command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMonitorOverrides []func(
	*cobra.Command,
	*dataquality.UpdateMonitorRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateMonitorModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.UpdateMonitorRequest,
)

func newUpdateMonitor() *cobra.Command {
	cmd := &cobra.Command{}

	var updateMonitorReq dataquality.UpdateMonitorRequest
	updateMonitorReq.Monitor = dataquality.Monitor{}
	var updateMonitorJson flags.JsonFlag

	cmd.Flags().Var(&updateMonitorJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: anomaly_detection_config
	// TODO: complex arg: data_profiling_config

	cmd.Use = "update-monitor OBJECT_TYPE OBJECT_ID UPDATE_MASK OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Update a monitor.`
	cmd.Long = `Update a monitor.

  Update a data quality monitor on a Unity Catalog object. Only the fields named
  in update_mask are changed.

  For the table object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the table's parent
  catalog. 2. **USE_CATALOG** on the table's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the table's parent schema. 3. **USE_CATALOG** on the table's
  parent catalog, **USE_SCHEMA** on the table's parent schema, and **MANAGE** on
  the table.

  For the schema object_type, the caller must have either of the following
  sets of permissions: 1. **MANAGE** and **USE_CATALOG** on the schema's parent
  catalog. 2. **USE_CATALOG** on the schema's parent catalog, and **MANAGE** and
  **USE_SCHEMA** on the schema.

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    UPDATE_MASK: The field mask to specify which fields to update as a comma-separated
      list. Example value:
      data_profiling_config.custom_metrics,data_profiling_config.schedule.quartz_cron_expression
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(3)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only OBJECT_TYPE, OBJECT_ID, UPDATE_MASK as positional arguments. Provide 'object_type', 'object_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateMonitorJson.Unmarshal(&updateMonitorReq.Monitor)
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
		updateMonitorReq.ObjectType = args[0]
		updateMonitorReq.ObjectId = args[1]
		updateMonitorReq.UpdateMask = args[2]
		if !cmd.Flags().Changed("json") {
			updateMonitorReq.Monitor.ObjectType = args[3]
		}
		if !cmd.Flags().Changed("json") {
			updateMonitorReq.Monitor.ObjectId = args[4]
		}

		response, err := w.DataQuality.UpdateMonitor(ctx, updateMonitorReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateMonitorOverrides {
		fn(cmd, &updateMonitorReq)
	}

	return cmd
}

// start update-refresh command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateRefreshOverrides []func(
	*cobra.Command,
	*dataquality.UpdateRefreshRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateRefreshModularOverrides []func(
	*cobra.Command,
	*dataqualityv1.UpdateRefreshRequest,
)

func newUpdateRefresh() *cobra.Command {
	cmd := &cobra.Command{}

	var updateRefreshReq dataquality.UpdateRefreshRequest
	updateRefreshReq.Refresh = dataquality.Refresh{}
	var updateRefreshJson flags.JsonFlag

	cmd.Flags().Var(&updateRefreshJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-refresh OBJECT_TYPE OBJECT_ID REFRESH_ID UPDATE_MASK OBJECT_TYPE OBJECT_ID"
	cmd.Short = `Update a refresh.`
	cmd.Long = `Update a refresh.

  (Unimplemented) Update a refresh

  Arguments:
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id
    REFRESH_ID: Unique id of the refresh operation.
    UPDATE_MASK: The field mask to specify which fields to update.
    OBJECT_TYPE: The type of the monitored object. Can be one of the following: schema or
      table.
    OBJECT_ID: The UUID of the request object. It is schema_id for schema, and
      table_id for table.

      Find the schema_id from either: 1. The [schema_id] of the Schemas
      resource. 2. In [Catalog Explorer] > select the schema > go to the
      Details tab > the Schema ID field.

      Find the table_id from either: 1. The [table_id] of the Tables
      resource. 2. In [Catalog Explorer] > select the table > go to the
      Details tab > the Table ID field.

      [Catalog Explorer]: https://docs.databricks.com/aws/en/catalog-explorer/
      [schema_id]: https://docs.databricks.com/api/workspace/schemas/get#schema_id
      [table_id]: https://docs.databricks.com/api/workspace/tables/get#table_id`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(4)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only OBJECT_TYPE, OBJECT_ID, REFRESH_ID, UPDATE_MASK as positional arguments. Provide 'object_type', 'object_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(6)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateRefreshJson.Unmarshal(&updateRefreshReq.Refresh)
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
		updateRefreshReq.ObjectType = args[0]
		updateRefreshReq.ObjectId = args[1]
		_, err = fmt.Sscan(args[2], &updateRefreshReq.RefreshId)
		if err != nil {
			return fmt.Errorf("invalid REFRESH_ID: %s", args[2])
		}

		updateRefreshReq.UpdateMask = args[3]
		if !cmd.Flags().Changed("json") {
			updateRefreshReq.Refresh.ObjectType = args[4]
		}
		if !cmd.Flags().Changed("json") {
			updateRefreshReq.Refresh.ObjectId = args[5]
		}

		response, err := w.DataQuality.UpdateRefresh(ctx, updateRefreshReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateRefreshOverrides {
		fn(cmd, &updateRefreshReq)
	}

	return cmd
}

// end service DataQuality

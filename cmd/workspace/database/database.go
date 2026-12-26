// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/database"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "database",
	Short:   `*Public Preview* Database Instances provide access to a database via REST API or direct SQL.`,
	GroupID: "database",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

Database Instances provide access to a database via REST API or direct SQL.

  For new workloads, Databricks recommends the [Postgres API], which supports
  the latest Lakebase features.

  [Postgres API]: https://docs.databricks.com/api/postgres/v1/postgres`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	createDatabaseCatalogCmd := newCreateDatabaseCatalog()
	root.RegisterGenerateSkeleton[database.DatabaseCatalog](createDatabaseCatalogCmd)
	cmd.AddCommand(createDatabaseCatalogCmd)
	createDatabaseInstanceCmd := newCreateDatabaseInstance()
	root.RegisterGenerateSkeleton[database.DatabaseInstance](createDatabaseInstanceCmd)
	cmd.AddCommand(createDatabaseInstanceCmd)
	createDatabaseInstanceRoleCmd := newCreateDatabaseInstanceRole()
	root.RegisterGenerateSkeleton[database.DatabaseInstanceRole](createDatabaseInstanceRoleCmd)
	cmd.AddCommand(createDatabaseInstanceRoleCmd)
	createDatabaseTableCmd := newCreateDatabaseTable()
	root.RegisterGenerateSkeleton[database.DatabaseTable](createDatabaseTableCmd)
	cmd.AddCommand(createDatabaseTableCmd)
	createSyncedDatabaseTableCmd := newCreateSyncedDatabaseTable()
	root.RegisterGenerateSkeleton[database.SyncedDatabaseTable](createSyncedDatabaseTableCmd)
	cmd.AddCommand(createSyncedDatabaseTableCmd)
	cmd.AddCommand(newDeleteDatabaseCatalog())
	cmd.AddCommand(newDeleteDatabaseInstance())
	cmd.AddCommand(newDeleteDatabaseInstanceRole())
	cmd.AddCommand(newDeleteDatabaseTable())
	cmd.AddCommand(newDeleteSyncedDatabaseTable())
	cmd.AddCommand(newFindDatabaseInstanceByUid())
	generateDatabaseCredentialCmd := newGenerateDatabaseCredential()
	root.RegisterGenerateSkeleton[database.GenerateDatabaseCredentialRequest](generateDatabaseCredentialCmd)
	cmd.AddCommand(generateDatabaseCredentialCmd)
	cmd.AddCommand(newGetDatabaseCatalog())
	cmd.AddCommand(newGetDatabaseInstance())
	cmd.AddCommand(newGetDatabaseInstanceRole())
	cmd.AddCommand(newGetDatabaseTable())
	cmd.AddCommand(newGetSyncedDatabaseTable())
	cmd.AddCommand(newListDatabaseCatalogs())
	cmd.AddCommand(newListDatabaseInstanceRoles())
	cmd.AddCommand(newListDatabaseInstances())
	cmd.AddCommand(newListSyncedDatabaseTables())
	updateDatabaseCatalogCmd := newUpdateDatabaseCatalog()
	root.RegisterGenerateSkeleton[database.DatabaseCatalog](updateDatabaseCatalogCmd)
	cmd.AddCommand(updateDatabaseCatalogCmd)
	updateDatabaseInstanceCmd := newUpdateDatabaseInstance()
	root.RegisterGenerateSkeleton[database.DatabaseInstance](updateDatabaseInstanceCmd)
	cmd.AddCommand(updateDatabaseInstanceCmd)
	updateSyncedDatabaseTableCmd := newUpdateSyncedDatabaseTable()
	root.RegisterGenerateSkeleton[database.SyncedDatabaseTable](updateSyncedDatabaseTableCmd)
	cmd.AddCommand(updateSyncedDatabaseTableCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-database-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDatabaseCatalogOverrides []func(
	*cobra.Command,
	*database.CreateDatabaseCatalogRequest,
)

func newCreateDatabaseCatalog() *cobra.Command {
	cmd := &cobra.Command{}

	var createDatabaseCatalogReq database.CreateDatabaseCatalogRequest
	createDatabaseCatalogReq.Catalog = database.DatabaseCatalog{}
	var createDatabaseCatalogJson flags.JsonFlag

	cmd.Flags().Var(&createDatabaseCatalogJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createDatabaseCatalogReq.Catalog.CreateDatabaseIfNotExists, "create-database-if-not-exists", createDatabaseCatalogReq.Catalog.CreateDatabaseIfNotExists, `If true, the database named in database_name is created in the instance when it does not already exist, with the calling user as its owner.`)

	cmd.Use = "create-database-catalog NAME DATABASE_INSTANCE_NAME DATABASE_NAME"
	cmd.Short = `*Public Preview* Create a Database Catalog.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create a Database Catalog.

  Create a Database Catalog.

  For new workloads, Databricks recommends the Postgres API equivalent: [Create
  a catalog].

  [Create a catalog]: https://docs.databricks.com/api/postgres/v1/create-catalog

  Arguments:
    NAME: The name of the catalog in Unity Catalog.
    DATABASE_INSTANCE_NAME: The name of the DatabaseInstance housing the database.
    DATABASE_NAME: The name of the Postgres database in the instance that the catalog
      registers. The database must already exist unless
      create_database_if_not_exists is true. The system databases postgres,
      databricks_system, template0 and template1 cannot be registered.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'database_instance_name', 'database_name' in your JSON input")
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
			diags := createDatabaseCatalogJson.Unmarshal(&createDatabaseCatalogReq.Catalog)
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
			createDatabaseCatalogReq.Catalog.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createDatabaseCatalogReq.Catalog.DatabaseInstanceName = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createDatabaseCatalogReq.Catalog.DatabaseName = args[2]
		}

		response, err := w.Database.CreateDatabaseCatalog(ctx, createDatabaseCatalogReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDatabaseCatalogOverrides {
		fn(cmd, &createDatabaseCatalogReq)
	}

	return cmd
}

// start create-database-instance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDatabaseInstanceOverrides []func(
	*cobra.Command,
	*database.CreateDatabaseInstanceRequest,
)

func newCreateDatabaseInstance() *cobra.Command {
	cmd := &cobra.Command{}

	var createDatabaseInstanceReq database.CreateDatabaseInstanceRequest
	createDatabaseInstanceReq.DatabaseInstance = database.DatabaseInstance{}
	var createDatabaseInstanceJson flags.JsonFlag

	var createDatabaseInstanceSkipWait bool
	var createDatabaseInstanceTimeout time.Duration

	cmd.Flags().BoolVar(&createDatabaseInstanceSkipWait, "no-wait", createDatabaseInstanceSkipWait, `do not wait to reach AVAILABLE state`)
	cmd.Flags().DurationVar(&createDatabaseInstanceTimeout, "timeout", 20*time.Minute, `maximum amount of time to reach AVAILABLE state`)

	cmd.Flags().Var(&createDatabaseInstanceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createDatabaseInstanceReq.DatabaseInstance.Capacity, "capacity", createDatabaseInstanceReq.DatabaseInstance.Capacity, `The sku of the instance.`)
	// TODO: array: child_instance_refs
	// TODO: array: custom_tags
	// TODO: array: effective_custom_tags
	cmd.Flags().BoolVar(&createDatabaseInstanceReq.DatabaseInstance.EnablePgNativeLogin, "enable-pg-native-login", createDatabaseInstanceReq.DatabaseInstance.EnablePgNativeLogin, `Whether to enable PG native password login on the instance.`)
	cmd.Flags().BoolVar(&createDatabaseInstanceReq.DatabaseInstance.EnableReadableSecondaries, "enable-readable-secondaries", createDatabaseInstanceReq.DatabaseInstance.EnableReadableSecondaries, `Whether to enable secondaries to serve read-only traffic.`)
	cmd.Flags().IntVar(&createDatabaseInstanceReq.DatabaseInstance.NodeCount, "node-count", createDatabaseInstanceReq.DatabaseInstance.NodeCount, `The number of nodes in the instance, composed of 1 primary and 0 or more secondaries.`)
	// TODO: complex arg: parent_instance_ref
	cmd.Flags().IntVar(&createDatabaseInstanceReq.DatabaseInstance.RetentionWindowInDays, "retention-window-in-days", createDatabaseInstanceReq.DatabaseInstance.RetentionWindowInDays, `The retention window for the instance.`)
	cmd.Flags().BoolVar(&createDatabaseInstanceReq.DatabaseInstance.Stopped, "stopped", createDatabaseInstanceReq.DatabaseInstance.Stopped, `Whether to stop the instance.`)
	cmd.Flags().StringVar(&createDatabaseInstanceReq.DatabaseInstance.UsagePolicyId, "usage-policy-id", createDatabaseInstanceReq.DatabaseInstance.UsagePolicyId, `The desired usage policy to associate with the instance.`)

	cmd.Use = "create-database-instance NAME"
	cmd.Short = `*Public Preview* Create a Database Instance.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create a Database Instance.

  Create a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Create
  a project].

  [Create a project]: https://docs.databricks.com/api/postgres/v1/create-project

  Arguments:
    NAME: The name of the instance. This is the unique identifier for the instance.
      Must be 1 to 63 characters long, contain only letters, digits and hyphens,
      start with a letter, and not contain consecutive hyphens.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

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
			diags := createDatabaseInstanceJson.Unmarshal(&createDatabaseInstanceReq.DatabaseInstance)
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
			createDatabaseInstanceReq.DatabaseInstance.Name = args[0]
		}

		wait, err := w.Database.CreateDatabaseInstance(ctx, createDatabaseInstanceReq)
		if err != nil {
			return err
		}
		if createDatabaseInstanceSkipWait {
			return cmdio.Render(ctx, wait.Response)
		}
		sp := cmdio.NewSpinner(ctx)
		info, err := wait.OnProgress(func(i *database.DatabaseInstance) {
			status := i.State
			statusMessage := fmt.Sprintf("current status: %s", status)
			sp.Update(statusMessage)
		}).GetWithTimeout(createDatabaseInstanceTimeout)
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
	for _, fn := range createDatabaseInstanceOverrides {
		fn(cmd, &createDatabaseInstanceReq)
	}

	return cmd
}

// start create-database-instance-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDatabaseInstanceRoleOverrides []func(
	*cobra.Command,
	*database.CreateDatabaseInstanceRoleRequest,
)

func newCreateDatabaseInstanceRole() *cobra.Command {
	cmd := &cobra.Command{}

	var createDatabaseInstanceRoleReq database.CreateDatabaseInstanceRoleRequest
	createDatabaseInstanceRoleReq.DatabaseInstanceRole = database.DatabaseInstanceRole{}
	var createDatabaseInstanceRoleJson flags.JsonFlag

	cmd.Flags().Var(&createDatabaseInstanceRoleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createDatabaseInstanceRoleReq.DatabaseInstanceName, "database-instance-name", createDatabaseInstanceRoleReq.DatabaseInstanceName, ``)
	// TODO: complex arg: attributes
	// TODO: complex arg: effective_attributes
	cmd.Flags().Var(&createDatabaseInstanceRoleReq.DatabaseInstanceRole.IdentityType, "identity-type", `The type of the role. Supported values: [GROUP, PG_ONLY, SERVICE_PRINCIPAL, USER]`)
	cmd.Flags().StringVar(&createDatabaseInstanceRoleReq.DatabaseInstanceRole.InstanceName, "instance-name", createDatabaseInstanceRoleReq.DatabaseInstanceRole.InstanceName, ``)
	cmd.Flags().Var(&createDatabaseInstanceRoleReq.DatabaseInstanceRole.MembershipRole, "membership-role", `An enum value for a standard role that this role is a member of. Supported values: [DATABRICKS_SUPERUSER]`)

	cmd.Use = "create-database-instance-role INSTANCE_NAME NAME"
	cmd.Short = `Create a role for a Database Instance.`
	cmd.Long = `Create a role for a Database Instance.

  Create a role for a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Create
  a role].

  [Create a role]: https://docs.databricks.com/api/postgres/v1/create-role

  Arguments:
    INSTANCE_NAME:
    NAME: The name of the role. This is the unique identifier for the role in an
      instance.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only INSTANCE_NAME as positional arguments. Provide 'name' in your JSON input")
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
			diags := createDatabaseInstanceRoleJson.Unmarshal(&createDatabaseInstanceRoleReq.DatabaseInstanceRole)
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
		createDatabaseInstanceRoleReq.InstanceName = args[0]
		if !cmd.Flags().Changed("json") {
			createDatabaseInstanceRoleReq.DatabaseInstanceRole.Name = args[1]
		}

		response, err := w.Database.CreateDatabaseInstanceRole(ctx, createDatabaseInstanceRoleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDatabaseInstanceRoleOverrides {
		fn(cmd, &createDatabaseInstanceRoleReq)
	}

	return cmd
}

// start create-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createDatabaseTableOverrides []func(
	*cobra.Command,
	*database.CreateDatabaseTableRequest,
)

func newCreateDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var createDatabaseTableReq database.CreateDatabaseTableRequest
	createDatabaseTableReq.Table = database.DatabaseTable{}
	var createDatabaseTableJson flags.JsonFlag

	cmd.Flags().Var(&createDatabaseTableJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createDatabaseTableReq.Table.DatabaseInstanceName, "database-instance-name", createDatabaseTableReq.Table.DatabaseInstanceName, `The name of the database instance that hosts the Postgres table.`)
	cmd.Flags().StringVar(&createDatabaseTableReq.Table.LogicalDatabaseName, "logical-database-name", createDatabaseTableReq.Table.LogicalDatabaseName, `The name of the Postgres database in the instance that contains the table.`)

	cmd.Use = "create-database-table NAME"
	cmd.Short = `*Public Preview* Create a Database Table.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create a Database Table.

  Create a Database Table. This registers a table that already exists in a
  Postgres database of a database instance as a table in Unity Catalog. The
  Postgres database, schema and table must already exist; the request does not
  create them. Repeating the request for the same table succeeds, and a request
  for a name that is already registered from a different database or instance
  fails. To create a Postgres table from a Unity Catalog source table instead,
  use [Create a Synced Database Table].

  [Create a Synced Database Table]: https://docs.databricks.com/api/workspace/database/createsynceddatabasetable

  Arguments:
    NAME: Full three-part (catalog, schema, table) name of the table in Unity
      Catalog. The catalog must be a standard or default storage catalog;
      database tables cannot be registered in a database catalog. The schema and
      table parts must match the schema and table names of the Postgres table
      that is registered.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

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
			diags := createDatabaseTableJson.Unmarshal(&createDatabaseTableReq.Table)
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
			createDatabaseTableReq.Table.Name = args[0]
		}

		response, err := w.Database.CreateDatabaseTable(ctx, createDatabaseTableReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createDatabaseTableOverrides {
		fn(cmd, &createDatabaseTableReq)
	}

	return cmd
}

// start create-synced-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSyncedDatabaseTableOverrides []func(
	*cobra.Command,
	*database.CreateSyncedDatabaseTableRequest,
)

func newCreateSyncedDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var createSyncedDatabaseTableReq database.CreateSyncedDatabaseTableRequest
	createSyncedDatabaseTableReq.SyncedTable = database.SyncedDatabaseTable{}
	var createSyncedDatabaseTableJson flags.JsonFlag

	cmd.Flags().Var(&createSyncedDatabaseTableJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: data_synchronization_status
	cmd.Flags().StringVar(&createSyncedDatabaseTableReq.SyncedTable.DatabaseInstanceName, "database-instance-name", createSyncedDatabaseTableReq.SyncedTable.DatabaseInstanceName, `Name of the target database instance.`)
	cmd.Flags().StringVar(&createSyncedDatabaseTableReq.SyncedTable.LogicalDatabaseName, "logical-database-name", createSyncedDatabaseTableReq.SyncedTable.LogicalDatabaseName, `Target Postgres database object (logical database) name for this table.`)
	// TODO: complex arg: spec

	cmd.Use = "create-synced-database-table NAME"
	cmd.Short = `*Public Preview* Create a Synced Database Table.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create a Synced Database Table.

  Create a Synced Database Table.

  The table and its data synchronization pipeline are provisioned
  asynchronously. The response reflects the initial state; use Get a Synced
  Database Table to follow the data synchronization status until the table is
  online.

  For new workloads, Databricks recommends the Postgres API equivalent: [Create
  a synced table].

  [Create a synced table]: https://docs.databricks.com/api/postgres/v1/create-synced-table

  Arguments:
    NAME: Full three-part (catalog, schema, table) name of the table.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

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
			diags := createSyncedDatabaseTableJson.Unmarshal(&createSyncedDatabaseTableReq.SyncedTable)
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
			createSyncedDatabaseTableReq.SyncedTable.Name = args[0]
		}

		response, err := w.Database.CreateSyncedDatabaseTable(ctx, createSyncedDatabaseTableReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSyncedDatabaseTableOverrides {
		fn(cmd, &createSyncedDatabaseTableReq)
	}

	return cmd
}

// start delete-database-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDatabaseCatalogOverrides []func(
	*cobra.Command,
	*database.DeleteDatabaseCatalogRequest,
)

func newDeleteDatabaseCatalog() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDatabaseCatalogReq database.DeleteDatabaseCatalogRequest

	cmd.Use = "delete-database-catalog NAME"
	cmd.Short = `*Public Preview* Delete a Database Catalog.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete a Database Catalog.

  Delete a Database Catalog. This removes the catalog from Unity Catalog, while
  the Postgres database and its tables remain in the instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Delete
  a catalog].

  [Delete a catalog]: https://docs.databricks.com/api/postgres/v1/delete-catalog

  Arguments:
    NAME: The Unity Catalog name of the catalog to delete.`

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

		deleteDatabaseCatalogReq.Name = args[0]

		err = w.Database.DeleteDatabaseCatalog(ctx, deleteDatabaseCatalogReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDatabaseCatalogOverrides {
		fn(cmd, &deleteDatabaseCatalogReq)
	}

	return cmd
}

// start delete-database-instance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDatabaseInstanceOverrides []func(
	*cobra.Command,
	*database.DeleteDatabaseInstanceRequest,
)

func newDeleteDatabaseInstance() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDatabaseInstanceReq database.DeleteDatabaseInstanceRequest

	cmd.Flags().BoolVar(&deleteDatabaseInstanceReq.Force, "force", deleteDatabaseInstanceReq.Force, `By default, an instance cannot be deleted if it has descendant instances created via PITR.`)
	cmd.Flags().BoolVar(&deleteDatabaseInstanceReq.Purge, "purge", deleteDatabaseInstanceReq.Purge, `Deprecated: omitting the field or setting it to true hard deletes the instance.`)

	cmd.Use = "delete-database-instance NAME"
	cmd.Short = `*Public Preview* Delete a Database Instance.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete a Database Instance.

  Delete a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Delete
  a project].

  [Delete a project]: https://docs.databricks.com/api/postgres/v1/delete-project

  Arguments:
    NAME: Name of the instance to delete.`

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

		deleteDatabaseInstanceReq.Name = args[0]

		err = w.Database.DeleteDatabaseInstance(ctx, deleteDatabaseInstanceReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDatabaseInstanceOverrides {
		fn(cmd, &deleteDatabaseInstanceReq)
	}

	return cmd
}

// start delete-database-instance-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDatabaseInstanceRoleOverrides []func(
	*cobra.Command,
	*database.DeleteDatabaseInstanceRoleRequest,
)

func newDeleteDatabaseInstanceRole() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDatabaseInstanceRoleReq database.DeleteDatabaseInstanceRoleRequest

	cmd.Flags().BoolVar(&deleteDatabaseInstanceRoleReq.AllowMissing, "allow-missing", deleteDatabaseInstanceRoleReq.AllowMissing, `This is the AIP standard name for the equivalent of Postgres' IF EXISTS option.`)
	cmd.Flags().StringVar(&deleteDatabaseInstanceRoleReq.ReassignOwnedTo, "reassign-owned-to", deleteDatabaseInstanceRoleReq.ReassignOwnedTo, ``)

	cmd.Use = "delete-database-instance-role INSTANCE_NAME NAME"
	cmd.Short = `Delete a role for a Database Instance.`
	cmd.Long = `Delete a role for a Database Instance.

  Deletes a role for a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Delete
  a role].

  [Delete a role]: https://docs.databricks.com/api/postgres/v1/delete-role`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteDatabaseInstanceRoleReq.InstanceName = args[0]
		deleteDatabaseInstanceRoleReq.Name = args[1]

		err = w.Database.DeleteDatabaseInstanceRole(ctx, deleteDatabaseInstanceRoleReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDatabaseInstanceRoleOverrides {
		fn(cmd, &deleteDatabaseInstanceRoleReq)
	}

	return cmd
}

// start delete-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteDatabaseTableOverrides []func(
	*cobra.Command,
	*database.DeleteDatabaseTableRequest,
)

func newDeleteDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteDatabaseTableReq database.DeleteDatabaseTableRequest

	cmd.Use = "delete-database-table NAME"
	cmd.Short = `*Public Preview* Delete a Database Table.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete a Database Table.

  Delete a Database Table. This removes the table from Unity Catalog only; the
  Postgres table and its data are kept. Tables in a database catalog cannot be
  deleted with this method, and synced tables must be deleted with [Delete a
  Synced Database Table].

  [Delete a Synced Database Table]: https://docs.databricks.com/api/workspace/database/deletesynceddatabasetable

  Arguments:
    NAME: Specifies the database table by its full three-part (catalog, schema,
      table) name.`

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

		deleteDatabaseTableReq.Name = args[0]

		err = w.Database.DeleteDatabaseTable(ctx, deleteDatabaseTableReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteDatabaseTableOverrides {
		fn(cmd, &deleteDatabaseTableReq)
	}

	return cmd
}

// start delete-synced-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSyncedDatabaseTableOverrides []func(
	*cobra.Command,
	*database.DeleteSyncedDatabaseTableRequest,
)

func newDeleteSyncedDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSyncedDatabaseTableReq database.DeleteSyncedDatabaseTableRequest

	cmd.Flags().BoolVar(&deleteSyncedDatabaseTableReq.PurgeData, "purge-data", deleteSyncedDatabaseTableReq.PurgeData, `When true, the Postgres table is also dropped from the database.`)

	cmd.Use = "delete-synced-database-table NAME"
	cmd.Short = `*Public Preview* Delete a Synced Database Table.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete a Synced Database Table.

  Delete a Synced Database Table.

  For new workloads, Databricks recommends the Postgres API equivalent: [Delete
  a synced table].

  [Delete a synced table]: https://docs.databricks.com/api/postgres/v1/delete-synced-table

  Arguments:
    NAME: Specifies the synced table by its full three-part (catalog, schema, table)
      name.`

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

		deleteSyncedDatabaseTableReq.Name = args[0]

		err = w.Database.DeleteSyncedDatabaseTable(ctx, deleteSyncedDatabaseTableReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSyncedDatabaseTableOverrides {
		fn(cmd, &deleteSyncedDatabaseTableReq)
	}

	return cmd
}

// start find-database-instance-by-uid command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var findDatabaseInstanceByUidOverrides []func(
	*cobra.Command,
	*database.FindDatabaseInstanceByUidRequest,
)

func newFindDatabaseInstanceByUid() *cobra.Command {
	cmd := &cobra.Command{}

	var findDatabaseInstanceByUidReq database.FindDatabaseInstanceByUidRequest

	cmd.Flags().StringVar(&findDatabaseInstanceByUidReq.Uid, "uid", findDatabaseInstanceByUidReq.Uid, `UID of the instance to get, as returned in the uid field of the instance.`)

	cmd.Use = "find-database-instance-by-uid"
	cmd.Short = `*Public Preview* Find a Database Instance by uid.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Find a Database Instance by uid.

  Find a Database Instance by its uid rather than by name.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response, err := w.Database.FindDatabaseInstanceByUid(ctx, findDatabaseInstanceByUidReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range findDatabaseInstanceByUidOverrides {
		fn(cmd, &findDatabaseInstanceByUidReq)
	}

	return cmd
}

// start generate-database-credential command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var generateDatabaseCredentialOverrides []func(
	*cobra.Command,
	*database.GenerateDatabaseCredentialRequest,
)

func newGenerateDatabaseCredential() *cobra.Command {
	cmd := &cobra.Command{}

	var generateDatabaseCredentialReq database.GenerateDatabaseCredentialRequest
	var generateDatabaseCredentialJson flags.JsonFlag

	cmd.Flags().Var(&generateDatabaseCredentialJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: claims
	// TODO: array: instance_names
	cmd.Flags().StringVar(&generateDatabaseCredentialReq.RequestId, "request-id", generateDatabaseCredentialReq.RequestId, `A client-generated identifier for this request, such as a UUID.`)

	cmd.Use = "generate-database-credential"
	cmd.Short = `*Public Preview* Generates a credential that can be used to access database instances.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Generates a credential that can be used to access database instances.

  Generates a short-lived OAuth token for connecting to database instances.
  Connect with the caller's Databricks identity as the Postgres user and the
  returned token as the password. For details about OAuth token authentication,
  see [About authentication].

  For new workloads, Databricks recommends the Postgres API equivalent:
  [Generate a database credential].

  [About authentication]: https://docs.databricks.com/aws/en/oltp/projects/authentication
  [Generate a database credential]: https://docs.databricks.com/api/postgres/v1/generate-database-credential`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := generateDatabaseCredentialJson.Unmarshal(&generateDatabaseCredentialReq)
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

		response, err := w.Database.GenerateDatabaseCredential(ctx, generateDatabaseCredentialReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range generateDatabaseCredentialOverrides {
		fn(cmd, &generateDatabaseCredentialReq)
	}

	return cmd
}

// start get-database-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDatabaseCatalogOverrides []func(
	*cobra.Command,
	*database.GetDatabaseCatalogRequest,
)

func newGetDatabaseCatalog() *cobra.Command {
	cmd := &cobra.Command{}

	var getDatabaseCatalogReq database.GetDatabaseCatalogRequest

	cmd.Use = "get-database-catalog NAME"
	cmd.Short = `*Public Preview* Get a Database Catalog.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get a Database Catalog.

  Get a Database Catalog.

  For new workloads, Databricks recommends the Postgres API equivalent: [Get a
  catalog].

  [Get a catalog]: https://docs.databricks.com/api/postgres/v1/get-catalog

  Arguments:
    NAME: The Unity Catalog name of the catalog to retrieve.`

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

		getDatabaseCatalogReq.Name = args[0]

		response, err := w.Database.GetDatabaseCatalog(ctx, getDatabaseCatalogReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDatabaseCatalogOverrides {
		fn(cmd, &getDatabaseCatalogReq)
	}

	return cmd
}

// start get-database-instance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDatabaseInstanceOverrides []func(
	*cobra.Command,
	*database.GetDatabaseInstanceRequest,
)

func newGetDatabaseInstance() *cobra.Command {
	cmd := &cobra.Command{}

	var getDatabaseInstanceReq database.GetDatabaseInstanceRequest

	cmd.Use = "get-database-instance NAME"
	cmd.Short = `*Public Preview* Get a Database Instance.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get a Database Instance.

  Get a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Get a
  project].

  [Get a project]: https://docs.databricks.com/api/postgres/v1/get-project

  Arguments:
    NAME: Name of the instance to get.`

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

		getDatabaseInstanceReq.Name = args[0]

		response, err := w.Database.GetDatabaseInstance(ctx, getDatabaseInstanceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDatabaseInstanceOverrides {
		fn(cmd, &getDatabaseInstanceReq)
	}

	return cmd
}

// start get-database-instance-role command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDatabaseInstanceRoleOverrides []func(
	*cobra.Command,
	*database.GetDatabaseInstanceRoleRequest,
)

func newGetDatabaseInstanceRole() *cobra.Command {
	cmd := &cobra.Command{}

	var getDatabaseInstanceRoleReq database.GetDatabaseInstanceRoleRequest

	cmd.Use = "get-database-instance-role INSTANCE_NAME NAME"
	cmd.Short = `Get a role for a Database Instance.`
	cmd.Long = `Get a role for a Database Instance.

  Gets a role for a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [Get a
  role].

  [Get a role]: https://docs.databricks.com/api/postgres/v1/get-role`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getDatabaseInstanceRoleReq.InstanceName = args[0]
		getDatabaseInstanceRoleReq.Name = args[1]

		response, err := w.Database.GetDatabaseInstanceRole(ctx, getDatabaseInstanceRoleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDatabaseInstanceRoleOverrides {
		fn(cmd, &getDatabaseInstanceRoleReq)
	}

	return cmd
}

// start get-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getDatabaseTableOverrides []func(
	*cobra.Command,
	*database.GetDatabaseTableRequest,
)

func newGetDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var getDatabaseTableReq database.GetDatabaseTableRequest

	cmd.Use = "get-database-table NAME"
	cmd.Short = `*Public Preview* Get a Database Table.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get a Database Table.

  Get a Database Table. The request fails if the name refers to a synced table
  or to a table that is not a database table; for synced tables, use [Get a
  Synced Database Table].

  [Get a Synced Database Table]: https://docs.databricks.com/api/workspace/database/getsynceddatabasetable

  Arguments:
    NAME: Specifies the database table by its full three-part (catalog, schema,
      table) name.`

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

		getDatabaseTableReq.Name = args[0]

		response, err := w.Database.GetDatabaseTable(ctx, getDatabaseTableReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getDatabaseTableOverrides {
		fn(cmd, &getDatabaseTableReq)
	}

	return cmd
}

// start get-synced-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSyncedDatabaseTableOverrides []func(
	*cobra.Command,
	*database.GetSyncedDatabaseTableRequest,
)

func newGetSyncedDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var getSyncedDatabaseTableReq database.GetSyncedDatabaseTableRequest

	cmd.Use = "get-synced-database-table NAME"
	cmd.Short = `*Public Preview* Get a Synced Database Table.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get a Synced Database Table.

  Get a Synced Database Table.

  For new workloads, Databricks recommends the Postgres API equivalent: [Get a
  synced table].

  [Get a synced table]: https://docs.databricks.com/api/postgres/v1/get-synced-table

  Arguments:
    NAME: Specifies the synced table by its full three-part (catalog, schema, table)
      name.`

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

		getSyncedDatabaseTableReq.Name = args[0]

		response, err := w.Database.GetSyncedDatabaseTable(ctx, getSyncedDatabaseTableReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSyncedDatabaseTableOverrides {
		fn(cmd, &getSyncedDatabaseTableReq)
	}

	return cmd
}

// start list-database-catalogs command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDatabaseCatalogsOverrides []func(
	*cobra.Command,
	*database.ListDatabaseCatalogsRequest,
)

func newListDatabaseCatalogs() *cobra.Command {
	cmd := &cobra.Command{}

	var listDatabaseCatalogsReq database.ListDatabaseCatalogsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDatabaseCatalogsLimit int

	cmd.Flags().IntVar(&listDatabaseCatalogsReq.PageSize, "page-size", listDatabaseCatalogsReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDatabaseCatalogsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDatabaseCatalogsReq.PageToken, "page-token", listDatabaseCatalogsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-database-catalogs INSTANCE_NAME"
	cmd.Short = `List all Database Catalogs in a Database Instance.`
	cmd.Long = `List all Database Catalogs in a Database Instance.

  This API is currently unimplemented, but exposed for Terraform support.

  Arguments:
    INSTANCE_NAME: Name of the instance to get database catalogs for.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listDatabaseCatalogsReq.InstanceName = args[0]

		response := w.Database.ListDatabaseCatalogs(ctx, listDatabaseCatalogsReq)
		if listDatabaseCatalogsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDatabaseCatalogsLimit)
		}
		if listDatabaseCatalogsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDatabaseCatalogsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDatabaseCatalogsOverrides {
		fn(cmd, &listDatabaseCatalogsReq)
	}

	return cmd
}

// start list-database-instance-roles command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDatabaseInstanceRolesOverrides []func(
	*cobra.Command,
	*database.ListDatabaseInstanceRolesRequest,
)

func newListDatabaseInstanceRoles() *cobra.Command {
	cmd := &cobra.Command{}

	var listDatabaseInstanceRolesReq database.ListDatabaseInstanceRolesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDatabaseInstanceRolesLimit int

	cmd.Flags().IntVar(&listDatabaseInstanceRolesReq.PageSize, "page-size", listDatabaseInstanceRolesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDatabaseInstanceRolesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDatabaseInstanceRolesReq.PageToken, "page-token", listDatabaseInstanceRolesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-database-instance-roles INSTANCE_NAME"
	cmd.Short = `List roles for a Database Instance.`
	cmd.Long = `List roles for a Database Instance.

  List roles for a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalent: [List
  roles].

  [List roles]: https://docs.databricks.com/api/postgres/v1/list-roles`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listDatabaseInstanceRolesReq.InstanceName = args[0]

		response := w.Database.ListDatabaseInstanceRoles(ctx, listDatabaseInstanceRolesReq)
		if listDatabaseInstanceRolesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDatabaseInstanceRolesLimit)
		}
		if listDatabaseInstanceRolesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDatabaseInstanceRolesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDatabaseInstanceRolesOverrides {
		fn(cmd, &listDatabaseInstanceRolesReq)
	}

	return cmd
}

// start list-database-instances command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listDatabaseInstancesOverrides []func(
	*cobra.Command,
	*database.ListDatabaseInstancesRequest,
)

func newListDatabaseInstances() *cobra.Command {
	cmd := &cobra.Command{}

	var listDatabaseInstancesReq database.ListDatabaseInstancesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listDatabaseInstancesLimit int

	cmd.Flags().IntVar(&listDatabaseInstancesReq.PageSize, "page-size", listDatabaseInstancesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listDatabaseInstancesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listDatabaseInstancesReq.PageToken, "page-token", listDatabaseInstancesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-database-instances"
	cmd.Short = `*Public Preview* List Database Instances.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List Database Instances.

  List Database Instances.

  For new workloads, Databricks recommends the Postgres API equivalent: [List
  projects].

  [List projects]: https://docs.databricks.com/api/postgres/v1/list-projects`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.Database.ListDatabaseInstances(ctx, listDatabaseInstancesReq)
		if listDatabaseInstancesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listDatabaseInstancesLimit)
		}
		if listDatabaseInstancesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listDatabaseInstancesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listDatabaseInstancesOverrides {
		fn(cmd, &listDatabaseInstancesReq)
	}

	return cmd
}

// start list-synced-database-tables command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSyncedDatabaseTablesOverrides []func(
	*cobra.Command,
	*database.ListSyncedDatabaseTablesRequest,
)

func newListSyncedDatabaseTables() *cobra.Command {
	cmd := &cobra.Command{}

	var listSyncedDatabaseTablesReq database.ListSyncedDatabaseTablesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSyncedDatabaseTablesLimit int

	cmd.Flags().IntVar(&listSyncedDatabaseTablesReq.PageSize, "page-size", listSyncedDatabaseTablesReq.PageSize, `Upper bound for items returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSyncedDatabaseTablesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSyncedDatabaseTablesReq.PageToken, "page-token", listSyncedDatabaseTablesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-synced-database-tables INSTANCE_NAME"
	cmd.Short = `List all synced database tables in a Database Instance.`
	cmd.Long = `List all synced database tables in a Database Instance.

  List synced database tables in a Database Instance.

  Arguments:
    INSTANCE_NAME: Name of the instance to get synced tables for.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		listSyncedDatabaseTablesReq.InstanceName = args[0]

		response := w.Database.ListSyncedDatabaseTables(ctx, listSyncedDatabaseTablesReq)
		if listSyncedDatabaseTablesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSyncedDatabaseTablesLimit)
		}
		if listSyncedDatabaseTablesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSyncedDatabaseTablesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSyncedDatabaseTablesOverrides {
		fn(cmd, &listSyncedDatabaseTablesReq)
	}

	return cmd
}

// start update-database-catalog command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDatabaseCatalogOverrides []func(
	*cobra.Command,
	*database.UpdateDatabaseCatalogRequest,
)

func newUpdateDatabaseCatalog() *cobra.Command {
	cmd := &cobra.Command{}

	var updateDatabaseCatalogReq database.UpdateDatabaseCatalogRequest
	updateDatabaseCatalogReq.DatabaseCatalog = database.DatabaseCatalog{}
	var updateDatabaseCatalogJson flags.JsonFlag

	cmd.Flags().Var(&updateDatabaseCatalogJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&updateDatabaseCatalogReq.DatabaseCatalog.CreateDatabaseIfNotExists, "create-database-if-not-exists", updateDatabaseCatalogReq.DatabaseCatalog.CreateDatabaseIfNotExists, `If true, the database named in database_name is created in the instance when it does not already exist, with the calling user as its owner.`)

	cmd.Use = "update-database-catalog NAME UPDATE_MASK DATABASE_INSTANCE_NAME DATABASE_NAME"
	cmd.Short = `Update a Database Catalog.`
	cmd.Long = `Update a Database Catalog.

  This API is currently unimplemented, but exposed for Terraform support.

  Arguments:
    NAME: The name of the catalog in Unity Catalog.
    UPDATE_MASK: The list of fields to update. Setting this field is not yet supported.
    DATABASE_INSTANCE_NAME: The name of the DatabaseInstance housing the database.
    DATABASE_NAME: The name of the Postgres database in the instance that the catalog
      registers. The database must already exist unless
      create_database_if_not_exists is true. The system databases postgres,
      databricks_system, template0 and template1 cannot be registered.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'name', 'database_instance_name', 'database_name' in your JSON input")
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
			diags := updateDatabaseCatalogJson.Unmarshal(&updateDatabaseCatalogReq.DatabaseCatalog)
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
		updateDatabaseCatalogReq.Name = args[0]
		updateDatabaseCatalogReq.UpdateMask = args[1]
		if !cmd.Flags().Changed("json") {
			updateDatabaseCatalogReq.DatabaseCatalog.DatabaseInstanceName = args[2]
		}
		if !cmd.Flags().Changed("json") {
			updateDatabaseCatalogReq.DatabaseCatalog.DatabaseName = args[3]
		}

		response, err := w.Database.UpdateDatabaseCatalog(ctx, updateDatabaseCatalogReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateDatabaseCatalogOverrides {
		fn(cmd, &updateDatabaseCatalogReq)
	}

	return cmd
}

// start update-database-instance command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateDatabaseInstanceOverrides []func(
	*cobra.Command,
	*database.UpdateDatabaseInstanceRequest,
)

func newUpdateDatabaseInstance() *cobra.Command {
	cmd := &cobra.Command{}

	var updateDatabaseInstanceReq database.UpdateDatabaseInstanceRequest
	updateDatabaseInstanceReq.DatabaseInstance = database.DatabaseInstance{}
	var updateDatabaseInstanceJson flags.JsonFlag

	cmd.Flags().Var(&updateDatabaseInstanceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateDatabaseInstanceReq.DatabaseInstance.Capacity, "capacity", updateDatabaseInstanceReq.DatabaseInstance.Capacity, `The sku of the instance.`)
	// TODO: array: child_instance_refs
	// TODO: array: custom_tags
	// TODO: array: effective_custom_tags
	cmd.Flags().BoolVar(&updateDatabaseInstanceReq.DatabaseInstance.EnablePgNativeLogin, "enable-pg-native-login", updateDatabaseInstanceReq.DatabaseInstance.EnablePgNativeLogin, `Whether to enable PG native password login on the instance.`)
	cmd.Flags().BoolVar(&updateDatabaseInstanceReq.DatabaseInstance.EnableReadableSecondaries, "enable-readable-secondaries", updateDatabaseInstanceReq.DatabaseInstance.EnableReadableSecondaries, `Whether to enable secondaries to serve read-only traffic.`)
	cmd.Flags().IntVar(&updateDatabaseInstanceReq.DatabaseInstance.NodeCount, "node-count", updateDatabaseInstanceReq.DatabaseInstance.NodeCount, `The number of nodes in the instance, composed of 1 primary and 0 or more secondaries.`)
	// TODO: complex arg: parent_instance_ref
	cmd.Flags().IntVar(&updateDatabaseInstanceReq.DatabaseInstance.RetentionWindowInDays, "retention-window-in-days", updateDatabaseInstanceReq.DatabaseInstance.RetentionWindowInDays, `The retention window for the instance.`)
	cmd.Flags().BoolVar(&updateDatabaseInstanceReq.DatabaseInstance.Stopped, "stopped", updateDatabaseInstanceReq.DatabaseInstance.Stopped, `Whether to stop the instance.`)
	cmd.Flags().StringVar(&updateDatabaseInstanceReq.DatabaseInstance.UsagePolicyId, "usage-policy-id", updateDatabaseInstanceReq.DatabaseInstance.UsagePolicyId, `The desired usage policy to associate with the instance.`)

	cmd.Use = "update-database-instance NAME UPDATE_MASK"
	cmd.Short = `*Public Preview* Update a Database Instance.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update a Database Instance.

  Update a Database Instance.

  For new workloads, Databricks recommends the Postgres API equivalents: [Update
  a project] and [Update an endpoint].

  [Update a project]: https://docs.databricks.com/api/postgres/v1/update-project
  [Update an endpoint]: https://docs.databricks.com/api/postgres/v1/update-endpoint

  Arguments:
    NAME: The name of the instance. This is the unique identifier for the instance.
      Must be 1 to 63 characters long, contain only letters, digits and hyphens,
      start with a letter, and not contain consecutive hyphens.
    UPDATE_MASK: The list of fields to update. If unspecified, all fields will be updated
      when possible. Use "*" to update every field. To wipe out custom_tags,
      specify custom_tags in the update_mask with an empty custom_tags list.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateDatabaseInstanceJson.Unmarshal(&updateDatabaseInstanceReq.DatabaseInstance)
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
		updateDatabaseInstanceReq.Name = args[0]
		updateDatabaseInstanceReq.UpdateMask = args[1]

		response, err := w.Database.UpdateDatabaseInstance(ctx, updateDatabaseInstanceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateDatabaseInstanceOverrides {
		fn(cmd, &updateDatabaseInstanceReq)
	}

	return cmd
}

// start update-synced-database-table command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSyncedDatabaseTableOverrides []func(
	*cobra.Command,
	*database.UpdateSyncedDatabaseTableRequest,
)

func newUpdateSyncedDatabaseTable() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSyncedDatabaseTableReq database.UpdateSyncedDatabaseTableRequest
	updateSyncedDatabaseTableReq.SyncedTable = database.SyncedDatabaseTable{}
	var updateSyncedDatabaseTableJson flags.JsonFlag

	cmd.Flags().Var(&updateSyncedDatabaseTableJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: data_synchronization_status
	cmd.Flags().StringVar(&updateSyncedDatabaseTableReq.SyncedTable.DatabaseInstanceName, "database-instance-name", updateSyncedDatabaseTableReq.SyncedTable.DatabaseInstanceName, `Name of the target database instance.`)
	cmd.Flags().StringVar(&updateSyncedDatabaseTableReq.SyncedTable.LogicalDatabaseName, "logical-database-name", updateSyncedDatabaseTableReq.SyncedTable.LogicalDatabaseName, `Target Postgres database object (logical database) name for this table.`)
	// TODO: complex arg: spec

	cmd.Use = "update-synced-database-table NAME UPDATE_MASK"
	cmd.Short = `Update a Synced Database Table.`
	cmd.Long = `Update a Synced Database Table.

  This API is currently unimplemented, but exposed for Terraform support.

  Arguments:
    NAME: Full three-part (catalog, schema, table) name of the table.
    UPDATE_MASK: The list of fields to update. Updatable paths include
      spec.accelerated_sync and *.`

	// This command is being previewed; hide from help output.
	cmd.Hidden = true

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateSyncedDatabaseTableJson.Unmarshal(&updateSyncedDatabaseTableReq.SyncedTable)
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
		updateSyncedDatabaseTableReq.Name = args[0]
		updateSyncedDatabaseTableReq.UpdateMask = args[1]

		response, err := w.Database.UpdateSyncedDatabaseTable(ctx, updateSyncedDatabaseTableReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSyncedDatabaseTableOverrides {
		fn(cmd, &updateSyncedDatabaseTableReq)
	}

	return cmd
}

// end service Database

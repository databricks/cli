// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package external_metadata

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "external-metadata",
	Short:   `*Public Preview* External Metadata objects enable customers to register and manage metadata about external systems within Unity Catalog.`,
	GroupID: "catalog",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

External Metadata objects enable customers to register and manage metadata
  about external systems within Unity Catalog.

  These APIs provide a standardized way to create, update, retrieve, list, and
  delete external metadata objects. Fine-grained authorization ensures that only
  users with appropriate permissions can view and manage external metadata
  objects.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	createExternalMetadataCmd := newCreateExternalMetadata()
	root.RegisterGenerateSkeleton[catalog.ExternalMetadata](createExternalMetadataCmd)
	cmd.AddCommand(createExternalMetadataCmd)
	cmd.AddCommand(newDeleteExternalMetadata())
	cmd.AddCommand(newGetExternalMetadata())
	cmd.AddCommand(newListExternalMetadata())
	updateExternalMetadataCmd := newUpdateExternalMetadata()
	root.RegisterGenerateSkeleton[catalog.ExternalMetadata](updateExternalMetadataCmd)
	cmd.AddCommand(updateExternalMetadataCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-external-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExternalMetadataOverrides []func(
	*cobra.Command,
	*catalog.CreateExternalMetadataRequest,
)

func newCreateExternalMetadata() *cobra.Command {
	cmd := &cobra.Command{}

	var createExternalMetadataReq catalog.CreateExternalMetadataRequest
	createExternalMetadataReq.ExternalMetadata = catalog.ExternalMetadata{}
	var createExternalMetadataJson flags.JsonFlag

	cmd.Flags().Var(&createExternalMetadataJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: columns
	cmd.Flags().StringVar(&createExternalMetadataReq.ExternalMetadata.Description, "description", createExternalMetadataReq.ExternalMetadata.Description, `User-provided free-form text description of the object.`)
	cmd.Flags().StringVar(&createExternalMetadataReq.ExternalMetadata.Owner, "owner", createExternalMetadataReq.ExternalMetadata.Owner, `Owner of the external metadata object.`)
	// TODO: map via StringToStringVar: properties
	cmd.Flags().StringVar(&createExternalMetadataReq.ExternalMetadata.Url, "url", createExternalMetadataReq.ExternalMetadata.Url, `URL of the object in the external system.`)

	cmd.Use = "create-external-metadata NAME SYSTEM_TYPE ENTITY_TYPE"
	cmd.Short = `*Public Preview* Create an external metadata object.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create an external metadata object.

  Creates a new external metadata object in the parent metastore if the caller
  is a metastore admin or has the **CREATE_EXTERNAL_METADATA** privilege. Grants
  **BROWSE** to all account users upon creation by default.

  Arguments:
    NAME: Name of the external metadata object. The name is unique within the
      metastore, must follow the [Unity Catalog naming requirements], and is
      stored in lowercase. It cannot be changed after creation, and external
      lineage relationships refer to the object by this name.

      [Unity Catalog naming requirements]: https://docs.databricks.com/aws/en/data-governance/unity-catalog/requirements#naming-requirements
    SYSTEM_TYPE: Type of the external system that holds the object. Use OTHER for a
      system that is not in the list.
      Supported values: [
        AMAZON_REDSHIFT,
        AZURE_SYNAPSE,
        CONFLUENT,
        DATABRICKS,
        GOOGLE_BIGQUERY,
        KAFKA,
        LOOKER,
        MICROSOFT_FABRIC,
        MICROSOFT_SQL_SERVER,
        MONGODB,
        MYSQL,
        ORACLE,
        OTHER,
        POSTGRESQL,
        POWER_BI,
        SALESFORCE,
        SAP,
        SERVICENOW,
        SNOWFLAKE,
        STREAM_NATIVE,
        TABLEAU,
        TERADATA,
        WORKDAY,
      ]
    ENTITY_TYPE: Type of the object within the external system, such as a table, a report,
      or a dashboard. The value is free-form text of at most 255 characters.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'system_type', 'entity_type' in your JSON input")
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
			diags := createExternalMetadataJson.Unmarshal(&createExternalMetadataReq.ExternalMetadata)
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
			createExternalMetadataReq.ExternalMetadata.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createExternalMetadataReq.ExternalMetadata.SystemType)
			if err != nil {
				return fmt.Errorf("invalid SYSTEM_TYPE: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			createExternalMetadataReq.ExternalMetadata.EntityType = args[2]
		}

		response, err := w.ExternalMetadata.CreateExternalMetadata(ctx, createExternalMetadataReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExternalMetadataOverrides {
		fn(cmd, &createExternalMetadataReq)
	}

	return cmd
}

// start delete-external-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExternalMetadataOverrides []func(
	*cobra.Command,
	*catalog.DeleteExternalMetadataRequest,
)

func newDeleteExternalMetadata() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExternalMetadataReq catalog.DeleteExternalMetadataRequest

	cmd.Use = "delete-external-metadata NAME"
	cmd.Short = `*Public Preview* Delete an external metadata object.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete an external metadata object.

  Deletes the external metadata object that matches the supplied name. Every
  external lineage relationship in which the object is the source or the target
  is deleted with it. The caller must be a metastore admin, the owner of the
  external metadata object, or a user that has the **MANAGE** privilege.

  Arguments:
    NAME: Name of the external metadata object to delete.`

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

		deleteExternalMetadataReq.Name = args[0]

		err = w.ExternalMetadata.DeleteExternalMetadata(ctx, deleteExternalMetadataReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExternalMetadataOverrides {
		fn(cmd, &deleteExternalMetadataReq)
	}

	return cmd
}

// start get-external-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExternalMetadataOverrides []func(
	*cobra.Command,
	*catalog.GetExternalMetadataRequest,
)

func newGetExternalMetadata() *cobra.Command {
	cmd := &cobra.Command{}

	var getExternalMetadataReq catalog.GetExternalMetadataRequest

	cmd.Use = "get-external-metadata NAME"
	cmd.Short = `*Public Preview* Get an external metadata object.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get an external metadata object.

  Gets the specified external metadata object in a metastore. The caller must be
  a metastore admin, the owner of the external metadata object, or a user that
  has the **BROWSE** privilege.

  Arguments:
    NAME: Name of the external metadata object to get.`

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

		getExternalMetadataReq.Name = args[0]

		response, err := w.ExternalMetadata.GetExternalMetadata(ctx, getExternalMetadataReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getExternalMetadataOverrides {
		fn(cmd, &getExternalMetadataReq)
	}

	return cmd
}

// start list-external-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExternalMetadataOverrides []func(
	*cobra.Command,
	*catalog.ListExternalMetadataRequest,
)

func newListExternalMetadata() *cobra.Command {
	cmd := &cobra.Command{}

	var listExternalMetadataReq catalog.ListExternalMetadataRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listExternalMetadataLimit int

	cmd.Flags().IntVar(&listExternalMetadataReq.PageSize, "page-size", listExternalMetadataReq.PageSize, `Specifies the maximum number of external metadata objects to return in a single response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExternalMetadataLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listExternalMetadataReq.PageToken, "page-token", listExternalMetadataReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-external-metadata"
	cmd.Short = `*Public Preview* List external metadata objects.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List external metadata objects.

  Gets an array of external metadata objects in the metastore. If the caller is
  the metastore admin, all external metadata objects will be retrieved.
  Otherwise, only external metadata objects that the caller has **BROWSE** on
  will be retrieved. There is no guarantee of a specific ordering of the
  elements in the array.`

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

		response := w.ExternalMetadata.ListExternalMetadata(ctx, listExternalMetadataReq)
		if listExternalMetadataLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExternalMetadataLimit)
		}
		if listExternalMetadataLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExternalMetadataLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExternalMetadataOverrides {
		fn(cmd, &listExternalMetadataReq)
	}

	return cmd
}

// start update-external-metadata command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExternalMetadataOverrides []func(
	*cobra.Command,
	*catalog.UpdateExternalMetadataRequest,
)

func newUpdateExternalMetadata() *cobra.Command {
	cmd := &cobra.Command{}

	var updateExternalMetadataReq catalog.UpdateExternalMetadataRequest
	updateExternalMetadataReq.ExternalMetadata = catalog.ExternalMetadata{}
	var updateExternalMetadataJson flags.JsonFlag

	cmd.Flags().Var(&updateExternalMetadataJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: columns
	cmd.Flags().StringVar(&updateExternalMetadataReq.ExternalMetadata.Description, "description", updateExternalMetadataReq.ExternalMetadata.Description, `User-provided free-form text description of the object.`)
	cmd.Flags().StringVar(&updateExternalMetadataReq.ExternalMetadata.Owner, "owner", updateExternalMetadataReq.ExternalMetadata.Owner, `Owner of the external metadata object.`)
	// TODO: map via StringToStringVar: properties
	cmd.Flags().StringVar(&updateExternalMetadataReq.ExternalMetadata.Url, "url", updateExternalMetadataReq.ExternalMetadata.Url, `URL of the object in the external system.`)

	cmd.Use = "update-external-metadata NAME UPDATE_MASK SYSTEM_TYPE ENTITY_TYPE"
	cmd.Short = `*Public Preview* Update an external metadata object.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update an external metadata object.

  Updates the external metadata object that matches the supplied name. The
  caller can only update either the owner or other metadata fields in one
  request. The caller must be a metastore admin, the owner of the external
  metadata object, or a user that has the **MODIFY** privilege. If the caller is
  updating the owner, they must also have the **MANAGE** privilege.

  Arguments:
    NAME: Name of the external metadata object. The name is unique within the
      metastore, must follow the [Unity Catalog naming requirements], and is
      stored in lowercase. It cannot be changed after creation, and external
      lineage relationships refer to the object by this name.

      [Unity Catalog naming requirements]: https://docs.databricks.com/aws/en/data-governance/unity-catalog/requirements#naming-requirements
    UPDATE_MASK: Comma-separated list of the fields to update, for example
      description,properties. Only the listed fields change. The other fields
      keep their current values. The mask must not be empty.
    SYSTEM_TYPE: Type of the external system that holds the object. Use OTHER for a
      system that is not in the list.
      Supported values: [
        AMAZON_REDSHIFT,
        AZURE_SYNAPSE,
        CONFLUENT,
        DATABRICKS,
        GOOGLE_BIGQUERY,
        KAFKA,
        LOOKER,
        MICROSOFT_FABRIC,
        MICROSOFT_SQL_SERVER,
        MONGODB,
        MYSQL,
        ORACLE,
        OTHER,
        POSTGRESQL,
        POWER_BI,
        SALESFORCE,
        SAP,
        SERVICENOW,
        SNOWFLAKE,
        STREAM_NATIVE,
        TABLEAU,
        TERADATA,
        WORKDAY,
      ]
    ENTITY_TYPE: Type of the object within the external system, such as a table, a report,
      or a dashboard. The value is free-form text of at most 255 characters.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'name', 'system_type', 'entity_type' in your JSON input")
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
			diags := updateExternalMetadataJson.Unmarshal(&updateExternalMetadataReq.ExternalMetadata)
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
		updateExternalMetadataReq.Name = args[0]
		updateExternalMetadataReq.UpdateMask = args[1]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &updateExternalMetadataReq.ExternalMetadata.SystemType)
			if err != nil {
				return fmt.Errorf("invalid SYSTEM_TYPE: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			updateExternalMetadataReq.ExternalMetadata.EntityType = args[3]
		}

		response, err := w.ExternalMetadata.UpdateExternalMetadata(ctx, updateExternalMetadataReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateExternalMetadataOverrides {
		fn(cmd, &updateExternalMetadataReq)
	}

	return cmd
}

// end service ExternalMetadata

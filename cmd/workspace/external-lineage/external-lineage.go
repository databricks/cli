// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package external_lineage

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	externallineage "github.com/databricks/sdk-go/uc/externallineage/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "external-lineage",
	Short:   `*Public Preview* External Lineage APIs enable defining and managing lineage relationships between Databricks objects and external systems.`,
	GroupID: "catalog",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

External Lineage APIs enable defining and managing lineage relationships
  between Databricks objects and external systems. These APIs allow users to
  capture data flows connecting Databricks tables, models, and file paths with
  external metadata objects.

  With these APIs, users can create, update, delete, and list lineage
  relationships with support for column-level mappings and custom properties.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	cmd.AddCommand(newCreateExternalLineageRelationship(ctx))
	cmd.AddCommand(newDeleteExternalLineageRelationship(ctx))
	cmd.AddCommand(newListExternalLineageRelationships(ctx))
	cmd.AddCommand(newUpdateExternalLineageRelationship())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-external-lineage-relationship command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExternalLineageRelationshipOverrides []func(
	*cobra.Command,
	*catalog.CreateExternalLineageRelationshipRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExternalLineageRelationshipModularOverrides []func(
	*cobra.Command,
	*externallineage.CreateExternalLineageRelationshipRequest,
)

func newCreateExternalLineageRelationship(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "external-lineage", newCreateExternalLineageRelationshipLegacy, newCreateExternalLineageRelationshipModular)
}

func newCreateExternalLineageRelationshipLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createExternalLineageRelationshipReq catalog.CreateExternalLineageRelationshipRequest
	createExternalLineageRelationshipReq.ExternalLineageRelationship = catalog.CreateRequestExternalLineage{}
	var createExternalLineageRelationshipJson flags.JsonFlag

	cmd.Flags().Var(&createExternalLineageRelationshipJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: columns
	// TODO: map via StringToStringVar: properties

	cmd.Use = "create-external-lineage-relationship SOURCE TARGET"
	cmd.Short = `*Public Preview* Create an external lineage relationship.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create an external lineage relationship.

  Creates an external lineage relationship between a Databricks or external
  metadata object and another external metadata object.

  Arguments:
    SOURCE: Source object of the external lineage relationship.
    TARGET: Target object of the external lineage relationship.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'source', 'target' in your JSON input")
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
			diags := createExternalLineageRelationshipJson.Unmarshal(&createExternalLineageRelationshipReq.ExternalLineageRelationship)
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
			_, err = fmt.Sscan(args[0], &createExternalLineageRelationshipReq.ExternalLineageRelationship.Source)
			if err != nil {
				return fmt.Errorf("invalid SOURCE: %s", args[0])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createExternalLineageRelationshipReq.ExternalLineageRelationship.Target)
			if err != nil {
				return fmt.Errorf("invalid TARGET: %s", args[1])
			}

		}

		response, err := w.ExternalLineage.CreateExternalLineageRelationship(ctx, createExternalLineageRelationshipReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExternalLineageRelationshipOverrides {
		fn(cmd, &createExternalLineageRelationshipReq)
	}

	return cmd
}

func newCreateExternalLineageRelationshipModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createExternalLineageRelationshipReq externallineage.CreateExternalLineageRelationshipRequest
	createExternalLineageRelationshipReq.ExternalLineageRelationship = &externallineage.CreateRequestExternalLineage{}
	var createExternalLineageRelationshipJson flags.JsonFlag

	cmd.Flags().Var(&createExternalLineageRelationshipJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "create-external-lineage-relationship SOURCE TARGET"
	cmd.Short = `*Public Preview* Create an external lineage relationship.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Create an external lineage relationship.

  Creates an external lineage relationship between a Databricks or external
  metadata object and another external metadata object.

  Arguments:
    SOURCE: Source object of the external lineage relationship.
    TARGET: Target object of the external lineage relationship.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'source', 'target' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, externallineage.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createExternalLineageRelationshipJson, createExternalLineageRelationshipReq.ExternalLineageRelationship, &climodMapping, "uc/externallineage/v1.CreateRequestExternalLineage")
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
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid SOURCE: %s", args[0])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid TARGET: %s", args[1])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if createExternalLineageRelationshipReq.ExternalLineageRelationship.Source == nil {
			createExternalLineageRelationshipReq.ExternalLineageRelationship.Source = new(externallineage.ExternalLineageRelationshipObject)
		}
		// A required message gets an empty one, whose own fields stay unset.
		if createExternalLineageRelationshipReq.ExternalLineageRelationship.Target == nil {
			createExternalLineageRelationshipReq.ExternalLineageRelationship.Target = new(externallineage.ExternalLineageRelationshipObject)
		}

		response, err := c.CreateExternalLineageRelationship(ctx, createExternalLineageRelationshipReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExternalLineageRelationshipModularOverrides {
		fn(cmd, &createExternalLineageRelationshipReq)
	}

	return cmd
}

// start delete-external-lineage-relationship command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExternalLineageRelationshipOverrides []func(
	*cobra.Command,
	*catalog.DeleteExternalLineageRelationshipRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExternalLineageRelationshipModularOverrides []func(
	*cobra.Command,
	*externallineage.DeleteExternalLineageRelationshipRequest,
)

func newDeleteExternalLineageRelationship(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "external-lineage", newDeleteExternalLineageRelationshipLegacy, newDeleteExternalLineageRelationshipModular)
}

func newDeleteExternalLineageRelationshipLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExternalLineageRelationshipReq catalog.DeleteExternalLineageRelationshipRequest
	var deleteExternalLineageRelationshipJson flags.JsonFlag

	cmd.Flags().Var(&deleteExternalLineageRelationshipJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-external-lineage-relationship"
	cmd.Short = `*Public Preview* Delete an external lineage relationship.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete an external lineage relationship.

  Deletes an external lineage relationship between a Databricks or external
  metadata object and another external metadata object.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := deleteExternalLineageRelationshipJson.Unmarshal(&deleteExternalLineageRelationshipReq)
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

		err = w.ExternalLineage.DeleteExternalLineageRelationship(ctx, deleteExternalLineageRelationshipReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExternalLineageRelationshipOverrides {
		fn(cmd, &deleteExternalLineageRelationshipReq)
	}

	return cmd
}

func newDeleteExternalLineageRelationshipModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExternalLineageRelationshipReq externallineage.DeleteExternalLineageRelationshipRequest
	var deleteExternalLineageRelationshipJson flags.JsonFlag

	cmd.Flags().Var(&deleteExternalLineageRelationshipJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "delete-external-lineage-relationship"
	cmd.Short = `*Public Preview* Delete an external lineage relationship.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Delete an external lineage relationship.

  Deletes an external lineage relationship between a Databricks or external
  metadata object and another external metadata object.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, externallineage.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&deleteExternalLineageRelationshipJson, &deleteExternalLineageRelationshipReq, &climodMapping, "uc/externallineage/v1.DeleteExternalLineageRelationshipRequest")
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

		// The classic SDK sends a required field that nothing sets as its zero value.
		if deleteExternalLineageRelationshipReq.ExternalLineageRelationship == nil {
			deleteExternalLineageRelationshipReq.ExternalLineageRelationship = new(externallineage.DeleteRequestExternalLineage)
		}
		if deleteExternalLineageRelationshipReq.ExternalLineageRelationship.Source == nil {
			deleteExternalLineageRelationshipReq.ExternalLineageRelationship.Source = new(externallineage.ExternalLineageRelationshipObject)
		}
		if deleteExternalLineageRelationshipReq.ExternalLineageRelationship.Target == nil {
			deleteExternalLineageRelationshipReq.ExternalLineageRelationship.Target = new(externallineage.ExternalLineageRelationshipObject)
		}

		err = c.DeleteExternalLineageRelationship(ctx, deleteExternalLineageRelationshipReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExternalLineageRelationshipModularOverrides {
		fn(cmd, &deleteExternalLineageRelationshipReq)
	}

	return cmd
}

// start list-external-lineage-relationships command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExternalLineageRelationshipsOverrides []func(
	*cobra.Command,
	*catalog.ListExternalLineageRelationshipsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExternalLineageRelationshipsModularOverrides []func(
	*cobra.Command,
	*externallineage.ListExternalLineageRelationshipsRequest,
)

func newListExternalLineageRelationships(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "external-lineage", newListExternalLineageRelationshipsLegacy, newListExternalLineageRelationshipsModular)
}

func newListExternalLineageRelationshipsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listExternalLineageRelationshipsReq catalog.ListExternalLineageRelationshipsRequest
	var listExternalLineageRelationshipsJson flags.JsonFlag
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listExternalLineageRelationshipsLimit int

	cmd.Flags().Var(&listExternalLineageRelationshipsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().IntVar(&listExternalLineageRelationshipsReq.PageSize, "page-size", listExternalLineageRelationshipsReq.PageSize, `Specifies the maximum number of external lineage relationships to return in a single response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExternalLineageRelationshipsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listExternalLineageRelationshipsReq.PageToken, "page-token", listExternalLineageRelationshipsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-external-lineage-relationships"
	cmd.Short = `*Public Preview* List external lineage relationships.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List external lineage relationships.

  Lists external lineage relationships of a Databricks object or external
  metadata given a supplied direction.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := listExternalLineageRelationshipsJson.Unmarshal(&listExternalLineageRelationshipsReq)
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

		response := w.ExternalLineage.ListExternalLineageRelationships(ctx, listExternalLineageRelationshipsReq)
		if listExternalLineageRelationshipsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExternalLineageRelationshipsLimit)
		}
		if listExternalLineageRelationshipsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExternalLineageRelationshipsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExternalLineageRelationshipsOverrides {
		fn(cmd, &listExternalLineageRelationshipsReq)
	}

	return cmd
}

func newListExternalLineageRelationshipsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listExternalLineageRelationshipsReq externallineage.ListExternalLineageRelationshipsRequest
	var listExternalLineageRelationshipsJson flags.JsonFlag
	var listExternalLineageRelationshipsLimit int

	cmd.Flags().Var(&listExternalLineageRelationshipsJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &listExternalLineageRelationshipsReq.PageSize, "page-size", `Specifies the maximum number of external lineage relationships to return in a single response.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExternalLineageRelationshipsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listExternalLineageRelationshipsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-external-lineage-relationships"
	cmd.Short = `*Public Preview* List external lineage relationships.`
	cmd.Long = `This command is in Public Preview and may change without notice.

List external lineage relationships.

  Lists external lineage relationships of a Databricks object or external
  metadata given a supplied direction.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, externallineage.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&listExternalLineageRelationshipsJson, &listExternalLineageRelationshipsReq, &climodMapping, "uc/externallineage/v1.ListExternalLineageRelationshipsRequest")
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

		// The classic SDK sends a required field that nothing sets as its zero value.
		ctx = sdkgo.WithRequiredQueryEnum(ctx, "lineage_direction")
		if listExternalLineageRelationshipsReq.ObjectInfo == nil {
			listExternalLineageRelationshipsReq.ObjectInfo = new(externallineage.ExternalLineageRelationshipObject)
		}

		if listExternalLineageRelationshipsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExternalLineageRelationshipsLimit)
		}
		if listExternalLineageRelationshipsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExternalLineageRelationshipsLimit)
		}
		items := c.ListExternalLineageRelationshipsIter(sdkgo.WithPaginationUserAgent(ctx), listExternalLineageRelationshipsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExternalLineageRelationshipsModularOverrides {
		fn(cmd, &listExternalLineageRelationshipsReq)
	}

	return cmd
}

// start update-external-lineage-relationship command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExternalLineageRelationshipOverrides []func(
	*cobra.Command,
	*catalog.UpdateExternalLineageRelationshipRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExternalLineageRelationshipModularOverrides []func(
	*cobra.Command,
	*externallineage.UpdateExternalLineageRelationshipRequest,
)

func newUpdateExternalLineageRelationship() *cobra.Command {
	cmd := &cobra.Command{}

	var updateExternalLineageRelationshipReq catalog.UpdateExternalLineageRelationshipRequest
	updateExternalLineageRelationshipReq.ExternalLineageRelationship = catalog.UpdateRequestExternalLineage{}
	var updateExternalLineageRelationshipJson flags.JsonFlag

	cmd.Flags().Var(&updateExternalLineageRelationshipJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: columns
	// TODO: map via StringToStringVar: properties

	cmd.Use = "update-external-lineage-relationship UPDATE_MASK SOURCE TARGET"
	cmd.Short = `*Public Preview* Update an external lineage relationship.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update an external lineage relationship.

  Updates an external lineage relationship between a Databricks or external
  metadata object and another external metadata object.

  Arguments:
    UPDATE_MASK: The fields of the relationship to update. The field mask must be a single
      string, with multiple fields separated by commas (no spaces), for example
      columns,properties. The source and target identify the relationship
      and cannot be changed.
    SOURCE: Source object of the external lineage relationship.
    TARGET: Target object of the external lineage relationship.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only UPDATE_MASK as positional arguments. Provide 'source', 'target' in your JSON input")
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
			diags := updateExternalLineageRelationshipJson.Unmarshal(&updateExternalLineageRelationshipReq.ExternalLineageRelationship)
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
		updateExternalLineageRelationshipReq.UpdateMask = args[0]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &updateExternalLineageRelationshipReq.ExternalLineageRelationship.Source)
			if err != nil {
				return fmt.Errorf("invalid SOURCE: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &updateExternalLineageRelationshipReq.ExternalLineageRelationship.Target)
			if err != nil {
				return fmt.Errorf("invalid TARGET: %s", args[2])
			}

		}

		response, err := w.ExternalLineage.UpdateExternalLineageRelationship(ctx, updateExternalLineageRelationshipReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateExternalLineageRelationshipOverrides {
		fn(cmd, &updateExternalLineageRelationshipReq)
	}

	return cmd
}

// end service ExternalLineage

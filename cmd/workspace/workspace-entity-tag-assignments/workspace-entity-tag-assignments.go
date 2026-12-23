// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package workspace_entity_tag_assignments

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/tags"
	tagassignments "github.com/databricks/sdk-go/tagassignments/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "workspace-entity-tag-assignments",
	Short:   `Manage tag assignments on workspace-scoped objects.`,
	GroupID: "tags",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Manage tag assignments on workspace-scoped objects.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateTagAssignment(ctx))
	cmd.AddCommand(newDeleteTagAssignment(ctx))
	cmd.AddCommand(newGetTagAssignment(ctx))
	cmd.AddCommand(newListTagAssignments(ctx))
	cmd.AddCommand(newUpdateTagAssignment())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-tag-assignment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createTagAssignmentOverrides []func(
	*cobra.Command,
	*tags.CreateTagAssignmentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createTagAssignmentModularOverrides []func(
	*cobra.Command,
	*tagassignments.CreateTagAssignmentRequest,
)

func newCreateTagAssignment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-entity-tag-assignments", newCreateTagAssignmentLegacy, newCreateTagAssignmentModular)
}

func newCreateTagAssignmentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createTagAssignmentReq tags.CreateTagAssignmentRequest
	createTagAssignmentReq.TagAssignment = tags.TagAssignment{}
	var createTagAssignmentJson flags.JsonFlag

	cmd.Flags().Var(&createTagAssignmentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createTagAssignmentReq.TagAssignment.TagValue, "tag-value", createTagAssignmentReq.TagAssignment.TagValue, `The value of the tag.`)

	cmd.Use = "create-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY"
	cmd.Short = `Create a tag assignment for an entity.`
	cmd.Long = `Create a tag assignment for an entity.

  Create a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'entity_type', 'entity_id', 'tag_key' in your JSON input")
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
			diags := createTagAssignmentJson.Unmarshal(&createTagAssignmentReq.TagAssignment)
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
			createTagAssignmentReq.TagAssignment.EntityType = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createTagAssignmentReq.TagAssignment.EntityId = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createTagAssignmentReq.TagAssignment.TagKey = args[2]
		}

		response, err := w.WorkspaceEntityTagAssignments.CreateTagAssignment(ctx, createTagAssignmentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createTagAssignmentOverrides {
		fn(cmd, &createTagAssignmentReq)
	}

	return cmd
}

func newCreateTagAssignmentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createTagAssignmentReq tagassignments.CreateTagAssignmentRequest
	createTagAssignmentReq.TagAssignment = &tagassignments.TagAssignment{}
	var createTagAssignmentJson flags.JsonFlag

	cmd.Flags().Var(&createTagAssignmentJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createTagAssignmentReq.TagAssignment.TagValue, "tag-value", `The value of the tag.`)

	cmd.Use = "create-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY"
	cmd.Short = `Create a tag assignment for an entity.`
	cmd.Long = `Create a tag assignment for an entity.

  Create a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'entity_type', 'entity_id', 'tag_key' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, tagassignments.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createTagAssignmentJson, createTagAssignmentReq.TagAssignment, &climodMapping, "tagassignments/v1.TagAssignment")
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
			createTagAssignmentReq.TagAssignment.EntityType = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createTagAssignmentReq.TagAssignment.EntityId = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createTagAssignmentReq.TagAssignment.TagKey = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createTagAssignmentReq.TagAssignment.EntityId == nil {
			createTagAssignmentReq.TagAssignment.EntityId = new(string)
		}
		if createTagAssignmentReq.TagAssignment.EntityType == nil {
			createTagAssignmentReq.TagAssignment.EntityType = new(string)
		}
		if createTagAssignmentReq.TagAssignment.TagKey == nil {
			createTagAssignmentReq.TagAssignment.TagKey = new(string)
		}

		response, err := c.CreateTagAssignment(ctx, createTagAssignmentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createTagAssignmentModularOverrides {
		fn(cmd, &createTagAssignmentReq)
	}

	return cmd
}

// start delete-tag-assignment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTagAssignmentOverrides []func(
	*cobra.Command,
	*tags.DeleteTagAssignmentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteTagAssignmentModularOverrides []func(
	*cobra.Command,
	*tagassignments.DeleteTagAssignmentRequest,
)

func newDeleteTagAssignment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-entity-tag-assignments", newDeleteTagAssignmentLegacy, newDeleteTagAssignmentModular)
}

func newDeleteTagAssignmentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTagAssignmentReq tags.DeleteTagAssignmentRequest

	cmd.Use = "delete-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY"
	cmd.Short = `Delete a tag assignment for an entity.`
	cmd.Long = `Delete a tag assignment for an entity.

  Delete a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed`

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

		deleteTagAssignmentReq.EntityType = args[0]
		deleteTagAssignmentReq.EntityId = args[1]
		deleteTagAssignmentReq.TagKey = args[2]

		err = w.WorkspaceEntityTagAssignments.DeleteTagAssignment(ctx, deleteTagAssignmentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTagAssignmentOverrides {
		fn(cmd, &deleteTagAssignmentReq)
	}

	return cmd
}

func newDeleteTagAssignmentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteTagAssignmentReq tagassignments.DeleteTagAssignmentRequest

	cmd.Use = "delete-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY"
	cmd.Short = `Delete a tag assignment for an entity.`
	cmd.Long = `Delete a tag assignment for an entity.

  Delete a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed`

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
		c, err := sdkgo.NewClient(ctx, w.Config, tagassignments.NewClient)
		if err != nil {
			return err
		}
		deleteTagAssignmentReq.EntityType = &args[0]
		deleteTagAssignmentReq.EntityId = &args[1]
		deleteTagAssignmentReq.TagKey = &args[2]

		err = c.DeleteTagAssignment(ctx, deleteTagAssignmentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteTagAssignmentModularOverrides {
		fn(cmd, &deleteTagAssignmentReq)
	}

	return cmd
}

// start get-tag-assignment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getTagAssignmentOverrides []func(
	*cobra.Command,
	*tags.GetTagAssignmentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getTagAssignmentModularOverrides []func(
	*cobra.Command,
	*tagassignments.GetTagAssignmentRequest,
)

func newGetTagAssignment(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-entity-tag-assignments", newGetTagAssignmentLegacy, newGetTagAssignmentModular)
}

func newGetTagAssignmentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getTagAssignmentReq tags.GetTagAssignmentRequest

	cmd.Use = "get-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY"
	cmd.Short = `Get a tag assignment for an entity.`
	cmd.Long = `Get a tag assignment for an entity.

  Get a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed`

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

		getTagAssignmentReq.EntityType = args[0]
		getTagAssignmentReq.EntityId = args[1]
		getTagAssignmentReq.TagKey = args[2]

		response, err := w.WorkspaceEntityTagAssignments.GetTagAssignment(ctx, getTagAssignmentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getTagAssignmentOverrides {
		fn(cmd, &getTagAssignmentReq)
	}

	return cmd
}

func newGetTagAssignmentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getTagAssignmentReq tagassignments.GetTagAssignmentRequest

	cmd.Use = "get-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY"
	cmd.Short = `Get a tag assignment for an entity.`
	cmd.Long = `Get a tag assignment for an entity.

  Get a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed`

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
		c, err := sdkgo.NewClient(ctx, w.Config, tagassignments.NewClient)
		if err != nil {
			return err
		}
		getTagAssignmentReq.EntityType = &args[0]
		getTagAssignmentReq.EntityId = &args[1]
		getTagAssignmentReq.TagKey = &args[2]

		response, err := c.GetTagAssignment(ctx, getTagAssignmentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getTagAssignmentModularOverrides {
		fn(cmd, &getTagAssignmentReq)
	}

	return cmd
}

// start list-tag-assignments command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listTagAssignmentsOverrides []func(
	*cobra.Command,
	*tags.ListTagAssignmentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listTagAssignmentsModularOverrides []func(
	*cobra.Command,
	*tagassignments.ListTagAssignmentsRequest,
)

func newListTagAssignments(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "workspace-entity-tag-assignments", newListTagAssignmentsLegacy, newListTagAssignmentsModular)
}

func newListTagAssignmentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listTagAssignmentsReq tags.ListTagAssignmentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listTagAssignmentsLimit int

	cmd.Flags().IntVar(&listTagAssignmentsReq.PageSize, "page-size", listTagAssignmentsReq.PageSize, `Optional.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listTagAssignmentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listTagAssignmentsReq.PageToken, "page-token", listTagAssignmentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-tag-assignments ENTITY_TYPE ENTITY_ID"
	cmd.Short = `List tag assignments for an entity.`
	cmd.Long = `List tag assignments for an entity.

  List the tag assignments for an entity

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name`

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

		listTagAssignmentsReq.EntityType = args[0]
		listTagAssignmentsReq.EntityId = args[1]

		response := w.WorkspaceEntityTagAssignments.ListTagAssignments(ctx, listTagAssignmentsReq)
		if listTagAssignmentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listTagAssignmentsLimit)
		}
		if listTagAssignmentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listTagAssignmentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listTagAssignmentsOverrides {
		fn(cmd, &listTagAssignmentsReq)
	}

	return cmd
}

func newListTagAssignmentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listTagAssignmentsReq tagassignments.ListTagAssignmentsRequest
	var listTagAssignmentsLimit int
	flags.PtrVar(cmd.Flags(), &listTagAssignmentsReq.PageSize, "page-size", `Optional.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listTagAssignmentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listTagAssignmentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-tag-assignments ENTITY_TYPE ENTITY_ID"
	cmd.Short = `List tag assignments for an entity.`
	cmd.Long = `List tag assignments for an entity.

  List the tag assignments for an entity

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name`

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
		c, err := sdkgo.NewClient(ctx, w.Config, tagassignments.NewClient)
		if err != nil {
			return err
		}
		listTagAssignmentsReq.EntityType = &args[0]
		listTagAssignmentsReq.EntityId = &args[1]

		if listTagAssignmentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listTagAssignmentsLimit)
		}
		if listTagAssignmentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listTagAssignmentsLimit)
		}
		items := c.ListTagAssignmentsIter(sdkgo.WithPaginationUserAgent(ctx), listTagAssignmentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listTagAssignmentsModularOverrides {
		fn(cmd, &listTagAssignmentsReq)
	}

	return cmd
}

// start update-tag-assignment command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateTagAssignmentOverrides []func(
	*cobra.Command,
	*tags.UpdateTagAssignmentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateTagAssignmentModularOverrides []func(
	*cobra.Command,
	*tagassignments.UpdateTagAssignmentRequest,
)

func newUpdateTagAssignment() *cobra.Command {
	cmd := &cobra.Command{}

	var updateTagAssignmentReq tags.UpdateTagAssignmentRequest
	updateTagAssignmentReq.TagAssignment = tags.TagAssignment{}
	var updateTagAssignmentJson flags.JsonFlag

	cmd.Flags().Var(&updateTagAssignmentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateTagAssignmentReq.TagAssignment.TagValue, "tag-value", updateTagAssignmentReq.TagAssignment.TagValue, `The value of the tag.`)

	cmd.Use = "update-tag-assignment ENTITY_TYPE ENTITY_ID TAG_KEY UPDATE_MASK"
	cmd.Short = `Update a tag assignment for an entity.`
	cmd.Long = `Update a tag assignment for an entity.

  Update a tag assignment

  Arguments:
    ENTITY_TYPE: The type of entity to which the tag is assigned. Allowed values are apps,
      dashboards, geniespaces, notebooks
    ENTITY_ID: The identifier of the entity to which the tag is assigned. For apps, the
      entity_id is the app name
    TAG_KEY: The key of the tag. The characters , . : / - = and leading/trailing spaces
      are not allowed
    UPDATE_MASK: The comma-separated list of fields to update. Only tag_value can be
      updated, because the entity type, entity ID and tag key identify the tag
      assignment.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(4)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateTagAssignmentJson.Unmarshal(&updateTagAssignmentReq.TagAssignment)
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
		updateTagAssignmentReq.EntityType = args[0]
		updateTagAssignmentReq.EntityId = args[1]
		updateTagAssignmentReq.TagKey = args[2]
		updateTagAssignmentReq.UpdateMask = args[3]

		response, err := w.WorkspaceEntityTagAssignments.UpdateTagAssignment(ctx, updateTagAssignmentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateTagAssignmentOverrides {
		fn(cmd, &updateTagAssignmentReq)
	}

	return cmd
}

// end service WorkspaceEntityTagAssignments

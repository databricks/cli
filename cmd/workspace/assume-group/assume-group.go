// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package assume_group

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/iam"
	accessmanagement "github.com/databricks/sdk-go/accessmanagement/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "assume-group",
	Short:   `Manage the workspace's restricted sharing groups.`,
	GroupID: "iam",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Manage the workspace's restricted sharing groups.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	createRestrictedSharingGroupCmd := newCreateRestrictedSharingGroup(ctx)
	root.RegisterGenerateSkeleton[iam.RestrictedSharingGroup](createRestrictedSharingGroupCmd)
	cmd.AddCommand(createRestrictedSharingGroupCmd)
	cmd.AddCommand(newDeleteRestrictedSharingGroup(ctx))
	cmd.AddCommand(newGetRestrictedSharingGroup(ctx))
	cmd.AddCommand(newListRestrictedSharingGroups(ctx))

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-restricted-sharing-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRestrictedSharingGroupOverrides []func(
	*cobra.Command,
	*iam.CreateRestrictedSharingGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createRestrictedSharingGroupModularOverrides []func(
	*cobra.Command,
	*accessmanagement.CreateRestrictedSharingGroupRequest,
)

func newCreateRestrictedSharingGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "assume-group", newCreateRestrictedSharingGroupLegacy, newCreateRestrictedSharingGroupModular)
}

func newCreateRestrictedSharingGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createRestrictedSharingGroupReq iam.CreateRestrictedSharingGroupRequest
	createRestrictedSharingGroupReq.RestrictedSharingGroup = iam.RestrictedSharingGroup{}
	var createRestrictedSharingGroupJson flags.JsonFlag

	cmd.Flags().Var(&createRestrictedSharingGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createRestrictedSharingGroupReq.RestrictedSharingGroup.Name, "name", createRestrictedSharingGroupReq.RestrictedSharingGroup.Name, `The resource name of the restricted sharing group.`)

	cmd.Use = "create-restricted-sharing-group RESTRICTED_SHARING_GROUP_ID"
	cmd.Short = `Add a group to the restricted sharing list.`
	cmd.Long = `Add a group to the restricted sharing list.

  Adds a group to the workspace's restricted list. The workspace allows at most
  100 restricted sharing groups. Requires workspace admin.

  Arguments:
    RESTRICTED_SHARING_GROUP_ID: The numeric id of the group to restrict. The group must belong to the
      caller's account and can't be a system group.`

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
			diags := createRestrictedSharingGroupJson.Unmarshal(&createRestrictedSharingGroupReq.RestrictedSharingGroup)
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
		createRestrictedSharingGroupReq.RestrictedSharingGroupId = args[0]

		response, err := w.AssumeGroup.CreateRestrictedSharingGroup(ctx, createRestrictedSharingGroupReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRestrictedSharingGroupOverrides {
		fn(cmd, &createRestrictedSharingGroupReq)
	}

	return cmd
}

func newCreateRestrictedSharingGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createRestrictedSharingGroupReq accessmanagement.CreateRestrictedSharingGroupRequest
	createRestrictedSharingGroupReq.RestrictedSharingGroup = &accessmanagement.RestrictedSharingGroup{}
	var createRestrictedSharingGroupJson flags.JsonFlag

	cmd.Flags().Var(&createRestrictedSharingGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createRestrictedSharingGroupReq.RestrictedSharingGroup.Name, "name", `The resource name of the restricted sharing group.`)

	cmd.Use = "create-restricted-sharing-group RESTRICTED_SHARING_GROUP_ID"
	cmd.Short = `Add a group to the restricted sharing list.`
	cmd.Long = `Add a group to the restricted sharing list.

  Adds a group to the workspace's restricted list. The workspace allows at most
  100 restricted sharing groups. Requires workspace admin.

  Arguments:
    RESTRICTED_SHARING_GROUP_ID: The numeric id of the group to restrict. The group must belong to the
      caller's account and can't be a system group.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createRestrictedSharingGroupJson, createRestrictedSharingGroupReq.RestrictedSharingGroup, &climodMapping, "accessmanagement/v1.RestrictedSharingGroup")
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
		createRestrictedSharingGroupReq.RestrictedSharingGroupId = &args[0]

		response, err := c.CreateRestrictedSharingGroup(ctx, createRestrictedSharingGroupReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createRestrictedSharingGroupModularOverrides {
		fn(cmd, &createRestrictedSharingGroupReq)
	}

	return cmd
}

// start delete-restricted-sharing-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRestrictedSharingGroupOverrides []func(
	*cobra.Command,
	*iam.DeleteRestrictedSharingGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteRestrictedSharingGroupModularOverrides []func(
	*cobra.Command,
	*accessmanagement.DeleteRestrictedSharingGroupRequest,
)

func newDeleteRestrictedSharingGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "assume-group", newDeleteRestrictedSharingGroupLegacy, newDeleteRestrictedSharingGroupModular)
}

func newDeleteRestrictedSharingGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRestrictedSharingGroupReq iam.DeleteRestrictedSharingGroupRequest

	cmd.Use = "delete-restricted-sharing-group NAME"
	cmd.Short = `Remove a group from the restricted sharing list.`
	cmd.Long = `Remove a group from the restricted sharing list.

  Removes a group from the workspace's restricted list. Requires workspace
  admin.

  Arguments:
    NAME: The name of the restricted sharing group to delete. Format:
      restricted-sharing-groups/{restricted_sharing_group_id}`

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

		deleteRestrictedSharingGroupReq.Name = args[0]

		err = w.AssumeGroup.DeleteRestrictedSharingGroup(ctx, deleteRestrictedSharingGroupReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRestrictedSharingGroupOverrides {
		fn(cmd, &deleteRestrictedSharingGroupReq)
	}

	return cmd
}

func newDeleteRestrictedSharingGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteRestrictedSharingGroupReq accessmanagement.DeleteRestrictedSharingGroupRequest

	cmd.Use = "delete-restricted-sharing-group NAME"
	cmd.Short = `Remove a group from the restricted sharing list.`
	cmd.Long = `Remove a group from the restricted sharing list.

  Removes a group from the workspace's restricted list. Requires workspace
  admin.

  Arguments:
    NAME: The name of the restricted sharing group to delete. Format:
      restricted-sharing-groups/{restricted_sharing_group_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		deleteRestrictedSharingGroupReq.Name = &args[0]

		err = c.DeleteRestrictedSharingGroup(ctx, deleteRestrictedSharingGroupReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteRestrictedSharingGroupModularOverrides {
		fn(cmd, &deleteRestrictedSharingGroupReq)
	}

	return cmd
}

// start get-restricted-sharing-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRestrictedSharingGroupOverrides []func(
	*cobra.Command,
	*iam.GetRestrictedSharingGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getRestrictedSharingGroupModularOverrides []func(
	*cobra.Command,
	*accessmanagement.GetRestrictedSharingGroupRequest,
)

func newGetRestrictedSharingGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "assume-group", newGetRestrictedSharingGroupLegacy, newGetRestrictedSharingGroupModular)
}

func newGetRestrictedSharingGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getRestrictedSharingGroupReq iam.GetRestrictedSharingGroupRequest

	cmd.Use = "get-restricted-sharing-group NAME"
	cmd.Short = `Get a restricted sharing group.`
	cmd.Long = `Get a restricted sharing group.

  Gets a restricted sharing group in the workspace. Use it to check whether a
  group is on the workspace's restricted list. Requires workspace admin.

  Arguments:
    NAME: The name of the restricted sharing group to get. Format:
      restricted-sharing-groups/{restricted_sharing_group_id}`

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

		getRestrictedSharingGroupReq.Name = args[0]

		response, err := w.AssumeGroup.GetRestrictedSharingGroup(ctx, getRestrictedSharingGroupReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRestrictedSharingGroupOverrides {
		fn(cmd, &getRestrictedSharingGroupReq)
	}

	return cmd
}

func newGetRestrictedSharingGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getRestrictedSharingGroupReq accessmanagement.GetRestrictedSharingGroupRequest

	cmd.Use = "get-restricted-sharing-group NAME"
	cmd.Short = `Get a restricted sharing group.`
	cmd.Long = `Get a restricted sharing group.

  Gets a restricted sharing group in the workspace. Use it to check whether a
  group is on the workspace's restricted list. Requires workspace admin.

  Arguments:
    NAME: The name of the restricted sharing group to get. Format:
      restricted-sharing-groups/{restricted_sharing_group_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}
		getRestrictedSharingGroupReq.Name = &args[0]

		response, err := c.GetRestrictedSharingGroup(ctx, getRestrictedSharingGroupReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getRestrictedSharingGroupModularOverrides {
		fn(cmd, &getRestrictedSharingGroupReq)
	}

	return cmd
}

// start list-restricted-sharing-groups command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listRestrictedSharingGroupsOverrides []func(
	*cobra.Command,
	*iam.ListRestrictedSharingGroupsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listRestrictedSharingGroupsModularOverrides []func(
	*cobra.Command,
	*accessmanagement.ListRestrictedSharingGroupsRequest,
)

func newListRestrictedSharingGroups(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "assume-group", newListRestrictedSharingGroupsLegacy, newListRestrictedSharingGroupsModular)
}

func newListRestrictedSharingGroupsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listRestrictedSharingGroupsReq iam.ListRestrictedSharingGroupsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listRestrictedSharingGroupsLimit int

	cmd.Flags().IntVar(&listRestrictedSharingGroupsReq.PageSize, "page-size", listRestrictedSharingGroupsReq.PageSize, `The maximum number of groups to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listRestrictedSharingGroupsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listRestrictedSharingGroupsReq.PageToken, "page-token", listRestrictedSharingGroupsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-restricted-sharing-groups"
	cmd.Short = `List restricted sharing groups.`
	cmd.Long = `List restricted sharing groups.

  Lists the restricted sharing groups in the workspace. Requires workspace
  admin.`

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

		response := w.AssumeGroup.ListRestrictedSharingGroups(ctx, listRestrictedSharingGroupsReq)
		if listRestrictedSharingGroupsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listRestrictedSharingGroupsLimit)
		}
		if listRestrictedSharingGroupsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listRestrictedSharingGroupsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listRestrictedSharingGroupsOverrides {
		fn(cmd, &listRestrictedSharingGroupsReq)
	}

	return cmd
}

func newListRestrictedSharingGroupsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listRestrictedSharingGroupsReq accessmanagement.ListRestrictedSharingGroupsRequest
	var listRestrictedSharingGroupsLimit int
	flags.PtrVar(cmd.Flags(), &listRestrictedSharingGroupsReq.PageSize, "page-size", `The maximum number of groups to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listRestrictedSharingGroupsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listRestrictedSharingGroupsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-restricted-sharing-groups"
	cmd.Short = `List restricted sharing groups.`
	cmd.Long = `List restricted sharing groups.

  Lists the restricted sharing groups in the workspace. Requires workspace
  admin.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, accessmanagement.NewClient)
		if err != nil {
			return err
		}

		if listRestrictedSharingGroupsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listRestrictedSharingGroupsLimit)
		}
		if listRestrictedSharingGroupsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listRestrictedSharingGroupsLimit)
		}
		items := c.ListRestrictedSharingGroupsIter(sdkgo.WithPaginationUserAgent(ctx), listRestrictedSharingGroupsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listRestrictedSharingGroupsModularOverrides {
		fn(cmd, &listRestrictedSharingGroupsReq)
	}

	return cmd
}

// end service AssumeGroup

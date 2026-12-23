// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package disaster_recovery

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
	"github.com/databricks/databricks-sdk-go/service/disasterrecovery"
	disasterrecoveryv1 "github.com/databricks/sdk-go/disasterrecovery/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "disaster-recovery",
	Short:   `Manage disaster recovery configurations and execute failover operations.`,
	GroupID: "disasterrecovery",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Manage disaster recovery configurations and execute failover operations.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateFailoverGroup(ctx))
	cmd.AddCommand(newCreateStableUrl(ctx))
	cmd.AddCommand(newDeleteFailoverGroup(ctx))
	cmd.AddCommand(newDeleteStableUrl(ctx))
	cmd.AddCommand(newFailoverFailoverGroup(ctx))
	cmd.AddCommand(newGetFailoverGroup(ctx))
	cmd.AddCommand(newGetStableUrl(ctx))
	cmd.AddCommand(newListFailoverGroups(ctx))
	cmd.AddCommand(newListStableUrls(ctx))
	cmd.AddCommand(newRefreshAssetReplicationConfig(ctx))
	cmd.AddCommand(newUpdateFailoverGroup())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-failover-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createFailoverGroupOverrides []func(
	*cobra.Command,
	*disasterrecovery.CreateFailoverGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createFailoverGroupModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.CreateFailoverGroupRequest,
)

func newCreateFailoverGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newCreateFailoverGroupLegacy, newCreateFailoverGroupModular)
}

func newCreateFailoverGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createFailoverGroupReq disasterrecovery.CreateFailoverGroupRequest
	createFailoverGroupReq.FailoverGroup = disasterrecovery.FailoverGroup{}
	var createFailoverGroupJson flags.JsonFlag

	cmd.Flags().Var(&createFailoverGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createFailoverGroupReq.ValidateOnly, "validate-only", createFailoverGroupReq.ValidateOnly, `When true, validates the request without creating the failover group.`)
	// TODO: complex arg: initial_replication_progress
	cmd.Flags().StringVar(&createFailoverGroupReq.FailoverGroup.Name, "name", createFailoverGroupReq.FailoverGroup.Name, `Fully qualified resource name in the format accounts/{account_id}/failover-groups/{failover_group_id}.`)
	// TODO: complex arg: unity_catalog_assets

	cmd.Use = "create-failover-group PARENT FAILOVER_GROUP_ID REGIONS WORKSPACE_SETS INITIAL_PRIMARY_REGION"
	cmd.Short = `Create a Failover Group.`
	cmd.Long = `Create a Failover Group.

  Create a failover group. The group starts in the CREATING state and moves to
  INITIAL_REPLICATION while the first replication cycle copies all in-scope data
  to the secondary region; failover becomes available once the group is ACTIVE.
  Set validate_only to check the request without creating anything.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.
    FAILOVER_GROUP_ID: Client-provided identifier for the failover group. Used to construct the
      resource name as {parent}/failover-groups/{failover_group_id}.
    REGIONS: The two cloud regions that participate in this failover group, the primary
      and the secondary. Each workspace set contains one workspace in each
      region.
    WORKSPACE_SETS: Workspace sets, each containing workspaces that replicate to each other. A
      failover group currently supports exactly one workspace set.
    INITIAL_PRIMARY_REGION: Initial primary region. Used only in Create requests to set the starting
      primary region, and must be one of the regions in regions. Not returned
      in responses.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, FAILOVER_GROUP_ID as positional arguments. Provide 'regions', 'workspace_sets', 'initial_primary_region' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createFailoverGroupJson.Unmarshal(&createFailoverGroupReq.FailoverGroup)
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
		createFailoverGroupReq.Parent = args[0]
		createFailoverGroupReq.FailoverGroupId = args[1]
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createFailoverGroupReq.FailoverGroup.Regions)
			if err != nil {
				return fmt.Errorf("invalid REGIONS: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &createFailoverGroupReq.FailoverGroup.WorkspaceSets)
			if err != nil {
				return fmt.Errorf("invalid WORKSPACE_SETS: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			createFailoverGroupReq.FailoverGroup.InitialPrimaryRegion = args[4]
		}

		response, err := a.DisasterRecovery.CreateFailoverGroup(ctx, createFailoverGroupReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createFailoverGroupOverrides {
		fn(cmd, &createFailoverGroupReq)
	}

	return cmd
}

func newCreateFailoverGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createFailoverGroupReq disasterrecoveryv1.CreateFailoverGroupRequest
	createFailoverGroupReq.FailoverGroup = &disasterrecoveryv1.FailoverGroup{}
	var createFailoverGroupJson flags.JsonFlag

	cmd.Flags().Var(&createFailoverGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createFailoverGroupReq.ValidateOnly, "validate-only", `When true, validates the request without creating the failover group.`)
	flags.PtrVar(cmd.Flags(), &createFailoverGroupReq.FailoverGroup.Name, "name", `Fully qualified resource name in the format accounts/{account_id}/failover-groups/{failover_group_id}.`)

	cmd.Use = "create-failover-group PARENT FAILOVER_GROUP_ID REGIONS WORKSPACE_SETS INITIAL_PRIMARY_REGION"
	cmd.Short = `Create a Failover Group.`
	cmd.Long = `Create a Failover Group.

  Create a failover group. The group starts in the CREATING state and moves to
  INITIAL_REPLICATION while the first replication cycle copies all in-scope data
  to the secondary region; failover becomes available once the group is ACTIVE.
  Set validate_only to check the request without creating anything.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.
    FAILOVER_GROUP_ID: Client-provided identifier for the failover group. Used to construct the
      resource name as {parent}/failover-groups/{failover_group_id}.
    REGIONS: The two cloud regions that participate in this failover group, the primary
      and the secondary. Each workspace set contains one workspace in each
      region.
    WORKSPACE_SETS: Workspace sets, each containing workspaces that replicate to each other. A
      failover group currently supports exactly one workspace set.
    INITIAL_PRIMARY_REGION: Initial primary region. Used only in Create requests to set the starting
      primary region, and must be one of the regions in regions. Not returned
      in responses.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, FAILOVER_GROUP_ID as positional arguments. Provide 'regions', 'workspace_sets', 'initial_primary_region' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createFailoverGroupJson, createFailoverGroupReq.FailoverGroup, &climodMapping, "disasterrecovery/v1.FailoverGroup")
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
		createFailoverGroupReq.Parent = &args[0]
		createFailoverGroupReq.FailoverGroupId = &args[1]
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid REGIONS: %s", args[2])
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid WORKSPACE_SETS: %s", args[3])
		}
		if !cmd.Flags().Changed("json") {
			createFailoverGroupReq.FailoverGroup.InitialPrimaryRegion = &args[4]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createFailoverGroupReq.FailoverGroup.InitialPrimaryRegion == nil {
			createFailoverGroupReq.FailoverGroup.InitialPrimaryRegion = new(string)
		}

		response, err := c.CreateFailoverGroup(ctx, createFailoverGroupReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createFailoverGroupModularOverrides {
		fn(cmd, &createFailoverGroupReq)
	}

	return cmd
}

// start create-stable-url command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createStableUrlOverrides []func(
	*cobra.Command,
	*disasterrecovery.CreateStableUrlRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createStableUrlModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.CreateStableUrlRequest,
)

func newCreateStableUrl(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newCreateStableUrlLegacy, newCreateStableUrlModular)
}

func newCreateStableUrlLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createStableUrlReq disasterrecovery.CreateStableUrlRequest
	createStableUrlReq.StableUrl = disasterrecovery.StableUrl{}
	var createStableUrlJson flags.JsonFlag

	cmd.Flags().Var(&createStableUrlJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&createStableUrlReq.ValidateOnly, "validate-only", createStableUrlReq.ValidateOnly, `When true, validates the request without creating the stable URL.`)
	cmd.Flags().StringVar(&createStableUrlReq.StableUrl.Name, "name", createStableUrlReq.StableUrl.Name, `Fully qualified resource name.`)

	cmd.Use = "create-stable-url PARENT STABLE_URL_ID INITIAL_WORKSPACE_ID"
	cmd.Short = `Create a Stable URL.`
	cmd.Long = `Create a Stable URL.

  Create a new stable URL for a workspace. The form of url depends on whether
  the workspace uses front-end Private Link, and the request fails if the
  workspace does not use it and the account has no host configured for stable
  URLs. Attach the stable URL to a failover group through the group's
  stable_url_names so that it follows the group's primary workspace across
  failovers.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.
    STABLE_URL_ID: Client-provided identifier for the stable URL. Used to construct the
      resource name as {parent}/stable-urls/{stable_url_id}.
    INITIAL_WORKSPACE_ID: The workspace this stable URL is initially bound to. Used only in Create
      requests to associate the stable URL with a workspace. Not returned in
      responses.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, STABLE_URL_ID as positional arguments. Provide 'initial_workspace_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := createStableUrlJson.Unmarshal(&createStableUrlReq.StableUrl)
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
		createStableUrlReq.Parent = args[0]
		createStableUrlReq.StableUrlId = args[1]
		if !cmd.Flags().Changed("json") {
			createStableUrlReq.StableUrl.InitialWorkspaceId = args[2]
		}

		response, err := a.DisasterRecovery.CreateStableUrl(ctx, createStableUrlReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createStableUrlOverrides {
		fn(cmd, &createStableUrlReq)
	}

	return cmd
}

func newCreateStableUrlModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createStableUrlReq disasterrecoveryv1.CreateStableUrlRequest
	createStableUrlReq.StableUrl = &disasterrecoveryv1.StableUrl{}
	var createStableUrlJson flags.JsonFlag

	cmd.Flags().Var(&createStableUrlJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createStableUrlReq.ValidateOnly, "validate-only", `When true, validates the request without creating the stable URL.`)
	flags.PtrVar(cmd.Flags(), &createStableUrlReq.StableUrl.Name, "name", `Fully qualified resource name.`)

	cmd.Use = "create-stable-url PARENT STABLE_URL_ID INITIAL_WORKSPACE_ID"
	cmd.Short = `Create a Stable URL.`
	cmd.Long = `Create a Stable URL.

  Create a new stable URL for a workspace. The form of url depends on whether
  the workspace uses front-end Private Link, and the request fails if the
  workspace does not use it and the account has no host configured for stable
  URLs. Attach the stable URL to a failover group through the group's
  stable_url_names so that it follows the group's primary workspace across
  failovers.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.
    STABLE_URL_ID: Client-provided identifier for the stable URL. Used to construct the
      resource name as {parent}/stable-urls/{stable_url_id}.
    INITIAL_WORKSPACE_ID: The workspace this stable URL is initially bound to. Used only in Create
      requests to associate the stable URL with a workspace. Not returned in
      responses.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, STABLE_URL_ID as positional arguments. Provide 'initial_workspace_id' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createStableUrlJson, createStableUrlReq.StableUrl, &climodMapping, "disasterrecovery/v1.StableUrl")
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
		createStableUrlReq.Parent = &args[0]
		createStableUrlReq.StableUrlId = &args[1]
		if !cmd.Flags().Changed("json") {
			createStableUrlReq.StableUrl.InitialWorkspaceId = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createStableUrlReq.StableUrl.InitialWorkspaceId == nil {
			createStableUrlReq.StableUrl.InitialWorkspaceId = new(string)
		}

		response, err := c.CreateStableUrl(ctx, createStableUrlReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createStableUrlModularOverrides {
		fn(cmd, &createStableUrlReq)
	}

	return cmd
}

// start delete-failover-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteFailoverGroupOverrides []func(
	*cobra.Command,
	*disasterrecovery.DeleteFailoverGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteFailoverGroupModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.DeleteFailoverGroupRequest,
)

func newDeleteFailoverGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newDeleteFailoverGroupLegacy, newDeleteFailoverGroupModular)
}

func newDeleteFailoverGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteFailoverGroupReq disasterrecovery.DeleteFailoverGroupRequest

	cmd.Flags().StringVar(&deleteFailoverGroupReq.Etag, "etag", deleteFailoverGroupReq.Etag, `Opaque version string for optimistic locking.`)

	cmd.Use = "delete-failover-group NAME"
	cmd.Short = `Delete a Failover Group.`
	cmd.Long = `Delete a Failover Group.

  Delete a failover group. Deleting stops replication for the group; stable URLs
  linked to it are detached but not deleted.

  Arguments:
    NAME: The fully qualified resource name of the failover group to delete. Format:
      accounts/{account_id}/failover-groups/{failover_group_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		deleteFailoverGroupReq.Name = args[0]

		err = a.DisasterRecovery.DeleteFailoverGroup(ctx, deleteFailoverGroupReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteFailoverGroupOverrides {
		fn(cmd, &deleteFailoverGroupReq)
	}

	return cmd
}

func newDeleteFailoverGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteFailoverGroupReq disasterrecoveryv1.DeleteFailoverGroupRequest
	flags.PtrVar(cmd.Flags(), &deleteFailoverGroupReq.Etag, "etag", `Opaque version string for optimistic locking.`)

	cmd.Use = "delete-failover-group NAME"
	cmd.Short = `Delete a Failover Group.`
	cmd.Long = `Delete a Failover Group.

  Delete a failover group. Deleting stops replication for the group; stable URLs
  linked to it are detached but not deleted.

  Arguments:
    NAME: The fully qualified resource name of the failover group to delete. Format:
      accounts/{account_id}/failover-groups/{failover_group_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		deleteFailoverGroupReq.Name = &args[0]

		err = c.DeleteFailoverGroup(ctx, deleteFailoverGroupReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteFailoverGroupModularOverrides {
		fn(cmd, &deleteFailoverGroupReq)
	}

	return cmd
}

// start delete-stable-url command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteStableUrlOverrides []func(
	*cobra.Command,
	*disasterrecovery.DeleteStableUrlRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteStableUrlModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.DeleteStableUrlRequest,
)

func newDeleteStableUrl(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newDeleteStableUrlLegacy, newDeleteStableUrlModular)
}

func newDeleteStableUrlLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteStableUrlReq disasterrecovery.DeleteStableUrlRequest

	cmd.Use = "delete-stable-url NAME"
	cmd.Short = `Delete a Stable URL.`
	cmd.Long = `Delete a Stable URL.

  Delete a stable URL. A stable URL that is attached to a failover group cannot
  be deleted; detach it from the group or delete the group first.

  Arguments:
    NAME: The fully qualified resource name. Format:
      accounts/{account_id}/stable-urls/{stable_url_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		deleteStableUrlReq.Name = args[0]

		err = a.DisasterRecovery.DeleteStableUrl(ctx, deleteStableUrlReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteStableUrlOverrides {
		fn(cmd, &deleteStableUrlReq)
	}

	return cmd
}

func newDeleteStableUrlModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteStableUrlReq disasterrecoveryv1.DeleteStableUrlRequest

	cmd.Use = "delete-stable-url NAME"
	cmd.Short = `Delete a Stable URL.`
	cmd.Long = `Delete a Stable URL.

  Delete a stable URL. A stable URL that is attached to a failover group cannot
  be deleted; detach it from the group or delete the group first.

  Arguments:
    NAME: The fully qualified resource name. Format:
      accounts/{account_id}/stable-urls/{stable_url_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		deleteStableUrlReq.Name = &args[0]

		err = c.DeleteStableUrl(ctx, deleteStableUrlReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteStableUrlModularOverrides {
		fn(cmd, &deleteStableUrlReq)
	}

	return cmd
}

// start failover-failover-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var failoverFailoverGroupOverrides []func(
	*cobra.Command,
	*disasterrecovery.FailoverFailoverGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var failoverFailoverGroupModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.FailoverFailoverGroupRequest,
)

func newFailoverFailoverGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newFailoverFailoverGroupLegacy, newFailoverFailoverGroupModular)
}

func newFailoverFailoverGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var failoverFailoverGroupReq disasterrecovery.FailoverFailoverGroupRequest
	var failoverFailoverGroupJson flags.JsonFlag

	cmd.Flags().Var(&failoverFailoverGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&failoverFailoverGroupReq.Etag, "etag", failoverFailoverGroupReq.Etag, `Opaque version string for optimistic locking.`)

	cmd.Use = "failover-failover-group NAME TARGET_PRIMARY_REGION FAILOVER_TYPE"
	cmd.Short = `Failover a Failover Group to a new primary region.`
	cmd.Long = `Failover a Failover Group to a new primary region.

  Initiate a failover that makes target_primary_region the primary region.
  Stable URLs linked to the group are pointed at the new primary workspace,
  replication is reversed so that the former primary becomes the secondary, and
  the group moves through FAILING_OVER to INITIAL_REPLICATION until it has a
  replication point in the new direction. The group must be ACTIVE; repeating
  the request while it is FAILING_OVER is accepted. To fail back, repeat the
  request with the former primary region as the target once the group is ACTIVE
  again. In an unplanned failover, data written after the replication point can
  be lost.

  Arguments:
    NAME: The fully qualified resource name of the failover group to failover.
      Format: accounts/{account_id}/failover-groups/{failover_group_id}.
    TARGET_PRIMARY_REGION: The target primary region. Must be one of the participating regions and
      different from the current effective_primary_region. Serves as an
      idempotency check.
    FAILOVER_TYPE: The type of failover to perform. FORCED is the only supported type.
      Supported values: [FORCED]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'target_primary_region', 'failover_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := failoverFailoverGroupJson.Unmarshal(&failoverFailoverGroupReq)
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
		failoverFailoverGroupReq.Name = args[0]
		if !cmd.Flags().Changed("json") {
			failoverFailoverGroupReq.TargetPrimaryRegion = args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &failoverFailoverGroupReq.FailoverType)
			if err != nil {
				return fmt.Errorf("invalid FAILOVER_TYPE: %s", args[2])
			}

		}

		response, err := a.DisasterRecovery.FailoverFailoverGroup(ctx, failoverFailoverGroupReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range failoverFailoverGroupOverrides {
		fn(cmd, &failoverFailoverGroupReq)
	}

	return cmd
}

func newFailoverFailoverGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var failoverFailoverGroupReq disasterrecoveryv1.FailoverFailoverGroupRequest
	var failoverFailoverGroupJson flags.JsonFlag

	cmd.Flags().Var(&failoverFailoverGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &failoverFailoverGroupReq.Etag, "etag", `Opaque version string for optimistic locking.`)

	cmd.Use = "failover-failover-group NAME TARGET_PRIMARY_REGION FAILOVER_TYPE"
	cmd.Short = `Failover a Failover Group to a new primary region.`
	cmd.Long = `Failover a Failover Group to a new primary region.

  Initiate a failover that makes target_primary_region the primary region.
  Stable URLs linked to the group are pointed at the new primary workspace,
  replication is reversed so that the former primary becomes the secondary, and
  the group moves through FAILING_OVER to INITIAL_REPLICATION until it has a
  replication point in the new direction. The group must be ACTIVE; repeating
  the request while it is FAILING_OVER is accepted. To fail back, repeat the
  request with the former primary region as the target once the group is ACTIVE
  again. In an unplanned failover, data written after the replication point can
  be lost.

  Arguments:
    NAME: The fully qualified resource name of the failover group to failover.
      Format: accounts/{account_id}/failover-groups/{failover_group_id}.
    TARGET_PRIMARY_REGION: The target primary region. Must be one of the participating regions and
      different from the current effective_primary_region. Serves as an
      idempotency check.
    FAILOVER_TYPE: The type of failover to perform. FORCED is the only supported type.
      Supported values: [FORCED]`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME as positional arguments. Provide 'target_primary_region', 'failover_type' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(3)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&failoverFailoverGroupJson, &failoverFailoverGroupReq, &climodMapping, "disasterrecovery/v1.FailoverFailoverGroupRequest")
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
		failoverFailoverGroupReq.Name = &args[0]
		if !cmd.Flags().Changed("json") {
			failoverFailoverGroupReq.TargetPrimaryRegion = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &failoverFailoverGroupReq.FailoverType)
			if err != nil {
				return fmt.Errorf("invalid FAILOVER_TYPE: %s", args[2])
			}
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if failoverFailoverGroupReq.TargetPrimaryRegion == nil {
			failoverFailoverGroupReq.TargetPrimaryRegion = new(string)
		}

		response, err := c.FailoverFailoverGroup(ctx, failoverFailoverGroupReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range failoverFailoverGroupModularOverrides {
		fn(cmd, &failoverFailoverGroupReq)
	}

	return cmd
}

// start get-failover-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFailoverGroupOverrides []func(
	*cobra.Command,
	*disasterrecovery.GetFailoverGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getFailoverGroupModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.GetFailoverGroupRequest,
)

func newGetFailoverGroup(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newGetFailoverGroupLegacy, newGetFailoverGroupModular)
}

func newGetFailoverGroupLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getFailoverGroupReq disasterrecovery.GetFailoverGroupRequest

	cmd.Use = "get-failover-group NAME"
	cmd.Short = `Get a Failover Group.`
	cmd.Long = `Get a Failover Group.

  Get a failover group, including its current state and replication point.

  Arguments:
    NAME: The fully qualified resource name of the failover group. Format:
      accounts/{account_id}/failover-groups/{failover_group_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		getFailoverGroupReq.Name = args[0]

		response, err := a.DisasterRecovery.GetFailoverGroup(ctx, getFailoverGroupReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFailoverGroupOverrides {
		fn(cmd, &getFailoverGroupReq)
	}

	return cmd
}

func newGetFailoverGroupModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getFailoverGroupReq disasterrecoveryv1.GetFailoverGroupRequest

	cmd.Use = "get-failover-group NAME"
	cmd.Short = `Get a Failover Group.`
	cmd.Long = `Get a Failover Group.

  Get a failover group, including its current state and replication point.

  Arguments:
    NAME: The fully qualified resource name of the failover group. Format:
      accounts/{account_id}/failover-groups/{failover_group_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		getFailoverGroupReq.Name = &args[0]

		response, err := c.GetFailoverGroup(ctx, getFailoverGroupReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getFailoverGroupModularOverrides {
		fn(cmd, &getFailoverGroupReq)
	}

	return cmd
}

// start get-stable-url command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getStableUrlOverrides []func(
	*cobra.Command,
	*disasterrecovery.GetStableUrlRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getStableUrlModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.GetStableUrlRequest,
)

func newGetStableUrl(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newGetStableUrlLegacy, newGetStableUrlModular)
}

func newGetStableUrlLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getStableUrlReq disasterrecovery.GetStableUrlRequest

	cmd.Use = "get-stable-url NAME"
	cmd.Short = `Get a Stable URL.`
	cmd.Long = `Get a Stable URL.

  Get a stable URL.

  Arguments:
    NAME: The fully qualified resource name. Format:
      accounts/{account_id}/stable-urls/{stable_url_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		getStableUrlReq.Name = args[0]

		response, err := a.DisasterRecovery.GetStableUrl(ctx, getStableUrlReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getStableUrlOverrides {
		fn(cmd, &getStableUrlReq)
	}

	return cmd
}

func newGetStableUrlModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getStableUrlReq disasterrecoveryv1.GetStableUrlRequest

	cmd.Use = "get-stable-url NAME"
	cmd.Short = `Get a Stable URL.`
	cmd.Long = `Get a Stable URL.

  Get a stable URL.

  Arguments:
    NAME: The fully qualified resource name. Format:
      accounts/{account_id}/stable-urls/{stable_url_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		getStableUrlReq.Name = &args[0]

		response, err := c.GetStableUrl(ctx, getStableUrlReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getStableUrlModularOverrides {
		fn(cmd, &getStableUrlReq)
	}

	return cmd
}

// start list-failover-groups command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listFailoverGroupsOverrides []func(
	*cobra.Command,
	*disasterrecovery.ListFailoverGroupsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listFailoverGroupsModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.ListFailoverGroupsRequest,
)

func newListFailoverGroups(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newListFailoverGroupsLegacy, newListFailoverGroupsModular)
}

func newListFailoverGroupsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listFailoverGroupsReq disasterrecovery.ListFailoverGroupsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listFailoverGroupsLimit int

	cmd.Flags().IntVar(&listFailoverGroupsReq.PageSize, "page-size", listFailoverGroupsReq.PageSize, `Maximum number of failover groups to return per page: - when set to a value greater than 0, the page length is the minimum of this value and a server configured value; - when set to 0 or unset, the page length is set to a server configured value (recommended); - when set to a value less than 0, an invalid parameter error is returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listFailoverGroupsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listFailoverGroupsReq.PageToken, "page-token", listFailoverGroupsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-failover-groups PARENT"
	cmd.Short = `List Failover Groups.`
	cmd.Long = `List Failover Groups.

  List the failover groups in an account.

  List entries are abbreviated: state, replication_point and
  unity_catalog_assets.location_mappings are not populated. Call
  GetFailoverGroup to retrieve the full resource.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		listFailoverGroupsReq.Parent = args[0]

		response := a.DisasterRecovery.ListFailoverGroups(ctx, listFailoverGroupsReq)
		if listFailoverGroupsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listFailoverGroupsLimit)
		}
		if listFailoverGroupsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listFailoverGroupsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listFailoverGroupsOverrides {
		fn(cmd, &listFailoverGroupsReq)
	}

	return cmd
}

func newListFailoverGroupsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listFailoverGroupsReq disasterrecoveryv1.ListFailoverGroupsRequest
	var listFailoverGroupsLimit int
	flags.PtrVar(cmd.Flags(), &listFailoverGroupsReq.PageSize, "page-size", `Maximum number of failover groups to return per page: - when set to a value greater than 0, the page length is the minimum of this value and a server configured value; - when set to 0 or unset, the page length is set to a server configured value (recommended); - when set to a value less than 0, an invalid parameter error is returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listFailoverGroupsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listFailoverGroupsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-failover-groups PARENT"
	cmd.Short = `List Failover Groups.`
	cmd.Long = `List Failover Groups.

  List the failover groups in an account.

  List entries are abbreviated: state, replication_point and
  unity_catalog_assets.location_mappings are not populated. Call
  GetFailoverGroup to retrieve the full resource.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		listFailoverGroupsReq.Parent = &args[0]

		if listFailoverGroupsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listFailoverGroupsLimit)
		}
		if listFailoverGroupsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listFailoverGroupsLimit)
		}
		items := c.ListFailoverGroupsIter(sdkgo.WithPaginationUserAgent(ctx), listFailoverGroupsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listFailoverGroupsModularOverrides {
		fn(cmd, &listFailoverGroupsReq)
	}

	return cmd
}

// start list-stable-urls command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listStableUrlsOverrides []func(
	*cobra.Command,
	*disasterrecovery.ListStableUrlsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listStableUrlsModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.ListStableUrlsRequest,
)

func newListStableUrls(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newListStableUrlsLegacy, newListStableUrlsModular)
}

func newListStableUrlsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listStableUrlsReq disasterrecovery.ListStableUrlsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listStableUrlsLimit int

	cmd.Flags().IntVar(&listStableUrlsReq.PageSize, "page-size", listStableUrlsReq.PageSize, `Maximum number of stable URLs to return per page: - when set to a value greater than 0, the page length is the minimum of this value and a server configured value; - when set to 0 or unset, the page length is set to a server configured value (recommended); - when set to a value less than 0, an invalid parameter error is returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listStableUrlsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listStableUrlsReq.PageToken, "page-token", listStableUrlsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-stable-urls PARENT"
	cmd.Short = `List Stable URLs.`
	cmd.Long = `List Stable URLs.

  List stable URLs for an account.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		listStableUrlsReq.Parent = args[0]

		response := a.DisasterRecovery.ListStableUrls(ctx, listStableUrlsReq)
		if listStableUrlsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listStableUrlsLimit)
		}
		if listStableUrlsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listStableUrlsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listStableUrlsOverrides {
		fn(cmd, &listStableUrlsReq)
	}

	return cmd
}

func newListStableUrlsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listStableUrlsReq disasterrecoveryv1.ListStableUrlsRequest
	var listStableUrlsLimit int
	flags.PtrVar(cmd.Flags(), &listStableUrlsReq.PageSize, "page-size", `Maximum number of stable URLs to return per page: - when set to a value greater than 0, the page length is the minimum of this value and a server configured value; - when set to 0 or unset, the page length is set to a server configured value (recommended); - when set to a value less than 0, an invalid parameter error is returned.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listStableUrlsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listStableUrlsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-stable-urls PARENT"
	cmd.Short = `List Stable URLs.`
	cmd.Long = `List Stable URLs.

  List stable URLs for an account.

  Arguments:
    PARENT: The parent resource. Format: accounts/{account_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		listStableUrlsReq.Parent = &args[0]

		if listStableUrlsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listStableUrlsLimit)
		}
		if listStableUrlsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listStableUrlsLimit)
		}
		items := c.ListStableUrlsIter(sdkgo.WithPaginationUserAgent(ctx), listStableUrlsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listStableUrlsModularOverrides {
		fn(cmd, &listStableUrlsReq)
	}

	return cmd
}

// start refresh-asset-replication-config command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var refreshAssetReplicationConfigOverrides []func(
	*cobra.Command,
	*disasterrecovery.RefreshAssetReplicationConfigRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var refreshAssetReplicationConfigModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.RefreshAssetReplicationConfigRequest,
)

func newRefreshAssetReplicationConfig(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account disaster-recovery", newRefreshAssetReplicationConfigLegacy, newRefreshAssetReplicationConfigModular)
}

func newRefreshAssetReplicationConfigLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var refreshAssetReplicationConfigReq disasterrecovery.RefreshAssetReplicationConfigRequest
	var refreshAssetReplicationConfigJson flags.JsonFlag

	cmd.Flags().Var(&refreshAssetReplicationConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().BoolVar(&refreshAssetReplicationConfigReq.ValidateOnly, "validate-only", refreshAssetReplicationConfigReq.ValidateOnly, `When true, checks the request without applying the change.`)

	cmd.Use = "refresh-asset-replication-config NAME"
	cmd.Short = `Add newly supported asset types to a Failover Group.`
	cmd.Long = `Add newly supported asset types to a Failover Group.

  Adds the asset types that new failover groups get by default and this one
  doesn't have yet. Types it already has are kept, and opt-in types such as
  pipelines are not added. New types are copied to the secondary before the
  group can fail over again. The group must be ACTIVE.

  Arguments:
    NAME: The fully qualified resource name of the failover group to refresh.
      Format: accounts/{account_id}/failover-groups/{failover_group_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := refreshAssetReplicationConfigJson.Unmarshal(&refreshAssetReplicationConfigReq)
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
		refreshAssetReplicationConfigReq.Name = args[0]

		response, err := a.DisasterRecovery.RefreshAssetReplicationConfig(ctx, refreshAssetReplicationConfigReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range refreshAssetReplicationConfigOverrides {
		fn(cmd, &refreshAssetReplicationConfigReq)
	}

	return cmd
}

func newRefreshAssetReplicationConfigModular() *cobra.Command {
	cmd := &cobra.Command{}

	var refreshAssetReplicationConfigReq disasterrecoveryv1.RefreshAssetReplicationConfigRequest
	var refreshAssetReplicationConfigJson flags.JsonFlag

	cmd.Flags().Var(&refreshAssetReplicationConfigJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &refreshAssetReplicationConfigReq.ValidateOnly, "validate-only", `When true, checks the request without applying the change.`)

	cmd.Use = "refresh-asset-replication-config NAME"
	cmd.Short = `Add newly supported asset types to a Failover Group.`
	cmd.Long = `Add newly supported asset types to a Failover Group.

  Adds the asset types that new failover groups get by default and this one
  doesn't have yet. Types it already has are kept, and opt-in types such as
  pipelines are not added. New types are copied to the secondary before the
  group can fail over again. The group must be ACTIVE.

  Arguments:
    NAME: The fully qualified resource name of the failover group to refresh.
      Format: accounts/{account_id}/failover-groups/{failover_group_id}.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)
		c, err := sdkgo.NewClient(ctx, a.Config, disasterrecoveryv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&refreshAssetReplicationConfigJson, &refreshAssetReplicationConfigReq, &climodMapping, "disasterrecovery/v1.RefreshAssetReplicationConfigRequest")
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
		refreshAssetReplicationConfigReq.Name = &args[0]

		response, err := c.RefreshAssetReplicationConfig(ctx, refreshAssetReplicationConfigReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range refreshAssetReplicationConfigModularOverrides {
		fn(cmd, &refreshAssetReplicationConfigReq)
	}

	return cmd
}

// start update-failover-group command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateFailoverGroupOverrides []func(
	*cobra.Command,
	*disasterrecovery.UpdateFailoverGroupRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateFailoverGroupModularOverrides []func(
	*cobra.Command,
	*disasterrecoveryv1.UpdateFailoverGroupRequest,
)

func newUpdateFailoverGroup() *cobra.Command {
	cmd := &cobra.Command{}

	var updateFailoverGroupReq disasterrecovery.UpdateFailoverGroupRequest
	updateFailoverGroupReq.FailoverGroup = disasterrecovery.FailoverGroup{}
	var updateFailoverGroupJson flags.JsonFlag

	cmd.Flags().Var(&updateFailoverGroupJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateFailoverGroupReq.Etag, "etag", updateFailoverGroupReq.Etag, `Optional opaque version string for optimistic locking, obtained from a prior read of the failover group.`)
	// TODO: complex arg: initial_replication_progress
	cmd.Flags().StringVar(&updateFailoverGroupReq.FailoverGroup.Name, "name", updateFailoverGroupReq.FailoverGroup.Name, `Fully qualified resource name in the format accounts/{account_id}/failover-groups/{failover_group_id}.`)
	// TODO: complex arg: unity_catalog_assets

	cmd.Use = "update-failover-group NAME UPDATE_MASK REGIONS WORKSPACE_SETS INITIAL_PRIMARY_REGION"
	cmd.Short = `Update a Failover Group.`
	cmd.Long = `Update a Failover Group.

  Update a failover group. Only the fields named in update_mask change. You can
  turn workspace asset replication on or off, attach or detach a stable URL, and
  change the Unity Catalog catalogs and location mappings; the regions, the
  workspace set name and the workspace IDs cannot be changed. Updates are
  rejected while a create, failover or delete is in progress, and after a create
  or delete has failed.

  Arguments:
    NAME: Fully qualified resource name in the format
      accounts/{account_id}/failover-groups/{failover_group_id}.
    UPDATE_MASK: Comma-separated list of the fields to update. The supported paths are
      workspace_sets, unity_catalog_assets, unity_catalog_assets.catalogs
      and unity_catalog_assets.location_mappings; any other path is rejected.
    REGIONS: The two cloud regions that participate in this failover group, the primary
      and the secondary. Each workspace set contains one workspace in each
      region.
    WORKSPACE_SETS: Workspace sets, each containing workspaces that replicate to each other. A
      failover group currently supports exactly one workspace set.
    INITIAL_PRIMARY_REGION: Initial primary region. Used only in Create requests to set the starting
      primary region, and must be one of the regions in regions. Not returned
      in responses.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'regions', 'workspace_sets', 'initial_primary_region' in your JSON input")
			}
			return nil
		}
		check := root.ExactArgs(5)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustAccountClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		a := cmdctx.AccountClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateFailoverGroupJson.Unmarshal(&updateFailoverGroupReq.FailoverGroup)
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
		updateFailoverGroupReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateFailoverGroupReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &updateFailoverGroupReq.FailoverGroup.Regions)
			if err != nil {
				return fmt.Errorf("invalid REGIONS: %s", args[2])
			}

		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateFailoverGroupReq.FailoverGroup.WorkspaceSets)
			if err != nil {
				return fmt.Errorf("invalid WORKSPACE_SETS: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			updateFailoverGroupReq.FailoverGroup.InitialPrimaryRegion = args[4]
		}

		response, err := a.DisasterRecovery.UpdateFailoverGroup(ctx, updateFailoverGroupReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateFailoverGroupOverrides {
		fn(cmd, &updateFailoverGroupReq)
	}

	return cmd
}

// end service DisasterRecovery

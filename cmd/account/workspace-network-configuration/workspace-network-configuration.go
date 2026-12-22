// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package workspace_network_configuration

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/settings"
	networking "github.com/databricks/sdk-go/networking/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "workspace-network-configuration",
	Short:   `These APIs allow configuration of network settings for Databricks workspaces by selecting which network policy to associate with the workspace.`,
	GroupID: "settings",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `These APIs allow configuration of network settings for Databricks workspaces
  by selecting which network policy to associate with the workspace. Each
  workspace is always associated with exactly one network policy that controls
  which network destinations can be accessed from the Databricks environment. By
  default, workspaces are associated with the 'default-policy' network policy.
  You cannot create or delete a workspace's network option, only update it to
  associate the workspace with a different policy`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newGetWorkspaceNetworkOptionRpc(ctx))
	updateWorkspaceNetworkOptionRpcCmd := newUpdateWorkspaceNetworkOptionRpc(ctx)
	root.RegisterGenerateSkeleton[settings.WorkspaceNetworkOption](updateWorkspaceNetworkOptionRpcCmd)
	cmd.AddCommand(updateWorkspaceNetworkOptionRpcCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get-workspace-network-option-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getWorkspaceNetworkOptionRpcOverrides []func(
	*cobra.Command,
	*settings.GetWorkspaceNetworkOptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getWorkspaceNetworkOptionRpcModularOverrides []func(
	*cobra.Command,
	*networking.GetWorkspaceNetworkOptionRequest,
)

func newGetWorkspaceNetworkOptionRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account workspace-network-configuration", newGetWorkspaceNetworkOptionRpcLegacy, newGetWorkspaceNetworkOptionRpcModular)
}

func newGetWorkspaceNetworkOptionRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getWorkspaceNetworkOptionRpcReq settings.GetWorkspaceNetworkOptionRequest

	cmd.Use = "get-workspace-network-option-rpc WORKSPACE_ID"
	cmd.Short = `Get workspace network option.`
	cmd.Long = `Get workspace network option.

  Gets the network option for a workspace. Every workspace has exactly one
  network policy binding, with 'default-policy' used if no explicit assignment
  exists.

  Arguments:
    WORKSPACE_ID: The workspace ID.`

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

		_, err = fmt.Sscan(args[0], &getWorkspaceNetworkOptionRpcReq.WorkspaceId)
		if err != nil {
			return fmt.Errorf("invalid WORKSPACE_ID: %s", args[0])
		}

		response, err := a.WorkspaceNetworkConfiguration.GetWorkspaceNetworkOptionRpc(ctx, getWorkspaceNetworkOptionRpcReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getWorkspaceNetworkOptionRpcOverrides {
		fn(cmd, &getWorkspaceNetworkOptionRpcReq)
	}

	return cmd
}

func newGetWorkspaceNetworkOptionRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getWorkspaceNetworkOptionRpcReq networking.GetWorkspaceNetworkOptionRequest

	cmd.Use = "get-workspace-network-option-rpc WORKSPACE_ID"
	cmd.Short = `Get workspace network option.`
	cmd.Long = `Get workspace network option.

  Gets the network option for a workspace. Every workspace has exactly one
  network policy binding, with 'default-policy' used if no explicit assignment
  exists.

  Arguments:
    WORKSPACE_ID: The workspace ID.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}
		var workspaceIdArg int64
		_, err = fmt.Sscan(args[0], &workspaceIdArg)
		if err != nil {
			return fmt.Errorf("invalid WORKSPACE_ID: %s", args[0])
		}
		getWorkspaceNetworkOptionRpcReq.WorkspaceId = &workspaceIdArg

		response, err := c.GetWorkspaceNetworkOptionRpc(ctx, getWorkspaceNetworkOptionRpcReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getWorkspaceNetworkOptionRpcModularOverrides {
		fn(cmd, &getWorkspaceNetworkOptionRpcReq)
	}

	return cmd
}

// start update-workspace-network-option-rpc command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateWorkspaceNetworkOptionRpcOverrides []func(
	*cobra.Command,
	*settings.UpdateWorkspaceNetworkOptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateWorkspaceNetworkOptionRpcModularOverrides []func(
	*cobra.Command,
	*networking.UpdateWorkspaceNetworkOptionRequest,
)

func newUpdateWorkspaceNetworkOptionRpc(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "account workspace-network-configuration", newUpdateWorkspaceNetworkOptionRpcLegacy, newUpdateWorkspaceNetworkOptionRpcModular)
}

func newUpdateWorkspaceNetworkOptionRpcLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateWorkspaceNetworkOptionRpcReq settings.UpdateWorkspaceNetworkOptionRequest
	updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption = settings.WorkspaceNetworkOption{}
	var updateWorkspaceNetworkOptionRpcJson flags.JsonFlag

	cmd.Flags().Var(&updateWorkspaceNetworkOptionRpcJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption.NetworkPolicyId, "network-policy-id", updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption.NetworkPolicyId, `The network policy ID to apply to the workspace.`)
	cmd.Flags().Int64Var(&updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption.WorkspaceId, "workspace-id", updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption.WorkspaceId, `The workspace ID.`)

	cmd.Use = "update-workspace-network-option-rpc WORKSPACE_ID"
	cmd.Short = `Update workspace network option.`
	cmd.Long = `Update workspace network option.

  Updates the network option for a workspace. This operation associates the
  workspace with the specified network policy. To revert to the default policy,
  specify 'default-policy' as the network_policy_id.

  Arguments:
    WORKSPACE_ID: The workspace ID.`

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
			diags := updateWorkspaceNetworkOptionRpcJson.Unmarshal(&updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption)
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
		_, err = fmt.Sscan(args[0], &updateWorkspaceNetworkOptionRpcReq.WorkspaceId)
		if err != nil {
			return fmt.Errorf("invalid WORKSPACE_ID: %s", args[0])
		}

		response, err := a.WorkspaceNetworkConfiguration.UpdateWorkspaceNetworkOptionRpc(ctx, updateWorkspaceNetworkOptionRpcReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateWorkspaceNetworkOptionRpcOverrides {
		fn(cmd, &updateWorkspaceNetworkOptionRpcReq)
	}

	return cmd
}

func newUpdateWorkspaceNetworkOptionRpcModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateWorkspaceNetworkOptionRpcReq networking.UpdateWorkspaceNetworkOptionRequest
	updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption = &networking.WorkspaceNetworkOption{}
	var updateWorkspaceNetworkOptionRpcJson flags.JsonFlag

	cmd.Flags().Var(&updateWorkspaceNetworkOptionRpcJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption.NetworkPolicyId, "network-policy-id", `The network policy ID to apply to the workspace.`)
	flags.PtrVar(cmd.Flags(), &updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption.WorkspaceId, "workspace-id", `The workspace ID.`)

	cmd.Use = "update-workspace-network-option-rpc WORKSPACE_ID"
	cmd.Short = `Update workspace network option.`
	cmd.Long = `Update workspace network option.

  Updates the network option for a workspace. This operation associates the
  workspace with the specified network policy. To revert to the default policy,
  specify 'default-policy' as the network_policy_id.

  Arguments:
    WORKSPACE_ID: The workspace ID.`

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
		c, err := sdkgo.NewClient(ctx, a.Config, networking.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateWorkspaceNetworkOptionRpcJson, updateWorkspaceNetworkOptionRpcReq.WorkspaceNetworkOption, &climodMapping, "networking/v1.WorkspaceNetworkOption")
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
		var workspaceIdArg int64
		_, err = fmt.Sscan(args[0], &workspaceIdArg)
		if err != nil {
			return fmt.Errorf("invalid WORKSPACE_ID: %s", args[0])
		}
		updateWorkspaceNetworkOptionRpcReq.WorkspaceId = &workspaceIdArg

		response, err := c.UpdateWorkspaceNetworkOptionRpc(ctx, updateWorkspaceNetworkOptionRpcReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateWorkspaceNetworkOptionRpcModularOverrides {
		fn(cmd, &updateWorkspaceNetworkOptionRpcReq)
	}

	return cmd
}

// end service WorkspaceNetworkConfiguration

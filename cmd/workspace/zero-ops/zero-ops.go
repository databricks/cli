// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package zero_ops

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
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	zeroopsv1 "github.com/databricks/sdk-go/zeroops/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "zero-ops",
	Short:   `*Beta* Manage Genie ZeroOps Agents.`,
	GroupID: "dashboards",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Manage Genie ZeroOps Agents. ZeroOps Agents run in the background to discover
  issues, investigate root causes, and propose fixes to keep data and AI assets
  healthy.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newCreateZeroOpsAgent(ctx))
	cmd.AddCommand(newDeleteZeroOpsAgent(ctx))
	cmd.AddCommand(newGetPermissionLevels())
	cmd.AddCommand(newGetPermissions())
	cmd.AddCommand(newGetZeroOpsAgent(ctx))
	cmd.AddCommand(newGetZeroOpsAgentNotificationSubscription(ctx))
	cmd.AddCommand(newListZeroOpsAgents(ctx))
	cmd.AddCommand(newSetPermissions())
	cmd.AddCommand(newUpdatePermissions())
	cmd.AddCommand(newUpdateZeroOpsAgent())
	cmd.AddCommand(newUpdateZeroOpsAgentNotificationSubscription())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-zero-ops-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createZeroOpsAgentOverrides []func(
	*cobra.Command,
	*zeroops.CreateZeroOpsAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createZeroOpsAgentModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.CreateZeroOpsAgentRequest,
)

func newCreateZeroOpsAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "zero-ops", newCreateZeroOpsAgentLegacy, newCreateZeroOpsAgentModular)
}

func newCreateZeroOpsAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createZeroOpsAgentReq zeroops.CreateZeroOpsAgentRequest
	createZeroOpsAgentReq.ZeroOpsAgent = zeroops.ZeroOpsAgent{}
	var createZeroOpsAgentJson flags.JsonFlag

	cmd.Flags().Var(&createZeroOpsAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createZeroOpsAgentReq.ZeroOpsAgentId, "zero-ops-agent-id", createZeroOpsAgentReq.ZeroOpsAgentId, `Optional client-chosen ID: 1-63 lowercase ASCII letters, digits, or hyphens; for example, daily-monitor produces agents/daily-monitor.`)
	// TODO: complex arg: automatic_maintenance
	cmd.Flags().StringVar(&createZeroOpsAgentReq.ZeroOpsAgent.CustomInstructionsPath, "custom-instructions-path", createZeroOpsAgentReq.ZeroOpsAgent.CustomInstructionsPath, `Path to a workspace file containing custom instructions for the agent.`)
	cmd.Flags().StringVar(&createZeroOpsAgentReq.ZeroOpsAgent.Description, "description", createZeroOpsAgentReq.ZeroOpsAgent.Description, `User-provided description of the agent, at most 1,024 Unicode characters.`)
	cmd.Flags().StringVar(&createZeroOpsAgentReq.ZeroOpsAgent.Name, "name", createZeroOpsAgentReq.ZeroOpsAgent.Name, `The agent's immutable resource name, in the format agents/{zero_ops_agent_id}.`)
	cmd.Flags().Var(&createZeroOpsAgentReq.ZeroOpsAgent.PauseStatus, "pause-status", `Controls whether the agent investigates new issues. Supported values: [PAUSED, UNPAUSED]`)
	// TODO: complex arg: run_as
	// TODO: complex arg: scope

	cmd.Use = "create-zero-ops-agent DISPLAY_NAME"
	cmd.Short = `*Beta* Create a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a ZeroOps Agent.

  Creates a ZeroOps Agent with the specified monitoring configuration. The
  creator receives the CAN_MANAGE permission. New agents have no notifications
  configured.

  To make creation idempotent, specify zero_ops_agent_id and reuse it on
  retries. If an agent with that ID already exists, the request fails and leaves
  the agent unchanged. If you omit the ID, a retry can create another agent.

  The agent must run as the caller or as a service principal on which the caller
  has the CAN_USE permission.

  Arguments:
    DISPLAY_NAME: User-provided display name for the agent, between 1 and 63 Unicode
      characters. Must not be blank. Does not need to be unique. May be unset on
      existing agents.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name' in your JSON input")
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
			diags := createZeroOpsAgentJson.Unmarshal(&createZeroOpsAgentReq.ZeroOpsAgent)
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
			createZeroOpsAgentReq.ZeroOpsAgent.DisplayName = args[0]
		}

		response, err := w.ZeroOps.CreateZeroOpsAgent(ctx, createZeroOpsAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createZeroOpsAgentOverrides {
		fn(cmd, &createZeroOpsAgentReq)
	}

	return cmd
}

func newCreateZeroOpsAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createZeroOpsAgentReq zeroopsv1.CreateZeroOpsAgentRequest
	createZeroOpsAgentReq.ZeroOpsAgent = &zeroopsv1.ZeroOpsAgent{}
	var createZeroOpsAgentJson flags.JsonFlag

	cmd.Flags().Var(&createZeroOpsAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createZeroOpsAgentReq.ZeroOpsAgentId, "zero-ops-agent-id", `Optional client-chosen ID: 1-63 lowercase ASCII letters, digits, or hyphens; for example, daily-monitor produces agents/daily-monitor.`)
	flags.PtrVar(cmd.Flags(), &createZeroOpsAgentReq.ZeroOpsAgent.CustomInstructionsPath, "custom-instructions-path", `Path to a workspace file containing custom instructions for the agent.`)
	flags.PtrVar(cmd.Flags(), &createZeroOpsAgentReq.ZeroOpsAgent.Description, "description", `User-provided description of the agent, at most 1,024 Unicode characters.`)
	flags.PtrVar(cmd.Flags(), &createZeroOpsAgentReq.ZeroOpsAgent.Name, "name", `The agent's immutable resource name, in the format agents/{zero_ops_agent_id}.`)
	flags.EnumVar(cmd.Flags(), &createZeroOpsAgentReq.ZeroOpsAgent.PauseStatus, "pause-status", "ZeroOpsAgentPauseStatus", `Controls whether the agent investigates new issues. Supported values: [PAUSED, UNPAUSED]`, "PAUSED", "UNPAUSED")

	cmd.Use = "create-zero-ops-agent DISPLAY_NAME"
	cmd.Short = `*Beta* Create a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a ZeroOps Agent.

  Creates a ZeroOps Agent with the specified monitoring configuration. The
  creator receives the CAN_MANAGE permission. New agents have no notifications
  configured.

  To make creation idempotent, specify zero_ops_agent_id and reuse it on
  retries. If an agent with that ID already exists, the request fails and leaves
  the agent unchanged. If you omit the ID, a retry can create another agent.

  The agent must run as the caller or as a service principal on which the caller
  has the CAN_USE permission.

  Arguments:
    DISPLAY_NAME: User-provided display name for the agent, between 1 and 63 Unicode
      characters. Must not be blank. Does not need to be unique. May be unset on
      existing agents.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, zeroopsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createZeroOpsAgentJson, createZeroOpsAgentReq.ZeroOpsAgent, &climodMapping, "zeroops/v1.ZeroOpsAgent")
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
			createZeroOpsAgentReq.ZeroOpsAgent.DisplayName = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createZeroOpsAgentReq.ZeroOpsAgent.DisplayName == nil {
			createZeroOpsAgentReq.ZeroOpsAgent.DisplayName = new(string)
		}

		response, err := c.CreateZeroOpsAgent(ctx, createZeroOpsAgentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createZeroOpsAgentModularOverrides {
		fn(cmd, &createZeroOpsAgentReq)
	}

	return cmd
}

// start delete-zero-ops-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteZeroOpsAgentOverrides []func(
	*cobra.Command,
	*zeroops.DeleteZeroOpsAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteZeroOpsAgentModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.DeleteZeroOpsAgentRequest,
)

func newDeleteZeroOpsAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "zero-ops", newDeleteZeroOpsAgentLegacy, newDeleteZeroOpsAgentModular)
}

func newDeleteZeroOpsAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteZeroOpsAgentReq zeroops.DeleteZeroOpsAgentRequest

	cmd.Use = "delete-zero-ops-agent NAME"
	cmd.Short = `*Beta* Delete a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a ZeroOps Agent.

  Removes a ZeroOps Agent. Its insights will no longer be available. Monitored
  assets are unaffected.

  The caller must have the CAN_MANAGE permission on the agent to call this
  API.

  Arguments:
    NAME: The agent to remove, identified by its resource name:
      agents/{zero_ops_agent_id}.`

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

		deleteZeroOpsAgentReq.Name = args[0]

		err = w.ZeroOps.DeleteZeroOpsAgent(ctx, deleteZeroOpsAgentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteZeroOpsAgentOverrides {
		fn(cmd, &deleteZeroOpsAgentReq)
	}

	return cmd
}

func newDeleteZeroOpsAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteZeroOpsAgentReq zeroopsv1.DeleteZeroOpsAgentRequest

	cmd.Use = "delete-zero-ops-agent NAME"
	cmd.Short = `*Beta* Delete a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a ZeroOps Agent.

  Removes a ZeroOps Agent. Its insights will no longer be available. Monitored
  assets are unaffected.

  The caller must have the CAN_MANAGE permission on the agent to call this
  API.

  Arguments:
    NAME: The agent to remove, identified by its resource name:
      agents/{zero_ops_agent_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, zeroopsv1.NewClient)
		if err != nil {
			return err
		}
		deleteZeroOpsAgentReq.Name = &args[0]

		err = c.DeleteZeroOpsAgent(ctx, deleteZeroOpsAgentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteZeroOpsAgentModularOverrides {
		fn(cmd, &deleteZeroOpsAgentReq)
	}

	return cmd
}

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*zeroops.GetZeroOpsAgentPermissionLevelsRequest,
)

func newGetPermissionLevels() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq zeroops.GetZeroOpsAgentPermissionLevelsRequest

	cmd.Use = "get-permission-levels AGENT_ID"
	cmd.Short = `*Beta* Get ZeroOps agent permission levels.`
	cmd.Long = `This command is in Beta and may change without notice.

Get ZeroOps agent permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    AGENT_ID: The ZeroOps agent for which to get or manage permissions.`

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

		getPermissionLevelsReq.AgentId = args[0]

		response, err := w.ZeroOps.GetPermissionLevels(ctx, getPermissionLevelsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionLevelsOverrides {
		fn(cmd, &getPermissionLevelsReq)
	}

	return cmd
}

// start get-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionsOverrides []func(
	*cobra.Command,
	*zeroops.GetZeroOpsAgentPermissionsRequest,
)

func newGetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq zeroops.GetZeroOpsAgentPermissionsRequest

	cmd.Use = "get-permissions AGENT_ID"
	cmd.Short = `*Beta* Get ZeroOps agent permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Get ZeroOps agent permissions.

  Gets the permissions of a ZeroOps agent. ZeroOps agents can inherit
  permissions from their root object.

  Arguments:
    AGENT_ID: The ZeroOps agent for which to get or manage permissions.`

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

		getPermissionsReq.AgentId = args[0]

		response, err := w.ZeroOps.GetPermissions(ctx, getPermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getPermissionsOverrides {
		fn(cmd, &getPermissionsReq)
	}

	return cmd
}

// start get-zero-ops-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getZeroOpsAgentOverrides []func(
	*cobra.Command,
	*zeroops.GetZeroOpsAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getZeroOpsAgentModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.GetZeroOpsAgentRequest,
)

func newGetZeroOpsAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "zero-ops", newGetZeroOpsAgentLegacy, newGetZeroOpsAgentModular)
}

func newGetZeroOpsAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getZeroOpsAgentReq zeroops.GetZeroOpsAgentRequest

	cmd.Use = "get-zero-ops-agent NAME"
	cmd.Short = `*Beta* Get a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a ZeroOps Agent.

  Retrieves details for a single ZeroOps Agent. The caller must have the
  CAN_VIEW permission level or higher on the agent.

  Arguments:
    NAME: The agent to retrieve, identified by its resource name:
      agents/{zero_ops_agent_id}.`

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

		getZeroOpsAgentReq.Name = args[0]

		response, err := w.ZeroOps.GetZeroOpsAgent(ctx, getZeroOpsAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getZeroOpsAgentOverrides {
		fn(cmd, &getZeroOpsAgentReq)
	}

	return cmd
}

func newGetZeroOpsAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getZeroOpsAgentReq zeroopsv1.GetZeroOpsAgentRequest

	cmd.Use = "get-zero-ops-agent NAME"
	cmd.Short = `*Beta* Get a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a ZeroOps Agent.

  Retrieves details for a single ZeroOps Agent. The caller must have the
  CAN_VIEW permission level or higher on the agent.

  Arguments:
    NAME: The agent to retrieve, identified by its resource name:
      agents/{zero_ops_agent_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, zeroopsv1.NewClient)
		if err != nil {
			return err
		}
		getZeroOpsAgentReq.Name = &args[0]

		response, err := c.GetZeroOpsAgent(ctx, getZeroOpsAgentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getZeroOpsAgentModularOverrides {
		fn(cmd, &getZeroOpsAgentReq)
	}

	return cmd
}

// start get-zero-ops-agent-notification-subscription command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getZeroOpsAgentNotificationSubscriptionOverrides []func(
	*cobra.Command,
	*zeroops.GetZeroOpsAgentNotificationSubscriptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getZeroOpsAgentNotificationSubscriptionModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.GetZeroOpsAgentNotificationSubscriptionRequest,
)

func newGetZeroOpsAgentNotificationSubscription(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "zero-ops", newGetZeroOpsAgentNotificationSubscriptionLegacy, newGetZeroOpsAgentNotificationSubscriptionModular)
}

func newGetZeroOpsAgentNotificationSubscriptionLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getZeroOpsAgentNotificationSubscriptionReq zeroops.GetZeroOpsAgentNotificationSubscriptionRequest

	cmd.Use = "get-zero-ops-agent-notification-subscription NAME"
	cmd.Short = `*Beta* Get ZeroOps Agent notification subscription.`
	cmd.Long = `This command is in Beta and may change without notice.

Get ZeroOps Agent notification subscription.

  Retrieves the notification subscription of a ZeroOps Agent. The caller must
  have the CAN_VIEW permission level or higher on the agent.

  Arguments:
    NAME: The notification subscription to retrieve, identified by the resource name
      agents/{zero_ops_agent_id}/notificationSubscription.`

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

		getZeroOpsAgentNotificationSubscriptionReq.Name = args[0]

		response, err := w.ZeroOps.GetZeroOpsAgentNotificationSubscription(ctx, getZeroOpsAgentNotificationSubscriptionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getZeroOpsAgentNotificationSubscriptionOverrides {
		fn(cmd, &getZeroOpsAgentNotificationSubscriptionReq)
	}

	return cmd
}

func newGetZeroOpsAgentNotificationSubscriptionModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getZeroOpsAgentNotificationSubscriptionReq zeroopsv1.GetZeroOpsAgentNotificationSubscriptionRequest

	cmd.Use = "get-zero-ops-agent-notification-subscription NAME"
	cmd.Short = `*Beta* Get ZeroOps Agent notification subscription.`
	cmd.Long = `This command is in Beta and may change without notice.

Get ZeroOps Agent notification subscription.

  Retrieves the notification subscription of a ZeroOps Agent. The caller must
  have the CAN_VIEW permission level or higher on the agent.

  Arguments:
    NAME: The notification subscription to retrieve, identified by the resource name
      agents/{zero_ops_agent_id}/notificationSubscription.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, zeroopsv1.NewClient)
		if err != nil {
			return err
		}
		getZeroOpsAgentNotificationSubscriptionReq.Name = &args[0]

		response, err := c.GetZeroOpsAgentNotificationSubscription(ctx, getZeroOpsAgentNotificationSubscriptionReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getZeroOpsAgentNotificationSubscriptionModularOverrides {
		fn(cmd, &getZeroOpsAgentNotificationSubscriptionReq)
	}

	return cmd
}

// start list-zero-ops-agents command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listZeroOpsAgentsOverrides []func(
	*cobra.Command,
	*zeroops.ListZeroOpsAgentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listZeroOpsAgentsModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.ListZeroOpsAgentsRequest,
)

func newListZeroOpsAgents(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "zero-ops", newListZeroOpsAgentsLegacy, newListZeroOpsAgentsModular)
}

func newListZeroOpsAgentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listZeroOpsAgentsReq zeroops.ListZeroOpsAgentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listZeroOpsAgentsLimit int

	cmd.Flags().IntVar(&listZeroOpsAgentsReq.PageSize, "page-size", listZeroOpsAgentsReq.PageSize, `Maximum number of agents to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listZeroOpsAgentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listZeroOpsAgentsReq.PageToken, "page-token", listZeroOpsAgentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-zero-ops-agents"
	cmd.Short = `*Beta* List ZeroOps Agents.`
	cmd.Long = `This command is in Beta and may change without notice.

List ZeroOps Agents.

  Lists ZeroOps Agents the caller can view (CAN_VIEW permission level or
  higher). Result order may vary between listings. Following next_page_token
  through all pages returns every agent that remains visible throughout the
  listing.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		response := w.ZeroOps.ListZeroOpsAgents(ctx, listZeroOpsAgentsReq)
		if listZeroOpsAgentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listZeroOpsAgentsLimit)
		}
		if listZeroOpsAgentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listZeroOpsAgentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listZeroOpsAgentsOverrides {
		fn(cmd, &listZeroOpsAgentsReq)
	}

	return cmd
}

func newListZeroOpsAgentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listZeroOpsAgentsReq zeroopsv1.ListZeroOpsAgentsRequest
	var listZeroOpsAgentsLimit int
	flags.PtrVar(cmd.Flags(), &listZeroOpsAgentsReq.PageSize, "page-size", `Maximum number of agents to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listZeroOpsAgentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listZeroOpsAgentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-zero-ops-agents"
	cmd.Short = `*Beta* List ZeroOps Agents.`
	cmd.Long = `This command is in Beta and may change without notice.

List ZeroOps Agents.

  Lists ZeroOps Agents the caller can view (CAN_VIEW permission level or
  higher). Result order may vary between listings. Following next_page_token
  through all pages returns every agent that remains visible throughout the
  listing.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(0)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, zeroopsv1.NewClient)
		if err != nil {
			return err
		}

		if listZeroOpsAgentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listZeroOpsAgentsLimit)
		}
		if listZeroOpsAgentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listZeroOpsAgentsLimit)
		}
		items := c.ListZeroOpsAgentsIter(sdkgo.WithPaginationUserAgent(ctx), listZeroOpsAgentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listZeroOpsAgentsModularOverrides {
		fn(cmd, &listZeroOpsAgentsReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*zeroops.ZeroOpsAgentPermissionsRequest,
)

func newSetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq zeroops.ZeroOpsAgentPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions AGENT_ID"
	cmd.Short = `*Beta* Set ZeroOps agent permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Set ZeroOps agent permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    AGENT_ID: The ZeroOps agent for which to get or manage permissions.`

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

		if cmd.Flags().Changed("json") {
			diags := setPermissionsJson.Unmarshal(&setPermissionsReq)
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
		setPermissionsReq.AgentId = args[0]

		response, err := w.ZeroOps.SetPermissions(ctx, setPermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range setPermissionsOverrides {
		fn(cmd, &setPermissionsReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*zeroops.ZeroOpsAgentPermissionsRequest,
)

func newUpdatePermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq zeroops.ZeroOpsAgentPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions AGENT_ID"
	cmd.Short = `*Beta* Update ZeroOps agent permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Update ZeroOps agent permissions.

  Updates the permissions on a ZeroOps agent. ZeroOps agents can inherit
  permissions from their root object.

  Arguments:
    AGENT_ID: The ZeroOps agent for which to get or manage permissions.`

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

		if cmd.Flags().Changed("json") {
			diags := updatePermissionsJson.Unmarshal(&updatePermissionsReq)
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
		updatePermissionsReq.AgentId = args[0]

		response, err := w.ZeroOps.UpdatePermissions(ctx, updatePermissionsReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updatePermissionsOverrides {
		fn(cmd, &updatePermissionsReq)
	}

	return cmd
}

// start update-zero-ops-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateZeroOpsAgentOverrides []func(
	*cobra.Command,
	*zeroops.UpdateZeroOpsAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateZeroOpsAgentModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.UpdateZeroOpsAgentRequest,
)

func newUpdateZeroOpsAgent() *cobra.Command {
	cmd := &cobra.Command{}

	var updateZeroOpsAgentReq zeroops.UpdateZeroOpsAgentRequest
	updateZeroOpsAgentReq.ZeroOpsAgent = zeroops.ZeroOpsAgent{}
	var updateZeroOpsAgentJson flags.JsonFlag

	cmd.Flags().Var(&updateZeroOpsAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: automatic_maintenance
	cmd.Flags().StringVar(&updateZeroOpsAgentReq.ZeroOpsAgent.CustomInstructionsPath, "custom-instructions-path", updateZeroOpsAgentReq.ZeroOpsAgent.CustomInstructionsPath, `Path to a workspace file containing custom instructions for the agent.`)
	cmd.Flags().StringVar(&updateZeroOpsAgentReq.ZeroOpsAgent.Description, "description", updateZeroOpsAgentReq.ZeroOpsAgent.Description, `User-provided description of the agent, at most 1,024 Unicode characters.`)
	cmd.Flags().StringVar(&updateZeroOpsAgentReq.ZeroOpsAgent.Name, "name", updateZeroOpsAgentReq.ZeroOpsAgent.Name, `The agent's immutable resource name, in the format agents/{zero_ops_agent_id}.`)
	cmd.Flags().Var(&updateZeroOpsAgentReq.ZeroOpsAgent.PauseStatus, "pause-status", `Controls whether the agent investigates new issues. Supported values: [PAUSED, UNPAUSED]`)
	// TODO: complex arg: run_as
	// TODO: complex arg: scope

	cmd.Use = "update-zero-ops-agent NAME UPDATE_MASK DISPLAY_NAME"
	cmd.Short = `*Beta* Update a ZeroOps Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a ZeroOps Agent.

  Updates the configuration of a ZeroOps Agent. Set update_mask to the fields
  to change, or * to replace all mutable configuration. Changes are atomic.

  The caller must have the CAN_MANAGE permission on the agent. A request that
  changes run_as must set it to the caller or to a service principal on which
  the caller has the CAN_USE permission. Requests that update other fields,
  including ones that resend the unchanged run_as, don't validate run_as, so
  any user with the CAN_MANAGE permission on the agent can make them.

  Arguments:
    NAME: The agent's immutable resource name, in the format
      agents/{zero_ops_agent_id}. Ignored when creating an agent; identifies
      the agent when updating it.
    UPDATE_MASK: Required, non-empty paths relative to ZeroOpsAgent. Supports * for
      full replacement of mutable configuration. Repeated fields are replaced as
      a whole. If an optional field is included in update_mask but omitted
      from the request, it is cleared. Fields outside the mask are unchanged.
      Output-only fields and their paths are ignored. Unknown fields, unknown
      paths, and identifier changes return INVALID_PARAMETER_VALUE.

      Required configuration must remain valid after the update. Existing
      job_id and schema selectors that reference deleted or inaccessible
      assets don't block updates, including when the client sends an updated
      scope. New references are rejected if the asset doesn't exist or the
      caller doesn't have access to it. Note that if the run-as identity loses
      access to an asset, the agent won't investigate any new issues with that
      asset, even if it remains in scope.
    DISPLAY_NAME: User-provided display name for the agent, between 1 and 63 Unicode
      characters. Must not be blank. Does not need to be unique. May be unset on
      existing agents.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'display_name' in your JSON input")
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
			diags := updateZeroOpsAgentJson.Unmarshal(&updateZeroOpsAgentReq.ZeroOpsAgent)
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
		updateZeroOpsAgentReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateZeroOpsAgentReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateZeroOpsAgentReq.ZeroOpsAgent.DisplayName = args[2]
		}

		response, err := w.ZeroOps.UpdateZeroOpsAgent(ctx, updateZeroOpsAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateZeroOpsAgentOverrides {
		fn(cmd, &updateZeroOpsAgentReq)
	}

	return cmd
}

// start update-zero-ops-agent-notification-subscription command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateZeroOpsAgentNotificationSubscriptionOverrides []func(
	*cobra.Command,
	*zeroops.UpdateZeroOpsAgentNotificationSubscriptionRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateZeroOpsAgentNotificationSubscriptionModularOverrides []func(
	*cobra.Command,
	*zeroopsv1.UpdateZeroOpsAgentNotificationSubscriptionRequest,
)

func newUpdateZeroOpsAgentNotificationSubscription() *cobra.Command {
	cmd := &cobra.Command{}

	var updateZeroOpsAgentNotificationSubscriptionReq zeroops.UpdateZeroOpsAgentNotificationSubscriptionRequest
	updateZeroOpsAgentNotificationSubscriptionReq.ZeroOpsAgentNotificationSubscription = zeroops.ZeroOpsAgentNotificationSubscription{}
	var updateZeroOpsAgentNotificationSubscriptionJson flags.JsonFlag

	cmd.Flags().Var(&updateZeroOpsAgentNotificationSubscriptionJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: event_subscriptions
	cmd.Flags().StringVar(&updateZeroOpsAgentNotificationSubscriptionReq.ZeroOpsAgentNotificationSubscription.Name, "name", updateZeroOpsAgentNotificationSubscriptionReq.ZeroOpsAgentNotificationSubscription.Name, `The notification subscription's resource name, in the format agents/{zero_ops_agent_id}/notificationSubscription.`)

	cmd.Use = "update-zero-ops-agent-notification-subscription NAME UPDATE_MASK"
	cmd.Short = `*Beta* Update ZeroOps Agent notification subscription.`
	cmd.Long = `This command is in Beta and may change without notice.

Update ZeroOps Agent notification subscription.

  Updates the notification subscription of a ZeroOps Agent. Replaces all
  event-to-receiver mappings. An empty list disables notifications.

  The caller must have the CAN_MANAGE permission on the agent and permission
  to use each notification destination.

  Arguments:
    NAME: The notification subscription's resource name, in the format
      agents/{zero_ops_agent_id}/notificationSubscription.
    UPDATE_MASK: Must be * or event_subscriptions. Either replaces the whole
      event_subscriptions list.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(2)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateZeroOpsAgentNotificationSubscriptionJson.Unmarshal(&updateZeroOpsAgentNotificationSubscriptionReq.ZeroOpsAgentNotificationSubscription)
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
		updateZeroOpsAgentNotificationSubscriptionReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateZeroOpsAgentNotificationSubscriptionReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}

		response, err := w.ZeroOps.UpdateZeroOpsAgentNotificationSubscription(ctx, updateZeroOpsAgentNotificationSubscriptionReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateZeroOpsAgentNotificationSubscriptionOverrides {
		fn(cmd, &updateZeroOpsAgentNotificationSubscriptionReq)
	}

	return cmd
}

// end service ZeroOps

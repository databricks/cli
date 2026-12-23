// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package genie_agents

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
	"github.com/databricks/databricks-sdk-go/service/genieagents"
	genieagentsv1 "github.com/databricks/sdk-go/genieagents/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "genie-agents",
	Short:   `Genie provides a no-code experience for business users, powered by AI/BI.`,
	GroupID: "dashboards",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `Genie provides a no-code experience for business users, powered by AI/BI.
  Analysts set up Genie Agents that business users can use to ask questions
  using natural language. Genie uses data registered to Unity Catalog and
  requires at least CAN USE permission on a Pro or Serverless SQL warehouse.
  Also, Databricks Assistant must be enabled.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "GA",
		"launch_stage_display": "GA",
	}

	// Add methods
	cmd.AddCommand(newCreateGenieAgent(ctx))
	cmd.AddCommand(newDeleteGenieAgent(ctx))
	cmd.AddCommand(newGetGenieAgent(ctx))
	cmd.AddCommand(newListGenieAgents(ctx))
	cmd.AddCommand(newUpdateGenieAgent())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-genie-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createGenieAgentOverrides []func(
	*cobra.Command,
	*genieagents.CreateGenieAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createGenieAgentModularOverrides []func(
	*cobra.Command,
	*genieagentsv1.CreateGenieAgentRequest,
)

func newCreateGenieAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie-agents", newCreateGenieAgentLegacy, newCreateGenieAgentModular)
}

func newCreateGenieAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createGenieAgentReq genieagents.CreateGenieAgentRequest
	createGenieAgentReq.GenieAgent = genieagents.GenieAgent{}
	var createGenieAgentJson flags.JsonFlag

	cmd.Flags().Var(&createGenieAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createGenieAgentReq.GenieAgentId, "genie-agent-id", createGenieAgentReq.GenieAgentId, `The ID for the new Genie Agent: 32 lowercase hexadecimal characters (a UUID without dashes), not all zeros.`)
	cmd.Flags().StringVar(&createGenieAgentReq.GenieAgent.Description, "description", createGenieAgentReq.GenieAgent.Description, `Description of the Genie Agent.`)
	cmd.Flags().StringVar(&createGenieAgentReq.GenieAgent.Name, "name", createGenieAgentReq.GenieAgent.Name, `The resource name of the Genie Agent, in the form agents/{genie_agent_id}.`)
	cmd.Flags().StringVar(&createGenieAgentReq.GenieAgent.ParentPath, "parent-path", createGenieAgentReq.GenieAgent.ParentPath, `The workspace folder to create the Genie Agent in.`)

	cmd.Use = "create-genie-agent DISPLAY_NAME DEFINITION WAREHOUSE_ID"
	cmd.Short = `Create Genie Agent.`
	cmd.Long = `Create Genie Agent.

  Creates a Genie Agent.

  Arguments:
    DISPLAY_NAME: Display name of the Genie Agent. Must be unique within its folder
      (effective_parent_path): a create, rename, or move that would collide
      with an existing Genie Agent's name in the target folder is rejected with
      ALREADY_EXISTS.

      The maximum length is 63 characters. Requests with a longer value are
      rejected with INVALID_PARAMETER_VALUE.
    DEFINITION: The definition of the Genie Agent: its sample questions, resources,
      instructions, benchmarks, and skills. Create requires at least one table,
      volume, MCP connection, or sub-agent in resources. Returned on get and
      on list with GENIE_AGENT_VIEW_FULL. Update preserves stored skills when
      skills is omitted and keeps attached sub-agents when their list is empty
      or omitted. Empty skills clears the list and is omitted from the
      response. Values the service cannot store as submitted are rejected with
      INVALID_PARAMETER_VALUE, for example a column config for a column that
      doesn't exist or a column display name when display names are disabled for
      the workspace.
    WAREHOUSE_ID: The ID of the SQL warehouse the Genie Agent uses to run queries.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name', 'definition', 'warehouse_id' in your JSON input")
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
			diags := createGenieAgentJson.Unmarshal(&createGenieAgentReq.GenieAgent)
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
			createGenieAgentReq.GenieAgent.DisplayName = args[0]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[1], &createGenieAgentReq.GenieAgent.Definition)
			if err != nil {
				return fmt.Errorf("invalid DEFINITION: %s", args[1])
			}

		}
		if !cmd.Flags().Changed("json") {
			createGenieAgentReq.GenieAgent.WarehouseId = args[2]
		}

		response, err := w.GenieAgents.CreateGenieAgent(ctx, createGenieAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createGenieAgentOverrides {
		fn(cmd, &createGenieAgentReq)
	}

	return cmd
}

func newCreateGenieAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createGenieAgentReq genieagentsv1.CreateGenieAgentRequest
	createGenieAgentReq.GenieAgent = &genieagentsv1.GenieAgent{}
	var createGenieAgentJson flags.JsonFlag

	cmd.Flags().Var(&createGenieAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createGenieAgentReq.GenieAgentId, "genie-agent-id", `The ID for the new Genie Agent: 32 lowercase hexadecimal characters (a UUID without dashes), not all zeros.`)
	flags.PtrVar(cmd.Flags(), &createGenieAgentReq.GenieAgent.Description, "description", `Description of the Genie Agent.`)
	flags.PtrVar(cmd.Flags(), &createGenieAgentReq.GenieAgent.Name, "name", `The resource name of the Genie Agent, in the form agents/{genie_agent_id}.`)
	flags.PtrVar(cmd.Flags(), &createGenieAgentReq.GenieAgent.ParentPath, "parent-path", `The workspace folder to create the Genie Agent in.`)

	cmd.Use = "create-genie-agent DISPLAY_NAME DEFINITION WAREHOUSE_ID"
	cmd.Short = `Create Genie Agent.`
	cmd.Long = `Create Genie Agent.

  Creates a Genie Agent.

  Arguments:
    DISPLAY_NAME: Display name of the Genie Agent. Must be unique within its folder
      (effective_parent_path): a create, rename, or move that would collide
      with an existing Genie Agent's name in the target folder is rejected with
      ALREADY_EXISTS.

      The maximum length is 63 characters. Requests with a longer value are
      rejected with INVALID_PARAMETER_VALUE.
    DEFINITION: The definition of the Genie Agent: its sample questions, resources,
      instructions, benchmarks, and skills. Create requires at least one table,
      volume, MCP connection, or sub-agent in resources. Returned on get and
      on list with GENIE_AGENT_VIEW_FULL. Update preserves stored skills when
      skills is omitted and keeps attached sub-agents when their list is empty
      or omitted. Empty skills clears the list and is omitted from the
      response. Values the service cannot store as submitted are rejected with
      INVALID_PARAMETER_VALUE, for example a column config for a column that
      doesn't exist or a column display name when display names are disabled for
      the workspace.
    WAREHOUSE_ID: The ID of the SQL warehouse the Genie Agent uses to run queries.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name', 'definition', 'warehouse_id' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, genieagentsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createGenieAgentJson, createGenieAgentReq.GenieAgent, &climodMapping, "genieagents/v1.GenieAgent")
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
			createGenieAgentReq.GenieAgent.DisplayName = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid DEFINITION: %s", args[1])
		}
		if !cmd.Flags().Changed("json") {
			createGenieAgentReq.GenieAgent.WarehouseId = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if createGenieAgentReq.GenieAgent.Definition == nil {
			createGenieAgentReq.GenieAgent.Definition = new(genieagentsv1.GenieAgentDefinition)
		}
		if createGenieAgentReq.GenieAgent.DisplayName == nil {
			createGenieAgentReq.GenieAgent.DisplayName = new(string)
		}
		if createGenieAgentReq.GenieAgent.WarehouseId == nil {
			createGenieAgentReq.GenieAgent.WarehouseId = new(string)
		}

		response, err := c.CreateGenieAgent(ctx, createGenieAgentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createGenieAgentModularOverrides {
		fn(cmd, &createGenieAgentReq)
	}

	return cmd
}

// start delete-genie-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteGenieAgentOverrides []func(
	*cobra.Command,
	*genieagents.DeleteGenieAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteGenieAgentModularOverrides []func(
	*cobra.Command,
	*genieagentsv1.DeleteGenieAgentRequest,
)

func newDeleteGenieAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie-agents", newDeleteGenieAgentLegacy, newDeleteGenieAgentModular)
}

func newDeleteGenieAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteGenieAgentReq genieagents.DeleteGenieAgentRequest

	cmd.Flags().StringVar(&deleteGenieAgentReq.Etag, "etag", deleteGenieAgentReq.Etag, `Etag from a previous read.`)

	cmd.Use = "delete-genie-agent NAME"
	cmd.Short = `Delete Genie Agent.`
	cmd.Long = `Delete Genie Agent.

  Deletes a Genie Agent, moving it to trash.

  Arguments:
    NAME: The resource name of the Genie Agent to delete, in the form
      agents/{genie_agent_id}.`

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

		deleteGenieAgentReq.Name = args[0]

		err = w.GenieAgents.DeleteGenieAgent(ctx, deleteGenieAgentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteGenieAgentOverrides {
		fn(cmd, &deleteGenieAgentReq)
	}

	return cmd
}

func newDeleteGenieAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteGenieAgentReq genieagentsv1.DeleteGenieAgentRequest
	flags.PtrVar(cmd.Flags(), &deleteGenieAgentReq.Etag, "etag", `Etag from a previous read.`)

	cmd.Use = "delete-genie-agent NAME"
	cmd.Short = `Delete Genie Agent.`
	cmd.Long = `Delete Genie Agent.

  Deletes a Genie Agent, moving it to trash.

  Arguments:
    NAME: The resource name of the Genie Agent to delete, in the form
      agents/{genie_agent_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genieagentsv1.NewClient)
		if err != nil {
			return err
		}
		deleteGenieAgentReq.Name = &args[0]

		err = c.DeleteGenieAgent(ctx, deleteGenieAgentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteGenieAgentModularOverrides {
		fn(cmd, &deleteGenieAgentReq)
	}

	return cmd
}

// start get-genie-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getGenieAgentOverrides []func(
	*cobra.Command,
	*genieagents.GetGenieAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getGenieAgentModularOverrides []func(
	*cobra.Command,
	*genieagentsv1.GetGenieAgentRequest,
)

func newGetGenieAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie-agents", newGetGenieAgentLegacy, newGetGenieAgentModular)
}

func newGetGenieAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getGenieAgentReq genieagents.GetGenieAgentRequest

	cmd.Use = "get-genie-agent NAME"
	cmd.Short = `Get Genie Agent.`
	cmd.Long = `Get Genie Agent.

  Gets a Genie Agent.

  Arguments:
    NAME: The resource name of the Genie Agent to retrieve, in the form
      agents/{genie_agent_id}.`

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

		getGenieAgentReq.Name = args[0]

		response, err := w.GenieAgents.GetGenieAgent(ctx, getGenieAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getGenieAgentOverrides {
		fn(cmd, &getGenieAgentReq)
	}

	return cmd
}

func newGetGenieAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getGenieAgentReq genieagentsv1.GetGenieAgentRequest

	cmd.Use = "get-genie-agent NAME"
	cmd.Short = `Get Genie Agent.`
	cmd.Long = `Get Genie Agent.

  Gets a Genie Agent.

  Arguments:
    NAME: The resource name of the Genie Agent to retrieve, in the form
      agents/{genie_agent_id}.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genieagentsv1.NewClient)
		if err != nil {
			return err
		}
		getGenieAgentReq.Name = &args[0]

		response, err := c.GetGenieAgent(ctx, getGenieAgentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getGenieAgentModularOverrides {
		fn(cmd, &getGenieAgentReq)
	}

	return cmd
}

// start list-genie-agents command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listGenieAgentsOverrides []func(
	*cobra.Command,
	*genieagents.ListGenieAgentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listGenieAgentsModularOverrides []func(
	*cobra.Command,
	*genieagentsv1.ListGenieAgentsRequest,
)

func newListGenieAgents(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "genie-agents", newListGenieAgentsLegacy, newListGenieAgentsModular)
}

func newListGenieAgentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listGenieAgentsReq genieagents.ListGenieAgentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listGenieAgentsLimit int

	cmd.Flags().IntVar(&listGenieAgentsReq.PageSize, "page-size", listGenieAgentsReq.PageSize, `Maximum number of Genie Agents to return per page.`)
	cmd.Flags().Var(&listGenieAgentsReq.View, "view", `The fields to return for each Genie Agent. Supported values: [GENIE_AGENT_VIEW_BASIC, GENIE_AGENT_VIEW_FULL]`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listGenieAgentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listGenieAgentsReq.PageToken, "page-token", listGenieAgentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-genie-agents"
	cmd.Short = `List Genie Agents.`
	cmd.Long = `List Genie Agents.

  Lists the Genie Agents in the workspace. Genie Agents created from an
  integration (for example, from a dashboard) are not listed.`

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

		response := w.GenieAgents.ListGenieAgents(ctx, listGenieAgentsReq)
		if listGenieAgentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listGenieAgentsLimit)
		}
		if listGenieAgentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listGenieAgentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listGenieAgentsOverrides {
		fn(cmd, &listGenieAgentsReq)
	}

	return cmd
}

func newListGenieAgentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listGenieAgentsReq genieagentsv1.ListGenieAgentsRequest
	var listGenieAgentsLimit int
	flags.PtrVar(cmd.Flags(), &listGenieAgentsReq.PageSize, "page-size", `Maximum number of Genie Agents to return per page.`)
	flags.EnumVar(cmd.Flags(), &listGenieAgentsReq.View, "view", "GenieAgentView", `The fields to return for each Genie Agent. Supported values: [GENIE_AGENT_VIEW_BASIC, GENIE_AGENT_VIEW_FULL]`, "GENIE_AGENT_VIEW_BASIC", "GENIE_AGENT_VIEW_FULL")

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listGenieAgentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listGenieAgentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-genie-agents"
	cmd.Short = `List Genie Agents.`
	cmd.Long = `List Genie Agents.

  Lists the Genie Agents in the workspace. Genie Agents created from an
  integration (for example, from a dashboard) are not listed.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, genieagentsv1.NewClient)
		if err != nil {
			return err
		}

		if listGenieAgentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listGenieAgentsLimit)
		}
		if listGenieAgentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listGenieAgentsLimit)
		}
		items := c.ListGenieAgentsIter(sdkgo.WithPaginationUserAgent(ctx), listGenieAgentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listGenieAgentsModularOverrides {
		fn(cmd, &listGenieAgentsReq)
	}

	return cmd
}

// start update-genie-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateGenieAgentOverrides []func(
	*cobra.Command,
	*genieagents.UpdateGenieAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateGenieAgentModularOverrides []func(
	*cobra.Command,
	*genieagentsv1.UpdateGenieAgentRequest,
)

func newUpdateGenieAgent() *cobra.Command {
	cmd := &cobra.Command{}

	var updateGenieAgentReq genieagents.UpdateGenieAgentRequest
	updateGenieAgentReq.GenieAgent = genieagents.GenieAgent{}
	var updateGenieAgentJson flags.JsonFlag

	cmd.Flags().Var(&updateGenieAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateGenieAgentReq.Etag, "etag", updateGenieAgentReq.Etag, `Etag from a previous read.`)
	cmd.Flags().StringVar(&updateGenieAgentReq.GenieAgent.Description, "description", updateGenieAgentReq.GenieAgent.Description, `Description of the Genie Agent.`)
	cmd.Flags().StringVar(&updateGenieAgentReq.GenieAgent.Name, "name", updateGenieAgentReq.GenieAgent.Name, `The resource name of the Genie Agent, in the form agents/{genie_agent_id}.`)
	cmd.Flags().StringVar(&updateGenieAgentReq.GenieAgent.ParentPath, "parent-path", updateGenieAgentReq.GenieAgent.ParentPath, `The workspace folder to create the Genie Agent in.`)

	cmd.Use = "update-genie-agent NAME UPDATE_MASK DISPLAY_NAME DEFINITION WAREHOUSE_ID"
	cmd.Short = `Update Genie Agent.`
	cmd.Long = `Update Genie Agent.

  Updates a Genie Agent. Only the fields named in update_mask are applied.

  Arguments:
    NAME: The resource name of the Genie Agent, in the form
      agents/{genie_agent_id}. Ignored on create.
    UPDATE_MASK: The set of fields to update. The mask is required and must name at least
      one field; an empty or absent mask is rejected with
      INVALID_PARAMETER_VALUE, as is a path that is not an updatable field.

      A field named in the mask takes the value from genie_agent, even when it
      is unset there: an unset description is cleared; an unset
      display_name, warehouse_id, or definition is rejected with
      INVALID_PARAMETER_VALUE; an unset parent_path is cleared without moving
      the Genie Agent. definition is replaced as a whole.

      The special value * replaces the whole Genie Agent, as if every
      updatable field were named. It must be the only path in the mask. Prefer
      naming fields explicitly: with *, any field added to Genie Agent later
      is also replaced, so a client unaware of it may clear it.
    DISPLAY_NAME: Display name of the Genie Agent. Must be unique within its folder
      (effective_parent_path): a create, rename, or move that would collide
      with an existing Genie Agent's name in the target folder is rejected with
      ALREADY_EXISTS.

      The maximum length is 63 characters. Requests with a longer value are
      rejected with INVALID_PARAMETER_VALUE.
    DEFINITION: The definition of the Genie Agent: its sample questions, resources,
      instructions, benchmarks, and skills. Create requires at least one table,
      volume, MCP connection, or sub-agent in resources. Returned on get and
      on list with GENIE_AGENT_VIEW_FULL. Update preserves stored skills when
      skills is omitted and keeps attached sub-agents when their list is empty
      or omitted. Empty skills clears the list and is omitted from the
      response. Values the service cannot store as submitted are rejected with
      INVALID_PARAMETER_VALUE, for example a column config for a column that
      doesn't exist or a column display name when display names are disabled for
      the workspace.
    WAREHOUSE_ID: The ID of the SQL warehouse the Genie Agent uses to run queries.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "GA"
	cmd.Annotations["launch_stage_display"] = "GA"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'display_name', 'definition', 'warehouse_id' in your JSON input")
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
			diags := updateGenieAgentJson.Unmarshal(&updateGenieAgentReq.GenieAgent)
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
		updateGenieAgentReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateGenieAgentReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateGenieAgentReq.GenieAgent.DisplayName = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateGenieAgentReq.GenieAgent.Definition)
			if err != nil {
				return fmt.Errorf("invalid DEFINITION: %s", args[3])
			}

		}
		if !cmd.Flags().Changed("json") {
			updateGenieAgentReq.GenieAgent.WarehouseId = args[4]
		}

		response, err := w.GenieAgents.UpdateGenieAgent(ctx, updateGenieAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateGenieAgentOverrides {
		fn(cmd, &updateGenieAgentReq)
	}

	return cmd
}

// end service GenieAgents

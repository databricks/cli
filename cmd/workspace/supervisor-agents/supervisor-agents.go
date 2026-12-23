// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package supervisor_agents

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
	"github.com/databricks/databricks-sdk-go/service/supervisoragents"
	supervisoragentsv1 "github.com/databricks/sdk-go/supervisoragents/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "supervisor-agents",
	Short:   `*Beta* Manage legacy Supervisor Agents and related resources.`,
	GroupID: "agentbricks",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Manage legacy Supervisor Agents and related resources.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newCreateExample(ctx))
	cmd.AddCommand(newCreateSupervisorAgent(ctx))
	cmd.AddCommand(newCreateTool(ctx))
	cmd.AddCommand(newDeleteExample(ctx))
	cmd.AddCommand(newDeleteSupervisorAgent(ctx))
	cmd.AddCommand(newDeleteTool(ctx))
	cmd.AddCommand(newGetExample(ctx))
	cmd.AddCommand(newGetPermissionLevels())
	cmd.AddCommand(newGetPermissions())
	cmd.AddCommand(newGetSupervisorAgent(ctx))
	cmd.AddCommand(newGetTool(ctx))
	cmd.AddCommand(newListExamples(ctx))
	cmd.AddCommand(newListSupervisorAgents(ctx))
	cmd.AddCommand(newListTools(ctx))
	cmd.AddCommand(newSetPermissions())
	cmd.AddCommand(newUpdateExample())
	cmd.AddCommand(newUpdatePermissions())
	cmd.AddCommand(newUpdateSupervisorAgent())
	cmd.AddCommand(newUpdateTool())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start create-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExampleOverrides []func(
	*cobra.Command,
	*supervisoragents.CreateExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExampleModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.CreateExampleRequest,
)

func newCreateExample(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newCreateExampleLegacy, newCreateExampleModular)
}

func newCreateExampleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createExampleReq supervisoragents.CreateExampleRequest
	createExampleReq.Example = supervisoragents.Example{}
	var createExampleJson flags.JsonFlag

	cmd.Flags().Var(&createExampleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createExampleReq.Example.Name, "name", createExampleReq.Example.Name, `The resource name of the example.`)

	cmd.Use = "create-example PARENT QUESTION GUIDELINES"
	cmd.Short = `*Beta* Create an example for a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an example for a Supervisor Agent.

  Creates an example for a Supervisor Agent.

  Arguments:
    PARENT: Parent resource where this example will be created. Format:
      supervisor-agents/{supervisor_agent_id}
    QUESTION: The sample question the example teaches the agent to answer.
    GUIDELINES: Guidelines for answering the question, such as which tool to use or how to
      cite sources.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'question', 'guidelines' in your JSON input")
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
			diags := createExampleJson.Unmarshal(&createExampleReq.Example)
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
		createExampleReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createExampleReq.Example.Question = args[1]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[2], &createExampleReq.Example.Guidelines)
			if err != nil {
				return fmt.Errorf("invalid GUIDELINES: %s", args[2])
			}

		}

		response, err := w.SupervisorAgents.CreateExample(ctx, createExampleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExampleOverrides {
		fn(cmd, &createExampleReq)
	}

	return cmd
}

func newCreateExampleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createExampleReq supervisoragentsv1.CreateExampleRequest
	createExampleReq.Example = &supervisoragentsv1.Example{}
	var createExampleJson flags.JsonFlag

	cmd.Flags().Var(&createExampleJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createExampleReq.Example.Name, "name", `The resource name of the example.`)

	cmd.Use = "create-example PARENT QUESTION GUIDELINES"
	cmd.Short = `*Beta* Create an example for a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an example for a Supervisor Agent.

  Creates an example for a Supervisor Agent.

  Arguments:
    PARENT: Parent resource where this example will be created. Format:
      supervisor-agents/{supervisor_agent_id}
    QUESTION: The sample question the example teaches the agent to answer.
    GUIDELINES: Guidelines for answering the question, such as which tool to use or how to
      cite sources.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'question', 'guidelines' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createExampleJson, createExampleReq.Example, &climodMapping, "supervisoragents/v1.Example")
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
		createExampleReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createExampleReq.Example.Question = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			// The legacy command's fmt.Sscan fails on a message or a list.
			return fmt.Errorf("invalid GUIDELINES: %s", args[2])
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createExampleReq.Example.Question == nil {
			createExampleReq.Example.Question = new(string)
		}

		response, err := c.CreateExample(ctx, createExampleReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createExampleModularOverrides {
		fn(cmd, &createExampleReq)
	}

	return cmd
}

// start create-supervisor-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSupervisorAgentOverrides []func(
	*cobra.Command,
	*supervisoragents.CreateSupervisorAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createSupervisorAgentModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.CreateSupervisorAgentRequest,
)

func newCreateSupervisorAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newCreateSupervisorAgentLegacy, newCreateSupervisorAgentModular)
}

func newCreateSupervisorAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createSupervisorAgentReq supervisoragents.CreateSupervisorAgentRequest
	createSupervisorAgentReq.SupervisorAgent = supervisoragents.SupervisorAgent{}
	var createSupervisorAgentJson flags.JsonFlag

	cmd.Flags().Var(&createSupervisorAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createSupervisorAgentReq.SupervisorAgent.Description, "description", createSupervisorAgentReq.SupervisorAgent.Description, `A summary of what the agent does.`)
	cmd.Flags().StringVar(&createSupervisorAgentReq.SupervisorAgent.Instructions, "instructions", createSupervisorAgentReq.SupervisorAgent.Instructions, `Natural-language guidelines for how the supervisor should respond and how it should delegate requests to its tools and subagents.`)
	cmd.Flags().StringVar(&createSupervisorAgentReq.SupervisorAgent.Name, "name", createSupervisorAgentReq.SupervisorAgent.Name, `The resource name of the Supervisor Agent.`)

	cmd.Use = "create-supervisor-agent DISPLAY_NAME"
	cmd.Short = `*Beta* Create a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Supervisor Agent.

  Creates a Supervisor Agent together with its serving endpoint and MLflow
  experiment. Tools and subagents are added to the agent afterwards with the
  Tool methods.

  Arguments:
    DISPLAY_NAME: The display name of the Supervisor Agent. It must be unique among the
      agents in the workspace. Creating an agent with a display name that is
      already in use fails with ALREADY_EXISTS.`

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
			diags := createSupervisorAgentJson.Unmarshal(&createSupervisorAgentReq.SupervisorAgent)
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
			createSupervisorAgentReq.SupervisorAgent.DisplayName = args[0]
		}

		response, err := w.SupervisorAgents.CreateSupervisorAgent(ctx, createSupervisorAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSupervisorAgentOverrides {
		fn(cmd, &createSupervisorAgentReq)
	}

	return cmd
}

func newCreateSupervisorAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createSupervisorAgentReq supervisoragentsv1.CreateSupervisorAgentRequest
	createSupervisorAgentReq.SupervisorAgent = &supervisoragentsv1.SupervisorAgent{}
	var createSupervisorAgentJson flags.JsonFlag

	cmd.Flags().Var(&createSupervisorAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createSupervisorAgentReq.SupervisorAgent.Description, "description", `A summary of what the agent does.`)
	flags.PtrVar(cmd.Flags(), &createSupervisorAgentReq.SupervisorAgent.Instructions, "instructions", `Natural-language guidelines for how the supervisor should respond and how it should delegate requests to its tools and subagents.`)
	flags.PtrVar(cmd.Flags(), &createSupervisorAgentReq.SupervisorAgent.Name, "name", `The resource name of the Supervisor Agent.`)

	cmd.Use = "create-supervisor-agent DISPLAY_NAME"
	cmd.Short = `*Beta* Create a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Supervisor Agent.

  Creates a Supervisor Agent together with its serving endpoint and MLflow
  experiment. Tools and subagents are added to the agent afterwards with the
  Tool methods.

  Arguments:
    DISPLAY_NAME: The display name of the Supervisor Agent. It must be unique among the
      agents in the workspace. Creating an agent with a display name that is
      already in use fails with ALREADY_EXISTS.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createSupervisorAgentJson, createSupervisorAgentReq.SupervisorAgent, &climodMapping, "supervisoragents/v1.SupervisorAgent")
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
			createSupervisorAgentReq.SupervisorAgent.DisplayName = &args[0]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createSupervisorAgentReq.SupervisorAgent.DisplayName == nil {
			createSupervisorAgentReq.SupervisorAgent.DisplayName = new(string)
		}

		response, err := c.CreateSupervisorAgent(ctx, createSupervisorAgentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createSupervisorAgentModularOverrides {
		fn(cmd, &createSupervisorAgentReq)
	}

	return cmd
}

// start create-tool command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createToolOverrides []func(
	*cobra.Command,
	*supervisoragents.CreateToolRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createToolModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.CreateToolRequest,
)

func newCreateTool(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newCreateToolLegacy, newCreateToolModular)
}

func newCreateToolLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createToolReq supervisoragents.CreateToolRequest
	createToolReq.Tool = supervisoragents.Tool{}
	var createToolJson flags.JsonFlag

	cmd.Flags().Var(&createToolJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: app
	cmd.Flags().StringVar(&createToolReq.Tool.Description, "description", createToolReq.Tool.Description, `A description of what the tool does.`)
	// TODO: complex arg: genie_space
	// TODO: complex arg: knowledge_assistant
	cmd.Flags().StringVar(&createToolReq.Tool.Name, "name", createToolReq.Tool.Name, `The resource name of the Tool.`)
	// TODO: complex arg: uc_connection
	// TODO: complex arg: uc_function
	// TODO: complex arg: volume

	cmd.Use = "create-tool PARENT TOOL_ID TOOL_TYPE"
	cmd.Short = `*Beta* Create a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Tool.

  Creates a Tool under a Supervisor Agent. Set tool_type and the matching spec
  field in the same request, for example tool_type "genie_space" with the
  genie_space field.

  Arguments:
    PARENT: Parent resource where this tool will be created. Format:
      supervisor-agents/{supervisor_agent_id}
    TOOL_ID: The ID to use for the tool. It becomes the final component of the tool's
      resource name. It can contain letters, digits, underscores, periods and
      hyphens, and must be 4 to 63 characters long.
    TOOL_TYPE: The type of tool to attach. It must match the spec field that is set in
      the same request: "genie_space", "knowledge_assistant", "uc_function",
      "uc_connection", "app", or "volume".`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, TOOL_ID as positional arguments. Provide 'tool_type' in your JSON input")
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
			diags := createToolJson.Unmarshal(&createToolReq.Tool)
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
		createToolReq.Parent = args[0]
		createToolReq.ToolId = args[1]
		if !cmd.Flags().Changed("json") {
			createToolReq.Tool.ToolType = args[2]
		}

		response, err := w.SupervisorAgents.CreateTool(ctx, createToolReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createToolOverrides {
		fn(cmd, &createToolReq)
	}

	return cmd
}

func newCreateToolModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createToolReq supervisoragentsv1.CreateToolRequest
	createToolReq.Tool = &supervisoragentsv1.Tool{}
	var createToolJson flags.JsonFlag

	cmd.Flags().Var(&createToolJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createToolReq.Tool.Description, "description", `A description of what the tool does.`)
	flags.PtrVar(cmd.Flags(), &createToolReq.Tool.Name, "name", `The resource name of the Tool.`)

	cmd.Use = "create-tool PARENT TOOL_ID TOOL_TYPE"
	cmd.Short = `*Beta* Create a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Tool.

  Creates a Tool under a Supervisor Agent. Set tool_type and the matching spec
  field in the same request, for example tool_type "genie_space" with the
  genie_space field.

  Arguments:
    PARENT: Parent resource where this tool will be created. Format:
      supervisor-agents/{supervisor_agent_id}
    TOOL_ID: The ID to use for the tool. It becomes the final component of the tool's
      resource name. It can contain letters, digits, underscores, periods and
      hyphens, and must be 4 to 63 characters long.
    TOOL_TYPE: The type of tool to attach. It must match the spec field that is set in
      the same request: "genie_space", "knowledge_assistant", "uc_function",
      "uc_connection", "app", or "volume".`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT, TOOL_ID as positional arguments. Provide 'tool_type' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createToolJson, createToolReq.Tool, &climodMapping, "supervisoragents/v1.Tool")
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
		createToolReq.Parent = &args[0]
		createToolReq.ToolId = &args[1]
		if !cmd.Flags().Changed("json") {
			createToolReq.Tool.ToolType = &args[2]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createToolReq.Tool.ToolType == nil {
			createToolReq.Tool.ToolType = new(string)
		}

		response, err := c.CreateTool(ctx, createToolReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createToolModularOverrides {
		fn(cmd, &createToolReq)
	}

	return cmd
}

// start delete-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExampleOverrides []func(
	*cobra.Command,
	*supervisoragents.DeleteExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExampleModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.DeleteExampleRequest,
)

func newDeleteExample(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newDeleteExampleLegacy, newDeleteExampleModular)
}

func newDeleteExampleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExampleReq supervisoragents.DeleteExampleRequest

	cmd.Use = "delete-example NAME"
	cmd.Short = `*Beta* Delete an example from a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an example from a Supervisor Agent.

  Deletes an example from a Supervisor Agent.

  Arguments:
    NAME: The resource name of the example to delete. Format:
      supervisor-agents/{supervisor_agent_id}/examples/{example_id}`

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

		deleteExampleReq.Name = args[0]

		err = w.SupervisorAgents.DeleteExample(ctx, deleteExampleReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExampleOverrides {
		fn(cmd, &deleteExampleReq)
	}

	return cmd
}

func newDeleteExampleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExampleReq supervisoragentsv1.DeleteExampleRequest

	cmd.Use = "delete-example NAME"
	cmd.Short = `*Beta* Delete an example from a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an example from a Supervisor Agent.

  Deletes an example from a Supervisor Agent.

  Arguments:
    NAME: The resource name of the example to delete. Format:
      supervisor-agents/{supervisor_agent_id}/examples/{example_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		deleteExampleReq.Name = &args[0]

		err = c.DeleteExample(ctx, deleteExampleReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteExampleModularOverrides {
		fn(cmd, &deleteExampleReq)
	}

	return cmd
}

// start delete-supervisor-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSupervisorAgentOverrides []func(
	*cobra.Command,
	*supervisoragents.DeleteSupervisorAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteSupervisorAgentModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.DeleteSupervisorAgentRequest,
)

func newDeleteSupervisorAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newDeleteSupervisorAgentLegacy, newDeleteSupervisorAgentModular)
}

func newDeleteSupervisorAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSupervisorAgentReq supervisoragents.DeleteSupervisorAgentRequest

	cmd.Use = "delete-supervisor-agent NAME"
	cmd.Short = `*Beta* Delete a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Supervisor Agent.

  Deletes a Supervisor Agent together with the resources created for it,
  including its tools, examples, serving endpoint and MLflow experiment.

  Arguments:
    NAME: The resource name of the Supervisor Agent. Format:
      supervisor-agents/{supervisor_agent_id}`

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

		deleteSupervisorAgentReq.Name = args[0]

		err = w.SupervisorAgents.DeleteSupervisorAgent(ctx, deleteSupervisorAgentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSupervisorAgentOverrides {
		fn(cmd, &deleteSupervisorAgentReq)
	}

	return cmd
}

func newDeleteSupervisorAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteSupervisorAgentReq supervisoragentsv1.DeleteSupervisorAgentRequest

	cmd.Use = "delete-supervisor-agent NAME"
	cmd.Short = `*Beta* Delete a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Supervisor Agent.

  Deletes a Supervisor Agent together with the resources created for it,
  including its tools, examples, serving endpoint and MLflow experiment.

  Arguments:
    NAME: The resource name of the Supervisor Agent. Format:
      supervisor-agents/{supervisor_agent_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		deleteSupervisorAgentReq.Name = &args[0]

		err = c.DeleteSupervisorAgent(ctx, deleteSupervisorAgentReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteSupervisorAgentModularOverrides {
		fn(cmd, &deleteSupervisorAgentReq)
	}

	return cmd
}

// start delete-tool command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteToolOverrides []func(
	*cobra.Command,
	*supervisoragents.DeleteToolRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteToolModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.DeleteToolRequest,
)

func newDeleteTool(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newDeleteToolLegacy, newDeleteToolModular)
}

func newDeleteToolLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteToolReq supervisoragents.DeleteToolRequest

	cmd.Use = "delete-tool NAME"
	cmd.Short = `*Beta* Delete a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Tool.

  Deletes a Tool.

  Arguments:
    NAME: The resource name of the Tool. Format:
      supervisor-agents/{supervisor_agent_id}/tools/{tool_id}`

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

		deleteToolReq.Name = args[0]

		err = w.SupervisorAgents.DeleteTool(ctx, deleteToolReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteToolOverrides {
		fn(cmd, &deleteToolReq)
	}

	return cmd
}

func newDeleteToolModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteToolReq supervisoragentsv1.DeleteToolRequest

	cmd.Use = "delete-tool NAME"
	cmd.Short = `*Beta* Delete a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Tool.

  Deletes a Tool.

  Arguments:
    NAME: The resource name of the Tool. Format:
      supervisor-agents/{supervisor_agent_id}/tools/{tool_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		deleteToolReq.Name = &args[0]

		err = c.DeleteTool(ctx, deleteToolReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteToolModularOverrides {
		fn(cmd, &deleteToolReq)
	}

	return cmd
}

// start get-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExampleOverrides []func(
	*cobra.Command,
	*supervisoragents.GetExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExampleModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.GetExampleRequest,
)

func newGetExample(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newGetExampleLegacy, newGetExampleModular)
}

func newGetExampleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getExampleReq supervisoragents.GetExampleRequest

	cmd.Use = "get-example NAME"
	cmd.Short = `*Beta* Get an example from a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an example from a Supervisor Agent.

  Gets an example from a Supervisor Agent.

  Arguments:
    NAME: The resource name of the example. Format:
      supervisor-agents/{supervisor_agent_id}/examples/{example_id}`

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

		getExampleReq.Name = args[0]

		response, err := w.SupervisorAgents.GetExample(ctx, getExampleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getExampleOverrides {
		fn(cmd, &getExampleReq)
	}

	return cmd
}

func newGetExampleModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getExampleReq supervisoragentsv1.GetExampleRequest

	cmd.Use = "get-example NAME"
	cmd.Short = `*Beta* Get an example from a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an example from a Supervisor Agent.

  Gets an example from a Supervisor Agent.

  Arguments:
    NAME: The resource name of the example. Format:
      supervisor-agents/{supervisor_agent_id}/examples/{example_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		getExampleReq.Name = &args[0]

		response, err := c.GetExample(ctx, getExampleReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getExampleModularOverrides {
		fn(cmd, &getExampleReq)
	}

	return cmd
}

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*supervisoragents.GetSupervisorAgentPermissionLevelsRequest,
)

func newGetPermissionLevels() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq supervisoragents.GetSupervisorAgentPermissionLevelsRequest

	cmd.Use = "get-permission-levels SUPERVISOR_AGENT_ID"
	cmd.Short = `*Beta* Get supervisor agent permission levels.`
	cmd.Long = `This command is in Beta and may change without notice.

Get supervisor agent permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    SUPERVISOR_AGENT_ID: The supervisor agent for which to get or manage permissions.`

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

		getPermissionLevelsReq.SupervisorAgentId = args[0]

		response, err := w.SupervisorAgents.GetPermissionLevels(ctx, getPermissionLevelsReq)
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
	*supervisoragents.GetSupervisorAgentPermissionsRequest,
)

func newGetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq supervisoragents.GetSupervisorAgentPermissionsRequest

	cmd.Use = "get-permissions SUPERVISOR_AGENT_ID"
	cmd.Short = `*Beta* Get supervisor agent permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Get supervisor agent permissions.

  Gets the permissions of a supervisor agent. Supervisor agents can inherit
  permissions from their root object.

  Arguments:
    SUPERVISOR_AGENT_ID: The supervisor agent for which to get or manage permissions.`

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

		getPermissionsReq.SupervisorAgentId = args[0]

		response, err := w.SupervisorAgents.GetPermissions(ctx, getPermissionsReq)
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

// start get-supervisor-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSupervisorAgentOverrides []func(
	*cobra.Command,
	*supervisoragents.GetSupervisorAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getSupervisorAgentModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.GetSupervisorAgentRequest,
)

func newGetSupervisorAgent(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newGetSupervisorAgentLegacy, newGetSupervisorAgentModular)
}

func newGetSupervisorAgentLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getSupervisorAgentReq supervisoragents.GetSupervisorAgentRequest

	cmd.Use = "get-supervisor-agent NAME"
	cmd.Short = `*Beta* Get a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Supervisor Agent.

  Gets a Supervisor Agent.

  Arguments:
    NAME: The resource name of the Supervisor Agent. Format:
      supervisor-agents/{supervisor_agent_id}`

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

		getSupervisorAgentReq.Name = args[0]

		response, err := w.SupervisorAgents.GetSupervisorAgent(ctx, getSupervisorAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSupervisorAgentOverrides {
		fn(cmd, &getSupervisorAgentReq)
	}

	return cmd
}

func newGetSupervisorAgentModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getSupervisorAgentReq supervisoragentsv1.GetSupervisorAgentRequest

	cmd.Use = "get-supervisor-agent NAME"
	cmd.Short = `*Beta* Get a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Supervisor Agent.

  Gets a Supervisor Agent.

  Arguments:
    NAME: The resource name of the Supervisor Agent. Format:
      supervisor-agents/{supervisor_agent_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		getSupervisorAgentReq.Name = &args[0]

		response, err := c.GetSupervisorAgent(ctx, getSupervisorAgentReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getSupervisorAgentModularOverrides {
		fn(cmd, &getSupervisorAgentReq)
	}

	return cmd
}

// start get-tool command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getToolOverrides []func(
	*cobra.Command,
	*supervisoragents.GetToolRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getToolModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.GetToolRequest,
)

func newGetTool(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newGetToolLegacy, newGetToolModular)
}

func newGetToolLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getToolReq supervisoragents.GetToolRequest

	cmd.Use = "get-tool NAME"
	cmd.Short = `*Beta* Get a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Tool.

  Gets a Tool.

  Arguments:
    NAME: The resource name of the Tool. Format:
      supervisor-agents/{supervisor_agent_id}/tools/{tool_id}`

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

		getToolReq.Name = args[0]

		response, err := w.SupervisorAgents.GetTool(ctx, getToolReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getToolOverrides {
		fn(cmd, &getToolReq)
	}

	return cmd
}

func newGetToolModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getToolReq supervisoragentsv1.GetToolRequest

	cmd.Use = "get-tool NAME"
	cmd.Short = `*Beta* Get a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Tool.

  Gets a Tool.

  Arguments:
    NAME: The resource name of the Tool. Format:
      supervisor-agents/{supervisor_agent_id}/tools/{tool_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		getToolReq.Name = &args[0]

		response, err := c.GetTool(ctx, getToolReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getToolModularOverrides {
		fn(cmd, &getToolReq)
	}

	return cmd
}

// start list-examples command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExamplesOverrides []func(
	*cobra.Command,
	*supervisoragents.ListExamplesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExamplesModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.ListExamplesRequest,
)

func newListExamples(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newListExamplesLegacy, newListExamplesModular)
}

func newListExamplesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listExamplesReq supervisoragents.ListExamplesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listExamplesLimit int

	cmd.Flags().IntVar(&listExamplesReq.PageSize, "page-size", listExamplesReq.PageSize, `The maximum number of examples to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExamplesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listExamplesReq.PageToken, "page-token", listExamplesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-examples PARENT"
	cmd.Short = `*Beta* List examples for a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

List examples for a Supervisor Agent.

  Lists examples under a Supervisor Agent.

  Arguments:
    PARENT: Parent resource to list from. Format:
      supervisor-agents/{supervisor_agent_id}`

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

		listExamplesReq.Parent = args[0]

		response := w.SupervisorAgents.ListExamples(ctx, listExamplesReq)
		if listExamplesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExamplesLimit)
		}
		if listExamplesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExamplesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExamplesOverrides {
		fn(cmd, &listExamplesReq)
	}

	return cmd
}

func newListExamplesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listExamplesReq supervisoragentsv1.ListExamplesRequest
	var listExamplesLimit int
	flags.PtrVar(cmd.Flags(), &listExamplesReq.PageSize, "page-size", `The maximum number of examples to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExamplesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listExamplesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-examples PARENT"
	cmd.Short = `*Beta* List examples for a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

List examples for a Supervisor Agent.

  Lists examples under a Supervisor Agent.

  Arguments:
    PARENT: Parent resource to list from. Format:
      supervisor-agents/{supervisor_agent_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		listExamplesReq.Parent = &args[0]

		if listExamplesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listExamplesLimit)
		}
		if listExamplesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listExamplesLimit)
		}
		items := c.ListExamplesIter(sdkgo.WithPaginationUserAgent(ctx), listExamplesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listExamplesModularOverrides {
		fn(cmd, &listExamplesReq)
	}

	return cmd
}

// start list-supervisor-agents command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSupervisorAgentsOverrides []func(
	*cobra.Command,
	*supervisoragents.ListSupervisorAgentsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listSupervisorAgentsModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.ListSupervisorAgentsRequest,
)

func newListSupervisorAgents(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newListSupervisorAgentsLegacy, newListSupervisorAgentsModular)
}

func newListSupervisorAgentsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listSupervisorAgentsReq supervisoragents.ListSupervisorAgentsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listSupervisorAgentsLimit int

	cmd.Flags().IntVar(&listSupervisorAgentsReq.PageSize, "page-size", listSupervisorAgentsReq.PageSize, `The maximum number of supervisor agents to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSupervisorAgentsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listSupervisorAgentsReq.PageToken, "page-token", listSupervisorAgentsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-supervisor-agents"
	cmd.Short = `*Beta* List Supervisor Agents.`
	cmd.Long = `This command is in Beta and may change without notice.

List Supervisor Agents.

  Lists the Supervisor Agents in the workspace that the caller has permission to
  view.`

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

		response := w.SupervisorAgents.ListSupervisorAgents(ctx, listSupervisorAgentsReq)
		if listSupervisorAgentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSupervisorAgentsLimit)
		}
		if listSupervisorAgentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSupervisorAgentsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSupervisorAgentsOverrides {
		fn(cmd, &listSupervisorAgentsReq)
	}

	return cmd
}

func newListSupervisorAgentsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listSupervisorAgentsReq supervisoragentsv1.ListSupervisorAgentsRequest
	var listSupervisorAgentsLimit int
	flags.PtrVar(cmd.Flags(), &listSupervisorAgentsReq.PageSize, "page-size", `The maximum number of supervisor agents to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listSupervisorAgentsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listSupervisorAgentsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-supervisor-agents"
	cmd.Short = `*Beta* List Supervisor Agents.`
	cmd.Long = `This command is in Beta and may change without notice.

List Supervisor Agents.

  Lists the Supervisor Agents in the workspace that the caller has permission to
  view.`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}

		if listSupervisorAgentsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listSupervisorAgentsLimit)
		}
		if listSupervisorAgentsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listSupervisorAgentsLimit)
		}
		items := c.ListSupervisorAgentsIter(sdkgo.WithPaginationUserAgent(ctx), listSupervisorAgentsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listSupervisorAgentsModularOverrides {
		fn(cmd, &listSupervisorAgentsReq)
	}

	return cmd
}

// start list-tools command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listToolsOverrides []func(
	*cobra.Command,
	*supervisoragents.ListToolsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listToolsModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.ListToolsRequest,
)

func newListTools(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "supervisor-agents", newListToolsLegacy, newListToolsModular)
}

func newListToolsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listToolsReq supervisoragents.ListToolsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listToolsLimit int

	cmd.Flags().IntVar(&listToolsReq.PageSize, "page-size", listToolsReq.PageSize, `The maximum number of tools to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listToolsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listToolsReq.PageToken, "page-token", listToolsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-tools PARENT"
	cmd.Short = `*Beta* List Tools.`
	cmd.Long = `This command is in Beta and may change without notice.

List Tools.

  Lists Tools under a Supervisor Agent.

  Arguments:
    PARENT: Parent resource to list from. Format:
      supervisor-agents/{supervisor_agent_id}`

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

		listToolsReq.Parent = args[0]

		response := w.SupervisorAgents.ListTools(ctx, listToolsReq)
		if listToolsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listToolsLimit)
		}
		if listToolsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listToolsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listToolsOverrides {
		fn(cmd, &listToolsReq)
	}

	return cmd
}

func newListToolsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listToolsReq supervisoragentsv1.ListToolsRequest
	var listToolsLimit int
	flags.PtrVar(cmd.Flags(), &listToolsReq.PageSize, "page-size", `The maximum number of tools to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listToolsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listToolsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-tools PARENT"
	cmd.Short = `*Beta* List Tools.`
	cmd.Long = `This command is in Beta and may change without notice.

List Tools.

  Lists Tools under a Supervisor Agent.

  Arguments:
    PARENT: Parent resource to list from. Format:
      supervisor-agents/{supervisor_agent_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, supervisoragentsv1.NewClient)
		if err != nil {
			return err
		}
		listToolsReq.Parent = &args[0]

		if listToolsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listToolsLimit)
		}
		if listToolsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listToolsLimit)
		}
		items := c.ListToolsIter(sdkgo.WithPaginationUserAgent(ctx), listToolsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listToolsModularOverrides {
		fn(cmd, &listToolsReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*supervisoragents.SupervisorAgentPermissionsRequest,
)

func newSetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq supervisoragents.SupervisorAgentPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions SUPERVISOR_AGENT_ID"
	cmd.Short = `*Beta* Set supervisor agent permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Set supervisor agent permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    SUPERVISOR_AGENT_ID: The supervisor agent for which to get or manage permissions.`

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
		setPermissionsReq.SupervisorAgentId = args[0]

		response, err := w.SupervisorAgents.SetPermissions(ctx, setPermissionsReq)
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

// start update-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExampleOverrides []func(
	*cobra.Command,
	*supervisoragents.UpdateExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExampleModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.UpdateExampleRequest,
)

func newUpdateExample() *cobra.Command {
	cmd := &cobra.Command{}

	var updateExampleReq supervisoragents.UpdateExampleRequest
	updateExampleReq.Example = supervisoragents.Example{}
	var updateExampleJson flags.JsonFlag

	cmd.Flags().Var(&updateExampleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateExampleReq.Example.Name, "name", updateExampleReq.Example.Name, `The resource name of the example.`)

	cmd.Use = "update-example NAME UPDATE_MASK QUESTION GUIDELINES"
	cmd.Short = `*Beta* Update an example in a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Update an example in a Supervisor Agent.

  Updates an example in a Supervisor Agent.

  Arguments:
    NAME: The resource name of the example to update. Format:
      supervisor-agents/{supervisor_agent_id}/examples/{example_id}
    UPDATE_MASK: Comma-delimited list of fields to update on the example. Allowed values:
      question, guidelines. Examples: - question - question,guidelines
    QUESTION: The sample question the example teaches the agent to answer.
    GUIDELINES: Guidelines for answering the question, such as which tool to use or how to
      cite sources.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'question', 'guidelines' in your JSON input")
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
			diags := updateExampleJson.Unmarshal(&updateExampleReq.Example)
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
		updateExampleReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateExampleReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateExampleReq.Example.Question = args[2]
		}
		if !cmd.Flags().Changed("json") {
			_, err = fmt.Sscan(args[3], &updateExampleReq.Example.Guidelines)
			if err != nil {
				return fmt.Errorf("invalid GUIDELINES: %s", args[3])
			}

		}

		response, err := w.SupervisorAgents.UpdateExample(ctx, updateExampleReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateExampleOverrides {
		fn(cmd, &updateExampleReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*supervisoragents.SupervisorAgentPermissionsRequest,
)

func newUpdatePermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq supervisoragents.SupervisorAgentPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions SUPERVISOR_AGENT_ID"
	cmd.Short = `*Beta* Update supervisor agent permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Update supervisor agent permissions.

  Updates the permissions on a supervisor agent. Supervisor agents can inherit
  permissions from their root object.

  Arguments:
    SUPERVISOR_AGENT_ID: The supervisor agent for which to get or manage permissions.`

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
		updatePermissionsReq.SupervisorAgentId = args[0]

		response, err := w.SupervisorAgents.UpdatePermissions(ctx, updatePermissionsReq)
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

// start update-supervisor-agent command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSupervisorAgentOverrides []func(
	*cobra.Command,
	*supervisoragents.UpdateSupervisorAgentRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateSupervisorAgentModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.UpdateSupervisorAgentRequest,
)

func newUpdateSupervisorAgent() *cobra.Command {
	cmd := &cobra.Command{}

	var updateSupervisorAgentReq supervisoragents.UpdateSupervisorAgentRequest
	updateSupervisorAgentReq.SupervisorAgent = supervisoragents.SupervisorAgent{}
	var updateSupervisorAgentJson flags.JsonFlag

	cmd.Flags().Var(&updateSupervisorAgentJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateSupervisorAgentReq.SupervisorAgent.Description, "description", updateSupervisorAgentReq.SupervisorAgent.Description, `A summary of what the agent does.`)
	cmd.Flags().StringVar(&updateSupervisorAgentReq.SupervisorAgent.Instructions, "instructions", updateSupervisorAgentReq.SupervisorAgent.Instructions, `Natural-language guidelines for how the supervisor should respond and how it should delegate requests to its tools and subagents.`)
	cmd.Flags().StringVar(&updateSupervisorAgentReq.SupervisorAgent.Name, "name", updateSupervisorAgentReq.SupervisorAgent.Name, `The resource name of the Supervisor Agent.`)

	cmd.Use = "update-supervisor-agent NAME UPDATE_MASK DISPLAY_NAME"
	cmd.Short = `*Beta* Update a Supervisor Agent.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a Supervisor Agent.

  Updates a Supervisor Agent. Only the fields listed in update_mask are
  changed. All other fields keep their current values.

  Arguments:
    NAME: The resource name of the Supervisor Agent. Format:
      supervisor-agents/{supervisor_agent_id} The server assigns the name when
      the agent is created.
    UPDATE_MASK: Comma-separated list of the fields to update. Supported values are
      display_name, description and instructions. The request fails if the
      mask is empty or names any other field.
    DISPLAY_NAME: The display name of the Supervisor Agent. It must be unique among the
      agents in the workspace. Creating an agent with a display name that is
      already in use fails with ALREADY_EXISTS.`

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
			diags := updateSupervisorAgentJson.Unmarshal(&updateSupervisorAgentReq.SupervisorAgent)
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
		updateSupervisorAgentReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateSupervisorAgentReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateSupervisorAgentReq.SupervisorAgent.DisplayName = args[2]
		}

		response, err := w.SupervisorAgents.UpdateSupervisorAgent(ctx, updateSupervisorAgentReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateSupervisorAgentOverrides {
		fn(cmd, &updateSupervisorAgentReq)
	}

	return cmd
}

// start update-tool command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateToolOverrides []func(
	*cobra.Command,
	*supervisoragents.UpdateToolRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateToolModularOverrides []func(
	*cobra.Command,
	*supervisoragentsv1.UpdateToolRequest,
)

func newUpdateTool() *cobra.Command {
	cmd := &cobra.Command{}

	var updateToolReq supervisoragents.UpdateToolRequest
	updateToolReq.Tool = supervisoragents.Tool{}
	var updateToolJson flags.JsonFlag

	cmd.Flags().Var(&updateToolJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: app
	cmd.Flags().StringVar(&updateToolReq.Tool.Description, "description", updateToolReq.Tool.Description, `A description of what the tool does.`)
	// TODO: complex arg: genie_space
	// TODO: complex arg: knowledge_assistant
	cmd.Flags().StringVar(&updateToolReq.Tool.Name, "name", updateToolReq.Tool.Name, `The resource name of the Tool.`)
	// TODO: complex arg: uc_connection
	// TODO: complex arg: uc_function
	// TODO: complex arg: volume

	cmd.Use = "update-tool NAME UPDATE_MASK TOOL_TYPE"
	cmd.Short = `*Beta* Update a Tool.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a Tool.

  Updates a Tool. Only the description field can be updated. To change
  immutable fields such as tool type, spec, or tool ID, delete the tool and
  recreate it.

  Arguments:
    NAME: The resource name of the Tool. Format:
      supervisor-agents/{supervisor_agent_id}/tools/{tool_id} The server builds
      the name from the parent agent and the tool ID.
    UPDATE_MASK: Comma-separated list of fields to update. The only supported value is
      description. The request fails if the mask is empty or names any other
      field.
    TOOL_TYPE: The type of tool to attach. It must match the spec field that is set in
      the same request: "genie_space", "knowledge_assistant", "uc_function",
      "uc_connection", "app", or "volume".`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'tool_type' in your JSON input")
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
			diags := updateToolJson.Unmarshal(&updateToolReq.Tool)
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
		updateToolReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateToolReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateToolReq.Tool.ToolType = args[2]
		}

		response, err := w.SupervisorAgents.UpdateTool(ctx, updateToolReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateToolOverrides {
		fn(cmd, &updateToolReq)
	}

	return cmd
}

// end service SupervisorAgents

// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package knowledge_assistants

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
	"github.com/databricks/databricks-sdk-go/service/knowledgeassistants"
	knowledgeassistantsv1 "github.com/databricks/sdk-go/knowledgeassistants/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "knowledge-assistants",
	Short:   `*Beta* Manage legacy Knowledge Assistants and related resources.`,
	GroupID: "agentbricks",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Manage legacy Knowledge Assistants and related resources.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newCreateExample(ctx))
	cmd.AddCommand(newCreateKnowledgeAssistant(ctx))
	cmd.AddCommand(newCreateKnowledgeSource(ctx))
	cmd.AddCommand(newDeleteExample(ctx))
	cmd.AddCommand(newDeleteKnowledgeAssistant(ctx))
	cmd.AddCommand(newDeleteKnowledgeSource(ctx))
	cmd.AddCommand(newGetExample(ctx))
	cmd.AddCommand(newGetKnowledgeAssistant(ctx))
	cmd.AddCommand(newGetKnowledgeSource(ctx))
	cmd.AddCommand(newGetPermissionLevels())
	cmd.AddCommand(newGetPermissions())
	cmd.AddCommand(newListExamples(ctx))
	cmd.AddCommand(newListKnowledgeAssistants(ctx))
	cmd.AddCommand(newListKnowledgeSources(ctx))
	cmd.AddCommand(newSetPermissions())
	cmd.AddCommand(newSyncKnowledgeSources(ctx))
	cmd.AddCommand(newUpdateExample())
	cmd.AddCommand(newUpdateKnowledgeAssistant())
	cmd.AddCommand(newUpdateKnowledgeSource())
	cmd.AddCommand(newUpdatePermissions())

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
	*knowledgeassistants.CreateExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createExampleModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.CreateExampleRequest,
)

func newCreateExample(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newCreateExampleLegacy, newCreateExampleModular)
}

func newCreateExampleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createExampleReq knowledgeassistants.CreateExampleRequest
	createExampleReq.Example = knowledgeassistants.Example{}
	var createExampleJson flags.JsonFlag

	cmd.Flags().Var(&createExampleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: guidelines
	cmd.Flags().StringVar(&createExampleReq.Example.Name, "name", createExampleReq.Example.Name, `The resource name of the example.`)

	cmd.Use = "create-example PARENT QUESTION"
	cmd.Short = `*Beta* Create an example for a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an example for a Knowledge Assistant.

  Creates an example for a Knowledge Assistant.

  Arguments:
    PARENT: Parent resource where this example will be created. Format:
      knowledge-assistants/{knowledge_assistant_id}
    QUESTION: The sample question the example teaches the assistant to answer.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'question' in your JSON input")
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

		response, err := w.KnowledgeAssistants.CreateExample(ctx, createExampleReq)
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

	var createExampleReq knowledgeassistantsv1.CreateExampleRequest
	createExampleReq.Example = &knowledgeassistantsv1.Example{}
	var createExampleJson flags.JsonFlag

	cmd.Flags().Var(&createExampleJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createExampleReq.Example.Name, "name", `The resource name of the example.`)

	cmd.Use = "create-example PARENT QUESTION"
	cmd.Short = `*Beta* Create an example for a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Create an example for a Knowledge Assistant.

  Creates an example for a Knowledge Assistant.

  Arguments:
    PARENT: Parent resource where this example will be created. Format:
      knowledge-assistants/{knowledge_assistant_id}
    QUESTION: The sample question the example teaches the assistant to answer.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'question' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createExampleJson, createExampleReq.Example, &climodMapping, "knowledgeassistants/v1.Example")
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

// start create-knowledge-assistant command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createKnowledgeAssistantOverrides []func(
	*cobra.Command,
	*knowledgeassistants.CreateKnowledgeAssistantRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createKnowledgeAssistantModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.CreateKnowledgeAssistantRequest,
)

func newCreateKnowledgeAssistant(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newCreateKnowledgeAssistantLegacy, newCreateKnowledgeAssistantModular)
}

func newCreateKnowledgeAssistantLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createKnowledgeAssistantReq knowledgeassistants.CreateKnowledgeAssistantRequest
	createKnowledgeAssistantReq.KnowledgeAssistant = knowledgeassistants.KnowledgeAssistant{}
	var createKnowledgeAssistantJson flags.JsonFlag

	cmd.Flags().Var(&createKnowledgeAssistantJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createKnowledgeAssistantReq.KnowledgeAssistant.Instructions, "instructions", createKnowledgeAssistantReq.KnowledgeAssistant.Instructions, `Additional global instructions on how the agent should generate answers.`)
	cmd.Flags().StringVar(&createKnowledgeAssistantReq.KnowledgeAssistant.Name, "name", createKnowledgeAssistantReq.KnowledgeAssistant.Name, `The resource name of the Knowledge Assistant.`)

	cmd.Use = "create-knowledge-assistant DISPLAY_NAME DESCRIPTION"
	cmd.Short = `*Beta* Create a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Knowledge Assistant.

  Creates a Knowledge Assistant.

  Arguments:
    DISPLAY_NAME: The display name of the Knowledge Assistant, unique at workspace level.
      Required when creating a Knowledge Assistant. When updating a Knowledge
      Assistant, optional unless included in update_mask.
    DESCRIPTION: Description of what this agent can do (user-facing). Required when
      creating a Knowledge Assistant. When updating a Knowledge Assistant,
      optional unless included in update_mask.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name', 'description' in your JSON input")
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
			diags := createKnowledgeAssistantJson.Unmarshal(&createKnowledgeAssistantReq.KnowledgeAssistant)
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
			createKnowledgeAssistantReq.KnowledgeAssistant.DisplayName = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createKnowledgeAssistantReq.KnowledgeAssistant.Description = args[1]
		}

		response, err := w.KnowledgeAssistants.CreateKnowledgeAssistant(ctx, createKnowledgeAssistantReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createKnowledgeAssistantOverrides {
		fn(cmd, &createKnowledgeAssistantReq)
	}

	return cmd
}

func newCreateKnowledgeAssistantModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createKnowledgeAssistantReq knowledgeassistantsv1.CreateKnowledgeAssistantRequest
	createKnowledgeAssistantReq.KnowledgeAssistant = &knowledgeassistantsv1.KnowledgeAssistant{}
	var createKnowledgeAssistantJson flags.JsonFlag

	cmd.Flags().Var(&createKnowledgeAssistantJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createKnowledgeAssistantReq.KnowledgeAssistant.Instructions, "instructions", `Additional global instructions on how the agent should generate answers.`)
	flags.PtrVar(cmd.Flags(), &createKnowledgeAssistantReq.KnowledgeAssistant.Name, "name", `The resource name of the Knowledge Assistant.`)

	cmd.Use = "create-knowledge-assistant DISPLAY_NAME DESCRIPTION"
	cmd.Short = `*Beta* Create a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Knowledge Assistant.

  Creates a Knowledge Assistant.

  Arguments:
    DISPLAY_NAME: The display name of the Knowledge Assistant, unique at workspace level.
      Required when creating a Knowledge Assistant. When updating a Knowledge
      Assistant, optional unless included in update_mask.
    DESCRIPTION: Description of what this agent can do (user-facing). Required when
      creating a Knowledge Assistant. When updating a Knowledge Assistant,
      optional unless included in update_mask.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'display_name', 'description' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createKnowledgeAssistantJson, createKnowledgeAssistantReq.KnowledgeAssistant, &climodMapping, "knowledgeassistants/v1.KnowledgeAssistant")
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
			createKnowledgeAssistantReq.KnowledgeAssistant.DisplayName = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createKnowledgeAssistantReq.KnowledgeAssistant.Description = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createKnowledgeAssistantReq.KnowledgeAssistant.Description == nil {
			createKnowledgeAssistantReq.KnowledgeAssistant.Description = new(string)
		}
		if createKnowledgeAssistantReq.KnowledgeAssistant.DisplayName == nil {
			createKnowledgeAssistantReq.KnowledgeAssistant.DisplayName = new(string)
		}

		response, err := c.CreateKnowledgeAssistant(ctx, createKnowledgeAssistantReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createKnowledgeAssistantModularOverrides {
		fn(cmd, &createKnowledgeAssistantReq)
	}

	return cmd
}

// start create-knowledge-source command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createKnowledgeSourceOverrides []func(
	*cobra.Command,
	*knowledgeassistants.CreateKnowledgeSourceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createKnowledgeSourceModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.CreateKnowledgeSourceRequest,
)

func newCreateKnowledgeSource(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newCreateKnowledgeSourceLegacy, newCreateKnowledgeSourceModular)
}

func newCreateKnowledgeSourceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createKnowledgeSourceReq knowledgeassistants.CreateKnowledgeSourceRequest
	createKnowledgeSourceReq.KnowledgeSource = knowledgeassistants.KnowledgeSource{}
	var createKnowledgeSourceJson flags.JsonFlag

	cmd.Flags().Var(&createKnowledgeSourceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: file_table
	// TODO: complex arg: files
	// TODO: complex arg: index
	cmd.Flags().StringVar(&createKnowledgeSourceReq.KnowledgeSource.Name, "name", createKnowledgeSourceReq.KnowledgeSource.Name, `Full resource name: knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}.`)

	cmd.Use = "create-knowledge-source PARENT DISPLAY_NAME DESCRIPTION SOURCE_TYPE"
	cmd.Short = `*Beta* Create a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Knowledge Source.

  Creates a Knowledge Source under a Knowledge Assistant. Set source_type and
  the matching spec field in the same request.

  Arguments:
    PARENT: Parent resource where this source will be created. Format:
      knowledge-assistants/{knowledge_assistant_id}
    DISPLAY_NAME: Human-readable display name of the knowledge source. Required when
      creating a Knowledge Source. When updating a Knowledge Source, optional
      unless included in update_mask.
    DESCRIPTION: Description of the knowledge source. Required when creating a Knowledge
      Source. When updating a Knowledge Source, optional unless included in
      update_mask.
    SOURCE_TYPE: The type of the source: "index", "files", or "file_table". It must match
      the spec field that is set in the same request. Required when creating a
      Knowledge Source. When updating a Knowledge Source, this field is ignored.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'display_name', 'description', 'source_type' in your JSON input")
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
			diags := createKnowledgeSourceJson.Unmarshal(&createKnowledgeSourceReq.KnowledgeSource)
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
		createKnowledgeSourceReq.Parent = args[0]
		if !cmd.Flags().Changed("json") {
			createKnowledgeSourceReq.KnowledgeSource.DisplayName = args[1]
		}
		if !cmd.Flags().Changed("json") {
			createKnowledgeSourceReq.KnowledgeSource.Description = args[2]
		}
		if !cmd.Flags().Changed("json") {
			createKnowledgeSourceReq.KnowledgeSource.SourceType = args[3]
		}

		response, err := w.KnowledgeAssistants.CreateKnowledgeSource(ctx, createKnowledgeSourceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createKnowledgeSourceOverrides {
		fn(cmd, &createKnowledgeSourceReq)
	}

	return cmd
}

func newCreateKnowledgeSourceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createKnowledgeSourceReq knowledgeassistantsv1.CreateKnowledgeSourceRequest
	createKnowledgeSourceReq.KnowledgeSource = &knowledgeassistantsv1.KnowledgeSource{}
	var createKnowledgeSourceJson flags.JsonFlag

	cmd.Flags().Var(&createKnowledgeSourceJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createKnowledgeSourceReq.KnowledgeSource.Name, "name", `Full resource name: knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}.`)

	cmd.Use = "create-knowledge-source PARENT DISPLAY_NAME DESCRIPTION SOURCE_TYPE"
	cmd.Short = `*Beta* Create a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Create a Knowledge Source.

  Creates a Knowledge Source under a Knowledge Assistant. Set source_type and
  the matching spec field in the same request.

  Arguments:
    PARENT: Parent resource where this source will be created. Format:
      knowledge-assistants/{knowledge_assistant_id}
    DISPLAY_NAME: Human-readable display name of the knowledge source. Required when
      creating a Knowledge Source. When updating a Knowledge Source, optional
      unless included in update_mask.
    DESCRIPTION: Description of the knowledge source. Required when creating a Knowledge
      Source. When updating a Knowledge Source, optional unless included in
      update_mask.
    SOURCE_TYPE: The type of the source: "index", "files", or "file_table". It must match
      the spec field that is set in the same request. Required when creating a
      Knowledge Source. When updating a Knowledge Source, this field is ignored.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(1)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only PARENT as positional arguments. Provide 'display_name', 'description', 'source_type' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createKnowledgeSourceJson, createKnowledgeSourceReq.KnowledgeSource, &climodMapping, "knowledgeassistants/v1.KnowledgeSource")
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
		createKnowledgeSourceReq.Parent = &args[0]
		if !cmd.Flags().Changed("json") {
			createKnowledgeSourceReq.KnowledgeSource.DisplayName = &args[1]
		}
		if !cmd.Flags().Changed("json") {
			createKnowledgeSourceReq.KnowledgeSource.Description = &args[2]
		}
		if !cmd.Flags().Changed("json") {
			createKnowledgeSourceReq.KnowledgeSource.SourceType = &args[3]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createKnowledgeSourceReq.KnowledgeSource.Description == nil {
			createKnowledgeSourceReq.KnowledgeSource.Description = new(string)
		}
		if createKnowledgeSourceReq.KnowledgeSource.DisplayName == nil {
			createKnowledgeSourceReq.KnowledgeSource.DisplayName = new(string)
		}
		if createKnowledgeSourceReq.KnowledgeSource.SourceType == nil {
			createKnowledgeSourceReq.KnowledgeSource.SourceType = new(string)
		}

		response, err := c.CreateKnowledgeSource(ctx, createKnowledgeSourceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createKnowledgeSourceModularOverrides {
		fn(cmd, &createKnowledgeSourceReq)
	}

	return cmd
}

// start delete-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExampleOverrides []func(
	*cobra.Command,
	*knowledgeassistants.DeleteExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteExampleModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.DeleteExampleRequest,
)

func newDeleteExample(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newDeleteExampleLegacy, newDeleteExampleModular)
}

func newDeleteExampleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteExampleReq knowledgeassistants.DeleteExampleRequest

	cmd.Use = "delete-example NAME"
	cmd.Short = `*Beta* Delete an example from a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an example from a Knowledge Assistant.

  Deletes an example from a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the example to delete. Format:
      knowledge-assistants/{knowledge_assistant_id}/examples/{example_id}`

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

		err = w.KnowledgeAssistants.DeleteExample(ctx, deleteExampleReq)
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

	var deleteExampleReq knowledgeassistantsv1.DeleteExampleRequest

	cmd.Use = "delete-example NAME"
	cmd.Short = `*Beta* Delete an example from a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete an example from a Knowledge Assistant.

  Deletes an example from a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the example to delete. Format:
      knowledge-assistants/{knowledge_assistant_id}/examples/{example_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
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

// start delete-knowledge-assistant command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteKnowledgeAssistantOverrides []func(
	*cobra.Command,
	*knowledgeassistants.DeleteKnowledgeAssistantRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteKnowledgeAssistantModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.DeleteKnowledgeAssistantRequest,
)

func newDeleteKnowledgeAssistant(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newDeleteKnowledgeAssistantLegacy, newDeleteKnowledgeAssistantModular)
}

func newDeleteKnowledgeAssistantLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteKnowledgeAssistantReq knowledgeassistants.DeleteKnowledgeAssistantRequest

	cmd.Use = "delete-knowledge-assistant NAME"
	cmd.Short = `*Beta* Delete a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Knowledge Assistant.

  Deletes a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the knowledge assistant to be deleted. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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

		deleteKnowledgeAssistantReq.Name = args[0]

		err = w.KnowledgeAssistants.DeleteKnowledgeAssistant(ctx, deleteKnowledgeAssistantReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteKnowledgeAssistantOverrides {
		fn(cmd, &deleteKnowledgeAssistantReq)
	}

	return cmd
}

func newDeleteKnowledgeAssistantModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteKnowledgeAssistantReq knowledgeassistantsv1.DeleteKnowledgeAssistantRequest

	cmd.Use = "delete-knowledge-assistant NAME"
	cmd.Short = `*Beta* Delete a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Knowledge Assistant.

  Deletes a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the knowledge assistant to be deleted. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		deleteKnowledgeAssistantReq.Name = &args[0]

		err = c.DeleteKnowledgeAssistant(ctx, deleteKnowledgeAssistantReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteKnowledgeAssistantModularOverrides {
		fn(cmd, &deleteKnowledgeAssistantReq)
	}

	return cmd
}

// start delete-knowledge-source command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteKnowledgeSourceOverrides []func(
	*cobra.Command,
	*knowledgeassistants.DeleteKnowledgeSourceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteKnowledgeSourceModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.DeleteKnowledgeSourceRequest,
)

func newDeleteKnowledgeSource(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newDeleteKnowledgeSourceLegacy, newDeleteKnowledgeSourceModular)
}

func newDeleteKnowledgeSourceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteKnowledgeSourceReq knowledgeassistants.DeleteKnowledgeSourceRequest

	cmd.Use = "delete-knowledge-source NAME"
	cmd.Short = `*Beta* Delete a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Knowledge Source.

  Deletes a Knowledge Source.

  Arguments:
    NAME: The resource name of the Knowledge Source to delete. Format:
      knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}`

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

		deleteKnowledgeSourceReq.Name = args[0]

		err = w.KnowledgeAssistants.DeleteKnowledgeSource(ctx, deleteKnowledgeSourceReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteKnowledgeSourceOverrides {
		fn(cmd, &deleteKnowledgeSourceReq)
	}

	return cmd
}

func newDeleteKnowledgeSourceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteKnowledgeSourceReq knowledgeassistantsv1.DeleteKnowledgeSourceRequest

	cmd.Use = "delete-knowledge-source NAME"
	cmd.Short = `*Beta* Delete a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Delete a Knowledge Source.

  Deletes a Knowledge Source.

  Arguments:
    NAME: The resource name of the Knowledge Source to delete. Format:
      knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		deleteKnowledgeSourceReq.Name = &args[0]

		err = c.DeleteKnowledgeSource(ctx, deleteKnowledgeSourceReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteKnowledgeSourceModularOverrides {
		fn(cmd, &deleteKnowledgeSourceReq)
	}

	return cmd
}

// start get-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExampleOverrides []func(
	*cobra.Command,
	*knowledgeassistants.GetExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getExampleModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.GetExampleRequest,
)

func newGetExample(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newGetExampleLegacy, newGetExampleModular)
}

func newGetExampleLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getExampleReq knowledgeassistants.GetExampleRequest

	cmd.Use = "get-example NAME"
	cmd.Short = `*Beta* Get an example from a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an example from a Knowledge Assistant.

  Gets an example from a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the example. Format:
      knowledge-assistants/{knowledge_assistant_id}/examples/{example_id}`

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

		response, err := w.KnowledgeAssistants.GetExample(ctx, getExampleReq)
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

	var getExampleReq knowledgeassistantsv1.GetExampleRequest

	cmd.Use = "get-example NAME"
	cmd.Short = `*Beta* Get an example from a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Get an example from a Knowledge Assistant.

  Gets an example from a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the example. Format:
      knowledge-assistants/{knowledge_assistant_id}/examples/{example_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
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

// start get-knowledge-assistant command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getKnowledgeAssistantOverrides []func(
	*cobra.Command,
	*knowledgeassistants.GetKnowledgeAssistantRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getKnowledgeAssistantModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.GetKnowledgeAssistantRequest,
)

func newGetKnowledgeAssistant(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newGetKnowledgeAssistantLegacy, newGetKnowledgeAssistantModular)
}

func newGetKnowledgeAssistantLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getKnowledgeAssistantReq knowledgeassistants.GetKnowledgeAssistantRequest

	cmd.Use = "get-knowledge-assistant NAME"
	cmd.Short = `*Beta* Get a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Knowledge Assistant.

  Gets a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the knowledge assistant. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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

		getKnowledgeAssistantReq.Name = args[0]

		response, err := w.KnowledgeAssistants.GetKnowledgeAssistant(ctx, getKnowledgeAssistantReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getKnowledgeAssistantOverrides {
		fn(cmd, &getKnowledgeAssistantReq)
	}

	return cmd
}

func newGetKnowledgeAssistantModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getKnowledgeAssistantReq knowledgeassistantsv1.GetKnowledgeAssistantRequest

	cmd.Use = "get-knowledge-assistant NAME"
	cmd.Short = `*Beta* Get a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Knowledge Assistant.

  Gets a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the knowledge assistant. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		getKnowledgeAssistantReq.Name = &args[0]

		response, err := c.GetKnowledgeAssistant(ctx, getKnowledgeAssistantReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getKnowledgeAssistantModularOverrides {
		fn(cmd, &getKnowledgeAssistantReq)
	}

	return cmd
}

// start get-knowledge-source command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getKnowledgeSourceOverrides []func(
	*cobra.Command,
	*knowledgeassistants.GetKnowledgeSourceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getKnowledgeSourceModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.GetKnowledgeSourceRequest,
)

func newGetKnowledgeSource(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newGetKnowledgeSourceLegacy, newGetKnowledgeSourceModular)
}

func newGetKnowledgeSourceLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getKnowledgeSourceReq knowledgeassistants.GetKnowledgeSourceRequest

	cmd.Use = "get-knowledge-source NAME"
	cmd.Short = `*Beta* Get a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Knowledge Source.

  Gets a Knowledge Source.

  Arguments:
    NAME: The resource name of the Knowledge Source. Format:
      knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}`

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

		getKnowledgeSourceReq.Name = args[0]

		response, err := w.KnowledgeAssistants.GetKnowledgeSource(ctx, getKnowledgeSourceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getKnowledgeSourceOverrides {
		fn(cmd, &getKnowledgeSourceReq)
	}

	return cmd
}

func newGetKnowledgeSourceModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getKnowledgeSourceReq knowledgeassistantsv1.GetKnowledgeSourceRequest

	cmd.Use = "get-knowledge-source NAME"
	cmd.Short = `*Beta* Get a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Get a Knowledge Source.

  Gets a Knowledge Source.

  Arguments:
    NAME: The resource name of the Knowledge Source. Format:
      knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		getKnowledgeSourceReq.Name = &args[0]

		response, err := c.GetKnowledgeSource(ctx, getKnowledgeSourceReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getKnowledgeSourceModularOverrides {
		fn(cmd, &getKnowledgeSourceReq)
	}

	return cmd
}

// start get-permission-levels command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getPermissionLevelsOverrides []func(
	*cobra.Command,
	*knowledgeassistants.GetKnowledgeAssistantPermissionLevelsRequest,
)

func newGetPermissionLevels() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionLevelsReq knowledgeassistants.GetKnowledgeAssistantPermissionLevelsRequest

	cmd.Use = "get-permission-levels KNOWLEDGE_ASSISTANT_ID"
	cmd.Short = `*Beta* Get knowledge assistant permission levels.`
	cmd.Long = `This command is in Beta and may change without notice.

Get knowledge assistant permission levels.

  Gets the permission levels that a user can have on an object.

  Arguments:
    KNOWLEDGE_ASSISTANT_ID: The knowledge assistant for which to get or manage permissions.`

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

		getPermissionLevelsReq.KnowledgeAssistantId = args[0]

		response, err := w.KnowledgeAssistants.GetPermissionLevels(ctx, getPermissionLevelsReq)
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
	*knowledgeassistants.GetKnowledgeAssistantPermissionsRequest,
)

func newGetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var getPermissionsReq knowledgeassistants.GetKnowledgeAssistantPermissionsRequest

	cmd.Use = "get-permissions KNOWLEDGE_ASSISTANT_ID"
	cmd.Short = `*Beta* Get knowledge assistant permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Get knowledge assistant permissions.

  Gets the permissions of a knowledge assistant. Knowledge assistants can
  inherit permissions from their root object.

  Arguments:
    KNOWLEDGE_ASSISTANT_ID: The knowledge assistant for which to get or manage permissions.`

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

		getPermissionsReq.KnowledgeAssistantId = args[0]

		response, err := w.KnowledgeAssistants.GetPermissions(ctx, getPermissionsReq)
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

// start list-examples command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExamplesOverrides []func(
	*cobra.Command,
	*knowledgeassistants.ListExamplesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listExamplesModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.ListExamplesRequest,
)

func newListExamples(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newListExamplesLegacy, newListExamplesModular)
}

func newListExamplesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listExamplesReq knowledgeassistants.ListExamplesRequest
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
	cmd.Short = `*Beta* List examples for a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

List examples for a Knowledge Assistant.

  Lists examples under a Knowledge Assistant.

  Arguments:
    PARENT: Parent resource to list from. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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

		response := w.KnowledgeAssistants.ListExamples(ctx, listExamplesReq)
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

	var listExamplesReq knowledgeassistantsv1.ListExamplesRequest
	var listExamplesLimit int
	flags.PtrVar(cmd.Flags(), &listExamplesReq.PageSize, "page-size", `The maximum number of examples to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listExamplesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listExamplesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-examples PARENT"
	cmd.Short = `*Beta* List examples for a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

List examples for a Knowledge Assistant.

  Lists examples under a Knowledge Assistant.

  Arguments:
    PARENT: Parent resource to list from. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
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

// start list-knowledge-assistants command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listKnowledgeAssistantsOverrides []func(
	*cobra.Command,
	*knowledgeassistants.ListKnowledgeAssistantsRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listKnowledgeAssistantsModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.ListKnowledgeAssistantsRequest,
)

func newListKnowledgeAssistants(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newListKnowledgeAssistantsLegacy, newListKnowledgeAssistantsModular)
}

func newListKnowledgeAssistantsLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listKnowledgeAssistantsReq knowledgeassistants.ListKnowledgeAssistantsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listKnowledgeAssistantsLimit int

	cmd.Flags().IntVar(&listKnowledgeAssistantsReq.PageSize, "page-size", listKnowledgeAssistantsReq.PageSize, `The maximum number of knowledge assistants to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listKnowledgeAssistantsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listKnowledgeAssistantsReq.PageToken, "page-token", listKnowledgeAssistantsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-knowledge-assistants"
	cmd.Short = `*Beta* List Knowledge Assistants.`
	cmd.Long = `This command is in Beta and may change without notice.

List Knowledge Assistants.

  List Knowledge Assistants`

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

		response := w.KnowledgeAssistants.ListKnowledgeAssistants(ctx, listKnowledgeAssistantsReq)
		if listKnowledgeAssistantsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listKnowledgeAssistantsLimit)
		}
		if listKnowledgeAssistantsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listKnowledgeAssistantsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listKnowledgeAssistantsOverrides {
		fn(cmd, &listKnowledgeAssistantsReq)
	}

	return cmd
}

func newListKnowledgeAssistantsModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listKnowledgeAssistantsReq knowledgeassistantsv1.ListKnowledgeAssistantsRequest
	var listKnowledgeAssistantsLimit int
	flags.PtrVar(cmd.Flags(), &listKnowledgeAssistantsReq.PageSize, "page-size", `The maximum number of knowledge assistants to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listKnowledgeAssistantsLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listKnowledgeAssistantsReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-knowledge-assistants"
	cmd.Short = `*Beta* List Knowledge Assistants.`
	cmd.Long = `This command is in Beta and may change without notice.

List Knowledge Assistants.

  List Knowledge Assistants`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}

		if listKnowledgeAssistantsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listKnowledgeAssistantsLimit)
		}
		if listKnowledgeAssistantsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listKnowledgeAssistantsLimit)
		}
		items := c.ListKnowledgeAssistantsIter(sdkgo.WithPaginationUserAgent(ctx), listKnowledgeAssistantsReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listKnowledgeAssistantsModularOverrides {
		fn(cmd, &listKnowledgeAssistantsReq)
	}

	return cmd
}

// start list-knowledge-sources command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listKnowledgeSourcesOverrides []func(
	*cobra.Command,
	*knowledgeassistants.ListKnowledgeSourcesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listKnowledgeSourcesModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.ListKnowledgeSourcesRequest,
)

func newListKnowledgeSources(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newListKnowledgeSourcesLegacy, newListKnowledgeSourcesModular)
}

func newListKnowledgeSourcesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var listKnowledgeSourcesReq knowledgeassistants.ListKnowledgeSourcesRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listKnowledgeSourcesLimit int

	cmd.Flags().IntVar(&listKnowledgeSourcesReq.PageSize, "page-size", listKnowledgeSourcesReq.PageSize, `The maximum number of knowledge sources to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listKnowledgeSourcesLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listKnowledgeSourcesReq.PageToken, "page-token", listKnowledgeSourcesReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-knowledge-sources PARENT"
	cmd.Short = `*Beta* List Knowledge Sources.`
	cmd.Long = `This command is in Beta and may change without notice.

List Knowledge Sources.

  Lists Knowledge Sources under a Knowledge Assistant.

  Arguments:
    PARENT: Parent resource to list from. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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

		listKnowledgeSourcesReq.Parent = args[0]

		response := w.KnowledgeAssistants.ListKnowledgeSources(ctx, listKnowledgeSourcesReq)
		if listKnowledgeSourcesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listKnowledgeSourcesLimit)
		}
		if listKnowledgeSourcesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listKnowledgeSourcesLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listKnowledgeSourcesOverrides {
		fn(cmd, &listKnowledgeSourcesReq)
	}

	return cmd
}

func newListKnowledgeSourcesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var listKnowledgeSourcesReq knowledgeassistantsv1.ListKnowledgeSourcesRequest
	var listKnowledgeSourcesLimit int
	flags.PtrVar(cmd.Flags(), &listKnowledgeSourcesReq.PageSize, "page-size", `The maximum number of knowledge sources to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listKnowledgeSourcesLimit, "limit", 0, `Maximum number of results to return.`)
	flags.PtrVar(cmd.Flags(), &listKnowledgeSourcesReq.PageToken, "page-token", `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-knowledge-sources PARENT"
	cmd.Short = `*Beta* List Knowledge Sources.`
	cmd.Long = `This command is in Beta and may change without notice.

List Knowledge Sources.

  Lists Knowledge Sources under a Knowledge Assistant.

  Arguments:
    PARENT: Parent resource to list from. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		listKnowledgeSourcesReq.Parent = &args[0]

		if listKnowledgeSourcesLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listKnowledgeSourcesLimit)
		}
		if listKnowledgeSourcesLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listKnowledgeSourcesLimit)
		}
		items := c.ListKnowledgeSourcesIter(sdkgo.WithPaginationUserAgent(ctx), listKnowledgeSourcesReq)
		return cmdio.RenderSeq(cmdio.WithSortedKeys(ctx), items)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listKnowledgeSourcesModularOverrides {
		fn(cmd, &listKnowledgeSourcesReq)
	}

	return cmd
}

// start set-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var setPermissionsOverrides []func(
	*cobra.Command,
	*knowledgeassistants.KnowledgeAssistantPermissionsRequest,
)

func newSetPermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var setPermissionsReq knowledgeassistants.KnowledgeAssistantPermissionsRequest
	var setPermissionsJson flags.JsonFlag

	cmd.Flags().Var(&setPermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "set-permissions KNOWLEDGE_ASSISTANT_ID"
	cmd.Short = `*Beta* Set knowledge assistant permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Set knowledge assistant permissions.

  Sets permissions on an object, replacing existing permissions if they exist.
  Deletes all direct permissions if none are specified. Objects can inherit
  permissions from their root object.

  Arguments:
    KNOWLEDGE_ASSISTANT_ID: The knowledge assistant for which to get or manage permissions.`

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
		setPermissionsReq.KnowledgeAssistantId = args[0]

		response, err := w.KnowledgeAssistants.SetPermissions(ctx, setPermissionsReq)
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

// start sync-knowledge-sources command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var syncKnowledgeSourcesOverrides []func(
	*cobra.Command,
	*knowledgeassistants.SyncKnowledgeSourcesRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var syncKnowledgeSourcesModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.SyncKnowledgeSourcesRequest,
)

func newSyncKnowledgeSources(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "knowledge-assistants", newSyncKnowledgeSourcesLegacy, newSyncKnowledgeSourcesModular)
}

func newSyncKnowledgeSourcesLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var syncKnowledgeSourcesReq knowledgeassistants.SyncKnowledgeSourcesRequest

	cmd.Use = "sync-knowledge-sources NAME"
	cmd.Short = `*Beta* Syncs all Knowledge Sources for a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Syncs all Knowledge Sources for a Knowledge Assistant.

  Re-runs ingestion for the file-based Knowledge Sources of a Knowledge
  Assistant (sources with source_type "files" or "file_table"). Index sources do
  not require a sync.

  Arguments:
    NAME: The resource name of the Knowledge Assistant. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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

		syncKnowledgeSourcesReq.Name = args[0]

		err = w.KnowledgeAssistants.SyncKnowledgeSources(ctx, syncKnowledgeSourcesReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range syncKnowledgeSourcesOverrides {
		fn(cmd, &syncKnowledgeSourcesReq)
	}

	return cmd
}

func newSyncKnowledgeSourcesModular() *cobra.Command {
	cmd := &cobra.Command{}

	var syncKnowledgeSourcesReq knowledgeassistantsv1.SyncKnowledgeSourcesRequest

	cmd.Use = "sync-knowledge-sources NAME"
	cmd.Short = `*Beta* Syncs all Knowledge Sources for a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Syncs all Knowledge Sources for a Knowledge Assistant.

  Re-runs ingestion for the file-based Knowledge Sources of a Knowledge
  Assistant (sources with source_type "files" or "file_table"). Index sources do
  not require a sync.

  Arguments:
    NAME: The resource name of the Knowledge Assistant. Format:
      knowledge-assistants/{knowledge_assistant_id}`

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
		c, err := sdkgo.NewClient(ctx, w.Config, knowledgeassistantsv1.NewClient)
		if err != nil {
			return err
		}
		syncKnowledgeSourcesReq.Name = &args[0]

		err = c.SyncKnowledgeSources(ctx, syncKnowledgeSourcesReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range syncKnowledgeSourcesModularOverrides {
		fn(cmd, &syncKnowledgeSourcesReq)
	}

	return cmd
}

// start update-example command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExampleOverrides []func(
	*cobra.Command,
	*knowledgeassistants.UpdateExampleRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateExampleModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.UpdateExampleRequest,
)

func newUpdateExample() *cobra.Command {
	cmd := &cobra.Command{}

	var updateExampleReq knowledgeassistants.UpdateExampleRequest
	updateExampleReq.Example = knowledgeassistants.Example{}
	var updateExampleJson flags.JsonFlag

	cmd.Flags().Var(&updateExampleJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: guidelines
	cmd.Flags().StringVar(&updateExampleReq.Example.Name, "name", updateExampleReq.Example.Name, `The resource name of the example.`)

	cmd.Use = "update-example NAME UPDATE_MASK QUESTION"
	cmd.Short = `*Beta* Update an example in a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Update an example in a Knowledge Assistant.

  Updates an example in a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the example to update. Format:
      knowledge-assistants/{knowledge_assistant_id}/examples/{example_id}
    UPDATE_MASK: Comma-delimited list of fields to update on the example. Allowed values:
      question, guidelines. Examples: - question - question,guidelines
    QUESTION: The sample question the example teaches the assistant to answer.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'question' in your JSON input")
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

		response, err := w.KnowledgeAssistants.UpdateExample(ctx, updateExampleReq)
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

// start update-knowledge-assistant command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateKnowledgeAssistantOverrides []func(
	*cobra.Command,
	*knowledgeassistants.UpdateKnowledgeAssistantRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateKnowledgeAssistantModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.UpdateKnowledgeAssistantRequest,
)

func newUpdateKnowledgeAssistant() *cobra.Command {
	cmd := &cobra.Command{}

	var updateKnowledgeAssistantReq knowledgeassistants.UpdateKnowledgeAssistantRequest
	updateKnowledgeAssistantReq.KnowledgeAssistant = knowledgeassistants.KnowledgeAssistant{}
	var updateKnowledgeAssistantJson flags.JsonFlag

	cmd.Flags().Var(&updateKnowledgeAssistantJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&updateKnowledgeAssistantReq.KnowledgeAssistant.Instructions, "instructions", updateKnowledgeAssistantReq.KnowledgeAssistant.Instructions, `Additional global instructions on how the agent should generate answers.`)
	cmd.Flags().StringVar(&updateKnowledgeAssistantReq.KnowledgeAssistant.Name, "name", updateKnowledgeAssistantReq.KnowledgeAssistant.Name, `The resource name of the Knowledge Assistant.`)

	cmd.Use = "update-knowledge-assistant NAME UPDATE_MASK DISPLAY_NAME DESCRIPTION"
	cmd.Short = `*Beta* Update a Knowledge Assistant.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a Knowledge Assistant.

  Updates a Knowledge Assistant.

  Arguments:
    NAME: The resource name of the Knowledge Assistant. Format:
      knowledge-assistants/{knowledge_assistant_id}
    UPDATE_MASK: Comma-delimited list of fields to update on the Knowledge Assistant.
      Allowed values: display_name, description, instructions. Examples: -
      display_name - description,instructions
    DISPLAY_NAME: The display name of the Knowledge Assistant, unique at workspace level.
      Required when creating a Knowledge Assistant. When updating a Knowledge
      Assistant, optional unless included in update_mask.
    DESCRIPTION: Description of what this agent can do (user-facing). Required when
      creating a Knowledge Assistant. When updating a Knowledge Assistant,
      optional unless included in update_mask.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'display_name', 'description' in your JSON input")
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
			diags := updateKnowledgeAssistantJson.Unmarshal(&updateKnowledgeAssistantReq.KnowledgeAssistant)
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
		updateKnowledgeAssistantReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateKnowledgeAssistantReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateKnowledgeAssistantReq.KnowledgeAssistant.DisplayName = args[2]
		}
		if !cmd.Flags().Changed("json") {
			updateKnowledgeAssistantReq.KnowledgeAssistant.Description = args[3]
		}

		response, err := w.KnowledgeAssistants.UpdateKnowledgeAssistant(ctx, updateKnowledgeAssistantReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateKnowledgeAssistantOverrides {
		fn(cmd, &updateKnowledgeAssistantReq)
	}

	return cmd
}

// start update-knowledge-source command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateKnowledgeSourceOverrides []func(
	*cobra.Command,
	*knowledgeassistants.UpdateKnowledgeSourceRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateKnowledgeSourceModularOverrides []func(
	*cobra.Command,
	*knowledgeassistantsv1.UpdateKnowledgeSourceRequest,
)

func newUpdateKnowledgeSource() *cobra.Command {
	cmd := &cobra.Command{}

	var updateKnowledgeSourceReq knowledgeassistants.UpdateKnowledgeSourceRequest
	updateKnowledgeSourceReq.KnowledgeSource = knowledgeassistants.KnowledgeSource{}
	var updateKnowledgeSourceJson flags.JsonFlag

	cmd.Flags().Var(&updateKnowledgeSourceJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: complex arg: file_table
	// TODO: complex arg: files
	// TODO: complex arg: index
	cmd.Flags().StringVar(&updateKnowledgeSourceReq.KnowledgeSource.Name, "name", updateKnowledgeSourceReq.KnowledgeSource.Name, `Full resource name: knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}.`)

	cmd.Use = "update-knowledge-source NAME UPDATE_MASK DISPLAY_NAME DESCRIPTION SOURCE_TYPE"
	cmd.Short = `*Beta* Update a Knowledge Source.`
	cmd.Long = `This command is in Beta and may change without notice.

Update a Knowledge Source.

  Updates a Knowledge Source. Only the fields listed in update_mask are
  changed.

  Arguments:
    NAME: The resource name of the Knowledge Source to update. Format:
      knowledge-assistants/{knowledge_assistant_id}/knowledge-sources/{knowledge_source_id}
    UPDATE_MASK: Comma-delimited list of fields to update on the Knowledge Source. Allowed
      values: display_name, description. Examples: - display_name -
      display_name,description
    DISPLAY_NAME: Human-readable display name of the knowledge source. Required when
      creating a Knowledge Source. When updating a Knowledge Source, optional
      unless included in update_mask.
    DESCRIPTION: Description of the knowledge source. Required when creating a Knowledge
      Source. When updating a Knowledge Source, optional unless included in
      update_mask.
    SOURCE_TYPE: The type of the source: "index", "files", or "file_table". It must match
      the spec field that is set in the same request. Required when creating a
      Knowledge Source. When updating a Knowledge Source, this field is ignored.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_BETA"
	cmd.Annotations["launch_stage_display"] = "Beta"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(2)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, provide only NAME, UPDATE_MASK as positional arguments. Provide 'display_name', 'description', 'source_type' in your JSON input")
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
			diags := updateKnowledgeSourceJson.Unmarshal(&updateKnowledgeSourceReq.KnowledgeSource)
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
		updateKnowledgeSourceReq.Name = args[0]
		if args[1] != "" {
			updateMaskArray := strings.Split(args[1], ",")
			updateKnowledgeSourceReq.UpdateMask = *fieldmask.New(updateMaskArray)
		}
		if !cmd.Flags().Changed("json") {
			updateKnowledgeSourceReq.KnowledgeSource.DisplayName = args[2]
		}
		if !cmd.Flags().Changed("json") {
			updateKnowledgeSourceReq.KnowledgeSource.Description = args[3]
		}
		if !cmd.Flags().Changed("json") {
			updateKnowledgeSourceReq.KnowledgeSource.SourceType = args[4]
		}

		response, err := w.KnowledgeAssistants.UpdateKnowledgeSource(ctx, updateKnowledgeSourceReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateKnowledgeSourceOverrides {
		fn(cmd, &updateKnowledgeSourceReq)
	}

	return cmd
}

// start update-permissions command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updatePermissionsOverrides []func(
	*cobra.Command,
	*knowledgeassistants.KnowledgeAssistantPermissionsRequest,
)

func newUpdatePermissions() *cobra.Command {
	cmd := &cobra.Command{}

	var updatePermissionsReq knowledgeassistants.KnowledgeAssistantPermissionsRequest
	var updatePermissionsJson flags.JsonFlag

	cmd.Flags().Var(&updatePermissionsJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	// TODO: array: access_control_list

	cmd.Use = "update-permissions KNOWLEDGE_ASSISTANT_ID"
	cmd.Short = `*Beta* Update knowledge assistant permissions.`
	cmd.Long = `This command is in Beta and may change without notice.

Update knowledge assistant permissions.

  Updates the permissions on a knowledge assistant. Knowledge assistants can
  inherit permissions from their root object.

  Arguments:
    KNOWLEDGE_ASSISTANT_ID: The knowledge assistant for which to get or manage permissions.`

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
		updatePermissionsReq.KnowledgeAssistantId = args[0]

		response, err := w.KnowledgeAssistants.UpdatePermissions(ctx, updatePermissionsReq)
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

// end service KnowledgeAssistants

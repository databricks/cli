// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package agent_bricks

import (
	"context"
	"errors"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sdkgo"
	"github.com/databricks/databricks-sdk-go/service/agentbricks"
	customllms "github.com/databricks/sdk-go/customllms/v1"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "agent-bricks",
	Short:   `The Custom LLMs service manages state and powers the UI for the Custom LLM product.`,
	GroupID: "agentbricks",

	// This service is being previewed; hide from help output.
	Hidden: true,
	Build:  buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `The Custom LLMs service manages state and powers the UI for the Custom LLM
  product.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PRIVATE_PREVIEW",
		"launch_stage_display": "Private Preview",
	}

	// Add methods
	cmd.AddCommand(newCancelOptimize(ctx))
	createCustomLlmCmd := newCreateCustomLlm(ctx)
	root.RegisterGenerateSkeleton[agentbricks.CreateCustomLlmRequest](createCustomLlmCmd)
	cmd.AddCommand(createCustomLlmCmd)
	cmd.AddCommand(newDeleteCustomLlm(ctx))
	cmd.AddCommand(newGetCustomLlm(ctx))
	cmd.AddCommand(newStartOptimize(ctx))
	updateCustomLlmCmd := newUpdateCustomLlm(ctx)
	root.RegisterGenerateSkeleton[agentbricks.UpdateCustomLlmRequest](updateCustomLlmCmd)
	cmd.AddCommand(updateCustomLlmCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start cancel-optimize command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelOptimizeOverrides []func(
	*cobra.Command,
	*agentbricks.CancelCustomLlmOptimizationRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cancelOptimizeModularOverrides []func(
	*cobra.Command,
	*customllms.CancelCustomLlmOptimizationRunRequest,
)

func newCancelOptimize(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-bricks", newCancelOptimizeLegacy, newCancelOptimizeModular)
}

func newCancelOptimizeLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelOptimizeReq agentbricks.CancelCustomLlmOptimizationRunRequest

	cmd.Use = "cancel-optimize ID"
	cmd.Short = `Cancel a Custom LLM Optimization Run.`
	cmd.Long = `Cancel a Custom LLM Optimization Run.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		cancelOptimizeReq.Id = args[0]

		err = w.AgentBricks.CancelOptimize(ctx, cancelOptimizeReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelOptimizeOverrides {
		fn(cmd, &cancelOptimizeReq)
	}

	return cmd
}

func newCancelOptimizeModular() *cobra.Command {
	cmd := &cobra.Command{}

	var cancelOptimizeReq customllms.CancelCustomLlmOptimizationRunRequest

	cmd.Use = "cancel-optimize ID"
	cmd.Short = `Cancel a Custom LLM Optimization Run.`
	cmd.Long = `Cancel a Custom LLM Optimization Run.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, customllms.NewClient)
		if err != nil {
			return err
		}
		cancelOptimizeReq.Id = &args[0]

		err = c.CancelCustomLlmOptimizationRun(ctx, cancelOptimizeReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range cancelOptimizeModularOverrides {
		fn(cmd, &cancelOptimizeReq)
	}

	return cmd
}

// start create-custom-llm command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCustomLlmOverrides []func(
	*cobra.Command,
	*agentbricks.CreateCustomLlmRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var createCustomLlmModularOverrides []func(
	*cobra.Command,
	*customllms.CreateCustomLlmRequest,
)

func newCreateCustomLlm(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-bricks", newCreateCustomLlmLegacy, newCreateCustomLlmModular)
}

func newCreateCustomLlmLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var createCustomLlmReq agentbricks.CreateCustomLlmRequest
	var createCustomLlmJson flags.JsonFlag

	cmd.Flags().Var(&createCustomLlmJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Flags().StringVar(&createCustomLlmReq.AgentArtifactPath, "agent-artifact-path", createCustomLlmReq.AgentArtifactPath, `This will soon be deprecated!! Optional: UC path for agent artifacts.`)
	// TODO: array: datasets
	// TODO: array: guidelines

	cmd.Use = "create-custom-llm NAME INSTRUCTIONS"
	cmd.Short = `Create a Custom LLM.`
	cmd.Long = `Create a Custom LLM.

  Arguments:
    NAME: Name of the custom LLM. Only alphanumeric characters and dashes allowed.
    INSTRUCTIONS: Instructions for the custom LLM to follow`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'instructions' in your JSON input")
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
			diags := createCustomLlmJson.Unmarshal(&createCustomLlmReq)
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
			createCustomLlmReq.Name = args[0]
		}
		if !cmd.Flags().Changed("json") {
			createCustomLlmReq.Instructions = args[1]
		}

		response, err := w.AgentBricks.CreateCustomLlm(ctx, createCustomLlmReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCustomLlmOverrides {
		fn(cmd, &createCustomLlmReq)
	}

	return cmd
}

func newCreateCustomLlmModular() *cobra.Command {
	cmd := &cobra.Command{}

	var createCustomLlmReq customllms.CreateCustomLlmRequest
	var createCustomLlmJson flags.JsonFlag

	cmd.Flags().Var(&createCustomLlmJson, "json", `either inline JSON string or @path/to/file.json with request body`)
	flags.PtrVar(cmd.Flags(), &createCustomLlmReq.AgentArtifactPath, "agent-artifact-path", `This will soon be deprecated!! Optional: UC path for agent artifacts.`)

	cmd.Use = "create-custom-llm NAME INSTRUCTIONS"
	cmd.Short = `Create a Custom LLM.`
	cmd.Long = `Create a Custom LLM.

  Arguments:
    NAME: Name of the custom LLM. Only alphanumeric characters and dashes allowed.
    INSTRUCTIONS: Instructions for the custom LLM to follow`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("json") {
			err := root.ExactArgs(0)(cmd, args)
			if err != nil {
				return errors.New("when --json flag is specified, no positional arguments are allowed. Provide 'name', 'instructions' in your JSON input")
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
		c, err := sdkgo.NewClient(ctx, w.Config, customllms.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&createCustomLlmJson, &createCustomLlmReq, &climodMapping, "customllms/v1.CreateCustomLlmRequest")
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
			createCustomLlmReq.Name = &args[0]
		}
		if !cmd.Flags().Changed("json") {
			createCustomLlmReq.Instructions = &args[1]
		}

		// The classic SDK sends a required field that nothing sets as its zero value.
		if createCustomLlmReq.Instructions == nil {
			createCustomLlmReq.Instructions = new(string)
		}
		if createCustomLlmReq.Name == nil {
			createCustomLlmReq.Name = new(string)
		}

		response, err := c.CreateCustomLlm(ctx, createCustomLlmReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range createCustomLlmModularOverrides {
		fn(cmd, &createCustomLlmReq)
	}

	return cmd
}

// start delete-custom-llm command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCustomLlmOverrides []func(
	*cobra.Command,
	*agentbricks.DeleteCustomLlmRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var deleteCustomLlmModularOverrides []func(
	*cobra.Command,
	*customllms.DeleteCustomLlmRequest,
)

func newDeleteCustomLlm(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-bricks", newDeleteCustomLlmLegacy, newDeleteCustomLlmModular)
}

func newDeleteCustomLlmLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCustomLlmReq agentbricks.DeleteCustomLlmRequest

	cmd.Use = "delete-custom-llm ID"
	cmd.Short = `Delete a Custom LLM.`
	cmd.Long = `Delete a Custom LLM.

  Arguments:
    ID: The id of the custom llm`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		deleteCustomLlmReq.Id = args[0]

		err = w.AgentBricks.DeleteCustomLlm(ctx, deleteCustomLlmReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCustomLlmOverrides {
		fn(cmd, &deleteCustomLlmReq)
	}

	return cmd
}

func newDeleteCustomLlmModular() *cobra.Command {
	cmd := &cobra.Command{}

	var deleteCustomLlmReq customllms.DeleteCustomLlmRequest

	cmd.Use = "delete-custom-llm ID"
	cmd.Short = `Delete a Custom LLM.`
	cmd.Long = `Delete a Custom LLM.

  Arguments:
    ID: The id of the custom llm`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, customllms.NewClient)
		if err != nil {
			return err
		}
		deleteCustomLlmReq.Id = &args[0]

		err = c.DeleteCustomLlm(ctx, deleteCustomLlmReq)
		if err != nil {
			return err
		}
		return nil
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range deleteCustomLlmModularOverrides {
		fn(cmd, &deleteCustomLlmReq)
	}

	return cmd
}

// start get-custom-llm command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCustomLlmOverrides []func(
	*cobra.Command,
	*agentbricks.GetCustomLlmRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getCustomLlmModularOverrides []func(
	*cobra.Command,
	*customllms.GetCustomLlmRequest,
)

func newGetCustomLlm(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-bricks", newGetCustomLlmLegacy, newGetCustomLlmModular)
}

func newGetCustomLlmLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var getCustomLlmReq agentbricks.GetCustomLlmRequest

	cmd.Use = "get-custom-llm ID"
	cmd.Short = `Get a Custom LLM.`
	cmd.Long = `Get a Custom LLM.

  Arguments:
    ID: The id of the custom llm`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		getCustomLlmReq.Id = args[0]

		response, err := w.AgentBricks.GetCustomLlm(ctx, getCustomLlmReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCustomLlmOverrides {
		fn(cmd, &getCustomLlmReq)
	}

	return cmd
}

func newGetCustomLlmModular() *cobra.Command {
	cmd := &cobra.Command{}

	var getCustomLlmReq customllms.GetCustomLlmRequest

	cmd.Use = "get-custom-llm ID"
	cmd.Short = `Get a Custom LLM.`
	cmd.Long = `Get a Custom LLM.

  Arguments:
    ID: The id of the custom llm`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, customllms.NewClient)
		if err != nil {
			return err
		}
		getCustomLlmReq.Id = &args[0]

		response, err := c.GetCustomLlm(ctx, getCustomLlmReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getCustomLlmModularOverrides {
		fn(cmd, &getCustomLlmReq)
	}

	return cmd
}

// start start-optimize command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startOptimizeOverrides []func(
	*cobra.Command,
	*agentbricks.StartCustomLlmOptimizationRunRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var startOptimizeModularOverrides []func(
	*cobra.Command,
	*customllms.StartCustomLlmOptimizationRunRequest,
)

func newStartOptimize(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-bricks", newStartOptimizeLegacy, newStartOptimizeModular)
}

func newStartOptimizeLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var startOptimizeReq agentbricks.StartCustomLlmOptimizationRunRequest

	cmd.Use = "start-optimize ID"
	cmd.Short = `Start a Custom LLM Optimization Run.`
	cmd.Long = `Start a Custom LLM Optimization Run.

  Arguments:
    ID: The Id of the tile.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		startOptimizeReq.Id = args[0]

		response, err := w.AgentBricks.StartOptimize(ctx, startOptimizeReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startOptimizeOverrides {
		fn(cmd, &startOptimizeReq)
	}

	return cmd
}

func newStartOptimizeModular() *cobra.Command {
	cmd := &cobra.Command{}

	var startOptimizeReq customllms.StartCustomLlmOptimizationRunRequest

	cmd.Use = "start-optimize ID"
	cmd.Short = `Start a Custom LLM Optimization Run.`
	cmd.Long = `Start a Custom LLM Optimization Run.

  Arguments:
    ID: The Id of the tile.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, customllms.NewClient)
		if err != nil {
			return err
		}
		startOptimizeReq.Id = &args[0]

		response, err := c.StartCustomLlmOptimizationRun(ctx, startOptimizeReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range startOptimizeModularOverrides {
		fn(cmd, &startOptimizeReq)
	}

	return cmd
}

// start update-custom-llm command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCustomLlmOverrides []func(
	*cobra.Command,
	*agentbricks.UpdateCustomLlmRequest,
)

// Slice with functions to override default command behavior on the modular Go SDK,
// which take its request.
// Functions can be added from the `init()` function in manually curated files in this directory.
var updateCustomLlmModularOverrides []func(
	*cobra.Command,
	*customllms.UpdateCustomLlmRequest,
)

func newUpdateCustomLlm(ctx context.Context) *cobra.Command {
	return sdkgo.NewCommand(ctx, "agent-bricks", newUpdateCustomLlmLegacy, newUpdateCustomLlmModular)
}

func newUpdateCustomLlmLegacy() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCustomLlmReq agentbricks.UpdateCustomLlmRequest
	var updateCustomLlmJson flags.JsonFlag

	cmd.Flags().Var(&updateCustomLlmJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-custom-llm ID"
	cmd.Short = `Update a Custom LLM.`
	cmd.Long = `Update a Custom LLM.

  Arguments:
    ID: The id of the custom llm`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := updateCustomLlmJson.Unmarshal(&updateCustomLlmReq)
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
		updateCustomLlmReq.Id = args[0]

		response, err := w.AgentBricks.UpdateCustomLlm(ctx, updateCustomLlmReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCustomLlmOverrides {
		fn(cmd, &updateCustomLlmReq)
	}

	return cmd
}

func newUpdateCustomLlmModular() *cobra.Command {
	cmd := &cobra.Command{}

	var updateCustomLlmReq customllms.UpdateCustomLlmRequest
	var updateCustomLlmJson flags.JsonFlag

	cmd.Flags().Var(&updateCustomLlmJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "update-custom-llm ID"
	cmd.Short = `Update a Custom LLM.`
	cmd.Long = `Update a Custom LLM.

  Arguments:
    ID: The id of the custom llm`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PRIVATE_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Private Preview"

	cmd.Args = func(cmd *cobra.Command, args []string) error {
		check := root.ExactArgs(1)
		return check(cmd, args)
	}

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		c, err := sdkgo.NewClient(ctx, w.Config, customllms.NewClient)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("json") {
			diags := sdkgo.UnmarshalJSONFlag(&updateCustomLlmJson, &updateCustomLlmReq, &climodMapping, "customllms/v1.UpdateCustomLlmRequest")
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
		updateCustomLlmReq.Id = &args[0]

		// The classic SDK sends a required field that nothing sets as its zero value.
		// A required message gets an empty one, whose own fields stay unset.
		if updateCustomLlmReq.CustomLlm == nil {
			updateCustomLlmReq.CustomLlm = new(customllms.CustomLlm)
		}

		response, err := c.UpdateCustomLlm(ctx, updateCustomLlmReq)
		if err != nil {
			return err
		}
		return cmdio.Render(cmdio.WithSortedKeys(ctx), response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range updateCustomLlmModularOverrides {
		fn(cmd, &updateCustomLlmReq)
	}

	return cmd
}

// end service AgentBricks

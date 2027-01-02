// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package enable_notebook_table_clipboard

import (
	"context"
	"errors"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/settings"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:   "enable-notebook-table-clipboard",
	Short: `*Public Preview* Controls whether users can copy tabular data to the clipboard via the UI.`,
	Build: buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Public Preview and may change without notice.

Controls whether users can copy tabular data to the clipboard via the UI. By
  default, this setting is enabled.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_PREVIEW",
		"launch_stage_display": "Public Preview",
	}

	// Add methods
	cmd.AddCommand(newGetEnableNotebookTableClipboard())
	patchEnableNotebookTableClipboardCmd := newPatchEnableNotebookTableClipboard()
	root.RegisterGenerateSkeleton[settings.UpdateEnableNotebookTableClipboardRequest](patchEnableNotebookTableClipboardCmd)
	cmd.AddCommand(patchEnableNotebookTableClipboardCmd)

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start get-enable-notebook-table-clipboard command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var getEnableNotebookTableClipboardOverrides []func(
	*cobra.Command,
)

func newGetEnableNotebookTableClipboard() *cobra.Command {
	cmd := &cobra.Command{}

	cmd.Use = "get-enable-notebook-table-clipboard"
	cmd.Short = `*Public Preview* Get the Results Table Clipboard features setting.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Get the Results Table Clipboard features setting.

  Gets the Results Table Clipboard features setting.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)
		response, err := w.Settings.EnableNotebookTableClipboard().GetEnableNotebookTableClipboard(ctx)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range getEnableNotebookTableClipboardOverrides {
		fn(cmd)
	}

	return cmd
}

// start patch-enable-notebook-table-clipboard command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var patchEnableNotebookTableClipboardOverrides []func(
	*cobra.Command,
	*settings.UpdateEnableNotebookTableClipboardRequest,
)

func newPatchEnableNotebookTableClipboard() *cobra.Command {
	cmd := &cobra.Command{}

	var patchEnableNotebookTableClipboardReq settings.UpdateEnableNotebookTableClipboardRequest
	var patchEnableNotebookTableClipboardJson flags.JsonFlag

	cmd.Flags().Var(&patchEnableNotebookTableClipboardJson, "json", `either inline JSON string or @path/to/file.json with request body`)

	cmd.Use = "patch-enable-notebook-table-clipboard"
	cmd.Short = `*Public Preview* Update the Results Table Clipboard features setting.`
	cmd.Long = `This command is in Public Preview and may change without notice.

Update the Results Table Clipboard features setting.

  Updates the Results Table Clipboard features setting. The model follows
  eventual consistency, which means the get after the update operation might
  receive stale values for some time.`

	cmd.Annotations = make(map[string]string)
	cmd.Annotations["launch_stage"] = "PUBLIC_PREVIEW"
	cmd.Annotations["launch_stage_display"] = "Public Preview"

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) (err error) {
		ctx := cmd.Context()
		w := cmdctx.WorkspaceClient(ctx)

		if cmd.Flags().Changed("json") {
			diags := patchEnableNotebookTableClipboardJson.Unmarshal(&patchEnableNotebookTableClipboardReq)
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

		response, err := w.Settings.EnableNotebookTableClipboard().PatchEnableNotebookTableClipboard(ctx, patchEnableNotebookTableClipboardReq)
		if err != nil {
			return err
		}

		return cmdio.Render(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range patchEnableNotebookTableClipboardOverrides {
		fn(cmd, &patchEnableNotebookTableClipboardReq)
	}

	return cmd
}

// end service EnableNotebookTableClipboard

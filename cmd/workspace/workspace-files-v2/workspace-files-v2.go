// Code generated from OpenAPI specs by Databricks SDK Generator. DO NOT EDIT.

package workspace_files_v2

import (
	"context"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/workspacefilesv2"
	"github.com/spf13/cobra"
)

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var cmdOverrides []func(*cobra.Command)

// Spec declares the command for this service.
var Spec = root.CommandSpec{
	Use:     "workspace-files-v2",
	Short:   `*Beta* Lists the objects in a workspace directory, one page at a time.`,
	GroupID: "workspace",
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	cmd.Long = `This command is in Beta and may change without notice.

Lists the objects in a workspace directory, one page at a time.`
	cmd.RunE = root.ReportUnknownSubcommand

	cmd.Annotations = map[string]string{
		"launch_stage":         "PUBLIC_BETA",
		"launch_stage_display": "Beta",
	}

	// Add methods
	cmd.AddCommand(newListObjects())

	// Apply optional overrides to this command.
	for _, fn := range cmdOverrides {
		fn(cmd)
	}
}

// start list-objects command

// Slice with functions to override default command behavior.
// Functions can be added from the `init()` function in manually curated files in this directory.
var listObjectsOverrides []func(
	*cobra.Command,
	*workspacefilesv2.ListObjectsRequest,
)

func newListObjects() *cobra.Command {
	cmd := &cobra.Command{}

	var listObjectsReq workspacefilesv2.ListObjectsRequest
	// Registered for all paginated methods. Validated at call time in the
	// method-call template. Paginated list methods never have Wait or LRO
	// branches, so the method-call path is always reached.
	var listObjectsLimit int

	cmd.Flags().IntVar(&listObjectsReq.PageSize, "page-size", listObjectsReq.PageSize, `Maximum number of objects to return.`)

	// Limit flag for total result capping.
	cmd.Flags().IntVar(&listObjectsLimit, "limit", 0, `Maximum number of results to return.`)

	// Hidden pagination flags (internal API parameters).
	cmd.Flags().StringVar(&listObjectsReq.PageToken, "page-token", listObjectsReq.PageToken, `Pagination token.`)
	cmd.Flags().Lookup("page-token").Hidden = true

	cmd.Use = "list-objects PARENT"
	cmd.Short = `*Beta* List objects in a directory.`
	cmd.Long = `This command is in Beta and may change without notice.

List objects in a directory.

  Lists the objects in a directory, one page at a time. Objects of all types are
  returned, including dashboards, Genie spaces, and other assets stored in the
  workspace.

  Arguments:
    PARENT: Absolute path of the directory to list, for example
      /Users/user@example.com/project. A file or notebook returns
      INVALID_PARAMETER_VALUE.`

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

		listObjectsReq.Parent = args[0]

		response := w.WorkspaceFilesV2.ListObjects(ctx, listObjectsReq)
		if listObjectsLimit < 0 {
			return fmt.Errorf("--limit must be a non-negative integer, got %d", listObjectsLimit)
		}
		if listObjectsLimit > 0 {
			ctx = cmdio.WithLimit(ctx, listObjectsLimit)
		}

		return cmdio.RenderIterator(ctx, response)
	}

	// Disable completions since they are not applicable.
	// Can be overridden by manual implementation in `override.go`.
	cmd.ValidArgsFunction = cobra.NoFileCompletions

	// Apply optional overrides to this command.
	for _, fn := range listObjectsOverrides {
		fn(cmd, &listObjectsReq)
	}

	return cmd
}

// end service WorkspaceFilesV2

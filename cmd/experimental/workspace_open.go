package experimental

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/workspaceurls"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

var resolveWorkspaceID = func(ctx context.Context) (string, error) {
	return auth.ResolveWorkspaceID(ctx, cmdctx.WorkspaceClient(ctx))
}

var openWorkspaceURL = browser.Open

func newWorkspaceOpenCommand() *cobra.Command {
	var printURL bool

	cmd := &cobra.Command{
		Use:   "open [flags] RESOURCE_TYPE ID_OR_PATH",
		Short: "Open a workspace resource or print its URL",
		Long: fmt.Sprintf(`Open a workspace resource in the default browser, or print its URL.

Supported resource types: %s.

For registered_models, use the dot-separated name (catalog.schema.model)
and it will be converted to the correct URL path automatically.

For Lakebase resources (postgres_projects, postgres_branches, postgres_endpoints,
postgres_roles, postgres_databases, postgres_snapshot_schedules and
postgres_snapshots), use the full API resource name, such as
projects/my-project/branches/production. Project and branch UIDs are resolved
from the API before opening the Lakebase page. Endpoints, roles, databases,
snapshot schedules and snapshots open the matching page of their branch;
a snapshot whose source branch was deleted opens its project. If that branch
name was recreated, the snapshot URL opens the new branch instead.

Examples:
  databricks experimental open jobs 123456789
  databricks experimental open notebooks /Users/user@example.com/my-notebook
  databricks experimental open clusters 0123-456789-abcdef
  databricks experimental open registered_models catalog.schema.my_model
  databricks experimental open jobs 123456789 --url`, strings.Join(workspaceurls.ResourceTypes(), ", ")),
		Args:    cobra.ExactArgs(2),
		PreRunE: root.MustWorkspaceClient,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			w := cmdctx.WorkspaceClient(ctx)

			resourceType := args[0]
			id := args[1]

			if resourceType == "notebooks" && strings.HasPrefix(id, "/") {
				objectInfo, err := w.Workspace.GetStatusByPath(ctx, id)
				if err != nil {
					return fmt.Errorf("cannot open notebook %q: %w", id, err)
				}
				if objectInfo.ObjectType != workspace.ObjectTypeNotebook {
					return fmt.Errorf("expected a notebook at %q, got %s", id, objectInfo.ObjectType)
				}
				id = strconv.FormatInt(objectInfo.ObjectId, 10)
			}

			workspaceID, err := resolveWorkspaceID(ctx)
			if err != nil {
				log.Warnf(ctx, "Could not determine workspace ID: %v", err)
			}

			resolver := workspaceurls.NewResolver(w.Postgres)
			resourceURL, err := resolver.BuildResourceURL(ctx, w.Config.Host, resourceType, id, workspaceID)
			if err != nil {
				return err
			}

			if printURL {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), resourceURL)
				return err
			}

			if !browser.IsDisabled(ctx) {
				cmdio.LogString(ctx, fmt.Sprintf("Opening %s %s in the browser...", resourceType, args[1]))
			}

			return openWorkspaceURL(ctx, resourceURL)
		},
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) == 0 {
				return workspaceurls.ResourceTypes(), cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
	}

	cmd.Flags().BoolVar(&printURL, "url", false, "Print the workspace URL instead of opening the browser")

	return cmd
}

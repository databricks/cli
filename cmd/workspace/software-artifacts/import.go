package software_artifacts

import (
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/softwareartifacts"
	"github.com/spf13/cobra"
)

func newImport() *cobra.Command {
	var opts softwareartifacts.Options
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Import a container image into Databricks Artifact Registry",
		Long: `Import a container image into Databricks Artifact Registry as catalog.schema.artifact:tag.

The command copies one image, or one multi-platform image index, as is from its
registry. The source registry uses the credentials of the Docker config.
Omitted image details are prompted for when the terminal is interactive.

Databricks Artifact Registry requires OAuth. Run databricks auth login, or set
DATABRICKS_CLIENT_ID and DATABRICKS_CLIENT_SECRET for OAuth M2M.`,
		Hidden:  true,
		Args:    root.NoArgs,
		PreRunE: root.MustWorkspaceClient,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			result, err := softwareartifacts.Import(ctx, cmdctx.WorkspaceClient(ctx), opts)
			if err != nil {
				return err
			}
			return cmdio.RenderWithTemplate(ctx, result, "", "Imported {{.UnityCatalogImage}} ({{.Digest}})\n")
		},
	}

	cmd.Flags().StringVarP(&opts.Source, "source", "s", "", "Source container image (NAME[:TAG] or NAME@DIGEST)")
	cmd.Flags().StringVar(&opts.Catalog, "catalog", "", "Destination Unity Catalog catalog; use lowercase letters and digits separated by one or two underscores or one or more hyphens")
	cmd.Flags().StringVar(&opts.Schema, "schema", "", "Destination Unity Catalog schema; use lowercase letters and digits separated by one or two underscores or one or more hyphens")
	cmd.Flags().StringVar(&opts.Artifact, "artifact", "", "Destination ARTIFACT[:TAG]; defaults to the source image name and tag (latest if untagged); maximum 255 characters for catalog.schema.artifact and 128 for the tag")
	return cmd
}

func init() {
	cmdOverrides = append(cmdOverrides, func(cmd *cobra.Command) {
		cmd.AddCommand(newImport())
	})
}

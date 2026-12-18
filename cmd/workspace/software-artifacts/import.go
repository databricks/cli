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
		Short: "*Public Preview* Import a container image into Databricks Artifact Registry.",
		Long: `This command is in Public Preview and may change without notice.

Import a container image into Databricks Artifact Registry as catalog.schema.artifact:tag.

The command looks for the source in the local Docker image store first. When the
store does not have it, or no Docker daemon runs, the command reads the source
from its registry and copies the image, or the multi-platform image index, as is.
The source registry uses the credentials of the Docker config. With --pull, the
command reads only the registry. Use --pull in CI, so that a local image with the
same name cannot replace the registry image.

A local image is imported for one platform, the platform that the Docker daemon
exports. To copy every platform of a registry index, use --pull. A local image is
exported to a temp file of about its uncompressed size, so the temp directory
needs that much free space. During the copy, the command writes a progress line to
stderr every 30 seconds.

Omitted image details are prompted for when the terminal is interactive.

Databricks Artifact Registry requires OAuth. Run databricks auth login, or set
DATABRICKS_CLIENT_ID and DATABRICKS_CLIENT_SECRET for OAuth M2M.`,
		Annotations: map[string]string{
			"launch_stage":         "PUBLIC_PREVIEW",
			"launch_stage_display": "Public Preview",
		},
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
	cmd.Flags().BoolVar(&opts.Pull, "pull", false, "Read the source from its registry, and skip the local Docker image store")
	return cmd
}

func init() {
	cmdOverrides = append(cmdOverrides, func(cmd *cobra.Command) {
		cmd.AddCommand(newImport())
	})
}

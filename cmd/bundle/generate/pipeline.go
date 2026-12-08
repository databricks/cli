package generate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/cmd/bundle/deployment"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v4"
)

func init() {
	registerGenerator("pipelines", NewGeneratePipelineCommand)
}

func NewGeneratePipelineCommand() *cobra.Command {
	var configDir string
	var sourceDir string
	var pipelineId string
	var force bool
	var bind bool
	var options generationOptions

	cmd := &cobra.Command{
		Use:   "pipeline",
		Short: "Generate bundle configuration for a pipeline",
		Long: `Generate bundle configuration for an existing pipeline.

This command downloads an existing pipeline's configuration and any associated
notebooks, creating bundle files that you can use to deploy the pipeline to other
environments or manage it as code.

Examples:
  # Import a production pipeline
  databricks bundle generate pipeline --existing-pipeline-id abc123 --key etl_pipeline

  # Organize files in custom directories
  databricks bundle generate pipeline --existing-pipeline-id def456 \
    --key data_transformation --config-dir resources --source-dir src

  # Generate and automatically bind to the existing pipeline
  databricks bundle generate pipeline --existing-pipeline-id abc123 --key etl_pipeline --bind

What gets generated:
- Pipeline configuration YAML file with settings and libraries
- Pipeline notebooks downloaded to the source directory

After generation, you can deploy to other environments and modify settings
like catalogs, schemas, and compute configurations per target.`,
	}

	cmd.Flags().StringVar(&pipelineId, "existing-pipeline-id", "", `ID of the pipeline to generate config for`)
	cmd.MarkFlagRequired("existing-pipeline-id")
	aliasIDFlag(cmd, "existing-pipeline-id")

	cmd.Flags().StringVarP(&configDir, "config-dir", "d", "resources", `Dir path where the output config will be stored`)
	cmd.Flags().StringVarP(&sourceDir, "source-dir", "s", "src", `Dir path where the downloaded files will be stored`)
	cmd.Flags().BoolVarP(&force, "force", "f", false, `Force overwrite existing files in the output directory`)
	cmd.Flags().BoolVarP(&bind, "bind", "b", false, `automatically bind the generated resource to the existing resource`)
	cmd.Flags().MarkHidden("bind")
	options.addFlags(cmd)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := options.load(cmd); err != nil {
			return err
		}
		ctx := logdiag.InitContext(cmd.Context())
		cmd.SetContext(ctx)

		b := root.MustConfigureBundle(cmd)
		if b == nil || logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		w := b.WorkspaceClient(ctx)
		pipeline, err := w.Pipelines.Get(ctx, pipelines.GetPipelineRequest{PipelineId: pipelineId})
		if err != nil {
			return err
		}

		pipelineKey := cmd.Flag("key").Value.String()
		if pipelineKey == "" {
			pipelineKey, err = resourceKeyFromName(pipeline.Name)
			if err != nil {
				return err
			}
		}

		downloader := generate.NewDownloader(w, sourceDir, configDir)
		for _, lib := range pipeline.Spec.Libraries {
			err := downloader.MarkPipelineLibraryForDownload(ctx, &lib)
			if err != nil {
				return err
			}
		}

		// If the root path is set, we need to download the files from the root path
		remoteRootPath := pipeline.Spec.RootPath
		if pipeline.Spec.RootPath != "" {
			err := downloader.MarkDirectoryForDownload(ctx, &pipeline.Spec.RootPath)
			if err != nil {
				return err
			}
		}

		// Making sure the root path is relative to the config directory.
		rel, err := filepath.Rel(configDir, sourceDir)
		if err != nil {
			return err
		}

		v, err := generate.ConvertPipelineToValue(pipeline.Spec, filepath.ToSlash(rel), remoteRootPath)
		if err != nil {
			return err
		}
		v, err = generate.PrepareResourceValue(ctx, w, "pipelines", pipelineId, pipeline, v, options.preserveExisting)
		if err != nil {
			return err
		}
		v, err = options.complete(ctx, "pipelines", v)
		if err != nil {
			return err
		}

		result := map[string]dyn.Value{
			"resources": dyn.V(map[string]dyn.Value{
				"pipelines": dyn.V(map[string]dyn.Value{
					pipelineKey: v,
				}),
			}),
		}

		err = downloader.FlushToDisk(ctx, force)
		if err != nil {
			return err
		}

		// The generated root_path must exist or the bundle fails to load,
		// even when the workspace root folder had no files to download.
		if remoteRootPath != "" {
			err = os.MkdirAll(filepath.Clean(sourceDir), 0o755)
			if err != nil {
				return err
			}
		}

		oldFilename := filepath.Join(configDir, pipelineKey+".yml")
		filename := filepath.Join(configDir, pipelineKey+".pipeline.yml")

		// User might continuously run generate command to update their bundle jobs with any changes made in Databricks UI.
		// Due to changing in the generated file names, we need to first rename existing resource file to the new name.
		// Otherwise users can end up with duplicated resources.
		err = os.Rename(oldFilename, filename)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("failed to rename file %s. DABs uses the resource type as a sub-extension for generated content, please rename it to %s, err: %w", oldFilename, filename, err)
		}

		saver := yamlsaver.NewPrivateSaverWithStyle(
			// Including all CreatePipeline and nested fields which are map[string]string type
			map[string]yaml.Style{
				"spark_conf":    yaml.DoubleQuotedStyle,
				"custom_tags":   yaml.DoubleQuotedStyle,
				"configuration": yaml.DoubleQuotedStyle,
			},
		)
		err = saver.SaveAsYAML(result, filename, force)
		if err != nil {
			return err
		}

		cmdio.LogString(ctx, "Pipeline configuration successfully saved to "+filepath.ToSlash(filename))

		warnIfNotIncluded(ctx, b, filename)

		if bind {
			return deployment.BindResource(cmd, pipelineKey, pipelineId, true, false, true)
		}

		return nil
	}

	return cmd
}

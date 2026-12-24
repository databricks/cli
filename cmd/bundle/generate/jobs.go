package generate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/generate"
	"github.com/databricks/cli/cmd/bundle/deployment"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlsaver"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v4"
)

func init() {
	registerGenerator("jobs", NewGenerateJobCommand)
}

func NewGenerateJobCommand() *cobra.Command {
	var configDir string
	var sourceDir string
	var jobId int64
	var force bool
	var bind bool
	var downloadSparkPythonFiles bool
	var configOnly bool

	cmd := &cobra.Command{
		Use:   "job",
		Short: "Generate bundle configuration for a job",
		Long: `Generate bundle configuration for an existing Databricks job.

This command downloads an existing job's configuration and creates bundle files
that you can use to deploy the job to other environments or manage it as code.

Examples:
  # Import a production job for version control
  databricks bundle generate job --existing-job-id 12345 --key my_etl_job

  # Specify custom directories for organization
  databricks bundle generate job --existing-job-id 67890 \
    --key data_pipeline --config-dir resources --source-dir src

  # Generate and automatically bind to the existing job
  databricks bundle generate job --existing-job-id 12345 --key my_etl_job --bind

What gets generated:
- Job configuration YAML file in the resources directory
- Any associated notebook files in the source directory
- Any associated python spark files in the source directory, if --download-spark-python-files is provided

Use --config-only to write only the job configuration and keep the original source paths.

After generation, you can deploy this job to other targets using:
  databricks bundle deploy --target staging
  databricks bundle deploy --target prod`,
	}

	cmd.Flags().Int64Var(&jobId, "existing-job-id", 0, `Job ID of the job to generate config for`)
	cmd.MarkFlagRequired("existing-job-id")

	cmd.Flags().StringVarP(&configDir, "config-dir", "d", "resources", `Dir path where the output config will be stored`)
	cmd.Flags().StringVarP(&sourceDir, "source-dir", "s", "src", `Dir path where the downloaded files will be stored`)
	cmd.Flags().BoolVarP(&force, "force", "f", false, `Force overwrite existing files in the output directory`)
	cmd.Flags().BoolVarP(&bind, "bind", "b", false, `automatically bind the generated resource to the existing resource`)
	cmd.Flags().MarkHidden("bind")
	cmd.Flags().BoolVar(&downloadSparkPythonFiles, "download-spark-python-files", false, `download workspace files referenced by spark_python_task and rewrite them to a relative path`)
	cmd.Flags().BoolVar(&configOnly, "config-only", false, `write only the job configuration, keeping original source paths`)

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if configOnly {
			switch {
			case bind:
				return errors.New("--config-only cannot be used with --bind")
			case downloadSparkPythonFiles:
				return errors.New("--config-only cannot be used with --download-spark-python-files")
			case cmd.Flags().Changed("source-dir"):
				return errors.New("--config-only cannot be used with --source-dir")
			}
		}

		ctx := logdiag.InitContext(cmd.Context())
		cmd.SetContext(ctx)

		b := root.MustConfigureBundle(cmd)
		if b == nil || logdiag.HasError(ctx) {
			return root.ErrAlreadyPrinted
		}

		w := b.WorkspaceClient(ctx)
		job, err := w.Jobs.Get(ctx, jobs.GetJobRequest{JobId: jobId})
		if err != nil {
			return err
		}

		jobKey := cmd.Flag("key").Value.String()
		if jobKey == "" {
			jobKey, err = resourceKeyFromName(job.Settings.Name)
			if err != nil {
				return err
			}
		}

		var opts []generate.DownloaderOption
		if downloadSparkPythonFiles {
			opts = append(opts, generate.WithSparkPythonFiles())
		}
		downloader := generate.NewDownloader(w, sourceDir, configDir, opts...)

		// Don't download files if the job is using Git source
		// When Git source is used, the job will be using the files from the Git repository
		// but specific tasks might override this behavior by using `source: WORKSPACE` setting.
		// In this case, we don't want to download the files as well for these specific tasks
		// because it leads to confusion with relative paths between workspace and GIT files.
		// Instead we keep these tasks as is and let the user handle the files manually.
		// The configuration will be deployable as tasks paths for source: WORKSPACE tasks will be absolute workspace paths.
		switch {
		case configOnly:
			// Keep the job's original source paths: nothing is looked up or downloaded.
		case job.Settings.GitSource != nil:
			cmdio.LogString(ctx, "Job is using Git source, skipping downloading files")
		default:
			err = downloader.MarkTasksForDownload(ctx, job.Settings.Tasks)
			if err != nil {
				return err
			}
		}

		v, err := generate.ConvertJobToValue(job)
		if err != nil {
			return err
		}

		result := map[string]dyn.Value{
			"resources": dyn.V(map[string]dyn.Value{
				"jobs": dyn.V(map[string]dyn.Value{
					jobKey: v,
				}),
			}),
		}

		err = downloader.FlushToDisk(ctx, force)
		if err != nil {
			return err
		}

		downloader.CleanupOldFiles(ctx)

		oldFilename := filepath.Join(configDir, jobKey+".yml")
		filename := filepath.Join(configDir, jobKey+".job.yml")

		// User might continuously run generate command to update their bundle jobs with any changes made in Databricks UI.
		// Due to changing in the generated file names, we need to first rename existing resource file to the new name.
		// Otherwise users can end up with duplicated resources.
		// --config-only writes only the new file, so it warns about a legacy one below instead.
		if !configOnly {
			err = os.Rename(oldFilename, filename)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("failed to rename file %s. DABs uses the resource type as a sub-extension for generated content, please rename it to %s, err: %w", oldFilename, filename, err)
			}
		}

		saver := yamlsaver.NewSaverWithStyle(map[string]yaml.Style{
			// Including all JobSettings and nested fields which are map[string]string type
			"spark_conf":  yaml.DoubleQuotedStyle,
			"custom_tags": yaml.DoubleQuotedStyle,
			"tags":        yaml.DoubleQuotedStyle,
		})
		err = saver.SaveAsYAML(result, filename, force)
		if err != nil {
			return err
		}

		cmdio.LogString(ctx, "Job configuration successfully saved to "+filepath.ToSlash(filename))

		if validate.ShowContinuousJobClassicComputeNotice(ctx, *job.Settings) {
			logdiag.LogDiag(ctx, diag.Diagnostic{
				Severity: diag.Recommendation,
				Summary:  validate.ContinuousJobClassicComputeSummary,
			})
		}

		if configOnly {
			if _, err := os.Stat(oldFilename); err == nil {
				logdiag.LogDiag(ctx, diag.Warningf(
					"--config-only does not rename %s to %s. If it still defines resources.jobs.%s, bundle commands will report a duplicate resource key. Remove it or merge it into the new file.",
					filepath.ToSlash(oldFilename), filepath.ToSlash(filename), jobKey)[0])
			}
		}

		warnIfNotIncluded(ctx, b, filename)

		if bind {
			return deployment.BindResource(cmd, jobKey, strconv.FormatInt(jobId, 10), true, false, true)
		}

		return nil
	}

	return cmd
}

package aircmd

import (
	"errors"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/template"
	"github.com/spf13/cobra"
)

func newInitCommand() *cobra.Command {
	var configFile, outputDir, templateDir, tag, branch string
	cmd := &cobra.Command{
		Use:   "init [TEMPLATE_URL]",
		Short: "Initialize an AI Runtime project from a template",
		Long: `Initialize an AI Runtime project. By default, use the built-in air-basic
quickstart template to write README.md, main.py, and workload.yaml to a
python-quickstart directory. No template download or input prompts are required.

TEMPLATE_URL is a Git repository URL. A directory containing a Databricks
template schema is rendered using its inputs; any other directory is copied
as-is. Use --template-dir to select a subdirectory. Template inputs can be
supplied with --config-file. Plain directories are copied into a source-named
folder by default, or directly into --output-dir when specified.

Explore more examples at https://github.com/databricks-solutions/ai-runtime-cookbook.`,
		Example: `  databricks air init
  databricks air init --output-dir projects  # creates projects/python-quickstart
  databricks air init https://github.com/my/repository --template-dir my-template --config-file input.json`,
		Args:    root.MaximumNArgs(1),
		PreRunE: root.MustWorkspaceClient,
	}
	cmd.Flags().StringVar(&configFile, "config-file", "", "JSON file containing template input parameters")
	cmd.Flags().StringVar(&outputDir, "output-dir", "", "Directory to write the initialized template to")
	cmd.Flags().StringVar(&templateDir, "template-dir", "", "Directory within a Git repository containing the template")
	cmd.Flags().StringVar(&tag, "tag", "", "Git tag to use for template initialization")
	cmd.Flags().StringVar(&branch, "branch", "", "Git branch to use for template initialization")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if tag != "" && branch != "" {
			return errors.New("only one of --tag or --branch can be specified")
		}
		templatePath := string(template.AirBasic)
		if len(args) > 0 {
			if !template.IsGitRepoUrl(args[0]) {
				return errors.New("argument must be a Git repository URL; omit it to use the built-in quickstart")
			}
			templatePath = args[0]
		}
		if templatePath == string(template.AirBasic) && configFile != "" {
			return errors.New("--config-file cannot be used with air-basic: it has no template inputs")
		}
		if (templateDir != "" || tag != "" || branch != "") && !template.IsGitRepoUrl(templatePath) {
			return errors.New("--template-dir, --tag, and --branch require a Git repository URL")
		}
		resolvedOutputDir := outputDir
		if cmd.Flags().Changed("output-dir") && resolvedOutputDir == "" {
			resolvedOutputDir = "."
		}
		r := template.Resolver{
			TemplatePathOrUrl:      templatePath,
			ConfigFile:             configFile,
			OutputDir:              resolvedOutputDir,
			TemplateDir:            templateDir,
			Tag:                    tag,
			Branch:                 branch,
			AllowPlainGitDirectory: true,
		}
		ctx := cmd.Context()
		tmpl, err := r.Resolve(ctx)
		if err != nil {
			return err
		}
		defer tmpl.Reader.Cleanup(ctx)
		if err := tmpl.Writer.Materialize(ctx, tmpl.Reader); err != nil {
			return err
		}
		tmpl.Writer.WriteLocalBundleMarkers(ctx)
		tmpl.Writer.LogTelemetry(ctx)
		if root.OutputType(cmd) == flags.OutputJSON {
			return cmdio.Render(ctx, tmpl.Writer.InitResult())
		}
		return nil
	}
	return cmd
}

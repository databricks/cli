package aircmd

import (
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/template"
	"github.com/spf13/cobra"
)

const aiRuntimeCookbookURL = "https://github.com/databricks-solutions/ai-runtime-cookbook"

func newInitCommand() *cobra.Command {
	var outputDir, recipe, tag, branch string
	cmd := &cobra.Command{
		Use:   "init [GIT_URL]",
		Short: "Create the AI Runtime quickstart or copy a recipe from Git",
		Long: `Create an AI Runtime project. With neither GIT_URL nor --recipe, write the
built-in air-basic quickstart to python-quickstart/ with README.md, main.py,
and workload.yaml. No download or input prompts are required.

Use --recipe to copy a directory from the AI Runtime Cookbook, or pass GIT_URL
to copy from another Git repository. Files are copied as-is into a source-named
folder by default; with --output-dir, they go directly into that directory.

Explore more examples at ` + aiRuntimeCookbookURL + `.`,
		Example: `  databricks air init
  databricks air init --recipe getting-started/ray/train  # creates ./train from the AI Runtime Cookbook
  databricks air init https://github.com/my/repository --recipe examples/training`,
		Args:    root.MaximumNArgs(1),
		PreRunE: root.MustWorkspaceClient,
	}
	cmd.Flags().StringVar(&outputDir, "output-dir", "", "Directory to write the quickstart or copied files to")
	cmd.Flags().StringVar(&recipe, "recipe", "", "Directory to copy from the AI Runtime Cookbook, or from GIT_URL when given")
	cmd.Flags().StringVar(&tag, "tag", "", "Git tag to copy from")
	cmd.Flags().StringVar(&branch, "branch", "", "Git branch to copy from")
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
		} else if recipe != "" {
			templatePath = aiRuntimeCookbookURL
		}
		if (tag != "" || branch != "") && !template.IsGitRepoUrl(templatePath) {
			return errors.New("--branch and --tag require --recipe or a Git repository URL")
		}
		resolvedOutputDir := outputDir
		if cmd.Flags().Changed("output-dir") && resolvedOutputDir == "" {
			resolvedOutputDir = "."
		}
		r := template.Resolver{
			TemplatePathOrUrl: templatePath,
			OutputDir:         resolvedOutputDir,
			TemplateDir:       recipe,
			Tag:               tag,
			Branch:            branch,
			CopyGitDirectory:  true,
		}
		ctx := cmd.Context()
		tmpl, err := r.Resolve(ctx)
		if err != nil {
			return err
		}
		defer tmpl.Reader.Cleanup(ctx)
		if err := tmpl.Writer.Materialize(ctx, tmpl.Reader); err != nil {
			if missing, ok := errors.AsType[*template.GitDirectoryNotFoundError](err); ok && recipe != "" {
				return fmt.Errorf("--recipe %q does not exist in the repository", missing.Directory)
			}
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

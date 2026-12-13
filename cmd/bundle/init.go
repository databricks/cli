package bundle

import (
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/template"
	"github.com/spf13/cobra"
)

func newInitCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "init [TEMPLATE_PATH]",
		Short: "Initialize using a bundle template",
		Args:  root.MaximumNArgs(1),
		Long: fmt.Sprintf(`Initialize using a bundle template to get started quickly.

TEMPLATE_PATH optionally specifies which template to use. It can be one of the following:
%s
- a local file system path with a template directory
- a Git repository URL, e.g. https://github.com/my/repository

Examples:
  databricks bundle init default-python
  databricks bundle init app-appkit --config-file input.json  # {"project_name":"my-app"}

After initialization:
  databricks bundle deploy

See https://docs.databricks.com/en/dev-tools/bundles/templates.html for more information on templates.`, template.HelpDescriptions()),
	}

	var configFile string
	var outputDir string
	var templateDir string
	var tag string
	var branch string
	cmd.Flags().StringVar(&configFile, "config-file", "", "JSON file containing key value pairs of input parameters required for template initialization.")
	cmd.Flags().StringVar(&templateDir, "template-dir", "", "Directory path within a Git repository containing the template.")
	cmd.Flags().StringVar(&outputDir, "output-dir", "", "Directory to write the initialized template to.")
	cmd.Flags().StringVar(&tag, "tag", "", "Git tag to use for template initialization")
	cmd.Flags().StringVar(&branch, "branch", "", "Git branch to use for template initialization")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		// Refused before the workspace client opens the fake, so that nothing is written.
		if len(args) > 0 && args[0] == string(template.AppKitApp) {
			if err := refuseAppKitInFakeWorkspace(cmd); err != nil {
				return err
			}
		}
		return root.MustWorkspaceClient(cmd, args)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if tag != "" && branch != "" {
			return errors.New("only one of --tag or --branch can be specified")
		}
		ctx := cmd.Context()
		var templatePathOrUrl string
		// An empty argument (e.g. an unset variable in `bundle init "$TEMPLATE"`)
		// means no template was given, so it gets the same prompt as no argument.
		if len(args) > 0 && args[0] != "" {
			templatePathOrUrl = args[0]
		} else {
			selected, err := template.SelectTemplate(ctx)
			if errors.Is(err, template.ErrCustomSelected) {
				cmdio.LogString(ctx, "Please specify a path or Git repository to use a custom template.")
				cmdio.LogString(ctx, "See https://docs.databricks.com/en/dev-tools/bundles/templates.html to learn more about custom templates.")
				return nil
			}
			if err != nil {
				return err
			}
			templatePathOrUrl = string(selected)
		}
		if templatePathOrUrl == string(template.AppKitApp) {
			return runAppKitInit(cmd, appKitInitOptions{
				configFile:  configFile,
				outputDir:   outputDir,
				templateDir: templateDir,
				tag:         tag,
				branch:      branch,
			})
		}
		r := template.Resolver{
			TemplatePathOrUrl: templatePathOrUrl,
			ConfigFile:        configFile,
			OutputDir:         outputDir,
			TemplateDir:       templateDir,
			Tag:               tag,
			Branch:            branch,
		}

		tmpl, err := r.Resolve(ctx)
		if err != nil {
			return err
		}
		defer tmpl.Reader.Cleanup(ctx)

		err = tmpl.Writer.Materialize(ctx, tmpl.Reader)
		if err != nil {
			return err
		}
		tmpl.Writer.WriteLocalBundleMarkers(ctx)
		tmpl.Writer.LogTelemetry(ctx)

		// Gated on JSON output to keep the text output unchanged: the success
		// message is already printed by Materialize.
		if root.OutputType(cmd) == flags.OutputJSON {
			return cmdio.Render(ctx, tmpl.Writer.InitResult())
		}
		return nil
	}
	return cmd
}

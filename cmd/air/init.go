package aircmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/template"
	"github.com/spf13/cobra"
)

const aiRuntimeCookbookURL = "https://github.com/databricks-solutions/ai-runtime-cookbook"

// initSkillsHint follows a successful init. It prints the commands and does not
// run them: init must not call the aitools installer through the command tree.
const initSkillsHint = `
To read air skills:
databricks skills read databricks-ai-runtime

Install air skill globally:
databricks aitools install --scope global --skills-only --skills databricks-ai-runtime`

// Git messages for clone failures that a retry can fix. Any other clone
// failure (unknown repository, branch or tag) needs a different command.
var transientCloneFailures = []string{
	"Could not resolve host",
	// curl 8 reports a refused connection as "Couldn't connect to server".
	"Failed to connect to",
	"Connection timed out",
	"Connection refused",
	"Connection reset by peer",
	// Only 5xx: a 403 or 404 does not change on a retry.
	"The requested URL returned error: 5",
}

func isTransientCloneFailure(err error) bool {
	message := err.Error()
	return slices.ContainsFunc(transientCloneFailures, func(failure string) bool {
		return strings.Contains(message, failure)
	})
}

func newInitCommand() *cobra.Command {
	var outputDir, recipe, tag, branch string
	cmd := &cobra.Command{
		Use:   "init [GIT_URL]",
		Short: "Create the AI Runtime quickstart or copy a recipe from Git",
		Long: `Create an AI Runtime project. With no arguments, write the built-in air-basic
quickstart to python-quickstart/ with README.md, main.py, and workload.yaml.
This needs no authentication.

Use --recipe to copy a directory from the AI Runtime Cookbook.
Files are copied as-is into a source-named folder in the current directory, or
under --output-dir when specified.

Specify GIT_URL only to copy from a different repository, such as a cookbook
mirror on a self-hosted Git server or a fork of the cookbook. --recipe then
selects the directory in that repository.

Explore more examples at ` + aiRuntimeCookbookURL + `.`,
		Example: `  databricks air init
  databricks air init --recipe getting-started/ray/train  # creates ./train from the AI Runtime Cookbook
  databricks air init --recipe getting-started/ray/train --output-dir projects  # creates projects/train
  databricks air init https://git.example.com/ml/ai-runtime-cookbook --recipe getting-started/ray/train  # cookbook mirror or fork`,
		Args: func(cmd *cobra.Command, args []string) error {
			err := root.MaximumNArgs(1)(cmd, args)
			if err != nil && jsonOutput(cmd) {
				return renderInvalidArgs(cmd, err)
			}
			return err
		},
	}
	cmd.SetFlagErrorFunc(modelFlagErrorFunc)
	cmd.Flags().StringVar(&outputDir, "output-dir", "", "Parent directory for the quickstart or copied recipe")
	cmd.Flags().StringVar(&recipe, "recipe", "", "Directory to copy from the AI Runtime Cookbook, or from GIT_URL when given")
	cmd.Flags().StringVar(&tag, "tag", "", "Git tag to copy from")
	cmd.Flags().StringVar(&branch, "branch", "", "Git branch to copy from")
	var telemetryAuth *root.TelemetryAuth
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		if tag != "" && branch != "" {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, errors.New("only one of --tag or --branch can be specified"))
		}
		templatePath := string(template.AirBasic)
		if len(args) > 0 {
			if !template.IsGitRepoUrl(args[0]) {
				return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, errors.New("argument must be a Git repository URL; omit it to use the built-in quickstart"))
			}
			templatePath = args[0]
		} else if recipe != "" {
			templatePath = aiRuntimeCookbookURL
		}
		if (tag != "" || branch != "") && !template.IsGitRepoUrl(templatePath) {
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, errors.New("--branch and --tag require --recipe or a Git repository URL"))
		}
		r := template.Resolver{
			TemplatePathOrUrl: templatePath,
			OutputDir:         outputDir,
			TemplateDir:       recipe,
			Tag:               tag,
			Branch:            branch,
			CopyGitDirectory:  true,
		}
		result, err := r.Initialize(ctx)
		if err != nil {
			if _, ok := errors.AsType[*template.GitCloneError](err); ok && isTransientCloneFailure(err) {
				return renderError(ctx, cmd, "INTERNAL_ERROR", "TRANSIENT", true, err)
			}
			if missing, ok := errors.AsType[*template.GitDirectoryNotFoundError](err); ok && recipe != "" {
				err = fmt.Errorf("--recipe %q does not exist in the repository", missing.Directory)
			}
			return renderError(ctx, cmd, "INVALID_ARGS", "PERMANENT", false, err)
		}
		telemetryAuth.WaitAtExit = true
		if skills.Enabled(ctx) && !agent.NotAnAgent(ctx) {
			cmdio.LogString(ctx, initSkillsHint)
		}
		if root.OutputType(cmd) == flags.OutputJSON {
			return renderEnvelope(ctx, result)
		}
		return nil
	}
	telemetryAuth = root.WithTelemetryAuth(cmd)
	telemetryPreRun := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		// A copy on DBR can write to /Workspace, which needs the workspace
		// client. Elsewhere only telemetry uses it, so it stays optional.
		if (len(args) > 0 || recipe != "") && dbr.RunsOnRuntime(cmd.Context()) {
			if err := root.MustWorkspaceClient(cmd, args); err != nil {
				return renderWorkspaceClientError(cmd.Context(), cmd, err)
			}
			return nil
		}
		return telemetryPreRun(cmd, args)
	}
	return cmd
}

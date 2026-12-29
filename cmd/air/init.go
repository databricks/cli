package aircmd

import (
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdio"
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

func newInitCommand() *cobra.Command {
	var outputDir string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create an AI Runtime example and print out instructions",
		Long: `Create an AI Runtime project. Write the built-in air-basic quickstart to
python-quickstart/ with README.md, main.py, and workload.yaml, in the current
directory or under --output-dir when specified. This needs no authentication.

Explore more examples at ` + aiRuntimeCookbookURL + `.`,
		Example: `  databricks air init
  databricks air init --output-dir projects  # creates projects/python-quickstart`,
		Args: func(cmd *cobra.Command, args []string) error {
			err := root.NoArgs(cmd, args)
			if err != nil && jsonOutput(cmd) {
				return renderInvalidArgs(cmd, err)
			}
			return err
		},
	}
	cmd.SetFlagErrorFunc(modelFlagErrorFunc)
	cmd.Flags().StringVar(&outputDir, "output-dir", "", "Parent directory for the quickstart")
	var telemetryAuth *root.TelemetryAuth
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		r := template.Resolver{
			TemplatePathOrUrl: string(template.AirBasic),
			OutputDir:         outputDir,
		}
		result, err := r.Initialize(ctx)
		if err != nil {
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
	return cmd
}

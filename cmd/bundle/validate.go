package bundle

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/render"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

func renderJsonOutput(cmd *cobra.Command, b *bundle.Bundle) error {
	return renderConfigJSON(cmd, b, false)
}

// renderConfigJSON writes the configuration as JSON. With withResources, an empty
// resources section is written as {} rather than left out: loading the deployment state
// (summary) adds the resources section even when there are none.
func renderConfigJSON(cmd *cobra.Command, b *bundle.Bundle, withResources bool) error {
	if b == nil {
		return nil
	}
	redactedRoot, err := dresources.RedactSensitiveConfigValues(&b.Config)
	if err != nil {
		return err
	}
	cfg := redactedRoot.View().AsAny()
	if m, ok := cfg.(map[string]any); ok && withResources {
		if _, ok := m["resources"]; !ok {
			m["resources"] = map[string]any{}
		}
	}
	buf, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	_, _ = out.Write(buf)
	_, _ = out.Write([]byte{'\n'})
	return nil
}

func newValidateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate configuration",
		Long: `Validate bundle configuration for errors, warnings and recommendations.

Run validate before deploy to catch configuration issues early:
  databricks bundle validate                  # Validate default target
  databricks bundle validate --target prod    # Validate specific target
  databricks bundle validate --strict         # Fail on warnings

Validation checks the configuration syntax and schema, permissions etc.

Please run this command before deploying to ensure configuration quality.`,
		Args: root.NoArgs,
	}

	var includeLocations bool
	var strict bool
	cmd.Flags().BoolVar(&includeLocations, "include-locations", false, "Include location information in the output")
	cmd.Flags().MarkHidden("include-locations")
	cmd.Flags().BoolVar(&strict, "strict", false, "Treat warnings as errors")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
			Validate:         true,
			IncludeLocations: includeLocations,
		})
		ctx := cmd.Context()

		if err != nil && !errors.Is(err, root.ErrAlreadyPrinted) {
			logdiag.LogError(ctx, err)
			err = root.ErrAlreadyPrinted
		}

		// output before checking the error on purpose

		if root.OutputType(cmd) == flags.OutputText {
			err1 := render.RenderDiagnosticsSummary(ctx, cmd.OutOrStdout(), b)
			if err1 != nil {
				return err1
			}
		}

		if root.OutputType(cmd) == flags.OutputJSON {
			err1 := renderJsonOutput(cmd, b)
			if err1 != nil {
				return err1
			}
		}

		// In strict mode, treat warnings as errors.
		numWarnings := logdiag.NumWarnings(ctx)
		if err == nil && strict && numWarnings > 0 {
			prefix := ""
			if numWarnings == 1 {
				prefix = "1 warning was found"
			} else {
				prefix = fmt.Sprintf("%d warnings were found", numWarnings)
			}
			return fmt.Errorf("%s. Warnings are treated as errors in strict mode", prefix)
		}

		return err
	}

	return cmd
}

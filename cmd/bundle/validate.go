package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/canvas"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/render"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

// configForOutput returns the configuration of b as the JSON output shows it:
// with sensitive values redacted.
func configForOutput(b *bundle.Bundle) (any, error) {
	redactedRoot, err := dresources.RedactSensitiveConfigValues(&b.Config)
	if err != nil {
		return nil, err
	}
	converted, err := convert.FromTyped(redactedRoot, b.Config.Value())
	if err != nil {
		return nil, err
	}
	return converted.AsAny(), nil
}

func renderJsonOutput(cmd *cobra.Command, b *bundle.Bundle) error {
	if b == nil {
		return nil
	}
	config, err := configForOutput(b)
	if err != nil {
		return err
	}
	buf, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	_, _ = out.Write(buf)
	_, _ = out.Write([]byte{'\n'})
	return nil
}

// renderHTMLOutput prints the canvas of b: a self-contained page that draws
// the configuration, and plan if the command computed one.
func renderHTMLOutput(cmd *cobra.Command, b *bundle.Bundle, plan *deployplan.Plan) error {
	config, err := configForOutput(b)
	if err != nil {
		return err
	}
	data := canvas.Data{
		Command:    strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" "),
		CLIVersion: build.GetInfo().Version,
		Bundle:     config,
	}
	// A nil plan in the interface would be printed as "plan": null.
	if plan != nil {
		data.Plan = plan
	}
	return canvas.Render(cmd.OutOrStdout(), data)
}

// checkIncludeReferences rejects --include-references for an output format
// that has no place to show them.
func checkIncludeReferences(cmd *cobra.Command, includeReferences bool) error {
	if includeReferences && root.OutputType(cmd) == flags.OutputText {
		return errors.New("--include-references requires --output json")
	}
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
	var includeReferences bool
	var strict bool
	cmd.Flags().BoolVar(&includeLocations, "include-locations", false, "Include location information in the output")
	cmd.Flags().MarkHidden("include-locations")
	cmd.Flags().BoolVar(&includeReferences, "include-references", false, "Include information about ${...} references in the JSON output")
	cmd.Flags().MarkHidden("include-references")
	cmd.Flags().BoolVar(&strict, "strict", false, "Treat warnings as errors")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if err := checkIncludeReferences(cmd, includeReferences); err != nil {
			return err
		}

		b, err := utils.ProcessBundle(cmd, utils.ProcessOptions{
			Validate:          true,
			IncludeLocations:  includeLocations,
			IncludeReferences: includeReferences,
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

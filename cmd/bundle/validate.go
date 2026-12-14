package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/render"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

// renderJsonOutput writes the configuration as JSON. withVariableOrigins adds the
// __variable_origins key, which only summary exposes.
func renderJsonOutput(cmd *cobra.Command, b *bundle.Bundle, withVariableOrigins bool) error {
	if b == nil {
		return nil
	}
	redactedRoot, err := dresources.RedactSensitiveConfigValues(&b.Config)
	if err != nil {
		return err
	}
	converted, err := convert.FromTyped(redactedRoot, b.Config.Value())
	if err != nil {
		return err
	}
	tree := converted.AsAny()
	if withVariableOrigins {
		origins, err := variableOriginsOutput(b)
		if err != nil {
			return err
		}
		m, ok := tree.(map[string]any)
		if !ok {
			return errors.New("configuration root is not a map")
		}
		m["__variable_origins"] = origins
	}
	buf, err := json.MarshalIndent(tree, "", "  ")
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	_, _ = out.Write(buf)
	_, _ = out.Write([]byte{'\n'})
	return nil
}

// variableOriginsOutput returns the recorded variable origins with file paths relative
// to the bundle root, the same form __locations uses.
func variableOriginsOutput(b *bundle.Bundle) (map[string]variable.Provenance, error) {
	out := map[string]variable.Provenance{}
	for name, p := range b.Config.VariableProvenance() {
		winner, err := relativeOrigin(b.BundleRootPath, p.Winner)
		if err != nil {
			return nil, err
		}
		prov := variable.Provenance{Winner: winner}
		if p.ReplacedDefault != nil {
			rel, err := filepath.Rel(b.BundleRootPath, p.ReplacedDefault.File)
			if err != nil {
				return nil, err
			}
			replaced := *p.ReplacedDefault
			replaced.File = filepath.ToSlash(rel)
			prov.ReplacedDefault = &replaced
		}
		out[name] = prov
	}
	return out, nil
}

func relativeOrigin(root string, o variable.Origin) (variable.Origin, error) {
	if o.File == "" {
		return o, nil
	}
	rel, err := filepath.Rel(root, o.File)
	if err != nil {
		return o, err
	}
	o.File = filepath.ToSlash(rel)
	return o, nil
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
			err1 := renderJsonOutput(cmd, b, false)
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

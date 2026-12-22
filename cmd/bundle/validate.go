package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/loctable"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/render"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/spf13/cobra"
)

func renderJsonOutput(cmd *cobra.Command, b *bundle.Bundle) error {
	return renderConfigJSON(cmd, b, false, false)
}

// renderConfigJSON writes the configuration as JSON. With withResources, an empty
// resources section is written as {} rather than left out: loading the deployment state
// (summary) adds the resources section even when there are none. withVariableOrigins
// adds the __variable_origins key, which only summary exposes. The key is left out when
// no origin was recorded, so a bundle without variables prints what it did before.
func renderConfigJSON(cmd *cobra.Command, b *bundle.Bundle, withResources, withVariableOrigins bool) error {
	if b == nil {
		return nil
	}
	var origins map[string]variableProvenanceOutput
	if withVariableOrigins && b.Config.Locations != nil && len(b.Config.VariableProvenance()) > 0 {
		var err error
		// Runs before the conversion below, since it may add files to __locations.
		origins, err = variableOriginsOutput(b, b.Config.Locations)
		if err != nil {
			return err
		}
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
	if origins != nil {
		m, ok := cfg.(map[string]any)
		if !ok {
			return errors.New("configuration root is not a map")
		}
		m["__variable_origins"] = origins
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

// variableOriginOutput is a variable's winning input. Location is [file index, line,
// column] into __locations.files, as in __locations; inputs without a file, such as a
// flag, have none.
type variableOriginOutput struct {
	Kind     variable.OriginKind `json:"kind"`
	Location []int               `json:"location,omitempty"`
}

// variableProvenanceOutput is a variable's entry in __variable_origins. ReplacedDefault
// is [file index, line, column] like Location.
type variableProvenanceOutput struct {
	Winner          variableOriginOutput `json:"winner"`
	ReplacedDefault []int                `json:"replaced_default,omitempty"`
}

// variableOriginsOutput returns the recorded variable origins with positions that index
// into locs.Files. A file that __locations does not list, such as one that only holds a
// target lookup, is added at the end so the existing indexes stay valid.
func variableOriginsOutput(b *bundle.Bundle, locs *loctable.Locations) (map[string]variableProvenanceOutput, error) {
	index := map[string]int{}
	for i, file := range locs.Files {
		index[file] = i
	}
	position := func(file string, line, column int) ([]int, error) {
		if file == "" {
			return nil, nil
		}
		rel, err := loctable.RelativePath(b.BundleRootPath, file)
		if err != nil {
			return nil, err
		}
		i, ok := index[rel]
		if !ok {
			i = len(locs.Files)
			locs.Files = append(locs.Files, rel)
			index[rel] = i
		}
		return []int{i, line, column}, nil
	}

	provenance := b.Config.VariableProvenance()
	out := map[string]variableProvenanceOutput{}
	// Sorted, so files added to __locations get the same index on every run.
	for _, name := range slices.Sorted(maps.Keys(provenance)) {
		p := provenance[name]
		winner, err := position(p.Winner.File, p.Winner.Line, p.Winner.Column)
		if err != nil {
			return nil, err
		}
		entry := variableProvenanceOutput{Winner: variableOriginOutput{Kind: p.Winner.Kind, Location: winner}}
		if p.ReplacedDefault != nil {
			entry.ReplacedDefault, err = position(p.ReplacedDefault.File, p.ReplacedDefault.Line, p.ReplacedDefault.Column)
			if err != nil {
				return nil, err
			}
		}
		out[name] = entry
	}
	return out, nil
}

// checkIncludeReferences rejects --include-references for an output format
// that has no place to show them.
func checkIncludeReferences(cmd *cobra.Command, includeReferences bool) error {
	if includeReferences && root.OutputType(cmd) != flags.OutputJSON {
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

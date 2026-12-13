package root

import (
	"context"
	"fmt"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/spf13/cobra"
)

const envOutputFormat = "DATABRICKS_OUTPUT_FORMAT"

type outputFlag struct {
	output flags.Output
}

func initOutputFlag(cmd *cobra.Command) *outputFlag {
	f := outputFlag{
		output: flags.OutputText,
	}

	// Configure defaults from environment, if applicable.
	// If the provided value is invalid it is ignored. HTML is the output of a
	// few commands, never a default for all of them, so it is ignored as well.
	if v, ok := env.Lookup(cmd.Context(), envOutputFormat); ok {
		var fromEnv flags.Output
		if err := fromEnv.Set(v); err == nil && fromEnv != flags.OutputHTML {
			f.output = fromEnv
		}
	}

	cmd.PersistentFlags().VarP(&f.output, "output", "o", "output type: text or json")
	return &f
}

// annotationHTMLOutput marks a command that can print "--output html".
const annotationHTMLOutput = "output-html"

// SupportHTMLOutput lets cmd accept "--output html". Every other command
// rejects it before it runs.
func SupportHTMLOutput(cmd *cobra.Command) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[annotationHTMLOutput] = "true"
}

func OutputType(cmd *cobra.Command) flags.Output {
	f, ok := cmd.Flag("output").Value.(*flags.Output)
	if !ok {
		panic("output flag not defined")
	}

	return *f
}

func (f *outputFlag) initializeIO(ctx context.Context, cmd *cobra.Command) (context.Context, error) {
	if f.output == flags.OutputHTML && cmd.Annotations[annotationHTMLOutput] == "" {
		return ctx, fmt.Errorf("--output html is not supported by %q: accepted values are text and json", cmd.CommandPath())
	}

	var headerTemplate, template string
	if cmd.Annotations != nil {
		// rely on zeroval being an empty string
		template = cmd.Annotations["template"]
		headerTemplate = cmd.Annotations["headerTemplate"]
	}

	cmdIO := cmdio.NewIO(ctx, f.output, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), headerTemplate, template)
	ctx = cmdio.InContext(ctx, cmdIO)
	cmd.SetContext(ctx)
	return ctx, nil
}

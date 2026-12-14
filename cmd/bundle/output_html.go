package bundle

import (
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/canvas"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/internal/build"
	"github.com/spf13/cobra"
)

// renderHTMLOutput prints the canvas of b: a self-contained page that draws
// the configuration, and plan if the command computed one.
func renderHTMLOutput(cmd *cobra.Command, b *bundle.Bundle, plan *deployplan.Plan) error {
	config, err := configForOutput(b)
	if err != nil {
		return err
	}
	return canvas.Render(cmd.OutOrStdout(), canvas.Data{
		Command:    strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" "),
		CLIVersion: build.GetInfo().Version,
		Bundle:     config,
		Plan:       plan,
	})
}

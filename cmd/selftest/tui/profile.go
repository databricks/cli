package tui

import (
	"fmt"
	"io"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/spf13/cobra"
)

// profileEnvVars are the variables cmdio, lipgloss and termenv consult when
// deciding on color and background, so a mismatch in a live terminal can be
// traced. COLORFGBG is the termenv background fallback on terminals.
//
// Sources: NO_COLOR is https://no-color.org, CLICOLOR and CLICOLOR_FORCE are
// https://bixense.com/clicolors, and COLORTERM is
// https://github.com/termstandard/colors. The others are set by convention
// by terminals and CI systems, and termenv reads them as such.
var profileEnvVars = []string{
	"TERM", "COLORTERM", "CLICOLOR", "CLICOLOR_FORCE", "NO_COLOR",
	"COLORFGBG", "CI", "TERM_PROGRAM", "WT_SESSION",
}

func newProfileCmd() *cobra.Command {
	var queryBackground bool
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Print the color and prompt decisions cmdio makes for stdout and stderr",
		Long: `Print the color and prompt decisions cmdio makes for stdout and stderr.

By default the command only prints, so two builds can be compared without
the terminal's own replies in the output. --query-background adds the
dark-background decision, which sends an OSC 11 query to the terminal and
waits for the answer.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			w := cmd.OutOrStdout()
			// NO_COLOR only removes color; TERM=dumb also rules out prompts and
			// spinners, and the pager needs all three streams on a terminal. The
			// env block below has the raw values, this line the decisions.
			fmt.Fprintf(w, "interactive=%s prompt=%t pager=%t\n", cmdio.GetInteractiveMode(ctx), cmdio.IsPromptSupported(ctx), cmdio.IsPagerSupported(ctx))
			for _, s := range []struct {
				name string
				out  io.Writer
			}{
				{"stdout", cmd.OutOrStdout()},
				{"stderr", cmd.ErrOrStderr()},
			} {
				r, color := cmdio.NewRenderer(ctx, s.out)
				line := fmt.Sprintf("%s: supports_color=%t profile=%s", s.name, color, r.ColorProfile().Name())
				if queryBackground {
					line += fmt.Sprintf(" dark_background=%t", r.HasDarkBackground())
				}
				fmt.Fprintln(w, line)
			}
			fmt.Fprintln(w, "env:")
			for _, name := range profileEnvVars {
				value := env.Get(ctx, name)
				if value == "" {
					value = "(unset or empty)"
				}
				fmt.Fprintf(w, "  %s=%s\n", name, value)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&queryBackground, "query-background", false, "also print the dark-background decision; sends an OSC 11 query to the terminal")
	return cmd
}

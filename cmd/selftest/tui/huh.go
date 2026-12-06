package tui

import (
	"fmt"
	"strconv"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/databricks/cli/libs/apps/prompt"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

func newHuhCmd() *cobra.Command {
	var field string
	cmd := &cobra.Command{
		Use:   "huh",
		Short: "Run one huh form field with the appkit theme",
		Long: `Run one huh form field with the appkit theme and print the answer.

The field is built here, not by a libs/apps/prompt helper: those helpers each
set their own title, options and validation. Only prompt.AppkitTheme is shared,
so this checks the theme, not the production prompt flows.`,
		Args: cobra.NoArgs,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			switch field {
			case "input", "select", "confirm", "multiselect":
				return nil
			default:
				return fmt.Errorf("--field must be one of input, select, confirm, multiselect, got %q", field)
			}
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			theme := prompt.AppkitTheme()
			features := databricksFeatures[:5]
			options := make([]huh.Option[string], 0, len(features))
			for _, name := range features {
				options = append(options, huh.NewOption(name, name))
			}

			var (
				text   string
				choice string
				yes    bool
				picked []string
				group  huh.Field
			)
			switch field {
			case "input":
				group = huh.NewInput().Title("Enter a value").Value(&text)
			case "select":
				group = huh.NewSelect[string]().Title("Pick an item").Options(options...).Value(&choice)
			case "confirm":
				group = huh.NewConfirm().Title("Continue?").Value(&yes)
			case "multiselect":
				group = huh.NewMultiSelect[string]().Title("Pick items").Options(options...).Value(&picked)
			}

			// Run the field the way the prompts in libs/apps/prompt do, so the
			// form around it (no help footer, the theme on the field only) is
			// the one production draws.
			if err := group.WithTheme(theme).Run(); err != nil {
				return err
			}

			var answer string
			switch field {
			case "input":
				answer = text
			case "select":
				answer = choice
			case "confirm":
				answer = strconv.FormatBool(yes)
			case "multiselect":
				answer = fmt.Sprint(picked)
			}
			cmdio.LogString(ctx, "answer: "+answer)

			// Only the confirm field draws the theme's AdaptiveColor (the blurred
			// button), so only there did the form resolve the background. For the
			// other fields a query here would be the probe's own, so none is sent.
			if field == "confirm" {
				// The form resolved the color against the default renderer's
				// background while it drew; lipgloss caches that answer.
				dark := lipgloss.HasDarkBackground()
				cmdio.LogString(ctx, fmt.Sprintf("dark_background=%t (as the form resolved it)", dark))
				adaptive := theme.Focused.BlurredButton.GetForeground().(lipgloss.AdaptiveColor)
				resolved := adaptive.Light
				if dark {
					resolved = adaptive.Dark
				}
				cmdio.LogString(ctx, "blurred_button="+resolved+" (resolved)")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&field, "field", "input", "field type: input, select, confirm or multiselect")
	return cmd
}

package tui

import (
	"fmt"
	"strconv"

	"charm.land/huh/v2"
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
			// Record the background huh hands the theme: the form's program asks
			// the terminal (see cmdio.RunHuhField), so the probe sends no query
			// of its own and reports what the form resolved.
			appkit := prompt.AppkitTheme()
			var dark bool
			theme := huh.ThemeFunc(func(isDark bool) *huh.Styles {
				dark = isDark
				return appkit.Theme(isDark)
			})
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
			if err := cmdio.RunHuhField(ctx, group.WithTheme(theme)); err != nil {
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

			// Every field gets the background, but only the confirm field draws
			// the blurred button, the style that depends on it.
			if field == "confirm" {
				cmdio.LogString(ctx, fmt.Sprintf("dark_background=%t (as the form resolved it)", dark))
				fg := appkit.Theme(dark).Focused.BlurredButton.GetForeground()
				r, g, b, _ := fg.RGBA()
				cmdio.LogString(ctx, fmt.Sprintf("blurred_button=#%02x%02x%02x (resolved)", r>>8, g>>8, b>>8))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&field, "field", "input", "field type: input, select, confirm or multiselect")
	return cmd
}

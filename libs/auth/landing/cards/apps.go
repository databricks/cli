package cards

import "github.com/databricks/cli/libs/auth/landing"

var appsEntry = entry{
	eligible: func(c cardContext) bool {
		return c.workspace && hasQuotableProfile(c)
	},
	build: apps,
}

// apps returns the landing-page card introducing local Databricks Apps
// scaffolding. When c.profile is a non-default profile, the command includes a
// shell-quoted `-p <profile>` flag.
func apps(c cardContext) *landing.Card {
	flag, _ := profileFlag(c.goos, c.profile)
	return &landing.Card{
		Title:       "Build and preview apps locally",
		Description: "Scaffold a Databricks App and iterate before deploying to your workspace.",
		Icon: landing.Icon{
			FS:   iconFS,
			Path: "icons/apps.svg",
			Tone: landing.IconToneAccent,
		},
		Command: landing.Command{
			Prompt: shellPrompt(c.goos),
			Text:   "databricks apps init" + flag,
		},
		Note: "Follow the prompts to choose a template and start developing.",
		Links: []landing.Link{
			{
				Label: "Databricks Apps documentation",
				URL:   "https://docs.databricks.com/dev-tools/databricks-apps/index.html",
			},
		},
	}
}

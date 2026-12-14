package cards

import (
	"fmt"

	"github.com/databricks/cli/libs/auth/landing"
)

var bundlesEntry = entry{
	eligible: func(c cardContext) bool {
		return c.workspace && !c.inBundle && hasQuotableProfile(c)
	},
	build: bundles,
}

// bundles returns the landing-page card introducing Declarative Automation
// Bundles. When c.profile is a non-default profile, both the init command and
// the deploy note include a shell-quoted `-p <profile>` flag.
func bundles(c cardContext) *landing.Card {
	flag, _ := profileFlag(c.goos, c.profile)
	return &landing.Card{
		Title:       "Manage jobs and pipelines as code",
		Description: "Scaffold a Declarative Automation Bundle to version and deploy workspace resources.",
		Icon: landing.Icon{
			FS:   iconFS,
			Path: "icons/bundles.svg",
			Tone: landing.IconToneAccent,
		},
		Command: landing.Command{
			Prompt: shellPrompt(c.goos),
			Text:   "databricks bundle init" + flag,
		},
		Note: fmt.Sprintf("Then run `databricks bundle deploy%s`.", flag),
		Links: []landing.Link{
			{
				Label: "Declarative Automation Bundles documentation",
				URL:   "https://docs.databricks.com/dev-tools/bundles/index.html",
			},
		},
	}
}

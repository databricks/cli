package cards

import "github.com/databricks/cli/libs/auth/landing"

const genieCodeBinary = "genie"

var genieCodeEntry = entry{
	eligible: func(c cardContext) bool {
		return c.workspace && !c.agentDisabled && !c.hasGenie
	},
	build: genieCode,
}

// genieCode returns the landing-page card suggesting Genie Code CLI with the
// install command for c.goos.
func genieCode(c cardContext) *landing.Card {
	cmd := landing.Command{
		Prompt: "$",
		Text:   "curl -fsSL https://github.com/databricks/genie-code-cli/releases/latest/download/install.sh | bash",
	}
	if c.goos == "windows" {
		cmd = landing.Command{
			Prompt: "PS>",
			Text:   `powershell -ExecutionPolicy Bypass -c "irm https://github.com/databricks/genie-code-cli/releases/latest/download/install.ps1 | iex"`,
		}
	}
	return &landing.Card{
		Title:       "Run Genie Code in your terminal",
		Description: "Install Genie Code CLI to inspect Unity Catalog tables, edit local files, and run jobs.",
		Icon: landing.Icon{
			FS:   iconFS,
			Path: "icons/genie-code.svg",
			Tone: landing.IconToneAI,
		},
		Command: cmd,
		Note:    "After installing, run `genie` in your project folder.",
		Links: []landing.Link{
			{
				Label: "Genie Code CLI documentation",
				URL:   "https://docs.databricks.com/genie-code/genie-code-cli",
			},
		},
	}
}

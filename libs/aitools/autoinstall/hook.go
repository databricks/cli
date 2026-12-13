package autoinstall

import (
	"github.com/spf13/cobra"
)

// AskAtLogin, when set, is called by `databricks auth login` with its command
// and the name of the profile it saved, after it saved it. Where the question
// applies, it asks the user once per machine whether to install Databricks AI
// tools and keep them up to date; after a "yes", the post-command AutoUpdater
// after the same command installs them. A login that showed the question
// uploads its telemetry with that profile. Ctrl+C at the question makes that
// post-command hook return the signal. It needs the planning code of
// cmd/aitools, which cmd/auth must not import, so main.go sets it. It never
// fails the command and never writes to stdout.
var AskAtLogin func(cmd *cobra.Command, profile string)

// InstallsFor, when set, reports whether the post-command AutoUpdater after cmd
// may give the agent with this registry name Databricks AI tools. The install
// hint, printed before the command runs, is withheld then so the agent is not
// told to install what the same run installs. It reads only local state: the
// gate is looked up after the command, AutoUpdater is skipped when the command
// fails, and an install can fail, so the withheld hint prints when the command
// ends unless the agent has the tools by then. main.go sets it.
var InstallsFor func(cmd *cobra.Command, agentName string) bool

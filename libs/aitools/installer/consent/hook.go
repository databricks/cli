package consent

import (
	"github.com/spf13/cobra"
)

// InstallsFor, when set, reports whether the automatic update after cmd may
// give the agent with this registry name Databricks AI tools. The install
// hint, printed before the command runs, is withheld then so the agent is not
// told to install what the same run installs. It reads only local state: the
// gate is looked up after the command, the automatic update is skipped when
// the command fails, and an install can fail, so the withheld hint prints when
// the command ends unless the agent has the tools by then. main.go sets it.
var InstallsFor func(cmd *cobra.Command, agentName string) bool

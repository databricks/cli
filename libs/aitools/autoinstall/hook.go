package autoinstall

import (
	"os"

	"github.com/spf13/cobra"
)

// Run, when set, is called by the root command after a command succeeded. It
// runs auto-install, which needs the install and update code in cmd/aitools.
// cmd/root cannot import that package (cmd/aitools imports cmd/root), so
// main.go sets Run. Runs that don't start in main.go, such as in-process
// tests, leave it nil and never auto-install.
//
// Run returns the signal that stopped auto-install, if one did. The root
// command ends the CLI by it once it uploaded the telemetry and closed the log
// file.
var Run func(cmd *cobra.Command) os.Signal

// AskAtLogin, when set, is called by `databricks auth login` with its command
// and the name of the profile it saved, after it saved it. Where the question
// applies, it asks the user once per machine whether to install Databricks AI
// tools and keep them up to date, and installs them after a "yes"; the Run
// after the same command then does nothing. A login that showed the question
// uploads its telemetry with that profile. Ctrl+C at the question or during
// the install makes that Run return the signal. It needs the planning and
// install code of cmd/aitools, which cmd/auth must not import, so main.go sets
// it with Run. It never fails the command and never writes to stdout.
var AskAtLogin func(cmd *cobra.Command, profile string)

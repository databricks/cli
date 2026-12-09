package aitools

import (
	"github.com/spf13/cobra"
)

// RunDelegatedInstall runs `databricks aitools install` with args on a detached
// install command, for a command that installs on the user's behalf. The
// install keeps its own pre-run, prompts and errors. recordSkillsOnly says
// whether a --skills-only in args records the user's choice of raw skills (see
// newInstallCmd); a caller that adds --skills-only itself passes false, so
// update still moves those agents to the plugin.
func RunDelegatedInstall(cmd *cobra.Command, args []string, recordSkillsOnly bool) error {
	installCmd := newInstallCmd(recordSkillsOnly)
	installCmd.SetContext(cmd.Context())
	// Root prints the returned error; the detached command must not print it,
	// or its usage, a second time.
	installCmd.SilenceErrors = true
	installCmd.SilenceUsage = true
	installCmd.SetArgs(args)
	err := installCmd.Execute()
	// Root uploads telemetry from this command's context, so carry over
	// the auth config the install resolved on its own context.
	cmd.SetContext(installCmd.Context())
	return err
}

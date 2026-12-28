package aitools

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/cli/libs/versioncheck"
	"github.com/spf13/cobra"
)

func newAutoInstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auto-install",
		Short: "Turn the automatic installation of Databricks AI tools on or off",
		Long: `Turn the automatic installation of Databricks AI tools on or off.

At most once a day, or on the first run of a new CLI version, the CLI can
install the Databricks skills for the coding agents already on this machine, as
'databricks aitools install --scope=global --skills-only' does, or update an
existing installation, as 'databricks aitools update' does. An install runs no
coding agent's CLI: an agent that has the Databricks plugin keeps it as it is.
An update also updates, through the agent's own CLI, a Databricks plugin that
the CLI installed from the Databricks marketplace and that is older than the
latest release, except on Windows. Claude Code installs its plugin from
Anthropic's marketplace and updates it itself. It never runs in CI or on
Databricks Runtime, only touches the global scope, and asks nothing while it
runs.

After a "yes" to the question that 'databricks auth login' asks once, the CLI
installs right away as 'databricks aitools install --scope=global' does, with
the plugins. When a first global install (from 'auth login', 'aitools install',
or 'apps init') stops partway, a later automatic run gives the skills to the
agents that did not get them, and leaves an agent that was to get the plugin
for 'databricks aitools install'.

It runs only once the user agreed to it with 'databricks aitools auto-install
enable', a global-scope 'databricks aitools install', or a "yes" to the skills
prompt of 'databricks apps init' or to the question that 'databricks auth
login' asks once, or when it finds a global installation that the CLI made.
It stays off after 'databricks aitools auto-install disable', a global-scope
'databricks aitools uninstall', or a "no" to that prompt or that question,
until 'databricks aitools auto-install enable'. Setting
` + consent.EnvVar + ` to anything but a true value (true, 1, yes, on) turns
it off in that environment. Setting ` + skills.AgentFeaturesDisabledEnv + `
to a true value (true, 1, yes, on) also turns it off, along with the skills and
the aitools hints.`,
		RunE: root.ReportUnknownSubcommand,
	}
	cmd.AddCommand(newAutoInstallToggleCmd(true))
	cmd.AddCommand(newAutoInstallToggleCmd(false))
	return cmd
}

// newAutoInstallToggleCmd returns `auto-install enable` or `auto-install disable`.
func newAutoInstallToggleCmd(enable bool) *cobra.Command {
	use, short := "disable", "Turn off the automatic installation of Databricks AI tools"
	status, occasion := consent.OptedOut, protos.AitoolsConsentOccasionAutoInstallDisable
	if enable {
		use, short = "enable", "Turn on the automatic installation of Databricks AI tools"
		status, occasion = consent.Given, protos.AitoolsConsentOccasionAutoInstallEnable
	}
	return uploadsTelemetry(&cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			previous, err := consent.Set(ctx, status)
			if err != nil {
				return fmt.Errorf("failed to save the auto-install setting: %w", err)
			}
			consent.Log(ctx, occasion, status, previous)
			// A run that logged nothing does not wait (see pendingAuth.apply).
			waitForTelemetryAuth(ctx)
			printAutoInstallSetting(ctx, enable)
			return nil
		},
	})
}

// printAutoInstallSetting confirms the stored setting. An enable that the
// environment still overrides says so, rather than looking like it worked.
func printAutoInstallSetting(ctx context.Context, enabled bool) {
	if !enabled {
		cmdio.LogString(ctx, "Automatic installation of Databricks AI tools is disabled.")
		return
	}
	cmdio.LogString(ctx, "Automatic installation of Databricks AI tools is enabled.")
	// One warning covers both variables, so unsetting only one is not taken for a fix.
	var overrides []string
	if consent.EnvOptedOut(ctx) {
		overrides = append(overrides, consent.EnvVar)
	}
	if skills.AgentFeaturesDisabled(ctx) {
		overrides = append(overrides, skills.AgentFeaturesDisabledEnv)
	}
	switch len(overrides) {
	case 0:
	case 1:
		cmdio.LogString(ctx, cmdio.Yellow(ctx, overrides[0]+" still disables it in this environment; unset it to let it run."))
	default:
		cmdio.LogString(ctx, cmdio.Yellow(ctx, strings.Join(overrides, " and ")+" still disable it in this environment; unset both to let it run."))
	}
	if agent.NotAnAgent(ctx) {
		cmdio.LogString(ctx, cmdio.Yellow(ctx, agent.NotAnAgentEnv+" still stops it in this environment; unset it to let it run."))
	}
}

// IsAutoUpdateExempt reports whether c never triggers auto-install: the
// commands the new-release notice skips (`version` is how a user checks what
// was just installed; help and shell completion output is read by machines or
// shown on every keystroke), the credential helpers that other tools call for
// a token, and the aitools commands, which manage the tools explicitly.
//
// Runs without a terminal and runs with JSON output are not skipped, unlike
// for the notice: coding agents run the CLI that way, and they are what the
// tools are for. Auto-install writes nothing to stdout.
func IsAutoUpdateExempt(c *cobra.Command) bool {
	if versioncheck.IsExemptCommand(c) || agents.IsCredentialHelperCommand(c) {
		return true
	}
	for cur := c; cur != nil; cur = cur.Parent() {
		if cur.Name() == "aitools" {
			return true
		}
	}
	return false
}

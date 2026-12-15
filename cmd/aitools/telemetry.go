package aitools

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

// instrumentCommand makes an aitools subcommand log its STARTED and FINISHED
// funnel events, and resolves auth best-effort so they can upload at exit.
// The end of a run does not wait for an unfinished resolution (the events
// upload only if it has already finished) unless RunE calls
// waitForTelemetryAuth, once the run gets past its cheap early exits.
func instrumentCommand(cmd *cobra.Command, command protos.AitoolsCommand) *cobra.Command {
	runE := cmd.RunE
	// A command can resolve the skills release once per scope; one lookup of
	// the latest release serves them all.
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		cmd.SetContext(skills.WithLatestReleaseMemo(cmd.Context()))
		return runE(cmd, args)
	}
	cmd.RunE = withCommandFunnel(command, cmd.RunE)
	return uploadsTelemetry(cmd)
}

// uploadsTelemetry makes cmd resolve auth best-effort so the events it logs
// can upload at exit. The end of a run does not wait for an unfinished
// resolution unless RunE calls waitForTelemetryAuth.
func uploadsTelemetry(cmd *cobra.Command) *cobra.Command {
	runE := cmd.RunE
	var auth *root.TelemetryAuth
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		cmd.SetContext(context.WithValue(cmd.Context(), telemetryAuthKey{}, auth))
		return runE(cmd, args)
	}
	auth = root.WithTelemetryAuth(cmd)
	return cmd
}

type telemetryAuthKey struct{}

// waitForTelemetryAuth makes the end of an instrumented run wait for the auth
// resolution within root.TelemetryAuthBudget, as install does past its plan
// confirmation. Only the RunE of a command wrapped by instrumentCommand or
// uploadsTelemetry calls it.
func waitForTelemetryAuth(ctx context.Context) {
	ctx.Value(telemetryAuthKey{}).(*root.TelemetryAuth).WaitAtExit = true
}

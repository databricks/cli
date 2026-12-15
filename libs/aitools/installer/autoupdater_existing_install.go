package installer

import (
	"context"

	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// consentExistingInstall stores the consent of a machine whose user never
// answered but has a global installation that the CLI made (see
// existingInstallConsents). in is a run past checkEnvironment. in.State gets
// the stored consent.
func consentExistingInstall(ctx context.Context, in *inputs) {
	if !existingInstallConsents(ctx, *in) {
		return
	}
	previous, err := consent.GiveIfUnknown(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not save the state: %v", err)
		return
	}
	consent.Log(ctx, protos.AitoolsConsentOccasionExistingInstall, consent.Given, previous)
	// An opt-out stored since the state was read stays, and the run settles
	// the version for it.
	if previous == consent.OptedOut {
		in.State.OptedOut = true
	} else {
		in.State.Consented = true
	}
}

// existingInstallConsents reports whether the run in counts a global
// installation that the CLI made (one with install state) as the consent of a
// user who never answered: the user installed the tools, so auto-install keeps
// them up to date. Skills without install state may be the user's own copies,
// and a project installation belongs to the project, so neither counts. A run
// in CI or with auto-install turned off in the environment does not count it.
// It only reads.
func existingInstallConsents(ctx context.Context, in inputs) bool {
	if in.CI || in.OptedOut || in.State.Consent() != consent.Unknown {
		return false
	}
	globalDir, err := GlobalSkillsDir(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not look for an installation: %v", err)
		return false
	}
	existing, err := LoadState(globalDir)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not look for an installation: %v", err)
		return false
	}
	return existing != nil
}

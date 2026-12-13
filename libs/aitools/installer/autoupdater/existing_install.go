package autoupdater

import (
	"context"

	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// consentExistingInstall stores the consent of a machine whose user never
// answered but has a global installation that the CLI made (see
// existingInstallConsents). in.State gets the stored consent.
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
// user who never answered. It only reads.
func existingInstallConsents(ctx context.Context, in inputs) bool {
	if in.CI || in.EnvOptOut || in.State.Consent() != consent.Unknown {
		return false
	}
	globalDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not look for an installation: %v", err)
		return false
	}
	existing, err := installer.LoadState(globalDir)
	if err != nil {
		log.Debugf(ctx, "auto-install: could not look for an installation: %v", err)
		return false
	}
	return existing != nil
}

package installer

import "github.com/databricks/cli/libs/telemetry/protos"

// Caller is what asks for an install. It decides the consent event (when the
// install stores consent) and the install event that the install logs.
type Caller int

const (
	// CallerInstallCommand is `databricks aitools install`.
	CallerInstallCommand Caller = iota + 1
	// CallerAuthLogin is the install after a "yes" at the question of
	// `databricks auth login`.
	CallerAuthLogin
	// CallerAppsInit is the install after a "yes" at the question of
	// `databricks apps init`.
	CallerAppsInit
	// callerAutoUpdater is the repair of AutoUpdater. It installs under the
	// run lock that AutoUpdater holds, and only after the user consented, so
	// it stores no consent.
	callerAutoUpdater
)

// validRunCaller reports whether c is a caller accepted by Installer.Run.
func (c Caller) validRunCaller() bool {
	switch c {
	case CallerInstallCommand, CallerAuthLogin, CallerAppsInit:
		return true
	default:
		return false
	}
}

// consentOccasion returns the occasion of the consent event that a global
// install for c logs, and false when the install does not store consent.
func (c Caller) consentOccasion() (protos.AitoolsConsentOccasion, bool) {
	switch c {
	case CallerInstallCommand:
		return protos.AitoolsConsentOccasionInstall, true
	default:
		return "", false
	}
}

// installEvent returns the trigger of the install event that an install for c
// logs, and false for a caller that logs none.
func (c Caller) installEvent() (protos.AitoolsInstallTrigger, bool) {
	switch c {
	case CallerInstallCommand:
		return "", true
	case CallerAuthLogin, callerAutoUpdater:
		// The install after a "yes" at login keeps the trigger it had when
		// the auto-updater made it.
		return protos.AitoolsInstallTriggerAutoFirstRun, true
	case CallerAppsInit:
		// The install of apps init has never logged an install event.
		return "", false
	default:
		return "", false
	}
}

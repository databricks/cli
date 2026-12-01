package autoinstall

import (
	"testing"

	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
)

// Each occasion with each previous consent: a question logs whatever its
// answer; a global install and an existing installation log only where the
// user never answered, which is where they store the consent; the commands
// that turn auto-install on or off log where they changed the consent.
func TestLogConsent(t *testing.T) {
	const (
		unknown   = ConsentUnknown
		consented = ConsentGiven
		optedOut  = ConsentOptedOut
	)
	tests := []struct {
		occasion protos.AitoolsConsentOccasion
		answer   Consent
		previous Consent
		logged   bool
	}{
		{protos.AitoolsConsentOccasionAuthLoginQuestion, consented, unknown, true},
		{protos.AitoolsConsentOccasionAuthLoginQuestion, optedOut, unknown, true},
		{protos.AitoolsConsentOccasionAuthLoginQuestion, unknown, unknown, true},
		// An opt-out stored while the question waited stays.
		{protos.AitoolsConsentOccasionAuthLoginQuestion, consented, optedOut, true},

		{protos.AitoolsConsentOccasionAppsInitQuestion, consented, unknown, true},
		{protos.AitoolsConsentOccasionAppsInitQuestion, consented, consented, true},
		{protos.AitoolsConsentOccasionAppsInitQuestion, consented, optedOut, true},
		{protos.AitoolsConsentOccasionAppsInitQuestion, optedOut, consented, true},
		{protos.AitoolsConsentOccasionAppsInitQuestion, optedOut, optedOut, true},
		{protos.AitoolsConsentOccasionAppsInitQuestion, unknown, consented, true},

		{protos.AitoolsConsentOccasionInstall, consented, unknown, true},
		{protos.AitoolsConsentOccasionInstall, consented, consented, false},
		{protos.AitoolsConsentOccasionInstall, consented, optedOut, false},

		{protos.AitoolsConsentOccasionExistingInstall, consented, unknown, true},
		{protos.AitoolsConsentOccasionExistingInstall, consented, consented, false},
		{protos.AitoolsConsentOccasionExistingInstall, consented, optedOut, false},

		{protos.AitoolsConsentOccasionAutoInstallEnable, consented, unknown, true},
		{protos.AitoolsConsentOccasionAutoInstallEnable, consented, optedOut, true},
		{protos.AitoolsConsentOccasionAutoInstallEnable, consented, consented, false},

		{protos.AitoolsConsentOccasionAutoInstallDisable, optedOut, unknown, true},
		{protos.AitoolsConsentOccasionAutoInstallDisable, optedOut, consented, true},
		{protos.AitoolsConsentOccasionAutoInstallDisable, optedOut, optedOut, false},

		{protos.AitoolsConsentOccasionUninstall, optedOut, unknown, true},
		{protos.AitoolsConsentOccasionUninstall, optedOut, consented, true},
		{protos.AitoolsConsentOccasionUninstall, optedOut, optedOut, false},
	}
	answers := map[Consent]protos.AitoolsConsentAnswer{
		consented: protos.AitoolsConsentAnswerConsented,
		optedOut:  protos.AitoolsConsentAnswerOptedOut,
		unknown:   protos.AitoolsConsentAnswerUnanswered,
	}
	stored := map[Consent]protos.AitoolsStoredConsent{
		consented: protos.AitoolsStoredConsentConsented,
		optedOut:  protos.AitoolsStoredConsentOptedOut,
		unknown:   protos.AitoolsStoredConsentUnknown,
	}
	for _, tc := range tests {
		ctx := telemetry.WithNewLogger(t.Context())

		LogConsent(ctx, tc.occasion, tc.answer, tc.previous)

		msg := []any{"%s, answer %d, previous %d", tc.occasion, tc.answer, tc.previous}
		if !tc.logged {
			assert.Empty(t, telemetry.BufferedEvents(ctx), msg...)
			continue
		}
		assert.Equal(t, []protos.DatabricksCliLog{{AitoolsConsentEvent: &protos.AitoolsConsentEvent{
			Occasion: tc.occasion,
			Answer:   answers[tc.answer],
			Previous: stored[tc.previous],
		}}}, telemetry.BufferedEvents(ctx), msg...)
	}
}

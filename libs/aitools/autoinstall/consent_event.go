package autoinstall

import (
	"context"

	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// LogConsent logs the consent event of occasion (see
// protos.AitoolsConsentEvent), when consentLogged says the occasion logs one.
// answer is the user's answer, ConsentUnknown for a question that got none, or
// the consent that the occasion stands for; previous is the consent stored
// before. The root command uploads the event at exit when the command resolved
// auth.
func LogConsent(ctx context.Context, occasion protos.AitoolsConsentOccasion, answer, previous Consent) {
	if !consentLogged(occasion, answer, previous) {
		return
	}
	telemetry.Log(ctx, protos.DatabricksCliLog{
		AitoolsConsentEvent: &protos.AitoolsConsentEvent{
			Occasion: occasion,
			Answer:   answer.answerType(),
			Previous: previous.storedType(),
		},
	})
}

// consentLogged reports whether occasion logs the consent event: a question
// whatever its answer, any other occasion only when it changed the stored
// consent. A global install and an existing installation store the consent
// only where the user never answered (see GiveConsentIfUnknown); the commands
// that turn auto-install on or off store their answer over any other.
func consentLogged(occasion protos.AitoolsConsentOccasion, answer, previous Consent) bool {
	switch occasion {
	case protos.AitoolsConsentOccasionAuthLoginQuestion, protos.AitoolsConsentOccasionAppsInitQuestion:
		return true
	case protos.AitoolsConsentOccasionInstall, protos.AitoolsConsentOccasionExistingInstall:
		return previous == ConsentUnknown
	default:
		return answer != previous
	}
}

// answerType returns the telemetry answer of c, the answer to a question or
// what an occasion stands for.
func (c Consent) answerType() protos.AitoolsConsentAnswer {
	switch c {
	case ConsentGiven:
		return protos.AitoolsConsentAnswerConsented
	case ConsentOptedOut:
		return protos.AitoolsConsentAnswerOptedOut
	default:
		return protos.AitoolsConsentAnswerUnanswered
	}
}

// storedType returns the telemetry value of c as the stored consent.
func (c Consent) storedType() protos.AitoolsStoredConsent {
	switch c {
	case ConsentGiven:
		return protos.AitoolsStoredConsentConsented
	case ConsentOptedOut:
		return protos.AitoolsStoredConsentOptedOut
	default:
		return protos.AitoolsStoredConsentUnknown
	}
}

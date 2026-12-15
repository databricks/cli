package consent

import (
	"context"

	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// Log logs the consent event of occasion (see
// protos.AitoolsConsentEvent), when logged says the occasion logs one.
// answer is the user's answer, Unknown for a question that got none, or
// the consent that the occasion stands for; previous is the consent stored
// before. The root command uploads the event at exit when the command resolved
// auth.
func Log(ctx context.Context, occasion protos.AitoolsConsentOccasion, answer, previous Status) {
	if !logged(occasion, answer, previous) {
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

// logged reports whether occasion logs the consent event: a question
// whatever its answer, any other occasion only when it changed the stored
// consent. A global install and an existing installation store the consent
// only where the user never answered (see GiveIfUnknown); the commands
// that turn auto-install on or off store their answer over any other.
func logged(occasion protos.AitoolsConsentOccasion, answer, previous Status) bool {
	switch occasion {
	case protos.AitoolsConsentOccasionAuthLoginQuestion, protos.AitoolsConsentOccasionAppsInitQuestion:
		return true
	case protos.AitoolsConsentOccasionInstall, protos.AitoolsConsentOccasionExistingInstall:
		return previous == Unknown
	default:
		return answer != previous
	}
}

// answerType returns the telemetry answer of c, the answer to a question or
// what an occasion stands for.
func (c Status) answerType() protos.AitoolsConsentAnswer {
	switch c {
	case Given:
		return protos.AitoolsConsentAnswerConsented
	case OptedOut:
		return protos.AitoolsConsentAnswerOptedOut
	default:
		return protos.AitoolsConsentAnswerUnanswered
	}
}

// storedType returns the telemetry value of c as the stored consent.
func (c Status) storedType() protos.AitoolsStoredConsent {
	switch c {
	case Given:
		return protos.AitoolsStoredConsentConsented
	case OptedOut:
		return protos.AitoolsStoredConsentOptedOut
	default:
		return protos.AitoolsStoredConsentUnknown
	}
}

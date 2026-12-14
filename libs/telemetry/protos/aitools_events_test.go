package protos

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The lumberjack proto keys fields in snake_case; a wrong tag is dropped
// silently on ingestion. This pins the wire keys of the new aitools events,
// including the measurable zeros that must not be omitted.
func TestAitoolsEventsWireKeys(t *testing.T) {
	b, err := json.Marshal(DatabricksCliLog{
		AitoolsHintEvent: &AitoolsHintEvent{HintKind: AitoolsHintKindInstallText},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"aitools_hint_event":{"hint_kind":"INSTALL_TEXT"}}`, string(b))

	b, err = json.Marshal(DatabricksCliLog{
		AitoolsHintEvent: &AitoolsHintEvent{HintKind: AitoolsHintKindSkillsListText},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"aitools_hint_event":{"hint_kind":"SKILLS_LIST_TEXT"}}`, string(b))

	b, err = json.Marshal(DatabricksCliLog{
		AitoolsCommandEvent: &AitoolsCommandEvent{
			Command: AitoolsCommandList,
			Stage:   AitoolsCommandStageStarted,
		},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"aitools_command_event":{"command":"LIST","stage":"STARTED","interactive":false}}`, string(b))

	b, err = json.Marshal(AitoolsCommandEvent{
		Command:       AitoolsCommandInstall,
		Stage:         AitoolsCommandStageFinished,
		Outcome:       AitoolsCommandOutcomeFailure,
		ErrorCategory: AitoolsErrorCategoryNetwork,
		Interactive:   true,
		InstallMode:   AitoolsInstallModeDefault,
		Agents:        []AitoolsAgentType{AitoolsAgentTypeCodex},
		Scope:         AitoolsInstallScopeGlobal,
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"command":"INSTALL","stage":"FINISHED","outcome":"FAILURE","error_category":"NETWORK",
		"interactive":true,"install_mode":"DEFAULT","agents":["CODEX"],"scope":"GLOBAL"}`, string(b))

	b, err = json.Marshal(DatabricksCliLog{
		AitoolsConsentEvent: &AitoolsConsentEvent{
			Occasion: AitoolsConsentOccasionAuthLoginQuestion,
			Answer:   AitoolsConsentAnswerUnanswered,
			Previous: AitoolsStoredConsentUnknown,
		},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"aitools_consent_event":{"occasion":"AUTH_LOGIN_QUESTION","answer":"UNANSWERED","previous":"UNKNOWN"}}`, string(b))

	b, err = json.Marshal(DatabricksCliLog{
		AitoolsAutoInstallEvent: &AitoolsAutoInstallEvent{
			Outcome:       AitoolsAutoInstallOutcomeInstalled,
			HoldoutArm:    AitoolsHoldoutArmTreatment,
			FromRelease:   "0.3.0",
			ToRelease:     "0.4.0",
			LatestRelease: "0.4.0",
		},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"aitools_auto_install_event":{"outcome":"INSTALLED","holdout_arm":"TREATMENT","interactive":false,
		"from_release":"0.3.0","to_release":"0.4.0","latest_release":"0.4.0"}}`, string(b))

	b, err = json.Marshal(DatabricksCliLog{
		AitoolsAutoInstallEvent: &AitoolsAutoInstallEvent{
			Outcome:    AitoolsAutoInstallOutcomeInstalled,
			HoldoutArm: AitoolsHoldoutArmTreatment,
		},
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"aitools_auto_install_event":{"outcome":"INSTALLED","holdout_arm":"TREATMENT","interactive":false}}`, string(b))
}

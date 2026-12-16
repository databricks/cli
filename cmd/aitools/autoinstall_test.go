package aitools

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// consentEvent returns the consent event of occasion with answer and previous.
func consentEvent(occasion protos.AitoolsConsentOccasion, answer protos.AitoolsConsentAnswer, previous protos.AitoolsStoredConsent) protos.DatabricksCliLog {
	return protos.DatabricksCliLog{AitoolsConsentEvent: &protos.AitoolsConsentEvent{Occasion: occasion, Answer: answer, Previous: previous}}
}

// consentEvents returns the consent events buffered on ctx, without the other
// events of the run.
func consentEvents(ctx context.Context) []protos.DatabricksCliLog {
	var out []protos.DatabricksCliLog
	for _, e := range telemetry.BufferedEvents(ctx) {
		if e.AitoolsConsentEvent != nil {
			out = append(out, e)
		}
	}
	return out
}

// enable and disable log the consent event when they change the stored
// consent, and nothing when it already was what they store.
func TestAutoInstallToggleLogsTheConsentEvent(t *testing.T) {
	tests := []struct {
		name   string
		enable bool
		prior  autoinstall.Consent
		// wantPrevious is the previous consent of the event; empty when the
		// run logs none.
		wantPrevious protos.AitoolsStoredConsent
	}{
		{name: "enable on a machine whose user never answered", enable: true, wantPrevious: protos.AitoolsStoredConsentUnknown},
		{name: "enable after an opt-out", enable: true, prior: autoinstall.ConsentOptedOut, wantPrevious: protos.AitoolsStoredConsentOptedOut},
		{name: "enable after a consent", enable: true, prior: autoinstall.ConsentGiven},
		{name: "disable on a machine whose user never answered", wantPrevious: protos.AitoolsStoredConsentUnknown},
		{name: "disable after a consent", prior: autoinstall.ConsentGiven, wantPrevious: protos.AitoolsStoredConsentConsented},
		{name: "disable after an opt-out", prior: autoinstall.ConsentOptedOut},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateCommandEnv(t)
			if tc.prior != autoinstall.ConsentUnknown {
				_, err := autoinstall.SetConsent(t.Context(), tc.prior)
				require.NoError(t, err)
			}

			ctx, _, err := runWithTelemetry(t, newAutoInstallToggleCmd(tc.enable))
			require.NoError(t, err)

			occasion, answer, stored := protos.AitoolsConsentOccasionAutoInstallDisable, protos.AitoolsConsentAnswerOptedOut, autoinstall.ConsentOptedOut
			if tc.enable {
				occasion, answer, stored = protos.AitoolsConsentOccasionAutoInstallEnable, protos.AitoolsConsentAnswerConsented, autoinstall.ConsentGiven
			}
			var want []protos.DatabricksCliLog
			if tc.wantPrevious != "" {
				want = append(want, consentEvent(occasion, answer, tc.wantPrevious))
			}
			assert.Equal(t, want, consentEvents(ctx))
			assert.Len(t, telemetry.BufferedEvents(ctx), len(want), "the run logs no other event")
			state, err := autoinstall.Load(ctx)
			require.NoError(t, err)
			assert.Equal(t, stored, state.Consent())
		})
	}
}

// A run that logged the event waits for the telemetry auth within the budget,
// as install does past its plan confirmation, so the event can upload. The
// resolution finishes only some time after the setting is stored. A run that
// logged nothing does not wait.
func TestAutoInstallToggleWaitsForTelemetryAuth(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prior    autoinstall.Consent
		wantWait bool
	}{
		{name: "a change", prior: autoinstall.ConsentOptedOut, wantWait: true},
		{name: "no change", prior: autoinstall.ConsentGiven},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateCommandEnv(t)
			_, err := autoinstall.SetConsent(t.Context(), tc.prior)
			require.NoError(t, err)
			release := blockTelemetryAuth(t)
			if tc.wantWait {
				time.AfterFunc(200*time.Millisecond, release)
			}

			ctx, took, err := runWithTelemetry(t, newAutoInstallToggleCmd(true))
			require.NoError(t, err)
			assert.Equal(t, tc.wantWait, cmdctx.HasConfigUsed(ctx), "the resolved config reaches the upload")
			assert.Less(t, took, 5*time.Second)
		})
	}
}

// enable says when DATABRICKS_CLI_DISABLE_AGENT_FEATURES still turns auto-install
// off, as it does for DATABRICKS_AITOOLS_AUTO_INSTALL; unset, it says nothing
// about it.
func TestPrintAutoInstallSettingAgentFeaturesDisabled(t *testing.T) {
	const warning = "DATABRICKS_CLI_DISABLE_AGENT_FEATURES still disables it in this environment; unset it to let it run."

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = env.Set(ctx, skills.AgentFeaturesDisabledEnv, "")
	printAutoInstallSetting(ctx, true)
	assert.NotContains(t, stderr.String(), skills.AgentFeaturesDisabledEnv)

	ctx, stderr = cmdio.NewTestContextWithStderr(t.Context())
	ctx = env.Set(ctx, skills.AgentFeaturesDisabledEnv, "1")
	printAutoInstallSetting(ctx, true)
	assert.Contains(t, stderr.String(), "Automatic installation of Databricks AI tools is enabled.")
	assert.Contains(t, stderr.String(), warning)
}

// With both variables set, one warning names both, so unsetting only one of
// them is not taken for a fix.
func TestPrintAutoInstallSettingBothOverrides(t *testing.T) {
	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	ctx = env.Set(ctx, autoinstall.EnvVar, "false")
	ctx = env.Set(ctx, skills.AgentFeaturesDisabledEnv, "1")
	printAutoInstallSetting(ctx, true)
	assert.Contains(t, stderr.String(), autoinstall.EnvVar+" and "+skills.AgentFeaturesDisabledEnv+
		" still disable it in this environment; unset both to let it run.")
	assert.NotContains(t, stderr.String(), "unset it to let it run")
}

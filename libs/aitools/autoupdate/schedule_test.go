package autoupdate

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScheduleTransitionsPreserveConsentFields(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	base := autoinstall.State{Consented: true, ConsentAsked: true}

	for name, op := range map[string]func(*autoinstall.State){
		"settle":      func(s *autoinstall.State) { applyRecord(s, "1.30.0", 0, "m", at) },
		"attempt":     func(s *autoinstall.State) { applyStartAttempt(s, "1.30.0", 1, "m", at) },
		"gateFailure": func(s *autoinstall.State) { applyGateFailure(s, "1.30.0", "m", at) },
		"unfinished":  func(s *autoinstall.State) { applyUnfinished(s, "1.30.0", "m", at) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := base
			op(&s)
			assert.True(t, s.Consented)
			assert.True(t, s.ConsentAsked)
			assert.False(t, s.OptedOut)
		})
	}
}

func TestNextAttempt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	recent := now.Add(-time.Hour)
	stale := now.Add(-CheckInterval)

	assert.Equal(t, 1, nextAttempt(autoinstall.State{}, "1.30.0", now))
	assert.Equal(t, 1, nextAttempt(autoinstall.State{LastVersion: "1.29.0", Attempts: 2, LastAttempt: recent}, "1.30.0", now))
	assert.Equal(t, 3, nextAttempt(autoinstall.State{LastVersion: "1.30.0", Attempts: 2, LastAttempt: recent}, "1.30.0", now))
	assert.Equal(t, 2, nextAttempt(autoinstall.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: now.Add(time.Hour)}, "1.30.0", now))
	assert.Equal(t, 1, nextAttempt(autoinstall.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: recent}, "1.30.0", now))
	assert.Equal(t, 1, nextAttempt(autoinstall.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: recent}, "1.30.0", now))
	assert.Equal(t, 1, nextAttempt(autoinstall.State{LastVersion: "1.30.0", Attempts: 2, LastAttempt: stale}, "1.30.0", now))
}

func TestSchedulePersistence(t *testing.T) {
	t.Parallel()
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*60*60))

	id, err := saveID(ctx, "first")
	require.NoError(t, err)
	assert.Equal(t, "first", id)
	id, err = saveID(ctx, "second")
	require.NoError(t, err)
	assert.Equal(t, "first", id)

	require.NoError(t, markInstalling(ctx, []string{"claude-code"}))
	require.NoError(t, saveDigestState(ctx, "digest"))
	started, err := startAttempt(ctx, "1.30.0", 1, "first", at)
	require.NoError(t, err)
	assert.True(t, started)

	require.NoError(t, recordUnfinished(ctx, "1.30.0", "first", at))
	s, err := autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, autoinstall.State{LastVersion: "1.30.0", LastRun: at.UTC(), Installing: true, PluginAgents: []string{"claude-code"}, InstallStateDigest: "digest", ID: "first"}, s)

	require.NoError(t, settleState(ctx, "1.30.0", "first", at))
	s, err = autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, autoinstall.State{LastVersion: "1.30.0", LastRun: at.UTC(), ID: "first"}, s)

	require.NoError(t, recordGateFailure(ctx, "1.30.0", "first", at))
	s, err = autoinstall.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, autoinstall.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: at.UTC(), ID: "first"}, s)
	assert.True(t, gateLookupFailed(s, "1.30.0"))

	_, err = autoinstall.SetConsent(ctx, autoinstall.ConsentOptedOut)
	require.NoError(t, err)
	started, err = startAttempt(ctx, "1.30.0", 2, "first", at)
	require.NoError(t, err)
	assert.False(t, started)
}

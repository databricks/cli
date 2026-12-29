package autoinstall

import (
	"testing"
	"time"

	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecordClearsInstallingWhenSettled(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())

	require.NoError(t, MarkInstalling(ctx, []string{"claude-code"}))
	require.NoError(t, SaveInstallStateDigest(ctx, "digest"))
	// A failed attempt leaves the marker for the next run.
	require.NoError(t, Record(ctx, "1.30.0", 1, "machine", time.Now()))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.True(t, s.Installing)
	assert.Equal(t, []string{"claude-code"}, s.PluginAgents)
	assert.Equal(t, "digest", s.InstallStateDigest)

	require.NoError(t, Record(ctx, "1.30.0", 0, "machine", time.Now()))
	s, err = consent.Load(ctx)
	require.NoError(t, err)
	assert.False(t, s.Installing)
	assert.Empty(t, s.PluginAgents)
	assert.Empty(t, s.InstallStateDigest)
}

func TestRecordUnfinishedSettlesAndKeepsInstalling(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	require.NoError(t, MarkInstalling(ctx, []string{"claude-code"}))
	require.NoError(t, SaveInstallStateDigest(ctx, "digest"))
	require.NoError(t, Record(ctx, "1.30.0", 1, "machine", at))
	require.NoError(t, RecordUnfinished(ctx, "1.30.0", "machine", at))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: at, Installing: true, PluginAgents: []string{"claude-code"}, InstallStateDigest: "digest", ID: "machine"}, s)
}

func TestRecordStoresTheLastFailedAttempt(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*60*60))

	require.NoError(t, Record(ctx, "1.30.0", 2, "machine", at))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, at.UTC(), s.LastAttempt)

	require.NoError(t, Record(ctx, "1.30.0", 0, "machine", at))
	s, err = consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", LastRun: at.UTC(), ID: "machine"}, s, "a settled version clears last attempt and records last run")
}

func TestRecordGateFailure(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*60*60))

	require.NoError(t, RecordGateFailure(ctx, "1.30.0", "machine", at))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: at.UTC(), ID: "machine"}, s)
}

func TestNextAttempt(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	recent := now.Add(-time.Hour)
	stale := now.Add(-CheckInterval)

	assert.Equal(t, 1, NextAttempt(consent.State{}, "1.30.0", now))
	assert.Equal(t, 1, NextAttempt(consent.State{LastVersion: "1.29.0", Attempts: 2, LastAttempt: recent}, "1.30.0", now))
	assert.Equal(t, 3, NextAttempt(consent.State{LastVersion: "1.30.0", Attempts: 2, LastAttempt: recent}, "1.30.0", now))
	// A clock stepped back still advances the attempt count.
	assert.Equal(t, 2, NextAttempt(consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: now.Add(time.Hour)}, "1.30.0", now))
	// A failed gate lookup or exhausted retry cycle starts over at 1.
	assert.Equal(t, 1, NextAttempt(consent.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastRun: recent}, "1.30.0", now))
	assert.Equal(t, 1, NextAttempt(consent.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: recent}, "1.30.0", now))
	// Once CheckInterval passes, an incomplete retry cycle also resets to 1.
	assert.Equal(t, 1, NextAttempt(consent.State{LastVersion: "1.30.0", Attempts: MaxAttempts, LastAttempt: stale}, "1.30.0", now))
	assert.Equal(t, 1, NextAttempt(consent.State{LastVersion: "1.30.0", Attempts: 2, LastAttempt: stale}, "1.30.0", now))
}

func TestStartAttemptStopsAtAnOptOut(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	started, err := StartAttempt(ctx, "1.30.0", 1, "machine", at)
	require.NoError(t, err)
	assert.True(t, started)
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, ID: "machine"}, s)

	_, err = consent.Set(ctx, consent.OptedOut)
	require.NoError(t, err)
	started, err = StartAttempt(ctx, "1.30.0", 2, "machine", at)
	require.NoError(t, err)
	assert.False(t, started)
	s, err = consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.30.0", Attempts: 1, LastAttempt: at, OptedOut: true, ID: "machine"}, s, "the attempt is not counted")
}

func TestRunRecordsKeepConsentAsked(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	_, err := consent.MarkAsked(ctx)
	require.NoError(t, err)
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for name, change := range map[string]func() error{
		"Record":                 func() error { return Record(ctx, "1.30.0", 1, "machine", at) },
		"StartAttempt":           func() error { _, err := StartAttempt(ctx, "1.30.0", 2, "machine", at); return err },
		"MarkInstalling":         func() error { return MarkInstalling(ctx, []string{"claude-code"}) },
		"SaveInstallStateDigest": func() error { return SaveInstallStateDigest(ctx, "digest") },
		"ClearInstalling":        func() error { return ClearInstalling(ctx) },
	} {
		require.NoError(t, change(), name)
		s, err := consent.Load(ctx)
		require.NoError(t, err)
		assert.True(t, s.ConsentAsked, "after %s", name)
	}
}

// The install after a yes at login is no run: when it finishes, it is no longer
// in progress, and the version stays as it was.
func TestClearInstallingSettlesNoVersion(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	require.NoError(t, consent.UpdateState(ctx, func(s *consent.State) {
		*s = consent.State{LastVersion: "1.29.0", Attempts: 1, Consented: true, Installing: true, PluginAgents: []string{"claude-code"}, InstallStateDigest: "digest", ID: "machine"}
	}))

	require.NoError(t, ClearInstalling(ctx))
	s, err := consent.Load(ctx)
	require.NoError(t, err)
	assert.Equal(t, consent.State{LastVersion: "1.29.0", Attempts: 1, Consented: true, ID: "machine"}, s)
}

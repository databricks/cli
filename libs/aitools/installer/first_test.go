package installer

import (
	"testing"

	"github.com/databricks/cli/libs/aitools/installer/consent"
	"github.com/databricks/cli/libs/env"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The records of a first install change only their own fields: the question
// stays asked.
func TestFirstInstallRecordsKeepConsentAsked(t *testing.T) {
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	_, err := consent.MarkAsked(ctx)
	require.NoError(t, err)
	dir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	require.NoError(t, SaveState(dir, &InstallState{SchemaVersion: CurrentSchemaVersion, Release: "v0.2.6", Skills: map[string]string{"databricks-sql": "1.0.0"}}))
	for name, change := range map[string]func() error{
		"MarkInstalling":         func() error { return MarkInstalling(ctx, []string{"claude-code"}) },
		"SaveInstallStateDigest": func() error { SaveInstallStateDigest(ctx, dir); return nil },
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

package autoupdater

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateGlobalSkillsRespectsOptionsAndRefusal(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	ctx := env.WithUserHomeDir(cmdio.MockDiscard(t.Context()), home)

	globalDir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	before := &installer.InstallState{
		SchemaVersion: installer.CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]installer.PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
	}
	require.NoError(t, installer.SaveState(globalDir, before))

	var updateErr error
	u := New(nil, Options{
		UpdateSkills: func(_ context.Context, _ installer.ManifestSource, _ []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error) {
			assert.Equal(t, installer.UpdateOptions{Scope: installer.ScopeGlobal, KeepModified: true, NoDowngrade: true}, opts)
			return &installer.UpdateResult{}, updateErr
		},
	})

	result, err := u.updateGlobalSkills(ctx, globalDir, before)
	require.NoError(t, err)
	assert.Equal(t, protos.AitoolsAutoInstallOutcomeUpToDate, result.outcome)
	assert.Empty(t, result.agents)

	updateErr = &installer.RefusedError{Err: errors.New("keeping the installed skills")}
	_, err = u.updateGlobalSkills(ctx, globalDir, before)
	assert.ErrorAs(t, err, new(*installer.RefusedError))
}

func TestUpdateGlobalSkillsFromHomeWithProjectState(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	t.Chdir(home)
	ctx := env.WithUserHomeDir(cmdio.MockDiscard(t.Context()), home)

	globalDir, err := installer.GlobalSkillsDir(ctx)
	require.NoError(t, err)
	before := &installer.InstallState{
		SchemaVersion: installer.CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"test-skill": "1.0.0"},
		Scope:         installer.ScopeProject,
	}
	require.NoError(t, installer.SaveState(globalDir, before))

	var calls []installer.UpdateOptions
	u := New(nil, Options{
		UpdateSkills: func(_ context.Context, _ installer.ManifestSource, _ []*agents.Agent, opts installer.UpdateOptions) (*installer.UpdateResult, error) {
			calls = append(calls, opts)
			return &installer.UpdateResult{}, nil
		},
	})

	_, err = u.updateGlobalSkills(ctx, globalDir, before)
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, installer.UpdateOptions{Scope: installer.ScopeGlobal, KeepModified: true, NoDowngrade: true}, calls[0])
}

func TestChangedAgents(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor", "skills", "databricks-sql"), 0o755))
	ctx := env.WithUserHomeDir(t.Context(), home)
	before := &installer.InstallState{
		SchemaVersion: installer.CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]installer.PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
	}

	// A new release in which every outdated skill was kept changed nothing.
	after := *before
	after.Release = "v0.3.0"
	assert.Empty(t, changedAgents(ctx, before, &after))

	// A changed skill names the agents with skills, not Claude Code, which has
	// the plugin.
	after.Skills = map[string]string{"databricks-sql": "0.2.0"}
	assert.Equal(t, []string{"Cursor"}, changedAgents(ctx, before, &after))
}

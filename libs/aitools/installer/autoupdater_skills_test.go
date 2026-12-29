package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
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

	globalDir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	before := &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
	}
	require.NoError(t, SaveState(globalDir, before))

	var updateErr error
	u := AutoUpdater{
		Deps: Deps{
			UpdateSkills: func(_ context.Context, _ ManifestSource, _ []*agents.Agent, opts UpdateOptions) (*UpdateResult, error) {
				assert.Equal(t, UpdateOptions{Scope: ScopeGlobal, KeepModified: true, NoDowngrade: true}, opts)
				return &UpdateResult{}, updateErr
			},
			UpdatePlugins: func(context.Context, string, string) ([]PluginUpdate, error) {
				t.Error("unexpected plugin update")
				return nil, nil
			},
			ResolveRelease: func(context.Context, ...string) (Release, error) {
				t.Error("unexpected release lookup")
				return Release{}, nil
			},
		},
	}.resolve()

	result, err := u.updateGlobal(ctx, GlobalPlan{Dir: globalDir, Installed: before})
	require.NoError(t, err)
	assert.Equal(t, protos.AitoolsAutoInstallOutcomeUpToDate, result.outcome)
	assert.Empty(t, result.agents)

	// A refused update keeps the installed tools.
	updateErr = &RefusedError{Err: errors.New("keeping the installed skills")}
	result, err = u.updateGlobal(ctx, GlobalPlan{Dir: globalDir, Installed: before})
	require.NoError(t, err)
	assert.Equal(t, protos.AitoolsAutoInstallOutcomeKept, result.outcome)
}

func TestUpdateGlobalSkillsFromHomeWithProjectState(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor"), 0o755))
	t.Chdir(home)
	ctx := env.WithUserHomeDir(cmdio.MockDiscard(t.Context()), home)

	globalDir, err := GlobalSkillsDir(ctx)
	require.NoError(t, err)
	before := &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"test-skill": "1.0.0"},
		Scope:         ScopeProject,
	}
	require.NoError(t, SaveState(globalDir, before))

	var calls []UpdateOptions
	u := AutoUpdater{
		Deps: Deps{
			UpdateSkills: func(_ context.Context, _ ManifestSource, _ []*agents.Agent, opts UpdateOptions) (*UpdateResult, error) {
				calls = append(calls, opts)
				return &UpdateResult{}, nil
			},
		},
	}.resolve()

	_, err = u.updateGlobal(ctx, GlobalPlan{Dir: globalDir, Installed: before})
	require.NoError(t, err)
	require.Len(t, calls, 1)
	assert.Equal(t, UpdateOptions{Scope: ScopeGlobal, KeepModified: true, NoDowngrade: true}, calls[0])
}

func TestChangedAgents(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".cursor", "skills", "databricks-sql"), 0o755))
	ctx := env.WithUserHomeDir(t.Context(), home)
	before := &InstallState{
		SchemaVersion: CurrentSchemaVersion,
		Release:       "v0.1.0",
		Skills:        map[string]string{"databricks-sql": "0.1.0"},
		Plugins:       map[string]PluginRecord{agents.NameClaudeCode: {Version: "0.1.0"}},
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

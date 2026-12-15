package installer

import (
	"context"
	"errors"
	"fmt"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/log"
)

// updatePlugins updates, through each agent's own CLI and as `databricks
// aitools update` does, the plugins of updatablePlugins whose record in the
// install state in dir is not at the latest skills release. It saves each
// record once its plugin is updated, so a run that stops early keeps what it
// did. It returns the display names of the agents whose plugin it moved to the
// latest release, in registry order, and the failures, joined in the order
// they occurred; a failed marketplace refresh is a failure even when the
// update from the local copy succeeded. It runs no agent CLI where agent CLIs
// cannot be stopped, and updates nothing when the latest release cannot be
// looked up. The caller holds the run lock.
func (u *autoUpdater) updatePlugins(ctx context.Context, dir string) (updated []string, err error) {
	if !u.agentCLIsStoppable {
		return nil, nil
	}
	state, err := LoadState(dir)
	if err != nil || state == nil {
		return nil, err
	}
	candidates := updatablePlugins(ctx, u.deps, state)
	if len(candidates) == 0 {
		return nil, nil
	}
	rel, err := u.deps.ResolveRelease(ctx, ScopeGlobal)
	if err == nil {
		err = rel.LookupErr
	}
	if err != nil {
		// Without the latest release no record can be told out of date; the
		// next run looks again.
		log.Debugf(ctx, "auto-install: not updating the plugins: %v", err)
		return nil, nil
	}
	version := DisplaySkillsVersion(rel.Ref)
	var errs []error
	for _, a := range candidates {
		rec := state.Plugins[a.Name]
		if rec.Version == version {
			continue
		}
		// No agent CLI starts once the time is up or the run was stopped.
		if err := ctx.Err(); err != nil {
			return updated, errors.Join(append(errs, err)...)
		}
		refreshErr, err := u.deps.UpdatePlugin(ctx, a, rec)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		rec = pluginRecordAfterUpdate(ctx, a, rec, version, refreshErr)
		state.Plugins[a.Name] = rec
		state.LastUpdated = u.now()
		if err := SaveState(dir, state); err != nil {
			return updated, errors.Join(append(errs, err)...)
		}
		if refreshErr != nil {
			// The update ran from the local copy of the marketplace, so the
			// plugin may still be out of date. Failing the attempt retries it
			// within minutes instead of the next day, and telemetry sees it.
			errs = append(errs, fmt.Errorf("refresh the marketplace: %w", newBlockedError(a, ReasonInstallFailed, refreshErr)))
		}
		if rec.Version == version {
			updated = append(updated, a.DisplayName)
		}
	}
	return updated, errors.Join(errs...)
}

// updatablePlugins returns, in registry order, the agents whose plugin record
// in state the auto-updater updates when it is out of date: an agent that
// installs the plugin from a marketplace this CLI owns, whose record names
// that plugin, whose CLI is on PATH and whose own records still show the
// plugin.
//
// An agent with a shared marketplace is left alone (see
// agents.PluginSpec.Shared): Claude Code installs the plugin from Anthropic's
// marketplace, which decides the version, and updates it itself. A record of
// another plugin or marketplace is left alone too: the update records the
// latest release of the Databricks marketplace as its version. A plugin that
// the agent's records no longer show was removed with the agent's own CLI,
// and Codex CLI updates a plugin by adding it, which would install it again.
func updatablePlugins(ctx context.Context, deps Deps, state *InstallState) []*agents.Agent {
	var out []*agents.Agent
	for _, a := range agents.Registry {
		rec, ok := state.Plugins[a.Name]
		if !ok || a.Plugin == nil || a.Plugin.Shared || recordedInstallTarget(a, rec) != installTarget(a.Plugin) {
			continue
		}
		if !a.HasBinary(ctx) || !deps.PluginInstalled(ctx, a, ScopeGlobal) {
			continue
		}
		out = append(out, a)
	}
	return out
}

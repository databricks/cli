package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"golang.org/x/mod/semver"
)

// UpdateOptions controls the behavior of UpdateSkills.
type UpdateOptions struct {
	Force   bool
	NoNew   bool
	NoPrune bool     // keep skills that vanished from the manifest instead of removing them
	Check   bool     // dry run: show what would change without downloading
	Skills  []string // empty = all installed
	Scope   string   // ScopeGlobal or ScopeProject (default: global)

	// KeepModified keeps an installed skill at its version when its files are
	// not exactly the ones the CLI recorded (the user edited them, or there is
	// no record to check against), instead of replacing it. Automatic updates
	// set it: they must never overwrite what the user changed.
	KeepModified bool

	// NoDowngrade refuses a release older than the installed one even when
	// the ref is pinned (by DATABRICKS_SKILLS_REF, or by a compatibility
	// manifest entry that sets allow_downgrade). A pinned branch or commit SHA
	// is still installed. Automatic updates set it: a newer release the user
	// installed is theirs to roll back.
	NoDowngrade bool
}

// UpdateResult describes what UpdateSkills did (or would do in check mode).
type UpdateResult struct {
	Updated   []SkillUpdate // skills that were updated
	Added     []SkillUpdate // new skills added (when NoNew is false)
	Removed   []SkillUpdate // skills pruned because they vanished from the manifest
	Unchanged []string      // skills at current version (or kept despite vanishing)
	Skipped   []string      // skills skipped (experimental, version constraint)
	// SkippedHandPlaced lists the skills to add that were left out
	// because an agent's skills directory has an entry of that name the CLI
	// did not install (see UpdateSkills).
	SkippedHandPlaced []HandPlacedSkill
	// CheckErr is set in check mode when the latest release could not be
	// resolved or the manifest could not be fetched: the check is skipped
	// with a warning, so nothing was checked.
	CheckErr error
}

// SkillUpdate describes a single skill version change.
type SkillUpdate struct {
	Name       string
	OldVersion string
	NewVersion string
}

// HandPlacedSkill is a skill update left out because Agent, the display name
// of the first target agent found with one, has an entry of the skill's name
// that the CLI did not install.
type HandPlacedSkill struct {
	SkillUpdate
	Agent string
}

// UpdateSkills updates installed skills to the latest release.
func UpdateSkills(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent, opts UpdateOptions) (*UpdateResult, error) {
	scope := opts.Scope
	if scope == "" {
		scope = ScopeGlobal
	}

	baseDir, err := skillsDir(ctx, scope)
	if err != nil {
		return nil, err
	}

	// For project scope, filter to compatible agents.
	var cwd string
	if scope == ScopeProject {
		cwd, err = os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("failed to determine working directory: %w", err)
		}
		incompatible := incompatibleAgentNames(targetAgents)
		targetAgents = filterProjectAgents(ctx, targetAgents)
		if len(targetAgents) == 0 && len(incompatible) == 0 {
			return nil, errors.New("no agents have project-scoped skills to update. Run 'databricks aitools install --scope project' to install them; Codex CLI gets project skill files only with --skills-only --agents=codex")
		}
		if len(targetAgents) == 0 {
			return nil, fmt.Errorf("no agents support project-scoped skills. The following detected agents are global-only: %s", strings.Join(incompatible, ", "))
		}
	}

	state, err := LoadState(baseDir)
	if err != nil {
		return nil, fmt.Errorf("failed to load install state: %w", err)
	}

	if state == nil {
		if scope == ScopeGlobal && hasLegacyInstall(ctx, baseDir) {
			return nil, fmt.Errorf("%w; run 'databricks aitools install' to refresh before updating", ErrLegacyInstall)
		}
		return nil, fmt.Errorf("%w. Run 'databricks aitools install' to install", ErrNothingInstalled)
	}

	installedRef, allowFallback := installedSkillsRelease(state)
	rel, err := skills.ResolveRelease(ctx, installedRef, allowFallback)
	if err != nil {
		return nil, err
	}
	if rel.LookupErr != nil && opts.Check {
		// The check cannot tell whether a newer release exists.
		log.Warnf(ctx, "Could not resolve the latest skills release: %v", rel.LookupErr)
		return &UpdateResult{CheckErr: rel.LookupErr}, nil
	}
	WarnLookupFallback(ctx, rel)
	latestTag, explicit := rel.Ref, rel.Pinned

	// Short-circuit only when pinned to an exact ref. When tracking latest (the
	// default), the ref ("main") never changes, so always reconcile against the
	// freshly fetched manifest instead of falsely reporting "already up to date".
	if explicit && state.Release == latestTag && !opts.Force {
		cmdio.LogString(ctx, "Already up to date.")
		return &UpdateResult{Unchanged: slices.Sorted(maps.Keys(state.Skills))}, nil
	}

	// A pinned ref is the ref installed, so it is compared before fetching its
	// manifest. A branch or commit SHA has no release order to compare.
	if explicit && opts.NoDowngrade && semver.IsValid(latestTag) && semver.Compare(latestTag, installedRef) < 0 {
		return nil, &RefusedError{Err: fmt.Errorf("keeping the installed skills %s, which are newer than the pinned %s; run 'databricks aitools update' to install %s", DisplaySkillsVersion(installedRef), DisplaySkillsVersion(latestTag), DisplaySkillsVersion(latestTag))}
	}

	manifest, latestTag, err := FetchSkillsManifestWithFallback(ctx, src, latestTag, allowFallback && !explicit)
	if err != nil {
		if opts.Check {
			log.Warnf(ctx, "Could not fetch manifest: %v", err)
			return &UpdateResult{CheckErr: err}, nil
		}
		return nil, err
	}
	if err := checkSkillsDowngrade(installedRef, latestTag, explicit); err != nil {
		return nil, err
	}

	// Determine the skill set to consider.
	skillSet := buildUpdateSkillSet(state, manifest, opts)

	result := &UpdateResult{}

	params := installParams{
		baseDir: baseDir,
		scope:   scope,
		cwd:     cwd,
		ref:     latestTag,
	}

	cliVersion := build.GetInfo().Version
	isDev := build.GetInfo().IsDevelopment()

	// Sort skill names for deterministic output.
	names := slices.Sorted(maps.Keys(skillSet))

	for _, name := range names {
		meta, inManifest := manifest.Skills[name]

		if !inManifest {
			if _, ok := state.Skills[name]; ok {
				// The skill vanished from the manifest. Prune it only when we
				// installed it and the user hasn't modified it since; otherwise
				// keep it with a warning so we never delete user-edited content.
				if !opts.NoPrune && skillPrunable(ctx, baseDir, name, scope, cwd, state) {
					result.Removed = append(result.Removed, SkillUpdate{Name: name, OldVersion: state.Skills[name]})
				} else {
					log.Warnf(ctx, "Warning: %q not found in manifest %s (keeping installed version).", name, latestTag)
					result.Unchanged = append(result.Unchanged, name)
				}
			}
			continue
		}

		// Keep the installed copy of a skill this CLI cannot install portably,
		// as for one that needs a newer CLI.
		if reason := skills.UnportableSkill(name, meta.Files); reason != "" {
			log.Warnf(ctx, "Skipping skill %q: %s", name, reason)
			result.Skipped = append(result.Skipped, name)
			continue
		}

		// Filter experimental skills unless state opted in.
		if meta.IsExperimental() && !state.IncludeExperimental {
			log.Debugf(ctx, "Skipping experimental skill %s", name)
			result.Skipped = append(result.Skipped, name)
			continue
		}

		// Filter skills requiring a newer CLI version.
		if meta.MinCLIVer != "" && !isDev && semver.Compare("v"+cliVersion, "v"+meta.MinCLIVer) < 0 {
			log.Warnf(ctx, "Skipping %s: requires CLI version %s (running %s)", name, meta.MinCLIVer, cliVersion)
			result.Skipped = append(result.Skipped, name)
			continue
		}

		oldVersion, wasInstalled := state.Skills[name]

		if meta.Version == oldVersion && stateRepoDir(state, name) == meta.RepoDir && !opts.Force {
			result.Unchanged = append(result.Unchanged, name)
			continue
		}

		if wasInstalled && opts.KeepModified && !skillPrunable(ctx, baseDir, name, scope, cwd, state) {
			log.Warnf(ctx, "Warning: keeping %q at %s: its installed files were modified.", name, oldVersion)
			result.Unchanged = append(result.Unchanged, name)
			continue
		}

		update := SkillUpdate{
			Name:       name,
			OldVersion: oldVersion,
			NewVersion: meta.Version,
		}

		// installSkillForAgents would move an entry the user or another tool
		// put in an agent's skills directory aside, and the agent would load
		// this skill instead. The skill is left out for every agent, as the
		// state records one version for all of them; --force replaces it.
		// Only a skill the state does not record is checked: an agent's entry
		// of a recorded skill is the CLI's own, even when it is a stale copy
		// of an earlier version or the user edited it.
		if !wasInstalled && !opts.Force {
			if agent, _, found := handPlacedSkill(ctx, targetAgents, []string{name}, params, nil, nil); found {
				log.Warnf(ctx, "kept the %s skill in the skills directory of %s, which an update would move aside; run '%s' to replace it", name, agent.DisplayName, forceUpdateCommand(name, scope))
				result.SkippedHandPlaced = append(result.SkippedHandPlaced, HandPlacedSkill{SkillUpdate: update, Agent: agent.DisplayName})
				continue
			}
		}

		if wasInstalled {
			result.Updated = append(result.Updated, update)
		} else {
			result.Added = append(result.Added, update)
		}
	}

	// Pruning every recorded skill would leave a state that reads as a
	// pure-plugin install, which update does not reconcile (see Updater.Run),
	// so a skipped skill could not be added later. The skills are kept until
	// the skipped ones are in.
	if len(result.SkippedHandPlaced) > 0 && len(result.Removed) > 0 && len(result.Removed) == len(state.Skills) {
		for _, rem := range result.Removed {
			log.Warnf(ctx, "Warning: keeping %q, which is not in manifest %s, until the skipped skills are installed.", rem.Name, latestTag)
			result.Unchanged = append(result.Unchanged, rem.Name)
		}
		result.Removed = nil
	}

	if opts.Check {
		return result, nil
	}

	// Download and install updated/added skills.
	allChanges := make([]SkillUpdate, 0, len(result.Updated)+len(result.Added))
	allChanges = append(allChanges, result.Updated...)
	allChanges = append(allChanges, result.Added...)

	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()

	if state.RepoDirs == nil {
		state.RepoDirs = make(map[string]string, len(state.Skills)+len(allChanges))
	}
	if state.Files == nil {
		state.Files = map[string]FileRecord{}
	}
	for _, change := range allChanges {
		meta := manifest.Skills[change.Name]
		sp.Update("Installing " + change.Name + "...")
		// The update result has no per-agent entry to report a failed agent
		// in, and update reinstalls only the skills whose version changed, so
		// it cannot repair an agent that is missing other skills. An agent
		// that cannot get the skill stays a logged warning: install, which
		// reinstalls a skill for every agent that is missing it (see
		// allAgentsHaveSkill), is the fix, and auto-install retries its first
		// install with it (see PlanGlobal).
		records, _, err := installSkillForAgents(ctx, change.Name, meta, targetAgents, params)
		if err != nil {
			return nil, err
		}
		// Each skill is recorded at its new version once it is in place, so an
		// update that stops early keeps a record of the skills it updated, and
		// the next update skips them. The release is recorded only once every
		// skill is in: the skills not reached yet are still at the old one, and
		// a pinned update compares the release to tell whether it is done.
		recordInstalledSkill(state, change.Name, meta, records)
		state.LastUpdated = time.Now()
		if err := SaveState(baseDir, state); err != nil {
			return nil, err
		}
	}
	sp.Close()

	// While a skill of the release is skipped, the release is not done: the
	// previous one stays recorded, so a pinned update does not short-circuit
	// and adds the skill once the user's entry is gone.
	if len(result.SkippedHandPlaced) == 0 {
		state.Release = latestTag
	}
	state.LastUpdated = time.Now()

	// Prune skills that vanished from the manifest (and that the user hasn't
	// modified, as decided above). Removes our symlinks and unmodified copies
	// from every agent plus the canonical copy; user-managed dirs are left alone.
	for _, rem := range result.Removed {
		removeSkillExposures(ctx, baseDir, rem.Name, scope, cwd, state)
		delete(state.Skills, rem.Name)
		delete(state.RepoDirs, rem.Name)
		for path := range state.Files {
			if strings.HasPrefix(path, rem.Name+"/") {
				delete(state.Files, path)
			}
		}
	}

	if err := SaveState(baseDir, state); err != nil {
		return nil, err
	}

	return result, nil
}

// forceUpdateCommand returns the command that replaces an agent's entry of
// skillName with the skill, in the scope the update ran in.
func forceUpdateCommand(skillName, scope string) string {
	return "databricks aitools update --scope=" + scope + " --force --skills " + skillName
}

// buildUpdateSkillSet determines which skills to consider for update.
func buildUpdateSkillSet(state *InstallState, manifest *Manifest, opts UpdateOptions) map[string]bool {
	skillSet := make(map[string]bool)

	if len(opts.Skills) > 0 {
		for _, name := range opts.Skills {
			skillSet[name] = true
		}
		return skillSet
	}

	// All installed skills.
	for name := range state.Skills {
		skillSet[name] = true
	}

	// Auto-add new skills from manifest (unless --no-new).
	if !opts.NoNew {
		for name := range manifest.Skills {
			skillSet[name] = true
		}
	}

	return skillSet
}

// hasUntrackedSkills reports whether the global scope has skills on disk but no
// state file: from an install that predates state tracking, or from a first
// install that failed before it saved state. Only the global scope is checked,
// so a first project install interrupted the same way is not detected. A state
// file that can't be read counts as no: the caller's next state load reports
// that error itself.
func hasUntrackedSkills(ctx context.Context, cliScope string) bool {
	if cliScope != ScopeGlobal {
		return false
	}
	dir, err := GlobalSkillsDir(ctx)
	if err != nil {
		return false
	}
	state, err := LoadState(dir)
	if err != nil {
		return false
	}
	return state == nil && hasLegacyInstall(ctx, dir)
}

// hasLegacyInstall checks both canonical and legacy dirs for skills on disk without state.
func hasLegacyInstall(ctx context.Context, globalDir string) bool {
	if hasSkillsOnDisk(globalDir) {
		return true
	}
	homeDir, err := env.UserHomeDir(ctx)
	if err != nil {
		return false
	}
	return hasSkillsOnDisk(filepath.Join(homeDir, ".databricks", "agent-skills"))
}

// skillFilesUnmodified reports whether every file the CLI recorded for a skill
// still exists in the canonical dir and matches its recorded sha256. Returns
// false when there is no recorded provenance (e.g. a legacy v1 install), so the
// caller keeps such skills rather than risk deleting user content.
// skillPrunable reports whether a vanished skill can be safely removed: the
// canonical copy and every agent exposure (symlink into canonical, or a copied
// dir) must be ours and unmodified. If anything is user-modified, has extra
// files, or has no recorded provenance, the skill is kept (the caller warns).
func skillPrunable(ctx context.Context, baseDir, skillName, scope, cwd string, state *InstallState) bool {
	canonicalDir := filepath.Join(baseDir, skillName)
	if !dirMatchesRecords(canonicalDir, skillName, state) {
		return false
	}
	for _, agent := range agents.Registry {
		if scope == ScopeProject && !agent.SupportsProjectSkills {
			continue
		}
		for _, dir := range agentSkillsDirsForScope(ctx, agent, scope, cwd) {
			// A legacy directory is not read by the agent, so what is left there
			// (a stale copy, someone else's skill) must not keep the skill. Its
			// links into the store go with the skill, in removeSkillExposures.
			if dir.legacy {
				continue
			}
			if !dir.removable(filepath.Join(dir.path, skillName), canonicalDir, skillName, state) {
				return false
			}
		}
	}
	return true
}

// removeSkillExposures removes a skill's exposure from every scoped agent (a
// symlink into canonical, or our unmodified copy) plus the canonical dir. Only
// call after skillPrunable has confirmed everything is removable.
func removeSkillExposures(ctx context.Context, baseDir, skillName, scope, cwd string, state *InstallState) {
	canonicalDir := filepath.Join(baseDir, skillName)
	for _, agent := range agents.Registry {
		if scope == ScopeProject && !agent.SupportsProjectSkills {
			continue
		}
		for _, dir := range agentSkillsDirsForScope(ctx, agent, scope, cwd) {
			entry := filepath.Join(dir.path, skillName)
			if !dir.removable(entry, canonicalDir, skillName, state) {
				continue
			}
			// RemoveAll on a symlink removes the link, not its target.
			if err := os.RemoveAll(entry); err != nil {
				log.Warnf(ctx, "Failed to remove %s: %v", entry, err)
			}
		}
	}
	if err := os.RemoveAll(canonicalDir); err != nil {
		log.Warnf(ctx, "Failed to remove %s: %v", canonicalDir, err)
	}
}

// HasOwnSkillsIn reports whether agentDir holds a databricks skill the CLI
// wrote from baseDir: a symlink into baseDir or an unmodified copy (see
// exposureRemovable). A databricks skill another tool put in a shared
// directory such as .agents/skills does not count.
func HasOwnSkillsIn(agentDir, baseDir string, state *InstallState) bool {
	entries, err := os.ReadDir(agentDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "databricks") {
			continue
		}
		if exposureRemovable(filepath.Join(agentDir, name), filepath.Join(baseDir, name), name, state) {
			return true
		}
	}
	return false
}

// HasLinkedSkillsIn reports whether agentDir holds a databricks skill that is a
// link into baseDir whose target exists. It is the rule for a legacy skills
// directory, where only such a link is ours and loads anything (see
// agentSkillsDir): a copy there is stale, and a dangling link loads nothing.
func HasLinkedSkillsIn(agentDir, baseDir string) bool {
	entries, err := os.ReadDir(agentDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "databricks") {
			continue
		}
		entry := filepath.Join(agentDir, name)
		if fi, err := os.Lstat(entry); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if _, err := os.Stat(entry); err != nil {
			continue
		}
		if exposureRemovable(entry, filepath.Join(baseDir, name), name, nil) {
			return true
		}
	}
	return false
}

// exposureRemovable reports whether an agent's skill entry is ours and safe to
// remove: absent, a symlink into canonicalDir, or a copied dir whose contents
// exactly match the recorded checksums.
func exposureRemovable(entry, canonicalDir, skillName string, state *InstallState) bool {
	fi, err := os.Lstat(entry)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(entry)
		if err != nil {
			return false
		}
		abs := target
		if !filepath.IsAbs(target) {
			abs = filepath.Clean(filepath.Join(filepath.Dir(entry), target))
		}
		return abs == canonicalDir || strings.HasPrefix(abs, canonicalDir+string(os.PathSeparator))
	}
	if fi.IsDir() {
		return dirMatchesRecords(entry, skillName, state)
	}
	return false
}

// dirMatchesRecords reports whether dir contains exactly the files recorded for
// skillName, each with its recorded sha256 (no missing, modified, or extra
// files). Returns false when there is no recorded provenance, so unverifiable
// content is never deleted.
func dirMatchesRecords(dir, skillName string, state *InstallState) bool {
	if state == nil {
		return false
	}
	prefix := skillName + "/"
	recorded := map[string]string{}
	for path, rec := range state.Files {
		if after, ok := strings.CutPrefix(path, prefix); ok {
			recorded[after] = rec.SHA256
		}
	}
	if len(recorded) == 0 {
		return false
	}

	seen := 0
	matched := true
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		want, ok := recorded[filepath.ToSlash(rel)]
		if !ok {
			matched = false // a file we didn't write -> not ours, keep
			return filepath.SkipAll
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != want {
			matched = false
			return filepath.SkipAll
		}
		seen++
		return nil
	})
	if walkErr != nil || !matched {
		return false
	}
	return seen == len(recorded)
}

// PluginUpdate records a plugin update for an agent. Err is set when the
// update failed and the plugin was skipped with a warning.
type PluginUpdate struct {
	Agent   string
	Version string
	Err     error
}

// UpdateInstalledPlugins runs the plugin update for every plugin recorded in the
// given scope's state, bumping each record's version to ref, or clearing it
// (version unknown) when the marketplace refresh failed and the record did not
// already hold ref. An empty ref, for a latest release that could not be
// resolved, keeps each record's version. A plugin that can't be updated (CLI
// missing, etc.) is skipped with a warning, never failed, to keep the
// non-interactive update prompt-free and exit-0 on partial success; it is
// returned after the updated ones with Err set.
func UpdateInstalledPlugins(ctx context.Context, scope, ref string) ([]PluginUpdate, error) {
	dir, err := skillsDir(ctx, scope)
	if err != nil {
		return nil, err
	}
	state, err := LoadState(dir)
	if err != nil {
		return nil, err
	}
	if state == nil || len(state.Plugins) == 0 {
		return nil, nil
	}

	version := DisplaySkillsVersion(ref)
	var updated, failed []PluginUpdate
	for _, name := range slices.Sorted(maps.Keys(state.Plugins)) {
		agent := agents.ByName(name)
		if agent == nil {
			log.Warnf(ctx, "Skipping unknown agent %q in state", name)
			failed = append(failed, PluginUpdate{Agent: name, Err: unknownAgentInStateError(name)})
			continue
		}
		rec := state.Plugins[name]
		refreshErr, err := UpdatePluginForAgent(ctx, agent, rec)
		if err != nil {
			log.Warnf(ctx, "Skipped %s: %v", agent.DisplayName, err)
			failed = append(failed, PluginUpdate{Agent: agent.DisplayName, Err: err})
			continue
		}
		rec = pluginRecordAfterUpdate(ctx, agent, rec, version, refreshErr)
		state.Plugins[name] = rec
		updated = append(updated, PluginUpdate{Agent: agent.DisplayName, Version: rec.Version})
	}

	if len(updated) > 0 {
		state.LastUpdated = time.Now()
		if err := SaveState(dir, state); err != nil {
			return nil, err
		}
	}
	return append(updated, failed...), nil
}

// pluginRecordAfterUpdate returns rec once the update of agent's plugin
// succeeded, at version, the release that the update records.
func pluginRecordAfterUpdate(ctx context.Context, agent *agents.Agent, rec PluginRecord, version string, refreshErr error) PluginRecord {
	// After a failed refresh the update ran from the local copy, so its
	// version is unknown, unless the record already holds this release: the
	// local copy can only have moved forward since the refresh that wrote it.
	// Warn only when the version is cleared, as install does.
	switch {
	case version == "":
		// The latest release could not be resolved, so the record keeps
		// the version it holds rather than turn unknown, which would read
		// as a change.
	case refreshErr == nil || rec.Version == version:
		rec.Version = version
	default:
		warnLocalMarketplaceCopy(ctx, agent, RecordedMarketplace(agent, rec), "rerun `databricks aitools update` later", refreshErr)
		rec.Version = ""
	}
	return rec
}

// FormatUpdateResult returns a human-readable summary of the update result.
// When check is true, output uses "Would update/add" instead of "Updated/Added".
func FormatUpdateResult(result *UpdateResult, check bool) string {
	var lines []string

	updateVerb := "updated"
	addVerb := "added"
	removeVerb := "removed"
	skipVerb := "skipped"
	summaryVerb := "Updated"
	removeSummaryVerb := "Removed"
	if check {
		updateVerb = "would update"
		addVerb = "would add"
		removeVerb = "would remove"
		skipVerb = "would skip"
		summaryVerb = "Would update"
		removeSummaryVerb = "Would remove"
	}

	for _, u := range result.Updated {
		if u.OldVersion == "" {
			lines = append(lines, fmt.Sprintf("  %s %s -> v%s", updateVerb, u.Name, u.NewVersion))
		} else {
			lines = append(lines, fmt.Sprintf("  %s %s v%s -> v%s", updateVerb, u.Name, u.OldVersion, u.NewVersion))
		}
	}

	for _, a := range result.Added {
		lines = append(lines, fmt.Sprintf("  %s %s v%s", addVerb, a.Name, a.NewVersion))
	}

	for _, r := range result.Removed {
		lines = append(lines, fmt.Sprintf("  %s %s (no longer in this release)", removeVerb, r.Name))
	}

	for _, s := range result.SkippedHandPlaced {
		lines = append(lines, fmt.Sprintf("  %s %s v%s (%s has its own %s)", skipVerb, s.Name, s.NewVersion, s.Agent, s.Name))
	}

	total := len(result.Updated) + len(result.Added)
	if total == 0 && len(result.Removed) == 0 && len(result.SkippedHandPlaced) == 0 {
		return "No changes."
	}

	if total > 0 {
		lines = append(lines, fmt.Sprintf("%s %d %s.", summaryVerb, total, skillNoun(total)))
	}
	if len(result.Removed) > 0 {
		lines = append(lines, fmt.Sprintf("%s %d %s.", removeSummaryVerb, len(result.Removed), skillNoun(len(result.Removed))))
	}
	return strings.Join(lines, "\n")
}

func skillNoun(n int) string {
	if n == 1 {
		return "skill"
	}
	return "skills"
}

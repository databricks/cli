package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/clicompat"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"golang.org/x/mod/semver"
	"golang.org/x/sync/errgroup"
)

const (
	skillsRepoOwner      = skills.RepoOwner
	skillsRepoName       = skills.RepoName
	stableSkillsRepoPath = skills.StableRepoDir
	experimentalRepoPath = skills.ExperimentalRepoDir

	// fetchConcurrency caps the number of in-flight skill file fetches. The
	// value lives in libs/skills, next to the HTTP client sized for it.
	fetchConcurrency = skills.FetchConcurrency
)

func manifestHasExperimental(m *Manifest) bool {
	for _, meta := range m.Skills {
		if meta.IsExperimental() {
			return true
		}
	}
	return false
}

func stateRepoDir(state *InstallState, name string) string {
	if state != nil && state.RepoDirs != nil {
		if repoDir := state.RepoDirs[name]; repoDir != "" {
			return repoDir
		}
	}
	return stableSkillsRepoPath
}

// fetchFileFn is the function used to download individual skill files.
// It is a package-level var so tests can replace it with a mock.
var fetchFileFn func(ctx context.Context, ref, repoDir, skillName, filePath string) ([]byte, error) = fetchSkillFile

// renamePathFn is the function used to move paths into place. Tests replace it
// to inject rename failures without depending on host mounts or open files.
// Production code calls it only through renamePath, which retries while a file
// is locked.
var renamePathFn = os.Rename

// DisplaySkillsVersion renders a skills ref for humans: a release tag drops its
// leading "v", and any other ref is shown as given. It is the version the
// skills commands show too.
func DisplaySkillsVersion(ref string) string {
	return skills.ReleaseVersion(ref)
}

// Release is the skills release a command works with. See skills.Release.
type Release = skills.Release

// ResolveInstalledRelease is skills.ResolveRelease, with fallback, against the
// newest release installed in the given scopes: a scope's skills release, or
// for a scope with only plugins, its plugin records. Commands that report on or record a release use it, so they agree
// with what install and update install: a compatibility pin older than the
// installed release keeps the installed one. A scope whose state cannot be
// read counts as having nothing installed.
func ResolveInstalledRelease(ctx context.Context, scopes ...string) (Release, error) {
	installed := ""
	for _, scope := range scopes {
		dir, err := skillsDir(ctx, scope)
		if err != nil {
			continue
		}
		state, err := LoadState(dir)
		if err != nil {
			log.Debugf(ctx, "could not read the %s install state: %v", scope, err)
			continue
		}
		ref, _ := installedSkillsRelease(state)
		installed = clicompat.NewestRelease(installed, ref)
		// A scope with only plugins has no skills release; its plugin records
		// name the release they were installed with. A scope with skills is
		// compared by its skills release alone, as UpdateSkills compares it:
		// an older CLI may have labeled its plugins with another scope's
		// release.
		if state != nil && len(state.Skills) == 0 {
			for _, rec := range state.Plugins {
				installed = clicompat.NewestRelease(installed, rec.Version)
			}
		}
	}
	return skills.ResolveRelease(ctx, installed, true)
}

// WarnLookupFallback tells the user when a command works with the fallback
// release because the latest one could not be resolved.
func WarnLookupFallback(ctx context.Context, rel Release) {
	if rel.LookupErr != nil {
		log.Warnf(ctx, "Could not resolve the latest skills release (%v); using %s", rel.LookupErr, DisplaySkillsVersion(rel.Ref))
	}
}

// GetSkillsBaseURL returns the manifest and skill fetch base URL.
func GetSkillsBaseURL(ctx context.Context) string {
	return skills.GetSkillsBaseURL(ctx)
}

// Manifest and SkillMeta are defined in libs/skills, which the skill sources share.
type (
	Manifest  = skills.Manifest
	SkillMeta = skills.SkillMeta
)

// InstallOptions controls the behavior of InstallSkillsForAgents.
type InstallOptions struct {
	IncludeExperimental bool
	SpecificSkills      []string // empty = all skills
	Scope               string   // ScopeGlobal or ScopeProject (default: global)
	// SkillsOnly records the target agents that could have had the plugin in
	// InstallState.SkillsOnlyAgents: the user chose raw skills for them.
	SkillsOnly bool
	// KeepHandPlacedSkills refuses the install with a *RefusedError, before
	// it writes anything, when a target agent's skills directory has an entry
	// named after a skill to install that is neither a link to that skill in
	// the base directory nor a copy of a subset of its files. The install
	// would move such an entry aside: the user or another tool put it there.
	// One such entry refuses the whole install, for every target agent and
	// skill: the install state records the skills for all of them at once,
	// so installing the rest would record skills that an agent lacks, and
	// a later update, which reinstalls only skills whose version changed,
	// would never give them to it. For a skill KeepModified keeps, an
	// agent's unedited copy of the recorded files is no such entry either:
	// the user's edits to the skill in the base directory are what make
	// the copy differ from it.
	KeepHandPlacedSkills bool
	// KeepModified keeps a skill the install state records when its files
	// are not exactly the ones the CLI recorded (see UpdateOptions.KeepModified):
	// it is not fetched again and stays at its recorded version, and a target
	// agent that lacks it gets the files that are there. An install that
	// finishes an earlier one that did not finish sets it: the user may have
	// edited the skills that install wrote.
	KeepModified bool
	// AfterSave, when set, runs after each save of the install state: once
	// per skill installed, and once at the end. A caller that keeps something
	// in step with the install state updates it there, so that it still
	// matches the state when the process is killed before the install returns.
	AfterSave func()
}

func fetchSkillFile(ctx context.Context, ref, repoDir, skillName, filePath string) ([]byte, error) {
	if repoDir == "" {
		repoDir = stableSkillsRepoPath
	}
	// The skill name is escaped with the file path, as the release source does,
	// so a '#' or '?' in either one stays part of the path.
	fileURL := fmt.Sprintf("%s/%s/%s",
		GetSkillsBaseURL(ctx), ref, skills.EscapeFilePath(repoDir+"/"+skillName+"/"+filePath))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := skills.HTTPClient().Do(req)
	if err != nil {
		return nil, &FetchError{Stage: FetchStageFile, Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, skills.NewHTTPFetchError(FetchStageFile, resp, fmt.Errorf("HTTP %d", resp.StatusCode))
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &FetchError{Stage: FetchStageFile, StatusCode: resp.StatusCode, Err: fmt.Errorf("failed to read response: %w", err)}
	}
	return data, nil
}

// FetchSkillsManifestWithFallback fetches the skills manifest at the given ref.
// If the ref points to a non-existent tag (not-found error), it falls back to
// the embedded manifest's skills version. A manifest that names a skill or file
// outside its directory fails with ErrUnsafeManifestPath, whatever the source.
// Returns the manifest, the (possibly updated) ref, and any error.
func FetchSkillsManifestWithFallback(ctx context.Context, src ManifestSource, ref string, allowFallback bool) (*Manifest, string, error) {
	tag := strings.TrimPrefix(ref, "v")
	manifest, err := src.FetchManifest(ctx, ref)
	if err != nil && allowFallback && clicompat.IsNotFoundError(err) {
		fallbackVersion, fbErr := clicompat.ResolveEmbeddedAgentSkillsVersion()
		if fbErr == nil && fallbackVersion != "" && fallbackVersion != clicompat.AgentSkillsLatest && fallbackVersion != tag {
			log.Warnf(ctx, "Skills version %s not found, falling back to embedded version %s", tag, fallbackVersion)
			ref = "v" + fallbackVersion
			manifest, err = src.FetchManifest(ctx, ref)
		} else if fbErr != nil {
			log.Warnf(ctx, "Could not resolve embedded skills version: %v", fbErr)
		}
	}
	if err != nil {
		return nil, ref, err
	}
	if err := skills.CheckManifestPaths(manifest); err != nil {
		return nil, ref, err
	}
	return manifest, ref, nil
}

// installedSkillsRelease returns the newest recorded raw-skills release and
// whether fallback is safe to consider. Branch refs cannot be ordered, so they
// require a successful latest-release fetch instead of an embedded fallback.
func installedSkillsRelease(state *InstallState) (ref string, allowFallback bool) {
	if state == nil || len(state.Skills) == 0 {
		return "", true
	}
	ref = semver.Canonical("v" + strings.TrimPrefix(state.Release, "v"))
	allowFallback = ref != ""
	// Plugin installs can overwrite state.Release, and selective skill installs
	// can leave files from a newer release. Keep their provenance in the check.
	knownSkills := make(map[string]bool, len(state.Skills))
	for path, record := range state.Files {
		if record.Origin == "" {
			continue
		}
		origin := semver.Canonical("v" + strings.TrimPrefix(record.Origin, "v"))
		if origin == "" {
			allowFallback = false
		} else {
			name, _, _ := strings.Cut(path, "/")
			knownSkills[name] = true
		}
		if semver.Compare(origin, ref) > 0 {
			ref = origin
		}
	}
	// Without raw-file provenance, a mixed legacy/plugin install has no
	// reliable raw-skills release to compare with the fallback.
	if len(state.Plugins) > 0 {
		for name := range state.Skills {
			if !knownSkills[name] {
				allowFallback = false
			}
		}
	}
	return ref, allowFallback
}

// RecordedSkillsRelease returns the raw-skills release that state records, as
// install and update compare it (see installedSkillsRelease): "v"-prefixed, or
// "" when state is nil, has no skills, or records no release. A scope with
// only plugins has no skills release: the release in its state is the
// plugins'.
func RecordedSkillsRelease(state *InstallState) string {
	ref, _ := installedSkillsRelease(state)
	return ref
}

func checkSkillsDowngrade(installedRef, ref string, explicit bool) error {
	if !explicit && semver.Compare(ref, installedRef) < 0 {
		return &RefusedError{Err: fmt.Errorf("refusing to downgrade skills from %s to %s; retry when the latest release is available or set DATABRICKS_SKILLS_REF=%s to select this version explicitly", DisplaySkillsVersion(installedRef), DisplaySkillsVersion(ref), ref)}
	}
	return nil
}

// InstallSkillsForAgents fetches the manifest and installs skills for the given agents.
// This is the core installation function. Callers are responsible for agent detection,
// prompting, and printing the "Installing..." header. Agents that did not get
// every skill are reported in an *AgentSkillsError, after the install state is
// saved.
func InstallSkillsForAgents(ctx context.Context, src ManifestSource, targetAgents []*agents.Agent, opts InstallOptions) error {
	scope := opts.Scope
	if scope == "" {
		scope = ScopeGlobal
	}

	baseDir, err := skillsDir(ctx, scope)
	if err != nil {
		return err
	}

	// For project scope, filter to agents that support it and warn about the rest.
	var cwd string
	if scope == ScopeProject {
		cwd, err = os.Getwd()
		if err != nil {
			return fmt.Errorf("failed to determine working directory: %w", err)
		}
		incompatible := incompatibleAgentNames(targetAgents)
		targetAgents = filterProjectAgents(ctx, targetAgents)
		if len(targetAgents) == 0 {
			return fmt.Errorf("no agents support project-scoped skills. The following detected agents are global-only: %s", strings.Join(incompatible, ", "))
		}
	}

	// Load existing state for idempotency and downgrade checks.
	state, err := LoadState(baseDir)
	if err != nil {
		return fmt.Errorf("failed to load install state: %w", err)
	}

	// A "legacy install" is one from before the CLI tracked install state in a
	// JSON file: skills exist on disk but there's no state file (state == nil).
	// A targeted install (--skills foo) here would write a state file listing only
	// foo, leaving the other on-disk skills untracked. Block it so the user runs a
	// full install first, which rebuilds complete state. Global scope only, since
	// legacy installs only ever wrote to the global dir.
	// hasLegacyInstall lives in update.go (shared with the update/uninstall paths).
	legacyInstall := state == nil && scope == ScopeGlobal && hasLegacyInstall(ctx, baseDir)
	if legacyInstall && len(opts.SpecificSkills) > 0 {
		return &RefusedError{Err: errors.New("legacy install detected without state tracking; run 'databricks aitools install --scope=global --skills-only' (without --skills) first to rebuild state")}
	}

	installedRef, allowFallback := installedSkillsRelease(state)
	allowFallback = allowFallback && !legacyInstall
	rel, err := skills.ResolveRelease(ctx, installedRef, allowFallback)
	if err != nil {
		return err
	}
	WarnLookupFallback(ctx, rel)
	cmdio.LogProgress(ctx, "Using skills version "+DisplaySkillsVersion(rel.Ref))
	cmdio.LogProgress(ctx, "Fetching skills manifest...")
	manifest, ref, err := FetchSkillsManifestWithFallback(ctx, src, rel.Ref, allowFallback && !rel.Pinned)
	if err != nil {
		return err
	}
	if err := checkSkillsDowngrade(installedRef, ref, rel.Pinned); err != nil {
		return err
	}

	if opts.IncludeExperimental && !manifestHasExperimental(manifest) {
		log.Warnf(ctx, "--experimental was set but the manifest at %s exposes no experimental skills. Set DATABRICKS_SKILLS_REF to a release or ref that includes them.", ref)
	}

	// Filter skills based on options, experimental flag, and CLI version.
	targetSkills, err := resolveSkills(ctx, manifest.Skills, opts)
	if err != nil {
		return err
	}
	if len(targetSkills) == 0 {
		return ErrNoSkillsResolved
	}

	params := installParams{
		baseDir: baseDir,
		scope:   scope,
		cwd:     cwd,
		ref:     ref,
	}

	// Install each skill in sorted order for determinism. Idempotency: skip a
	// skill if the same version is already installed, the canonical dir
	// exists, AND every requested agent already has the skill on disk.
	skillNames := slices.DeleteFunc(slices.Sorted(maps.Keys(targetSkills)), func(name string) bool {
		meta := targetSkills[name]
		if state == nil || state.Skills[name] != meta.Version || stateRepoDir(state, name) != meta.RepoDir {
			return false
		}
		if _, statErr := os.Stat(filepath.Join(baseDir, name)); statErr != nil || !allAgentsHaveSkill(ctx, name, targetAgents, scope, cwd) {
			return false
		}
		log.Debugf(ctx, "%s v%s already installed for all agents, skipping", name, meta.Version)
		return true
	})

	// The skills KeepModified keeps as they are.
	keepModified := map[string]bool{}
	if opts.KeepModified {
		for _, name := range skillNames {
			keepModified[name] = keepsModifiedSkill(ctx, state, name, params)
		}
	}

	if opts.KeepHandPlacedSkills {
		if agent, name, found := handPlacedSkill(ctx, targetAgents, skillNames, params, state, keepModified); found {
			return &RefusedError{Err: fmt.Errorf("kept the %s skill in the skills directory of %s, which an install would move aside; run 'databricks aitools install' to replace it", name, agent.DisplayName)}
		}
	}

	// Scoped to the loop, not the manifest fetch above, so earlier warnings print
	// as plain lines instead of racing the live spinner's redraw.
	sp := cmdio.NewSpinner(ctx)
	defer sp.Close()

	// The state is merged into the existing one (loaded above), so skills from
	// previous installs (e.g., experimental skills from a prior run) are
	// preserved. Each skill is recorded once it is in place (see
	// recordInstalledSkill), so an install that stops early, by cancellation or
	// by an error on a later skill, keeps a record of the skills it finished,
	// and the next install skips them (see the idempotency check above).
	if state == nil {
		state = &InstallState{SchemaVersion: CurrentSchemaVersion}
	}
	if state.Skills == nil {
		state.Skills = make(map[string]string, len(targetSkills))
	}
	if state.RepoDirs == nil {
		state.RepoDirs = make(map[string]string, len(state.Skills)+len(targetSkills))
	}
	if state.Files == nil {
		state.Files = map[string]FileRecord{}
	}
	// setInstallInfo records how this install ran. Until the last skill is in,
	// the release is left as it was: an existing state keeps its release, as the
	// skills not reached yet are still at it, and a first install records none.
	// A pinned update compares the release to tell whether it is done (see
	// UpdateSkills), so a release recorded before every skill is in would make
	// it skip the skills this install did not reach.
	setInstallInfo := func(release string) {
		if release != "" {
			state.Release = release
		}
		state.LastUpdated = time.Now()
		// IncludeExperimental reflects the last invocation's flag value. The
		// Skills map may still contain experimental entries from a prior run
		// with the flag enabled; this field does not retroactively remove them.
		state.IncludeExperimental = opts.IncludeExperimental
		state.Scope = scope
		if opts.SkillsOnly {
			for _, a := range targetAgents {
				// Without its CLI on PATH the agent could not have had the
				// plugin: install suggests --skills-only for that case too, and
				// update should migrate the agent once the CLI is there.
				if a.Plugin != nil && a.HasBinary(ctx) && !slices.Contains(state.SkillsOnlyAgents, a.Name) {
					state.SkillsOnlyAgents = append(state.SkillsOnlyAgents, a.Name)
				}
			}
			slices.Sort(state.SkillsOnlyAgents)
		}
	}
	saveState := func() error {
		if err := SaveState(baseDir, state); err != nil {
			return err
		}
		if opts.AfterSave != nil {
			opts.AfterSave()
		}
		return nil
	}

	failures := map[*agents.Agent]*AgentSkillsFailure{}

	for _, name := range skillNames {
		meta := targetSkills[name]

		var failed map[*agents.Agent]error
		if keepModified[name] {
			// A kept skill keeps its recorded version and files.
			log.Warnf(ctx, "Warning: keeping %q at %s: its installed files were modified.", name, state.Skills[name])
			failed = exposeSkill(ctx, name, agentsWithoutSkill(ctx, name, targetAgents, params), params, useSymlinksFor(params.scope, targetAgents), nil)
		} else {
			sp.Update("Installing " + name + "...")
			var records map[string]FileRecord
			records, failed, err = installSkillForAgents(ctx, name, meta, targetAgents, params)
			if err != nil {
				return err
			}
			recordInstalledSkill(state, name, meta, records)
			setInstallInfo("")
			if err := saveState(); err != nil {
				return err
			}
		}
		for a, agentErr := range failed {
			f := failures[a]
			if f == nil {
				f = &AgentSkillsFailure{Agent: a, Total: len(targetSkills), Err: agentErr}
				failures[a] = f
			}
			f.Skills++
		}
	}

	// Skills skipped as already installed are recorded at their version.
	for name, meta := range targetSkills {
		if keepModified[name] {
			continue
		}
		state.Skills[name] = meta.Version
		state.RepoDirs[name] = meta.RepoDir
	}
	setInstallInfo(ref)
	if err := saveState(); err != nil {
		return err
	}

	// Stop the spinner before the summary so its transient line doesn't linger
	// above the persistent "Installed N skills." output.
	sp.Close()

	// When no agent got any skill, the summary would read as a success. An
	// agent that got some of them counts: its own line names what is missing.
	gotAny := slices.ContainsFunc(targetAgents, func(a *agents.Agent) bool {
		f := failures[a]
		return f == nil || f.Partial()
	})
	if gotAny {
		noun := "skills"
		if len(targetSkills) == 1 {
			noun = "skill"
		}
		// Name the directory so an agent can open the installed SKILL.md files
		// instead of searching the filesystem for them.
		cmdio.LogProgress(ctx, fmt.Sprintf("Installed %d %s in %s.", len(targetSkills), noun, filepath.ToSlash(baseDir)))
	}
	if len(failures) == 0 {
		return nil
	}
	agentsErr := &AgentSkillsError{}
	for _, a := range targetAgents {
		if f := failures[a]; f != nil {
			agentsErr.Failures = append(agentsErr.Failures, *f)
		}
	}
	return agentsErr
}

// recordInstalledSkill records skill name, which was just installed at meta
// with the files records, in state. Its stale file records are dropped first,
// so files removed or renamed in a new version don't leave orphaned records.
func recordInstalledSkill(state *InstallState, name string, meta SkillMeta, records map[string]FileRecord) {
	state.Skills[name] = meta.Version
	state.RepoDirs[name] = meta.RepoDir
	clearFileRecords(state.Files, name)
	maps.Copy(state.Files, records)
}

// skillsDir returns the base skills directory for the given scope.
func skillsDir(ctx context.Context, scope string) (string, error) {
	if scope == ScopeProject {
		return ProjectSkillsDir(ctx)
	}
	return GlobalSkillsDir(ctx)
}

// filterProjectAgents returns only agents that support project scope and warns about skipped agents.
func filterProjectAgents(ctx context.Context, targetAgents []*agents.Agent) []*agents.Agent {
	var compatible []*agents.Agent
	for _, a := range targetAgents {
		if a.SupportsProjectSkills {
			compatible = append(compatible, a)
		} else {
			cmdio.LogProgress(ctx, "Skipped "+a.DisplayName+": does not support project-scoped skills.")
		}
	}
	return compatible
}

// incompatibleAgentNames returns the display names of agents that do not support project scope.
func incompatibleAgentNames(targetAgents []*agents.Agent) []string {
	var names []string
	for _, a := range targetAgents {
		if !a.SupportsProjectSkills {
			names = append(names, a.DisplayName)
		}
	}
	return names
}

// resolveSkills filters the manifest skills based on the install options,
// experimental flag, and CLI version constraints.
func resolveSkills(ctx context.Context, manifestSkills map[string]SkillMeta, opts InstallOptions) (map[string]SkillMeta, error) {
	isSpecific := len(opts.SpecificSkills) > 0
	cliVersion := build.GetInfo().Version
	isDev := build.GetInfo().IsDevelopment()

	// Start with all skills or only the requested ones.
	var candidates map[string]SkillMeta
	if isSpecific {
		candidates = make(map[string]SkillMeta, len(opts.SpecificSkills))
		for _, name := range opts.SpecificSkills {
			meta, ok := manifestSkills[name]
			if !ok {
				return nil, &SkillError{Skill: name, Reason: ReasonSkillNotFound, Detail: "not found"}
			}
			candidates[name] = meta
		}
	} else {
		candidates = manifestSkills
	}

	result := make(map[string]SkillMeta, len(candidates))
	for name, meta := range candidates {
		if reason := skills.UnportableSkill(name, meta.Files); reason != "" {
			if isSpecific {
				return nil, &SkillError{Skill: name, Reason: ReasonUnportableSkill, Detail: "cannot be installed: " + reason}
			}
			log.Warnf(ctx, "Skipping skill %q: %s", name, reason)
			continue
		}

		if meta.IsExperimental() && !opts.IncludeExperimental {
			if isSpecific {
				return nil, &SkillError{Skill: name, Reason: ReasonExperimentalSkill, Detail: "is experimental; use --experimental to install"}
			}
			log.Debugf(ctx, "Skipping experimental skill %s", name)
			continue
		}

		if meta.MinCLIVer != "" && !isDev && semver.Compare("v"+cliVersion, "v"+meta.MinCLIVer) < 0 {
			if isSpecific {
				return nil, &SkillError{Skill: name, Reason: ReasonVersionIncompatible, Detail: fmt.Sprintf("requires CLI version %s (running %s)", meta.MinCLIVer, cliVersion)}
			}
			log.Warnf(ctx, "Skipping %s: requires CLI version %s (running %s)", name, meta.MinCLIVer, cliVersion)
			continue
		}

		result[name] = meta
	}
	return result, nil
}

// InstallAfterAppsInitYes gives skill files to every detected agent after a
// "yes" at the question of `apps init`. An agent that already has the
// databricks plugin keeps it and gets no skill files next to it (without
// suggesting removing that plugin), and an agent that did not get the skills
// is printed with the step `aitools install` prints. Unlike `databricks
// aitools install --scope=global --skills-only`, it does not record the
// skills-only choice in install state, because the user did not decline the
// plugin: a later `aitools update` may still migrate eligible agents to it.
// The install stores the consent to keep the tools up to date that the "yes"
// gives, and records itself in the execution (see Installer.Run), so the
// auto-updater does nothing after the command. Installing the skills is an optional step
// of apps init, so a run that installed nothing and printed why, such as a
// release without a skill this CLI can install, is no failure.
func InstallAfterAppsInitYes(ctx context.Context) error {
	rerun := InstallInvocation{Scope: ScopeGlobal, SkillsOnly: true}
	_, err := Installer{
		Caller:  CallerAppsInit,
		Plan:    BuildPlan(ctx, Deps{}, agents.DetectInstalled(ctx), ScopeGlobal, true, false),
		Options: InstallOptions{Scope: ScopeGlobal},
		Rerun:   rerun,
	}.Run(ctx)
	if errors.Is(err, ErrRunLocked) {
		// Running apps init again would start another app, so the step names
		// the command that installs the skills alone.
		cmdText, _ := CommandText(runtime.GOOS, rerun, nil)
		return fmt.Errorf("another Databricks AI tools installation or update is already running; to install the skills when it finishes, run: %s", cmdText)
	}
	// An optional setup step (apps init) has nothing to install; that is no
	// failure for it.
	if errors.Is(err, ErrNoSkillsResolved) {
		cmdio.LogString(ctx, NoSkillsResolvedMessage)
		return nil
	}
	// Each agent that did not get the skills was printed with its own step;
	// the caller's warning would name neither.
	if _, ok := errors.AsType[*AgentErrors](err); ok {
		return nil
	}
	return WithRecovery(ctx, rerun, err)
}

// PrintInstallingFor prints the "Installing..." header with agent names.
func PrintInstallingFor(ctx context.Context, targetAgents []*agents.Agent) {
	names := make([]string, len(targetAgents))
	for i, a := range targetAgents {
		names[i] = a.DisplayName
	}
	cmdio.LogString(ctx, fmt.Sprintf("Installing Databricks skills for %s...", strings.Join(names, ", ")))
}

// hasSkillsOnDisk checks if a directory contains subdirectories starting with "databricks".
func hasSkillsOnDisk(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "databricks") {
			return true
		}
	}
	return false
}

// allAgentsHaveSkill returns true if every agent in the list has the named
// skill directory present (either as a real directory or symlink).
func allAgentsHaveSkill(ctx context.Context, skillName string, targetAgents []*agents.Agent, scope, cwd string) bool {
	for _, agent := range targetAgents {
		agentSkillDir, err := agentSkillsDirForScope(ctx, agent, scope, cwd)
		if err != nil {
			return false
		}
		if _, err := os.Stat(filepath.Join(agentSkillDir, skillName)); err != nil {
			return false
		}
	}
	return true
}

// installParams bundles the parameters for installSkillForAgents to keep the signature manageable.
type installParams struct {
	baseDir string
	scope   string
	cwd     string
	ref     string
}

// installSkillForAgents installs one skill in the canonical directory and
// exposes it to each agent. An agent that cannot get it is logged and returned
// in failed with its error; the other agents still get the skill.
func installSkillForAgents(ctx context.Context, skillName string, meta SkillMeta, detectedAgents []*agents.Agent, params installParams) (records map[string]FileRecord, failed map[*agents.Agent]error, err error) {
	canonicalDir := filepath.Join(params.baseDir, skillName)
	// Told apart before the canonical copy is replaced: an agent's copy from
	// an earlier install matches the files there now, not the new ones.
	handPlaced := map[*agents.Agent]bool{}
	for _, agent := range detectedAgents {
		_, _, handPlaced[agent] = handPlacedSkill(ctx, []*agents.Agent{agent}, []string{skillName}, params, nil, nil)
	}
	records, err = installSkillToDir(ctx, params.ref, meta.RepoDir, meta.SourceName, canonicalDir, meta.Files)
	if err != nil {
		return nil, nil, err
	}
	return records, exposeSkill(ctx, skillName, detectedAgents, params, useSymlinksFor(params.scope, detectedAgents), handPlaced), nil
}

// useSymlinksFor reports whether a skill installed for targetAgents is
// exposed to them by a symlink to the canonical directory instead of a copy:
// always for project scope, and for global scope when there are several.
func useSymlinksFor(scope string, targetAgents []*agents.Agent) bool {
	return scope == ScopeProject || len(targetAgents) > 1
}

// keepsModifiedSkill reports whether the install keeps skillName, which state
// records, as it is (see InstallOptions.KeepModified): its canonical directory
// exists, and it or an agent's copy is not exactly what the CLI recorded.
func keepsModifiedSkill(ctx context.Context, state *InstallState, skillName string, params installParams) bool {
	if state == nil {
		return false
	}
	if _, ok := state.Skills[skillName]; !ok {
		return false
	}
	if _, err := os.Stat(filepath.Join(params.baseDir, skillName)); err != nil {
		return false
	}
	return !skillPrunable(ctx, params.baseDir, skillName, params.scope, params.cwd, state)
}

// agentsWithoutSkill returns the target agents whose skills directory has no
// entry named skillName. A link whose target is missing is an entry: exposing
// the skill to that agent would move the link aside.
func agentsWithoutSkill(ctx context.Context, skillName string, targetAgents []*agents.Agent, params installParams) []*agents.Agent {
	var missing []*agents.Agent
	for _, agent := range targetAgents {
		agentSkillDir, err := agentSkillsDirForScope(ctx, agent, params.scope, params.cwd)
		if err != nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(agentSkillDir, skillName)); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, agent)
		}
	}
	return missing
}

// exposeSkill exposes the skill in the canonical directory to each agent, by a
// symlink or a copy. An agent that cannot get it is logged and returned with
// its error; the other agents still get the skill. handPlaced marks the agents
// whose entry of skillName the CLI did not install (see handPlacedSkill).
func exposeSkill(ctx context.Context, skillName string, detectedAgents []*agents.Agent, params installParams, useSymlinks bool, handPlaced map[*agents.Agent]bool) map[*agents.Agent]error {
	canonicalDir := filepath.Join(params.baseDir, skillName)
	failed := map[*agents.Agent]error{}

	for _, agent := range detectedAgents {
		agentSkillDir, err := agentSkillsDirForScope(ctx, agent, params.scope, params.cwd)
		if err != nil {
			log.Warnf(ctx, "Skipped %s: %v", agent.DisplayName, err)
			failed[agent] = err
			continue
		}

		destDir := filepath.Join(agentSkillDir, skillName)

		if err := backupThirdPartySkill(ctx, destDir, canonicalDir, skillName, agent.DisplayName, handPlaced[agent]); err != nil {
			log.Warnf(ctx, "Failed to back up existing skill for %s: %v", agent.DisplayName, err)
			failed[agent] = err
			continue
		}

		if useSymlinks {
			symlinkTarget := canonicalDir
			// For project scope, use relative symlinks so they work for teammates.
			if params.scope == ScopeProject {
				rel, relErr := filepath.Rel(filepath.Dir(destDir), canonicalDir)
				if relErr == nil {
					symlinkTarget = rel
				}
			}
			if err := createSymlink(symlinkTarget, destDir); err != nil {
				log.Debugf(ctx, "Symlink failed for %s, copying instead: %v", agent.DisplayName, err)
				if err := copyDir(canonicalDir, destDir); err != nil {
					log.Warnf(ctx, "Failed to install for %s: %v", agent.DisplayName, err)
					failed[agent] = err
					continue
				}
			}
			log.Debugf(ctx, "Installed %q for %s (symlinked)", skillName, agent.DisplayName)
		} else {
			// Copy from canonical dir instead of re-downloading.
			if err := copyDir(canonicalDir, destDir); err != nil {
				log.Warnf(ctx, "Failed to install for %s: %v", agent.DisplayName, err)
				failed[agent] = err
				continue
			}
			log.Debugf(ctx, "Installed %q for %s", skillName, agent.DisplayName)
		}
	}

	return failed
}

// agentSkillsDirForScope returns the agent's skills directory for the given scope.
func agentSkillsDirForScope(ctx context.Context, agent *agents.Agent, scope, cwd string) (string, error) {
	if scope == ScopeProject {
		return agent.ProjectSkillsDir(cwd), nil
	}
	return agent.SkillsDir(ctx)
}

// agentSkillsDir is a directory the CLI may have exposed skills in for an agent.
type agentSkillsDir struct {
	path string
	// legacy marks a directory the agent no longer reads, where earlier CLI
	// versions installed skills (see agents.Agent.LegacySkillsDirs).
	legacy bool
}

// agentSkillsDirsForScope returns every directory the CLI may have exposed
// skills in for the agent: its skills directory first, then, in the global
// scope, the legacy ones. It is for reading and removing what the CLI
// installed; installs write to the first only.
func agentSkillsDirsForScope(ctx context.Context, agent *agents.Agent, scope, cwd string) []agentSkillsDir {
	dir, err := agentSkillsDirForScope(ctx, agent, scope, cwd)
	if err != nil {
		return nil
	}
	dirs := []agentSkillsDir{{path: dir}}
	if scope != ScopeProject {
		for _, legacy := range agent.LegacySkillsDirs(ctx) {
			dirs = append(dirs, agentSkillsDir{path: legacy, legacy: true})
		}
	}
	return dirs
}

// removable reports whether the entry for skillName in d is ours and safe to
// remove (see exposureRemovable). In a legacy directory only a link into the
// canonical store counts: later updates write copies to the agent's current
// directory and record their checksums, so a copy left in the old one no longer
// matches and cannot be claimed.
func (d agentSkillsDir) removable(entry, canonicalDir, skillName string, state *InstallState) bool {
	if d.legacy {
		if fi, err := os.Lstat(entry); err == nil && fi.Mode()&os.ModeSymlink == 0 {
			return false
		}
	}
	return exposureRemovable(entry, canonicalDir, skillName, state)
}

// hasExposure reports whether d has an entry for skillName that points at the
// canonical copy or may be a copy of it. In a legacy directory only a link into
// the store counts.
func (d agentSkillsDir) hasExposure(skillName, canonicalDir string) bool {
	entry := filepath.Join(d.path, skillName)
	if d.legacy {
		if fi, err := os.Lstat(entry); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			return false
		}
	}
	return skillExposureExists(entry, canonicalDir)
}

// backupThirdPartySkill moves destDir to a temp directory if it exists and is not
// a symlink pointing to canonicalDir. This preserves skills installed by other tools.
// The move of a handPlaced entry, one the CLI did not install, is a warning.
func backupThirdPartySkill(ctx context.Context, destDir, canonicalDir, skillName, agentName string, handPlaced bool) error {
	_, err := os.Lstat(destDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	// If it's a symlink to our canonical dir, no backup needed.
	if linksTo(destDir, canonicalDir) {
		return nil
	}

	backupDir, err := os.MkdirTemp("", fmt.Sprintf("databricks-skill-backup-%s-*", skillName))
	if err != nil {
		return fmt.Errorf("failed to create backup directory: %w", err)
	}

	backupDest := filepath.Join(backupDir, skillName)
	if err := movePathWithCrossDeviceFallback(ctx, destDir, backupDest); err != nil {
		return fmt.Errorf("failed to move existing skill: %w", err)
	}

	// The user's or another tool's entry is replaced by the Databricks skill
	// from now on, so the user is told where it went. A copy of an earlier
	// install is not theirs.
	if handPlaced {
		log.Warnf(ctx, "Existing %q for %s moved to %s", skillName, agentName, filepath.ToSlash(backupDest))
	} else {
		log.Debugf(ctx, "Existing %q for %s moved to %s", skillName, agentName, filepath.ToSlash(backupDest))
	}
	return nil
}

// handPlacedSkill returns the first target agent and skill whose entry in the
// agent's skills directory is neither a link to the canonical skill nor a copy
// of a subset of its files. installSkillForAgents would move such an entry
// aside; a link or a copy is what an earlier install that did not finish left.
// For a skill in keptModified, whose files in the canonical directory the user
// may have edited, a directory with exactly the files state records is such a
// copy too.
func handPlacedSkill(ctx context.Context, targetAgents []*agents.Agent, skillNames []string, params installParams, state *InstallState, keptModified map[string]bool) (*agents.Agent, string, bool) {
	for _, agent := range targetAgents {
		agentSkillDir, err := agentSkillsDirForScope(ctx, agent, params.scope, params.cwd)
		if err != nil {
			continue
		}
		for _, name := range skillNames {
			path := filepath.Join(agentSkillDir, name)
			fi, err := os.Lstat(path)
			if err != nil {
				continue
			}
			canonicalDir := filepath.Join(params.baseDir, name)
			if linksTo(path, canonicalDir) || isCopyOf(path, canonicalDir) {
				continue
			}
			if keptModified[name] && fi.IsDir() && dirMatchesRecords(path, name, state) {
				continue
			}
			return agent, name, true
		}
	}
	return nil, "", false
}

// linksTo reports whether path is a symlink whose target is canonicalDir.
func linksTo(path, canonicalDir string) bool {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Clean(filepath.Join(filepath.Dir(path), target))
	}
	return target == canonicalDir
}

// isCopyOf reports whether dir is a directory, not a link, whose every file is
// a regular file with the same contents as the file at the same path in
// canonicalDir.
func isCopyOf(dir, canonicalDir string) bool {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	if fi, err := os.Stat(canonicalDir); err != nil || !fi.IsDir() {
		return false
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errNotCopy
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		ours, err := os.ReadFile(filepath.Join(canonicalDir, rel))
		if err != nil {
			return err
		}
		theirs, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(ours, theirs) {
			return errNotCopy
		}
		return nil
	})
	return err == nil
}

var errNotCopy = errors.New("not a copy")

func movePathWithCrossDeviceFallback(ctx context.Context, src, dest string) error {
	if err := renamePath(ctx, src, dest); err != nil {
		if !isCrossDeviceRenameError(err) {
			return err
		}
		if err := copyPath(src, dest); err != nil {
			return err
		}
		if err := os.RemoveAll(src); err != nil {
			return fmt.Errorf("failed to remove original path after copy: %w", err)
		}
	}
	return nil
}

func isCrossDeviceRenameError(err error) bool {
	if errors.Is(err, syscall.EXDEV) {
		return true
	}
	if runtime.GOOS != "windows" {
		return false
	}

	errno, ok := errors.AsType[syscall.Errno](err)
	return ok && errno == syscall.Errno(17) // ERROR_NOT_SAME_DEVICE
}

// installSkillToDir downloads a skill's files into destDir and returns a
// FileRecord per file (keyed by "<skillName>/<file>", forward slashes) capturing
// the sha256 of the bytes written, so a later update can prune only the files we
// wrote that the user hasn't modified.
func installSkillToDir(ctx context.Context, ref, repoDir, skillName, destDir string, files []string) (map[string]FileRecord, error) {
	parentDir := filepath.Dir(destDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create skills directory: %w", err)
	}
	tmpDir, err := os.MkdirTemp(parentDir, "."+filepath.Base(destDir)+"-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("failed to create temporary skill directory: %w", err)
	}
	cleanupTmp := true
	defer func() {
		if !cleanupTmp {
			return
		}
		if err := removeAllRetried(ctx, tmpDir); err != nil {
			log.Warnf(ctx, "Failed to remove the temporary skill directory %s: %v", tmpDir, err)
		}
	}()

	var mu sync.Mutex
	records := make(map[string]FileRecord, len(files))

	// Fetch files concurrently. Each file is a separate HTTPS GET, so
	// wall-clock time is dominated by per-request TLS handshakes rather
	// than payload size.
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(fetchConcurrency)
	for _, file := range files {
		g.Go(func() error {
			content, err := fetchFileFn(gctx, ref, repoDir, skillName, file)
			if err != nil {
				return fmt.Errorf("failed to fetch %s/%s/%s at %s: %w", repoDir, skillName, filepath.ToSlash(file), ref, err)
			}
			destPath := filepath.Join(tmpDir, file)
			if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
				return fmt.Errorf("failed to create directory: %w", err)
			}
			log.Debugf(gctx, "Downloading %s/%s", skillName, file)
			if err := os.WriteFile(destPath, content, 0o644); err != nil {
				return fmt.Errorf("failed to write %s: %w", file, err)
			}
			sum := sha256.Sum256(content)
			mu.Lock()
			records[skillName+"/"+filepath.ToSlash(file)] = FileRecord{
				SHA256: hex.EncodeToString(sum[:]),
				Origin: ref,
			}
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	if err := replaceDir(ctx, destDir, tmpDir); err != nil {
		return nil, err
	}
	cleanupTmp = false
	return records, nil
}

// replaceDir swaps tmpDir into destDir. An existing destDir is moved aside
// first and restored if the swap fails. A failed move aside or swap is a
// *MoveIntoPlaceError.
func replaceDir(ctx context.Context, destDir, tmpDir string) error {
	parentDir := filepath.Dir(destDir)
	base := filepath.Base(destDir)

	var backupParent string
	var backupDest string
	if _, err := os.Lstat(destDir); err == nil {
		var mkErr error
		backupParent, mkErr = os.MkdirTemp(parentDir, "."+base+"-backup-*.tmp")
		if mkErr != nil {
			return fmt.Errorf("failed to create backup directory: %w", mkErr)
		}
		backupDest = filepath.Join(backupParent, base)
		if err := renamePath(ctx, destDir, backupDest); err != nil {
			_ = os.RemoveAll(backupParent)
			return &MoveIntoPlaceError{Err: fmt.Errorf("failed to move existing skill aside: %w", err)}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to inspect existing skill: %w", err)
	}

	if err := renamePath(ctx, tmpDir, destDir); err != nil {
		if backupDest != "" {
			if restoreErr := renamePath(ctx, backupDest, destDir); restoreErr != nil {
				return &MoveIntoPlaceError{Err: fmt.Errorf("failed to move skill into place: %w (also failed to restore existing skill: %v)", err, restoreErr)} //nolint:errorlint // only the primary error belongs in the chain
			}
			// The existing skill is back in destDir; its backup directory is empty.
			_ = os.RemoveAll(backupParent)
		}
		return &MoveIntoPlaceError{Err: fmt.Errorf("failed to move skill into place: %w", err)}
	}

	if backupParent != "" {
		if err := removeAllRetried(ctx, backupParent); err != nil {
			log.Warnf(ctx, "Failed to remove the previous version of the skill at %s: %v", backupParent, err)
		}
	}
	return nil
}

func copyPath(src, dest string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return fmt.Errorf("failed to read symlink: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		return os.Symlink(target, dest)
	}
	if info.IsDir() {
		return copyDir(src, dest)
	}
	return copyFile(src, dest, info.Mode())
}

// copyDir copies all files from src to dest, recreating the directory structure.
func copyDir(src, dest string) error {
	if err := os.RemoveAll(dest); err != nil {
		return fmt.Errorf("failed to remove existing path: %w", err)
	}

	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)

		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", rel, err)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func copyFile(src, dest string, mode fs.FileMode) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, mode.Perm())
}

func createSymlink(source, dest string) error {
	// ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("failed to create parent directory: %w", err)
	}

	// remove existing symlink or directory
	if err := os.RemoveAll(dest); err != nil {
		return fmt.Errorf("failed to remove existing path: %w", err)
	}

	// create symlink
	if err := os.Symlink(source, dest); err != nil {
		return fmt.Errorf("failed to create symlink: %w", err)
	}

	return nil
}

package aitools

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

// listSkillsFn is the function used to render the skills list.
// It is a package-level var so tests can replace the data-fetching layer.
var listSkillsFn = defaultListSkills

func NewListCmd() *cobra.Command {
	var scopeFlag string
	var projectFlag, globalFlag bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List installed skills and plugins",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Reject the legacy --project --global combination here so it
			// doesn't silently degrade to --scope=both. Users who want both
			// scopes should use --scope=both (the new explicit spelling).
			if projectFlag && globalFlag && scopeFlag == "" {
				return withCategory(errors.New("cannot use --global and --project together"), protos.AitoolsErrorCategoryInvalidFlags)
			}

			projectFlag, globalFlag, err := parseScopeFlag(scopeFlag, projectFlag, globalFlag, true)
			if err != nil {
				return withCategory(err, protos.AitoolsErrorCategoryInvalidFlags)
			}

			// list: empty scope = show both. --scope=both also lands here.
			scope := explicitScope(projectFlag, globalFlag)
			funnelFrom(cmd.Context()).setScope(scope)
			return listSkillsFn(cmd, scope)
		},
	}

	cmd.Flags().StringVar(&scopeFlag, "scope", "", "Scope to show: project, global, or both (default: both)")
	cmd.Flags().BoolVar(&projectFlag, "project", false, "Show only project-scoped skills")
	cmd.Flags().BoolVar(&globalFlag, "global", false, "Show only globally-scoped skills")
	markScopeBoolsDeprecated(cmd)
	return instrumentCommand(cmd, protos.AitoolsCommandList)
}

// listOutput is the structured representation of `aitools list` used by both
// text rendering and `--output json` consumers. The JSON shape is part of
// the public CLI contract; do not break field names or types. The agents field
// is additive (omitempty) and does not affect the existing skills/summary shape.
type listOutput struct {
	Release string                  `json:"release"`
	Skills  []skillEntry            `json:"skills"`
	Summary map[string]scopeSummary `json:"summary"`
	Agents  []agentEntry            `json:"agents,omitempty"`

	// scopeReleases maps each loaded scope to the release that update labels
	// its plugin records with. It differs from Release when a compatibility pin
	// older than the installed releases keeps each scope at its own release.
	scopeReleases map[string]string
}

// agentEntry is one agent in `list --output json`. The JSON carries an entry for
// every registry agent so the extension sees the full set; the text view still
// lists only agents with a plugin install, so these fields are additive.
type agentEntry struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	// Managed is whether the CLI can install and track a databricks plugin for it.
	Managed bool `json:"managed"`
	// Detected is the CLI's presence verdict (Agent.IsPreselected), so consumers get
	// the same answer the CLI would act on.
	Detected bool `json:"detected"`
	// SupportsProjectScope reports whether a default install (plugin for plugin
	// agents, skills otherwise) works in project scope, so consumers can offer a
	// project-scoped install without hardcoding which agents allow it.
	SupportsProjectScope bool `json:"supports_project_scope"`
	// Installed maps CLI scope -> the install found there; always present, empty
	// when nothing is installed, matching the skills shape.
	Installed map[string]installInfo `json:"installed"`
}

// hasPluginInstall reports whether any scope holds a databricks plugin install
// (as opposed to raw skill files).
func (a agentEntry) hasPluginInstall() bool {
	for _, info := range a.Installed {
		if info.Delivery == deliveryPlugin.String() {
			return true
		}
	}
	return false
}

// installInfo is one agent's install in one CLI scope: how the databricks tools
// were delivered there, and the version recorded for that delivery.
type installInfo struct {
	// Delivery is deliveryPlugin ("plugin") when the CLI installed the databricks
	// plugin through the agent's own CLI, or deliverySkills ("skills") when raw
	// skill files were installed instead.
	Delivery    string `json:"delivery"`
	Version     string `json:"version,omitempty"`
	NativeScope string `json:"native_scope,omitempty"`
}

type skillEntry struct {
	Name          string            `json:"name"`
	LatestVersion string            `json:"latest_version"`
	Experimental  bool              `json:"experimental"`
	Installed     map[string]string `json:"installed"`
}

type scopeSummary struct {
	Installed int `json:"installed"`
	Total     int `json:"total"`

	// loaded preserves text rendering semantics without changing the JSON contract.
	loaded bool
}

func defaultListSkills(cmd *cobra.Command, scope string) error {
	ctx := cmd.Context()

	out, err := buildListOutput(ctx, scope)
	if err != nil {
		return err
	}

	switch root.OutputType(cmd) {
	case flags.OutputJSON:
		return renderJSON(cmd.OutOrStdout(), out)
	default:
		renderListText(ctx, out, scope)
		return nil
	}
}

// buildListOutput fetches the manifest and per-scope install state and
// returns the structured listOutput. scope=="" loads both scopes; "global"
// or "project" loads only that scope.
func buildListOutput(ctx context.Context, scope string) (listOutput, error) {
	globalState, projectState := loadListScopeStates(ctx, scope)

	// The listing names one release, so it resolves against the newest
	// release of the scopes whose install state actually belongs to them.
	var scopes []string
	if globalState != nil {
		scopes = append(scopes, installer.ScopeGlobal)
	}
	if projectState != nil {
		scopes = append(scopes, installer.ScopeProject)
	}
	rel, err := installer.ResolveInstalledRelease(ctx, scopes...)
	if err != nil {
		return listOutput{}, err
	}
	installer.WarnLookupFallback(ctx, rel)

	src := &installer.GitHubManifestSource{}
	manifest, ref, err := installer.FetchSkillsManifestWithFallback(ctx, src, rel.Ref, !rel.Pinned)
	if err != nil {
		return listOutput{}, fmt.Errorf("failed to fetch manifest: %w", err)
	}

	names := slices.Sorted(maps.Keys(manifest.Skills))

	out := listOutput{
		Release: installer.DisplaySkillsVersion(ref),
		Skills:  make([]skillEntry, 0, len(names)),
		Summary: map[string]scopeSummary{},
	}

	globalCount, projectCount := 0, 0
	for _, name := range names {
		meta := manifest.Skills[name]
		entry := skillEntry{
			Name:          name,
			LatestVersion: meta.Version,
			Experimental:  meta.IsExperimental(),
			Installed:     map[string]string{},
		}
		if globalState != nil {
			if v, ok := globalState.Skills[name]; ok {
				entry.Installed[installer.ScopeGlobal] = v
				globalCount++
			}
		}
		if projectState != nil {
			if v, ok := projectState.Skills[name]; ok {
				entry.Installed[installer.ScopeProject] = v
				projectCount++
			}
		}
		out.Skills = append(out.Skills, entry)
	}

	// Include a summary entry for every scope that was queried, even when the
	// install state is missing — agents should see "0/N" rather than guess
	// from the absence of a key.
	if scope != installer.ScopeProject {
		out.Summary[installer.ScopeGlobal] = scopeSummary{Installed: globalCount, Total: len(names), loaded: globalState != nil}
	}
	if scope != installer.ScopeGlobal {
		out.Summary[installer.ScopeProject] = scopeSummary{Installed: projectCount, Total: len(names), loaded: projectState != nil}
	}

	// Filter unloaded scopes here so buildAgentEntries can assume every state
	// it receives is non-nil.
	states := map[string]*installer.InstallState{}
	if globalState != nil {
		states[installer.ScopeGlobal] = globalState
	}
	if projectState != nil {
		states[installer.ScopeProject] = projectState
	}
	out.Agents = buildAgentEntries(ctx, states)
	// The command memoizes the latest-release lookup, so this repeats it only
	// for the compatibility manifest, which is usually cached.
	out.scopeReleases = map[string]string{}
	for s := range states {
		r, err := installer.ResolveInstalledRelease(ctx, s)
		if err != nil {
			log.Debugf(ctx, "could not resolve the %s skills release, comparing its plugins with %s: %v", s, out.Release, err)
			continue
		}
		out.scopeReleases[s] = installer.DisplaySkillsVersion(r.Ref)
	}

	return out, nil
}

// buildAgentEntries reports state for every supported agent in the registry:
// detection (binary on PATH and config dir on disk), whether the CLI can manage
// a databricks plugin for it, and the per-scope install found for it.
// states maps CLI scope -> install state and must contain only non-nil states;
// the caller filters scopes it did not load. Status across scopes is left for
// the renderer (and JSON consumers) to derive from the per-scope versions, so no
// cross-scope record is merged away here.
func buildAgentEntries(ctx context.Context, states map[string]*installer.InstallState) []agentEntry {
	entries := make([]agentEntry, 0, len(agents.Registry))
	for _, a := range agents.Registry {
		entry := agentEntry{
			Name:        a.Name,
			DisplayName: a.DisplayName,
			Managed:     a.Plugin != nil,
			Detected:    a.IsPreselected(ctx),
			// A default install delivers the plugin when there is one, so its
			// project support decides; --skills-only is not the default.
			SupportsProjectScope: a.SupportsProjectSkills,
		}
		if a.Plugin != nil {
			entry.SupportsProjectScope = a.SupportsProjectPlugin
		}

		// Always emit an installed map, empty when nothing is installed, so the
		// JSON shape matches skillEntry ("installed": {}) rather than omitting it.
		entry.Installed = map[string]installInfo{}
		for scope, st := range states {
			if rec, ok := st.Plugins[a.Name]; ok {
				entry.Installed[scope] = installInfo{
					Delivery:    deliveryPlugin.String(),
					Version:     rec.Version,
					NativeScope: rec.Scope,
				}
				continue
			}
			// A skills install produces no plugin record, so fall back to the
			// agent's own skills dir on disk. This covers both skills-only agents
			// (Plugin == nil) and plugin-capable agents installed with
			// --skills-only, which are otherwise indistinguishable here.
			if agentHasSkillsInScope(ctx, a, scope) {
				entry.Installed[scope] = installInfo{
					Delivery: deliverySkills.String(),
					Version:  installer.DisplaySkillsVersion(st.Release),
				}
			}
		}

		entries = append(entries, entry)
	}
	return entries
}

// agentHasSkillsInScope reports whether databricks skills are present in the
// agent's own skills directory for the given CLI scope. It is the on-disk
// install signal for skills installs, which have no plugin record to consult.
// In the global scope it also counts links into the CLI's skills in a legacy
// skills directory (see agents.Agent.LegacySkillsDirs) that point at something
// that exists; a databricks skill another tool put there, a stale copy or a
// dangling link does not count.
func agentHasSkillsInScope(ctx context.Context, a *agents.Agent, scope string) bool {
	if scope == installer.ScopeProject {
		if !a.SupportsProjectSkills {
			return false
		}
		cwd, err := os.Getwd()
		if err != nil {
			return false
		}
		return agents.HasDatabricksSkillsIn(a.ProjectSkillsDir(cwd))
	}
	if dir, err := a.SkillsDir(ctx); err == nil && agents.HasDatabricksSkillsIn(dir) {
		return true
	}
	baseDir, err := installer.GlobalSkillsDir(ctx)
	if err != nil {
		return false
	}
	for _, dir := range a.LegacySkillsDirs(ctx) {
		if installer.HasLinkedSkillsIn(dir, baseDir) {
			return true
		}
	}
	return false
}

// loadListScopeStates loads the global and project install states allowed by
// scope. When both directories resolve to the same directory (in the home
// directory), the single state file is loaded once and attributed by
// state.Scope.
func loadListScopeStates(ctx context.Context, scope string) (globalState, projectState *installer.InstallState) {
	globalDir, gErr := installer.GlobalSkillsDir(ctx)
	projectDir, pErr := installer.ProjectSkillsDir(ctx)
	if gErr == nil && pErr == nil && mcp.SamePath(globalDir, projectDir) {
		state := loadStateForDir(ctx, globalDir, "global")
		g, p := splitSharedState(state)
		if scope != installer.ScopeProject {
			globalState = g
		}
		if scope != installer.ScopeGlobal {
			projectState = p
		}
		return globalState, projectState
	}

	if scope != installer.ScopeProject && gErr == nil {
		globalState = loadStateForDir(ctx, globalDir, "global")
	}
	if scope != installer.ScopeGlobal && pErr == nil {
		projectState = loadStateForDir(ctx, projectDir, "project")
	}
	return globalState, projectState
}

// loadStateForScope returns the install state for the named scope when the
// scope filter allows it. excludeScope is the scope value that means "skip
// loading this one" (so passing ScopeProject to the global loader skips
// global when --scope=project).
func loadStateForScope(ctx context.Context, scopeFilter, excludeScope string, dirFn func(context.Context) (string, error), label string) *installer.InstallState {
	if scopeFilter == excludeScope {
		return nil
	}
	dir, err := dirFn(ctx)
	if err != nil {
		return nil
	}
	return loadStateForDir(ctx, dir, label)
}

func loadStateForDir(ctx context.Context, dir, label string) *installer.InstallState {
	state, err := installer.LoadState(dir)
	if err != nil {
		log.Debugf(ctx, "Could not load %s install state: %v", label, err)
		return nil
	}
	return state
}

func renderListText(ctx context.Context, out listOutput, scope string) {
	bothScopes := scope == "" &&
		out.Summary[installer.ScopeGlobal].loaded &&
		out.Summary[installer.ScopeProject].loaded

	// Split experimental skills into their own group so they are clearly
	// separated from the stable set rather than interleaved alphabetically.
	var stable, experimental []skillEntry
	for _, s := range out.Skills {
		if s.Experimental {
			experimental = append(experimental, s)
		} else {
			stable = append(stable, s)
		}
	}

	// The text view keeps its original "Plugin installs:" section: only agents with
	// a recorded plugin install are shown here, so an agent whose only install is
	// raw skills isn't labeled as a plugin (its skills show in the table below).
	// The richer per-agent detection state (every registry agent, skills installs
	// included) is JSON-only, for the extension.
	var pluginInstalls []agentEntry
	for _, a := range out.Agents {
		if a.hasPluginInstall() {
			pluginInstalls = append(pluginInstalls, a)
		}
	}

	if len(pluginInstalls) > 0 {
		cmdio.LogString(ctx, "Plugin installs:")
		cmdio.LogString(ctx, "")
		var ab strings.Builder
		atw := tabwriter.NewWriter(&ab, 0, 4, 2, ' ', 0)
		fmt.Fprintln(atw, "  AGENT\tSTATUS")
		for _, a := range pluginInstalls {
			fmt.Fprintf(atw, "  %s\t%s\n", agentDisplayName(a.Name), agentStatusLabel(a, out.Release, out.scopeReleases))
		}
		atw.Flush()
		cmdio.LogString(ctx, ab.String())
		cmdio.LogString(ctx, "")
	}

	cmdio.LogString(ctx, "Available raw skill directories ("+versionToken(out.Release)+"):")
	cmdio.LogString(ctx, "")
	cmdio.LogString(ctx, renderSkillTable(stable, bothScopes))

	if len(experimental) > 0 {
		cmdio.LogString(ctx, "Experimental skills:")
		cmdio.LogString(ctx, "")
		cmdio.LogString(ctx, renderSkillTable(experimental, bothScopes))
	}

	cmdio.LogString(ctx, summaryLine(out, scope))
}

// renderSkillTable formats a NAME/VERSION/INSTALLED table for a group of skills.
func renderSkillTable(skills []skillEntry, bothScopes bool) string {
	var buf strings.Builder
	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  NAME\tVERSION\tINSTALLED")
	for _, s := range skills {
		fmt.Fprintf(tw, "  %s\tv%s\t%s\n", s.Name, s.LatestVersion, installedStatusFromEntry(s, bothScopes))
	}
	tw.Flush()
	return buf.String()
}

// agentStatusLabel renders the text-view status for an agent, collapsing the
// per-scope plugin records into a single line. A stale scope (version !=
// release) is surfaced over an up-to-date one so an outdated install is never
// hidden; project is preferred when every scope matches release. A scope in
// scopeReleases is compared with its own release instead of release. Skills
// installs are skipped: this line reports the plugin, and their versions would
// otherwise decide the status of an agent that also has a plugin in another
// scope.
func agentStatusLabel(a agentEntry, release string, scopeReleases map[string]string) string {
	// picked is separate from version because an empty version ("version
	// unknown") is a real pick, not "nothing picked yet".
	version, picked, upToDate := "", false, true
	for _, scope := range []string{installer.ScopeProject, installer.ScopeGlobal} {
		info, ok := a.Installed[scope]
		if !ok || info.Delivery != deliveryPlugin.String() {
			continue
		}
		want := release
		if r, ok := scopeReleases[scope]; ok {
			want = r
		}
		stale := info.Version != want
		if !picked || (upToDate && stale) {
			version, picked = info.Version, true
		}
		if stale {
			upToDate = false
		}
	}

	if upToDate {
		return "databricks plugin · " + versionToken(version) + " · up to date"
	}
	return "databricks plugin · " + versionToken(version) + " · update available"
}

func installedStatusFromEntry(s skillEntry, bothScopes bool) string {
	globalVer := s.Installed[installer.ScopeGlobal]
	projectVer := s.Installed[installer.ScopeProject]

	if globalVer == "" && projectVer == "" {
		return "not installed"
	}

	if bothScopes && globalVer != "" && projectVer != "" {
		return versionLabel(projectVer, s.LatestVersion) + " (project, global)"
	}

	if projectVer != "" {
		label := versionLabel(projectVer, s.LatestVersion)
		if bothScopes {
			return label + " (project)"
		}
		return label
	}

	label := versionLabel(globalVer, s.LatestVersion)
	if bothScopes {
		return label + " (global)"
	}
	return label
}

// versionLabel formats version with update status.
func versionLabel(installed, latest string) string {
	if installed == latest {
		return "v" + installed + " (up to date)"
	}
	return "v" + installed + " (update available)"
}

func summaryLine(out listOutput, scope string) string {
	g, gOK := out.Summary[installer.ScopeGlobal]
	p, pOK := out.Summary[installer.ScopeProject]

	switch {
	case gOK && pOK:
		// Mirror prior behavior: only print the dual-scope line when both
		// scopes have a state file; otherwise only mention the one that does.
		if g.loaded && p.loaded {
			return fmt.Sprintf("%d/%d raw skill directories installed (global), %d/%d (project)", g.Installed, g.Total, p.Installed, p.Total)
		}
		if p.loaded {
			return fmt.Sprintf("%d/%d raw skill directories installed (project)", p.Installed, p.Total)
		}
		return fmt.Sprintf("%d/%d raw skill directories installed (global)", g.Installed, g.Total)
	case pOK:
		return fmt.Sprintf("%d/%d raw skill directories installed (project)", p.Installed, p.Total)
	default:
		return fmt.Sprintf("%d/%d raw skill directories installed (global)", g.Installed, g.Total)
	}
}

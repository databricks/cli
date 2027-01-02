package aitools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// Prompt text shared by install, uninstall and the mcp commands.
const (
	// canceledMessage is printed when the user declines at a prompt, and the command ends without a change.
	canceledMessage = "Canceled."
)

// Package-level seams for testability. Tests override these via helpers in
// install_test.go.
var (
	promptAgentSelection     = defaultPromptAgentSelection
	installSkillsForAgentsFn = installer.InstallSkillsForAgents
	installPluginForAgentFn  = installer.InstallPluginForAgent
	recordPluginInstallsFn   = installer.RecordPluginInstalls
	cleanupLegacyFn          = installer.RemoveLegacyRawSkills
	pluginAlreadyInstalledFn = pluginAlreadyInstalled
	probePluginCLIFn         = installer.ProbePluginCLI
)

// errNoAgentsSelected is returned when the picker is confirmed with nothing
// checked. The funnel reports it as CANCELLED: the user chose to act on nothing.
var errNoAgentsSelected = errors.New("at least one agent must be selected")

// promptsSupported is the aitools package-wide prompt gate: it reports whether
// a command may show its prompts (install's prompts, the update and uninstall
// scope pickers, the uninstall confirm, the mcp add and remove pickers), and it
// is the Interactive value of the install, update, uninstall, list and version
// funnel events. Agents often run commands in a pseudo-terminal (Cursor,
// Copilot in the VS Code terminal) where stdin looks like a TTY but nobody can
// answer a TUI prompt. Agent detection is the SDK's list of agent environment
// variables:
// https://github.com/databricks/databricks-sdk-go/blob/main/useragent/agent.go
// An agent caller always gets the documented non-interactive behavior, as a
// run without a terminal does.
func promptsSupported(ctx context.Context) bool {
	return cmdio.IsPromptSupported(ctx) && useragent.AgentProvider() == ""
}

// noPromptsNote says that prompts were skipped because the caller is a coding
// agent. It names the detected agent by its --agents value when it has one.
func noPromptsNote() string {
	provider := useragent.AgentProvider()
	detected := "a coding agent was"
	if provider == "multiple" {
		detected = "more than one coding agent was"
	} else if agent := agents.AgentForProvider(provider); agent != nil {
		detected = fmt.Sprintf("a coding agent (%s) was", agent.Name)
	}
	return fmt.Sprintf("No prompts shown because %s detected.", detected)
}

// logSkippedPromptNote prints noPromptsNote where a prompt would otherwise
// have run on a terminal: a person may be at it with an agent env var
// inherited from an agent session, and the note says why the prompt they
// expect is gone. Without a terminal nothing is printed: no caller is shown
// prompts there.
func logSkippedPromptNote(ctx context.Context) {
	if cmdio.IsPromptSupported(ctx) && !promptsSupported(ctx) {
		cmdio.LogString(ctx, noPromptsNote())
	}
}

// agentCallerNote is printed when install skips its prompts on a terminal
// because the caller is a coding agent. It is noPromptsNote followed by the
// flags of `databricks aitools install` that would have replaced the skipped
// prompts. The command is named because the deprecated
// `experimental aitools skills install` alias does not accept these flags.
func agentCallerNote(missingFlags []string) string {
	return fmt.Sprintf("%s Pass %s to databricks aitools install to choose what to install.", noPromptsNote(), strings.Join(missingFlags, " and "))
}

// delivery is how the databricks tools are delivered to one agent.
type delivery int

const (
	// deliveryPlugin installs the databricks plugin through the agent's own CLI.
	deliveryPlugin delivery = iota
	// deliverySkills copies raw skill files (agents with no headless plugin
	// install: OpenCode, Antigravity, Cursor; or any agent under --skills-only).
	deliverySkills
	// deliverySkip does nothing for the agent and explains why.
	deliverySkip
)

// String returns the delivery name used in `list --output json`, so the install
// plan and the list output name the same thing the same way.
func (d delivery) String() string {
	switch d {
	case deliveryPlugin:
		return "plugin"
	case deliverySkills:
		return "skills"
	case deliverySkip:
		return "skip"
	default:
		return "unknown"
	}
}

// agentPlanItem is the resolved plan for one agent: what we'll do and why.
type agentPlanItem struct {
	agent             *agents.Agent
	delivery          delivery
	scope             string                      // agent-native plugin scope (deliveryPlugin only)
	reason            string                      // why the agent is skipped (deliverySkip only)
	skipErrorCategory protos.AitoolsErrorCategory // error category for the skip (deliverySkip only)
	explicit          bool                        // named via --agents (blocking it is an error)
	// cliMissing marks a detected plugin agent whose CLI is not on PATH, or
	// whose CLI is on PATH but cannot run its plugin command, so the plugin
	// cannot be installed: it gets skill files instead (deliverySkills), or
	// keeps the plugin it already has (deliveryPlugin, nothing is installed).
	cliMissing bool
	// cliDetail is why the plugin command of a cliMissing agent whose CLI is
	// on PATH failed, as the probe reported it; empty when the CLI is not on
	// PATH.
	cliDetail string
	// projectPlugin marks a skills fallback in a directory where the agent
	// already loads a databricks plugin that does not cover the install scope:
	// a project or local plugin for a global install, or a personal (user or
	// local) plugin for a project install. That directory sees both.
	projectPlugin bool
	// pluginRemoval is set for a plugin agent skipped under --skills-only
	// because it already has the databricks plugin (deliverySkip only): the
	// step that removes the plugin, so the agent can get skill files instead.
	// Unless the agent was named via --agents, it counts as set up: it keeps
	// the plugin it has.
	pluginRemoval string
}

// agentChoice is one row in the interactive agent picker.
type agentChoice struct {
	agent     *agents.Agent
	label     string
	preselect bool
}

func NewInstallCmd() *cobra.Command {
	return newInstallCmd(true)
}

// newInstallCmd builds the install command. recordSkillsOnly says whether
// --skills-only records the user's choice of raw skills, so update keeps those
// agents off the plugin. The deprecated `experimental aitools skills install`
// alias passes false: it always adds --skills-only to keep its pre-plugin
// behavior, so its users did not decline the plugin.
func newInstallCmd(recordSkillsOnly bool) *cobra.Command {
	var skillsFlag, agentsFlag, scopeFlag, pathFlag string
	var includeExperimental, skillsOnly bool
	var projectFlag, globalFlag bool
	var auth *root.TelemetryAuth

	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install Databricks skills and plugins for coding agents",
		Long: `Install Databricks skills and plugins for detected coding agents.

By default this installs the databricks plugin through each agent's own CLI
(Claude Code, Codex, GitHub Copilot). Agents without a headless plugin install
(` + strings.Join(agents.SkillsOnlyNames(), ", ") + `) get raw skill files, and so does a
detected plugin agent whose CLI is not on PATH (for example a desktop or IDE
install) or cannot run its plugin command, and is not named with --agents,
unless it already has the plugin, which is read from the agent's own plugin
list or config. A named agent whose CLI is not on PATH or cannot run its
plugin command fails; add --skills-only to give it skill files.

Escape hatches:
  --skills-only          Install raw skill files instead of the plugin (cannot be used with --path).
                         An agent that already has the plugin keeps it and gets no skill files;
                         remove the plugin first to switch it to skill files.
  --skills name1,name2   Install only the named skills (with --skills-only/--path).
  --path <dir>           Write resolved skill files to a directory (no agents, no state).

Agent selection:
  --agents <name>[,...]  Act only on the named agents (works for undetected ones).
  (unset, interactive)   A picker over all known agents, detected ones pre-checked.
  (unset, non-interactive) Act on every detected agent.

Non-interactive runs (no terminal, or called by a coding agent) never prompt:
scope defaults to global and agents to every detected one. On a terminal, a
coding agent caller gets a note saying so.

Output:
  --output json          Emit a structured result instead of text. Requires --scope
                         and --agents so the command runs without interactive prompts.

The command exits with code 1 when it sets up nothing: no agent is detected,
every agent is skipped or fails to install, or no skill in the release can be
installed (also with --path).

Supported agents: ` + strings.Join(agents.SupportedNames(), ", "),
		Example: `  # Install a selected skill for coding agents.
  databricks aitools install --skills-only --skills databricks-ai-runtime

  # Write a selected skill to a custom directory (omit --skills-only).
  databricks aitools install --skills databricks-ai-runtime --path ./skills`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			// install is not wrapped by instrumentCommand, so it sets up the
			// latest-release memo itself: the skills install and the plugin
			// records resolve the release separately.
			ctx := skills.WithLatestReleaseMemo(cmd.Context())
			jsonMode := installOutputIsJSON(cmd)
			if jsonMode {
				// JSON mode emits only the structured result on stdout; silence all
				// human-readable progress (via cmdio.LogProgress) so nothing but the
				// JSON document is written.
				ctx = cmdio.WithQuiet(ctx)
			}

			ctx = withPluginProbes(ctx)

			interactive := promptsSupported(ctx)
			funnel := startFunnel(ctx, protos.AitoolsCommandInstall, installModeType(skillsOnly, pathFlag), interactive)
			defer func() { funnel.finish(ctx, err) }()

			if skillsOnly && pathFlag != "" {
				return withCategory(errors.New("cannot use --skills-only with --path; --path always writes raw skill files"), protos.AitoolsErrorCategoryInvalidFlags)
			}

			// --path is a plain file dump with no agents or install state, so there
			// is no per-agent result to report. Reject --output json here rather than
			// letting the dump run and silently emit no JSON.
			if jsonMode && pathFlag != "" {
				return withCategory(errors.New("cannot use --output json with --path; --path writes raw skill files and produces no JSON result"), protos.AitoolsErrorCategoryInvalidFlags)
			}

			opts := installer.InstallOptions{
				IncludeExperimental: includeExperimental,
				SpecificSkills:      splitAndTrim(skillsFlag),
				SkillsOnly:          skillsOnly && recordSkillsOnly,
			}

			// --skills cherry-picks individual skill files, which only applies to
			// raw-skills delivery. The plugin is installed in full, so reject
			// --skills unless raw skills were requested via --skills-only or --path.
			if len(opts.SpecificSkills) > 0 && !skillsOnly && pathFlag == "" {
				return withCategory(errors.New("--skills requires --skills-only or --path; the databricks plugin is installed in full"), protos.AitoolsErrorCategoryInvalidFlags)
			}

			src := &installer.GitHubManifestSource{}

			// --path is a dumb dump: no agents, no scope, no state.
			if pathFlag != "" {
				funnel.step(ctx, protos.AitoolsCommandStepFlagsValidated)
				// When every skill is filtered out (e.g. all experimental without
				// --experimental) this fails with ErrNoSkillsResolved, so a caller
				// does not take the empty directory for skills.
				if _, err := installer.DumpSkillsToPath(ctx, src, pathFlag, opts); err != nil {
					return withRecovery(ctx, installInvocation{path: pathFlag, skills: skillsFlag, experimental: includeExperimental}, err)
				}
				funnel.step(ctx, protos.AitoolsCommandStepSkillsDumped)
				return nil
			}

			projectFlag, globalFlag, err := parseScopeFlag(scopeFlag, projectFlag, globalFlag, false)
			if err != nil {
				return withCategory(err, protos.AitoolsErrorCategoryInvalidFlags)
			}

			// JSON output must be fully non-interactive: every choice has to come
			// from flags so no scope prompt or agent picker is shown.
			// Require the flags those prompts would otherwise resolve, and fail
			// fast naming them.
			if jsonMode {
				var missing []string
				if !projectFlag && !globalFlag {
					missing = append(missing, "--scope")
				}
				if agentsFlag == "" {
					missing = append(missing, "--agents")
				}
				if len(missing) > 0 {
					return withCategory(fmt.Errorf("--output json requires %s so the command runs without interactive prompts", strings.Join(missing, " and ")), protos.AitoolsErrorCategoryInvalidFlags)
				}
			}
			// A scope flag sets the scope here, so --project with --global is a
			// flag error; the scope prompt below runs only when no flag is set.
			var scope string
			if projectFlag || globalFlag {
				scope, err = resolveScope(projectFlag, globalFlag)
				if err != nil {
					return withCategory(err, protos.AitoolsErrorCategoryInvalidFlags)
				}
				if scope == installer.ScopeProject {
					if inHome, homeErr := isHomeScopeCollision(ctx); homeErr == nil && inHome {
						return withCategory(errors.New("cannot use --scope=project in the home directory because it shares the global skills directory; use --scope=global or run from a project directory"), protos.AitoolsErrorCategoryInvalidFlags)
					}
				}
			}

			// Recovery steps repeat this run with the choices made so far, so a
			// copied command never widens to every agent or the global scope.
			// Agents chosen by flag or in the picker are named; without a
			// choice the re-run detects the same agents again.
			rerun := installInvocation{
				scope:        scope,
				skills:       skillsFlag,
				skillsOnly:   skillsOnly,
				experimental: includeExperimental,
				jsonOutput:   jsonMode,
			}

			// Validate --agents with the other flags, before the scope prompt.
			var targetAgents []*agents.Agent
			explicit := agentsFlag != ""
			if explicit {
				targetAgents, err = resolveAgentNames(ctx, agentsFlag)
				if err != nil {
					return err
				}
				funnel.setTargets(targetAgents)
				rerun.agents = joinAgentNames(targetAgents)
			}
			funnel.step(ctx, protos.AitoolsCommandStepFlagsValidated)

			// A person may be at this terminal with an agent env var inherited
			// from an agent session, so say why the prompts they would expect
			// were skipped.
			if !interactive && cmdio.IsPromptSupported(ctx) {
				var missing []string
				if scope == "" {
					missing = append(missing, "--scope")
				}
				if !explicit {
					missing = append(missing, "--agents")
				}
				if len(missing) > 0 {
					cmdio.LogString(ctx, agentCallerNote(missing))
				}
			}

			if scope == "" {
				scope, err = resolveScopeWithPrompt(ctx, interactive)
				if err != nil {
					return withRecovery(ctx, rerun, err)
				}
				rerun.scope = scope
			}
			if scope == installer.ScopeGlobal {
				if globalDir, dirErr := installer.GlobalSkillsDir(ctx); dirErr == nil {
					if existing, loadErr := installer.LoadState(globalDir); loadErr == nil && existing != nil && existing.Scope == installer.ScopeProject {
						return withCategory(errors.New("project-scoped skills are already installed in the home directory; run 'databricks aitools uninstall --scope=project' before installing globally"), protos.AitoolsErrorCategoryInvalidFlags)
					}
				}
			}
			opts.Scope = scope
			funnel.setScope(scope)
			funnel.step(ctx, protos.AitoolsCommandStepScopeResolved)

			if !explicit {
				targetAgents, err = selectAgents(ctx, scope, skillsOnly, interactive)
				if err != nil {
					return withRecovery(ctx, rerun, err)
				}
				if len(targetAgents) == 0 {
					printNoAgentsMessage(ctx, rerun)
					// Nothing to act on, like an empty --path dump, but the run
					// still fails, so a caller does not take it for a setup.
					funnel.finishWith(ctx, protos.AitoolsCommandOutcomeNothingToDo, protos.AitoolsErrorCategoryUnspecified)
					return errNoAgentSetUp
				}
				if interactive {
					rerun.agents = joinAgentNames(targetAgents)
				}
			}

			plan := buildPlan(ctx, targetAgents, scope, skillsOnly, explicit)
			funnel.setAgents(plan)
			funnel.step(ctx, protos.AitoolsCommandStepAgentsSelected)
			// The picker selection confirms the plan; runs without the picker
			// confirm it implicitly. The picker labels show which agents get
			// skill files instead of the plugin.
			funnel.step(ctx, protos.AitoolsCommandStepPlanConfirmed)
			if !explicit && interactive {
				printInstallScope(ctx, scope)
			}
			// Only a run past this point waits for the telemetry auth. A run that
			// ended earlier (a flag error, a canceled prompt, no agent detected,
			// a --path dump) uploads its events only if auth had already resolved,
			// so it stays instant. The funnel therefore under-counts the fastest
			// early exits (which usually end before auth resolves), and their
			// STARTED events, relative to slower ones such as a canceled prompt.
			auth.WaitAtExit = true

			var outcomes []agentOutcome
			var runErr error
			defer func() {
				logInstallEvent(ctx, plan, installOpts{
					Scope:        opts.Scope,
					Experimental: opts.IncludeExperimental,
				}, classifyInstallError(topLevelFailure(runErr)), outcomes)
			}()

			outcomes, runErr = executePlan(ctx, src, plan, opts, rerun, jsonMode, nil)
			// Auto-install keeps only the global scope up to date. A run that
			// set some agents up and failed others stores the consent too, and
			// says so before its error: the next command would store it anyway.
			if scope == installer.ScopeGlobal && anyInstalled(outcomes) {
				if storeInstallConsent(ctx) && !jsonMode {
					for _, line := range installConsentNotice(ctx, outcomes) {
						cmdio.LogString(ctx, line)
					}
				}
			}
			for _, s := range deliverySteps(outcomes) {
				funnel.step(ctx, s)
			}
			switch {
			case runErr == nil:
				// The deferred funnel.finish records SUCCESS; a kept plugin counts
				// like an installed one, unless nothing else was done.
				if onlyKeptPlugins(outcomes) {
					funnel.finishWith(ctx, protos.AitoolsCommandOutcomeNothingToDo, protos.AitoolsErrorCategoryUnspecified)
				}
			case topLevelFailure(runErr) == nil:
				// Named agents failed, or no agent was set up. A skip has no error
				// type of its own, so take the category from the outcomes, not runErr.
				funnel.finishWith(ctx, protos.AitoolsCommandOutcomeFailure, firstFailureCategory(outcomes))
			default:
				// Finish on the real failure here: JSON mode returns the
				// ErrAlreadyPrinted sentinel below.
				funnel.finish(ctx, runErr)
			}

			if jsonMode {
				if jerr := renderJSON(cmd.OutOrStdout(), buildInstallOutput(ctx, rerun, opts.Scope, outcomes, runErr)); jerr != nil {
					// Rendering failed, so the JSON the caller parses is broken.
					// Report the render error unless the run already failed for
					// another reason.
					if runErr == nil {
						runErr = jerr
					}
					return runErr
				}
				// The JSON payload is the only thing on stdout and already reports
				// the outcome. On failure, exit non-zero without root printing a
				// duplicate "Error: ..." line to stderr; root prints errors itself
				// (see cmd/root/root.go), so ErrAlreadyPrinted is how a command
				// opts out of that
				if runErr != nil {
					return root.ErrAlreadyPrinted
				}
				return nil
			}
			return withRecovery(ctx, rerun, runErr)
		},
	}

	cmd.Flags().StringVar(&skillsFlag, "skills", "", "Specific skills to install (comma-separated)")
	cmd.Flags().StringVar(&agentsFlag, "agents", "", "Agents to install for (comma-separated, e.g. claude-code,cursor)")
	cmd.Flags().BoolVar(&includeExperimental, "experimental", false, "Include experimental skills")
	cmd.Flags().BoolVar(&skillsOnly, "skills-only", false, "Install raw skill files instead of the plugin, except for an agent that already has the plugin (cannot be used with --path)")
	cmd.Flags().StringVar(&pathFlag, "path", "", "Write resolved skill files to this directory instead of using --skills-only (no agents, no state)")
	cmd.Flags().StringVar(&scopeFlag, "scope", "", "Install scope: project or global (default: global, or prompt when interactive)")
	cmd.Flags().BoolVar(&projectFlag, "project", false, "Install to project directory (cwd)")
	cmd.Flags().BoolVar(&globalFlag, "global", false, "Install globally (default)")
	markScopeBoolsDeprecated(cmd)
	// Resolve auth best-effort and time-bounded so telemetry can upload.
	auth = root.WithTelemetryAuth(cmd)
	return cmd
}

// installOutputIsJSON reports whether --output json was requested. Unlike list,
// install can run detached from root: the legacy `skills install` alias builds an
// install command with newInstallCmd and executes it directly (see
// newLegacySkillsInstallCmd), so the root-supplied --output flag may be absent.
// Treat a missing flag as text rather than panicking the way root.OutputType
// would.
func installOutputIsJSON(cmd *cobra.Command) bool {
	f := cmd.Flag("output")
	if f == nil {
		return false
	}
	out, ok := f.Value.(*flags.Output)
	return ok && *out == flags.OutputJSON
}

// selectAgents returns the agents to act on when --agents is not given. The
// interactive path shows a picker over all known agents; the non-interactive
// path acts on detected agents, matching today's default. Skills delivery only
// needs a config dir, so in --skills-only mode an agent is "detected" by its
// config dir (PATH-independent); plugin delivery additionally detects agents by
// their CLI binary on PATH, which fixes the Codex/Copilot config-dir miss.
func selectAgents(ctx context.Context, scope string, skillsOnly, interactive bool) ([]*agents.Agent, error) {
	// Interactive: the picker decides; a prompt error or empty selection is a real
	// error, not a "nothing detected" no-op.
	if interactive {
		choices := agentChoices(ctx, scope, skillsOnly)
		if len(choices) == 0 {
			// Agents were detected but none can be acted on in this scope; the
			// caller prints the no-agents message rather than showing an empty picker.
			return nil, nil
		}
		return promptAgentSelection(ctx, scope, choices)
	}

	var selected []*agents.Agent
	for _, a := range agents.Registry {
		if agentFound(ctx, a, skillsOnly) {
			selected = append(selected, a)
		}
	}
	return selected, nil
}

// agentFound reports whether a is detected in this mode: by its config dir, or
// also by its CLI on PATH unless the run is --skills-only.
func agentFound(ctx context.Context, a *agents.Agent, skillsOnly bool) bool {
	if skillsOnly {
		return a.Detected(ctx)
	}
	return a.Detected(ctx) || a.HasBinary(ctx)
}

// agentChoices builds the interactive picker rows. Every detected agent is shown
// in the detection list with its state, but only agents that can actually be
// acted on in the chosen scope (plugin or skills delivery) become selectable
// options. Agents that would be skipped (e.g. a files-only agent under project
// scope) are listed with their reason but are not checkboxes, so the picker never
// offers an option that does nothing.
func agentChoices(ctx context.Context, scope string, skillsOnly bool) []agentChoice {
	cmdio.LogString(ctx, "Detecting coding agents...")
	var choices []agentChoice
	for _, a := range agents.Registry {
		item := planItemFor(ctx, a, scope, skillsOnly, false)
		label := agentChoiceLabel(ctx, a, item, skillsOnly)
		cmdio.LogString(ctx, fmt.Sprintf("  %-16s %s", a.DisplayName, label))
		if item.delivery == deliverySkip {
			continue
		}
		choices = append(choices, agentChoice{
			agent: a,
			label: a.DisplayName + "  " + label,
			// Under --skills-only, an agent whose config dir exists also starts
			// checked, so a plugin agent whose CLI is not on PATH is included
			// as in the non-interactive run. The usual pre-checks still apply.
			preselect: a.IsPreselected(ctx) || (skillsOnly && a.Detected(ctx)),
		})
	}
	return choices
}

// agentChoiceLabel is the picker label: the detection state, plus the skip
// reason when the agent can't be acted on in the chosen scope. Under
// --skills-only every found agent gets raw skills, so it is labeled "skills",
// except an agent that already has the plugin: it is skipped with the reason.
// An agent whose CLI is missing, or cannot run its plugin command, shows the
// skill files it gets instead of the plugin, or that it keeps the plugin it
// already has.
func agentChoiceLabel(ctx context.Context, a *agents.Agent, item agentPlanItem, skillsOnly bool) string {
	state := a.DisplayState(ctx)
	label := agentStateLabel(state)
	if skillsOnly && state != agents.StateNotFound {
		label = deliverySkills.String()
	}
	switch {
	case item.delivery == deliverySkip:
		return label + " · " + item.reason
	case item.cliMissing && item.cliDetail != "" && item.delivery == deliverySkills:
		return fmt.Sprintf("skills · '%s plugin' not available", a.Binary)
	case item.cliMissing && item.cliDetail != "" && item.delivery == deliveryPlugin:
		return fmt.Sprintf("plugin installed · '%s plugin' not available", a.Binary)
	case item.cliMissing && item.delivery == deliverySkills:
		return "skills · CLI not found"
	case item.cliMissing && item.delivery == deliveryPlugin:
		return "plugin installed · CLI not found"
	}
	return label
}

// agentStateLabel is the short human label for a detection state.
func agentStateLabel(s agents.DisplayState) string {
	switch s {
	case agents.StateAvailable:
		return "plugin"
	case agents.StateInstalledCLIMissing:
		return "plugin · CLI not found"
	case agents.StateFilesOnly:
		return "skills"
	default:
		return "not found"
	}
}

func defaultPromptAgentSelection(ctx context.Context, scope string, choices []agentChoice) ([]*agents.Agent, error) {
	options := make([]huh.Option[string], 0, len(choices))
	byName := make(map[string]*agents.Agent, len(choices))
	for _, c := range choices {
		options = append(options, huh.NewOption(c.label, c.agent.Name).Selected(c.preselect))
		byName[c.agent.Name] = c.agent
	}

	var selected []string
	field := agentPickerField(scope, options, &selected)
	form := huh.NewForm(huh.NewGroup(field)).WithShowHelp(false)
	if err := runPicker(newPicker(form, field.GetFiltering)); err != nil {
		return nil, promptError(err)
	}
	if len(selected) == 0 {
		return nil, errNoAgentsSelected
	}

	result := make([]*agents.Agent, 0, len(selected))
	for _, name := range selected {
		result = append(result, byName[name])
	}
	return result, nil
}

// agentPickerHelp is the help line of the agent picker. Enter installs the
// selected agents: install runs the plan straight after the picker.
const agentPickerHelp = "space to toggle, enter to install, esc to cancel"

func agentPickerField(scope string, options []huh.Option[string], selected *[]string) *huh.MultiSelect[string] {
	return huh.NewMultiSelect[string]().
		Title(agentPickerTitle(scope)).
		Description(agentPickerHelp).
		Options(options...).
		Value(selected)
}

// pickerModel runs a form as huh's Run does, except that Esc cancels it too.
// The install and mcp pickers share it.
type pickerModel struct {
	form *huh.Form
	// searching reports whether a multi-select in the form is searching. Esc
	// then belongs to the form, which leaves the search. Nil for a form with no
	// search.
	searching func() bool
	// onKey runs after each message the form takes; nil when nothing depends on
	// the keys.
	onKey    func()
	canceled bool
}

func (p *pickerModel) Init() tea.Cmd { return p.form.Init() }

func (p *pickerModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.Code == tea.KeyEscape && (p.searching == nil || !p.searching()) {
		p.canceled = true
		return p, tea.Quit
	}
	next, cmd := p.form.Update(msg)
	p.form = next.(*huh.Form)
	if p.onKey != nil {
		p.onKey()
		// The form renders its fields as it takes a message, so an empty one
		// shows what onKey set.
		next, refresh := p.form.Update(nil)
		p.form = next.(*huh.Form)
		return p, tea.Batch(cmd, refresh)
	}
	return p, cmd
}

// View draws nothing once Esc canceled the picker, so Esc leaves no picker on screen. Ctrl+C interrupts the program,
// which keeps the last frame, as huh's Run does. It reports focus, as huh's Run does.
func (p *pickerModel) View() tea.View {
	if p.canceled {
		return tea.NewView("")
	}
	v := tea.NewView(p.form.View())
	v.ReportFocus = true
	return v
}

// newPicker returns the program of form, whose search searching reports (nil for
// none). Run sets the commands that submit and cancel a form, and newPicker sets
// them too, since it runs the form without Run.
func newPicker(form *huh.Form, searching func() bool) *pickerModel {
	form.SubmitCmd = tea.Quit
	form.CancelCmd = tea.Interrupt
	return &pickerModel{form: form, searching: searching}
}

// runPicker runs the picker p and returns huh.ErrUserAborted when the user
// cancels it, with Esc or Ctrl+C. The picker draws on stderr, so a redirected
// stdout gets none of it. runPicker takes no context, so its program passes no
// cmdio.TeaContextOptions: Bubble Tea reads the process's environment, and an
// MSYS2 pty or FakeTTY on stderr gets no window size.
func runPicker(p *pickerModel) error {
	return runPickerWith(p, os.Stdin, os.Stderr)
}

// runPickerWith is runPicker reading keys from in and drawing on out, so tests
// can drive a picker through pipes. Shift+Enter submits and Shift+Backspace
// deletes, as in the forms run through cmdio.RunHuhField; the picker runs its
// form in its own program, which would otherwise miss that filter. The program
// is cmdio's, so on a terminal it also waits for the terminal's answers before
// it quits.
func runPickerWith(p *pickerModel, in io.Reader, out io.Writer) error {
	_, err := cmdio.NewTeaProgram(p, in, out, cmdio.ShiftKeysAsPlain).Run()
	return pickerError(p.canceled, err)
}

// pickerError is the result of a picker's program: a cancel, by Esc or Ctrl+C,
// is huh.ErrUserAborted, as huh's Run returns it.
func pickerError(canceled bool, err error) error {
	if canceled || errors.Is(err, tea.ErrInterrupted) {
		return huh.ErrUserAborted
	}
	return err
}

// buildPlan resolves the per-agent delivery and scope. Plugin-first: an agent
// with a headless plugin install gets the plugin; --skills-only gives skills
// to every agent except one that already has the plugin, which is skipped;
// agents with no plugin always get skills.
func buildPlan(ctx context.Context, targetAgents []*agents.Agent, scope string, skillsOnly, explicit bool) []agentPlanItem {
	plan := make([]agentPlanItem, 0, len(targetAgents))
	for _, a := range targetAgents {
		plan = append(plan, planItemFor(ctx, a, scope, skillsOnly, explicit))
	}
	return plan
}

// planItemFor resolves the delivery and scope for a single agent in the given
// install scope. It is shared by buildPlan and the interactive picker so the
// picker and the plan agree on what an agent will (or won't) do.
func planItemFor(ctx context.Context, a *agents.Agent, scope string, skillsOnly, explicit bool) agentPlanItem {
	item := agentPlanItem{agent: a, explicit: explicit}
	switch {
	case skillsOnly && a.Plugin != nil && pluginAlreadyInstalledFn(ctx, a, scope):
		// Skill files next to the plugin would show every skill twice, as for
		// an agent whose CLI is missing below. Removing the plugin also removes
		// its hooks and settings, so that is left to the user.
		item.delivery = deliverySkip
		item.reason = "already has the databricks plugin; skill files next to it would show every skill twice"
		item.skipErrorCategory = protos.AitoolsErrorCategoryUncategorized
		item.pluginRemoval = pluginRemovalStep(ctx, a, scope)
	case skillsOnly || a.Plugin == nil:
		// Raw-skills delivery (no-plugin agents, or --skills-only). Only some agents
		// support project-scoped skills, so skip the rest up front instead of
		// offering an option that fails at install time.
		if scope == installer.ScopeProject && !a.SupportsProjectSkills {
			item.delivery = deliverySkip
			item.reason = "does not support project-scoped skills"
			item.skipErrorCategory = protos.AitoolsErrorCategoryUnsupportedScope
		} else {
			item.delivery = deliverySkills
		}
	default:
		nativeScope, ok, reason := mapAgentScope(a, scope)
		// A named agent keeps failing with the commands to run, since --agents
		// never changes delivery, so only a detected agent's CLI is probed
		// here.
		var probeDetail string
		if ok && !explicit && a.HasBinary(ctx) && pluginProbesEnabled(ctx) {
			probeDetail = pluginCommandUnavailable(ctx, a)
		}
		switch {
		case !ok:
			item.delivery = deliverySkip
			item.reason = reason
			item.skipErrorCategory = protos.AitoolsErrorCategoryUnsupportedScope
		case !explicit && !a.HasBinary(ctx) && a.Detected(ctx):
			// A desktop or IDE-only install has the config dir but no CLI to
			// install the plugin with, so it gets the skill files it can use
			// today.
			planCLIFallback(ctx, &item, scope, nativeScope)
		case probeDetail != "":
			// The CLI on PATH cannot run its plugin command: a launcher that
			// only says the CLI is not installed (VS Code's terminal puts one
			// for `copilot` on PATH), or a CLI from before plugins. Like a
			// missing CLI, it gets the skill files it can use today.
			item.cliDetail = probeDetail
			planCLIFallback(ctx, &item, scope, nativeScope)
		default:
			item.delivery = deliveryPlugin
			item.scope = nativeScope
		}
	}
	return item
}

// pluginProbesKey marks a context from withPluginProbes.
type pluginProbesKey struct{}

// withPluginProbes returns a context whose install plans run the plugin probe
// of each detected plugin agent whose CLI is on PATH (see planItemFor), with
// the probe cache, so the picker, the plan and the plugin install share one
// probe of each agent CLI. Only `databricks aitools install` plans this way:
// auto-install plans from local state, also before its question at login,
// and leaves a CLI that cannot run its plugin command to the plugin install.
func withPluginProbes(ctx context.Context) context.Context {
	return context.WithValue(installer.WithPluginProbeCache(ctx), pluginProbesKey{}, true)
}

// pluginProbesEnabled reports whether ctx is from withPluginProbes.
func pluginProbesEnabled(ctx context.Context) bool {
	enabled, _ := ctx.Value(pluginProbesKey{}).(bool)
	return enabled
}

// pluginCommandUnavailable runs the plugin probe of an agent whose CLI is on
// PATH and returns why its plugin command failed, or "" when it works. A
// probe that timed out returns "": a slow first start is no proof that the
// command is missing, so the plugin install runs and reports it. So does a
// Windows shim that printed the plugin help but exited with an error.
func pluginCommandUnavailable(ctx context.Context, a *agents.Agent) string {
	_, err := probePluginCLIFn(ctx, a)
	blocked, ok := errors.AsType[*installer.BlockedError](err)
	if !ok || blocked.TimedOut || blocked.Reason != installer.ReasonCLINotOnPath {
		return ""
	}
	return blocked.Detail
}

// planCLIFallback plans a detected plugin agent whose plugin cannot be
// installed because its CLI is missing or cannot run its plugin command. It
// gets skill files instead. If it already has the plugin, skill files next to
// it would show every skill twice, so the plugin is kept.
func planCLIFallback(ctx context.Context, item *agentPlanItem, scope, nativeScope string) {
	item.cliMissing = true
	item.delivery = deliverySkills
	switch {
	case pluginAlreadyInstalledFn(ctx, item.agent, scope):
		item.delivery = deliveryPlugin
		item.scope = nativeScope
	default:
		// The skill files still serve every other project (global
		// scope) or the project's teammates (project scope), but a
		// plugin that does not cover this scope and applies here shows
		// every skill twice in this directory.
		item.projectPlugin = projectPluginActive(ctx, item.agent)
	}
}

// pluginAlreadyInstalled reports whether the agent already has the databricks
// plugin for this install scope. The agent's own records decide, as in
// agents.DatabricksTooling: its plugin manifest (Claude Code) or its config
// (Codex, Copilot; see configPluginMarketplaces). They follow the agent's home
// and cover a plugin installed or removed without the CLI. The CLI's install
// state is machine-wide, so it counts only when those records cannot be read,
// and for a project install by an agent without a manifest reader, where it is
// the only record.
func pluginAlreadyInstalled(ctx context.Context, a *agents.Agent, scope string) bool {
	if a.HasPluginManifestReader() {
		active, err := manifestPluginActive(ctx, a, scope)
		if err == nil {
			return active
		}
		log.Debugf(ctx, "Could not read the plugin manifest of %s, using the install state: %v", a.DisplayName, err)
	} else if scope == installer.ScopeGlobal {
		return a.PluginConfiguredOrRecorded(ctx, func() bool {
			return installer.PluginRecorded(ctx, scope, a.Name)
		})
	}
	return installer.PluginRecorded(ctx, scope, a.Name)
}

// configPluginMarketplaces returns the marketplaces of the databricks plugins
// the agent's own config records (Codex, Copilot; see
// agents.Agent.DatabricksPluginConfigured) that serve this install scope. Those
// agents install plugins for the user only, so their plugin serves a global
// install. A project install is shared through the repository, which a
// personal plugin does not cover, as in manifestPluginActive. A config that
// cannot be read has none, and its error is returned.
func configPluginMarketplaces(ctx context.Context, a *agents.Agent, scope string) ([]string, error) {
	if scope != installer.ScopeGlobal {
		return nil, nil
	}
	marketplaces, err := a.DatabricksPluginConfigMarketplaces(ctx)
	if err != nil {
		log.Debugf(ctx, "Could not read the plugin config of %s: %v", a.DisplayName, err)
	}
	return marketplaces, err
}

// agentRecordsPlugin reports whether the agent's own records show a databricks
// plugin that serves this install scope: its plugin manifest (see
// manifestPluginActive) or, for Codex and Copilot, its config (see
// configPluginMarketplaces). Unlike pluginAlreadyInstalled, the CLI's install
// state does not count, as it outlives a removal with the agent's own CLI.
func agentRecordsPlugin(ctx context.Context, a *agents.Agent, scope string) bool {
	if active, err := manifestPluginActive(ctx, a, scope); err == nil && active {
		return true
	}
	marketplaces, _ := configPluginMarketplaces(ctx, a, scope)
	return len(marketplaces) > 0
}

// manifestPluginActive reports whether the agent's own plugin manifest has a
// databricks plugin that serves this install scope. A global install serves
// every project, so only a machine-wide plugin covers it. A project install is
// shared through the repository, so only a project-scope plugin of this project
// covers it: a machine-wide or local plugin is personal, and teammates would
// get neither the plugin nor the skill files.
func manifestPluginActive(ctx context.Context, a *agents.Agent, scope string) (bool, error) {
	installs, err := manifestPluginInstalls(ctx, a, scope)
	return len(installs) > 0, err
}

// manifestPluginInstalls returns the databricks plugin records in the agent's
// own manifest that manifestPluginActive counts for this install scope.
func manifestPluginInstalls(ctx context.Context, a *agents.Agent, scope string) ([]agents.PluginInstall, error) {
	if scope != installer.ScopeProject {
		return a.DatabricksPluginInstallsIn(ctx, "")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return a.DatabricksProjectPluginInstallsIn(ctx, cwd)
}

// projectPluginActive reports whether the agent's own manifest has a databricks
// plugin record that applies in the current directory. Called after a global
// install found no machine-wide plugin, so a match is a project or local one:
// unlike manifestPluginActive for a project install, a local plugin counts,
// since its user sees both. An unreadable manifest or working directory
// reports false.
func projectPluginActive(ctx context.Context, a *agents.Agent) bool {
	cwd, err := os.Getwd()
	if err != nil {
		return false
	}
	active, err := a.DatabricksPluginActiveIn(ctx, cwd)
	return err == nil && active
}

// agentPickerTitle names the install scope, so it is visible before anything
// is installed.
func agentPickerTitle(scope string) string {
	return "Select agents to set up (" + scope + " scope)"
}

// printInstallScope prints the install scope after the agent picker, above the
// per-agent install lines.
func printInstallScope(ctx context.Context, scope string) {
	cmdio.LogString(ctx, "")
	cmdio.LogString(ctx, "Install scope: "+scope)
	cmdio.LogString(ctx, "")
}

// agentOutcome is one agent's result after executePlan: how the databricks
// tools were delivered (or attempted), and, when the agent did not succeed, the
// failure category and a human-readable message for --output json. The category
// is what telemetry records; the message is local-only and never sent.
type agentOutcome struct {
	agent         *agents.Agent
	delivery      delivery
	status        outcomeStatus
	errorCategory protos.AitoolsErrorCategory // Unspecified when status == outcomeInstalled
	message       string                      // set when skipped or failed
	recovery      string                      // next step for the user, when skipped or failed
}

type outcomeStatus string

const (
	outcomeInstalled outcomeStatus = "installed"
	outcomeSkipped   outcomeStatus = "skipped"
	outcomeFailed    outcomeStatus = "failed"
	// outcomeKept is an agent that already has the plugin and keeps it, because
	// its CLI is missing or --skills-only would put skill files next to it: it
	// is set up, though nothing was installed.
	outcomeKept outcomeStatus = "kept"
)

// errNoAgentSetUp is returned when no agent was set up: none was detected, or
// every agent in the plan was skipped or failed. The reason and recovery step
// are printed above it, so the message only has to make the exit code non-zero.
var errNoAgentSetUp = errors.New("nothing was installed; follow the steps above")

// errAgentsPartlySetUp is returned instead of errNoAgentSetUp when an agent
// that failed still got some of the skills, so the message does not claim that
// nothing was installed.
var errAgentsPartlySetUp = errors.New("some skills were not installed; follow the steps above")

// agentErrors wraps failures that are already reported in the per-agent
// outcomes: those of agents named via --agents, and errNoAgentSetUp when no
// detected agent was set up. Wrapping lets the JSON and telemetry
// layers tell a per-agent failure apart from a top-level failure that has no
// per-agent entry, so each is surfaced exactly once.
type agentErrors struct{ err error }

func (e *agentErrors) Error() string { return e.err.Error() }
func (e *agentErrors) Unwrap() error { return e.err }

// cliMissingOutcome is the plugin outcome of an agent whose CLI is not on PATH:
// failed when it got skill files instead, kept when it already has the plugin.
func cliMissingOutcome(it agentPlanItem, status outcomeStatus) agentOutcome {
	return agentOutcome{
		agent:         it.agent,
		delivery:      deliveryPlugin,
		status:        status,
		errorCategory: protos.AitoolsErrorCategoryCLINotOnPath,
		message:       cliMissingReason(it),
	}
}

// skillsBatchRerun reports the invocation that retries the skills batch when
// it included an agent whose CLI is missing and the run named its agents (the
// picker selection). Re-running with that agent named would try its plugin,
// since --agents never changes delivery, so it re-runs the skills agents with
// --skills-only instead. ok is false when rerun already retries the batch.
func skillsBatchRerun(rerun installInvocation, skillsAgents []*agents.Agent, fallbackItems []agentPlanItem) (installInvocation, bool) {
	if rerun.agents == "" || len(fallbackItems) == 0 {
		return rerun, false
	}
	rerun.agents = joinAgentNames(skillsAgents)
	rerun.skillsOnly = true
	return rerun, true
}

// skillsBatchError attaches the skillsBatchRerun recovery step to a failed
// skills batch. When there is no such step, the error is returned as is, and
// the caller attaches the step for the whole run.
func skillsBatchError(ctx context.Context, rerun installInvocation, skillsAgents []*agents.Agent, fallbackItems []agentPlanItem, err error) error {
	batchRerun, ok := skillsBatchRerun(rerun, skillsAgents, fallbackItems)
	if !ok {
		return err
	}
	return withRecovery(ctx, batchRerun, err)
}

// forgetStalePluginRecords drops the CLI's plugin records of plugin agents
// that were just given skill files, whether or not every file could be
// written: those whose CLI is missing, and those under --skills-only. They
// have no plugin (see pluginAlreadyInstalled and planItemFor), so a record
// left by a removal with the agent's own CLI is stale, and list and update
// would keep treating them as plugin agents and never refresh their skill
// files. The record is machine-wide, so with several Codex or Copilot homes it
// can also be the plugin of another home, whose own config still shows it; that
// plugin is then no longer known to list, update and uninstall. A later update
// in that home can add skill files next to its plugin because the skills-only
// choice is also machine-wide. The skills are already
// installed, so a failure here is only a warning.
func forgetStalePluginRecords(ctx context.Context, scope string, items []agentPlanItem) {
	if len(items) == 0 {
		return
	}
	names := make([]string, len(items))
	for i, it := range items {
		names[i] = it.agent.Name
	}
	if err := installer.ForgetPluginInstalls(ctx, scope, names); err != nil {
		log.Warnf(ctx, "Could not drop stale plugin records for %s: %v", strings.Join(names, ", "), err)
	}
}

// topLevelFailure returns the errors of runErr that have no per-agent entry, joined, or nil when every
// error is a per-agent failure. A per-agent failure is reported in its agent entry and is not repeated in the
// top-level error and errorCategory fields.
func topLevelFailure(runErr error) error {
	if _, ok := errors.AsType[*agentErrors](runErr); !ok {
		return runErr
	}
	// A run error that joins per-agent failures with others keeps the others.
	joined, ok := runErr.(interface{ Unwrap() []error })
	if !ok {
		return nil
	}
	var others []error
	for _, err := range joined.Unwrap() {
		if _, ok := errors.AsType[*agentErrors](err); !ok {
			others = append(others, err)
		}
	}
	return errors.Join(others...)
}

// executePlan carries out the plan and returns each agent's outcome. Skills
// installs, including those of agents whose CLI is missing, go through the
// existing skills path as one group. An agent whose plugin or skill files
// could not be installed is a warning, unless the agent was explicitly named
// via --agents, which is an error. A run that sets up no agent at all is an
// error too, so callers never mistake it for success. The per-agent recovery
// steps repeat rerun for the agent at hand. beforePlugins, when set, runs once
// before the first agent CLI does.
func executePlan(ctx context.Context, src installer.ManifestSource, plan []agentPlanItem, opts installer.InstallOptions, rerun installInvocation, quiet bool, beforePlugins func()) ([]agentOutcome, error) {
	var skillsAgents []*agents.Agent
	var skillsItems, fallbackItems, staleRecordItems, keptItems, pluginItems, skipItems []agentPlanItem
	skillsExplicit := false
	// partlySetUp is set when a skills agent that failed got some skills.
	partlySetUp := false
	for _, it := range plan {
		switch it.delivery {
		case deliverySkills:
			skillsAgents = append(skillsAgents, it.agent)
			skillsItems = append(skillsItems, it)
			skillsExplicit = skillsExplicit || it.explicit
			if it.cliMissing {
				fallbackItems = append(fallbackItems, it)
			}
			if it.agent.Plugin != nil {
				staleRecordItems = append(staleRecordItems, it)
			}
		case deliveryPlugin:
			if it.cliMissing {
				keptItems = append(keptItems, it)
			} else {
				pluginItems = append(pluginItems, it)
			}
		case deliverySkip:
			skipItems = append(skipItems, it)
		}
	}

	var outcomes []agentOutcome
	var explicitErrs []error

	// The plugin could not be installed for these agents. Keep that in the
	// outcomes so telemetry still sees it; the skills outcome records the
	// fallback.
	for _, it := range fallbackItems {
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, skillsFallbackText(rerun, it)))
			if it.projectPlugin {
				cmdio.LogString(ctx, cmdio.Yellow(ctx, projectPluginWarning(opts.Scope, it)))
			}
		}
		outcomes = append(outcomes, cliMissingOutcome(it, outcomeFailed))
	}

	for _, it := range keptItems {
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, pluginKeptText(rerun, it)))
		}
		// Raw skills an earlier run gave this agent would show every skill
		// twice next to the plugin, so remove them as a plugin install does.
		// This runs before the skills batch: a newer release there replaces the
		// recorded checksums, and older copies would then look user-modified
		// and stay. Only the agent's own records are proof enough: the CLI's
		// record outlives a removal with the agent's own CLI, so removing the
		// skills then would leave the agent with neither.
		if agentRecordsPlugin(ctx, it.agent, opts.Scope) {
			if err := cleanupLegacyFn(ctx, it.agent, opts.Scope); err != nil {
				log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", it.agent.DisplayName, err)
			}
		}
		outcomes = append(outcomes, cliMissingOutcome(it, outcomeKept))
	}

	// A skills install runs as a group; its failure is the command's top-level
	// error. Plugin agents don't depend on it, so they are still attempted.
	var skillsErr error
	if len(skillsAgents) > 0 {
		if !quiet {
			installer.PrintInstallingFor(ctx, skillsAgents)
		}
		skillsErr = installSkillsForAgentsFn(ctx, src, skillsAgents, opts)
		failed := map[*agents.Agent]installer.AgentSkillsFailure{}
		if agentsErr, ok := errors.AsType[*installer.AgentSkillsError](skillsErr); ok {
			// The skills were installed and recorded; only these agents did not
			// get them, so each is reported like a failed plugin agent.
			for _, f := range agentsErr.Failures {
				failed[f.Agent] = f
			}
			skillsErr = nil
		}
		if skillsErr == nil {
			for _, it := range skillsItems {
				f, ok := failed[it.agent]
				if !ok {
					outcomes = append(outcomes, agentOutcome{agent: it.agent, delivery: deliverySkills, status: outcomeInstalled})
					continue
				}
				reason := f.Reason()
				recovery := installRecovery(ctx, skillsAgentRerun(rerun, it), f.Err)
				if !quiet {
					cmdio.LogString(ctx, cmdio.Yellow(ctx, f.Notice()))
					cmdio.LogString(ctx, "  "+recovery)
				}
				outcomes = append(outcomes, agentOutcome{
					agent:         it.agent,
					delivery:      deliverySkills,
					status:        outcomeFailed,
					errorCategory: classifyInstallError(f.Err),
					message:       reason,
					recovery:      recovery,
				})
				if it.explicit {
					explicitErrs = append(explicitErrs, &displayError{msg: it.agent.DisplayName + ": " + reason, err: f.Err})
				}
				partlySetUp = partlySetUp || f.Partial()
			}
			// A failed agent has no plugin either, and keeping its record would
			// keep update from refreshing the skill files it did get.
			forgetStalePluginRecords(ctx, opts.Scope, staleRecordItems)
		}
	}

	pluginCount := 0
	pluginsRecorded := false
	if len(pluginItems) > 0 {
		// Plugins install from the agent's marketplace, so the skills ref only
		// labels the recorded version. Record it as unknown when unresolved.
		ref := ""
		if rel, err := installer.ResolveInstalledRelease(ctx, opts.Scope); err != nil {
			log.Debugf(ctx, "Recording plugin version as unknown: %v", err)
		} else if rel.LookupErr != nil {
			log.Debugf(ctx, "Recording plugin version as unknown: %v", rel.LookupErr)
		} else {
			ref = rel.Ref
		}
		records := map[string]installer.PluginRecord{}
		var failed []string
		if beforePlugins != nil {
			beforePlugins()
		}
		for _, it := range pluginItems {
			if !quiet {
				cmdio.LogString(ctx, fmt.Sprintf("Installing databricks plugin for %s...", it.agent.DisplayName))
			}
			rec, err := installPluginForAgentFn(ctx, it.agent, it.scope, ref)
			if err != nil {
				reason, recovery := pluginFailureText(ctx, rerun, it, err)
				if !quiet {
					cmdio.LogString(ctx, cmdio.Yellow(ctx, fmt.Sprintf("Skipped %s: %s", it.agent.DisplayName, reason)))
					cmdio.LogString(ctx, "  "+recovery)
				}
				outcomes = append(outcomes, agentOutcome{
					agent:         it.agent,
					delivery:      deliveryPlugin,
					status:        outcomeFailed,
					errorCategory: classifyInstallError(err),
					message:       err.Error(),
					recovery:      recovery,
				})
				if it.explicit {
					explicitErrs = append(explicitErrs, &displayError{msg: it.agent.DisplayName + ": " + reason, err: err})
				}
				failed = append(failed, it.agent.Name)
				continue
			}
			records[it.agent.Name] = rec
			pluginCount++
			outcomes = append(outcomes, agentOutcome{agent: it.agent, delivery: deliveryPlugin, status: outcomeInstalled})
			// Remove any raw skills we previously dropped on this agent so the
			// plugin and leftover files don't surface the same skills twice.
			if err := cleanupLegacyFn(ctx, it.agent, opts.Scope); err != nil {
				log.Debugf(ctx, "Legacy skill cleanup for %s failed: %v", it.agent.DisplayName, err)
			}
			if !quiet {
				cmdio.LogString(ctx, fmt.Sprintf("  %s  databricks plugin %s", it.agent.DisplayName, versionToken(rec.Version)))
			}
		}
		// Asking for the plugin ends an earlier --skills-only choice even when
		// the install fails, so update tries the plugin again. A successful
		// install ends it when the plugin is recorded.
		if len(failed) > 0 {
			if err := installer.ForgetSkillsOnlyChoice(ctx, opts.Scope, failed); err != nil {
				log.Warnf(ctx, "Could not drop the --skills-only choice for %s: %v", strings.Join(failed, ", "), err)
			}
		}
		if len(records) > 0 && skillsErr != nil && installer.HasUntrackedSkills(ctx, opts.Scope) {
			// Skills with no state file are on disk (an install that predates
			// state tracking, or an interrupted first install). A state file
			// holding only these plugins would hide those skills from update and
			// from the install's legacy checks, so leave recording to the next
			// install whose skills step succeeds.
			log.Debugf(ctx, "Not recording plugin installs: skills without install state are on disk")
		} else if len(records) > 0 {
			// After a skills failure the skills on disk stay at the old release,
			// so record the plugins without advancing state.Release.
			releaseRef := ref
			if skillsErr != nil {
				releaseRef = ""
			}
			if err := recordPluginInstallsFn(ctx, opts.Scope, records, releaseRef); err != nil {
				// No skill to install is no failure of its own; report only the
				// record failure.
				if errors.Is(skillsErr, installer.ErrNoSkillsResolved) {
					return outcomes, err
				}
				return outcomes, errors.Join(skillsBatchError(ctx, rerun, skillsAgents, fallbackItems, skillsErr), err)
			}
			pluginsRecorded = true
		}
	}

	for _, it := range skipItems {
		recovery := skipRecovery(rerun, it)
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, "Skipped "+it.agent.DisplayName+": "+it.reason))
			cmdio.LogString(ctx, "  "+recovery)
		}
		outcome := agentOutcome{
			agent:         it.agent,
			delivery:      deliverySkip,
			status:        outcomeSkipped,
			errorCategory: it.skipErrorCategory,
			message:       it.reason,
			recovery:      recovery,
		}
		// A detected agent that keeps the plugin it has is set up, as one
		// whose CLI is missing; a named one fails below.
		if it.pluginRemoval != "" && !it.explicit {
			outcome.delivery = deliveryPlugin
			outcome.status = outcomeKept
		}
		outcomes = append(outcomes, outcome)
		if it.explicit {
			explicitErrs = append(explicitErrs, fmt.Errorf("%s: %s", it.agent.DisplayName, it.reason))
		}
	}

	if pluginCount > 0 && !quiet {
		noun := "agent"
		if pluginCount != 1 {
			noun = "agents"
		}
		cmdio.LogString(ctx, fmt.Sprintf("Installed the plugin for %d %s.", pluginCount, noun))
	}

	// A release with no skill this CLI can install skips the skills agents when
	// the plan had plugin agents, installed or kept, so the plugin outcomes
	// decide the run. A --skills-only run with nothing else attempted keeps the
	// error. So does a run whose installed plugins were not recorded (skills
	// without install state are on disk): update and uninstall could not
	// manage them.
	if errors.Is(skillsErr, installer.ErrNoSkillsResolved) && (len(pluginItems) > 0 || len(keptItems) > 0) && (pluginCount == 0 || pluginsRecorded) {
		batchRerun, _ := skillsBatchRerun(rerun, skillsAgents, fallbackItems)
		recovery := installRecovery(ctx, batchRerun, skillsErr)
		names := make([]string, len(skillsAgents))
		for i, a := range skillsAgents {
			names[i] = a.DisplayName
			outcomes = append(outcomes, agentOutcome{agent: a, delivery: deliverySkills, status: outcomeSkipped, errorCategory: classifyInstallError(skillsErr), message: skillsErr.Error(), recovery: recovery})
		}
		if !quiet {
			cmdio.LogString(ctx, cmdio.Yellow(ctx, "Skipped "+strings.Join(names, ", ")+": "+skillsErr.Error()))
			cmdio.LogString(ctx, "  "+recovery)
		}
		if skillsExplicit {
			explicitErrs = append(explicitErrs, &displayError{msg: strings.Join(names, ", ") + ": " + skillsErr.Error(), err: skillsErr})
		}
		skillsErr = nil
	}

	// The skills error has no per-agent entry, so it stays the top-level error;
	// explicit per-agent failures are already in their outcomes.
	if skillsErr != nil {
		return outcomes, skillsBatchError(ctx, rerun, skillsAgents, fallbackItems, skillsErr)
	}
	if len(explicitErrs) > 0 {
		return outcomes, &agentErrors{err: errors.Join(explicitErrs...)}
	}
	if !anyInstalled(outcomes) {
		if partlySetUp {
			return outcomes, &agentErrors{err: errAgentsPartlySetUp}
		}
		return outcomes, &agentErrors{err: errNoAgentSetUp}
	}
	return outcomes, nil
}

type installOutput struct {
	Scope  string            `json:"scope"`
	Agents []agentResultJSON `json:"agents"`

	// Error and ErrorCategory describe a top-level failure with no per-agent
	// entry (e.g. a skills-group install failure); both empty on success. Error
	// is the local-only message; ErrorCategory is the classification telemetry
	// also records.
	Error         string `json:"error,omitempty"`
	ErrorCategory string `json:"error_category,omitempty"`
	// Recovery is the next step for the top-level failure, local-only like Error.
	Recovery string `json:"recovery,omitempty"`
}

type agentResultJSON struct {
	Name          string `json:"name"`
	Delivery      string `json:"delivery"`
	Status        string `json:"status"`
	ErrorCategory string `json:"error_category,omitempty"`
	Message       string `json:"message,omitempty"`
	Recovery      string `json:"recovery,omitempty"`
}

// buildInstallOutput builds the --output json result; the recovery steps
// repeat rerun.
func buildInstallOutput(ctx context.Context, rerun installInvocation, scope string, outcomes []agentOutcome, runErr error) installOutput {
	out := installOutput{Scope: scope, Agents: make([]agentResultJSON, 0, len(outcomes))}
	for _, o := range outcomes {
		entry := agentResultJSON{
			Name:     o.agent.Name,
			Delivery: o.delivery.String(),
			Status:   string(o.status),
			Message:  o.message,
			Recovery: o.recovery,
		}
		// Only non-successful outcomes carry a category, keyed on status to match
		// agentResultsField in telemetry.go so the JSON and telemetry views of the
		// same slice never disagree.
		if o.status != outcomeInstalled {
			entry.ErrorCategory = string(o.errorCategory)
		}
		out.Agents = append(out.Agents, entry)
	}
	// A top-level failure (skills-group install, plugin recording) has no
	// per-agent entry, so surface it here too; otherwise the consumer sees a
	// non-zero exit with no reason, and the agents array holds at most the
	// plugin agents that were still installed. Per-agent failures stay in the
	// agents entries above and are not repeated here.
	if e := topLevelFailure(runErr); e != nil {
		out.Error = e.Error()
		out.ErrorCategory = string(classifyInstallError(e))
		out.Recovery = installRecovery(ctx, rerun, e)
	}
	return out
}

// joinAgentNames is the --agents value that names targetAgents.
func joinAgentNames(targetAgents []*agents.Agent) string {
	names := make([]string, len(targetAgents))
	for i, a := range targetAgents {
		names[i] = a.Name
	}
	return strings.Join(names, ",")
}

// resolveAgentNames parses a comma-separated list of agent names and validates
// them against the registry. Returns an error for unrecognized names.
func resolveAgentNames(_ context.Context, names string) ([]*agents.Agent, error) {
	available := make(map[string]*agents.Agent, len(agents.Registry))
	var availableNames []string
	for _, a := range agents.Registry {
		available[a.Name] = a
		availableNames = append(availableNames, a.Name)
	}

	var result []*agents.Agent
	seen := make(map[string]bool)
	for name := range strings.SplitSeq(names, ",") {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		agent, ok := available[name]
		if !ok {
			return nil, withCategory(fmt.Errorf("unknown agent %q. Available agents: %s", name, strings.Join(availableNames, ", ")), protos.AitoolsErrorCategoryUnknownAgent)
		}
		result = append(result, agent)
	}

	if len(result) == 0 {
		return nil, withCategory(errors.New("no agents specified"), protos.AitoolsErrorCategoryInvalidFlags)
	}
	return result, nil
}

// printNoAgentsMessage prints the "no agents detected" message. Its commands
// repeat rerun, so a named agent is set up in the scope and mode this run used.
// It suggests --path only when no agent is found at all: an agent found but
// not usable in this scope is better served by another scope.
func printNoAgentsMessage(ctx context.Context, rerun installInvocation) {
	// --skills-only detects an agent by its config dir only, not by its CLI.
	found := "No supported coding agents found on PATH."
	if rerun.skillsOnly {
		found = "No supported coding agent config directories found."
	}
	cmdio.LogString(ctx, cmdio.Yellow(ctx, found))
	cmdio.LogString(ctx, "")
	cmdio.LogString(ctx, "Supported: "+strings.Join(agents.SupportedNames(), ", ")+".")
	named, _ := commandText(runtime.GOOS, rerun, nil, "--agents=<name>")
	cmdio.LogString(ctx, "Install one, then re-run "+rerunPhrase(runtime.GOOS, rerun)+". To set up an agent that was not detected, name it: "+named)
	if slices.ContainsFunc(agents.Registry, func(a *agents.Agent) bool { return agentFound(ctx, a, rerun.skillsOnly) }) {
		return
	}
	write := "To write the skill files to a directory instead, run: "
	if !rerun.skillsOnly {
		write = "To write raw skill files to a directory instead of installing the plugin, run: "
	}
	cmdio.LogString(ctx, write+pathCommand(runtime.GOOS, rerun))
}

// pathCommand is the --path command for rerun. It keeps only --skills and
// --experimental, the flags --path uses: it ignores --scope and rejects
// --skills-only. A --skills value that cannot be printed literally becomes a
// placeholder, since the fallback phrase "your original install command" would
// keep --skills-only.
func pathCommand(goos string, rerun installInvocation) string {
	inv := installInvocation{skills: rerun.skills, experimental: rerun.experimental}
	if dir, ok := commandText(goos, inv, nil, "--path=<dir>"); ok {
		return dir
	}
	inv.skills = ""
	dir, _ := commandText(goos, inv, nil, "--skills=<names>", "--path=<dir>")
	return dir
}

// storeInstallConsent records a global install as the user's consent to
// installing the tools and keeping them up to date, unless the user answered
// before: an earlier opt-out stays. It returns true only when this call
// stored the consent, so the run can say what it turned on.
func storeInstallConsent(ctx context.Context) bool {
	previous, err := autoinstall.GiveConsentIfUnknown(ctx)
	if err != nil {
		log.Debugf(ctx, "Could not save the consent to install Databricks AI tools automatically: %v", err)
		return false
	}
	autoinstall.LogConsent(ctx, protos.AitoolsConsentOccasionInstall, autoinstall.ConsentGiven, previous)
	return previous == autoinstall.ConsentUnknown
}

// installConsentNotice returns the lines that end the global install that
// stored the consent. Installed skills get skillsAutoUpdateNotice when the
// machine auto-installs at all (see autoUpdatesSkills). Installed plugins get
// pluginsUpdateNotice: auto-install does not update them.
func installConsentNotice(ctx context.Context, outcomes []agentOutcome) []string {
	var hasSkills, hasPlugins bool
	for _, o := range outcomes {
		if o.status != outcomeInstalled {
			continue
		}
		switch o.delivery {
		case deliverySkills:
			hasSkills = true
		case deliveryPlugin:
			hasPlugins = true
		case deliverySkip:
		}
	}
	var lines []string
	if hasSkills && autoUpdatesSkills(ctx) {
		lines = append(lines, skillsAutoUpdateNotice)
	}
	if hasPlugins {
		lines = append(lines, pluginsUpdateNotice)
	}
	return lines
}

// autoUpdatesSkills reports whether the commands after this one may
// auto-install: neither the environment (DATABRICKS_CLI_DISABLE_AGENT_FEATURES,
// DATABRICKS_NOT_AN_AGENT) nor the machine (see autoinstall.Eligible) rules it
// out. The gate and the holdout can change from one release to the next, so
// skillsAutoUpdateNotice states the setting rather than promising updates.
func autoUpdatesSkills(ctx context.Context) bool {
	if skills.AgentFeaturesDisabled(ctx) || agent.NotAnAgent(ctx) {
		return false
	}
	// The aitools commands skip auto-install, but the commands after this
	// one are what auto-installs.
	return autoinstall.Eligible(autoInstallInputs(ctx, false))
}

const (
	// skillsAutoUpdateNotice says what the stored consent turned on and how
	// to turn it off.
	skillsAutoUpdateNotice = "Automatic skill updates are on for this machine. Turn off: databricks aitools auto-install disable"
	// pluginsUpdateNotice says how to update the plugins, which auto-install
	// leaves as they are.
	pluginsUpdateNotice = "To update plugins, run: databricks aitools update"
)

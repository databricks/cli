package agents

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// sessionHintThrottle keeps each session's sessionRecord in the file cache. Each
// write restarts its ttl, so a session that keeps running keeps its record.
var sessionHintThrottle = hintThrottle{component: "aitools-skills-session", ttl: 24 * time.Hour}

// sessionNamedMax is the most skills a MUST line names, and the most skills one
// command may map to and still have the hint name them. When more skills map
// to a command, help falls back to its group footer.
const sessionNamedMax = 3

// sessionLikelyMax is the most skills the Likely block names.
const sessionLikelyMax = 3

// sessionHistoryMax bounds sessionRecord.History.
const sessionHistoryMax = 20

// sessionProbeCommands are read-only lookups. Their help names none of their
// own skills and leaves no mark in the session's history.
var sessionProbeCommands = []string{
	"catalogs list", "catalogs get",
	"schemas list", "schemas get",
	"tables list", "tables get",
	"volumes list", "volumes get", "volumes read",
	"current-user me",
	"workspace list",
}

// The lines of the smart skills hint. The MUST lines are worded as a
// requirement: an agent reads a skill more often when the line says it must.
const (
	mustOneHint     = "Coding agent: you MUST read and follow this skill before you continue or finish: "
	mustManyHint    = "Coding agent: you MUST read and follow ALL of: %s before you continue or finish."
	mustGenericHint = "Coding agent: you MUST run databricks skills list, then read and follow the skill that fits your task before you continue or finish."
	likelyHead      = "Likely for your task:"
)

// sessionRecord is what one session was hinted, kept under the session's key.
type sessionRecord struct {
	// History holds the skills the session's earlier help pages map to, the most
	// recent first.
	History []string `json:"history,omitempty"`

	// CatalogShown reports that the session already printed the catalog, on a help
	// page, so it is not printed again.
	CatalogShown bool `json:"catalog_shown,omitempty"`

	// Started is when the help session window began. The window does not slide
	// with writes, and lasts sessionHintThrottle.ttl (24 h).
	Started time.Time `json:"started,omitempty"`
}

// withHistory returns the record with named moved to the front of the history.
// A help page without skills leaves the history alone.
func (r sessionRecord) withHistory(named []string) sessionRecord {
	out := r
	if len(named) == 0 {
		return out
	}
	history := slices.Clone(named)
	for _, name := range r.History {
		if !slices.Contains(history, name) {
			history = append(history, name)
		}
	}
	out.History = history[:min(len(history), sessionHistoryMax)]
	return out
}

// hintedSkills returns the skills cmd maps to, which the skills hint may name, and
// whether cmd maps more than sessionNamedMax skills. A probe maps to none. A
// command that maps more gets no names, and its hint is the generic line.
func hintedSkills(ctx context.Context, cmd *cobra.Command) (names []string, many bool) {
	for _, path := range sessionProbeCommands {
		if isUnder(cmd, path) {
			return nil, false
		}
	}
	names = skills.CommandSkills(ctx, skills.GroupPath(cmd.CommandPath(), cmd.Root().CommandPath()))
	if len(names) > sessionNamedMax {
		return nil, true
	}
	return names, false
}

// introLines returns what a session's first help page adds to its MUST line:
// the Likely block and catalog, so the agent can pick a skill without a list call.
func introLines(ctx context.Context, lead []string, scan skills.ProjectScan, history []string) string {
	var lines []string
	if block := likelyBlock(ctx, lead, scan.Skills, history); block != "" {
		lines = append(lines, block)
	}
	if catalog := skills.CompactCatalog(ctx); catalog != "" {
		lines = append(lines, catalog)
	}
	return strings.Join(lines, "\n")
}

// smartHelpAgent returns the hint of the calling agent when the smart skills hint
// applies to its help, and nil otherwise.
func smartHelpAgent(ctx context.Context) *agentHint {
	if !MayHint(ctx) || !skills.ContextualHintEnabled(ctx) {
		return nil
	}
	return hintForAgent(useragent.AgentProvider(), nil)
}

// SkillsHelp renders the smart skills hint of the help of cmd for a coding agent.
// footer is the MUST line that ends the help. stderr is what the help writes to
// stderr before it: the MUST line, and on the session's first help page the
// intro lines too. The page is recorded: its skills join the session's history,
// and its catalog counts as shown. ok is false when the smart hint does not apply
// to the caller.
func SkillsHelp(ctx context.Context, cmd *cobra.Command) (footer, stderr string, ok bool) {
	hint := smartHelpAgent(ctx)
	if hint == nil {
		return "", "", false
	}
	key := hint.recordKey(ctx)
	before := loadSession(ctx, key)
	named, many := hintedSkills(ctx, cmd)
	if many {
		// The footer of the group lists all its skills, as it did before the smart
		// hint: the MUST line names three at most.
		return "", "", false
	}
	scan := projectScan(ctx)
	// A help page names no skill from the session's history: that skill is only
	// shown in the Likely block, on the first page (see introLines).
	lead := leadSkills(ctx, named, scan.MustSkills())
	footer = mustLine(ctx, lead)
	stderr = footer
	if !before.CatalogShown {
		if intro := introLines(ctx, lead, scan, before.History); intro != "" {
			stderr += "\n" + intro
		}
	}
	after := before.withHistory(named)
	after.CatalogShown = true
	hint.storeSession(ctx, key, before, after)
	return footer, stderr, true
}

// leadSkills returns the command's and project's skills, up to sessionNamedMax.
// Names the catalog does not list are left out.
func leadSkills(ctx context.Context, named, project []string) []string {
	var names []string
	for _, name := range slices.Concat(named, project) {
		if len(names) < sessionNamedMax && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	var out []string
	for _, t := range skills.SkillTeasersFor(ctx, names) {
		out = append(out, t.Name)
	}
	return out
}

// mustLine returns the MUST line that names the skills in lead.
func mustLine(ctx context.Context, lead []string) string {
	teasers := skills.SkillTeasersFor(ctx, lead)
	switch len(teasers) {
	case 0:
		return mustGenericHint
	case 1:
		return mustOneHint + skills.FormatSkillRead(teasers[0])
	}
	reads := make([]string, 0, len(teasers))
	for _, t := range teasers {
		reads = append(reads, skills.FormatSkillRead(t))
	}
	return fmt.Sprintf(mustManyHint, strings.Join(reads, "; "))
}

// likelyBlock returns the Likely block: up to sessionLikelyMax skills that the
// project files or the session's history suggest, apart from the ones the MUST
// line names. It returns "" when none is left.
func likelyBlock(ctx context.Context, lead, project, history []string) string {
	var likely []string
	for _, name := range slices.Concat(project, history) {
		if !slices.Contains(likely, name) && !slices.Contains(lead, name) {
			likely = append(likely, name)
		}
	}
	likely = likely[:min(len(likely), sessionLikelyMax)]
	teasers := skills.SkillTeasersFor(ctx, likely)
	if len(teasers) == 0 {
		return ""
	}
	lines := []string{likelyHead}
	for _, t := range teasers {
		lines = append(lines, "  "+skills.FormatSkillRead(t))
	}
	return strings.Join(lines, "\n")
}

// projectScan scans the working folder for the project files of the local
// catalog's skills. It finds nothing when the working folder is unknown.
func projectScan(ctx context.Context) skills.ProjectScan {
	dir, err := os.Getwd()
	if err != nil {
		return skills.ProjectScan{}
	}
	return skills.LocalProjectScan(ctx, dir)
}

// loadSession returns the record of key, or an empty record when there is none.
func loadSession(ctx context.Context, key string) sessionRecord {
	record, _ := cache.Get[sessionRecord](ctx, sessionHintThrottle.markers(ctx), key)
	// Each write restarts the cache TTL, but not the help session window.
	if !record.Started.IsZero() && time.Since(record.Started) >= sessionHintThrottle.ttl {
		return sessionRecord{}
	}
	return record
}

// storeSession writes after as the record of key when it differs from before.
// The record is not locked, so simultaneous help requests may both include the catalog.
func (h *agentHint) storeSession(ctx context.Context, key string, before, after sessionRecord) {
	if reflect.DeepEqual(before, after) {
		return
	}
	if after.Started.IsZero() {
		after.Started = time.Now()
	}
	markers := sessionHintThrottle.markers(ctx)
	cache.Put(ctx, markers, key, after)
}

// recordKey returns the key of the session's record. An agent that sends no
// session id has no throttle key (see throttleKey), so its record is kept per
// machine under the agent's name. Without that, every help page would be the
// first of its session and repeat the catalog.
func (h *agentHint) recordKey(ctx context.Context) string {
	if key := h.throttleKey(ctx); key != "" {
		return key
	}
	return h.agentName + ":machine"
}

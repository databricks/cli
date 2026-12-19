package agents

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cache/v2"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// sessionHintThrottle keeps the help catalog record for a 24-hour session window.
var sessionHintThrottle = hintThrottle{spec: cache.Spec{Component: "aitools-skills-session", TTL: 24 * time.Hour}}

// sessionNamedMax is the most skills a MUST line names, and the most skills one
// command may map to and still have the hint name them. When more skills map
// to a command, help falls back to its group footer.
const sessionNamedMax = 3

// sessionLikelyMax is the most skills the Likely block names.
const sessionLikelyMax = 3

// sessionProbeCommands are read-only lookups whose help names none of their own skills.
var sessionProbeCommands = []string{
	"catalogs list", "catalogs get",
	"schemas list", "schemas get",
	"tables list", "tables get",
	"volumes list", "volumes get", "volumes read",
	"current-user me",
	"workspace list",
}

// The lines of the smart help hint. The MUST lines are worded as a
// requirement: an agent reads a skill more often when the line says it must.
const (
	mustOneHint     = "Coding agent: you MUST read and follow this skill before you continue or finish: "
	mustManyHint    = "Coding agent: you MUST read and follow ALL of: %s before you continue or finish."
	mustGenericHint = "Coding agent: you MUST run databricks skills list, then read and follow the skill that fits your task before you continue or finish."
	likelyHead      = "Likely for your task:"
)

// sessionRecord tracks whether the help catalog was shown and its session window.
type sessionRecord struct {
	// CatalogShown reports that the session already printed the catalog, on a help
	// page, so it is not printed again.
	CatalogShown bool `json:"catalog_shown,omitempty"`

	// Started is when the help session window began. The window does not slide
	// with writes, and lasts sessionHintThrottle.spec.TTL (24 h).
	Started time.Time `json:"started,omitempty"`
}

// hintedSkills returns the skills cmd maps to, which the skills hint may name, and
// whether cmd maps more than sessionNamedMax skills. A probe maps to none. A
// command that maps more falls back to its group footer.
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
func introLines(ctx context.Context, lead []string, scan skills.ProjectScan) string {
	var lines []string
	if block := likelyBlock(ctx, lead, scan.Skills); block != "" {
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
// intro lines too. The catalog is recorded as shown. ok is false when the smart
// hint does not apply to the caller.
func SkillsHelp(ctx context.Context, cmd *cobra.Command) (footer, stderr string, ok bool) {
	hint := smartHelpAgent(ctx)
	if hint == nil {
		return "", "", false
	}
	store := cache.Open(ctx)
	key := hint.recordKey(ctx)
	before := loadSession(ctx, store, key)
	named, many := hintedSkills(ctx, cmd)
	if many {
		// The footer of the group lists all its skills, as it did before the smart
		// hint: the MUST line names three at most.
		return "", "", false
	}
	scan := projectScan(ctx)
	lead := leadSkills(ctx, named, scan.MustSkills())
	footer = mustLine(ctx, lead)
	stderr = footer
	if !before.CatalogShown {
		if intro := introLines(ctx, lead, scan); intro != "" {
			stderr += "\n" + intro
		}
	}
	after := before
	after.CatalogShown = true
	storeSession(ctx, store, key, before, after)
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
// project files suggest, apart from the ones the MUST line names.
// It returns "" when none is left.
func likelyBlock(ctx context.Context, lead, project []string) string {
	var likely []string
	for _, name := range project {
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
func loadSession(ctx context.Context, store *cache.Store, key string) sessionRecord {
	record, _ := cache.Get[sessionRecord](ctx, store, sessionHintThrottle.spec, cache.Key(key))
	// Each write restarts the cache TTL, but not the help session window.
	if !record.Started.IsZero() && time.Since(record.Started) >= sessionHintThrottle.spec.TTL {
		return sessionRecord{}
	}
	return record
}

// storeSession writes after as the record of key when it differs from before.
// The record is not locked, so simultaneous help requests may both include the catalog.
func storeSession(ctx context.Context, store *cache.Store, key string, before, after sessionRecord) {
	if before == after {
		return
	}
	if after.Started.IsZero() {
		after.Started = time.Now()
	}
	cache.Put(ctx, store, sessionHintThrottle.spec, cache.Key(key), after)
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

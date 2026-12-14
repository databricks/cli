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
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// sessionHintThrottle keeps each session's sessionRecord in the file cache. Each
// write restarts its ttl, so a session that keeps running keeps its record.
var sessionHintThrottle = hintThrottle{component: "aitools-skills-session", ttl: 24 * time.Hour}

// sessionHintMax bounds the skills hints printed in one session.
const sessionHintMax = 5

// sessionNamedMax is the most skills a MUST line names, and the most skills one
// command may map to and still have the hint name them. A command that more
// skills map gets the generic line.
const sessionNamedMax = 3

// sessionLikelyMax is the most skills the Likely block names.
const sessionLikelyMax = 3

// sessionHistoryMax bounds sessionRecord.History.
const sessionHistoryMax = 20

// sessionProbeCommands are read-only lookups an agent runs before it knows its
// task. A probe decides nothing for the hint: it names none of its own skills,
// and it leaves no mark in the session's history.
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
	// Count is the number of skills hints printed.
	Count int `json:"count"`

	// Skills are the skills the hints named.
	Skills []string `json:"skills,omitempty"`

	// Failing reports whether the last command failed. Only the first failure of
	// a streak gets the hint.
	Failing bool `json:"failing,omitempty"`

	// History holds the skills the session's earlier commands map to, the most
	// recent first.
	History []string `json:"history,omitempty"`

	// CatalogShown reports that the session already printed the catalog, on a help
	// page or on its first hint, so it is not printed again.
	CatalogShown bool `json:"catalog_shown,omitempty"`

	// Started is when the record's window began. The window does not slide with
	// the writes, so the hints of a session, or of a machine without a session id
	// (see recordKey), are capped per window of sessionHintThrottle.ttl (24 h).
	Started time.Time `json:"started,omitempty"`
}

// due reports whether a command that maps to named gets the hint: the first
// command of the session, a command for a skill the session was not hinted yet,
// or the first failure of a streak. It never hints past sessionHintMax.
func (r sessionRecord) due(named []string, failed bool) bool {
	switch {
	case r.Count >= sessionHintMax:
		return false
	case r.Count == 0:
		return true
	case failed && !r.Failing:
		return true
	}
	for _, name := range named {
		if !slices.Contains(r.Skills, name) {
			return true
		}
	}
	return false
}

// next returns the record after a command that maps to named, failed or not.
func (r sessionRecord) next(named []string, failed bool) sessionRecord {
	out := r.withHistory(named)
	out.Failing = failed
	return out
}

// withHistory returns the record with named moved to the front of the history.
// A command without skills leaves the history alone.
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

// printed returns the record after a hint printed, naming shown. The first hint
// of a session carries the catalog, so the catalog counts as shown from then on.
func (r sessionRecord) printed(shown []string) sessionRecord {
	out := r
	if r.Count == 0 {
		out.CatalogShown = true
	}
	out.Count++
	out.Skills = slices.Clone(r.Skills)
	for _, name := range shown {
		if !slices.Contains(out.Skills, name) {
			out.Skills = append(out.Skills, name)
		}
	}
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

// leadFor returns the skills a MUST line names (see leadSkills). A command that
// maps more than sessionNamedMax skills names none: the project's or the session's
// skills would not fit that command, so it gets the generic line.
func leadFor(ctx context.Context, named []string, many bool, project, history []string) []string {
	if many {
		return nil
	}
	return leadSkills(ctx, named, project, history)
}

// skillsHint returns the text of the skills hint for a command that maps to
// named, and the skills the text names. It runs only when the hint is due, so
// the project scan happens only then.
//
// The MUST line names the command's skills, then the skills of the project
// files, up to sessionNamedMax. Without either, it names the session's latest
// skill.
func skillsHint(ctx context.Context, named []string, many bool, before sessionRecord) (string, []string) {
	scan := projectScan(ctx)
	lead := leadFor(ctx, named, many, scan.MustSkills(), before.History)
	text := mustLine(ctx, lead)
	if before.Count == 0 && !before.CatalogShown {
		if intro := introLines(ctx, lead, scan, before.History, !before.CatalogShown); intro != "" {
			text += "\n" + intro
		}
	}
	return text, lead
}

// introLines returns what a session's first hint, or its first help page, adds to
// its MUST line: the Likely block, and with withCatalog the catalog, so the agent
// can pick a skill without a `skills list` call. It is "" when there is nothing
// to show. The catalog prints once per session (see CatalogShown).
func introLines(ctx context.Context, lead []string, scan skills.ProjectScan, history []string, withCatalog bool) string {
	var lines []string
	if block := likelyBlock(ctx, lead, scan.Skills, history); block != "" {
		lines = append(lines, block)
	}
	if withCatalog {
		if catalog := skills.CompactCatalog(ctx); catalog != "" {
			lines = append(lines, catalog)
		}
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
	lead := leadSkills(ctx, named, scan.MustSkills(), nil)
	footer = mustLine(ctx, lead)
	stderr = footer
	if !before.CatalogShown {
		if intro := introLines(ctx, lead, scan, before.History, true); intro != "" {
			stderr += "\n" + intro
		}
	}
	after := before.withHistory(named)
	after.CatalogShown = true
	hint.storeSession(ctx, key, before, after)
	return footer, stderr, true
}

// leadSkills returns the skills a MUST line names, in order: the command's skills
// and the project's, up to sessionNamedMax. With neither, it names the session's
// latest skill. Names the catalog does not list are left out.
func leadSkills(ctx context.Context, named, project, history []string) []string {
	var names []string
	for _, name := range slices.Concat(named, project) {
		if len(names) < sessionNamedMax && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 && len(history) > 0 {
		names = history[:1]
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
	// The cap and the failure streak count within one window of sessionHintThrottle.ttl
	// from its start. Each write restarts the cache's ttl, but not the window.
	if !record.Started.IsZero() && time.Since(record.Started) >= sessionHintThrottle.ttl {
		return sessionRecord{}
	}
	return record
}

// storeSession writes after as the record of key when it differs from before. A
// durable throttle reports whether the write reads back, so the caller prints
// nothing an unwritable cache could repeat on every command. The record is not
// locked: commands of one session that run at once may all read it before one
// writes it, so the cap can admit a few more hints. That is accepted.
func (h *agentHint) storeSession(ctx context.Context, key string, before, after sessionRecord) bool {
	if reflect.DeepEqual(before, after) {
		return true
	}
	if after.Started.IsZero() {
		after.Started = time.Now()
	}
	markers := sessionHintThrottle.markers(ctx)
	cache.Put(ctx, markers, key, after)
	if !h.durableThrottle {
		return true
	}
	got, ok := cache.Get[sessionRecord](ctx, markers, key)
	return ok && got.Count == after.Count
}

// hintSkills prints the skills hint for cmd, once the command has ended and its
// failure is known. It hints a session again for a command that maps to a skill
// the session was not hinted yet, and for the first failure of a streak, at most
// sessionHintMax times. The record of each command is kept even when nothing
// prints, so a failure is seen whether or not the hint was due.
func (h *agentHint) hintSkills(ctx context.Context, cmd *cobra.Command, failed bool) {
	// An agent that already has the tooling gets neither line. The check comes
	// before the record, the catalog and the scan, so an installed agent pays for
	// none of them.
	if h.installed(ctx) || autoInstallOptedOut(ctx) {
		return
	}
	key := h.throttleKey(ctx)
	recordKey := h.recordKey(ctx)
	native := h.nativeLine(ctx)
	if native != "" && nativeHintThrottle.seen(ctx, key) {
		native = ""
	}
	before := loadSession(ctx, recordKey)
	named, many := hintedSkills(ctx, cmd)
	textDue := before.due(named, failed)
	after := before.next(named, failed)
	msg := hintMessage{kind: protos.AitoolsHintKindSkillsListText, throttle: skillsTextHintThrottle}
	if textDue {
		var shown []string
		msg.text, shown = skillsHint(ctx, named, many, before)
		after = after.printed(shown)
	}
	if native == "" && !textDue {
		h.storeSession(ctx, recordKey, before, after)
		return
	}
	if !h.storeSession(ctx, recordKey, before, after) && textDue {
		return
	}
	h.show(ctx, key, native, textDue, msg)
}

// recordKey returns the key of the session's record. An agent that sends no
// session id has no throttle key (see throttleKey), so its record is kept per
// machine under the agent's name. Without that, every command would be the
// first of its session and the hint would repeat on each one.
func (h *agentHint) recordKey(ctx context.Context) string {
	if key := h.throttleKey(ctx); key != "" {
		return key
	}
	return h.agentName + ":machine"
}

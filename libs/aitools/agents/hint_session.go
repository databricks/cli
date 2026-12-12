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

	// editHint replaces the MUST line when a project file changed in the session. The
	// change may come from the CLI or from git, not from the agent, so the line states
	// the change and does not claim an agent's edit.
	editHint = "%s changed in this session. `%s` does not check all Databricks rules. You MUST read and follow: %s before you finish."

	// pointerProjectHint starts the output of `skills read` with a project skill the
	// session has not read. pointerContextHint does the same for the session's
	// latest MUST skill.
	pointerProjectHint = "This folder is %s (%s). You MUST also read and follow: databricks skills read %s"
	pointerContextHint = "Your task context points to %s. You MUST also read and follow: databricks skills read %s."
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

	// EditHinted are the skills a hint already named for an edited project file, so
	// each skill is named for an edit once.
	EditHinted []string `json:"edit_hinted,omitempty"`

	// LastMust is the skill the session's latest MUST line named first. The read
	// pointer names it until the session reads it.
	LastMust string `json:"last_must,omitempty"`

	// Read are the skills the session read with `skills read` or read-file.
	Read []string `json:"read,omitempty"`

	// AgentStart is when the calling agent's process started. A session with a session
	// id keeps it after the first lookup, since it is fixed (see agentStartOf).
	AgentStart time.Time `json:"agent_start,omitempty"`

	// Started is when the record's window began. The window does not slide with
	// the writes, so the hints of a session, or of a machine without a session id
	// (see recordKey), are capped per window of sessionHintThrottle.ttl (24 h). A
	// session without an agent start time counts its edits from it (see editSince).
	Started time.Time `json:"started,omitempty"`
}

// due reports whether a command that maps to named gets the hint: the first
// command of the session, a command for a skill the session was not hinted yet,
// the first failure of a streak, or a command that finds an edit to a project
// file. It never hints past sessionHintMax.
func (r sessionRecord) due(named []string, failed, edited bool) bool {
	switch {
	case r.Count >= sessionHintMax:
		return false
	case r.Count == 0, edited:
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
// The first skill shown is the session's latest MUST skill.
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
	if len(shown) > 0 {
		out.LastMust = shown[0]
	}
	return out
}

// withRead returns the record with skill marked as read.
func (r sessionRecord) withRead(skill string) sessionRecord {
	out := r
	if !slices.Contains(r.Read, skill) {
		out.Read = append(slices.Clone(r.Read), skill)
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

// sessionEdit is a project file the session changed, with the skill it points to.
type sessionEdit struct {
	file  skills.ChangedFile
	skill skills.SkillTeaser
}

// newestEdit returns the newest changed project file whose skill the session has
// not named for an edit yet, or nil when there is none. An older change to another
// skill still gets its hint when a newer change names a skill already hinted.
func newestEdit(ctx context.Context, scan skills.ProjectScan, hinted []string) *sessionEdit {
	for _, c := range scan.Changed {
		if slices.Contains(hinted, c.Skill) {
			continue
		}
		if t := skills.SkillTeasersFor(ctx, []string{c.Skill}); len(t) == 1 {
			return &sessionEdit{file: c, skill: t[0]}
		}
	}
	return nil
}

// skillsHint returns the text of the skills hint for a command at cmdPath that
// maps to named, and the skills the text names. It runs only when the hint is due.
//
// The MUST line names the command's skills, then the skills of the project
// files, up to sessionNamedMax. Without either, it names the session's latest
// skill. An edit to a project file replaces it with the skill of that file.
func skillsHint(ctx context.Context, cmdPath string, named []string, many bool, before sessionRecord, scan skills.ProjectScan, edit *sessionEdit) (string, []string) {
	var text string
	var lead []string
	if edit != nil {
		text = fmt.Sprintf(editHint, edit.file.Path, cmdPath, skills.FormatSkillRead(edit.skill))
		lead = []string{edit.skill.Name}
	} else {
		lead = leadFor(ctx, named, many, scan.MustSkills(), before.History)
		text = mustLine(ctx, lead)
	}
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

// smartAgent returns the hint of the calling agent when the smart skills hint
// applies to it, and nil otherwise.
func smartAgent(ctx context.Context) *agentHint {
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
	hint := smartAgent(ctx)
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
	scan := projectScan(ctx, time.Time{})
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
	if len(lead) > 0 {
		after.LastMust = lead[0]
	}
	hint.storeSession(ctx, key, before, after)
	return footer, stderr, true
}

// SkillsReadPointer returns the line that starts the output of `skills read` or
// read-file for a coding agent. The line points to a project skill, else to the
// session's latest MUST skill, that the session has not read yet. It returns ""
// when there is none, and when the smart hint does not apply to the caller. The
// caller records the read with RecordSkillRead once the output is written.
func SkillsReadPointer(ctx context.Context, skill string) string {
	hint := smartAgent(ctx)
	if hint == nil {
		return ""
	}
	before := loadSession(ctx, hint.recordKey(ctx))
	return readPointer(ctx, skill, before, projectScan(ctx, time.Time{}))
}

// RecordSkillRead records that the session read skill, so the read pointer no
// longer names it. A read whose output the caller rejects must not be recorded.
func RecordSkillRead(ctx context.Context, skill string) {
	hint := smartAgent(ctx)
	if hint == nil {
		return
	}
	key := hint.recordKey(ctx)
	before := loadSession(ctx, key)
	hint.storeSession(ctx, key, before, before.withRead(skill))
}

// readPointer returns the read-time pointer for reading skill in a session whose
// record is record: the first project skill, then the session's latest MUST skill,
// that the session has not read and that is not skill itself. Only a project skill
// with a ProjectKind names the folder. It returns "" when neither applies.
func readPointer(ctx context.Context, skill string, record sessionRecord, scan skills.ProjectScan) string {
	for _, name := range scan.MustSkills() {
		if !unreadSkill(record, skill, name) {
			continue
		}
		if t := skills.SkillTeasersFor(ctx, []string{name}); len(t) == 1 && t[0].Kind != "" {
			return projectPointer(t[0], scan.Files[name])
		}
	}
	if unreadSkill(record, skill, record.LastMust) && len(skills.SkillTeasersFor(ctx, []string{record.LastMust})) == 1 {
		return fmt.Sprintf(pointerContextHint, record.LastMust, record.LastMust)
	}
	return ""
}

// unreadSkill reports whether the session has not read name. The skill being read
// gets no pointer, so it does not count as unread.
func unreadSkill(record sessionRecord, skill, name string) bool {
	return name != "" && name != skill && !slices.Contains(record.Read, name)
}

// projectPointer words the pointer to a project skill: what the folder is, the
// project file that shows it, and the skill with its teaser.
func projectPointer(t skills.SkillTeaser, file string) string {
	line := fmt.Sprintf(pointerProjectHint, t.Kind, file, t.Name)
	if t.Teaser != "" {
		line += " — it covers " + t.Teaser
	}
	if !strings.HasSuffix(line, ".") {
		line += "."
	}
	return line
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
// catalog's skills, and for the project files changed after since. It finds
// nothing when the working folder is unknown.
func projectScan(ctx context.Context, since time.Time) skills.ProjectScan {
	dir, err := os.Getwd()
	if err != nil {
		return skills.ProjectScan{}
	}
	return skills.LocalProjectScan(ctx, dir, since)
}

// hasAgentStart reports whether the calling agent's process start applies to this
// session: CLAUDE_PID names Claude Code's process only, and a session keeps one agent's
// start only when it has a session id.
func (h *agentHint) hasAgentStart(ctx context.Context) bool {
	return h.agentName == NameClaudeCode && sessionID(ctx, h.sessionEnv) != ""
}

// agentStartOf returns when the calling agent's process started, for a session that
// hasAgentStart admits, and zero otherwise. A record without a session id is shared by every
// session on the machine, so no single agent start applies to it. The start is fixed
// for the session, so the record keeps it after the first lookup.
func agentStartOf(ctx context.Context, record sessionRecord, hasSession bool) time.Time {
	if !hasSession {
		return time.Time{}
	}
	if !record.AgentStart.IsZero() {
		return record.AgentStart
	}
	start, ok := agentStartTime(ctx)
	if !ok {
		return time.Time{}
	}
	return start
}

// editSince returns when a project file starts to count as edited in the session.
// With an agent start (see agentStartOf) it is that start plus agentEditMargin, which
// also catches an edit made before the first CLI call. Else it is the start of the
// record, the session's first hinted command, or start, the command's own start,
// when the record is new.
func editSince(agentStart time.Time, record sessionRecord, start time.Time) time.Time {
	if !agentStart.IsZero() {
		return agentStart.Add(agentEditMargin)
	}
	if !record.Started.IsZero() {
		return record.Started
	}
	return start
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
// the session was not hinted yet, for the first failure of a streak, and for a
// project file the session changed, at most sessionHintMax times. The record of
// each command is kept even when nothing prints, so a failure is seen whether or
// not the hint was due. start is when the command began.
func (h *agentHint) hintSkills(ctx context.Context, cmd *cobra.Command, failed bool, start time.Time) {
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
	// At the session's hint limit the text cannot print, so the project scan and the
	// agent start lookup are skipped.
	var scan skills.ProjectScan
	var edit *sessionEdit
	var agentStart time.Time
	if before.Count < sessionHintMax {
		agentStart = agentStartOf(ctx, before, h.hasAgentStart(ctx))
		scan = projectScan(ctx, editSince(agentStart, before, start))
		edit = newestEdit(ctx, scan, before.EditHinted)
	}
	textDue := before.due(named, failed, edit != nil)
	after := before.next(named, failed)
	// The first command of a record starts its edit clock, so the edits it made
	// count for the next command.
	if after.Started.IsZero() {
		after.Started = start
	}
	if after.AgentStart.IsZero() {
		after.AgentStart = agentStart
	}
	msg := hintMessage{kind: protos.AitoolsHintKindSkillsListText, throttle: skillsTextHintThrottle}
	if textDue {
		var shown []string
		cmdPath := skills.GroupPath(cmd.CommandPath(), cmd.Root().CommandPath())
		msg.text, shown = skillsHint(ctx, cmdPath, named, many, before, scan, edit)
		after = after.printed(shown)
		if edit != nil {
			after.EditHinted = append(slices.Clone(before.EditHinted), edit.skill.Name)
		}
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

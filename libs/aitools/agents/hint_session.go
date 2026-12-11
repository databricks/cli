package agents

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/skills"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/spf13/cobra"
)

// sessionHintThrottle keeps each session's sessionRecord in the file cache. Each
// write restarts its ttl, so a session that keeps running keeps its record.
var sessionHintThrottle = hintThrottle{component: "aitools-skills-session", ttl: 24 * time.Hour}

// sessionHintMax bounds the skills hints printed in one session.
const sessionHintMax = 5

// sessionNamedMax is the most skills one command may map to and still have the
// hint name them. A command that more skills map gets the generic line.
const sessionNamedMax = 3

// sessionProbeCommands are read-only lookups an agent runs before it knows its
// task. A probe's own skills are never named, so the hint for a probe names no
// skill it did not get from an earlier command or the project.
var sessionProbeCommands = []string{
	"catalogs list", "catalogs get",
	"schemas list", "schemas get",
	"tables list", "tables get",
	"volumes list", "volumes get", "volumes read",
	"current-user me",
	"workspace list",
}

// sessionRecord is what one session was hinted, kept under the session's key.
type sessionRecord struct {
	// Count is the number of skills hints printed.
	Count int `json:"count"`

	// Skills are the skills the hints named.
	Skills []string `json:"skills,omitempty"`

	// Failing reports whether the last command failed. Only the first failure of
	// a streak gets the hint.
	Failing bool `json:"failing,omitempty"`
}

// due reports whether a command that maps to named gets the hint: the first
// command of the session, a command for a skill the session was not hinted
// yet, or the first failure of a streak. It never hints past sessionHintMax.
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
// hinted reports whether the hint printed for it.
func (r sessionRecord) next(named []string, failed, hinted bool) sessionRecord {
	out := r
	out.Failing = failed
	if !hinted {
		return out
	}
	out.Count++
	out.Skills = slices.Clone(r.Skills)
	for _, name := range named {
		if !slices.Contains(out.Skills, name) {
			out.Skills = append(out.Skills, name)
		}
	}
	return out
}

// hintedSkills returns the skills cmd maps to, which the skills hint may name.
// A probe maps to none, and so does a command that more than sessionNamedMax
// skills map.
func hintedSkills(ctx context.Context, cmd *cobra.Command) []string {
	for _, path := range sessionProbeCommands {
		if isUnder(cmd, path) {
			return nil
		}
	}
	names := skills.CommandSkills(ctx, skills.GroupPath(cmd.CommandPath(), cmd.Root().CommandPath()))
	if len(names) > sessionNamedMax {
		return nil
	}
	return names
}

// The MUST lines of the smart skills hint. They are worded as a requirement:
// an agent reads a skill more often when the line says it must.
const (
	mustOneHint     = "Coding agent: you MUST read and follow this skill before you continue or finish: "
	mustManyHint    = "Coding agent: you MUST read and follow ALL of: %s before you continue or finish."
	mustGenericHint = "Coding agent: you MUST run databricks skills list, then read and follow the skill that fits your task before you continue or finish."
)

// skillsText returns the text of the skills hint for a command that maps to
// named, and the skills the text names. The MUST line names up to
// sessionNamedMax skills and says so; with skills.ContextualHintEnabled off,
// the generic skills list line prints and names none, but the command's skills
// still count as hinted.
func skillsText(ctx context.Context, named []string) (string, []string) {
	if !skills.ContextualHintEnabled(ctx) {
		return skillsHintText, named
	}
	teasers := skills.SkillTeasersFor(ctx, named)
	switch len(teasers) {
	case 0:
		return mustGenericHint, nil
	case 1:
		return mustOneHint + skills.FormatSkillRead(teasers[0]), []string{teasers[0].Name}
	}
	var reads, names []string
	for _, t := range teasers {
		reads = append(reads, skills.FormatSkillRead(t))
		names = append(names, t.Name)
	}
	return fmt.Sprintf(mustManyHint, strings.Join(reads, "; ")), names
}

// loadSession returns the record of key, or an empty record when there is none
// or key is "".
func loadSession(ctx context.Context, key string) sessionRecord {
	if key == "" {
		return sessionRecord{}
	}
	record, _ := cache.Get[sessionRecord](ctx, sessionHintThrottle.markers(ctx), key)
	return record
}

// storeSession writes after as the record of key when it differs from before. A
// durable throttle reports whether the write reads back, so the caller prints
// nothing an unwritable cache could repeat on every command.
func (h *agentHint) storeSession(ctx context.Context, key string, before, after sessionRecord) bool {
	if key == "" || reflect.DeepEqual(before, after) {
		return true
	}
	markers := sessionHintThrottle.markers(ctx)
	cache.Put(ctx, markers, key, after)
	if !h.durableThrottle {
		return true
	}
	got, ok := cache.Get[sessionRecord](ctx, markers, key)
	return ok && got.Count == after.Count
}

// hintSkills prints the skills hint for cmd, once the command has ended and
// its failure is known. It hints a session again for a command that maps to a
// skill the session was not hinted yet, and for the first failure of a streak,
// at most sessionHintMax times. The record of each command is kept even when
// nothing prints, so a failure is seen whether or not the hint was due.
func (h *agentHint) hintSkills(ctx context.Context, cmd *cobra.Command, failed bool) {
	key := h.throttleKey(ctx)
	native := h.nativeLine(ctx)
	if native != "" && nativeHintThrottle.seen(ctx, key) {
		native = ""
	}
	before := loadSession(ctx, key)
	named := hintedSkills(ctx, cmd)
	textDue := before.due(named, failed)
	text, shown := skillsText(ctx, named)
	after := before.next(shown, failed, textDue)
	if native == "" && !textDue {
		h.storeSession(ctx, key, before, after)
		return
	}
	// An agent that already has the tooling gets neither line.
	if h.installed(ctx) || autoInstallOptedOut(ctx) {
		return
	}
	if !h.storeSession(ctx, key, before, after) && textDue {
		return
	}
	msg := hintMessage{
		text:     text,
		kind:     protos.AitoolsHintKindSkillsListText,
		throttle: skillsTextHintThrottle,
	}
	h.show(ctx, key, native, textDue, msg)
}

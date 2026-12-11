package skills

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/log"
)

// hintCatalog returns the local catalog for a help hint, or nil when hints are
// off, no catalog is set or it cannot be read. A run reads the catalog once, as
// its memo holds the hints value (see WithHintsMemo): a hint maps a command, scans
// the project and names skills from the catalog, and each of those would read it.
func hintCatalog(ctx context.Context) *Catalog {
	if !HintsEnabled(ctx) {
		return nil
	}
	memo, _ := ctx.Value(hintsMemoKey{}).(*hintsMemo)
	if memo == nil {
		return loadHintCatalog(ctx)
	}
	memo.mu.Lock()
	catalog, read := memo.catalog, memo.catalogRead
	memo.mu.Unlock()
	if read {
		return catalog
	}
	catalog = loadHintCatalog(ctx)
	memo.mu.Lock()
	memo.catalog, memo.catalogRead = catalog, true
	memo.mu.Unlock()
	return catalog
}

// loadHintCatalog reads the local catalog and leaves out the skills a hint must
// not name. Experimental skills stay hidden, as `skills list` hides them unless
// asked, and a skill that needs a newer CLI would send the agent to a skill this
// CLI cannot follow.
func loadHintCatalog(ctx context.Context) *Catalog {
	// A folder that cannot be read leaves help without a footer. Help must still print.
	catalog, err := LocalCatalog(ctx)
	if err != nil {
		log.Debugf(ctx, "skills hint: %s", err)
		return nil
	}
	if catalog == nil {
		return nil
	}
	catalog.Skills = slices.DeleteFunc(slices.Clone(catalog.Skills), func(s Skill) bool {
		return s.Experimental || s.NeedsNewerCLI()
	})
	return catalog
}

// catalogGroupSkills returns the skills whose Commands include group exactly.
func catalogGroupSkills(catalog *Catalog, group string) []string {
	var names []string
	for _, s := range catalog.Skills {
		if slices.Contains(s.Commands, group) {
			names = append(names, s.Name)
		}
	}
	return names
}

// CommandSkills returns the names of the local skills for the command at path,
// a command's path below the root such as "bundle deployment bind". It
// resolves the closest mapped path: the skills of the longest prefix of path
// that some skill lists in its Commands, so a leaf inherits the skills of its
// group and a more specific mapping wins over a broader one. It reads only the
// local catalog, so help never makes a network call. It returns nil when no
// prefix is mapped, when hints are off, when no local catalog is set, or when
// the catalog cannot be read.
func CommandSkills(ctx context.Context, path string) []string {
	catalog := hintCatalog(ctx)
	if catalog == nil {
		return nil
	}
	for path != "" {
		if names := catalogGroupSkills(catalog, path); len(names) > 0 {
			return names
		}
		i := strings.LastIndex(path, " ")
		if i < 0 {
			return nil
		}
		path = path[:i]
	}
	return nil
}

// AgentHelpFallback is the help line for a coding agent on a command that no
// skill maps.
const AgentHelpFallback = "Coding agents: run `databricks skills list` to find skills for this command."

// WriteGroupHint writes the help footer for the command at path, a command
// group or one of its commands. The footer names each local skill that
// CommandSkills returns for path. It writes nothing when CommandSkills is
// empty.
func WriteGroupHint(ctx context.Context, w io.Writer, path string) {
	names := CommandSkills(ctx, path)
	if len(names) == 0 {
		return
	}
	writeSkillFooter(w, names)
}

// WriteAgentHelpHint is WriteGroupHint for a coding agent. A path that no skill
// maps gets AgentHelpFallback instead of nothing, so the agent learns where to
// look. It writes nothing when skill hints are off.
func WriteAgentHelpHint(ctx context.Context, w io.Writer, path string) {
	if !HintsEnabled(ctx) {
		return
	}
	names := CommandSkills(ctx, path)
	if len(names) == 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, AgentHelpFallback)
		return
	}
	writeSkillFooter(w, names)
}

// writeSkillFooter writes the footer that names the skills to read.
func writeSkillFooter(w io.Writer, names []string) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Coding agents: read the skills for this command group before you use it.")
	for _, name := range names {
		fmt.Fprintf(w, "  databricks skills read %s\n", name)
	}
}

// SkillsGroupPath is the `databricks skills` command group, in the form
// GroupPath returns.
const SkillsGroupPath = "skills"

// InSkillsGroup reports whether path, a command path as GroupPath returns it, is
// the skills group or one of its subcommands. An agent that reads help for these
// commands already uses them, so the hints that point it at skills list leave
// them out.
func InSkillsGroup(path string) bool {
	return path == SkillsGroupPath || strings.HasPrefix(path, SkillsGroupPath+" ")
}

// GroupPath returns commandPath below rootPath, such as "bundle deploy" for
// "databricks bundle deploy", the form CommandSkills takes. The help footer
// and the first-use hint both use it, so they map a command to skills alike.
func GroupPath(commandPath, rootPath string) string {
	return strings.TrimPrefix(commandPath, rootPath+" ")
}

// SkillTeaser is a skill's name with a short form of its description, for a
// hint that names the skill.
type SkillTeaser struct {
	Name   string
	Teaser string

	// Kind is what a folder is when the skill's project files match it, such as
	// "a bundle" (see Skill.ProjectKind). Empty when the release declares none.
	Kind string
}

// teaserMaxLen caps a teaser, so a hint naming three skills stays short.
const teaserMaxLen = 80

// SkillTeasersFor returns the teasers of the named skills the local catalog
// lists, in the given order. Names the catalog does not list are left out.
func SkillTeasersFor(ctx context.Context, names []string) []SkillTeaser {
	catalog := hintCatalog(ctx)
	if catalog == nil {
		return nil
	}
	var out []SkillTeaser
	for _, name := range names {
		i := slices.IndexFunc(catalog.Skills, func(s Skill) bool { return s.Name == name })
		if i >= 0 {
			s := catalog.Skills[i]
			out = append(out, SkillTeaser{Name: name, Teaser: teaserOf(s.Description, teaserMaxLen), Kind: s.ProjectKind})
		}
	}
	return out
}

// FormatSkillRead returns the read command for s, followed by its teaser in
// parentheses when it has one.
func FormatSkillRead(s SkillTeaser) string {
	line := "databricks skills read " + s.Name
	if s.Teaser != "" {
		line += " (" + s.Teaser + ")"
	}
	return line
}

// teaserOf returns description on one line, cut at a word boundary to at most
// limit characters, with "..." when it is longer. A limit too short for any
// text gives "".
func teaserOf(description string, limit int) string {
	text := strings.Join(strings.Fields(description), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= len("...") {
		return ""
	}
	cut := string(runes[:limit-3])
	// strings.LastIndex returns a byte offset, so compare it with the byte length.
	if i := strings.LastIndex(cut, " "); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:-") + "..."
}

// compactCatalogHeader starts the compact catalog. It asks for the skill that
// matches the task, since the command the agent just ran may be only a probe.
const compactCatalogHeader = "You MUST read and follow the skill that matches your TASK (not only this command). Read one with: databricks skills read <name>"

// compactCatalogMaxBytes caps the compact catalog. Teasers are cut shorter, and
// then the command groups are left out, to fit; names are never dropped.
const compactCatalogMaxBytes = 4096

// CompactCatalog returns the local catalog as a header and one line per skill,
// in name order: the skill's name, a teaser and the command groups it covers.
// It is at most compactCatalogMaxBytes long unless the names alone are longer.
// It returns "" when hints are off or no local catalog has skills.
func CompactCatalog(ctx context.Context) string {
	catalog := hintCatalog(ctx)
	if catalog == nil || len(catalog.Skills) == 0 {
		return ""
	}
	var out string
	for _, withCommands := range []bool{true, false} {
		for limit := teaserMaxLen; limit >= 0; limit -= 5 {
			out = compactCatalogText(catalog.Skills, limit, withCommands)
			if len(out) <= compactCatalogMaxBytes {
				return out
			}
		}
	}
	return out
}

// compactCatalogText renders the compact catalog: each teaser is cut to limit
// characters, and the command groups are written when withCommands is set.
func compactCatalogText(list []Skill, limit int, withCommands bool) string {
	lines := []string{compactCatalogHeader}
	for _, s := range list {
		line := "  " + s.Name
		if teaser := teaserOf(s.Description, limit); teaser != "" {
			line += " — " + teaser
		}
		if withCommands && len(s.Commands) > 0 {
			line += " (commands: " + strings.Join(s.Commands, ", ") + ")"
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

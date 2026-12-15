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
// off, no catalog is set or it cannot be read.
func hintCatalog(ctx context.Context) *Catalog {
	if !HintsEnabled(ctx) {
		return nil
	}

	// A folder that cannot be read leaves help without a footer. Help must still print.
	catalog, err := LocalCatalog(ctx)
	if err != nil {
		log.Debugf(ctx, "skills hint: %s", err)
		return nil
	}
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

// ReadHintSkill returns the one skill the first-use hint should tell an agent
// to read for the command at path (see CommandSkills for the path form). It
// returns "" unless the closest mapped path lists exactly one skill, so a
// group that several skills claim, or one no skill claims, keeps the generic
// hint rather than guessing which skill fits the task.
func ReadHintSkill(ctx context.Context, path string) string {
	if !ContextualHintEnabled(ctx) {
		return ""
	}
	names := CommandSkills(ctx, path)
	if len(names) != 1 {
		return ""
	}
	return names[0]
}

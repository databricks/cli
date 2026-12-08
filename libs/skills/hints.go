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

// WriteGroupHint writes the help footer for the command at path, a command
// group or one of its commands. The footer names each local skill that
// CommandSkills returns for path. It writes nothing when CommandSkills is
// empty.
func WriteGroupHint(ctx context.Context, w io.Writer, path string) {
	names := CommandSkills(ctx, path)
	if len(names) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Coding agents: read the skills for this command group before you use it.")
	for _, name := range names {
		fmt.Fprintf(w, "  databricks skills read %s\n", name)
	}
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

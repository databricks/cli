package skills

import (
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/shellquote"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

// skillFile is the file that holds a skill's instructions. Every other file of
// a skill is listed after it.
const skillFile = "SKILL.md"

func newReadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "read <name> [<path>]",
		Short: "Read a skill's instructions",
		Long: `Print a skill's SKILL.md, then the other files of the skill with the command
that reads each one. A line above SKILL.md counts those files. Nothing is installed.

To print one of the other files, give its path after the name, as <name> <path>
or <name>/<path>. The output is the same as read-file.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name, file, ok := readFileArgs(args); ok {
				return runReadFile(cmd, []string{name, file})
			}
			src, err := libskills.Resolve(cmd.Context())
			if err != nil {
				return err
			}
			return runRead(cmd, src, args[0])
		},
	}
}

// readFileArgs splits the arguments of `skills read` when they name a file, as
// `<name> <path>` or `<name>/<path>`. The path is not checked here: runReadFile
// resolves it as read-file does, so a link to another skill works in both forms.
// The split at the first slash is safe because a skill name never contains one.
func readFileArgs(args []string) (name, file string, ok bool) {
	if len(args) == 2 {
		return args[0], args[1], true
	}
	if len(args) != 1 {
		return "", "", false
	}
	name, file, ok = strings.Cut(args[0], "/")
	if !ok || name == "" || file == "" {
		return "", "", false
	}
	return name, file, true
}

// readOutput is the JSON output of `skills read`.
type readOutput struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Source  string   `json:"source"`
	Content string   `json:"content"`
	Files   []string `json:"files"`
}

func runRead(cmd *cobra.Command, src libskills.Source, name string) error {
	ctx := cmd.Context()
	catalog, err := src.Catalog(ctx)
	if err != nil {
		return err
	}
	printProvenance(ctx, catalog)

	found := catalog.Find(name)
	if found == nil {
		return libskills.UnknownSkillError(name)
	}
	skill := *found

	content, err := src.ReadFile(ctx, name, skillFile)
	printReadProvenance(ctx, src, catalog)
	if err != nil {
		if !slices.Contains(skill.Files, skillFile) {
			return fmt.Errorf("skill %q has no %s in this release: %w", name, skillFile, err)
		}
		return err
	}

	if needsNewerCLI(skill) {
		cmdio.LogString(ctx, fmt.Sprintf("Warning: skill %q needs CLI version %s or newer, this CLI is %s. Update the CLI to use it.",
			name, skill.MinCLIVer, build.GetInfo().Version))
	}

	files := otherFiles(skill.Files)
	if root.OutputType(cmd) == flags.OutputJSON {
		if err := cmdio.Render(ctx, readOutput{
			Name:    name,
			Version: skill.Version,
			Source:  filepath.ToSlash(servedLabel(src, catalog)),
			Content: string(content),
			Files:   files,
		}); err != nil {
			return err
		}
		agents.RecordSkillRead(ctx, name)
		return nil
	}
	pointer := agents.SkillsReadPointer(ctx, name)
	if err := writePointer(cmd.ErrOrStderr(), pointer); err != nil {
		return err
	}
	if err := writeReadText(cmd.OutOrStdout(), runtime.GOOS, name, content, files); err != nil {
		return err
	}
	agents.RecordSkillRead(ctx, name)
	return nil
}

// writePointer writes the read-time pointer (see agents.SkillsReadPointer) and a
// blank line after it, to stderr: stdout stays the skill's content, so a redirect of
// it to a file keeps the file clean. It writes nothing when pointer is empty.
func writePointer(w io.Writer, pointer string) error {
	if pointer == "" {
		return nil
	}
	_, err := fmt.Fprintf(w, "%s\n\n", pointer)
	return err
}

// otherFiles returns the skill's files other than SKILL.md, in manifest order.
// It is never nil, so the JSON output has an empty list rather than null.
func otherFiles(files []string) []string {
	others := make([]string, 0, len(files))
	for _, f := range files {
		if f != skillFile {
			others = append(others, f)
		}
	}
	return others
}

// writeReadText writes a line that counts the other files, then SKILL.md, with a
// trailing newline added if it is missing, then the other files with the command
// that reads each one, then linksFooter. The count comes first so that a `| head`
// still shows it. The name is a skill name the catalog lists, so it is printed as
// it is. The file is quoted for the shell of goos. A file that no quoting keeps
// literal is listed without its command. Nothing else goes to stdout.
func writeReadText(w io.Writer, goos, name string, content []byte, files []string) error {
	var b strings.Builder
	if len(files) > 0 {
		b.WriteString(fileCountLine(len(files)))
	}
	b.Write(content)
	if len(content) > 0 && content[len(content)-1] != '\n' {
		b.WriteString("\n")
	}
	if len(files) > 0 {
		b.WriteString("\nOther files in this skill, each read with its command:\n")
		for _, f := range files {
			quotedFile, fileOK := shellquote.Arg(goos, f)
			if !fileOK {
				fmt.Fprintf(&b, "  %s\n", f)
				continue
			}
			// A leading "-" would make Cobra read the file as a flag, so "--" ends the flags first.
			endOfFlags := ""
			if strings.HasPrefix(f, "-") {
				endOfFlags = "-- "
			}
			fmt.Fprintf(&b, "  databricks skills read-file %s%s %s\n", endOfFlags, name, quotedFile)
		}
	}
	b.WriteString(linksFooter)
	_, err := io.WriteString(w, b.String())
	return err
}

// fileCountLine says how many files the skill has besides SKILL.md. It names no
// command: the list at the end quotes each path, and a template here would not.
func fileCountLine(n int) string {
	if n == 1 {
		return "This skill has 1 more file. Its read command is listed at the end.\n\n"
	}
	return fmt.Sprintf("This skill has %d more files. Their read commands are listed at the end.\n\n", n)
}

// linksFooter explains once how to follow the links in a skill, so the skill
// text itself never has to name the command.
const linksFooter = "\nLinks in this skill are relative to the skill root, or to the file that holds them: read one with `databricks skills read-file <skill> <path>`.\n" +
	"A reference marked (skill X, file Y) is in another skill: read it with `databricks skills read-file X Y`, or the whole skill with `databricks skills read X`.\n"

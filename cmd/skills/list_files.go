package skills

import (
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

// listedFile is one file of a skill in the JSON output. Size is set only when
// the source knows the size.
type listedFile struct {
	Path string `json:"path"`
	Size *int64 `json:"size,omitempty"`
}

func newListFilesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list-files <name>",
		Short: "List the files of a skill",
		Args:  cobra.ExactArgs(1),
		RunE:  runListFiles,
	}
}

func runListFiles(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	src, err := libskills.Resolve(ctx)
	if err != nil {
		return err
	}
	catalog, err := src.Catalog(ctx)
	if err != nil {
		return err
	}
	printProvenance(ctx, catalog)
	skill := catalog.Find(args[0])
	if skill == nil {
		return libskills.UnknownSkillError(args[0])
	}
	if root.OutputType(cmd) != flags.OutputJSON {
		for _, file := range skill.Files {
			fmt.Fprintln(cmd.OutOrStdout(), file)
		}
		return nil
	}

	sizer, sized := src.(libskills.FileSizer)
	files := make([]listedFile, 0, len(skill.Files))
	for _, file := range skill.Files {
		entry := listedFile{Path: file}
		if sized {
			size, err := sizer.FileSize(ctx, skill.Name, file)
			switch {
			case errors.Is(err, libskills.ErrNoSize):
				// The file is listed without a size.
			case err != nil:
				return err
			default:
				entry.Size = &size
			}
		}
		files = append(files, entry)
	}
	return cmdio.Render(ctx, files)
}

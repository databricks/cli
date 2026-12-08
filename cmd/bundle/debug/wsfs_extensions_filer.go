package debug

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/spf13/cobra"
)

// NewWsfsExtensionsFilerCommand returns a command that runs one operation of
// [filer.NewWorkspaceFilesExtensionsClient] on a workspace directory. It exists
// for acceptance tests of that filer against a real workspace: the commands that
// use it (bundle init into /Workspace, the bundle sync root) only do so on a
// Databricks Runtime, which cannot be detected off-cluster. Nothing in the product
// calls it.
func NewWsfsExtensionsFilerCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "wsfs-extensions-filer ROOT OP [PATH]",
		Short:  "Run one operation of the extension-aware workspace files filer",
		Long:   "Run one operation of the extension-aware workspace files filer rooted at ROOT.\n\nOP is one of: write (content from stdin or --file), read, stat, delete, mkdir, ls.",
		Hidden: true,
	}
	// Validated before the workspace client is built, so usage errors don't need credentials.
	cmd.Args = func(cmd *cobra.Command, args []string) error {
		if err := cobra.RangeArgs(2, 3)(cmd, args); err != nil {
			return err
		}
		return validateFilerArgs(cmd, args[0], args[1], len(args) == 3)
	}

	var overwrite, parents, recursive bool
	var file string
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "write: overwrite an existing file")
	cmd.Flags().BoolVar(&parents, "parents", false, "write: create missing parent directories")
	cmd.Flags().StringVar(&file, "file", "", "write: read the content from this local file instead of stdin")
	cmd.Flags().BoolVar(&recursive, "recursive", false, "delete: delete a directory and its contents")

	cmd.PreRunE = root.MustWorkspaceClient
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		op := args[1]
		name := "."
		if len(args) == 3 {
			name = args[2]
		}

		f, err := filer.NewWorkspaceFilesExtensionsClient(cmdctx.WorkspaceClient(ctx), args[0])
		if err != nil {
			return err
		}

		out := cmd.OutOrStdout()
		switch op {
		case "write":
			r := cmd.InOrStdin()
			if cmd.Flags().Changed("file") {
				fh, err := os.Open(file)
				if err != nil {
					return err
				}
				defer fh.Close()
				r = fh
			}
			var modes []filer.WriteMode
			if overwrite {
				modes = append(modes, filer.OverwriteIfExists)
			}
			if parents {
				modes = append(modes, filer.CreateParentDirectories)
			}
			return f.Write(ctx, name, r, modes...)
		case "read":
			r, err := f.Read(ctx, name)
			if err != nil {
				return err
			}
			defer r.Close()
			_, err = io.Copy(out, r)
			return err
		case "stat":
			info, err := f.Stat(ctx, name)
			if err != nil {
				return err
			}
			return printEntry(out, info)
		case "delete":
			var modes []filer.DeleteMode
			if recursive {
				modes = append(modes, filer.DeleteRecursively)
			}
			return f.Delete(ctx, name, modes...)
		case "mkdir":
			return f.Mkdir(ctx, name)
		case "ls":
			entries, err := f.ReadDir(ctx, name)
			if err != nil {
				return err
			}
			for _, e := range entries {
				info, err := e.Info()
				if err != nil {
					return err
				}
				if err := printEntry(out, info); err != nil {
					return err
				}
			}
			return nil
		default:
			// Unreachable: validateFilerArgs rejects unknown operations.
			return fmt.Errorf("unknown operation %q", op)
		}
	}

	return cmd
}

// validateFilerArgs rejects a relative ROOT, which the workspace APIs resolve
// inconsistently, a missing PATH (only ls defaults to the root) and flags the
// operation doesn't use.
func validateFilerArgs(cmd *cobra.Command, root, op string, hasPath bool) error {
	if !path.IsAbs(root) {
		return fmt.Errorf("ROOT must be an absolute workspace path, got %q", root)
	}
	opFlags := map[string][]string{
		"write":  {"overwrite", "parents", "file"},
		"read":   nil,
		"stat":   nil,
		"delete": {"recursive"},
		"mkdir":  nil,
		"ls":     nil,
	}
	allowed, ok := opFlags[op]
	if !ok {
		return fmt.Errorf("unknown operation %q, expected one of: write, read, stat, delete, mkdir, ls", op)
	}
	if !hasPath && op != "ls" {
		return fmt.Errorf("operation %s needs a PATH", op)
	}
	for _, flag := range []string{"overwrite", "parents", "file", "recursive"} {
		if cmd.Flags().Changed(flag) && !slices.Contains(allowed, flag) {
			return fmt.Errorf("--%s does not apply to operation %s", flag, op)
		}
	}
	return nil
}

// printEntry prints the name the filer reports and the workspace object type,
// so a test can tell a notebook from a file of the same name.
func printEntry(w io.Writer, info fs.FileInfo) error {
	_, err := fmt.Fprintf(w, "%s %s\n", info.Name(), info.Sys().(workspace.ObjectInfo).ObjectType)
	return err
}

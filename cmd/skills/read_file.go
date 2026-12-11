package skills

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	libskills "github.com/databricks/cli/libs/skills"
	"github.com/spf13/cobra"
)

// readFileOutput is the JSON output of read-file. ContentBase64 holds the bytes
// of the file, base64-encoded.
type readFileOutput struct {
	Skill         string `json:"skill"`
	Path          string `json:"path"`
	MediaType     string `json:"media_type"`
	ContentBase64 string `json:"content_base64"`
}

func newReadFileCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "read-file <name> <path>",
		Short: "Read one file of a skill",
		Args:  cobra.ExactArgs(2),
		RunE:  runReadFile,
	}
}

func runReadFile(cmd *cobra.Command, args []string) error {
	ctx := cmd.Context()
	src, err := libskills.Resolve(ctx)
	if err != nil {
		return err
	}
	// Catalog first, so the file is read at the release the command served.
	catalog, err := src.Catalog(ctx)
	if err != nil {
		return err
	}
	printProvenance(ctx, catalog)
	name, file, err := libskills.ResolveFile(catalog, args[0], args[1])
	if err != nil {
		return err
	}
	data, err := src.ReadFile(ctx, name, file)
	printReadProvenance(ctx, src, catalog)
	if err != nil {
		return err
	}
	mediaType := http.DetectContentType(data)
	if root.OutputType(cmd) == flags.OutputJSON {
		if err := cmdio.Render(ctx, readFileOutput{
			Skill:         name,
			Path:          file,
			MediaType:     mediaType,
			ContentBase64: base64.StdEncoding.EncodeToString(data),
		}); err != nil {
			return err
		}
		if file == skillFile {
			agents.RecordSkillRead(ctx, name)
		}
		return nil
	}
	if !isText(data) {
		return fmt.Errorf("%q in skill %q is not text (%s); use --output json to read it base64-encoded with its media type", file, name, mediaType)
	}
	pointer := agents.SkillsReadPointer(ctx, name)
	if err := writePointer(cmd.ErrOrStderr(), pointer); err != nil {
		return err
	}
	if _, err = cmd.OutOrStdout().Write(data); err != nil {
		return err
	}
	if file == skillFile {
		agents.RecordSkillRead(ctx, name)
	}
	return nil
}

// isText reports whether data is text: valid UTF-8 with no NUL byte.
func isText(data []byte) bool {
	return utf8.Valid(data) && !bytes.Contains(data, []byte{0})
}

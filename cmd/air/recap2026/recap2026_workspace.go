package recap2026

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"strings"
	"time"
	"uuid"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
)

// recapWorkspaceDirName is the folder under the user's workspace home that
// holds one subfolder per generated recap.
const recapWorkspaceDirName = "air-recap-2026"

// recapWorkspaceFolder is where a generation's cards were saved.
type recapWorkspaceFolder struct {
	Path string `json:"path"`
	URL  string `json:"url"`
}

// recapSavedCard is one uploaded card.
type recapSavedCard struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// recapGenerationID names a generation's folder: a sortable UTC timestamp plus a
// random suffix, so repeated runs never share a folder.
func recapGenerationID(now time.Time) string {
	return now.UTC().Format("20060102-150405") + "-" + strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
}

// saveRecapCards uploads images to <home>/air-recap-2026/<generationID>/ and
// returns the folder and the saved cards. The folder and workspace ID are
// resolved before any upload. An upload failure reports how many files were
// saved and leaves them in place.
func saveRecapCards(ctx context.Context, w *databricks.WorkspaceClient, images []recapCardImage, generationID string, progress recapProgress) (recapWorkspaceFolder, []recapSavedCard, error) {
	const stage = "Saving cards to your workspace"
	progress.stage(stage)
	home, err := airio.UserWorkspaceDir(ctx, w)
	if err != nil {
		return recapWorkspaceFolder{}, nil, err
	}
	dir := path.Join(home, recapWorkspaceDirName, generationID)
	if err := w.Workspace.MkdirsByPath(ctx, dir); err != nil {
		return recapWorkspaceFolder{}, nil, fmt.Errorf("failed to create workspace folder %s: %w", textutil.EscapeControlOneLine(dir), err)
	}
	info, err := w.Workspace.GetStatusByPath(ctx, dir)
	if err != nil {
		return recapWorkspaceFolder{}, nil, fmt.Errorf("failed to look up workspace folder %s: %w", textutil.EscapeControlOneLine(dir), err)
	}
	workspaceID, err := w.CurrentWorkspaceID(ctx)
	if err != nil {
		return recapWorkspaceFolder{}, nil, fmt.Errorf("failed to resolve workspace ID: %w", err)
	}

	files, err := filer.NewWorkspaceFilesClient(w, dir)
	if err != nil {
		return recapWorkspaceFolder{}, nil, fmt.Errorf("failed to create workspace files client: %w", err)
	}
	cards := make([]recapSavedCard, 0, len(images))
	for i, im := range images {
		progress.count(stage, i+1, len(images))
		// No OverwriteIfExists: the folder is new, so an existing file would
		// mean something else wrote there, and it must not be replaced.
		if err := files.Write(ctx, im.name, bytes.NewReader(im.png)); err != nil {
			return recapWorkspaceFolder{}, nil, fmt.Errorf("saved %d of %d files to %s, then failed to upload %s: %w", len(cards), len(images), textutil.EscapeControlOneLine(dir), im.name, err)
		}
		cards = append(cards, recapSavedCard{Name: im.name, Path: path.Join(dir, im.name)})
	}
	return recapWorkspaceFolder{Path: dir, URL: workspaceFolderURL(w.Config.Host, info.ObjectId, workspaceID)}, cards, nil
}

// workspaceFolderURL builds {host}/browse/folders/{object_id}?o={workspace_id},
// the workspace browser's route for a folder, keyed by the folder's object ID.
// See https://docs.databricks.com/aws/en/workspace/workspace-assets.
func workspaceFolderURL(host string, objectID, workspaceID int64) string {
	return fmt.Sprintf("%s/browse/folders/%d?o=%d", strings.TrimRight(host, "/"), objectID, workspaceID)
}

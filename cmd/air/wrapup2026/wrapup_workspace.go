package wrapup2026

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
	"github.com/databricks/databricks-sdk-go"
)

// wrapWorkspaceDirName is the folder under the user's workspace home that
// holds one subfolder per generated recap.
const wrapWorkspaceDirName = "air-wrap-2026"

// wrapWorkspaceFolder is where a generation's cards were saved.
type wrapWorkspaceFolder struct {
	Path string `json:"path"`
	URL  string `json:"url"`
}

// wrapSavedCard is one uploaded card.
type wrapSavedCard struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// wrapGenerationID names a generation's folder: a sortable UTC timestamp plus a
// random suffix, so repeated runs never share a folder.
func wrapGenerationID(now time.Time) string {
	return now.UTC().Format("20060102-150405") + "-" + strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
}

// saveWrapCards uploads images to <home>/air-wrap-2026/<generationID>/ and
// returns the folder and the saved cards. The folder and workspace ID are
// resolved before any upload. An upload failure reports how many files were
// saved and leaves them in place.
func saveWrapCards(ctx context.Context, w *databricks.WorkspaceClient, images []wrapCardImage, generationID string, progress wrapProgress) (wrapWorkspaceFolder, []wrapSavedCard, error) {
	const stage = "Saving cards to your workspace"
	progress.stage(stage)
	home, err := airio.UserWorkspaceDir(ctx, w)
	if err != nil {
		return wrapWorkspaceFolder{}, nil, err
	}
	dir := path.Join(home, wrapWorkspaceDirName, generationID)
	if err := w.Workspace.MkdirsByPath(ctx, dir); err != nil {
		return wrapWorkspaceFolder{}, nil, fmt.Errorf("failed to create workspace folder %s: %w", dir, err)
	}
	info, err := w.Workspace.GetStatusByPath(ctx, dir)
	if err != nil {
		return wrapWorkspaceFolder{}, nil, fmt.Errorf("failed to look up workspace folder %s: %w", dir, err)
	}
	workspaceID, err := w.CurrentWorkspaceID(ctx)
	if err != nil {
		return wrapWorkspaceFolder{}, nil, fmt.Errorf("failed to resolve workspace ID: %w", err)
	}

	files, err := filer.NewWorkspaceFilesClient(w, dir)
	if err != nil {
		return wrapWorkspaceFolder{}, nil, fmt.Errorf("failed to create workspace files client: %w", err)
	}
	cards := make([]wrapSavedCard, 0, len(images))
	for i, im := range images {
		progress.count(stage, i+1, len(images))
		// No OverwriteIfExists: the folder is new, so an existing file would
		// mean something else wrote there, and it must not be replaced.
		if err := files.Write(ctx, im.name, bytes.NewReader(im.png)); err != nil {
			return wrapWorkspaceFolder{}, nil, fmt.Errorf("saved %d of %d files to %s, then failed to upload %s: %w", len(cards), len(images), dir, im.name, err)
		}
		cards = append(cards, wrapSavedCard{Name: im.name, Path: path.Join(dir, im.name)})
	}
	return wrapWorkspaceFolder{Path: dir, URL: workspaceFolderURL(w.Config.Host, info.ObjectId, workspaceID)}, cards, nil
}

// workspaceFolderURL builds {host}/browse/folders/{object_id}?o={workspace_id},
// the workspace browser's route for a folder, keyed by the folder's object ID.
// See https://docs.databricks.com/aws/en/workspace/workspace-assets.
func workspaceFolderURL(host string, objectID, workspaceID int64) string {
	return fmt.Sprintf("%s/browse/folders/%d?o=%d", strings.TrimRight(host, "/"), objectID, workspaceID)
}

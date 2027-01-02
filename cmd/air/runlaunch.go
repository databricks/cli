package aircmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"uuid"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/sync/errgroup"
)

const userWorkspaceDirEnv = airio.UserWorkspaceDirEnv

func currentUserEmail(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return airio.CurrentUserEmail(ctx, w)
}

// userWorkspaceDir is the launch path's workspace home. Its user name comes from
// the air-user-name cache (see cache.go).
func userWorkspaceDir(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return airio.UserWorkspaceDirWith(ctx, w, cachedCurrentUserEmail)
}

// cliLaunchDir returns a unique workspace directory for a run's launch artifacts:
// <base>/.air/cli_launch/<experiment>/<run>_<uuid>. run defaults to experiment.
func cliLaunchDir(base, experiment, run string) string {
	if run == "" {
		run = experiment
	}
	unique := strings.ReplaceAll(uuid.New().String(), "-", "")[:16]
	return path.Join(base, ".air", "cli_launch", experiment, run+"_"+unique)
}

// prospectiveLaunchPaths returns the workspace paths a submission would use
// without creating directories or uploading artifacts.
func prospectiveLaunchPaths(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig) (string, string, string, error) {
	base, err := userWorkspaceDir(ctx, w)
	if err != nil {
		return "", "", "", err
	}
	runName := ""
	if cfg.MLflowRunName != nil {
		runName = *cfg.MLflowRunName
	}
	launchDir := cliLaunchDir(base, cfg.ExperimentName, runName)
	return base, launchDir, path.Join(launchDir, commandScriptName), nil
}

// launchIndexComponent names the local cache that maps a staged file set to the
// launch dir that holds it.
const (
	launchIndexComponent = "air-launch-dirs"
	launchIndexTTL       = 30 * 24 * time.Hour
)

// launchClockSkew is how far a file's workspace modified_at may run past the
// local time its upload finished and still count as that upload. A var so tests
// can set it to zero.
var launchClockSkew = time.Second

// launchIndexEntry is what the index remembers for a staged file set.
type launchIndexEntry struct {
	// Dir is the launch dir that holds the files.
	Dir string `json:"dir"`
	// UploadedAt is the local time, in Unix milliseconds, when the upload finished.
	UploadedAt int64 `json:"uploaded_at"`
}

// launchIndexKey identifies a staged file set: the workspace, the user's home it
// is staged under, and a hash of the files' names and bytes.
type launchIndexKey struct {
	Host    string
	Base    string
	Content string
}

func newLaunchIndex(ctx context.Context) *cache.Cache {
	return cache.NewCache(ctx, launchIndexComponent, launchIndexTTL, nil)
}

// launchContentHash hashes each file's name and length before its bytes, so
// different file splits cannot produce the same input.
func launchContentHash(items []uploadItem) string {
	h := sha256.New()
	for _, item := range items {
		fmt.Fprintf(h, "%s\x00%d\x00", item.name, len(item.data))
		h.Write(item.data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// launchFilesStaged reports whether every launch file is already in dir with its
// local size and no modified_at later than uploadedAt (Unix ms) plus launchClockSkew.
// A file edited in the workspace after the upload is a miss, even at the same
// size. A missing modified_at is a miss too. Any missing file or failed check is a
// miss, so the caller uploads again.
func launchFilesStaged(ctx context.Context, w *databricks.WorkspaceClient, dir string, items []uploadItem, uploadedAt int64) bool {
	group, groupCtx := errgroup.WithContext(ctx)
	newestOK := uploadedAt + launchClockSkew.Milliseconds()
	for _, item := range items {
		group.Go(func() error {
			info, err := w.Workspace.GetStatusByPath(groupCtx, path.Join(dir, item.name))
			if err != nil {
				return err
			}
			if info.Size != int64(len(item.data)) {
				return fmt.Errorf("%s is %d bytes in the workspace, %d locally", item.name, info.Size, len(item.data))
			}
			if info.ModifiedAt == 0 || info.ModifiedAt > newestOK {
				return fmt.Errorf("%s was modified in the workspace after the upload", item.name)
			}
			return nil
		})
	}
	return group.Wait() == nil
}

// ensureExperimentDirectory creates experimentDir if it is missing, matching the
// CLI's convention for its other artifact directories. Without this, a missing
// parent surfaces only as a server-side INTERNAL_ERROR after the run is wasted.
// An empty dir means the default (/Users/<user>/...), which always exists.
func ensureExperimentDirectory(ctx context.Context, w *databricks.WorkspaceClient, experimentDir string) error {
	if experimentDir == "" {
		return nil
	}

	info, err := w.Workspace.GetStatusByPath(ctx, experimentDir)
	if errors.Is(err, apierr.ErrNotFound) {
		return w.Workspace.MkdirsByPath(ctx, experimentDir)
	}
	if err != nil {
		return fmt.Errorf("failed to check experiment_directory %q: %w", experimentDir, err)
	}
	if info.ObjectType != workspace.ObjectTypeDirectory {
		return fmt.Errorf("experiment_directory %q is not a directory (object_type=%s)", experimentDir, info.ObjectType)
	}
	return nil
}

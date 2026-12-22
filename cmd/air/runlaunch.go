package aircmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"golang.org/x/sync/errgroup"
)

const userWorkspaceDirEnv = airio.UserWorkspaceDirEnv

func currentUserEmail(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return airio.CurrentUserEmail(ctx, w)
}

func userWorkspaceDir(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	return airio.UserWorkspaceDir(ctx, w)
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
	launchDir := launchDirFor(base, cfg)
	return base, launchDir, path.Join(launchDir, commandScriptName), nil
}

// workspaceDirOverride returns the configured workspace home, or "" when the home
// comes from the current user, which takes a Me call.
func workspaceDirOverride(ctx context.Context, w *databricks.WorkspaceClient) (string, error) {
	if override := env.Get(ctx, airio.UserWorkspaceDirEnv); override != "" {
		return override, nil
	}
	override, err := airio.ProfileValue(w.Config, "databricks_internal_user_workspace_dir")
	if err != nil {
		return "", fmt.Errorf("failed to read selected profile: %w", err)
	}
	return override, nil
}

// launchDirFor returns a new launch dir for cfg under base.
func launchDirFor(base string, cfg *runConfig) string {
	runName := ""
	if cfg.MLflowRunName != nil {
		runName = *cfg.MLflowRunName
	}
	return cliLaunchDir(base, cfg.ExperimentName, runName)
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

// launchIndexKey identifies a staged file set on a workspace: the host and a hash
// of the files' names and bytes. The home is not part of the key, because a
// relaunch must find the record before Me has named the user.
type launchIndexKey struct {
	Host    string
	Content string
}

// launchIndexRecord is what the index holds for one staged file set: the entry of
// each home that uploaded it, and the home of the latest upload. A speculative
// check starts on Last's dir before Me. Homes keeps each identity's dir, so
// identities that alternate on one machine do not discard each other's entries.
type launchIndexRecord struct {
	Last  string                      `json:"last"`
	Homes map[string]launchIndexEntry `json:"homes"`
}

// launchIndexEntry is one home's launch dir and when its upload finished.
type launchIndexEntry struct {
	Dir        string `json:"dir"`
	UploadedAt int64  `json:"uploaded_at"` // Unix milliseconds, local clock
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

// launchChecks runs the checks for one launch dir in the background: a probe of
// whether it already holds the files (only when probe is set), the dry-run
// validation of its command path, and the workspace ID for the run link. They are
// reads and a stateless dry run, so they may run before Me confirms the user name
// that produced the dir. abort discards them, and waits for their requests to stop.
type launchChecks struct {
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	probeDone    chan struct{}
	validateDone chan struct{}
	idDone       chan struct{}

	isStaged    bool
	unavailable bool
	validateErr error
	workspaceID int64
}

func startLaunchChecks(ctx context.Context, w *databricks.WorkspaceClient, cfg *runConfig, items []uploadItem, dir string, uploadedAt int64, probe bool, token string) *launchChecks {
	checksCtx, cancel := context.WithCancel(ctx)
	c := &launchChecks{
		cancel:       cancel,
		probeDone:    make(chan struct{}),
		validateDone: make(chan struct{}),
		idDone:       make(chan struct{}),
	}
	c.wg.Add(3)
	go func() {
		defer c.wg.Done()
		defer close(c.probeDone)
		if probe {
			c.isStaged = launchFilesStaged(checksCtx, w, dir, items, uploadedAt)
		}
	}()
	go func() {
		defer c.wg.Done()
		defer close(c.validateDone)
		c.unavailable, c.validateErr = preflightValidate(checksCtx, w, cfg, path.Join(dir, commandScriptName), submittedContainers(cfg, dir), token)
	}()
	go func() {
		defer c.wg.Done()
		defer close(c.idDone)
		c.workspaceID = workspaceIDForRunLink(checksCtx, w)
	}()
	return c
}

// staged waits for the probe and reports whether every file is already in place.
// It is false when no probe was started.
func (c *launchChecks) staged() bool {
	<-c.probeDone
	return c.isStaged
}

// validated waits for the dry run and the workspace ID. The unavailable result
// means the validation endpoint could not answer, which is fail-open.
func (c *launchChecks) validated() (unavailable bool, workspaceID int64, err error) {
	<-c.validateDone
	<-c.idDone
	return c.unavailable, c.workspaceID, c.validateErr
}

// abort cancels the checks and waits for them to stop. It is safe to call more
// than once, and on a nil receiver.
func (c *launchChecks) abort() {
	if c == nil {
		return
	}
	c.cancel()
	c.wg.Wait()
}

// experimentDirStatus is the get-status result for the experiment directory.
type experimentDirStatus struct {
	info *workspace.ObjectInfo
	err  error
}

// startExperimentDirectoryRead reads experimentDir in the background and returns a
// channel that receives the result once. An empty experimentDir reads nothing.
func startExperimentDirectoryRead(ctx context.Context, w *databricks.WorkspaceClient, experimentDir string) <-chan experimentDirStatus {
	status := make(chan experimentDirStatus, 1)
	if experimentDir == "" {
		status <- experimentDirStatus{}
		return status
	}
	go func() {
		info, err := w.Workspace.GetStatusByPath(ctx, experimentDir)
		status <- experimentDirStatus{info, err}
	}()
	return status
}

// ensureExperimentDirectory creates experimentDir if the read found it missing,
// matching the CLI's convention for its other artifact directories. Without this, a
// missing parent surfaces only as a server-side INTERNAL_ERROR after the run is
// wasted.
func ensureExperimentDirectory(ctx context.Context, w *databricks.WorkspaceClient, experimentDir string, status experimentDirStatus) error {
	if experimentDir == "" {
		return nil
	}
	if errors.Is(status.err, apierr.ErrNotFound) {
		return w.Workspace.MkdirsByPath(ctx, experimentDir)
	}
	if status.err != nil {
		return fmt.Errorf("failed to check experiment_directory %q: %w", experimentDir, status.err)
	}
	if status.info.ObjectType != workspace.ObjectTypeDirectory {
		return fmt.Errorf("experiment_directory %q is not a directory (object_type=%s)", experimentDir, status.info.ObjectType)
	}
	return nil
}

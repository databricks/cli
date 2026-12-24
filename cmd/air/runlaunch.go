package aircmd

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"sync"
	"uuid"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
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

// launchDirPattern matches the <run>_<unique> directory name cliLaunchDir creates.
var launchDirPattern = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`_[0-9a-f]{16}$`) })

// launchDirName returns the unique launch directory that holds commandPath's
// command script. Only this segment identifies a launch: the prefix can differ
// in form (/Users/... vs /Workspace/Users/...) between the submitted path and
// the one runs/get echoes.
func launchDirName(commandPath string) (string, bool) {
	dir, file := path.Split(commandPath)
	name := path.Base(dir)
	if file != commandScriptName || !launchDirPattern().MatchString(name) {
		return "", false
	}
	return name, true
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

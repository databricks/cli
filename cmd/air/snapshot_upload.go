package aircmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
)

// uploadSnapshot packages the code_source into a tarball and uploads it to the
// artifact store's .internal directory, returning the remote path to attach to the
// ai_runtime_task. Uploading reuses libs/filer for the workspace/volume write without
// depending on the bundle package (see uploadSnapshotTarball / snapshotUploadFiler).
func uploadSnapshot(ctx context.Context, w *databricks.WorkspaceClient, snap *snapshotSourceConfig, configPath, snapshotArtifactPath string) (snapshotResult, error) {
	repoPath, err := resolveRootPath(ctx, snap.RootPath, filepath.Dir(configPath))
	if err != nil {
		return snapshotResult{}, err
	}

	// Resolve how to package before touching the tarball: git_archive (pinned commit) vs
	// plain_tar (working tree). Both are content-addressed, so an unchanged input reuses
	// the already-uploaded tarball instead of re-packaging and re-uploading.
	plan, err := resolveSnapshotPlan(ctx, newGitRepo(repoPath), snap.Git, snap.IncludePaths)
	if err != nil {
		return snapshotResult{}, err
	}

	// remote_volume, when set, is a UC Volume path; snapshotUploadFiler routes
	// /Volumes destinations to a Files API filer.
	if snap.RemoteVolume != nil {
		snapshotArtifactPath = *snap.RemoteVolume
	}
	return uploadSnapshotTarball(ctx, w, repoPath, plan, snapshotArtifactPath)
}

// countSnapshotFiles runs the snapshot file selection without packaging or
// uploading, so --dry-run fails on the same selection errors as a submission.
func countSnapshotFiles(ctx context.Context, snap *snapshotSourceConfig, configPath string) (int, error) {
	repoPath, err := resolveRootPath(ctx, snap.RootPath, filepath.Dir(configPath))
	if err != nil {
		return 0, err
	}
	git := newGitRepo(repoPath)
	plan, err := resolveSnapshotPlan(ctx, git, snap.Git, snap.IncludePaths)
	if err != nil {
		return 0, err
	}
	if plan.mode == modeGitArchive {
		return git.countFilesAtCommit(ctx, plan.commitSHA, plan.subtreePrefix, plan.includePaths)
	}
	files, err := snapshotFiles(ctx, repoPath, plan.includePaths, plan.isGitRepo)
	return len(files), err
}

// snapshotTarName resolves the content-addressed upload filename for the snapshot and,
// for plain_tar, the working-tree file listing used to build both the key and the tarball
// (nil for git_archive, which lists nothing locally). The name is <dirName>_<key>.tar.gz,
// keyed on (commit, include_paths, root_path subtree) for git_archive and on the
// working-tree metadata fingerprint for plain_tar, so an identical input
// reuses the same remote object (see the skip in uploadSnapshotTarball).
func snapshotTarName(ctx context.Context, repoPath string, plan snapshotPlan) (string, []snapshotFile, error) {
	dirName := filepath.Base(repoPath)
	if plan.mode == modeGitArchive {
		key := computeSnapshotCacheKey(plan.commitSHA, plan.includePaths, plan.subtreePrefix)
		return fmt.Sprintf("%s_%s.tar.gz", dirName, key[:16]), nil, nil
	}
	files, err := snapshotFiles(ctx, repoPath, plan.includePaths, plan.isGitRepo)
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("%s_%s.tar.gz", dirName, computePlainTarKey(files)[:16]), files, nil
}

// packageSnapshot writes the snapshot to tarball per the resolved plan: `git archive`
// of the pinned commit for git_archive, else a plain tar of the pre-listed working-tree
// files (nil for git_archive).
func packageSnapshot(ctx context.Context, repoPath string, plan snapshotPlan, files []snapshotFile, tarball string) error {
	if plan.mode == modeGitArchive {
		return createGitArchiveSnapshot(ctx, newGitRepo(repoPath), plan.commitSHA, tarball, filepath.Base(repoPath), plan.includePaths, plan.subtreePrefix)
	}
	return createPlainTarball(ctx, repoPath, tarball, files)
}

// airArtifactInternalDir mirrors bundle/libraries.InternalDirName: CLI-uploaded
// artifacts live in a ".internal" subdirectory of the configured artifact path.
const airArtifactInternalDir = ".internal"

// uploadSnapshotTarball uploads the packaged snapshot to <artifactPath>/.internal and returns
// the remote code_source_path to attach to the ai_runtime_task. artifactPath is either
// the user's repo_snapshots directory or a configured UC Volume.
//
// The tarball name is content-addressed — by (commit, include_paths, root_path subtree)
// for git_archive and by the working-tree metadata fingerprint for plain_tar — so if
// the identical object already exists we skip packaging and upload entirely and reuse it.
func uploadSnapshotTarball(ctx context.Context, w *databricks.WorkspaceClient, repoPath string, plan snapshotPlan, artifactPath string) (snapshotResult, error) {
	result := snapshotResult{UsesGit: &plan.isGitRepo, PackagingMode: &plan.mode}
	f, uploadPath, err := snapshotUploadFiler(ctx, w, artifactPath)
	if err != nil {
		return result, err
	}

	tarName, files, err := snapshotTarName(ctx, repoPath, plan)
	if err != nil {
		return result, err
	}
	// code_source_path is content-addressed by tarName, so it is the same whether we
	// upload the bytes now or reuse an object already in the store.
	remote := path.Join(uploadPath, tarName)

	exists, err := snapshotExists(ctx, f, tarName)
	if err != nil {
		return result, err
	}
	if exists {
		log.Debugf(ctx, "snapshot upload skipped; reusing %s", remote)
		result.CodeSourcePath = remote
		result.PackagingDurationMs = new(int64(0))
		result.UploadDurationMs = new(int64(0))
		return result, nil
	}

	tmp, err := os.MkdirTemp("", "air-snapshot-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(tmp)

	tarball := filepath.Join(tmp, tarName)
	packagingStart := time.Now()
	err = packageSnapshot(ctx, repoPath, plan, files, tarball)
	result.PackagingDurationMs = new(time.Since(packagingStart).Milliseconds())
	if err != nil {
		return result, err
	}

	file, err := os.Open(tarball)
	if err != nil {
		return result, err
	}
	defer file.Close()
	// Size collection is best-effort and must not prevent a valid upload.
	if info, err := file.Stat(); err == nil {
		size := info.Size()
		result.SizeBytes = &size
	} else {
		log.Debugf(ctx, "failed to measure code snapshot: %v", err)
	}
	cmdio.LogProgress(ctx, fmt.Sprintf("Uploading %s...", tarName))
	uploadStart := time.Now()
	err = f.Write(ctx, tarName, file, filer.OverwriteIfExists, filer.CreateParentDirectories)
	result.UploadDurationMs = new(time.Since(uploadStart).Milliseconds())
	if err != nil {
		return result, fmt.Errorf("failed to upload snapshot %s: %w", tarName, err)
	}
	result.CodeSourcePath = remote
	return result, nil
}

// snapshotUploadFiler returns a filer rooted at <artifactPath>/.internal plus that
// upload path. It routes /Volumes paths to a Files API filer and everything else to a
// workspace files filer, matching bundle artifact-upload resolution without depending
// on the bundle package.
func snapshotUploadFiler(ctx context.Context, w *databricks.WorkspaceClient, artifactPath string) (filer.Filer, string, error) {
	if artifactPath == "" {
		return nil, "", errors.New("remote artifact path not configured")
	}
	uploadPath := path.Join(artifactPath, airArtifactInternalDir)
	// A bare workspace path (e.g. /Users/...) is served under /Workspace by the backend.
	if !strings.HasPrefix(uploadPath, "/Workspace") && !strings.HasPrefix(uploadPath, "/Volumes") {
		uploadPath = "/Workspace" + uploadPath
	}
	if strings.HasPrefix(artifactPath, "/Volumes/") {
		f, err := filer.NewFilesClient(ctx, w, uploadPath)
		return f, uploadPath, err
	}
	f, err := filer.NewWorkspaceFilesClient(w, uploadPath)
	return f, uploadPath, err
}

// snapshotExists reports whether name already exists in the artifact store, used to
// short-circuit a content-addressed upload (either mode). A not-found is a clean miss
// (false, nil); any other error is surfaced.
func snapshotExists(ctx context.Context, store filer.Filer, name string) (bool, error) {
	_, err := store.Stat(ctx, name)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("failed to check snapshot cache: %w", err)
}

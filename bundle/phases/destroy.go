package phases

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/cli/bundle/deploy/lock"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/workspace"
)

func remotePathExists(ctx context.Context, b *bundle.Bundle, workspacePath string) (bool, error) {
	w := b.WorkspaceClient(ctx)
	// The read has no side effects, so a transient failure is safe to replay instead of failing destroy.
	_, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (*workspace.ObjectInfo, error) {
		return w.Workspace.GetStatusByPath(ctx, workspacePath)
	})

	if aerr, ok := errors.AsType[*apierr.APIError](err); ok && aerr.StatusCode == http.StatusNotFound {
		log.Infof(ctx, "Path does not exist: %s", workspacePath)
		return false, nil
	}

	return err == nil, err
}

// deploymentExists reports whether root_path exists, and whether a deployment exists at all.
// When file_path, artifact_path and state_path are all outside root_path, a deploy never creates
// root_path; such a deployment exists while state_path holds a state file. A successful destroy
// deletes that file. One that lists no resources (left by a deploy that removed every resource, or
// by a destroy that stopped partway) is still a deployment: destroy then just cleans up. A local
// state alone does not count: it can be left
// over from another bundle that used this directory. When any of these paths is under root_path,
// a missing root_path was deleted, and a state left at an outside state_path (older CLIs did not
// remove it) is not acted on.
func deploymentExists(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) (rootExists, exists bool, err error) {
	rootExists, err = remotePathExists(ctx, b, b.Config.Workspace.RootPath)
	if err != nil || rootExists {
		return rootExists, rootExists, err
	}
	ws := b.Config.Workspace
	allOutsideRoot := isOutside(ws.RootPath, ws.StatePath) && isOutside(ws.RootPath, ws.FilePath) && isOutside(ws.RootPath, ws.ArtifactPath)
	exists = allOutsideRoot && stateDesc.HasRemoteState()
	return false, exists, nil
}

// statePathOutsideRoot reports whether state_path is outside root_path, so deleting
// root_path does not delete the remote state.
func statePathOutsideRoot(b *bundle.Bundle) bool {
	return isOutside(b.Config.Workspace.RootPath, b.Config.Workspace.StatePath)
}

// isOutside reports whether workspace path p is neither dir nor under it.
func isOutside(dir, p string) bool {
	dir = path.Clean(dir)
	p = path.Clean(p)
	return p != dir && !strings.HasPrefix(p, dir+"/")
}

// logPipelineDeleteApproval prints the pipeline deletions. If cascade_on_destroy is true, we will include
// a note that datasets will be deleted as well.
func logPipelineDeleteApproval(ctx context.Context, b *bundle.Bundle, actions []deployplan.Action, quiet bool) error {
	pipelineDeletes := filterGroup(actions, "pipelines", deployplan.Delete)

	var cascading, retaining []deployplan.Action
	for _, a := range pipelineDeletes {
		cascade, err := pipelineDeletionCascades(b, a)
		if err != nil {
			return err
		}
		if cascade {
			cascading = append(cascading, a)
		} else {
			retaining = append(retaining, a)
		}
	}

	for _, grp := range []struct {
		message string
		actions []deployplan.Action
	}{
		{deletePipelineWithCascadeMessage, cascading},
		{deletePipelineNoCascadeMessage, retaining},
	} {
		if len(grp.actions) == 0 || quiet {
			continue
		}
		cmdio.LogString(ctx, grp.message)
		for _, a := range grp.actions {
			cmdio.Log(ctx, a)
		}
		cmdio.LogString(ctx, "")
	}
	return nil
}

func approvalForDestroy(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, rootExists bool) (bool, error) {
	deleteActions := plan.GetActions()

	// Deletes that only clean up the state (already gone remotely, or no delete
	// operation) are not destructive, so they are not listed as deletions and need no
	// approval. In particular this makes prevent_destroy inert for state-only
	// resources: nothing is destroyed.
	// Except with another object at its recorded ID: the bundle's own may still exist under
	// another name, and prevent_destroy keeps destroy from forgetting it.
	err := checkForPreventDestroy(b, slices.DeleteFunc(slices.Clone(deleteActions), func(a deployplan.Action) bool { return a.IsStateOnly() && !a.OtherObject }))
	if err != nil {
		return false, err
	}
	deleteActions = slices.DeleteFunc(deleteActions, func(a deployplan.Action) bool { return a.IsStateOnly() })

	// With --auto-approve there is no prompt, so this listing is informational and -qq
	// suppresses it. Without --auto-approve we are about to ask for consent and the user
	// must see what they are consenting to, so it prints at any -q level. The approval
	// helpers below still run either way: they also validate (e.g. pipeline cascade
	// lookups can fail), so skipping them would skip that.
	quiet := b.AutoApprove && b.Quiet >= bundle.QuietAll

	if len(deleteActions) > 0 && !quiet {
		cmdio.LogString(ctx, "The following resources will be deleted:")
		for _, a := range deleteActions {
			if a.IsChildResource() {
				continue
			}
			cmdio.Log(ctx, a)
		}
		cmdio.LogString(ctx, "")
	}

	if !quiet {
		logApprovalGroups(ctx, deleteActions, destroyApprovalGroups(), true, deployplan.Delete)
	}
	// Called even when quiet: the cascade lookup can fail, and that error must surface.
	if err := logPipelineDeleteApproval(ctx, b, deleteActions, quiet); err != nil {
		return false, err
	}

	if !quiet && rootExists {
		cmdio.LogString(ctx, "All files and directories at the following location will be deleted: "+b.Config.Workspace.RootPath)
		cmdio.LogString(ctx, "")
	}

	if b.AutoApprove {
		return true, nil
	}

	return cmdio.AskYesOrNo(ctx, "Would you like to proceed?")
}

// logDestroySummary reports deletions, failures, and resources removed only from state.
// Called even on error, since partial deletions may have succeeded.
func logDestroySummary(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) {
	if len(plan.Plan) > 0 && logdiag.HasError(ctx) && !plan.HasAttempted() {
		return
	}

	if b.Quiet < bundle.QuietAll {
		// Count top-level resources only, matching the approval list above (which
		// skips children). Gone resources are excluded to match that list: they were
		// already deleted remotely, so applying their Delete only cleans up stale
		// state and is not a destruction to report. Ignored delete errors report state
		// removal; attempted operations that did not complete count as failed.
		counts := plan.CountAppliedTopLevelDeletes(&b.DeploymentBundle.DeployDurations)
		summary := fmt.Sprintf("Destroy: %d deleted", counts.Delete)
		if counts.Failed > 0 {
			summary += fmt.Sprintf(", %d failed", counts.Failed)
		}
		if counts.Unbound > 0 {
			summary += fmt.Sprintf(", %d removed from state", counts.Unbound)
		}
		cmdio.LogString(ctx, summary)
	}
}

func destroyCore(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, stateDesc *statemgmt.StateDesc, rootExists bool) {
	// Ensure the destroy summary is printed even on error, since partial deletions
	// may have succeeded.
	defer logDestroySummary(ctx, b, plan)
	// Not reported per resource: destroy names them up front for consent and then
	// reports only a count, so there is no per-resource output to report into.
	b.DeploymentBundle.Apply(ctx, b.WorkspaceClient(ctx), plan, b.Config.Workspace.CurrentUser.UserName, false)

	// Flush WAL to local state file before deleting remote files.
	// With state_path under root_path, a failed flush only warns: the resources are already
	// deleted and deleting root_path removes the remote state too, so cleanup proceeds.
	// With state_path outside root_path, the remote state is deleted separately below, so a
	// failed flush fails the destroy before that, keeping both states for a rerun.
	stateOutsideRoot := statePathOutsideRoot(b)
	if _, err := b.DeploymentBundle.StateDB.Finalize(ctx); err != nil {
		if stateOutsideRoot {
			logdiag.LogError(ctx, err)
		} else {
			diags := diag.WarningFromErr(err)
			if len(diags) > 0 {
				logdiag.LogDiag(ctx, diags[0])
			}
		}
	}

	if logdiag.HasError(ctx) {
		return
	}

	// The state files are this deployment's own; deleting them mirrors deleting the state under
	// root_path, so a later destroy finds no deployment and a deploy starts a new one. They go
	// before the deployment record below: with deployment history, the remote state carries the
	// history marker, and a marker left after its record is gone would block the next deploy. If
	// this fails, the remote state that is left keeps the destroy discoverable, so a rerun proceeds
	// and finishes the cleanup. If a step after it fails, a rerun still finds the deployment through
	// root_path when root_path exists. When root_path was never created, a rerun finds no
	// deployment, and an empty deployment history record can be left behind; it lists no resources
	// and blocks nothing.
	if stateOutsideRoot {
		if err := statemgmt.DeleteRemoteState(ctx, b, stateDesc); err != nil {
			logdiag.LogError(ctx, err)
			return
		}
	}

	if b.DeploymentBundle.StateDB.RecordsHistory() {
		// Complete version before deleting remote files; the deployment node is under statePath.
		completed, err := b.DeploymentBundle.StateDB.CompleteVersion(ctx, true)
		if err != nil {
			if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
				logdiag.LogError(ctx, err)
				return
			}
			log.Warnf(ctx, "Failed to complete deployment history version: %s", err)
		}
		// A completed destroy's resources are gone, so its deployment record is deleted too.
		if completed {
			deploymentID := b.DeploymentBundle.StateDB.DeploymentID
			w := b.WorkspaceClient(ctx)
			if err := deleteDeployment(ctx, w, deploymentID); err != nil {
				if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
					logdiag.LogError(ctx, fmt.Errorf("failed to delete deployment: %w", err))
					return
				}
				log.Warnf(ctx, "Could not delete deployment history: %s", err)
			}
		}
	}

	bundle.ApplyContext(ctx, b, files.Delete(rootExists))

	if logdiag.HasError(ctx) {
		return
	}

	// The deployment is gone, so remove all local state for this target: both engines' state files
	// and any terraform.tfstate.backup left by a committed migration. A destroy tears everything
	// down, so nothing here is worth keeping - in particular a coexisting terraform.tfstate is
	// always superseded (a direct state only wins engine resolution by a higher serial, i.e. it is
	// the newer, migrated-from version), so a later deploy has no reason to resurrect it. Remove the
	// terraform state (and its backup) before the direct state so a crash between them never leaves a
	// live terraform.tfstate with no direct state that the next deploy would pick up. Leaving any
	// local state behind would also let a later fresh deploy (e.g. from another machine with no local
	// state) mint a mismatched lineage. Log a removal failure but keep going; the destroy already
	// succeeded and its summary will be printed by the defer above.
	_, localTerraformPath := b.StateFilenameTerraform(ctx)
	_, localDirectPath := b.StateFilenameDirect(ctx)
	for _, path := range []string{localTerraformPath, localTerraformPath + ".backup", localDirectPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logdiag.LogError(ctx, err)
		}
	}

	// Destroy leaves empty scaffolding directories behind once their contents are
	// gone (e.g. .internal/ and sync-snapshots/ after the state and sync files are
	// removed), so prune them rather than littering empty directories. Pruning stays
	// within the target's state dir, so a sibling engine's state (terraform/) or
	// another target is untouched. Cosmetic cleanup: a failure here does not fail the
	// destroy.
	stateDir := b.GetLocalStateDir(ctx)
	if _, err := removeEmptyDirs(stateDir, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Debugf(ctx, "cannot prune empty state directories under %s: %v", stateDir, err)
	}
}

// maxStateDirDepth caps removeEmptyDirs recursion. The local state tree is only a
// few levels deep (bundle/<target>/{.internal,sync-snapshots,terraform}); the cap is
// a defensive guard against a pathologically deep tree, not a limit ever hit in
// practice.
const maxStateDirDepth = 100

// removeEmptyDirs removes every empty directory in the subtree rooted at dir,
// bottom-up, and reports whether dir itself was removed. Symlinked entries count as
// content and are never traversed, so a symlinked provider mirror is left intact.
// depth is the caller's recursion depth; recursion stops with an error once it passes
// maxStateDirDepth.
func removeEmptyDirs(dir string, depth int) (bool, error) {
	if depth > maxStateDirDepth {
		return false, fmt.Errorf("state directory nesting exceeds %d levels at %s", maxStateDirDepth, dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	empty := true
	for _, entry := range entries {
		if !entry.IsDir() {
			empty = false
			continue
		}
		removed, err := removeEmptyDirs(filepath.Join(dir, entry.Name()), depth+1)
		if err != nil {
			return false, err
		}
		if !removed {
			empty = false
		}
	}
	if !empty {
		return false, nil
	}
	if err := os.Remove(dir); err != nil {
		return false, err
	}
	return true, nil
}

// The destroy phase deletes artifacts and resources.
func Destroy(ctx context.Context, b *bundle.Bundle, stateDesc *statemgmt.StateDesc) {
	log.Info(ctx, "Phase: destroy")

	rootExists, ok, err := deploymentExists(ctx, b, stateDesc)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	if !ok {
		cmdio.LogProgress(ctx, "No active deployment found to destroy!")
		return
	}

	bundle.ApplyContext(ctx, b, lock.Acquire(lock.GoalDestroy))
	if logdiag.HasError(ctx) {
		return
	}

	// The state was read before the lock. A deploy that finished in between would have its new
	// resources dropped when the remote state is deleted, so check the state again under the lock.
	// (With state_path under root_path, deleting root_path drops them the same way; not covered yet.)
	if statePathOutsideRoot(b) {
		if err := statemgmt.CheckRemoteStateUnchanged(ctx, b, stateDesc); err != nil {
			bundle.ApplyContext(ctx, b, lock.Release(lock.GoalDestroy))
			logdiag.LogError(ctx, err)
			return
		}
	}

	// DMS recording of this destroy: the version is created after approval, so a canceled
	// destroy records nothing. Deferred before lock.Release to hold the lock; a no-op once
	// destroyCore has completed the version.
	defer func() {
		if b.DeploymentBundle.StateDB.RecordsHistory() {
			completed, err := b.DeploymentBundle.StateDB.CompleteVersion(ctx, !logdiag.HasError(ctx))
			if err != nil {
				if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
					logdiag.LogError(ctx, err)
				} else {
					log.Warnf(ctx, "Failed to complete deployment history version: %s", err)
				}
			} else if completed {
				deploymentID := b.DeploymentBundle.StateDB.DeploymentID
				w := b.WorkspaceClient(ctx)
				if err := deleteDeployment(ctx, w, deploymentID); err != nil {
					if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
						logdiag.LogError(ctx, fmt.Errorf("failed to delete deployment: %w", err))
					} else {
						log.Warnf(ctx, "Could not delete deployment history: %s", err)
					}
				}
			}
		}
		bundle.ApplyContext(ctx, b, lock.Release(lock.GoalDestroy))
	}()

	plan, err := b.DeploymentBundle.CalculatePlan(ctx, b.WorkspaceClient(ctx), nil, nil)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	hasApproval, err := approvalForDestroy(ctx, b, plan, rootExists)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	if hasApproval {
		// Approved. A destroy that migrated from terraform runs on the in-memory migrated (direct)
		// state, destroyCore removes the local state files (both engines'), and files.Delete
		// removes the remote one (destroyCore deletes it when state_path is outside root_path).
		// There is no separate remote push as in deploy's CommitMigration
		// - the resources are about to be deleted - and a destroy-only migration is not adoption
		// worth recording.
		migrating := b.MigratingToDirect
		if migrating {
			count := len(b.DeploymentBundle.StateDB.ExportState(ctx))
			suffix := "s"
			if count == 1 {
				suffix = ""
			}
			cmdio.LogString(ctx, fmt.Sprintf("Migrated %d resource%s to direct deployment engine.", count, suffix))

			// Persist the migrated base before UpgradeToWrite opens the WAL, mirroring deploy's
			// CommitMigration. Otherwise a destroy interrupted between UpgradeToWrite and Finalize
			// leaves an orphan WAL with no state file: the next run re-migrates (in memory) and
			// trips UpgradeToWrite's O_EXCL on that WAL. With the base on disk the next run instead
			// resolves to this committed direct state and its file-backed Open recovers the WAL.
			if err := b.DeploymentBundle.StateDB.Persist(); err != nil {
				logdiag.LogError(ctx, fmt.Errorf("persisting migrated direct state: %w", err))
				return
			}
		}

		// History follows the opened state, not configuration.
		if err := b.DeploymentBundle.StateDB.UpgradeToWrite(ctx); err != nil {
			logdiag.LogError(ctx, err)
			return
		}

		// Record the approved destroy; deployment history shadow errors only warn.
		if b.DeploymentBundle.StateDB.RecordsHistory() {
			if err := prepareDestroyHistory(ctx, b, plan); err != nil {
				if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
					logdiag.LogError(ctx, err)
					return
				}
				log.Warnf(ctx, "Could not record deployment history for this destroy: %s", err)
			}
		}
		destroyCore(ctx, b, plan, stateDesc, rootExists)
	} else {
		// A prepared terraform→direct migration lives only in memory (nothing durable was
		// written), so a declined destroy just drops it and leaves the terraform state on
		// disk untouched - nothing changes, and the next destroy migrates again.
		if b.MigratingToDirect {
			log.Warnf(ctx, "Migration not committed, keeping Terraform state")
		}
		cmdio.LogString(ctx, "Destroy canceled!")
	}
}

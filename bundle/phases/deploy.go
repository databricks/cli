package phases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/artifacts"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deploy"
	"github.com/databricks/cli/bundle/deploy/files"
	"github.com/databricks/cli/bundle/deploy/lock"
	"github.com/databricks/cli/bundle/deploy/metadata"
	"github.com/databricks/cli/bundle/deploy/snapshot"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/bundle/scripts"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

func approvalForDeploy(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) (bool, error) {
	actions := plan.GetActions()

	// Deletes that only clean up the state (already gone remotely, or no delete
	// operation) are not destructive and need no approval.
	actions = slices.DeleteFunc(actions, func(a deployplan.Action) bool { return a.IsStateOnly() })

	err := checkForPreventDestroy(b, actions)
	if err != nil {
		return false, err
	}

	total := logApprovalGroups(ctx, actions, deployApprovalGroups(), false, deployplan.Recreate, deployplan.Delete)
	if total == 0 {
		// No destructive actions in any tracked group: skip the prompt.
		return true, nil
	}

	if b.AutoApprove {
		return true, nil
	}

	if !cmdio.IsPromptSupported(ctx) {
		return false, errors.New("the deployment requires destructive actions, but the current console does not support prompting.\n" +
			DataLossWarning + "\n" +
			"To proceed, use --auto-approve after reviewing the plan above." + agent.AgentNotice())
	}

	cmdio.LogString(ctx, "")
	return cmdio.AskYesOrNo(ctx, "Would you like to proceed?")
}

func deployCore(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, outputHandler sync.OutputHandler) {
	var filesResult dresources.FilesSyncResult
	applyCtx, prepareErr := withFilesSync(ctx, b, plan, outputHandler, &filesResult)
	if prepareErr != nil {
		// Applies nothing, but still reaches Finalize below, which closes the WAL the deploy
		// opened for write.
		logdiag.LogError(ctx, prepareErr)
	} else {
		// Apply resources and capture post-apply state. Finalize flushes the WAL to disk and
		// returns the state; called even if Apply failed so partial progress is saved.
		b.DeploymentBundle.Apply(applyCtx, b.WorkspaceClient(ctx), plan, b.Config.Workspace.CurrentUser.UserName, reportPerResource(b))
	}
	// Without the node, files.Upload set the counts before the plan.
	if hasFilesNode(b) {
		b.FileCounts = filesResult.Counts
	}
	if !filesResult.Synced && errors.Is(filesResult.Err, fs.ErrPermission) {
		for _, d := range permissions.ReportPossiblePermissionDenied(ctx, b, b.Config.Workspace.FilePath) {
			logdiag.LogDiag(ctx, d)
		}
	}
	state, err := b.DeploymentBundle.StateDB.Finalize(ctx)
	// Capture the finalized state for deploy telemetry. It carries each
	// resource's state-size in bytes (from the WAL replay Finalize just
	// did), so telemetry needs no extra read or parse of the state file.
	b.Metrics.ResourceState = state
	if err != nil {
		logdiag.LogError(ctx, err)
	}
	// Record the synced files once they are, even when another resource failed, as a deploy
	// did when it uploaded them before the apply.
	// ApplySeqContext would stop at the earlier error. A StateUpdate that fails leaves the local
	// deployment.json as it was, so pushing it then changes nothing.
	if entry, ok := plan.Plan[deployplan.FilesKey]; ok && prepareErr == nil && hasFilesNode(b) && (filesResult.Synced || entry.Action == deployplan.Skip) {
		bundle.ApplyContext(ctx, b, deploy.StateUpdate())
		bundle.ApplyContext(ctx, b, deploy.StatePush())
	}
	// A first deploy starts without a state, so the command carries no lineage yet. Report
	// the one it saved, so this deploy can be joined with the deployment's later commands.
	statemgmt.ReportSavedLineage(ctx, b)

	// Even if deployment failed, there might be updates in states that we need to upload
	statemgmt.PushResourcesState(ctx, b)
	if logdiag.HasError(ctx) {
		return
	}

	bundle.ApplySeqContext(
		ctx, b,
		statemgmt.Load(state),
		metadata.Compute(state),
		metadata.Upload(),
	)
}

// withFilesSync attaches what the files node syncs with to the apply's context, when the plan
// has the node: the sync options, which the node's state can't hold, and where to store the
// sync's result.
func withFilesSync(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, outputHandler sync.OutputHandler, result *dresources.FilesSyncResult) (context.Context, error) {
	entry, ok := plan.Plan[deployplan.FilesKey]
	if !ok || entry.Action == deployplan.Delete {
		return ctx, nil
	}
	opts, err := files.GetSyncOptions(ctx, b)
	if err != nil {
		return nil, err
	}
	opts.OutputHandler = outputHandler
	cmdio.LogProgress(ctx, fmt.Sprintf("Uploading bundle files to %s...", opts.RemotePath))
	ctx = dresources.WithFilesSyncOptions(ctx, *opts)
	// The root permissions skipped a file_path that was missing before the sync created it, so
	// they are set right after the sync, before the resources that run its files. Under the root
	// path it takes the root's permissions instead. No other node runs meanwhile: they all wait
	// for the files node.
	ws := b.Config.Workspace
	if len(b.Config.Permissions) > 0 && !strings.HasPrefix(ws.FilePath, strings.TrimSuffix(ws.RootPath, "/")+"/") {
		_, err := b.WorkspaceClient(ctx).Workspace.GetStatusByPath(ctx, ws.FilePath)
		if err != nil && !apierr.IsMissing(err) {
			return nil, err
		}
		if apierr.IsMissing(err) {
			ctx = dresources.WithFilesSyncedHook(ctx, func(ctx context.Context) error {
				return permissions.ApplyWorkspaceRootPermissions().Apply(ctx, b).Error()
			})
		}
	}
	// A sync saves its snapshot only when it uploaded or deleted something, and the deploy writes
	// deployment.json once it synced, so a snapshot saved after deployment.json comes from a sync
	// outside a deploy, such as "bundle sync".
	snapshotAt, hasSnapshot, err := sync.SnapshotSavedAt(*opts)
	if err != nil {
		return nil, err
	}
	stateAt, hasState, err := deploy.LocalStateSavedAt(ctx, b)
	if err != nil {
		return nil, err
	}
	if hasSnapshot && hasState && snapshotAt.After(stateAt) {
		ctx = dresources.WithFilesSyncedSinceDeploy(ctx)
	}
	return dresources.WithFilesSyncResult(ctx, result), nil
}

// syncCurrentFilesInPlan points a saved plan's files node at the files as they are now, when
// they changed after the plan was made, so the deploy syncs them, and warns. A plan saved into
// the bundle's directory isn't such a change: the content hash leaves saved plans out (see
// files.PlanSync). It fails when the plan's sync no longer fits the bundle: the bundle stopped
// copying its files (immutable or source-linked), or moved them, while the plan's resources point
// at the old copy.
func syncCurrentFilesInPlan(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) error {
	planned, inPlan, err := plannedFiles(b, plan)
	if err != nil {
		return err
	}
	node, ok := b.Config.Resources.Files[resources.FilesResourceKey]
	if !ok {
		if inPlan {
			return errors.New("the plan syncs the bundle's files to workspace.file_path, but the bundle no longer copies them there; run \"bundle plan\" again and deploy the new plan")
		}
		return nil
	}
	if entry, ok := plan.Plan[deployplan.FilesKey]; ok && entry.Action == deployplan.Delete {
		return errors.New("the plan was made while the bundle did not copy its files to workspace.file_path, but now it does; run \"bundle plan\" again and deploy the new plan")
	}
	if inPlan && planned.RemotePath != node.RemotePath {
		return fmt.Errorf("the plan syncs the bundle's files to %s, but workspace.file_path is now %s; run \"bundle plan\" again and deploy the new plan", planned.RemotePath, node.RemotePath)
	}
	switch {
	case !inPlan:
		logdiag.LogDiag(ctx, diag.Warningf("the plan has no entry for the bundle's files, as a plan made by an earlier CLI version or while the bundle didn't copy them; deploying the current files")[0])
	case planned.ContentHash == node.ContentHash:
		return nil
	default:
		logdiag.LogDiag(ctx, diag.Warningf("the bundle's files changed since the plan was made; deploying the current files")[0])
	}

	return syncFilesInPlan(b, plan)
}

// syncFilesInPlan makes the plan's files node sync the files as files.PlanSync registered them:
// it adds the node when the plan lacks it, and turns a skip into an update.
func syncFilesInPlan(b *bundle.Bundle, plan *deployplan.Plan) error {
	node := b.Config.Resources.Files[resources.FilesResourceKey]
	value, err := json.Marshal(dresources.FilesState{RemotePath: node.RemotePath, ContentHash: node.ContentHash})
	if err != nil {
		return err
	}
	entry, ok := plan.Plan[deployplan.FilesKey]
	if !ok {
		entry = &deployplan.PlanEntry{Action: deployplan.Create}
		if _, inState := b.DeploymentBundle.StateDB.GetResourceEntry(deployplan.FilesKey); inState {
			entry.Action = deployplan.Update
		}
		plan.Plan[deployplan.FilesKey] = entry
	} else if entry.Action == deployplan.Skip {
		entry.Action = deployplan.Update
	}
	entry.NewState = &structvar.StructVarJSON{Value: value}
	return nil
}

// syncPendingFilesInPlan turns a skipped files node into an update when the local sync snapshot
// still has changes to sync. The content hash matches the deployed one then, yet the workspace
// may not: "bundle sync" uploaded other edits since the deploy, or the last sync failed partway.
// The update's incremental sync uploads only what the snapshot finds changed.
func syncPendingFilesInPlan(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, planFile os.FileInfo) error {
	entry, ok := plan.Plan[deployplan.FilesKey]
	if !ok || entry.Action != deployplan.Skip || !hasFilesNode(b) {
		return nil
	}
	opts, err := files.GetSyncOptions(ctx, b)
	if err != nil {
		return err
	}
	// The plan "bundle plan" writes changes as it is written; the deploy that reads it syncs it.
	pending, err := sync.HasPendingChanges(ctx, *opts, files.PlanFilePath(b, planFile))
	if err != nil || !pending {
		return err
	}
	return syncFilesInPlan(b, plan)
}

// plannedFiles returns the files state the plan's files node deploys, and whether the plan
// deploys one: a node it only drops from the state deploys none. A skipped node has no new state
// in the plan, since it keeps the one already deployed.
func plannedFiles(b *bundle.Bundle, plan *deployplan.Plan) (dresources.FilesState, bool, error) {
	var state dresources.FilesState
	entry, ok := plan.Plan[deployplan.FilesKey]
	if !ok || entry.Action == deployplan.Delete {
		// No entry: a plan made by an earlier CLI version, which uploaded the files outside the plan.
		return state, false, nil
	}
	var raw json.RawMessage
	if entry.NewState != nil {
		raw = entry.NewState.Value
	} else if saved, ok := b.DeploymentBundle.StateDB.GetResourceEntry(deployplan.FilesKey); ok {
		raw = saved.State
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &state); err != nil {
			return state, false, fmt.Errorf("cannot read %s in the plan: %w", deployplan.FilesKey, err)
		}
	}
	return state, true, nil
}

// foldersToCreate returns the folders a deploy with the files node creates before the apply:
// state_path, and root_path unless state_path is under it, since Mkdirs creates the parents. The
// deploy lock writes into state_path with its parents, so with the lock both exist already when
// state_path is under root_path.
func foldersToCreate(b *bundle.Bundle) []string {
	ws := b.Config.Workspace
	stateUnderRoot := strings.HasPrefix(ws.StatePath, strings.TrimSuffix(ws.RootPath, "/")+"/")
	switch {
	case stateUnderRoot && b.Config.Bundle.Deployment.Lock.IsEnabled():
		return nil
	case stateUnderRoot:
		return []string{ws.StatePath}
	default:
		return []string{ws.RootPath, ws.StatePath}
	}
}

// hasFilesNode reports whether files.PlanSync registered the node, so the apply syncs the files.
func hasFilesNode(b *bundle.Bundle) bool {
	_, ok := b.Config.Resources.Files[resources.FilesResourceKey]
	return ok
}

// reportPerResource reports whether the deploy should list resources individually
// (-q and -qq drop those lines).
func reportPerResource(b *bundle.Bundle) bool {
	return b.Quiet < bundle.QuietSummary
}

// logFileSummary reports what the file sync did. Separate from the resource summary
// because a deploy that only changes business logic (a .py or .sql file) leaves every
// resource unchanged, so without this line its summary is all zeros and looks like a
// no-op. Called on the failure paths too, where it reports what was synced before the
// failure: zero when the deploy failed or was declined before the apply synced the files,
// or when the sync itself failed.
func logFileSummary(ctx context.Context, b *bundle.Bundle) {
	if b.Quiet >= bundle.QuietAll {
		return
	}
	cmdio.LogString(ctx, fmt.Sprintf("Files: %d uploaded, %d deleted", b.FileCounts.Uploaded, b.FileCounts.Deleted))
}

// logDeploySummary prints the resource summary line. -qq drops it too. The counts reflect
// what Apply actually did (CountApplied), so the line is accurate on a partial failure too;
// per-resource applied lines are printed by the engine as it goes, not here.
func logDeploySummary(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) {
	if b.Quiet >= bundle.QuietAll {
		return
	}

	logFileSummary(ctx, b)

	if len(plan.Plan) > 0 && logdiag.HasError(ctx) && !plan.HasAttempted() {
		return
	}

	counts := plan.CountApplied(&b.DeploymentBundle.DeployDurations)
	summary := fmt.Sprintf("Resources: %d created, %d changed, %d deleted, %d unchanged", counts.Create, counts.Change, counts.Delete, counts.Unchanged)
	if counts.Failed > 0 {
		summary += fmt.Sprintf(", %d failed", counts.Failed)
	}
	if counts.Unbound > 0 {
		summary += fmt.Sprintf(", %d removed from state", counts.Unbound)
	}
	// Gate on the plan's own NotSelected (not b.Select) so the suffix survives a
	// deploy from a --plan file, where --select may have been applied only at plan
	// time. NotSelected is only ever set by FilterToSelected.
	if plan.NotSelected > 0 {
		summary += fmt.Sprintf(", %d not selected", plan.NotSelected)
	}
	cmdio.LogString(ctx, summary)
}

// uploadLibraries uploads libraries to the workspace.
// It also cleans up the artifacts directory and transforms wheel tasks.
// It is called by only "bundle deploy".
func uploadLibraries(ctx context.Context, b *bundle.Bundle, libs map[string][]libraries.LocationToUpdate) {
	bundle.ApplySeqContext(
		ctx, b,
		artifacts.CleanUp(),
		libraries.Upload(libs),
	)
}

// uploadPlanLibraries is uploadLibraries for a saved plan. When --select left resources
// out of the plan, it keeps the files already uploaded, which those resources still run.
func uploadPlanLibraries(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, libs map[string][]libraries.LocationToUpdate) {
	cleanUp := artifacts.CleanUp()
	if plan.NotSelected > 0 {
		cleanUp = artifacts.CleanUpKeepingFiles()
	}
	bundle.ApplySeqContext(ctx, b, cleanUp, libraries.Upload(libs))
}

// The deploy phase deploys artifacts and resources.
// If readPlanPath is provided, the plan is loaded from that file instead of being calculated.
func Deploy(ctx context.Context, b *bundle.Bundle, outputHandler sync.OutputHandler, libs map[string][]libraries.LocationToUpdate, plan *deployplan.Plan, dmsDeployment *bundledeployments.Deployment) {
	log.Info(ctx, "Phase: deploy")

	// Core mutators that CRUD resources and modify deployment state. These
	// mutators need informed consent if they are potentially destructive. The
	// predeploy script ran in ProcessBundleRet, ahead of this phase.
	bundle.ApplyContext(ctx, b, lock.Acquire(lock.GoalDeploy))
	if logdiag.HasError(ctx) {
		// lock is not acquired here
		return
	}

	// lock is acquired here
	//
	// The version is created only after approval; CompleteVersion is deferred before
	// lock.Release and no-ops until then.
	defer func() {
		if b.DeploymentBundle.StateDB.RecordsHistory() {
			if _, err := b.DeploymentBundle.StateDB.CompleteVersion(ctx, !logdiag.HasError(ctx)); err != nil {
				if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
					logdiag.LogError(ctx, err)
				} else {
					log.Warnf(ctx, "Failed to complete deployment history version: %s", err)
				}
			}
		}
		bundle.ApplyContext(ctx, b, lock.Release(lock.GoalDeploy))
	}()

	if !b.HasRemoteDeploymentState && b.Quiet < bundle.QuietSummary {
		cmdio.LogString(ctx, fmt.Sprintf("Bundle %q path: %s", b.Config.Bundle.Name, b.Config.Workspace.RootPath))
	}

	immutable := b.IsImmutableFolder()

	if !immutable {
		if plan != nil {
			// Applying a saved plan: upload the local artifact files the plan was
			// computed against. PlanLocalLibraryPaths expands any library globs that
			// haven't been processed yet, computes patched paths for dynamic_version
			// wheels from the cache left by "bundle plan", and adds or reports any
			// other file the plan's resources reference.
			planLocalPaths, err := libraries.PlanLocalLibraryPaths(ctx, b, plan)
			if err != nil {
				logdiag.LogError(ctx, err)
				return
			}
			planLibs := make(map[string][]libraries.LocationToUpdate, len(planLocalPaths))
			for _, p := range planLocalPaths {
				planLibs[p] = nil
			}
			uploadPlanLibraries(ctx, b, plan, planLibs)
		} else {
			uploadLibraries(ctx, b, libs)
		}
		if logdiag.HasError(ctx) {
			return
		}

		// The apply syncs the files: register the node that does it. A --plan file needs no
		// planFile here: deployplan rejects a plan without the current plan_version, its first
		// field, so the file holds a plan, which the content hash leaves out.
		bundle.ApplyContext(ctx, b, files.PlanSync(nil))
		if logdiag.HasError(ctx) {
			return
		}
		b.DeploymentBundle.StateDB.SetFilesNodeMarker(hasFilesNode(b))
		// Without the node (source-linked deployments, which copy no files, and deployments
		// whose state the service holds), the files are uploaded before the plan, as before the
		// node existed. files.Upload logs the source-linked notice itself.
		if !hasFilesNode(b) {
			bundle.ApplySeqContext(ctx, b, files.Upload(outputHandler))
			if logdiag.HasError(ctx) {
				return
			}
		}
		// The content hash leaves out a notebook it can't read, which the sync and
		// deployment.json refuse. Fail before the apply changes any resource, as the upload
		// before it did.
		for i := range b.Files {
			if _, err := b.Files[i].IsNotebook(); err != nil {
				logdiag.LogError(ctx, err)
				return
			}
		}
	}

	if plan != nil {
		if err := syncCurrentFilesInPlan(ctx, b, plan); err != nil {
			logdiag.LogError(ctx, err)
			return
		}
		// nil: the deploy syncs the plan file like any other file, which a pending change to
		// it should then sync too.
		if err := syncPendingFilesInPlan(ctx, b, plan, nil); err != nil {
			logdiag.LogError(ctx, err)
			return
		}
	}

	// From here on report the files however the rest of the deploy turns out: the apply
	// syncs them, and its counts are zero until it does. After deployCore, Deploy reports
	// them between the per-resource lines and the resource summary and sets this flag, even
	// on failure. The defer covers earlier returns without repeating this report at each one.
	filesReported := false
	defer func() {
		if !filesReported {
			logFileSummary(ctx, b)
		}
	}()

	// deployment.json lists the synced files, and a fresh checkout rebuilds its sync snapshot from
	// it, so with a files node it is written only once the apply synced them (see deployCore).
	if !hasFilesNode(b) {
		bundle.ApplySeqContext(ctx, b, deploy.StateUpdate(), deploy.StatePush())
	} else {
		// The deployment history and the root permissions below need the folders that the push
		// of deployment.json, and the upload of the files under the root, created before the
		// apply.
		for _, dir := range foldersToCreate(b) {
			if err := b.WorkspaceClient(ctx).Workspace.MkdirsByPath(ctx, dir); err != nil {
				logdiag.LogError(ctx, err)
				return
			}
		}
	}
	bundle.ApplySeqContext(
		ctx, b,
		permissions.ApplyWorkspaceRootPermissions(),
		trackUsedComputeMutator(),
		deploy.ResourcePathMkdir(),
	)

	if logdiag.HasError(ctx) {
		return
	}

	if immutable {
		// Only discard previously staged zips when building a fresh plan. When applying
		// a pre-existing plan (plan != nil), its zip_path points at a file staged when
		// the plan was produced, so leave the snapshots folder intact.
		bundle.ApplyContext(ctx, b, snapshot.PlanUpload(snapshot.PlanUploadOptions{Clean: plan == nil}))
		if logdiag.HasError(ctx) {
			return
		}
	}

	planFromFile := plan != nil

	if plan == nil {
		// State is already open for read by process.go (or by Migrate)
		plan = RunPlan(ctx, b, nil)
	}

	// Stop before opening the WAL for write if planning failed. UpgradeToWrite
	// writes a WAL header that only deployCore's Finalize commits or discards;
	// returning past it without finalizing leaves a header-only WAL behind.
	if logdiag.HasError(ctx) {
		return
	}

	haveApproval, err := approvalForDeploy(ctx, b, plan)
	if !haveApproval {
		// No version was created, so the deferred CompleteVersion is a no-op and the version
		// number is left for the next deploy. Both the user declining and a console that
		// cannot prompt land here.
		//
		// A prepared terraform→direct migration lives only in memory (Migrate wrote nothing
		// durable and CommitMigration below never ran), so a declined deploy just drops it and
		// leaves the terraform state on disk untouched - nothing changes, and the next deploy
		// migrates again.
		if b.MigratingToDirect {
			log.Warnf(ctx, "Migration not committed, keeping Terraform state")
		}
		if err != nil {
			logdiag.LogError(ctx, err)
			return
		}
		cmdio.LogString(ctx, "Deployment canceled!")
		return
	}

	// Approved. Commit a prepared terraform→direct migration now, before the deploy applies
	// anything: this is the migration's point of no return - it pushes the converted state at
	// serial tf+1 and retires the terraform state, so from here the bundle is on direct. The
	// deploy below then advances the state to tf+2. Committing here rather than after the deploy
	// keeps the model clean (once approved, we are on direct) at the cost of one window: a deploy
	// that then fails has still migrated. A failed migration errored out before this point (the
	// terraform engine is gone, so there is nothing to fall back to), so reaching here with
	// MigratingToDirect set means the in-memory migration is ready to commit.
	if b.MigratingToDirect {
		statemgmt.CommitMigration(ctx, b)
		if logdiag.HasError(ctx) {
			return
		}
	}

	// Upgrade from read (opened by process.go, or by Migrate) to write mode. After approval
	// and the migration commit above, so a declined deploy never opens a WAL it must discard,
	// and the migration's tf+1 push lands before this advances the WAL header to tf+2.
	if err := b.DeploymentBundle.StateDB.UpgradeToWrite(); err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	if planFromFile {
		// Initialize DeploymentBundle for applying the loaded plan
		err := b.DeploymentBundle.InitForApply(ctx, b.WorkspaceClient(ctx), plan)
		if err != nil {
			logdiag.LogError(ctx, err)
			return
		}
	}

	// InitForApply receives ctx and could log a diagnostic without returning an error, so
	// re-check before deploying.
	if logdiag.HasError(ctx) {
		return
	}

	// Create the deployment now that the plan is approved, so a declined deploy leaves none behind.
	// A first deploy's id did not exist at plan time - the version and any existing id were stamped
	// then - so stamp the one just created into the plan the apply reads.
	if b.DeploymentBundle.StateDB.RecordsHistory() {
		if err := prepareDeploymentHistory(ctx, b, plan, dmsDeployment); err != nil {
			if b.DeploymentBundle.StateDB.IsDeploymentMetadataService() {
				logdiag.LogError(ctx, err)
				return
			}
			log.Warnf(ctx, "Could not enable deployment history for this deploy: %s", err)
		}
	}

	deployCore(ctx, b, plan, outputHandler)

	// Report what was deployed, mirroring "bundle plan". Printed before the postdeploy
	// script so the deploy's own report is not interleaved with post-deploy output. The
	// counts come from CountApplied, so partial resource or state-persistence failures
	// still report the resources that were applied.
	filesReported = true
	logDeploySummary(ctx, b, plan)

	if logdiag.HasError(ctx) {
		return
	}

	bundle.ApplyContext(ctx, b, scripts.Execute(config.ScriptPostDeploy))
}

// RunPlan computes the deploy's plan. planFile is the plan "bundle plan" writes, if it is a file,
// which its check for files still to sync leaves out (see files.PlanSync).
func RunPlan(ctx context.Context, b *bundle.Bundle, planFile os.FileInfo) *deployplan.Plan {
	plan, err := b.DeploymentBundle.CalculatePlan(ctx, b.WorkspaceClient(ctx), &b.Config)
	if err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	if len(b.Select) > 0 {
		if err := plan.FilterToSelected(ctx, b.Select); err != nil {
			logdiag.LogError(ctx, err)
			return nil
		}
	}
	if err := syncPendingFilesInPlan(ctx, b, plan, planFile); err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	return plan
}

// If there are more than 1 thousand of a resource type, do not
// include more resources.
// Since we have a timeout of 3 seconds, we cap the maximum number of IDs
// we send in a single request to have reliable telemetry.
const ResourceIdLimit = 1000

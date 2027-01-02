package phases

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/databricks/cli/bundle/direct"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/libraries"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/bundle/scripts"
	"github.com/databricks/cli/bundle/statemgmt"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/sync"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
)

func approvalForDeploy(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) (bool, error) {
	actions := plan.GetActions()
	// Validate the planner's opt-in before state-only filtering or automatic approval.
	for _, action := range actions {
		if plan.Plan[action.ResourceKey].Import && !dresources.GetResourceConfig(config.GetResourceTypeFromKey(action.ResourceKey)).ImportOnPlan {
			return false, fmt.Errorf("cannot adopt %s: resource type does not support adoption", action.ResourceKey)
		}
	}

	// Deletes that only clean up the state (already gone remotely, or no delete
	// operation) are not destructive and need no approval.
	actions = slices.DeleteFunc(actions, func(a deployplan.Action) bool { return a.IsStateOnly() })

	err := checkForPreventDestroy(b, actions)
	if err != nil {
		return false, err
	}

	total := logApprovalGroups(ctx, actions, deployApprovalGroups(), false, deployplan.Recreate, deployplan.Delete)
	warning := ""
	var approvalReasons []string
	if total > 0 {
		warning = DataLossWarning + "\n"
		approvalReasons = append(approvalReasons, "destructive actions")
	}
	adoptingGrants := false
	for _, action := range actions {
		entry := plan.Plan[action.ResourceKey]
		if !entry.Import || !strings.HasSuffix(action.ResourceKey, ".grants") {
			continue
		}
		revocations, err := dresources.GrantsRevocations(entry)
		if err != nil {
			return false, fmt.Errorf("checking adoption of %s: %w", action.ResourceKey, err)
		}
		if len(revocations) == 0 {
			continue
		}
		if !adoptingGrants {
			cmdio.LogString(ctx, adoptGrantsMessage)
			approvalReasons = append(approvalReasons, "revoking existing grants")
			adoptingGrants = true
		}
		cmdio.Log(ctx, action)
		for _, revocation := range revocations {
			for _, privilege := range revocation.Privileges {
				cmdio.LogString(ctx, fmt.Sprintf("    revoke %s from %s", privilege, revocation.Principal))
			}
		}
		total++
	}
	if total == 0 {
		// No destructive actions or grants revocations: skip the prompt.
		return true, nil
	}

	if b.AutoApprove {
		return true, nil
	}

	if !cmdio.IsPromptSupported(ctx) {
		return false, errors.New("the deployment requires " + strings.Join(approvalReasons, " and ") + ", but the current console does not support prompting.\n" +
			warning +
			"To proceed, use --auto-approve after reviewing the plan above." + agent.AgentNotice())
	}

	cmdio.LogString(ctx, "")
	return cmdio.AskYesOrNo(ctx, "Would you like to proceed?")
}

func deployCore(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, applied []resources.Permission, missing map[string]string) {
	// Apply resources and capture post-apply state. Finalize flushes the WAL to disk and
	// returns the state; called even if Apply failed so partial progress is saved.
	b.DeploymentBundle.Apply(ctx, b.WorkspaceClient(ctx), plan, b.Config.Workspace.CurrentUser.UserName, reportPerResource(b))
	state, data, err := b.DeploymentBundle.StateDB.FinalizeWithData(ctx)
	// Capture the finalized state for deploy telemetry. It carries each
	// resource's state-size in bytes (from the WAL replay Finalize just
	// did), so telemetry needs no extra read or parse of the state file.
	b.Metrics.ResourceState = state
	if err != nil {
		logdiag.LogError(ctx, err)
	}
	// A first deploy starts without a state, so the command carries no lineage yet. Report
	// the one it saved, so this deploy can be joined with the deployment's later commands.
	statemgmt.ReportSavedLineage(ctx, b)

	// Even if deployment failed, there might be updates in states that we need to upload
	statemgmt.PushResourcesState(ctx, b)
	if err == nil {
		// The pre-apply grant left the principals it found missing out of the folder ACL.
		// A deploy that leaves one out of the plan cannot grant it: its state entry still
		// holds the ID of the principal that was gone, and granting it again would fail
		// the deploy. A deploy that recreated the principal holds a new ID, so its grant
		// belongs in the post-deployment ACL.
		resolved, _ := direct.ResolveServicePrincipalPermissionsFromData(data, direct.WithoutMissingPrincipals(b.Config.Permissions, missing, data))
		if !slices.Equal(applied, resolved) {
			if grantErr := permissions.SetWorkspaceRootPermissions(ctx, b, resolved); grantErr != nil {
				logdiag.LogError(ctx, fmt.Errorf("cannot grant the bundle folder to service principals defined in this bundle: %w", grantErr))
			}
		}
	}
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

// reportPerResource reports whether the deploy should list resources individually
// (-q and -qq drop those lines).
func reportPerResource(b *bundle.Bundle) bool {
	return b.Quiet < bundle.QuietSummary
}

// logFileSummary reports what the file sync did. Separate from the resource summary
// because a deploy that only changes business logic (a .py or .sql file) leaves every
// resource unchanged, so without this line its summary is all zeros and looks like a
// no-op. Called on the failure paths too: the files were uploaded before whatever
// failed afterwards, so the count is accurate even then.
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
// It also cleans up the artifacts directory and transforms wheel tasks. Before the
// cleanup, which deletes the files the deployed resources still run, it checks that
// every file exists and that no two different files share a name: a predeploy script
// can change the files after the build checked them.
// It is called by only "bundle deploy".
func uploadLibraries(ctx context.Context, b *bundle.Bundle, libs map[string][]libraries.LocationToUpdate) {
	bundle.ApplySeqContext(
		ctx, b,
		libraries.CheckSources(libs),
		libraries.CheckSameNameUploads(libs),
		artifacts.CleanUp(),
		libraries.Upload(libs),
	)
}

// uploadPlanLibraries is uploadLibraries for a saved plan. When --select left resources
// out of the plan, it keeps the files already uploaded, which those resources still run.
// The files can have changed or gone since "bundle plan" checked them, so they are checked again.
func uploadPlanLibraries(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, libs map[string][]libraries.LocationToUpdate) {
	cleanUp := artifacts.CleanUp()
	if plan.NotSelected > 0 {
		cleanUp = artifacts.CleanUpKeepingFiles()
	}
	bundle.ApplySeqContext(ctx, b, libraries.CheckSources(libs), libraries.CheckSameNameUploads(libs), cleanUp, libraries.Upload(libs))
}

// The deploy phase deploys artifacts and resources.
// If readPlanPath is provided, the plan is loaded from that file instead of being calculated.
func Deploy(ctx context.Context, b *bundle.Bundle, outputHandler sync.OutputHandler, libs map[string][]libraries.LocationToUpdate, plan *deployplan.Plan, dmsDeployment *bundledeployments.Deployment) {
	if err := direct.ValidateServicePrincipalPermissionReferences(&b.Config); err != nil {
		logdiag.LogError(ctx, err)
		return
	}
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

		bundle.ApplySeqContext(ctx, b, files.Upload(outputHandler))
		if logdiag.HasError(ctx) {
			return
		}
	}

	// From here on the files are uploaded, so report them however the rest of the
	// deploy turns out. After deployCore, Deploy reports them between the per-resource
	// lines and the resource summary and sets this flag, even on failure. The defer
	// covers earlier returns without repeating this report at each one.
	filesReported := false
	defer func() {
		if !filesReported {
			logFileSummary(ctx, b)
		}
	}()

	stateUpdate := deploy.StateUpdate()
	if plan != nil {
		stateUpdate = deploy.StateUpdateForSavedPlan()
	}

	applied, _ := b.DeploymentBundle.ResolveServicePrincipalPermissions(b.Config.Permissions)
	missing := map[string]string{}
	bundle.ApplySeqContext(
		ctx, b,
		stateUpdate,
		deploy.StatePush(),
		permissions.ApplyWorkspaceRootPermissionsWithFallback(&applied, missing),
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
		plan = RunPlan(ctx, b)
	}

	// Stop before opening the WAL for write if planning failed. UpgradeToWrite
	// writes a WAL header that only deployCore's Finalize commits or discards;
	// returning past it without finalizing leaves a header-only WAL behind.
	if logdiag.HasError(ctx) {
		return
	}

	// For a plan computed above, this covers a remote edit made after PreDeployChecks
	// read the etags. A saved plan already passed this check when it was loaded.
	if !planFromFile {
		bundle.ApplyContext(ctx, b, deploy.CheckPlanModifiedRemotely(plan))
		if logdiag.HasError(ctx) {
			return
		}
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

	// Persist the feature fence remotely before history can record pending adoption state.
	// Finalize drops it again when the deploy leaves no pending observation. A matching
	// adoption only records state, so it needs no fence up front.
	for _, action := range plan.GetActions() {
		entry := plan.Plan[action.ResourceKey]
		if !entry.Import || entry.StateOnly || !b.DeploymentBundle.StateDB.RecordsHistory() {
			continue
		}
		b.DeploymentBundle.StateDB.EnableAdoptionProvenance()
		if err := b.DeploymentBundle.StateDB.Persist(); err != nil {
			logdiag.LogError(ctx, fmt.Errorf("persisting adoption provenance: %w", err))
			return
		}
		statemgmt.PushResourcesState(ctx, b)
		if logdiag.HasError(ctx) {
			return
		}
		break
	}

	// Upgrade from read (opened by process.go, or by Migrate) to write mode. After approval
	// and the migration commit above, so a declined deploy never opens a WAL it must discard,
	// and the migration's tf+1 push lands before this advances the WAL header to tf+2.
	if err := b.DeploymentBundle.StateDB.UpgradeToWrite(ctx); err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	if planFromFile {
		// Initialize DeploymentBundle for applying the loaded plan
		err := b.DeploymentBundle.InitForApply(ctx, b.WorkspaceClient(ctx), plan, &b.Config)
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
			// The plan carries the version this deploy meant to create, but this deploy could not
			// confirm the service holds it as this deploy's version, so the resources must not
			// point at it.
			if err := b.DeploymentBundle.DropDeploymentVersionStamp(); err != nil {
				logdiag.LogError(ctx, err)
				return
			}
		}
	}

	deployCore(ctx, b, plan, applied, missing)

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

func RunPlan(ctx context.Context, b *bundle.Bundle) *deployplan.Plan {
	plan, err := b.DeploymentBundle.CalculatePlan(ctx, b.WorkspaceClient(ctx), &b.Config, b.Select)
	if err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	if err := plan.CheckReferencesToDeleted(); err != nil {
		logdiag.LogError(ctx, err)
		return nil
	}
	CheckServicePrincipalAccountID(ctx, b, plan)
	if logdiag.HasError(ctx) {
		return nil
	}
	if len(b.Select) > 0 {
		if err := b.DeploymentBundle.CheckRenamesMoveOnlySelected(b.WorkspaceClient(ctx), plan, false); err != nil {
			logdiag.LogError(ctx, err)
			return nil
		}
	}
	return plan
}

// If there are more than 1 thousand of a resource type, do not
// include more resources.
// Since we have a timeout of 3 seconds, we cap the maximum number of IDs
// we send in a single request to have reliable telemetry.
const ResourceIdLimit = 1000

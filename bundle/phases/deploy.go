package phases

import (
	"context"
	"errors"
	"fmt"
	"slices"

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

func deployCore(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan, ready []resources.Permission, previous map[string]string) {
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

	// Even if deployment failed, there might be updates in states that we need to upload
	statemgmt.PushResourcesState(ctx, b)
	if err == nil && len(previous) > 0 {
		var resolved []resources.Permission
		for _, p := range b.Config.Permissions {
			oldID, isReference := previous[p.ServicePrincipalName]
			if !isReference {
				resolved = append(resolved, p)
				continue
			}
			current, missing := direct.ResolveServicePrincipalPermissionsFromData(data, []resources.Permission{p})
			if len(missing) == 0 {
				resolved = append(resolved, current...)
				continue
			}
			// Keep previously granted access if a recreation fails before producing new state.
			if oldID != "" {
				p.ServicePrincipalName = oldID
				resolved = append(resolved, p)
			}
			path, _ := resources.ServicePrincipalApplicationIDReference(missing[0].ServicePrincipalName)
			logdiag.LogError(ctx, fmt.Errorf("granting top-level permissions to service principals created by this deploy: cannot resolve resources.service_principals.%s from state", path[2].Key()))
		}
		if !slices.Equal(ready, resolved) {
			if grantErr := permissions.SetWorkspaceRootPermissions(ctx, b, resolved); grantErr != nil {
				logdiag.LogError(ctx, fmt.Errorf("granting top-level permissions to service principals created by this deploy: %w", grantErr))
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

// logDeploySummary prints the resource summary line. -qq drops it too. The direct engine
// prints each per-resource applied line itself as it goes, so there are none to report here.
func logDeploySummary(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) {
	if b.Quiet >= bundle.QuietAll {
		return
	}

	logFileSummary(ctx, b)

	counts := plan.CountActions()
	summary := fmt.Sprintf("Resources: %d created, %d changed, %d deleted, %d unchanged", counts.Create, counts.Change, counts.Delete, counts.Unchanged)
	// Gate on the plan's own NotSelected (not b.Select) so the suffix survives a
	// deploy from a --plan file, where --select was applied at plan time and
	// b.Select is empty here. NotSelected is only ever set by FilterToSelected.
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

		bundle.ApplySeqContext(ctx, b, files.Upload(outputHandler))
		if logdiag.HasError(ctx) {
			return
		}
	}

	// From here on the files are uploaded, so report them however the rest of the
	// deploy turns out. Deferred rather than repeated at each of the returns below, so
	// that a new early return cannot silently drop it. On success logDeploySummary
	// prints this line itself, between the per-resource lines and the resource summary,
	// and sets the flag so the defer does not print it twice.
	filesReported := false
	defer func() {
		if !filesReported {
			logFileSummary(ctx, b)
		}
	}()

	bundle.ApplySeqContext(ctx, b, deploy.StateUpdate(), deploy.StatePush())
	if logdiag.HasError(ctx) {
		return
	}
	ready, _ := b.DeploymentBundle.ResolveServicePrincipalPermissions(b.Config.Permissions)
	previous := make(map[string]string)
	for _, p := range b.Config.Permissions {
		if _, ok := resources.ServicePrincipalApplicationIDReference(p.ServicePrincipalName); ok {
			resolved, _ := b.DeploymentBundle.ResolveServicePrincipalPermissions([]resources.Permission{p})
			previous[p.ServicePrincipalName] = ""
			if len(resolved) > 0 {
				previous[p.ServicePrincipalName] = resolved[0].ServicePrincipalName
			}
		}
	}
	bundle.ApplySeqContext(
		ctx, b,
		permissions.ApplyWorkspaceRootPermissionsWith(ready),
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

	deployCore(ctx, b, plan, ready, previous)

	if logdiag.HasError(ctx) {
		return
	}

	// Report what was deployed, mirroring "bundle plan". Printed before the
	// postdeploy script so the deploy's own report is not interleaved with
	// post-deploy output: the script's lines and the migration's below both follow
	// it, and neither reads as belonging to the deploy. The resources were applied
	// above, so the counts are accurate however the script turns out, and its error
	// still propagates. Earlier failures report the files only, since the plan
	// counts would then describe what was intended rather than what was applied.
	filesReported = true
	logDeploySummary(ctx, b, plan)

	bundle.ApplyContext(ctx, b, scripts.Execute(config.ScriptPostDeploy))
}

func RunPlan(ctx context.Context, b *bundle.Bundle) *deployplan.Plan {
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
	return plan
}

// If there are more than 1 thousand of a resource type, do not
// include more resources.
// Since we have a timeout of 3 seconds, we cap the maximum number of IDs
// we send in a single request to have reliable telemetry.
const ResourceIdLimit = 1000

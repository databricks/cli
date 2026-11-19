package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// Apply deploys every node in plan, respecting dependency order. When reportApplied
// is set, each resource is reported as soon as it is applied, so a long deploy shows
// what it has done and a failing one still reports the resources it did apply. Nodes
// run in parallel, so the lines come out in completion order, which varies per run.
//
// currentUser is the deploying principal's user name (workspace.current_user.userName). Create
// recovery compares it with the creator of a Unity Catalog resource found after a failed create
// request, so that a resource another user created under the same name is not taken over.
func (b *DeploymentBundle) Apply(ctx context.Context, client *databricks.WorkspaceClient, plan *deployplan.Plan, currentUser string, reportApplied bool) {
	if plan == nil {
		panic("Planning is not done")
	}
	ctx = dresources.WithCurrentUser(ctx, currentUser)

	// Read before the early return below so a malformed value is reported even when there is
	// nothing to deploy.
	maxWait, err := resourceMaxWait(ctx)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	if len(plan.Plan) == 0 {
		// Avoid creating state file if nothing to deploy
		return
	}

	b.StateDB.AssertOpenedForWrite()
	b.RemoteStateCache.Clear()

	g, err := makeGraph(plan)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	// The state DB records every write with DMS from here on (via the buffer InitializeOperationBuffer opened
	// in the deploy phase), so the service mirrors the WAL. Writes go out on one background
	// goroutine, off the apply path, and are drained below once every worker has finished recording.
	g.Run(defaultParallelism, func(resourceKey string, failedDependency *string) bool {
		entry, err := plan.WriteLockEntry(resourceKey)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: %w", resourceKey, err))
			return false
		}

		if entry == nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: node not in graph", resourceKey))
			return false
		}

		defer plan.WriteUnlockEntry(resourceKey)

		action := entry.Action
		errorPrefix := fmt.Sprintf("cannot %s %s", action, resourceKey)

		if action == deployplan.Undefined {
			logdiag.LogError(ctx, fmt.Errorf("cannot deploy %s: unknown action %q", resourceKey, action))
			return false
		}

		// If a dependency failed, report and skip execution for this node by returning false
		if failedDependency != nil {
			if action != deployplan.Skip {
				logdiag.LogError(ctx, fmt.Errorf("%s: dependency failed: %s", errorPrefix, *failedDependency))
			}
			return false
		}

		// Stop resource CRUD once recording state with DMS has failed.
		if err := b.StateDB.RecordingError(); err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
			return false
		}

		adapter, err := b.getAdapterForKey(resourceKey)
		if adapter == nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: cannot get adapter: %w", errorPrefix, err))
			return false
		}

		// Deletes are capped even with dependents: state is dropped before the wait, so a
		// cut-short delete leaves the resource untracked while it tears down, and a dependency
		// deleted after it may be rejected for still having a child. Accepted deliberately.
		// Recreate's internal delete-wait is never routed through the cap at all, because it
		// releases the name for the create that follows.
		unitWait := maxWait
		if action != deployplan.Delete && hasBlockingDependents(g, resourceKey) {
			unitWait = maxWaitUnset
			if maxWait != maxWaitUnset {
				log.Debugf(ctx, "Not capping wait for %s: other resources depend on it", resourceKey)
			}
		}

		d := &DeploymentUnit{
			ResourceKey: resourceKey,
			Adapter:     adapter,
			DependsOn:   entry.DependsOn,
			MaxWait:     unitWait,
		}

		if action == deployplan.Delete {
			if entry.IsStateOnly() {
				// The resource is already deleted remotely (Gone) or has no delete
				// operation (StateOnly); either way only remove it from the state,
				// without calling the delete API.
				err = b.StateDB.DeleteState(ctx, resourceKey, false)
			} else {
				err = d.Destroy(ctx, &b.StateDB)
			}
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
			// A state-only delete performs no backend operation, so don't report it,
			// consistent with the summary (CountActions excludes it) and the terraform
			// path in logDeploySummary.
			if reportApplied && !entry.IsStateOnly() {
				cmdio.LogString(ctx, deployplan.AppliedLine(resourceKey, action))
			}
			return true
		}

		// A skipped node is not deployed; it keeps NewState only for references (see resolveSkippedReferences).

		if action != deployplan.Skip {
			if !b.resolveReferences(ctx, resourceKey, entry, errorPrefix, false) {
				return false
			}

			// Get the cached StructVar to check for unresolved refs and get value
			sv, ok := b.StateCache.Load(resourceKey)
			if !ok {
				logdiag.LogError(ctx, fmt.Errorf("%s: internal error: missing cached StructVar", errorPrefix))
				return false
			}

			if len(sv.Refs) > 0 {
				logdiag.LogError(ctx, fmt.Errorf("%s: unresolved references: %s", errorPrefix, jsonDump(sv.Refs)))
				return false
			}

			// TODO: redo calcDiff to downgrade planned action if possible (?)
			//
			// Success is recorded by the state writes inside Deploy, so a recreate reports
			// each of its steps.
			start := time.Now()
			err = d.Deploy(ctx, &b.StateDB, sv.Value, action, entry)
			if err != nil {
				// Empty for a create that never got an ID, and for a recreate whose delete
				// step already dropped it.
				failedID := b.StateDB.GetResourceID(resourceKey)
				b.StateDB.RecordFailure(resourceKey, failedID, err)
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
			b.DeployDurations.Store(resourceKey, time.Since(start))
			if d.createNotWaited {
				b.CreatedNotWaited.Store(resourceKey, struct{}{})
			}

			// Reported before the remote-state refresh below: the resource is already
			// deployed at this point, so the line is accurate even if the refresh fails.
			// A re-key changes nothing in the backend, so it is not reported (see PlanEntry.StateOnly).
			if reportApplied && !entry.StateOnly {
				cmdio.LogString(ctx, deployplan.AppliedLine(resourceKey, action))
			}
		}

		if action == deployplan.Skip {
			// A skipped node changes nothing. Its dependents read the remote state planning made, without
			// another request; for a field it lacks, they read the configured value (see resolveSkippedReferences).
			b.RemoteStateCache.Store(resourceKey, entry.RemoteState)
			b.resolveSkippedReferences(ctx, resourceKey)
			return true
		}

		// TODO: Note, we only really need remote state if there are remote references.
		//       The graph includes edges for both local and remote references. The local references are
		//       already resolved and should not play a role here.
		needRemoteState := len(g.Adj[resourceKey]) > 0
		if needRemoteState {
			id := b.StateDB.GetResourceID(d.ResourceKey)
			if id == "" && action == deployplan.Skip {
				// A skipped node that was never deployed has no remote state to read. Only a bind
				// plan skips such a node (see calculateBindPlan); its dependents resolve no
				// references to it.
				return true
			}
			if id == "" {
				logdiag.LogError(ctx, fmt.Errorf("%s: internal error: missing entry in state after deploy", errorPrefix))
				return false
			}

			err = d.refreshRemoteState(ctx, id)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: failed to read remote state: %w", errorPrefix, err))
				return false
			}
			b.RemoteStateCache.Store(resourceKey, d.RemoteState)
		}

		return true
	})
}

func (b *DeploymentBundle) LookupReferencePostDeploy(ctx context.Context, path *structpath.PathNode) (any, error) {
	targetResourceKey, fieldPath := splitResourcePath(path)
	targetGroup := config.GetResourceTypeFromKey(targetResourceKey)

	// Translate Terraform-style field paths to DABs naming before lookup.
	fieldPath, err := terraform_dabs_map.TerraformPathToDABs(targetGroup, fieldPath)
	if err != nil {
		return nil, err
	}
	fieldPathS := fieldPath.String()

	targetEntry, err := b.Plan.ReadLockEntry(targetResourceKey)
	if err != nil {
		return nil, err
	}

	if targetEntry == nil {
		return nil, fmt.Errorf("internal error: %s: missing entry in the plan", targetResourceKey)
	}

	defer b.Plan.ReadUnlockEntry(targetResourceKey)

	targetAction := targetEntry.Action
	if targetAction == deployplan.Undefined {
		return nil, fmt.Errorf("internal error: %s: missing action in the plan", targetResourceKey)
	}

	if fieldPathS == "id" {
		id := b.StateDB.GetResourceID(targetResourceKey)
		if id == "" {
			return nil, errors.New("internal error: no db entry")
		}
		return id, nil
	}

	remoteState, ok := b.RemoteStateCache.Load(targetResourceKey)
	if !ok {
		return nil, fmt.Errorf("internal error: %s: missing remote state", targetResourceKey)
	}

	sv, ok := b.StateCache.Load(targetResourceKey)
	if !ok {
		// A saved plan has no configuration for a skipped resource without unresolved references (only a
		// plan saved by an earlier CLI delays a reference to one), so list elements keep their index.
		return structaccess.Get(remoteState, fieldPath)
	}

	adapter, err := b.getAdapterForKey(targetResourceKey)
	if err != nil {
		return nil, fmt.Errorf("internal error: %s: %w", targetResourceKey, err)
	}
	keepsConfigured := targetAction == deployplan.Skip || ignoresLocalChanges(adapter, fieldPath)
	if !keepsConfigured {
		// The resource was deployed with its configuration and read back: its remote state is current.
		return structaccess.Get(remoteState, fieldPath)
	}

	if remotePath, matched := remoteListPath(sv, fieldPath); matched && !isComposite(sv.Value, fieldPath) {
		if value, present := remoteFieldValue(remoteState, remotePath); present {
			return value, nil
		}
	}

	// The remote state lacks the field of a resource that does not send it (a skipped one, or a field whose
	// local changes it ignores, such as a tag added only in the config): the configured value applies, as at
	// plan time.
	if _, isUnresolved := sv.Refs[fieldPathS]; isUnresolved {
		return nil, fmt.Errorf("%s: %s is not in the remote state and its configured value is still a reference", targetResourceKey, fieldPathS)
	}
	if ignoresLocalChanges(adapter, fieldPath) {
		return configuredFieldValue(sv.Value, fieldPath)
	}
	return structaccess.Get(sv.Value, fieldPath)
}

// resolveSkippedReferences resolves the references a skipped node still holds, now that the resources they
// point at are deployed, so a dependent reading a field the node's remote state lacks gets the configured
// value (see LookupReferencePostDeploy), as it does at plan time once the reference resolves. A reference
// that cannot be resolved is left: the node is not deployed, and a dependent that needs it reports it.
func (b *DeploymentBundle) resolveSkippedReferences(ctx context.Context, resourceKey string) {
	sv, ok := b.StateCache.Load(resourceKey)
	if !ok {
		return
	}
	for _, refString := range sv.Refs {
		refs, ok := dynvar.NewRef(dyn.V(refString))
		if !ok {
			continue
		}
		for _, pathString := range refs.References() {
			targetPath, err := structpath.ParsePath(pathString)
			if err != nil {
				continue
			}
			value, err := b.LookupReferencePostDeploy(ctx, targetPath)
			if err != nil {
				continue
			}
			_ = sv.ResolveRef("${"+pathString+"}", value)
		}
	}
}

func jsonDump(obj any) string {
	bytes, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(bytes)
}

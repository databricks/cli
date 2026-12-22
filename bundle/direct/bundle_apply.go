package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// Apply deploys every node in plan, respecting dependency order. When reportApplied
// is set, each resource is reported as soon as it is applied, so a long deploy shows
// what it has done and a failing one still reports the resources it did apply. Nodes
// run in parallel, so the lines come out in completion order, which varies per run.
// Parent-managed deletes are reported after the graph finishes so their cascades can be verified.
//
// currentUser is the deploying principal's user name (workspace.current_user.userName). Create
// recovery compares it with the creator of a resource found after a failed create request (a
// Unity Catalog resource, an app, a cluster policy or a database instance), so that a resource
// another user created under the same name is not taken over.
func (b *DeploymentBundle) Apply(ctx context.Context, client *databricks.WorkspaceClient, plan *deployplan.Plan, currentUser string, reportApplied bool) {
	if plan == nil {
		panic("Planning is not done")
	}

	// Read before the early return in apply so a malformed value is reported even when there is
	// nothing to deploy.
	maxWait, err := resourceMaxWait(ctx)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}
	workers, err := Parallelism(ctx)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}
	b.apply(ctx, client, plan, currentUser, reportApplied, maxWait, workers)
}

// apply is Apply with the cap on waiting for resources (see resourceMaxWait) and the number of
// workers given. A bind, whose plan only records state and never waits, applies with
// maxWaitUnset and defaultParallelism, so neither variable can fail it.
func (b *DeploymentBundle) apply(ctx context.Context, client *databricks.WorkspaceClient, plan *deployplan.Plan, currentUser string, reportApplied bool, maxWait time.Duration, workers int) {
	ctx = dresources.WithCurrentUser(ctx, currentUser)

	if len(plan.Plan) == 0 {
		// Avoid creating state file if nothing to deploy
		return
	}

	b.StateDB.AssertOpenedForWrite()
	b.RemoteStateCache.Clear()
	ctx = dresources.WithPlannedNames(ctx, b.plannedNames(plan))

	g, err := makeGraph(plan)
	if err != nil {
		logdiag.LogError(ctx, err)
		return
	}

	// DeleteState drops IDs in every writing mode; retain their original IDs for verification.
	initialDeleteIDs := make(map[string]string)
	for resourceKey, entry := range plan.Plan {
		if entry.Action == deployplan.Delete && !entry.IsStateOnly() {
			initialDeleteIDs[resourceKey] = b.StateDB.GetResourceID(resourceKey)
		}
	}

	// The state DB records every write with DMS from here on (via the buffer InitializeOperationBuffer opened
	// in the deploy phase), so the service mirrors the WAL. Writes go out on one background
	// goroutine, off the apply path, and are drained below once every worker has finished recording.
	g.Run(workers, func(resourceKey string, failedDependency *string) bool {
		ctx := nodeContext(ctx, resourceKey)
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

		// Mark the entry attempted: the graph ran and reached this node. Together with
		// DeployDurations (set on success below) this lets the summary distinguish a resource that
		// was attempted and failed from one Apply never reached.
		entry.Attempted = true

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
			start := time.Now()
			if entry.IsStateOnly() {
				// The resource is already deleted remotely (Gone) or has no delete
				// operation (StateOnly); either way only remove it from the state,
				// without calling the delete API.
				err = b.StateDB.DeleteState(ctx, resourceKey, false)
			} else {
				err = d.Destroy(ctx, &b.StateDB, entry)
			}
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
			// A state-only delete performs no backend operation, so it is neither recorded nor
			// reported, consistent with the plan and apply summaries. Of the completed deletes,
			// only countable deletions are reported here: already-missing cleanups are not, and
			// parent-managed outcomes are reported after the graph, once remote deletion is checked.
			if !entry.IsStateOnly() {
				b.DeployDurations.Store(resourceKey, time.Since(start))
				if reportApplied && entry.Deleted {
					cmdio.LogString(ctx, deployplan.AppliedLine(resourceKey, action))
				}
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
				logdiag.LogError(ctx, fmt.Errorf("%s: unresolved references: %s", errorPrefix, jsonDump(refsForDisplay(adapter, sv.Refs))))
				return false
			}

			if planned := action; downgradeAction(ctx, adapter, resourceKey, entry, sv.Value, plan) {
				if reportApplied {
					cmdio.LogString(ctx, downgradedLine(resourceKey, planned, entry))
				}
				action = entry.Action
				errorPrefix = fmt.Sprintf("cannot %s %s", action, resourceKey)
			}

			// Success is recorded by the state writes inside Deploy, so a recreate reports
			// each of its steps.
			start := time.Now()
			err = d.Deploy(ctx, &b.StateDB, sv.Value, action, entry)
			entry.RecreateDeleted = d.recreateDeleted
			if err != nil {
				if recordErr := d.recordFailure(&b.StateDB, entry, err); recordErr != nil {
					warning := diag.Warningf("%s: recording failure: %s", errorPrefix, recordErr)
					logdiag.LogDiag(ctx, warning[0])
				}
				logdiag.LogError(ctx, applyError(errorPrefix, action, resourceKey, err))
				return false
			}
			if d.createNotWaited {
				b.CreatedNotWaited.Store(resourceKey, struct{}{})
			}

			// Marked (and reported) before the remote-state refresh below: the resource is
			// already deployed at this point, so the summary count and the line are accurate
			// even if the refresh fails.
			b.DeployDurations.Store(resourceKey, time.Since(start))
			// A re-key changes nothing in the backend, so it is not reported (see PlanEntry.StateOnly).
			if reportApplied && !entry.IsStateOnly() {
				cmdio.LogString(ctx, deployplan.AppliedLine(resourceKey, action))
			}
		}

		if action == deployplan.Skip {
			// A skipped node changes nothing. Its dependents read the remote state planning made, without
			// another request; for a field it lacks, they read the configured value (see resolveSkippedReferences).
			// A bind plan relies on this: the dependencies it skips may be undeployed or deleted remotely.
			b.RemoteStateCache.Store(resourceKey, entry.RemoteState)
			if err := b.resolveSkippedReferences(ctx, resourceKey); err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
			return true
		}

		// Only a reference to this resource needs its remote state. An edge from lifecycle.depends_on
		// only orders the nodes, so it does not need the remote state of this resource.
		// TODO: references to local values are resolved already and need no remote state either.
		needRemoteState := hasReferringDependents(g, resourceKey)
		if needRemoteState {
			id := b.StateDB.GetResourceID(d.ResourceKey)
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

	// Deletes run child-first, so a managed child's parent can only finish deleting after its node.
	for _, action := range plan.GetActions() {
		entry := plan.Plan[action.ResourceKey]
		if _, applied := b.DeployDurations.Load(action.ResourceKey); !applied || !entry.Unbound || !entry.UnboundByParent {
			continue
		}
		id := initialDeleteIDs[action.ResourceKey]
		adapter, err := b.getAdapterForKey(action.ResourceKey)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: cannot get adapter for delete verification: %w", action.ResourceKey, err))
			continue
		}
		readCtx := nodeContext(dresources.WithResourceKey(ctx, strings.TrimPrefix(action.ResourceKey, "resources.")), action.ResourceKey)
		_, err = retry.With(readCtx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
			return adapter.DoRead(ctx, id)
		})
		switch {
		case apierr.IsMissing(err):
			entry.Unbound = false
			entry.UnboundByParent = false
			entry.Deleted = true
		case err != nil:
			log.Warnf(ctx, "Removed %s id=%s from state because it is managed by its parent; could not confirm remote deletion: %s", action.ResourceKey, id, err)
		default:
			log.Warnf(ctx, "Removed %s id=%s from state because it is managed by its parent, but it still exists", action.ResourceKey, id)
		}
		if reportApplied && !entry.Unbound {
			cmdio.LogString(ctx, deployplan.AppliedLine(action.ResourceKey, action.ActionType))
		}
	}
}

// hasReferringDependents reports whether a node refers to key, rather than only ordering after it through
// lifecycle.depends_on or a cluster spec naming a bundle policy by its literal ID.
func hasReferringDependents(g *dagrun.Graph, key string) bool {
	for _, edge := range g.Adj[key] {
		if isReferenceEdge(edge.Label) {
			return true
		}
	}
	return false
}

func (b *DeploymentBundle) LookupReferencePostDeploy(ctx context.Context, path *structpath.PathNode) (any, error) {
	targetResourceKey, _, fieldPath, err := referenceTarget(path)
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
func (b *DeploymentBundle) resolveSkippedReferences(ctx context.Context, resourceKey string) error {
	sv, ok := b.StateCache.Load(resourceKey)
	if !ok {
		return nil
	}
	// ResolveRef substitutes a reference in every field that holds it, so each is resolved once.
	seen := make(map[string]bool)
	for _, refString := range sv.Refs {
		refs, ok := dynvar.NewRef(dyn.V(refString))
		if !ok {
			continue
		}
		for _, pathString := range refs.References() {
			ref := "${" + pathString + "}"
			if seen[ref] {
				continue
			}
			seen[ref] = true
			targetPath, err := structpath.ParsePath(pathString)
			if err != nil {
				log.Debugf(ctx, "%s: cannot parse reference %s: %s", resourceKey, ref, err)
				continue
			}
			value, err := b.LookupReferencePostDeploy(ctx, targetPath)
			if err != nil {
				// A dependent that reads the field this reference feeds reports it unresolved.
				log.Debugf(ctx, "%s: cannot resolve %s: %s", resourceKey, ref, err)
				continue
			}
			if err := sv.ResolveRef(ref, value); err != nil {
				return fmt.Errorf("cannot resolve %s: %w", ref, err)
			}
		}
	}
	return nil
}

func jsonDump(obj any) string {
	bytes, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(bytes)
}

// plannedNames collects the names of the jobs and pipelines that plan creates or updates, for
// create recovery (see dresources.WithPlannedNames).
func (b *DeploymentBundle) plannedNames(plan *deployplan.Plan) *dresources.PlannedNames {
	names := dresources.NewPlannedNames()
	for resourceKey, entry := range plan.Plan {
		if entry.Action == deployplan.Skip || entry.Action == deployplan.Delete {
			continue
		}
		sv, ok := b.StateCache.Load(resourceKey)
		if !ok {
			continue
		}
		_, nameIsRef := sv.Refs["name"]
		switch v := sv.Value.(type) {
		case *jobs.JobSettings:
			names.Add("jobs", v.Name, !nameIsRef)
		case *dresources.PipelineState:
			names.Add("pipelines", v.Name, !nameIsRef)
		}
	}
	return names
}

// downgradeAction marks the planned changes that delayed references made up as Skip, and reports
// whether entry now does less: a lower action, or a state-only update when nothing is left to send.
// Unless a change left may move the ID, the made-up changes are marked, and ChangesID cleared, even
// when the action stays.
//
// A reference to a field of a resource being updated that only the backend sets is unknown at plan
// time, so the planner diffs the literal "${...}" placeholder against the saved value and plans a
// change. That change is made up when the resolved value
// equals the saved one and the remote has not drifted from it: had the planner known the
// value, it would not have reported the field. Such changes become Skip, so adapters that
// check entry.Changes don't act on them either.
//
// Nothing is lowered when a dependency is created or recreated: the reference may resolve to
// the same value, but it names a new object, and the dependent may have to follow it (a
// catalog registering a database that a project recreate deleted). Only an action that the
// changes alone explain is lowered, and only when nothing left may move the ID: a resource
// found at a new ID, one with a real change that may rename it (a recreate lowered to a plain
// update would send that change without moving the ID) or a state-only update stays. A made-up
// change to an ID field, such as the object_id of permissions under a lowered recreate, names
// the ID already deployed, so it does not count.
func downgradeAction(ctx context.Context, adapter *dresources.Adapter, resourceKey string, entry *deployplan.PlanEntry, value any, plan *deployplan.Plan) bool {
	action := entry.Action
	if action == deployplan.Create || entry.StateOnly || entry.ID != "" || getMaxAction(entry.Changes) != action {
		return false
	}
	for _, dep := range entry.DependsOn {
		// The dependency has been applied: its action is final, including a downgrade. Only
		// an action that keeps the object lets the dependent be lowered.
		depEntry, err := plan.ReadLockEntry(dep.Node)
		if err != nil {
			log.Debugf(ctx, "%s: reading dependency %s: %s", resourceKey, dep.Node, err)
			return false
		}
		depAction := deployplan.Undefined
		if depEntry != nil {
			depAction = depEntry.Action
		}
		plan.ReadUnlockEntry(dep.Node)
		if depAction != deployplan.Skip && depAction != deployplan.Update {
			return false
		}
	}

	cfg := adapter.ResourceConfig()
	generatedCfg := adapter.GeneratedResourceConfig()
	var madeUp []*deployplan.ChangeDesc
	remaining := make(deployplan.Changes, len(entry.Changes))
	for pathStr, ch := range entry.Changes {
		path, err := structpath.ParsePath(pathStr)
		if err != nil {
			log.Debugf(ctx, "%s: parsing change path %q: %s", resourceKey, pathStr, err)
			return false
		}
		resolved, err := structaccess.Get(value, path)
		remoteUnchanged := structdiff.IsEqual(ch.Remote, ch.Old) || isFieldMissingInRemote(adapter, path) || ignoreRemoteChanges(cfg, generatedCfg, path)
		if ch.CallsBackend() && err == nil && !structdiff.IsEqual(ch.New, ch.Old) && structdiff.IsEqual(resolved, ch.Old) && remoteUnchanged {
			madeUp = append(madeUp, ch)
			continue
		}
		remaining[pathStr] = ch
	}

	if len(madeUp) == 0 || remaining.HasIDChange() {
		return false
	}

	for _, ch := range madeUp {
		ch.Action = deployplan.Skip
		ch.Reason = deployplan.ReasonResolvedUnchanged
	}
	// The ID stays, so the update must not re-key it.
	entry.ChangesID = false
	// A change with a missing or unknown action ranks below Skip, so lowered == Skip covers it too,
	// as it did before; HasChangeExcept would count it as something to send.
	lowered := getMaxAction(remaining)
	if remaining.IsStateOnly() || lowered == deployplan.Skip {
		// Nothing left to send. A state-only update, not a skip: it writes the saved state again,
		// with the current dependencies and the changes the backend already has, and that completes
		// the deployment metadata service operation staged for the planned action.
		entry.Action = deployplan.Update
		entry.StateOnly = true
		return true
	}
	// remaining is a subset of the changes that explain action, so this never raises it.
	entry.Action = lowered
	return entry.Action != action
}

// downgradedLine tells the user that the deploy does less than the plan showed, e.g.
// "Skipped job_runs.foo: its references resolved to the deployed values, so the planned
// recreate is not needed".
func downgradedLine(resourceKey string, planned deployplan.ActionType, entry *deployplan.PlanEntry) string {
	key := strings.TrimPrefix(resourceKey, "resources.")
	if entry.StateOnly {
		return fmt.Sprintf("Skipped %s: its references resolved to the deployed values, so the planned %s is not needed", key, planned)
	}
	return fmt.Sprintf("Changed the planned %s of %s to %s: its references resolved to the deployed values", planned, key, entry.Action)
}

// applyError is the error a deploy reports for a resource whose Deploy failed. A resource the
// failed call still changed (see dresources.Progress) is reported as what was done and then what
// failed, e.g. "created resources.catalogs.c, but setting isolation_mode failed: ...",
// since "cannot create" would say it does not exist. The summary still counts it as failed: the
// next deploy finishes it. action is the action that ran: a recreate's partial step is its create.
func applyError(errorPrefix string, action deployplan.ActionType, resourceKey string, err error) error {
	if _, stepFailed := errors.AsType[*stepFailedError](err); !stepFailed {
		return fmt.Errorf("%s: %w", errorPrefix, err)
	}
	done := "updated"
	if action == deployplan.Create || action == deployplan.Recreate {
		done = "created"
	}
	return fmt.Errorf("%s %s, but %w", done, resourceKey, err)
}

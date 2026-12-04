package direct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// Apply deploys every node in plan, respecting dependency order. When reportApplied
// is set, each resource is reported as soon as it is applied, so a long deploy shows
// what it has done and a failing one still reports the resources it did apply. Nodes
// run in parallel, so the lines come out in completion order, which varies per run.
func (b *DeploymentBundle) Apply(ctx context.Context, client *databricks.WorkspaceClient, plan *deployplan.Plan, reportApplied bool) {
	if plan == nil {
		panic("Planning is not done")
	}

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

		// We don't keep NewState around for 'skip' nodes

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

			newState := sv.Value
			if downgraded := downgradeAction(ctx, adapter, resourceKey, entry, sv.Value, plan); downgraded != action {
				log.Infof(ctx, "%s: downgrading %s to %s after resolving references", resourceKey, action, downgraded)
				if downgraded == deployplan.Skip {
					// Nothing changes in the backend. The saved state is written again with the
					// current dependencies, which also completes the operation staged for the
					// plan's action.
					newState, err = d.loadPersistedState(&b.StateDB)
					if err != nil {
						logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
						return false
					}
					downgraded = deployplan.Update
					entry.StateOnly = true
				}
				action = downgraded
				entry.Action = action
				errorPrefix = fmt.Sprintf("cannot %s %s", action, resourceKey)
			}

			// Success is recorded by the state writes inside Deploy, so a recreate reports
			// each of its steps.
			start := time.Now()
			err = d.Deploy(ctx, &b.StateDB, newState, action, entry)
			if err != nil {
				// Empty for a create that never got an ID, and for a recreate whose delete
				// step already dropped it.
				failedID := b.StateDB.GetResourceID(resourceKey)
				b.StateDB.RecordFailure(resourceKey, failedID, err)
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
			b.DeployDurations.Store(resourceKey, time.Since(start))

			// Reported before the remote-state refresh below: the resource is already
			// deployed at this point, so the line is accurate even if the refresh fails.
			// A re-key changes nothing in the backend, so it is not reported (see PlanEntry.StateOnly).
			if reportApplied && !entry.StateOnly {
				cmdio.LogString(ctx, deployplan.AppliedLine(resourceKey, action))
			}
		}

		// TODO: Note, we only really need remote state if there are remote references.
		//       The graph includes edges for both local and remote references. The local references are
		//       already resolved and should not play a role here.
		needRemoteState := len(g.Adj[resourceKey]) > 0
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

	return structaccess.Get(remoteState, fieldPath)
}

func jsonDump(obj any) string {
	bytes, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(bytes)
}

// downgradeAction marks the planned changes that delayed references made up, and returns the
// action left without them. A reference to a field of a resource being updated that only the
// backend sets is unknown at plan time, so the planner diffs the literal "${...}" placeholder
// against the saved value and plans a change. That change is made up when the resolved value
// equals the saved one and the remote has not drifted from it: had the planner known the
// value, it would not have reported the field. Such changes become Skip, so adapters that
// check entry.Changes don't act on them either.
//
// Nothing is lowered when a dependency is created or recreated: the reference may resolve to
// the same value, but it names a new object, and the dependent may have to follow it (a
// catalog registering a database that a project recreate deleted). Only an action that the
// changes alone explain is lowered: a resource found at a new ID (entry.ID) or a state-only
// update stays.
func downgradeAction(ctx context.Context, adapter *dresources.Adapter, resourceKey string, entry *deployplan.PlanEntry, value any, plan *deployplan.Plan) deployplan.ActionType {
	action := entry.Action
	if action == deployplan.Create || entry.StateOnly || entry.ID != "" || getMaxAction(entry.Changes) != action {
		return action
	}
	for _, dep := range entry.DependsOn {
		// The dependency has been applied: its action is final, including a downgrade. Only
		// an action that keeps the object lets the dependent be lowered.
		depEntry, err := plan.ReadLockEntry(dep.Node)
		if err != nil {
			log.Debugf(ctx, "%s: reading dependency %s: %s", resourceKey, dep.Node, err)
			return action
		}
		depAction := deployplan.Undefined
		if depEntry != nil {
			depAction = depEntry.Action
		}
		plan.ReadUnlockEntry(dep.Node)
		if depAction != deployplan.Skip && depAction != deployplan.Update && depAction != deployplan.UpdateWithID && depAction != deployplan.Resize {
			return action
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
			return action
		}
		resolved, err := structaccess.Get(value, path)
		remoteUnchanged := sameValue(ch.Remote, ch.Old) || isFieldMissingInRemote(adapter, path) || ignoreRemoteChanges(cfg, generatedCfg, path)
		if ch.Action != deployplan.Skip && err == nil && !sameValue(ch.New, ch.Old) && sameValue(resolved, ch.Old) && remoteUnchanged {
			madeUp = append(madeUp, ch)
			continue
		}
		remaining[pathStr] = ch
	}

	for _, ch := range madeUp {
		ch.Action = deployplan.Skip
		ch.Reason = deployplan.ReasonResolvedUnchanged
	}
	// remaining is a subset of the changes that explain action, so this never raises it.
	return getMaxAction(remaining)
}

// sameValue reports whether a and b hold the same value. A plan read from a file (bundle
// deploy --plan) holds its change values as decoded JSON (float64 numbers, maps for objects),
// while the resolved value is typed, so values of different types are compared through JSON.
// A decoded number beyond 2^53 has lost digits and could match a different value, so such a
// pair is not the same and keeps its action.
func sameValue(a, b any) bool {
	if structdiff.IsEqual(a, b) {
		return true
	}
	if reflect.TypeOf(a) == reflect.TypeOf(b) || hasImpreciseNumber(a) || hasImpreciseNumber(b) {
		return false
	}
	na, err := decodedJSON(a)
	if err != nil {
		return false
	}
	nb, err := decodedJSON(b)
	if err != nil {
		return false
	}
	return reflect.DeepEqual(na, nb)
}

// maxExactFloat is the largest magnitude below which every integer is exact in a float64.
const maxExactFloat = 1 << 53

// hasImpreciseNumber reports whether v, a value decoded from JSON, holds a number too large
// for a float64 to keep exactly.
func hasImpreciseNumber(v any) bool {
	switch v := v.(type) {
	case float64:
		return math.Abs(v) >= maxExactFloat
	case map[string]any:
		for _, item := range v {
			if hasImpreciseNumber(item) {
				return true
			}
		}
	case []any:
		if slices.ContainsFunc(v, hasImpreciseNumber) {
			return true
		}
	}
	return false
}

func decodedJSON(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var out any
	err = decoder.Decode(&out)
	return out, err
}

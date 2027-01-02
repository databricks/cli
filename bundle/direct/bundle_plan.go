package direct

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/bundle/terraform_dabs_map"
	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/cli/libs/utils"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
)

var errDelayed = errors.New("must be resolved after apply")

func (b *DeploymentBundle) init(client *databricks.WorkspaceClient) error {
	if b.Adapters != nil {
		return nil
	}
	var err error
	b.Adapters, err = dresources.InitAll(client)
	return err
}

// ValidatePlanAgainstState rejects a saved plan that no longer matches the state it was built
// against: its features, its lineage and its serial.
func ValidatePlanAgainstState(stateDB *dstate.DeploymentState, plan *deployplan.Plan) error {
	stateDB.AssertOpenedForReadOrWrite()

	// A plan is built against a set of state features, and the stamps it carries follow from
	// them, so applying it to a target with a different set would deploy the wrong shape.
	// The state is the target's source of truth and carries its features even on a first
	// recorded deploy (unlike the version ids, which are empty then).
	if !maps.Equal(plan.Features, stateDB.StateFeatures()) {
		return errors.New("this plan was created for a different set of state features than the target now has; run 'bundle plan' again")
	}

	// A plan taken before the first deploy carries no lineage, so both sides are empty then and this
	// passes. If a deployment has happened since, the lineage no longer matches.
	if plan.Lineage != stateDB.Data.Lineage {
		return fmt.Errorf("plan lineage %q does not match state lineage %q; the state may have been modified by another process", plan.Lineage, stateDB.Data.Lineage)
	}

	expected := stateDB.GetSerial()
	if plan.Serial != expected {
		return fmt.Errorf("plan serial %d does not match state serial %d; the state has been modified since the plan was created. Please run 'bundle plan' again", plan.Serial, expected)
	}

	return nil
}

// CheckSensitivePlanValues returns one error per resource that stops a saved plan from being applied:
// a sensitive field the plan sets whose config value is empty, a resource the config no longer has, or
// a sensitive field that still holds a reference after initialize. It runs the same restore as
// InitForApply, before anything is uploaded or created. The config holds the values from --var,
// BUNDLE_VAR_, the variable-overrides file and targets alike.
func CheckSensitivePlanValues(root *config.Root, plan *deployplan.Plan) []error {
	adapters, err := dresources.InitAll(nil)
	if err != nil {
		return []error{err}
	}
	b := &DeploymentBundle{Adapters: adapters, Plan: plan}
	_, errs := restoreSavedPlanStates(root, plan, b.getAdapterForKey)
	return errs
}

// planRemoteStates returns the remote state each plan entry carries, typed as its adapter reads it.
// The plan keeps the JSON form it was read in. Apply reads the remote state it needs from the plan
// entries and repopulates its own remote state cache as it deploys, so nothing is cached here.
func (b *DeploymentBundle) planRemoteStates(plan *deployplan.Plan) (map[string]any, []error) {
	typedStates := make(map[string]any)
	var errs []error
	for _, resourceKey := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[resourceKey]
		if entry.RemoteState == nil {
			continue
		}
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			errs = append(errs, fmt.Errorf("converting plan entry %s: %w", resourceKey, err))
			continue
		}
		data, err := json.Marshal(entry.RemoteState)
		if err != nil {
			errs = append(errs, fmt.Errorf("re-serializing remote state for %s: %w", resourceKey, err))
			continue
		}
		// RemoteType() returns a pointer type (e.g. *AppRemote); Elem() gives
		// the struct type so reflect.New produces a single pointer, not double.
		typed := reflect.New(adapter.RemoteType().Elem()).Interface()
		if err := json.Unmarshal(data, typed); err != nil {
			errs = append(errs, fmt.Errorf("loading remote state for %s: %w", resourceKey, err))
			continue
		}
		typedStates[resourceKey] = typed
	}
	return typedStates, errs
}

// restoreSavedPlanStates returns the typed state that apply deploys for each plan entry with a new state, with
// the sensitive fields the plan redacted restored from root. Every problem is returned, one per resource.
// Only a value the configuration sets is restored: a sensitive field that still holds a reference after
// initialize is refused, since deploy --plan does not deploy the other resources or run the build (see
// restoreSensitiveFields). An unchanged resource has no new state in the plan, so nothing is restored for it.
func restoreSavedPlanStates(root *config.Root, plan *deployplan.Plan, adapterFor func(string) (*dresources.Adapter, error)) (map[string]*structvar.StructVar, []error) {
	states := make(map[string]*structvar.StructVar)
	var errs []error
	for _, resourceKey := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[resourceKey]
		if !hasNewState(entry) {
			continue
		}
		adapter, err := adapterFor(resourceKey)
		if err != nil {
			errs = append(errs, fmt.Errorf("converting plan entry %s: %w", resourceKey, err))
			continue
		}
		sv, err := entry.NewState.ToStructVar(adapter.StateType())
		if err != nil {
			errs = append(errs, fmt.Errorf("loading plan entry %s: %w", resourceKey, err))
			continue
		}
		// The references are the plan entry's own map. Resolving them at apply must not change the plan.
		sv.Refs = maps.Clone(sv.Refs)
		if err := restoreSensitiveFields(adapter, resourceKey, sv, root); err != nil {
			errs = append(errs, err)
			continue
		}
		states[resourceKey] = sv
	}
	return states, errs
}

// hasNewState reports whether a plan entry carries a new state. An unchanged resource has none.
func hasNewState(entry *deployplan.PlanEntry) bool {
	return entry.NewState != nil && len(entry.NewState.Value) > 0
}

// InitForApply initializes the DeploymentBundle for applying a pre-computed plan. The sensitive
// values the plan redacted are restored from root, the current config.
// StateDB must already be open for write before calling this function.
func (b *DeploymentBundle) InitForApply(ctx context.Context, client *databricks.WorkspaceClient, plan *deployplan.Plan, root *config.Root) error {
	b.StateDB.AssertOpenedForWrite()

	err := b.init(client)
	if err != nil {
		return err
	}

	// Change values in a plan loaded from a file are decoded JSON (json.Number, maps); convert
	// each to its field's type, so apply compares them with resolved values as it does for a plan
	// in memory. The new_state and remote_state of each entry are parsed by restoreSavedPlanStates
	// and planRemoteStates below, which report a value they cannot load once per resource.
	for resourceKey, entry := range plan.Plan {
		if len(entry.Changes) == 0 {
			continue
		}
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return fmt.Errorf("converting plan entry %s: %w", resourceKey, err)
		}
		for pathString, ch := range entry.Changes {
			retypeChange(adapter.StateType(), pathString, ch)
		}
	}

	b.Plan = plan

	states, errs := restoreSavedPlanStates(root, plan, b.getAdapterForKey)
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	for resourceKey, sv := range states {
		b.StateCache.Store(resourceKey, sv)
	}

	// The plan carries the remote states as JSON; apply reads them typed, the way planning cached them.
	remoteStates, errs := b.planRemoteStates(plan)
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	for resourceKey, remoteState := range remoteStates {
		plan.Plan[resourceKey].RemoteState = remoteState
	}
	return nil
}

// retypeChange converts the values of a change read from a plan file to the type of the field at
// path in stateType, so apply compares them as it does for a plan in memory. A value it cannot
// convert stays as decoded, and apply keeps that change's action:
//   - the root change of a resource with an embedded slice (permissions, grants) holds the state
//     in old but only the slice in new, and has no remote value, so apply sees the remote differ
//     from old, as for a fresh plan;
//   - a plan saved by another CLI version (accepted with a warning) can name a field this
//     version's state type does not have, such as a permissions path from before __embed__.
func retypeChange(stateType reflect.Type, pathString string, ch *deployplan.ChangeDesc) {
	path, err := structpath.ParsePath(pathString)
	if err != nil {
		return
	}
	fieldType, err := structaccess.TypeAt(stateType, path)
	if err != nil {
		return
	}
	for _, v := range []*any{&ch.Old, &ch.New, &ch.Remote} {
		if *v == nil {
			continue
		}
		typed, err := structaccess.DecodeJSONAs(fieldType, *v)
		if err != nil {
			continue
		}
		*v = typed
	}
}

// StampDeploymentIdForFirstVersion fills deploymentID into the plan's jobs and pipelines that still lack one, in
// both the state cache the apply reads and the plan JSON. It is called after approval creates the
// deployment, for a first deploy whose deployment_id did not exist at plan time.
//
// For subsequent deployments, the deployment_id is already stamped in the plan.
func (b *DeploymentBundle) StampDeploymentIdForFirstVersion(deploymentID string) error {
	for resourceKey, entry := range b.Plan.Plan {
		if entry.NewState == nil || len(entry.NewState.Value) == 0 {
			continue
		}
		sv, ok := b.StateCache.Load(resourceKey)
		if !ok {
			continue
		}
		var stamped bool
		switch v := sv.Value.(type) {
		// An id already there is at most the one saved state recorded, stamped when the history
		// read failed; the deployment just created replaces it.
		case *jobs.JobSettings:
			if v.Deployment != nil && v.Deployment.DeploymentId != deploymentID {
				v.Deployment.DeploymentId = deploymentID
				stamped = true
			}
		case *dresources.PipelineState:
			if v.Deployment != nil && v.Deployment.DeploymentId != deploymentID {
				v.Deployment.DeploymentId = deploymentID
				stamped = true
			}
		}
		if stamped {
			if err := sv.SyncToJSON(entry.NewState); err != nil {
				return fmt.Errorf("%s: stamping deployment into plan: %w", resourceKey, err)
			}
		}
	}
	return nil
}

// DropDeploymentVersionStamp clears the version_id stamped at plan time from the plan's jobs and
// pipelines, in both the state cache the apply reads and the plan JSON. It is called when the
// deploy goes ahead without the version it stamped, such as a CreateVersion that history-shadow
// mode only warns about, so no resource points at a version the service doesn't have.
//
// Without a version the stamp is incomplete, so a job or pipeline create whose response is lost
// returns its error instead of being recovered by stamp, as in a deploy that records no history.
// Keeping the stamp for recovery would write the missing version onto the resource.
func (b *DeploymentBundle) DropDeploymentVersionStamp() error {
	for resourceKey, entry := range b.Plan.Plan {
		if entry.NewState == nil || len(entry.NewState.Value) == 0 {
			continue
		}
		sv, ok := b.StateCache.Load(resourceKey)
		if !ok {
			continue
		}
		// A plan read from a file lists every field it holds in ForceSendFields, which would still
		// send the cleared field as an empty version_id.
		var dropped bool
		switch v := sv.Value.(type) {
		case *jobs.JobSettings:
			// A saved plan is user input and may leave out the deployment block.
			if v.Deployment != nil && v.Deployment.VersionId != "" {
				v.Deployment.VersionId = ""
				v.Deployment.ForceSendFields = utils.FilterFields[jobs.JobDeployment](v.Deployment.ForceSendFields, "VersionId")
				dropped = true
			}
		case *dresources.PipelineState:
			if v.Deployment != nil && v.Deployment.VersionId != "" {
				v.Deployment.VersionId = ""
				v.Deployment.ForceSendFields = utils.FilterFields[pipelines.PipelineDeployment](v.Deployment.ForceSendFields, "VersionId")
				dropped = true
			}
		}
		if dropped {
			if err := sv.SyncToJSON(entry.NewState); err != nil {
				return fmt.Errorf("%s: dropping deployment version from plan: %w", resourceKey, err)
			}
		}
	}
	return nil
}

// CalculatePlan computes the deployment plan by comparing local config against remote state.
// A non-empty selected (--select) narrows the plan with [deployplan.Plan.FilterToSelected],
// before the remote reads when that cannot change the result (see filterBeforeReads).
// StateDB must already be open for read before calling this function.
func (b *DeploymentBundle) CalculatePlan(ctx context.Context, client *databricks.WorkspaceClient, configRoot *config.Root, selected []string) (*deployplan.Plan, error) {
	b.StateDB.AssertOpenedForRead()

	workers, err := Parallelism(ctx)
	if err != nil {
		return nil, err
	}

	err = b.init(client)
	if err != nil {
		return nil, err
	}

	plan, err := b.makePlan(ctx, configRoot, &b.StateDB.Data, false)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}

	// The plan records the state it was built against so deploy --plan can reject a plan built for a
	// target of a different shape or a state that has moved on since.
	plan.Features = b.StateDB.StateFeatures()
	plan.Serial = b.StateDB.GetSerial()

	b.Plan = plan

	if err := checkReferenceTargets(configRoot, plan); err != nil {
		return nil, err
	}

	// The whole bundle is checked for invalid dependencies and cycles, with or without --select.
	g, err := makeGraph(plan)
	if err != nil {
		return nil, err
	}

	inBundle := func(key string) bool {
		entry := plan.Plan[key]
		return entry != nil && entry.Action != deployplan.Delete
	}
	policyKeys := clusterPolicyKeys(b.StateDB.Data.State, inBundle)

	err = g.DetectCycle()
	if err != nil {
		return nil, err
	}

	filterEarly := false
	if len(selected) > 0 {
		filterEarly, err = b.filterBeforeReads(ctx, plan, selected)
		if err != nil {
			return nil, err
		}
		if filterEarly {
			g, err = makeGraph(plan)
			if err != nil {
				return nil, err
			}
		}
	}

	b.ClusterPolicies = clusterpolicy.NewLoader(client.ClusterPolicies)
	policies := newClusterPolicies(b.ClusterPolicies, func(key string) (string, string, bool) {
		return b.plannedClusterPolicyDefinition(plan, key)
	}, !b.SkipClusterPolicyWarnings, policyKeys, inBundle)

	// We're processing resources in DAG order because we're resolving references (that can be resolved at plan stage).
	g.Run(workers, func(resourceKey string, failedDependency *string) bool {
		errorPrefix := "cannot plan " + resourceKey
		ctx := nodeContext(log.WithPrefix(ctx, "planning "+resourceKey), resourceKey)

		entry, err := plan.WriteLockEntry(resourceKey)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: %w", errorPrefix, err))
			return false
		}

		if entry == nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: node not in graph", errorPrefix))
			return false
		}

		defer plan.WriteUnlockEntry(resourceKey)

		if failedDependency != nil {
			// TODO: this should be a warning
			logdiag.LogError(ctx, fmt.Errorf("%s: dependency failed: %s", errorPrefix, *failedDependency))
			return false
		}

		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: getting adapter: %w", errorPrefix, err))
			return false
		}

		if entry.Action == deployplan.Delete {
			id := b.StateDB.GetResourceID(resourceKey)
			if id == "" {
				// An empty-ID entry from an older partial-recreate failure (see the
				// Create path below): its resource was deleted and never re-created,
				// so there is nothing to delete remotely; applying only drops the entry.
				entry.Gone = true
				return true
			}

			if !adapter.HasDoDelete() {
				// Deleting this resource has no backend effect, so applying the
				// Delete only drops the state entry. The remote read below exists
				// solely to detect an already-deleted/gone resource and skip the
				// delete call — pointless when there is no delete call — so skip it
				// and mark the entry state-only.
				entry.StateOnly = true
				return true
			}

			remoteState, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
				return adapter.DoRead(ctx, id)
			})
			missing := false
			if err != nil {
				if apierr.IsMissing(err) {
					missing = true
					remoteState = nil
				} else if !findsMoved(adapter) {
					log.Warnf(ctx, "reading %s id=%q: %s", resourceKey, id, err)
					if !errors.Is(err, apierr.ErrPermissionDenied) {
						b.recordedReadErrors.Store(resourceKey, err)
					}
					// This is not an error during deletion, so don't return false here
				}
				// For a resource a rename can move (see findsMoved), findDeleteTarget decides: the
				// read is how the plan tells the bundle's resource from another one under its name.
			} else if status, _ := adapter.Status(ctx, remoteState); deletedAlready(status) {
				// The resource is in a transient terminal-teardown state (e.g. an app in
				// DELETING) that a GET still returns but a second delete would reject.
				// Treat it as gone: apply cleans up state without re-issuing the delete.
				entry.Gone = true
			}

			if findsMoved(adapter) && !entry.Gone {
				var readErr error
				if !missing {
					readErr = err
				}
				entry.ID, remoteState, err = b.findDeleteTarget(ctx, resourceKey, adapter, id, remoteState, readErr)
				if err != nil {
					logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
					return false
				}
				// After a failed read (a permission error), the delete goes to the recorded ID, as before.
				missing = remoteState == nil && readErr == nil
			}
			if missing {
				// The resource is already deleted remotely. Keep the Delete entry so
				// that applying it removes the stale state entry, but mark it Gone so
				// apply skips the delete call and prompts don't list it as a deletion.
				entry.Gone = true
			}

			entry.RemoteState = remoteState

			return true
		}

		// Collected before resolveReferences, which drops the references it resolves. Only a resource
		// that can follow a rename needs them (see followsParentRename).
		var parentRenames map[string]*deployplan.ChangeDesc
		if canFollowParentRename(adapter) {
			parentRenames, err = b.parentRenames(resourceKey)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
		}

		if adapter.HasIDFromState() {
			if err := b.recordRefTypes(resourceKey); err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
		}

		// Process all references in the resource using Refs map
		// Refs maps path inside resource to references e.g. "${resources.jobs.foo.id} ${resources.jobs.foo.name}"
		if !b.resolveReferences(ctx, resourceKey, entry, errorPrefix, true) {
			return false
		}

		// Note, currently we're diffing static structs, not dynamic value.
		// This means for fields that contain references like ${resources.group.foo.id} we do one of the following:
		// for strings: comparing unresolved string like "${resoures.group.foo.id}" with actual object id. As long as IDs do not have ${...} format we're good.
		// for integers: compare 0 with actual object ID. As long as real object IDs are never 0 we're good.
		// Once we add non-id fields or add per-field details to "bundle plan", we must read dynamic data and deal with references as first class citizen.
		// This means distinguishing between 0 that are actually object ids and 0 that are there because typed struct integer cannot contain ${...} string.
		sv, ok := b.StateCache.Load(resourceKey)
		if !ok {
			logdiag.LogError(ctx, fmt.Errorf("%s: internal error: no state cache entry found for %q", errorPrefix, resourceKey))
			return false
		}

		dbentry, hasEntry := b.StateDB.GetResourceEntry(resourceKey)
		// Missing or legacy empty-ID entries need creation or adoption. Pending observations
		// are not owned state: ImportOnPlan must resolve the current ID and reread it, and
		// resource types without adoption support cannot resume them.
		if !hasEntry || dbentry.ID == "" || dbentry.AdoptionPending {
			entry.Action = deployplan.Create
			if !adapter.ResourceConfig().ImportOnPlan {
				if dbentry.AdoptionPending {
					logdiag.LogError(ctx, fmt.Errorf("%s: resource type does not support adoption", errorPrefix))
					return false
				}
				return true
			}
			if hasUnresolvedIDField(adapter, sv) {
				// A new parent can use an additive create. A rename retains existing grants,
				// so adopting during it must not bypass the read and revocation approval.
				for _, dependency := range entry.DependsOn {
					parent, err := plan.ReadLockEntry(dependency.Node)
					if err != nil {
						logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
						return false
					}
					renaming := parent != nil && parent.ChangesID
					plan.ReadUnlockEntry(dependency.Node)
					if renaming {
						logdiag.LogError(ctx, fmt.Errorf("%s: cannot adopt while %s changes its ID; deploy the parent rename separately before adopting grants", errorPrefix, dependency.Node))
						return false
					}
				}
				return true
			}
			id, err := adapter.IDFromState(sv.Value)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: determining import ID: %w", errorPrefix, err))
				return false
			}
			dbentry.ID = id
			entry.ID = id
			entry.Import = true
		}

		var savedState, compactedSavedState any
		if !entry.Import {
			savedState, err = parseState(adapter.StateType(), dbentry.State)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: interpreting state: %w", errorPrefix, err))
				return false
			}

			// Compact the saved state so hashed_fields fields are hashes.
			compactedSavedState, err = dresources.CompactState(adapter.ResourceConfig(), savedState)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: compacting saved state: %w", errorPrefix, err))
				return false
			}
		}

		// Compact a copy for comparison only; sv.Value keeps the full contents, which
		// the deploy sends to the API.
		localState, err := dresources.CompactState(adapter.ResourceConfig(), sv.Value)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: compacting local state: %w", errorPrefix, err))
			return false
		}
		remoteState, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
			return adapter.DoRead(ctx, dbentry.ID)
		})
		if err != nil {
			if apierr.IsMissing(err) {
				remoteState = nil
			} else {
				logdiag.LogError(ctx, fmt.Errorf("%s: reading id=%q: %w", errorPrefix, dbentry.ID, err))
				return false
			}
		}
		// Someone else's resource under the name ours had is not ours: plan as if ours were not
		// there, so the plan neither updates nor later deletes it.
		otherID, err := otherInternalID(adapter, savedState, remoteState)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
			return false
		}
		if otherID != "" {
			remoteState = nil
		}
		if remoteState == nil && !entry.Import {
			entry.ID, remoteState, err = findMoved(ctx, adapter, sv, dbentry.ID, savedState)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
		}
		if otherID != "" && remoteState == nil {
			logdiag.LogDiag(ctx, diag.Warningf("%s: %s, so this bundle does not take it for its own. %s",
				resourceKey, otherObjectMessage(adapter, dbentry.ID, savedState, otherID), otherObjectDeployAdvice)[0])
		}

		status := dresources.StatusReady
		var statusErr error
		if remoteState != nil {
			status, statusErr = adapter.Status(ctx, remoteState)
		}
		switch status {
		case dresources.StatusReady, dresources.StatusPending, dresources.StatusFailed:
		case dresources.StatusDeleting:
			// Being torn down, so planned as missing: creating it again waits for the deletion.
			remoteState = nil
		}

		// We have a choice whether to include remoteState or remoteStateComparable from below.
		// Including remoteState because in the near future remoteState is expected to become a superset struct of remoteStateComparable
		entry.RemoteState = remoteState

		if entry.Import && remoteState == nil {
			entry.Import = false
			entry.ID = ""
			return true
		}

		var action deployplan.ActionType
		var remoteStateComparable any
		entry.Changes, remoteStateComparable, err = classifyChanges(ctx, adapter, policies.forResource(entry, sv.Value, adapter.ResourceConfig()), entry.Import, cmp.Or(entry.ID, dbentry.ID), compactedSavedState, remoteState, localState, sv.Value, parentRenames)
		if err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
			return false
		}
		if b.HistoryAutoEnrolled {
			skipDeploymentIDAttach(entry.Changes)
		}

		if remoteState == nil {
			// Even if local action is "recreate" which is higher than "create", we should still pick "create" here
			// because we know remote does not exist.
			action = deployplan.Create
		} else {
			action = getMaxAction(entry.Changes)
		}
		if entry.ID != "" && !entry.Import {
			// Found at a new ID: the state has to follow it there (see PlanEntry.ChangesID).
			action = deployplan.GetHigherAction(action, deployplan.Update)
		}
		// Below, only a Skip or an Update without an ID change turns into a state-only update.
		// An adoption's ID is where it is adopted, not a move.
		entry.ChangesID = action == deployplan.Update && ((entry.ID != "" && !entry.Import) || entry.Changes.HasIDChange())
		if entry.ChangesID && adapter.HasIDFromState() && entry.Changes.HasOnlySingleReason(deployplan.ReasonParentRenamed) {
			// The backend already moved the resource with its renamed parent, or the plan found it
			// at its new ID: applying only records the state under the ID IDFromState gives it.
			entry.StateOnly = true
		}
		if action == deployplan.Update && !entry.ChangesID && entry.Changes.IsStateOnly() {
			// The backend already has every change (see ChangeDesc.StateOnly).
			entry.StateOnly = true
		}
		if action == deployplan.Skip {
			stale, err := staleInternalID(adapter, savedState, remoteStateComparable)
			if err != nil {
				logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
				return false
			}
			if stale || entry.Import {
				// The state was recorded without the internal ID (by an older CLI, or by a migration
				// that could not read the resource), or with one of an object since replaced at the
				// same ID outside the bundle, or the resource is being adopted: applying records it from
				// the remote state without calling the backend (see RecordState).
				action = deployplan.Update
				entry.StateOnly = true
			}
		}
		if action == deployplan.Skip && !slices.Equal(dbentry.DependsOn, entry.DependsOn) {
			// The edges changed without a change to the resource, e.g. another resource now refers to
			// it. Applying a state-only update records them, so a later destroy follows the current edges.
			action = deployplan.Update
			entry.StateOnly = true
		}
		if action != deployplan.Create {
			// Also for an update or a recreate, which the deploy can lower to a skip that runs as
			// a state-only update.
			switch status {
			case dresources.StatusReady, dresources.StatusDeleting:
			case dresources.StatusPending:
				entry.Settling = true
			case dresources.StatusFailed:
				// Applying the entry fails it, and its dependents with it, unless a recreate
				// replaces it.
				if action != deployplan.Recreate {
					logdiag.LogDiag(ctx, diag.Warningf("%s: %s", resourceKey, statusErr)[0])
				}
				entry.Settling = true
			}
		} else if status == dresources.StatusDeleting {
			// The old resource holds its name until it is gone: the create waits for that.
			entry.Settling = true
		}
		if action == deployplan.Skip && entry.Settling {
			action = deployplan.Update
			entry.StateOnly = true
		}

		// Note, this unconditionally stores remoteState. However, it may updated post-deploy, so whether
		// it can be used for variable resolution depends on several factors, see canReadRemoteCache in LookupReferencePreDeploy
		b.RemoteStateCache.Store(resourceKey, remoteState)

		// Validate that resources without DoUpdate don't have update actions. A state-only update
		// never calls it.
		if action == deployplan.Update && !entry.StateOnly && !entry.ChangesID && !adapter.HasDoUpdate() {
			logdiag.LogError(ctx, fmt.Errorf("%s: resource does not support update action but plan produced update", errorPrefix))
			return false
		}

		entry.Action = action
		if action != deployplan.Recreate {
			// A recreated object starts without the retention window, so the advice doesn't apply.
			warnZeroRetention(ctx, resourceKey, entry.Changes)
		}
		if action == deployplan.Recreate && !adapter.HasDoDelete() {
			entry.DeleteStateOnly = true
		}
		return true
	})

	if logdiag.HasError(ctx) {
		return nil, errors.New("planning failed")
	}

	if err := b.addParentMoves(plan); err != nil {
		return nil, err
	}

	if err := b.findInMovedParents(ctx, plan); err != nil {
		return nil, err
	}
	if err := b.keepManagedFoundTargets(ctx, plan); err != nil {
		return nil, err
	}
	b.warnOtherObjects(ctx, plan)

	// findInMovedParents can add dependencies on a moved parent.
	if g, err := makeGraph(plan); err != nil {
		return nil, err
	} else if err := g.DetectCycle(); err != nil {
		return nil, err
	}

	// After findInMovedParents, so that a resource that goes with its parent's delete is selected
	// with it.
	if len(selected) > 0 && !filterEarly {
		if err := plan.FilterToSelected(ctx, selected); err != nil {
			return nil, err
		}
	}

	for _, entry := range plan.Plan {
		if entry.Action == deployplan.Skip {
			entry.NewState = nil
		}
	}

	for resourceKey, entry := range plan.Plan {
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return nil, fmt.Errorf("redacting plan entry %s: %w", resourceKey, err)
		}
		if err := redactPlanEntry(adapter, entry); err != nil {
			return nil, fmt.Errorf("redacting plan entry %s: %w", resourceKey, err)
		}
	}

	return plan, nil
}

// filterBeforeReads narrows plan to the --select closure before any resource is read, so that
// only the selection is read, and reports whether it did. The closure FilterToSelected follows
// depends only on DependsOn and on which entries are deletions, both set by makePlan. The one
// edge planning adds later is addParentMoves', from a recreated resource to the parent its state
// records, when that parent is renamed in this plan. A resource that can get that edge and whose
// state records a parent outside the closure that can change its ID (it moved to another parent
// since the last deploy) makes the whole bundle planned and filtered afterwards, as without this
// optimization. So does a deletion of a UC resource in the closure: findInMovedParents adds edges
// from a resource in a parent renamed out of band to that parent, which only reads tell.
func (b *DeploymentBundle) filterBeforeReads(ctx context.Context, plan *deployplan.Plan, selected []string) (bool, error) {
	filtered, err := b.narrowBeforeReads(ctx, plan, selected)
	if err != nil || filtered == nil {
		return false, err
	}
	// FilterToSelected keeps a live dependent of a selected deletion without its own
	// dependencies, which makeGraph would reject; such a plan fails this check anyway.
	if err := filtered.CheckReferencesToDeleted(); err != nil {
		return false, err
	}
	plan.Plan = filtered.Plan
	plan.NotSelected = filtered.NotSelected
	return true, nil
}

// narrowBeforeReads returns a copy of plan narrowed to the --select closure, or nil when only
// planning the whole bundle can tell (see filterBeforeReads).
func (b *DeploymentBundle) narrowBeforeReads(ctx context.Context, plan *deployplan.Plan, selected []string) (*deployplan.Plan, error) {
	filtered := &deployplan.Plan{Plan: maps.Clone(plan.Plan)}
	if err := filtered.FilterToSelected(ctx, selected); err != nil {
		return nil, err
	}
	for key, entry := range filtered.Plan {
		if entry.Action != deployplan.Delete {
			continue
		}
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			return nil, err
		}
		if config := adapter.ResourceConfig(); findsMoved(adapter) || len(config.ParentIDFields) > 0 || config.MovesWithParent {
			// A deleted UC resource may have been renamed out of band, or be in a parent that was
			// (see findInMovedParents): what goes with which delete is known only once every one of
			// them is read, which may be outside the closure. One outside the closure is not planned.
			return nil, nil
		}
	}
	for key, entry := range filtered.Plan {
		if entry.Action == deployplan.Delete {
			continue
		}
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			return nil, err
		}
		// Only these can follow a parent's rename (see addParentMoves).
		if !adapter.HasIDFromState() {
			continue
		}
		dbentry, ok := b.StateDB.GetResourceEntry(key)
		if !ok {
			continue
		}
		for _, dep := range dbentry.DependsOn {
			if _, _, pure, _ := pureRefTarget(dep.Label); !pure {
				continue
			}
			if _, inFiltered := filtered.Plan[dep.Node]; inFiltered {
				continue
			}
			parentAdapter, err := b.getAdapterForKey(dep.Node)
			if err != nil {
				return nil, nil //nolint:nilerr // a type this CLI does not know: plan the whole bundle
			}
			// Only a resource that can get a new ID on update can give addParentMoves an edge.
			if parentAdapter.HasDoUpdateWithID() {
				return nil, nil
			}
		}
	}
	return filtered, nil
}

// SelectedResourceKeys returns the keys of the resources a plan narrowed to selected (--select)
// covers, worked out from config and state without reading any resource. It returns nil when
// only planning the whole bundle can tell (see filterBeforeReads), and leaves errors to planning.
// StateDB must already be open for read before calling this function.
func (b *DeploymentBundle) SelectedResourceKeys(ctx context.Context, client *databricks.WorkspaceClient, configRoot *config.Root, selected []string) (map[string]struct{}, error) {
	b.StateDB.AssertOpenedForRead()
	if err := b.init(client); err != nil {
		return nil, err
	}
	plan := PlanOffline(ctx, configRoot, &b.StateDB.Data)
	if plan == nil {
		return nil, nil
	}
	filtered, err := b.narrowBeforeReads(ctx, plan, selected)
	if err != nil || filtered == nil {
		return nil, nil //nolint:nilerr // planning reports it
	}
	keys := make(map[string]struct{}, len(filtered.Plan))
	for key := range filtered.Plan {
		keys[key] = struct{}{}
	}
	return keys, nil
}

// skipDeploymentIDAttach skips setting deployment.deployment_id on a job or pipeline whose remote
// has none, for a deployment that records history only because the workspace is enrolled by
// default. Recording then starts without any change to the bundle, and the first deploy has no
// deployment_id at plan time; attaching it on its own would update every job and pipeline once.
// The id is sent with the next update made for another reason. A deployment that asks for history
// explicitly gets no skip, so a missing id is always added.
func skipDeploymentIDAttach(changes deployplan.Changes) {
	ch, ok := changes["deployment.deployment_id"]
	if !ok || ch.Action != deployplan.Update {
		return
	}
	if text, isString := ch.Remote.(string); ch.Remote == nil || (isString && text == "") {
		ch.Action = deployplan.Skip
		ch.Reason = deployplan.ReasonAuto
	}
}

func getMaxAction(m map[string]*deployplan.ChangeDesc) deployplan.ActionType {
	result := deployplan.Skip
	for _, ch := range m {
		result = deployplan.GetHigherAction(result, ch.Action)
	}
	return result
}

// classifyChanges compares the local state with the saved and remote ones and classifies each
// difference, as CalculatePlan does; DeploymentUnit.bind uses it too, for a resource a failed create
// request created. With adopting, the remote state stands in for the saved state, so the changes are
// what the first deploy of the resource sends. It returns the changes and the compacted remote state
// they were computed against, nil without a remote state.
//
// id names the resource in errors. localState is the compacted local state and localValue the local
// state itself, which the per-field checks read. policies is needed only for a remote addition gated
// by a cluster policy (see RemoteAdditionRule); a resource type without one may pass nil.
func classifyChanges(ctx context.Context, adapter *dresources.Adapter, policies *clusterPolicies, adopting bool, id string, savedState, remoteState, localState, localValue any, parentRenames map[string]*deployplan.ChangeDesc) (deployplan.Changes, any, error) {
	var remoteStateComparable any
	var remoteDiff []structdiff.Change
	if remoteState != nil {
		var err error
		remoteStateComparable, err = adapter.RemapState(remoteState)
		if err != nil {
			return nil, nil, fmt.Errorf("interpreting remote state id=%q: %w", id, err)
		}

		// Compact the remapped remote on the same fields, so a hashed_fields field
		// is a hash on all three sides of the diff (saved, local, remote)
		remoteStateComparable, err = dresources.CompactState(adapter.ResourceConfig(), remoteStateComparable)
		if err != nil {
			return nil, nil, fmt.Errorf("compacting remote state id=%q: %w", id, err)
		}

		remoteDiff, err = structdiff.GetStructDiff(remoteStateComparable, localState, adapter.KeyedSlices())
		if err != nil {
			return nil, nil, fmt.Errorf("diffing remote state: %w", err)
		}
	}

	if adopting {
		// There is no previously managed config; compare the first desired state
		// against the remote assignments, including principals to revoke.
		savedState = remoteStateComparable
	}

	localDiff, err := structdiff.GetStructDiff(savedState, localState, adapter.KeyedSlices())
	if err != nil {
		return nil, nil, fmt.Errorf("diffing local state: %w", err)
	}

	changes, err := prepareChanges(ctx, adapter, localDiff, remoteDiff, savedState, remoteStateComparable)
	if err != nil {
		return nil, nil, err
	}

	err = addPerFieldActions(ctx, adapter, policies, changes, localValue, remoteState, parentRenames)
	if err != nil {
		return nil, nil, fmt.Errorf("classifying changes: %w", err)
	}
	return changes, remoteStateComparable, nil
}

func prepareChanges(ctx context.Context, adapter *dresources.Adapter, localDiff, remoteDiff []structdiff.Change, oldState, remoteState any) (deployplan.Changes, error) {
	m := make(deployplan.Changes)

	for _, ch := range localDiff {
		e := deployplan.ChangeDesc{
			Old: ch.Old,
			New: ch.New,
		}
		if remoteState != nil {
			// We cannot assume e.Remote is the same as config: if the whole struct is missing, there might be diff entry for parent
			e.Remote, _ = structaccess.Get(remoteState, ch.Path)
		}
		m[ch.Path.String()] = &e
	}

	for _, ch := range remoteDiff {
		entry := m[ch.Path.String()]
		if entry == nil {
			// we have difference for remoteState but not difference for localState
			// from remoteDiff we can find out remote value (ch.Old) and new config value (ch.New) but we don't know oldState value
			oldStateVal, err := structaccess.Get(oldState, ch.Path)
			_, isNotFound := errors.AsType[*structaccess.NotFoundError](err)
			if err != nil && !isNotFound {
				log.Debugf(ctx, "Constructing diff: accessing %q on %T: %s", ch.Path, oldState, err)
			}
			m[ch.Path.String()] = &deployplan.ChangeDesc{
				Old:    oldStateVal,
				New:    ch.New,
				Remote: ch.Old,
			}
		} else {
			entry.Remote = ch.Old
			if !structdiff.IsEqual(entry.New, ch.New) {
				// this is not fatal (may result in unexpected drift or undetected change but not incorrect deploy), but good to log this
				log.Warnf(ctx, "unexpected local and remote diffs at %s (%T, %T)", ch.Path, entry.New, ch.New)
			}
		}
	}

	return m, nil
}

func addPerFieldActions(ctx context.Context, adapter *dresources.Adapter, policies *clusterPolicies, changes deployplan.Changes, newState, remoteState any, parentRenames map[string]*deployplan.ChangeDesc) error {
	cfg := adapter.ResourceConfig()
	generatedCfg := adapter.GeneratedResourceConfig()

	var toDrop []string

	for pathString, ch := range changes {
		path, err := structpath.ParsePath(pathString)
		if err != nil {
			return err
		}
		recreateReason, recreate := findRecreateRule(path, ch, cfg.RecreateOnChanges)
		if !recreate {
			recreateReason, recreate = findRecreateRule(path, ch, generatedCfg.RecreateOnChanges)
		}
		// An empty immutable object can select a trigger. Empty slices and maps are omitted
		// from saved state, so their apparent presence changes are skipped.
		recreateEmptyStructChange := recreate &&
			(isEmptyStruct(reflect.ValueOf(ch.Old)) || isEmptyStruct(reflect.ValueOf(ch.New))) &&
			!structdiff.IsEqual(ch.Old, ch.New) &&
			!cfg.IsBackendDefault(path, ch.New) &&
			!generatedCfg.IsBackendDefault(path, ch.New)

		// Config never sets the internal ID; the framework records it from the remote state.
		if adapter.IsInternalIDField(path) {
			ch.Action = deployplan.Skip
			ch.Reason = deployplan.ReasonInternalID
			continue
		}

		// RemoteAlreadySet only holds when ch.Remote is a real remote value we can compare
		// against ch.New. Skip it for fields whose remote value is fabricated and thus
		// meaningless: declared ignore_remote_changes (present in RemoteType but read back
		// backend-managed/input-only), or absent from RemoteType (a guaranteed-nil
		// placeholder, since RemapState is a dumb copy). Otherwise a coincidental
		// new == remote (both nil, say) wrongly skips a real local change.
		if structdiff.IsEqual(ch.Remote, ch.New) && !ignoreRemoteChanges(cfg, generatedCfg, path) && !isFieldMissingInRemote(adapter, path) {
			ch.Action = deployplan.Skip
			ch.Reason = deployplan.ReasonRemoteAlreadySet
		} else if allEmptyChange(ch) && !recreateEmptyStructChange {
			ch.Action = deployplan.Skip
			ch.Reason = deployplan.ReasonEmpty
		} else if reason, ok := shouldSkip(cfg, path, ch); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
		} else if reason, ok := shouldSkip(generatedCfg, path, ch); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
		} else if action, reason, ok := classifyIDField(cfg, path, ch); ok {
			ch.Action = action
			ch.Reason = reason
			// classifyIDField returns Update only for a rename of an updatable_id_fields field.
			ch.ChangesID = action == deployplan.Update
			if action == deployplan.Recreate && followsParentRename(adapter, path, parentRenames[pathString], ch) {
				ch.Action = deployplan.Update
				ch.ChangesID = true
				ch.Reason = deployplan.ReasonParentRenamed
			}
		} else if action, reason, ok := classifyIDField(generatedCfg, path, ch); ok {
			ch.Action = action
			ch.Reason = reason
			ch.ChangesID = action == deployplan.Update
		} else if reason, ok := shouldSkipBackendDefault(cfg, path, ch); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
		} else if reason, ok := shouldSkipBackendDefault(generatedCfg, path, ch); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
		} else if reason, ok := shouldSkipNormalized(cfg, path, ch); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
		} else if reason, ok := shouldSkipNormalized(generatedCfg, path, ch); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
		} else if isFieldMissingInRemote(adapter, path) && structdiff.IsEqual(ch.Old, ch.New) {
			ch.Action = deployplan.Skip
			ch.Reason = deployplan.ReasonMissingInRemote
			// remote_addition is the broadest skip (any config-absent remote field inside a gated
			// object), so it runs after every more specific skip classifier above. It MUST stay
			// above recreate: a policy-supplied field must not trigger a delete+create. And after
			// backend_default (both share the Old==nil,New==nil,Remote!=nil shape) so known defaults
			// keep their own reason for config-remote-sync (#6631). See shouldSkipRemoteAddition.
		} else if reason, details, ok := shouldSkipRemoteAddition(ctx, cfg, policies, path, ch, newState, remoteState); ok {
			ch.Action = deployplan.Skip
			ch.Reason = reason
			ch.ReasonDetails = details
		} else if recreate {
			ch.Action, ch.Reason = recreateOrBackendDefault(ch, recreateReason)
		} else {
			ch.Action = deployplan.Update
		}

		if adapter.HasOverrideChangeDesc() {
			savedAction := ch.Action
			savedReason := ch.Reason

			err = adapter.OverrideChangeDesc(ctx, path, ch, remoteState)
			if err != nil {
				return fmt.Errorf("internal error: failed to classify change: %w", err)
			}

			if savedAction != ch.Action && savedReason == ch.Reason {
				// ch.Action was changed but not Reason field; set it to "custom"
				ch.Reason = deployplan.ReasonCustom
			}
			if ch.Action != deployplan.Update {
				// An override that skips or recreates the field leaves no ID change to apply.
				ch.ChangesID = false
			}
		}

		// The backend has the config's value; if the state does not, as after an update that applied
		// but was not recorded, applying records it without calling the backend. After the override,
		// which sees the skip it always saw: some act on updates only or return early on a skip
		// (experiment's name alias, cluster's unmanaged libraries) and would otherwise turn this into
		// a skip of their own, which records nothing. An override that keeps the skip's reason keeps
		// the recording; one that sets its own decides.
		if ch.Action == deployplan.Skip && ch.Reason == deployplan.ReasonRemoteAlreadySet && !structdiff.IsEqual(ch.Old, ch.New) {
			ch.Action = deployplan.Update
			ch.StateOnly = true
		}

		// Omitting lifecycle.started leaves the resource as it is: no request starts, stops or
		// updates it for that, so dropping a saved value is only recorded.
		if ch.Action == deployplan.Update && dropsStarted(pathString, ch) {
			ch.StateOnly = true
			ch.Reason = deployplan.ReasonStartedOmitted
		}

		if ch.Reason == deployplan.ReasonDrop {
			toDrop = append(toDrop, pathString)
		}
	}

	for _, key := range toDrop {
		delete(changes, key)
	}

	return nil
}

// dropsStarted reports whether ch, at path, drops a saved lifecycle.started from the config: the
// only field a StateLifecycle holds. Setting it to false is a change, not a drop.
func dropsStarted(path string, ch *deployplan.ChangeDesc) bool {
	switch path {
	case "lifecycle.started":
		return ch.New == nil && ch.Old != nil
	case "lifecycle":
		return startedOf(ch.New) == nil && startedOf(ch.Old) != nil
	}
	return false
}

// startedOf returns the started field of a StateLifecycle, or nil for any other value.
func startedOf(v any) *bool {
	switch v := v.(type) {
	case dresources.StateLifecycle:
		return v.Started
	case *dresources.StateLifecycle:
		if v != nil {
			return v.Started
		}
	}
	return nil
}

func ignoreRemoteChanges(cfg1, cfg2 *dresources.ResourceLifecycleConfig, path *structpath.PathNode) bool {
	if _, ok := findMatchingRule(path, cfg1.IgnoreRemoteChanges); ok {
		return true
	}

	if _, ok := findMatchingRule(path, cfg2.IgnoreRemoteChanges); ok {
		return true
	}

	return false
}

// isFieldMissingInRemote reports whether path exists in StateType but is absent from RemoteType.
// Such fields are accepted by the API on write but not returned by GET.
//
// Because RemapState is a dumb subset copy (see the "RemapState is a dumb copy" section in
// dresources/README.md), a field absent from RemoteType is always nil/zero in the remapped
// remote state the planner compares against (ch.Remote): there is nothing for RemapState to
// copy it from, so it can never appear. That guarantee is what makes this a sound signal that
// the field's remote value is meaningless. Fields the API returns under a different path are
// added to RemoteType and populated in DoRead, so they are NOT missing here and keep their
// real remote value.
func isFieldMissingInRemote(adapter *dresources.Adapter, path *structpath.PathNode) bool {
	if structaccess.ValidatePath(adapter.StateType(), path) != nil {
		return false
	}
	return structaccess.ValidatePath(adapter.RemoteType(), path) != nil
}

func findMatchingRule(path *structpath.PathNode, rules []dresources.FieldRule) (string, bool) {
	for _, r := range rules {
		if path.HasPatternPrefix(r.Field) {
			return r.Reason, true
		}
	}
	return "", false
}

// findRecreateRule matches recreate rules in both directions: the usual descendant
// match, plus a rule on foo.bar matching a change recorded at foo, because a whole
// block added or removed is one block-level change and the field the rule names can
// be part of it. Only recreate uses this: a whole block that merely contains a leaf
// named by a suppressing rule (ignore_remote/ignore_local, backend_default, normalize)
// is still a real change, so those keep the descendant-only findMatchingRule.
func findRecreateRule(path *structpath.PathNode, ch *deployplan.ChangeDesc, rules []dresources.FieldRule) (string, bool) {
	for _, r := range rules {
		if matchesRecreateRule(path, ch, r.Field) {
			return r.Reason, true
		}
	}
	return "", false
}

func matchesRecreateRule(path *structpath.PathNode, ch *deployplan.ChangeDesc, pattern *structpath.PatternNode) bool {
	if !dresources.MatchesFieldRuleBidirectional(path, pattern) {
		return false
	}
	if path.Len() >= pattern.Len() {
		return true
	}
	// The change is at a parent of the rule's field. Adding a block that leaves the
	// immutable field unset (config without auto_capture_config on a serving endpoint)
	// updates in place instead of deleting the resource. A value only the remote has is
	// left in place, as recreateOrBackendDefault does once the block is saved. Removing
	// a block still recreates: an update would have to unset it, which APIs such as the
	// serving endpoint config one don't support. A remote-only change keeps the match
	// too, so recreateOrBackendDefault decides it.
	if !isNil(ch.Old) || isNil(ch.New) {
		return true
	}
	rest, ok := wildcardFreeSuffix(pattern, path.Len())
	if !ok {
		// The field is under a list or map wildcard; it can't be read with one path.
		return true
	}
	// Get treats an omitted field as nil and keeps an explicit zero (ForceSendFields)
	// as set, so `ingest_from_uc_foreign_catalog: false` recreates like it does when
	// added to a saved block.
	value, err := structaccess.Get(ch.New, rest)
	if _, notFound := errors.AsType[*structaccess.NotFoundError](err); notFound {
		return false
	}
	if err != nil {
		return true
	}
	if isNil(value) {
		return false
	}
	// The field is set, but the remote may already have that value (a bound resource,
	// or one whose state was lost): then the immutable field does not change.
	if isNil(ch.Remote) {
		return true
	}
	remoteValue, err := structaccess.Get(ch.Remote, rest)
	return err != nil || !structdiff.IsEqual(remoteValue, value)
}

// wildcardFreeSuffix returns the part of pattern after its first n components,
// as a path, or false if that part has a wildcard.
func wildcardFreeSuffix(pattern *structpath.PatternNode, n int) (*structpath.PathNode, bool) {
	for _, node := range pattern.AsSlice()[n:] {
		if node.DotStar() || node.BracketStar() {
			return nil, false
		}
	}
	return (*structpath.PathNode)(pattern).SkipPrefix(n), true
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}

func shouldSkip(cfg *dresources.ResourceLifecycleConfig, path *structpath.PathNode, ch *deployplan.ChangeDesc) (string, bool) {
	if cfg == nil {
		return "", false
	}
	if reason, ok := findMatchingRule(path, cfg.IgnoreLocalChanges); ok && !structdiff.IsEqual(ch.Old, ch.New) {
		return reason, true
	}
	if reason, ok := findMatchingRule(path, cfg.IgnoreRemoteChanges); ok && structdiff.IsEqual(ch.Old, ch.New) {
		return reason, true
	}
	return "", false
}

// classifyIDField decides the action for a field that composes the resource's
// name-based ID, in one place so the remote-only-vs-local rule does not depend on
// ordering elsewhere in the ladder. Returns ok=false if the path is not such a field.
//
//   - Remote-only difference (Old==New): the resource was just fetched by that ID,
//     so a differing remote value can only be backend normalization (e.g. UC
//     lowercasing) — a real out-of-band rename would 404 and is handled as
//     resource-gone. Skip.
//   - Local change: provided_id_fields recreate (delete + create); updatable_id_fields
//     rename with an update that changes the ID (DoUpdateWithID).
func classifyIDField(cfg *dresources.ResourceLifecycleConfig, path *structpath.PathNode, ch *deployplan.ChangeDesc) (deployplan.ActionType, string, bool) {
	if cfg == nil {
		return deployplan.Undefined, "", false
	}
	localChange := !structdiff.IsEqual(ch.Old, ch.New)
	if reason, ok := findMatchingRule(path, cfg.ProvidedIDRules()); ok {
		if localChange {
			return deployplan.Recreate, reason, true
		}
		return deployplan.Skip, reason, true
	}
	if reason, ok := findMatchingRule(path, cfg.UpdatableIDFields); ok {
		if localChange {
			return deployplan.Update, reason, true
		}
		return deployplan.Skip, reason, true
	}
	return deployplan.Undefined, "", false
}

// parentRenames returns the fields of resourceKey whose whole value is a reference to a
// field that the referenced resource renames in this plan (a change with ChangesID), keyed by
// field path, with the referenced change as the value.
func (b *DeploymentBundle) parentRenames(resourceKey string) (map[string]*deployplan.ChangeDesc, error) {
	sv, ok := b.StateCache.Load(resourceKey)
	if !ok {
		return nil, fmt.Errorf("internal error: no state cache entry found for %q", resourceKey)
	}

	result := make(map[string]*deployplan.ChangeDesc)
	for fieldPath, refString := range sv.Refs {
		targetKey, targetField, ok, err := pureRefTarget(refString)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		change, err := b.renameChange(targetKey, targetField.String())
		if err != nil {
			return nil, err
		}
		if change != nil {
			result[fieldPath] = change
		}
	}
	return result, nil
}

// renameChange returns the change to field of resourceKey if it changes the resource's ID, nil otherwise.
func (b *DeploymentBundle) renameChange(resourceKey, field string) (*deployplan.ChangeDesc, error) {
	entry, err := b.Plan.ReadLockEntry(resourceKey)
	if err != nil {
		return nil, err
	}
	defer b.Plan.ReadUnlockEntry(resourceKey)

	// A missing entry is reported by resolveReferences.
	if entry == nil || !entry.ChangesID {
		return nil, nil
	}
	change := entry.Changes[field]
	if change == nil || !change.ChangesID {
		return nil, nil
	}
	return change, nil
}

// addParentMoves handles a recreate of a resource whose parent, as recorded in its state's
// depends_on, is renamed in the same plan. The backend moves the resource along with the parent,
// so the recreate has to delete it at the ID the rename gives it, after the rename: the entry's ID
// is set to that ID and the entry depends on the parent. The config may no longer reference the
// parent (the resource moves to another one), which is why the parent comes from the state.
func (b *DeploymentBundle) addParentMoves(plan *deployplan.Plan) error {
	for resourceKey, entry := range plan.Plan {
		if entry.Action != deployplan.Recreate || entry.ID != "" {
			continue
		}
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return err
		}
		if !adapter.HasIDFromState() {
			continue
		}
		dbentry, ok := b.StateDB.GetResourceEntry(resourceKey)
		if !ok {
			continue
		}
		state, err := parseState(adapter.StateType(), dbentry.State)
		if err != nil {
			return fmt.Errorf("%s: interpreting state: %w", resourceKey, err)
		}

		refTypes, _ := b.refTypes.Load(resourceKey)
		var parents []deployplan.DependsOnEntry
		for _, dep := range dbentry.DependsOn {
			rename, err := b.dependencyRename(dep.Label)
			if err != nil {
				return fmt.Errorf("%s: %w", resourceKey, err)
			}
			if rename == nil {
				continue
			}
			parentType := config.GetResourceTypeFromKey(dep.Node)
			for pathString, ch := range entry.Changes {
				// Only a field referencing a resource of the parent's type followed it (schema_name for a
				// schema); another one that merely had the same value did not.
				if types, ok := refTypes.(map[string]string); !ok || types[pathString] != parentType {
					continue
				}
				if !structdiff.IsEqual(ch.Old, rename.Old) {
					continue
				}
				path, err := structpath.ParsePath(pathString)
				if err != nil {
					return err
				}
				// Only a field naming the parent moves with it: the resource's own name stays its own,
				// even when it references the parent's.
				if !isParentIDField(adapter, path) {
					continue
				}
				if err := structaccess.Set(state, path, rename.New); err != nil {
					return fmt.Errorf("%s: setting %s: %w", resourceKey, pathString, err)
				}
				parents = append(parents, dep)
			}
		}
		if len(parents) == 0 {
			continue
		}

		id, err := adapter.IDFromState(state)
		if err != nil {
			return fmt.Errorf("%s: %w", resourceKey, err)
		}
		if id == dbentry.ID {
			continue
		}
		entry.ID = id
		for _, parent := range parents {
			if !slices.ContainsFunc(entry.DependsOn, func(d deployplan.DependsOnEntry) bool { return d.Node == parent.Node }) {
				entry.DependsOn = append(entry.DependsOn, parent)
			}
		}
	}
	return nil
}

// isParentIDField reports whether path is one of the resource's parent ID fields (see
// ResourceLifecycleConfig.ParentIDFields).
func isParentIDField(adapter *dresources.Adapter, path *structpath.PathNode) bool {
	_, ok := findMatchingRule(path, adapter.ResourceConfig().ParentIDFields)
	return ok
}

// otherInternalID returns the internal ID of remote, read at the recorded ID, if it is another
// object than the one savedState records: someone else's, created under the name ours had after
// ours was renamed away, or ours deleted and created again outside the bundle. It is "" when the
// resource is ours, or when either side has no internal ID to compare. Only a resource a rename can
// move (see findsMoved) is told apart this way; for one that stays at its ID, such as a postgres
// project, another internal ID there is the bundle's, recreated, and recorded as stale instead (see
// staleInternalID).
func otherInternalID(adapter *dresources.Adapter, savedState, remote any) (string, error) {
	if !findsMoved(adapter) || remote == nil {
		return "", nil
	}
	saved, err := adapter.InternalID(savedState)
	if err != nil || saved == "" {
		return "", err
	}
	remapped, err := adapter.RemapState(remote)
	if err != nil {
		return "", err
	}
	found, err := adapter.InternalID(remapped)
	if err != nil || found == saved {
		return "", err
	}
	return found, nil
}

// otherObjectMessage describes the object at the recorded ID id, whose internal ID is otherID and
// not the one savedState records. Callers add the advice, because a resource deleted and created
// again out of band looks the same.
func otherObjectMessage(adapter *dresources.Adapter, id string, savedState any, otherID string) string {
	saved, _ := adapter.InternalID(savedState)
	return fmt.Sprintf("id=%q holds another object: its %s is %q, not %q as recorded",
		id, adapter.ResourceConfig().InternalIDField, otherID, saved)
}

// otherObjectDeployAdvice follows otherObjectMessage for a resource in the config. The bundle's own
// may still exist under another name (renamed out of band), which findMoved takes once the config
// names it. Bind needs a free state entry, hence unbind first.
const otherObjectDeployAdvice = "If the bundle's was renamed outside the bundle, set its name in the config to the new one. If this object is the bundle's (deleted and created again outside the bundle), run 'bundle deployment unbind' and then 'bundle deployment bind' to manage it again."

// otherObjectDeleteAdvice follows otherObjectMessage for a resource being deleted: its state entry
// is dropped, and it may no longer be in the config, so binding it is not an option. It is told
// only when findByInternalID and findInMovedParents did not find the bundle's own elsewhere.
const otherObjectDeleteAdvice = "If it is the bundle's (deleted and created again outside the bundle), delete it outside the bundle."

// findInMovedParents handles a Delete of a resource not found at its recorded ID (Gone) while its
// parent was found at another ID in this plan: renamed out of band (see findMoved and
// findByInternalID). Only a resource that lives in a UC parent (ParentIDFields, MovesWithParent)
// moves with it, so it is looked for under the parent's new ID, and searched for there by its
// internal ID if another name holds it (a volume, see searchUnderMovedParent). It is deleted there
// as itself only if it has its recorded internal ID. Otherwise, under a parent that is deleted, it
// is marked WithParent, found or not (a 404 cannot tell a resource renamed too from one deleted): no
// delete is sent for it, but approval and lifecycle.prevent_destroy see that the parent's delete
// takes it along. One that the search did not find in the parent, or that has ParentIDFields,
// cannot be renamed by itself (a secret) and is missing, was deleted: it stays Gone. Under a parent that stays, it stays
// Gone: what is there without its internal ID to check (a model, a feature) may be another object
// created under the name, so it is left in place with a warning. A MovesWithParent resource still
// found at its recorded ID, and not under the parent's new one, is deleted at its recorded ID, in
// case its type does not follow the parent's rename.
func (b *DeploymentBundle) findInMovedParents(ctx context.Context, plan *deployplan.Plan) error {
	parents, err := b.movedParents(plan)
	if err != nil || len(parents) == 0 {
		return err
	}

	// A verified child is a parent for deeper ones (a resource in a volume, should one exist), so the
	// shallower resources go first.
	keys := slices.Collect(maps.Keys(plan.Plan))
	slices.SortFunc(keys, func(x, y string) int {
		return cmp.Or(
			cmp.Compare(strings.Count(b.StateDB.GetResourceID(x), "."), strings.Count(b.StateDB.GetResourceID(y), ".")),
			cmp.Compare(x, y),
		)
	})

	for _, resourceKey := range keys {
		entry := plan.Plan[resourceKey]
		if entry.Action != deployplan.Delete || entry.ID != "" || (entry.StateOnly && !entry.Gone) {
			continue
		}
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return err
		}
		dbentry, ok := b.StateDB.GetResourceEntry(resourceKey)
		if !ok {
			continue
		}
		if !entry.Gone && entry.RemoteState != nil && hasRecordedInternalID(adapter, dbentry) {
			// Verified at its recorded ID by its internal ID (see findDeleteTarget): it did not move.
			continue
		}
		if config := adapter.ResourceConfig(); len(config.ParentIDFields) == 0 && !config.MovesWithParent {
			// Not a resource that lives in a UC parent and moves with it: an ID that looks like a full
			// name under the parent's (a secret scope named main.s.x) says nothing about where it is,
			// found or Gone.
			continue
		}
		parent, id := underMovedParent(parents, dbentry.ID)
		if parent == nil {
			continue
		}
		if readErr, ok := b.recordedReadErrors.Load(resourceKey); ok {
			// It may still be at its recorded ID, where a delete has to go, or under the parent's new
			// one: the parent's delete would take it along, or not.
			return fmt.Errorf("%s: cannot tell whether it is still at its recorded id=%q, as its parent was renamed out of band: %w", resourceKey, dbentry.ID, readErr.(error))
		}
		remote, verified, missing, otherID, err := b.readUnderMovedParent(ctx, adapter, dbentry, id)
		other := otherID != ""
		if err != nil {
			return fmt.Errorf("%s: %w", resourceKey, err)
		}
		searched := false
		if missing || other {
			// Renamed inside the parent too, perhaps: look for it there by its internal ID.
			var foundID string
			foundID, remote, searched, err = searchUnderMovedParent(ctx, adapter, dbentry, parent.id)
			if err != nil {
				return fmt.Errorf("%s: %w", resourceKey, err)
			}
			if foundID != "" {
				id, verified, missing, other = foundID, true, false, false
			}
		}
		if !entry.Gone && entry.RemoteState != nil && remote == nil && !verified && adapter.ResourceConfig().MovesWithParent {
			// Still at its recorded ID, and not under the parent's new one: in case its type does not
			// follow the parent's rename (only those with ParentIDFields are known to), it is deleted
			// there, as for a parent that was not renamed.
			continue
		}
		// Whatever is at the recorded ID now is not in the bundle's parent, so it is never the target.
		entry.Gone = true
		entry.RemoteState = nil
		switch {
		case verified:
			entry.ID = id
			entry.RemoteState = remote
			entry.Gone = false
			if adapter.HasIDFromState() {
				parents = append(parents, &movedParent{key: resourceKey, recordedID: dbentry.ID, id: id, deleted: true})
			}
		case missing && len(adapter.ResourceConfig().UpdatableIDFields) == 0 && len(adapter.ResourceConfig().ParentIDFields) > 0:
			// It cannot be renamed by itself (a secret): missing at the name the parent's rename gave
			// it, it was deleted, and the parent's delete takes nothing of it along. Not so for a
			// MovesWithParent resource: its ID can name another object that can be renamed (a quality
			// monitor's is its table's name).
			continue
		case (missing || other) && searched:
			// Not in the parent under any name (see searchUnderMovedParent): deleted, or moved out of
			// it, where the parent's delete does not take it along. Another object at its name may be
			// the bundle's, deleted and created again, which the parent's delete takes along: as at a
			// recorded ID (see findDeleteTarget), lifecycle.prevent_destroy still blocks it.
			b.noteOtherObject(resourceKey, adapter, dbentry, id, otherID)
			continue
		case parent.deleted:
			// Not verified, or not found: a 404 cannot tell a resource renamed too (or moved by the
			// parent's rename and then renamed) from one deleted, with or without an internal ID. The
			// parent's delete removes it if it is there, so it is listed with it.
			entry.Gone = false
			entry.WithParent = parent.key
		default:
			b.noteOtherObject(resourceKey, adapter, dbentry, id, otherID)
			if remote != nil {
				logdiag.LogDiag(ctx, diag.Warningf("%s: found at id=%q under its renamed parent, but without an internal ID to check that it is the bundle's, so no delete is sent for it, and its entry is dropped from the deployment state. If it is the bundle's, delete it outside the bundle.",
					resourceKey, id)[0])
			}
			continue
		}
		if parent.deleted && !slices.ContainsFunc(entry.DependsOn, func(d deployplan.DependsOnEntry) bool { return d.Node == parent.key }) {
			// Ordered with its parent (see makeGraph), and selected with it (see FilterToSelected),
			// also when the config named the parent literally.
			entry.DependsOn = append(entry.DependsOn, deployplan.DependsOnEntry{Node: parent.key})
		}
	}
	return nil
}

// noteOtherObject records, for warnOtherObjects, that the object at id under a renamed parent is
// another one than the resource recorded in dbentry (otherID is its internal ID; empty if none).
func (b *DeploymentBundle) noteOtherObject(resourceKey string, adapter *dresources.Adapter, dbentry dstate.ResourceEntry, id, otherID string) {
	if otherID == "" {
		return
	}
	if state, err := parseState(adapter.StateType(), dbentry.State); err == nil {
		b.otherObjects.Store(resourceKey, otherObjectMessage(adapter, id, state, otherID))
	}
}

// keepManagedFoundTargets sends no delete to an ID the plan found a resource at after a rename out
// of band (see findByInternalID and findInMovedParents) when an entry the plan keeps manages that
// ID, or something inside it that the delete would take along: a resource bound to another key
// after the rename, a key renamed, or a resource the config puts in the found parent. Such a delete
// only drops its state entry, as before the resource was looked for, and so do the resources listed
// as going with it (WithParent).
func (b *DeploymentBundle) keepManagedFoundTargets(ctx context.Context, plan *deployplan.Plan) error {
	type liveEntry struct {
		key string
		// ids are the IDs it may have: in the plan, recorded, and from the config.
		ids []string
		// inParent: its type lives in a UC parent (ParentIDFields, MovesWithParent), so a parent's
		// delete takes it along.
		inParent bool
		// parents are the parents its config puts it in: its ParentIDFields joined (main.s), or a
		// parent field such as a service's schemas/main.s.
		parents []string
		// names are the literal starts of its full names in the config (a feature spec's name), up
		// to a reference not resolved yet.
		names []string
	}
	var live []liveEntry
	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[key]
		if entry.Action == deployplan.Delete {
			continue
		}
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			return err
		}
		cfg := adapter.ResourceConfig()
		l := liveEntry{key: key, inParent: len(cfg.ParentIDFields) > 0 || cfg.MovesWithParent}
		for _, id := range []string{entry.ID, b.StateDB.GetResourceID(key)} {
			if id != "" {
				l.ids = append(l.ids, id)
			}
		}
		sv, ok := b.StateCache.Load(key)
		if ok && adapter.HasIDFromState() && !hasUnresolvedIDField(adapter, sv) {
			if id, err := adapter.IDFromState(sv.Value); err == nil && id != "" {
				l.ids = append(l.ids, id)
			}
		}
		if ok && l.inParent {
			fieldValue := func(rule dresources.FieldRule) string {
				field, isKey := rule.Field.StringKey()
				if !isKey {
					return ""
				}
				value, err := structaccess.GetByString(sv.Value, field)
				if text, isString := value.(string); err == nil && isString {
					return text
				}
				return ""
			}
			var parentParts []string
			for _, rule := range cfg.ParentIDFields {
				parentParts = append(parentParts, fieldValue(rule))
			}
			if parent := strings.Join(parentParts, "."); len(parentParts) > 0 && !slices.Contains(parentParts, "") && !strings.Contains(parent, "${") {
				l.parents = append(l.parents, parent)
			}
			for _, rule := range cfg.ProvidedIDFields {
				value := fieldValue(rule)
				if parent, isParent := strings.CutPrefix(value, "schemas/"); isParent {
					if !strings.Contains(parent, "${") {
						l.parents = append(l.parents, parent)
					}
				} else if literal, _, _ := strings.Cut(value, "${"); literal != "" {
					l.names = append(l.names, literal)
				}
			}
		}
		live = append(live, l)
	}
	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[key]
		found := entry.ID
		recorded := b.StateDB.GetResourceID(key)
		if entry.Action != deployplan.Delete || found == "" || strings.EqualFold(found, recorded) {
			continue
		}
		resourceType := config.GetResourceTypeFromKey(key)
		idx := slices.IndexFunc(live, func(l liveEntry) bool {
			sameType := config.GetResourceTypeFromKey(l.key) == resourceType
			if slices.ContainsFunc(l.ids, func(id string) bool {
				if sameType && strings.EqualFold(id, found) {
					return true
				}
				// Inside the found ID now, or inside the recorded one, which the rename moved there.
				return l.inParent && (hasFoldPrefix(id, found+".") || (recorded != "" && hasFoldPrefix(id, recorded+".")))
			}) {
				return true
			}
			// The config puts it in the found ID: a parent equal to it or inside it, or a full name
			// inside it (one equal to it names a sibling).
			return slices.ContainsFunc(l.parents, func(parent string) bool {
				return strings.EqualFold(parent, found) || hasFoldPrefix(parent, found+".")
			}) || slices.ContainsFunc(l.names, func(name string) bool {
				return hasFoldPrefix(name, found+".")
			})
		})
		if idx < 0 {
			continue
		}
		logdiag.LogDiag(ctx, diag.Warningf("%s: found at id=%q after a rename outside the bundle, but %s manages it or is in it, so no delete is sent for it, and its entry is dropped from the deployment state. A resource the rename moved there is no longer at its recorded ID: to keep managing it, run 'bundle deployment bind' for it.",
			key, found, strings.TrimPrefix(live[idx].key, "resources."))[0])
		entry.ID = ""
		entry.RemoteState = nil
		entry.Gone = true
		for _, child := range plan.Plan {
			if child.WithParent == key {
				child.WithParent = ""
				child.Gone = true
			}
		}
	}
	return nil
}

// hasFoldPrefix reports whether name starts with prefix, ignoring case, as UC full names do.
func hasFoldPrefix(name, prefix string) bool {
	return len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix)
}

// movedParent is a UC resource this plan found at another ID than its recorded one.
type movedParent struct {
	key        string
	recordedID string
	id         string
	// deleted reports whether the plan deletes it there, taking everything in it along.
	deleted bool
}

// movedParents returns the UC resources (their ID is a full name, see IDFromState) the plan found at
// another ID than their recorded one: deleted there (findByInternalID), or re-keyed (findMoved).
func (b *DeploymentBundle) movedParents(plan *deployplan.Plan) ([]*movedParent, error) {
	var parents []*movedParent
	for _, key := range slices.Sorted(maps.Keys(plan.Plan)) {
		entry := plan.Plan[key]
		if entry.ID == "" || entry.Action == deployplan.Recreate || (entry.Action == deployplan.Delete && entry.Gone) {
			continue
		}
		adapter, err := b.getAdapterForKey(key)
		if err != nil {
			return nil, err
		}
		recordedID := b.StateDB.GetResourceID(key)
		if !adapter.HasIDFromState() || recordedID == "" || strings.EqualFold(recordedID, entry.ID) {
			continue
		}
		parents = append(parents, &movedParent{key: key, recordedID: recordedID, id: entry.ID, deleted: entry.Action == deployplan.Delete})
	}
	return parents, nil
}

// underMovedParent returns the parent whose recorded ID is the longest prefix of id (main.s for
// main.s.v), and id under the parent's new ID (main.t.v); nil if there is none. UC full names are
// case-insensitive, and the bundle can record a child in config case and its parent in UC's lower case.
func underMovedParent(parents []*movedParent, id string) (*movedParent, string) {
	var best *movedParent
	for _, parent := range parents {
		prefix := parent.recordedID + "."
		if len(id) > len(prefix) && strings.EqualFold(id[:len(prefix)], prefix) && (best == nil || len(parent.recordedID) > len(best.recordedID)) {
			best = parent
		}
	}
	if best == nil {
		return nil, ""
	}
	return best, best.id + "." + id[len(best.recordedID)+1:]
}

// readUnderMovedParent reads the resource recorded in dbentry at id, under its parent's new ID. It
// returns what it read there (nil if nothing, or if the read is forbidden), whether that is
// verified (it has the recorded internal ID), whether the read found nothing there (missing), and
// the internal ID of another object there (otherID), which is not returned. A read that fails other
// than with a missing resource or a permission error fails the plan.
func (b *DeploymentBundle) readUnderMovedParent(ctx context.Context, adapter *dresources.Adapter, dbentry dstate.ResourceEntry, id string) (remote any, verified, missing bool, otherID string, err error) {
	savedInternalID := ""
	if hasRecordedInternalID(adapter, dbentry) {
		state, err := parseState(adapter.StateType(), dbentry.State)
		if err != nil {
			return nil, false, false, "", fmt.Errorf("interpreting state: %w", err)
		}
		if savedInternalID, err = adapter.InternalID(state); err != nil {
			return nil, false, false, "", err
		}
	}
	remote, err = retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
		return adapter.DoRead(ctx, id)
	})
	if err != nil {
		if apierr.IsMissing(err) {
			return nil, false, true, "", nil
		}
		return nil, false, false, "", ignoreMissingOrForbidden(ctx, err, fmt.Sprintf("reading id=%q under its renamed parent", id))
	}
	if savedInternalID == "" {
		return remote, false, false, "", nil
	}
	remapped, err := adapter.RemapState(remote)
	if err != nil {
		return nil, false, false, "", err
	}
	found, err := adapter.InternalID(remapped)
	if err != nil {
		return nil, false, false, "", err
	}
	if found != savedInternalID {
		return nil, false, false, found, nil
	}
	return remote, true, false, "", nil
}

// searchUnderMovedParent looks for the resource recorded in dbentry by its internal ID under its
// parent's new ID parentID: searchByInternalID, with the parent fields of the recorded state set
// from parentID.
func searchUnderMovedParent(ctx context.Context, adapter *dresources.Adapter, dbentry dstate.ResourceEntry, parentID string) (id string, remote any, searched bool, err error) {
	if !adapter.HasFindByInternalID() || !hasRecordedInternalID(adapter, dbentry) {
		return "", nil, false, nil
	}
	state, err := parseState(adapter.StateType(), dbentry.State)
	if err != nil {
		return "", nil, false, fmt.Errorf("interpreting state: %w", err)
	}
	fields := adapter.ResourceConfig().ParentIDFields
	parts := strings.Split(parentID, ".")
	if len(parts) != len(fields) {
		return "", nil, false, nil
	}
	for i, rule := range fields {
		key, ok := rule.Field.StringKey()
		if !ok {
			return "", nil, false, nil
		}
		if err := structaccess.SetByString(state, key, parts[i]); err != nil {
			return "", nil, false, err
		}
	}
	return searchByInternalID(ctx, adapter, state, "")
}

// hasRecordedInternalID reports whether the state in dbentry has the resource's internal ID.
func hasRecordedInternalID(adapter *dresources.Adapter, dbentry dstate.ResourceEntry) bool {
	if !adapter.HasInternalID() || len(dbentry.State) == 0 {
		return false
	}
	state, err := parseState(adapter.StateType(), dbentry.State)
	if err != nil {
		return false
	}
	id, err := adapter.InternalID(state)
	return err == nil && id != ""
}

// recordRefTypes records, for each pure-reference field of resourceKey, the type of the resource it
// references, before resolveReferences drops the references (see addParentMoves).
func (b *DeploymentBundle) recordRefTypes(resourceKey string) error {
	sv, ok := b.StateCache.Load(resourceKey)
	if !ok {
		return fmt.Errorf("internal error: no state cache entry found for %q", resourceKey)
	}
	types := make(map[string]string, len(sv.Refs))
	for fieldPath, refString := range sv.Refs {
		targetKey, _, ok, err := pureRefTarget(refString)
		if err != nil {
			return err
		}
		if ok {
			types[fieldPath] = config.GetResourceTypeFromKey(targetKey)
		}
	}
	b.refTypes.Store(resourceKey, types)
	return nil
}

// dependencyRename returns the rename of the field a depends_on label references, nil if the label
// is not a pure reference or that field is not renamed in this plan.
func (b *DeploymentBundle) dependencyRename(label string) (*deployplan.ChangeDesc, error) {
	targetKey, targetField, ok, err := pureRefTarget(label)
	if err != nil || !ok {
		return nil, err
	}
	return b.renameChange(targetKey, targetField.String())
}

// pureRefTarget returns the resource key and field that a pure reference such as
// ${resources.schemas.s.name} points to; ok is false for anything else.
func pureRefTarget(refString string) (string, *structpath.PathNode, bool, error) {
	ref, ok := dynvar.NewRef(dyn.V(refString))
	if !ok || !ref.IsPure() {
		return "", nil, false, nil
	}
	targetPath, err := structpath.ParsePath(ref.References()[0])
	if err != nil {
		return "", nil, false, fmt.Errorf("cannot parse reference %q: %w", refString, err)
	}
	targetKey, targetField := splitResourcePath(targetPath)
	return targetKey, targetField, true, nil
}

// findMoved looks for a resource missing from its recorded ID at the ID its config gives it, where a
// rename can have moved it: the resource or its parent renamed out of band, or by a deploy that
// stopped before re-keying it. What is found there is taken only if its internal ID matches the one
// in savedState, so an unrelated object with the same name is never adopted; the create then fails
// on it instead.
func findMoved(ctx context.Context, adapter *dresources.Adapter, sv *structvar.StructVar, storedID string, savedState any) (string, any, error) {
	if !findsMoved(adapter) || hasUnresolvedIDField(adapter, sv) {
		return "", nil, nil
	}
	savedInternalID, err := adapter.InternalID(savedState)
	if err != nil || savedInternalID == "" {
		return "", nil, err
	}
	id, err := adapter.IDFromState(sv.Value)
	if err != nil || id == storedID {
		return "", nil, err
	}
	remote, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
		return adapter.DoRead(ctx, id)
	})
	if apierr.IsMissing(err) {
		return "", nil, nil
	}
	if err != nil {
		// This read only looks for the resource. Failing it fails nothing: the plan goes on as if
		// it were not there, as it did before this lookup existed.
		log.Warnf(ctx, "looking for a moved resource at id=%q: %s", id, err)
		return "", nil, nil
	}
	if ok, err := hasInternalIDOf(adapter, remote, savedInternalID); err != nil || !ok {
		return "", nil, err
	}
	return id, remote, nil
}

// hasInternalIDOf reports whether remote has the internal ID internalID: it is the resource the
// state records, wherever it is now.
func hasInternalIDOf(adapter *dresources.Adapter, remote any, internalID string) (bool, error) {
	remapped, err := adapter.RemapState(remote)
	if err != nil {
		return false, err
	}
	found, err := adapter.InternalID(remapped)
	return found == internalID, err
}

// warnOtherObjects warns about each Delete that leaves another object in place at its recorded ID
// (see findDeleteTarget), after findInMovedParents had its chance to find the bundle's own.
func (b *DeploymentBundle) warnOtherObjects(ctx context.Context, plan *deployplan.Plan) {
	for _, resourceKey := range slices.Sorted(maps.Keys(plan.Plan)) {
		message, ok := b.otherObjects.Load(resourceKey)
		if !ok || plan.Plan[resourceKey].ID != "" {
			continue
		}
		plan.Plan[resourceKey].OtherObject = true
		logdiag.LogDiag(ctx, diag.Warningf("%s: %s, so no delete is sent for it, and its entry is dropped from the deployment state. %s",
			resourceKey, message, otherObjectDeleteAdvice)[0])
	}
}

// findDeleteTarget returns where to delete a resource with an internal ID, given what a read at its
// recorded ID returned: there if it is ours, else where findByInternalID finds it. An empty ID means
// the recorded one. A nil remote means it is nowhere, except after a read that failed with a
// permission error (readErr), when the caller leaves the delete to the recorded ID, as before.
// Someone else's resource under the name ours had is never the target, and neither is a resource
// whose identity could not be checked: a read that failed for any other reason than a missing
// resource or a permission error fails the plan.
func (b *DeploymentBundle) findDeleteTarget(ctx context.Context, resourceKey string, adapter *dresources.Adapter, id string, remote any, readErr error) (string, any, error) {
	dbentry, _ := b.StateDB.GetResourceEntry(resourceKey)
	if len(dbentry.State) == 0 {
		// Only the ID is recorded: there is no internal ID to check.
		if readErr != nil {
			log.Warnf(ctx, "reading %s id=%q: %s", resourceKey, id, readErr)
		}
		return "", remote, nil
	}
	savedState, err := parseState(adapter.StateType(), dbentry.State)
	if err != nil {
		return "", nil, fmt.Errorf("interpreting state: %w", err)
	}
	if saved, err := adapter.InternalID(savedState); err != nil || saved == "" {
		if readErr != nil {
			log.Warnf(ctx, "reading %s id=%q: %s", resourceKey, id, readErr)
		}
		return "", remote, err
	}
	if readErr != nil {
		if errors.Is(readErr, apierr.ErrPermissionDenied) {
			// What the user cannot read may be another object under the name ours had (whose owner
			// did not grant access): look for ours first. Found nowhere, it is left to the delete
			// call at the recorded ID, as before.
			log.Warnf(ctx, "reading %s id=%q: %s", resourceKey, id, readErr)
			return findByInternalID(ctx, adapter, savedState)
		}
		return "", nil, fmt.Errorf("cannot check that id=%q is still this bundle's: %w", id, readErr)
	}
	otherID, err := otherInternalID(adapter, savedState, remote)
	if err != nil {
		return "", nil, err
	}
	if remote != nil && otherID == "" {
		return "", remote, nil
	}
	movedID, moved, err := findByInternalID(ctx, adapter, savedState)
	if err == nil && moved == nil && otherID != "" {
		// Told after findInMovedParents, which may still find it (see warnOtherObjects).
		b.otherObjects.Store(resourceKey, otherObjectMessage(adapter, id, savedState, otherID))
	}
	return movedID, moved, err
}

// findByInternalID looks for a resource to be deleted that is not at its recorded ID: renamed out of
// band. A plan without config (destroy), or without this resource in it, has no new name to look at,
// as findMoved does, so the resource searches for it (DoFindByInternalID). As in findMoved, what is
// found is taken only if its internal ID matches. A search the user has no permission for finds
// nothing: the delete then goes to the recorded ID if the read there was forbidden too (see
// findDeleteTarget), else only drops the state entry, as it did before. Any other failure fails the
// plan, so the state keeps the record of the resource and the command can be run again.
func findByInternalID(ctx context.Context, adapter *dresources.Adapter, savedState any) (string, any, error) {
	id, remote, _, err := searchByInternalID(ctx, adapter, savedState, ", as a read at its recorded ID did not return it")
	return id, remote, err
}

// searchByInternalID runs the resource's search (DoFindByInternalID) for the internal ID in
// savedState, in the parent its parent fields name, and reads what it finds. It returns where the
// resource is and what the read there returned, if it has that internal ID, and whether the search
// ran: a resource without a search or an internal ID, or a search the user has no permission for,
// does not tell whether it is there. A failure other than a missing resource or a permission error
// fails the plan; whatAfter ends its message.
func searchByInternalID(ctx context.Context, adapter *dresources.Adapter, savedState any, whatAfter string) (id string, remote any, searched bool, err error) {
	if !adapter.HasFindByInternalID() {
		return "", nil, false, nil
	}
	savedInternalID, err := adapter.InternalID(savedState)
	if err != nil || savedInternalID == "" {
		return "", nil, false, err
	}
	id, err = retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (string, error) {
		return adapter.DoFindByInternalID(ctx, savedState)
	})
	if err != nil || id == "" {
		searched = !errors.Is(err, apierr.ErrPermissionDenied)
		return "", nil, searched, ignoreMissingOrForbidden(ctx, err, fmt.Sprintf("searching %sfor %s %q%s",
			searchedParent(adapter, savedState), adapter.ResourceConfig().InternalIDField, savedInternalID, whatAfter))
	}
	remote, err = retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
		return adapter.DoRead(ctx, id)
	})
	if err != nil {
		return "", nil, false, ignoreMissingOrForbidden(ctx, err, fmt.Sprintf("reading id=%q, where %s %q was found", id, adapter.ResourceConfig().InternalIDField, savedInternalID))
	}
	if ok, err := hasInternalIDOf(adapter, remote, savedInternalID); err != nil || !ok {
		return "", nil, false, err
	}
	return id, remote, true, nil
}

// searchedParent names, followed by a space, the parent DoFindByInternalID lists: the recorded full
// name without its last part (the catalog of a schema, the schema of a volume). Empty if unknown.
func searchedParent(adapter *dresources.Adapter, savedState any) string {
	if !adapter.HasIDFromState() {
		return ""
	}
	recorded, err := adapter.IDFromState(savedState)
	if i := strings.LastIndex(recorded, "."); err == nil && i > 0 {
		return fmt.Sprintf("%q ", recorded[:i])
	}
	return ""
}

// ignoreMissingOrForbidden returns err unless it is nil, a missing resource or a permission error
// (logged as a warning).
func ignoreMissingOrForbidden(ctx context.Context, err error, what string) error {
	if err == nil || apierr.IsMissing(err) {
		return nil
	}
	if errors.Is(err, apierr.ErrPermissionDenied) {
		logdiag.LogDiag(ctx, diag.Warningf("%s: %s", what, err)[0])
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// findsMoved reports whether the plan looks for the resource by its internal ID when it is missing
// from its recorded ID (see findMoved).
func findsMoved(adapter *dresources.Adapter) bool {
	return adapter.HasInternalID() && adapter.HasIDFromState() && adapter.HasDoUpdateWithID()
}

// staleInternalID reports whether savedState lacks the internal ID that remote, the remote state
// remapped to the state type, has. Where findMoved does not use it, such as a postgres project's
// uid, another ID is stale too: the object at the resource's ID was replaced outside the bundle.
// Where it does, the saved one is kept, as it identifies the deployed resource.
func staleInternalID(adapter *dresources.Adapter, savedState, remote any) (bool, error) {
	if !adapter.HasInternalID() || remote == nil {
		return false, nil
	}
	saved, err := adapter.InternalID(savedState)
	if err != nil {
		return false, err
	}
	found, err := adapter.InternalID(remote)
	return found != "" && (saved == "" || (found != saved && !findsMoved(adapter))), err
}

// RecordMissingInternalIDs adds to data the internal IDs that plan's state-only updates would
// record (see staleInternalID). A migration uses it so the state it converts has them from the
// start, instead of a state-only update in the next plan.
func RecordMissingInternalIDs(plan *deployplan.Plan, data *dstate.Database) error {
	adapters, err := dresources.InitAll(nil)
	if err != nil {
		return err
	}
	b := DeploymentBundle{Adapters: adapters}
	for resourceKey, entry := range plan.Plan {
		if entry.Action != deployplan.Update || !entry.StateOnly || entry.ChangesID {
			continue
		}
		if _, ok := data.State[resourceKey]; !ok {
			continue
		}
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return err
		}
		if err := recordInternalID(adapter, data, resourceKey, entry.RemoteState); err != nil {
			return err
		}
	}
	return nil
}

// ReadMissingInternalIDs reads each resource whose state in data has a stale internal ID (see
// staleInternalID), and records it. bundle deployment migrate uses it: it plans nothing, and the
// terraform state has no volume_id.
func ReadMissingInternalIDs(ctx context.Context, client *databricks.WorkspaceClient, data *dstate.Database) error {
	adapters, err := dresources.InitAll(client)
	if err != nil {
		return err
	}
	b := DeploymentBundle{Adapters: adapters}
	for _, resourceKey := range slices.Sorted(maps.Keys(data.State)) {
		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			return err
		}
		if !adapter.HasInternalID() {
			continue
		}
		record := data.State[resourceKey]
		state, err := parseState(adapter.StateType(), record.State)
		if err != nil {
			return fmt.Errorf("%s: interpreting state: %w", resourceKey, err)
		}
		if internalID, err := adapter.InternalID(state); err != nil || (internalID != "" && findsMoved(adapter)) {
			continue
		}
		remote, err := retry.With(nodeContext(ctx, resourceKey), retry.IsTransientRead, func(ctx context.Context) (any, error) {
			return adapter.DoRead(ctx, record.ID)
		})
		if apierr.IsMissing(err) {
			// Gone: the next plan creates or drops it.
			continue
		}
		if err != nil {
			// The ID is optional: without it a state-only update in the next deploy records it.
			log.Debugf(ctx, "%s: reading id=%q to record its internal id: %s", resourceKey, record.ID, err)
			continue
		}
		remapped, err := adapter.RemapState(remote)
		if err != nil {
			return fmt.Errorf("%s: interpreting remote state: %w", resourceKey, err)
		}
		if stale, err := staleInternalID(adapter, state, remapped); err != nil || !stale {
			continue
		}
		if err := recordInternalID(adapter, data, resourceKey, remote); err != nil {
			return err
		}
	}
	return nil
}

// recordInternalID records in the state of resourceKey in data the internal ID of remote.
func recordInternalID(adapter *dresources.Adapter, data *dstate.Database, resourceKey string, remote any) error {
	record := data.State[resourceKey]
	state, err := parseState(adapter.StateType(), record.State)
	if err != nil {
		return fmt.Errorf("%s: interpreting state: %w", resourceKey, err)
	}
	if err := adapter.RecordInternalID(state, remote); err != nil {
		return fmt.Errorf("%s: recording internal id: %w", resourceKey, err)
	}
	record.State, err = json.Marshal(state)
	if err != nil {
		return fmt.Errorf("%s: %w", resourceKey, err)
	}
	data.State[resourceKey] = record
	return nil
}

// hasUnresolvedIDField reports whether a field the ID is built from is still an unresolved reference.
func hasUnresolvedIDField(adapter *dresources.Adapter, sv *structvar.StructVar) bool {
	for pathString := range sv.Refs {
		path, err := structpath.ParsePath(pathString)
		if err != nil {
			return true
		}
		for _, cfg := range []*dresources.ResourceLifecycleConfig{adapter.ResourceConfig(), adapter.GeneratedResourceConfig()} {
			if _, ok := findMatchingRule(path, cfg.ProvidedIDRules()); ok {
				return true
			}
			if _, ok := findMatchingRule(path, cfg.UpdatableIDFields); ok {
				return true
			}
		}
	}
	return false
}

// followsParentRename reports whether a change to a parent ID field (see isParentIDField) only
// follows parentChange, the rename of the parent field it references (see parentRenames). UC
// moves the children of a renamed catalog or schema along with it, so recreating such a child
// fails with "already exists"; it is planned as an update that changes the ID instead, which
// addresses it under the new parent. That needs IDFromState: with no other change, the update
// only re-keys the state (StateOnly).
//
// The old values must match too: a child moved to the renamed parent from somewhere else
// still has to be recreated.
func followsParentRename(adapter *dresources.Adapter, path *structpath.PathNode, parentChange, ch *deployplan.ChangeDesc) bool {
	return parentChange != nil && isParentIDField(adapter, path) && canFollowParentRename(adapter) && structdiff.IsEqual(ch.Old, parentChange.Old)
}

// canFollowParentRename reports whether the resource can follow a renamed parent with an update that changes the ID:
// with no other change it is only re-keyed (StateOnly, via IDFromState), otherwise DoUpdateWithID
// addresses it at its new ID.
func canFollowParentRename(adapter *dresources.Adapter) bool {
	return adapter.HasDoUpdateWithID() && adapter.HasIDFromState()
}

// shouldSkipNormalized skips a change that is a false diff caused by backend
// normalization: the UC API strips trailing slashes from storage URLs
// (normalize_slash), and some fields are stored in a canonical case such as
// upper-case enums (normalize_case). The direct engine saves local config to
// state, so without this the next plan sees the original value against the
// normalized remote value and triggers a spurious recreate/update.
func shouldSkipNormalized(cfg *dresources.ResourceLifecycleConfig, path *structpath.PathNode, ch *deployplan.ChangeDesc) (string, bool) {
	if cfg == nil {
		return "", false
	}
	newStr, newOk := ch.New.(string)
	remoteStr, remoteOk := ch.Remote.(string)
	if !newOk || !remoteOk {
		return "", false
	}
	// normalize_slash strips trailing slashes and normalize_case folds letter case. A field
	// under both rules is normalized on both axes, so trim first and then fold: a value
	// differing by slash and case at once still converges.
	newVal, remoteVal := newStr, remoteStr
	if reason, ok := findMatchingRule(path, cfg.NormalizeSlash); ok {
		newVal, remoteVal = strings.TrimRight(newVal, "/"), strings.TrimRight(remoteVal, "/")
		if newVal == remoteVal {
			return reason, true
		}
	}
	if reason, ok := findMatchingRule(path, cfg.NormalizeCase); ok && strings.EqualFold(newVal, remoteVal) {
		return reason, true
	}
	return "", false
}

// shouldSkipRemoteAddition skips a field the backend added to an object it co-owns.
//
// It fires only on an addition: absent from both old state and new config, present in the
// remote. A disagreement between config and remote (New != nil) is left alone and still
// reports an update, and so does a field the user removed from config (Old != nil) — that
// is a deletion the user asked for, not a backend addition.
//
// The rule is gated on a field within the same object (ignore_remote_additions.when_set).
// For cluster specs that gate is policy_id: an attached cluster policy supplies values
// server-side — "fixed" elements always, "defaultValue" elements when the request sets
// apply_policy_default_values — so the remote spec is legitimately a superset of what the
// bundle declares. See acceptance/bundle/resources/jobs/cluster_policy (fixed_addition, default_flag)
// for the measured backend behavior. That gate is checked against the policy itself, so a
// value no element supplies any more is drift again; see classifyPolicyAddition.
//
// Suppressed values are never echoed back on write: an update sends the config spec as-is
// and the backend re-supplies the policy values.
//
// Order in the ladder: this is the broadest skip (any config-absent remote field inside a
// gated object), so it runs last among the skip classifiers — after backend_default,
// normalized, and missing_in_remote (all mutually exclusive with it or more specific), and
// before recreate (a policy-supplied field must not trigger a delete+create). The
// after-backend_default part is load-bearing: the cluster rule is root-level so it also
// matches known backend defaults; classifying those as backend_default first keeps
// remote_addition to genuine, unrecognized additions. config-remote-sync relies on this — it
// captures remote_addition and set_by_policy entries but excludes backend defaults, so
// mislabeling a default as either would sync it into config (#6631).
func shouldSkipRemoteAddition(ctx context.Context, cfg *dresources.ResourceLifecycleConfig, policies *clusterPolicies, path *structpath.PathNode, ch *deployplan.ChangeDesc, newState, remoteState any) (reason, details string, ok bool) {
	rule, object, gate, ok := findRemoteAdditionGate(cfg, path, ch, newState)
	if !ok {
		return "", "", false
	}
	if policyID, isPolicy := gate.(string); isPolicy && rule.WhenSet.String() == clusterPolicyGate {
		// The remote has the object, since it holds the remote-only value; nil only without a
		// remote state.
		remoteObject, _ := structaccess.Get(remoteState, path.Prefix(rule.Field.Len()))
		return policies.classifyPolicyAddition(ctx, cfg, rule, policyID, object, remoteObject, path, path.SkipPrefix(rule.Field.Len()), ch.Remote)
	}
	return deployplan.ReasonRemoteAddition, "", true
}

// findRemoteAdditionGate returns the rule a remote-only addition at path falls under, the
// gated object from the config and the value of its gate.
func findRemoteAdditionGate(cfg *dresources.ResourceLifecycleConfig, path *structpath.PathNode, ch *deployplan.ChangeDesc, newState any) (dresources.RemoteAdditionRule, any, any, bool) {
	if cfg == nil || ch.Old != nil || ch.New != nil || ch.Remote == nil {
		return dresources.RemoteAdditionRule{}, nil, nil, false
	}
	for _, rule := range cfg.IgnoreRemoteAdditions {
		if !path.HasPatternPrefix(rule.Field) {
			continue
		}
		// Resolve the gate in two steps: the concrete object the rule matched, then the gate
		// path relative to it. The wildcards in Field are filled in from the change path, so
		// each object is gated on its own value.
		object, err := structaccess.Get(newState, path.Prefix(rule.Field.Len()))
		if err != nil {
			// The gated object is absent from the config entirely (e.g. the remote grew a
			// whole new_cluster the bundle does not declare), so there is no policy to gate
			// on and the addition is real drift. Rule typos cannot reach here: the patterns
			// are validated against the state type by TestResourcesYMLRemoteAdditionGates.
			continue
		}
		value, err := structaccess.Get(object, rule.WhenSet)
		if err != nil || allEmpty(value) {
			continue
		}
		return rule, object, value, true
	}
	return dresources.RemoteAdditionRule{}, nil, nil, false
}

// recreateOrBackendDefault decides the action for a change that matched a
// recreate_on_changes rule. An immutable field the config never set (old and new
// nil) but the backend populated (remote set) is treated as a backend default and
// left in place: the user does not manage it, and recreating to drop it would be
// destructive (e.g. dropping an out-of-band UC trace location on an MLflow
// experiment). An explicitly configured empty object, such as table_trigger: {},
// needs a backend_defaults entry to tell the planner it is equivalent to omission.
// Other changes that reach this classifier recreate the resource.
func recreateOrBackendDefault(ch *deployplan.ChangeDesc, reason string) (deployplan.ActionType, string) {
	if ch.Old == nil && ch.New == nil && ch.Remote != nil {
		return deployplan.Skip, deployplan.ReasonImmutableBackendValue
	}
	return deployplan.Recreate, reason
}

// shouldSkipBackendDefault checks if a change should be skipped because the remote value
// is a known backend default. Applies when old and new are nil but remote is set.
// If the rule has allowed values, the remote value must match one of them.
func shouldSkipBackendDefault(cfg *dresources.ResourceLifecycleConfig, path *structpath.PathNode, ch *deployplan.ChangeDesc) (string, bool) {
	if cfg == nil || ch.Old != nil || ch.New != nil || ch.Remote == nil {
		return "", false
	}
	if cfg.IsBackendDefault(path, ch.Remote) {
		return deployplan.ReasonBackendDefault, true
	}

	// Nil-vs-map case from structdiff: a remote-only map change is emitted at the
	// parent path rather than per key. Only skip the parent map if every remote
	// entry matches a configured backend-default child rule; any unmanaged key
	// must still surface as drift. rv is always valid here (ch.Remote != nil
	// above) and a nil map is excluded by Len() == 0.
	rv := reflect.ValueOf(ch.Remote)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String || rv.Len() == 0 {
		return "", false
	}
	iter := rv.MapRange()
	for iter.Next() {
		childPath := structpath.NewBracketString(path, iter.Key().String())
		if !cfg.IsBackendDefault(childPath, iter.Value().Interface()) {
			return "", false
		}
	}
	return deployplan.ReasonBackendDefault, true
}

// warnZeroRetention flags a remote custom_max_retention_hours: 0 the config doesn't set. CLI
// v1.18.0 until #9073 sent that 0 on updates (#6792), and UC can't clear it.
func warnZeroRetention(ctx context.Context, resourceKey string, changes deployplan.Changes) {
	ch := changes["custom_max_retention_hours"]
	if ch == nil || ch.New != nil || ch.Remote != int64(0) {
		return
	}
	logdiag.LogDiag(ctx, diag.Warningf(
		"%s has custom_max_retention_hours set to 0 in the workspace, so dropped objects cannot be undropped. Set it in the bundle configuration to 168-720 hours (7-30 days), or to 0 if that is intended.",
		resourceKey)[0])
}

func allEmpty(values ...any) bool {
	for _, v := range values {
		if v == nil {
			continue
		}
		rv := reflect.ValueOf(v)

		if !isEmpty(rv) {
			return false
		}

	}
	return true
}

// allEmptyChange reports whether a change is an empty no-op that should be skipped.
// All of Old/New/Remote must be empty-ish under isEmpty (nil, a zero scalar, "", empty map).
//
// The one exception is a genuine local change involving an explicit zero scalar: a value
// force-sent on either side of the diff that differs from the other side is a real change the
// config makes, so it must be applied rather than dismissed as empty. This covers both setting
// gcp_attributes.local_ssd_count: 0 on a cluster first deployed without the field (Old nil,
// New 0) and removing it again (Old 0, New nil). A zero the backend merely echoes for a field
// nobody set (Old and New empty) or a value the config did not actually change (Old == New,
// e.g. an unchanged num_workers: 0) stays a no-op.
//
// The check reads only Old (saved state) and New (desired state); both are derived from config
// (saveState persists newState, never the remote read), so a non-nil zero here always means the
// value was explicitly configured. The backend-supplied Remote value is only consulted by the
// allEmpty gate above, so backend normalization of a zero (e.g. "" <-> null) never triggers this.
func allEmptyChange(ch *deployplan.ChangeDesc) bool {
	if !allEmpty(ch.Old, ch.New, ch.Remote) {
		return false
	}
	if (isZeroScalar(ch.Old) || isZeroScalar(ch.New)) && !structdiff.IsEqual(ch.Old, ch.New) {
		return false
	}
	return true
}

// isZeroScalar reports whether v is a number or bool holding its zero value (0, 0.0, false).
// Strings are left out to stay in line with the DropEmptyStrings mutator, which drops an
// explicit "" before the plan runs.
func isZeroScalar(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.Bool:
		return rv.IsZero()
	default:
		return false
	}
}

func isEmpty(rv reflect.Value) bool {
	// Certain fields can change between "" and null when processed by the backend.
	if rv.IsZero() {
		return true
	}

	// Empty slices and maps cannot be represented in proto and because of that they cannot be represented
	// by SDK's JSON encoder. However, they can be provided by users in the config and can be represented in
	// Bundle struct (currently libs/structs and libs/dyn use ForceSendFields for maps and slices, unlike SDK).
	// Thus we get permanent drift because we see that new config is [] but in the state it is omitted.

	if rv.Kind() == reflect.Slice {
		return rv.Len() == 0
	}

	if rv.Kind() == reflect.Map {
		return rv.Len() == 0
	}

	// Certain structs come up set even if fully empty and not set by client, e.g. email_notifications and webhook_notifications
	if isEmptyStruct(rv) {
		return true
	}

	return false
}

func isEmptyStruct(rv reflect.Value) bool {
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}

	if rv.Kind() != reflect.Struct {
		return false
	}

	rt := rv.Type()

	// Opaque structs (duration.Duration, types/time.Time) have no exported
	// fields to inspect, so the loop below would call every value empty.
	if structdiff.IsOpaqueStruct(rt) {
		return false
	}

	for i := range rt.NumField() {
		field := rt.Field(i)

		if !field.IsExported() {
			continue
		}

		fieldValue := rv.Field(i)
		if !fieldValue.IsZero() {
			return false
		}
	}
	return true
}

// splitResourcePath splits a reference path into resource key and field path.
// For regular resources like "resources.jobs.foo.name", returns ("resources.jobs.foo", "name").
// For sub-resources like "resources.jobs.foo.permissions[0].level", returns ("resources.jobs.foo.permissions", "[0].level").
func splitResourcePath(path *structpath.PathNode) (string, *structpath.PathNode) {
	// Check if the 4th component is "permissions" or "grants" (sub-resource)
	if path.Len() > 4 {
		first := path.SkipPrefix(3).Prefix(1)
		if key, ok := first.StringKey(); ok && (key == "permissions" || key == "grants") {
			return path.Prefix(4).String(), path.SkipPrefix(4)
		}
	}
	return path.Prefix(3).String(), path.SkipPrefix(3)
}

// referenceTarget splits a reference path into the target resource key, its resource type and the
// field path, translated from Terraform-style naming to DABs naming (e.g. "task" → "tasks",
// "git_source.branch" → "git_source.git_branch"; a no-op for DABs paths). It returns an error for
// a Terraform-only field with no DABs equivalent.
func referenceTarget(path *structpath.PathNode) (string, string, *structpath.PathNode, error) {
	targetResourceKey, fieldPath := splitResourcePath(path)
	targetGroup := config.GetResourceTypeFromKey(targetResourceKey)
	fieldPath, err := terraform_dabs_map.TerraformPathToDABs(targetGroup, fieldPath)
	return targetResourceKey, targetGroup, fieldPath, err
}

// checkReferenceFieldExists returns the error for a reference to a field that the target resource
// type has neither in its state nor in its remote type, so no deploy can resolve it. The id is
// always available. fieldPath is the field in DABs naming (see referenceTarget), relative to the
// node; the error names the field as the reference path writes it, relative to the resource, so a
// reference into permissions or grants reads "resource type "jobs" has no field
// "permissions[0].nope"".
func checkReferenceFieldExists(adapter *dresources.Adapter, fieldPath, path *structpath.PathNode) error {
	if fieldPath.String() == "id" {
		return nil
	}
	if structaccess.ValidatePath(adapter.StateType(), fieldPath) == nil || structaccess.ValidatePath(adapter.RemoteType(), fieldPath) == nil {
		return nil
	}
	resourceType, _ := path.SkipPrefix(1).Prefix(1).StringKey()
	return fmt.Errorf("resource type %q has no field %q", resourceType, path.SkipPrefix(3).String())
}

func (b *DeploymentBundle) LookupReferencePreDeploy(ctx context.Context, path *structpath.PathNode) (any, error) {
	return b.lookupPreDeploy(ctx, path)
}

// lookupPreDeploy resolves a reference before deploy.
func (b *DeploymentBundle) lookupPreDeploy(ctx context.Context, path *structpath.PathNode) (any, error) {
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
		return lookupID(targetEntry, &b.StateDB, targetResourceKey)
	}

	if targetEntry.NewState == nil {
		return nil, fmt.Errorf("internal error: %s: action is %q missing new_state", targetResourceKey, targetEntry.Action)
	}

	sv, ok := b.StateCache.Load(targetResourceKey)
	if !ok {
		return nil, fmt.Errorf("internal error: %s: missing state cache entry", targetResourceKey)
	}

	_, isUnresolved := sv.Refs[fieldPathS]
	if isUnresolved {
		// The value that is requested is itself a reference; this means it will be resolved after apply
		return nil, errDelayed
	}

	localConfig := sv.Value

	adapter, err := b.getAdapterForKey(targetResourceKey)
	if err != nil {
		return nil, fmt.Errorf("internal error: %s: %w", targetResourceKey, err)
	}

	if err := checkReferenceFieldExists(adapter, fieldPath, path); err != nil {
		return nil, err
	}

	configValidErr := structaccess.ValidatePath(reflect.TypeOf(localConfig), fieldPath)
	remoteValidErr := structaccess.ValidatePath(adapter.RemoteType(), fieldPath)
	// Note: using adapter.RemoteType() over reflect.TypeOf(remoteState) because remoteState might be untyped nil

	if configValidErr == nil && remoteValidErr != nil {
		// The field is only present in local schema; it must be resolved here.
		value, err := structaccess.Get(localConfig, fieldPath)
		if err != nil {
			return nil, fmt.Errorf("field not set: %w", err)
		}

		return value, nil
	}

	// A field is safe to read from the remote cache when the target either has no
	// changes (Skip) or keeps its ID and the field cannot have changed: an
	// immutable field (FieldTriggersRecreate) or a backend-assigned stable output
	// like an AIP name derived from the ID (FieldIsStableOutput). The latter lets
	// ${resources.X.name} resolve during an in-place update instead of delaying,
	// which would otherwise recreate dependents that reference it as their parent.
	// A state-only update changes nothing remotely either (unlike a state-only
	// update that changes the ID, whose remote state predates its parent's rename).
	// A settling target's outputs are still changing, even where its inputs cannot; only a stable
	// output, such as an ID, keeps its value.
	canReadRemoteCache := (!targetEntry.Settling && (targetAction == deployplan.Skip ||
		(targetAction == deployplan.Update && targetEntry.StateOnly && !targetEntry.ChangesID))) ||
		(targetEntry.KeepsID() && (adapter.FieldIsStableOutput(fieldPath) || (!targetEntry.Settling && adapter.FieldTriggersRecreate(fieldPath))))

	if configValidErr != nil && remoteValidErr == nil {
		// The field is only present in remote state schema.
		if canReadRemoteCache {
			remoteState, ok := b.RemoteStateCache.Load(targetResourceKey)
			if ok {
				return structaccess.Get(remoteState, fieldPath)
			} else {
				return nil, fmt.Errorf("internal error: no entry in remote state cache for %q (remote-only)", targetResourceKey)
			}
		}
		return nil, errDelayed
	}

	// Field is present in both: try local, fallback to remote (if skip) then delayed.

	value, err := structaccess.Get(localConfig, fieldPath)

	if err == nil && value != nil {
		return value, nil
	}

	if canReadRemoteCache {
		remoteState, ok := b.RemoteStateCache.Load(targetResourceKey)
		if ok {
			return structaccess.Get(remoteState, fieldPath)
		} else {
			return nil, fmt.Errorf("internal error: no entry in remote state cache for %q", targetResourceKey)
		}
	}

	return nil, errDelayed
}

// lookupID returns the value of a reference to a resource's id. An id the plan keeps is read from
// the state database; an id only apply knows — the plan creates or recreates the resource — is delayed.
func lookupID(entry *deployplan.PlanEntry, stateDB *dstate.DeploymentState, targetResourceKey string) (any, error) {
	if entry == nil || !entry.KeepsID() {
		return nil, errDelayed
	}
	// An adopted resource's id is where it was adopted, not a move: the plan carries it.
	if entry.Import {
		return entry.ID, nil
	}
	id := stateDB.GetResourceID(targetResourceKey)
	if id == "" {
		return nil, errors.New("internal error: no db entry")
	}
	return id, nil
}

// resolveReferences processes all references in entry.NewState.Refs.
func (b *DeploymentBundle) resolveReferences(ctx context.Context, resourceKey string, entry *deployplan.PlanEntry, errorPrefix string, isPreDeploy bool) bool {
	sv, ok := b.StateCache.Load(resourceKey)
	if !ok {
		logdiag.LogError(ctx, fmt.Errorf("%s: internal error: no cache entry found for %q", errorPrefix, resourceKey))
		return false
	}

	lookup := b.LookupReferencePostDeploy
	if isPreDeploy {
		lookup = b.LookupReferencePreDeploy
	}
	resolved, err := resolveStateRefs(ctx, sv, lookup)
	if err != nil {
		logdiag.LogError(ctx, fmt.Errorf("%s: %w", errorPrefix, err))
		return false
	}

	// Sync resolved values back to StructVarJSON for serialization. Only planning serializes: after
	// apply the plan entries stay redacted, so the plaintext of the cache is not written back into them.
	if resolved && isPreDeploy {
		if err := sv.SyncToJSON(entry.NewState); err != nil {
			logdiag.LogError(ctx, fmt.Errorf("%s: cannot save state: %w", errorPrefix, err))
			return false
		}
	}

	return true
}

// referenceLookup returns the value a reference resolves to, or errDelayed when the value is only
// known after the target is deployed.
type referenceLookup func(context.Context, *structpath.PathNode) (any, error)

// resolveStateRefs resolves the references of sv that lookup resolves, and reports whether it resolved
// any. A delayed reference stays in place for apply; any other lookup error is returned.
func resolveStateRefs(ctx context.Context, sv *structvar.StructVar, lookup referenceLookup) (bool, error) {
	var resolved bool
	for fieldPathStr, refString := range sv.Refs {
		refs, ok := dynvar.NewRef(dyn.V(refString))
		if !ok {
			return resolved, fmt.Errorf("cannot parse %q", refString)
		}

		// References() returns one entry per occurrence, but ResolveRef substitutes
		// every occurrence in one call and then drops the entry from sv.Refs.
		// Process each distinct reference once so that a reference appearing more
		// than once in the same field does not fail with "reference not found".
		seen := make(map[string]bool)
		for _, pathString := range refs.References() {
			if seen[pathString] {
				continue
			}
			seen[pathString] = true

			ref := "${" + pathString + "}"
			targetPath, err := structpath.ParsePath(pathString)
			if err != nil {
				return resolved, fmt.Errorf("cannot parse reference %q: %w", ref, err)
			}

			value, err := lookup(ctx, targetPath)
			if errors.Is(err, errDelayed) {
				continue
			}
			if err != nil {
				return resolved, fmt.Errorf("cannot resolve %q: %w", ref, err)
			}

			if err := sv.ResolveRef(ref, value); err != nil {
				return resolved, fmt.Errorf("cannot update %s with value of %q: %w", fieldPathStr, ref, err)
			}
			resolved = true
		}
	}
	return resolved, nil
}

// buildPlannedStateForGraph prepares the typed state and references needed to build a dependency graph.
func buildPlannedStateForGraph(adapter *dresources.Adapter, resourceKey string, inputConfig any, root *config.Root) (*structvar.StructVar, error) {
	inputStructVar, err := adapter.PrepareInputConfig(inputConfig, resourceKey)
	if err != nil {
		return nil, err
	}

	newStateConfig, err := adapter.PrepareState(inputStructVar.Value)
	if err != nil {
		return nil, err
	}

	// Note, we're extracting references in input config but resolving them in newState.Config which is PrepareState(inputConfig)
	// This means input and state must be compatible: input can have more fields, but existing fields should not be moved
	// This means one cannot refer to fields not present in state (e.g. ${resources.jobs.foo.permissions})
	refs, err := extractReferences(root.Value(), resourceKey, adapter.StateType())
	if err != nil {
		return nil, fmt.Errorf("failed to read references from config for %s: %w", resourceKey, err)
	}
	maps.Copy(refs, inputStructVar.Refs)
	return &structvar.StructVar{Value: newStateConfig, Refs: refs}, nil
}

// buildPlannedState builds the typed state of a resource from its input config, with the references it
// still holds. makePlan and the restore of a saved plan's sensitive fields both call it, so a deploy
// from a saved plan builds the values the same way a plain deploy does.
func buildPlannedState(adapter *dresources.Adapter, resourceKey string, inputConfig any, root *config.Root) (*structvar.StructVar, error) {
	state, err := buildPlannedStateForGraph(adapter, resourceKey, inputConfig, root)
	if err != nil {
		return nil, err
	}

	// A sensitive field is checked before unescaping. An escaped "$${...}" is a literal, but an
	// unescaped reference without a recorded ref would be sent as it is. The value is left out of
	// the message, since it may be a secret.
	paths, err := sensitivePaths(adapter.ResourceConfig().SensitiveFields)
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		raw, err := structaccess.Get(state.Value, path)
		if err != nil {
			continue
		}
		if s, _ := raw.(string); dynvar.ContainsVariableReference(s) && state.Refs[path.String()] == "" {
			return nil, fmt.Errorf("sensitive field %s of %s holds a reference that is not resolved", path, resourceKey)
		}
	}

	// Unescape "$${...}" to a literal "${...}" in the typed state, which is what
	// gets deployed and saved.
	//
	// This runs on the typed state rather than the dynamic config so that
	// extractReferences above still sees the escaped form and does not mistake
	// these placeholders for bundle references.
	if err := UnescapeRefs(state.Value); err != nil {
		return nil, err
	}

	return state, nil
}

func sortDependsOn(dependsOn []deployplan.DependsOnEntry) {
	slices.SortFunc(dependsOn, func(a, b deployplan.DependsOnEntry) int {
		if a.Node != b.Node {
			return strings.Compare(a.Node, b.Node)
		}
		return strings.Compare(a.Label, b.Label)
	})
}

// makePlan builds the plan of configRoot against db. With graphOnly, for PlanOffline, each entry has
// only DependsOn: it skips the new state, which only deploy reads and which costs most of the time.
func (b *DeploymentBundle) makePlan(ctx context.Context, configRoot *config.Root, db *dstate.Database, graphOnly bool) (*deployplan.Plan, error) {
	p := deployplan.NewPlanDirect()

	// Copy state metadata to plan for validation during apply
	p.Lineage = db.Lineage
	p.Serial = db.Serial

	// Collect and sort nodes first, because MapByPattern gives them in randomized order
	var nodes []string

	existingKeys := maps.Clone(db.State)

	patterns := []dyn.Pattern{
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey()),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey(), dyn.Key("permissions")),
		dyn.NewPattern(dyn.Key("resources"), dyn.AnyKey(), dyn.AnyKey(), dyn.Key("grants")),
	}

	// Walk?
	if configRoot != nil {
		for _, pat := range patterns {
			_, err := dyn.MapByPattern(
				configRoot.Value(),
				pat,
				func(p dyn.Path, v dyn.Value) (dyn.Value, error) {
					s := p.String()
					resourceType := config.GetResourceTypeFromKey(s)
					if resourceType == "" {
						return v, fmt.Errorf("cannot parse resource key: %q", s)
					}
					_, ok := dresources.SupportedResources[resourceType]
					if !ok {
						return v, fmt.Errorf("unsupported resource type: %s", resourceType)
					}

					nodes = append(nodes, s)
					return dyn.InvalidValue, nil
				},
			)
			if err != nil {
				return nil, err
			}
		}
	}

	slices.Sort(nodes)
	// The graph needs references, while full-state checks and unescaping are for deploy.
	buildState := buildPlannedState
	if graphOnly {
		buildState = buildPlannedStateForGraph
	}
	policyKeys := clusterPolicyKeys(db.State, func(key string) bool {
		_, ok := slices.BinarySearch(nodes, key)
		return ok
	})
	policyDeps := make(map[string][]deployplan.DependsOnEntry)
	for _, node := range nodes {
		delete(existingKeys, node)

		prefix := "cannot plan " + node
		inputConfig, err := configRoot.GetResourceConfig(node)
		if err != nil {
			return nil, err
		}

		// node was found by walking the config, but GetResourceConfig parses it back
		// from a string, so a key containing "." or "[" resolves to a different path.
		// validate.NoPathSyntaxInResourceKey rejects such keys earlier.
		if inputConfig == nil {
			return nil, fmt.Errorf("%s: resource configuration not found; resource keys must not contain \".\" or \"[\"", prefix)
		}

		adapter, err := b.getAdapterForKey(node)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}

		state, err := buildState(adapter, node, inputConfig, configRoot)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		newStateConfig := state.Value

		// A managed node must stay in the plan when emptied so apply can revoke its grants.
		// A pending observation confers no ownership, so empty config leaves its grants alone and
		// detaches the observation, as removing the block does.
		if entry, hasState := db.State[node]; !hasState || entry.AdoptionPending {
			empty, err := adapter.IsEmptyState(newStateConfig)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", prefix, err)
			}
			if empty {
				if hasState {
					existingKeys[node] = entry
				}
				continue
			}
		}

		refs := state.Refs

		var dependsOn []deployplan.DependsOnEntry
		for _, reference := range refs {
			ref, ok := dynvar.NewRef(dyn.V(reference))
			if !ok {
				continue
			}

			for _, targetPath := range ref.References() {
				targetPathParsed, err := dyn.NewPathFromString(targetPath)
				if err != nil {
					return nil, fmt.Errorf("parsing %q: %w", targetPath, err)
				}

				targetNodeDP, _ := config.GetNodeAndType(targetPathParsed)
				targetNode := targetNodeDP.String()

				fullRef := "${" + targetPath + "}"

				found := false
				for _, dep := range dependsOn {
					if dep.Node == targetNode && dep.Label == fullRef {
						found = true
						break
					}
				}
				if !found {
					dependsOn = append(dependsOn, deployplan.DependsOnEntry{
						Node:  targetNode,
						Label: fullRef,
					})
				}
			}
		}

		lifecycleDeps, err := LifecycleDependsOn(configRoot, inputConfig)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", prefix, err)
		}
		for _, dep := range lifecycleDeps {
			if !slices.Contains(dependsOn, dep) {
				dependsOn = append(dependsOn, dep)
			}
		}
		if deps := clusterPolicyDependsOn(adapter.ResourceConfig(), newStateConfig, policyKeys); len(deps) > 0 {
			policyDeps[node] = deps
		}

		sortDependsOn(dependsOn)

		if graphOnly {
			p.Plan[node] = &deployplan.PlanEntry{DependsOn: dependsOn}
			continue
		}

		// Store an unredacted copy in the cache so Apply can deploy with the
		// actual values. newStateConfig is serialized into the plan and redacted there.
		stateType := adapter.StateType()
		cacheCopyPtr := reflect.New(stateType.Elem())
		cacheCopyPtr.Elem().Set(reflect.ValueOf(newStateConfig).Elem())
		b.StateCache.Store(node, &structvar.StructVar{
			Value: cacheCopyPtr.Interface(),
			Refs:  refs,
		})

		newState := &structvar.StructVar{
			Value: newStateConfig,
			Refs:  refs,
		}

		// Convert to JSON for serialization in plan.
		newStateJSON, err := newState.ToJSON()
		if err != nil {
			return nil, fmt.Errorf("%s: cannot serialize state: %w", node, err)
		}

		e := deployplan.PlanEntry{
			DependsOn: dependsOn,
			NewState:  newStateJSON,
		}

		p.Plan[node] = &e
	}

	// lifecycle.depends_on only orders resources: a target that is not in the plan
	// (e.g. skipped as empty) needs no ordering.
	for _, entry := range p.Plan {
		entry.DependsOn = slices.DeleteFunc(entry.DependsOn, func(dep deployplan.DependsOnEntry) bool {
			return dep.Label == lifecycleDependsOnLabel && p.Plan[dep.Node] == nil
		})
	}

	addClusterPolicyDependsOn(p, policyDeps)

	for n, entry := range existingKeys {
		if p.Plan[n] != nil {
			panic("unexpected node " + n)
		}

		p.Plan[n] = &deployplan.PlanEntry{
			Action:    deployplan.Delete,
			DependsOn: entry.DependsOn,
		}
	}

	return p, nil
}

// ExtractReferences extracts variable references from the config subtree rooted at node,
// keeping only those whose field path exists in stateType (references in input-only or
// bundle:"readonly" fields, such as volumes' computed volume_path, are skipped).
// Returns a map from structpath string (field path within the resource) to template string.
func ExtractReferences(root dyn.Value, node string, stateType reflect.Type) (map[string]string, error) {
	return extractReferences(root, node, stateType)
}

func extractReferences(root dyn.Value, node string, stateType reflect.Type) (map[string]string, error) {
	refs := make(map[string]string)
	err := walkReferences(root, node, stateType, func(_ dyn.Path, fieldPath *structpath.PathNode, _ dyn.Value, ref dynvar.Ref) {
		// Store the original string that contains references, not individual references.
		refs[fieldPath.String()] = ref.Str
	})
	if err != nil {
		return nil, err
	}
	return refs, nil
}

// walkReferences calls fn for every value with references in the config subtree rooted at node
// that extractReferences keeps, with its path in the config and its field path within the resource.
func walkReferences(root dyn.Value, node string, stateType reflect.Type, fn func(path dyn.Path, fieldPath *structpath.PathNode, v dyn.Value, ref dynvar.Ref)) error {
	nodeType := config.GetResourceTypeFromKey(node)

	path, err := dyn.NewPathFromString(node)
	if err != nil {
		return fmt.Errorf("internal error: bad node key: %q: %w", node, err)
	}

	val, err := dyn.GetByPath(root, path)
	if err != nil {
		return err
	}

	err = dyn.WalkReadOnly(val, func(p dyn.Path, v dyn.Value) error {
		fullPath := append(path, p...)
		targetType := config.GetResourceTypeFromKey(fullPath.String())
		if targetType != nodeType {
			// Make sure these are associated with different nodes:
			// resources.jobs.foo...
			// resources.jobs.foo.permissions...
			// resources.jobs.foo.grants...
			return nil
		}
		ref, ok := dynvar.NewRef(v)
		if !ok {
			return nil
		}
		// ValidatePath and the refs keys both operate on structpath (keys are
		// re-parsed and applied to the typed state in structvar.ResolveRef).
		// structpath's bracket notation (['key.with.dots']) also round-trips
		// keys with dots, which dyn.Path.String()'s dot notation cannot.
		fieldPath := dynPathToStructPath(p)

		// References resolve against the state type, not the input config (see PlanResources
		// and dresources.TestInputSubset). A field in input but not in state — e.g. a
		// bundle:"readonly" field like volumes' volume_path — is dropped before deploy, so a
		// reference it carries cannot resolve into state and is not a dependency here. Such
		// references are still resolved earlier during initialize.
		if structaccess.ValidatePath(stateType, fieldPath) == nil {
			fn(slices.Clone(fullPath), fieldPath, v, ref)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("parsing refs: %w", err)
	}
	return nil
}

// dynPathToStructPath converts a dyn.Path to a structpath.PathNode.
func dynPathToStructPath(p dyn.Path) *structpath.PathNode {
	var node *structpath.PathNode
	for _, c := range p {
		if key := c.Key(); key != "" {
			node = structpath.NewStringKey(node, key)
		} else {
			node = structpath.NewIndex(node, c.Index())
		}
	}
	return node
}

func (b *DeploymentBundle) getAdapterForKey(resourceKey string) (*dresources.Adapter, error) {
	group := config.GetResourceTypeFromKey(resourceKey)
	if group == "" {
		return nil, fmt.Errorf("internal error: bad node: %s", resourceKey)
	}

	adapter, ok := b.Adapters[group]
	if !ok {
		return nil, fmt.Errorf("resource type %q not supported, available: %s", group, strings.Join(slices.Sorted(maps.Keys(b.Adapters)), ", "))
	}

	return adapter, nil
}

const lifecycleDependsOnLabel = "depends_on"

// isReferenceEdge reports whether a dependency edge represents a reference to the target, rather
// than only an ordering dependency: only a reference needs the target's remote state.
func isReferenceEdge(label string) bool {
	return label != lifecycleDependsOnLabel && label != clusterPolicyGate
}

// LifecycleDependsOn returns the edges declared in lifecycle.depends_on of a resource,
// given its config as returned by [config.Root.GetResourceConfig].
func LifecycleDependsOn(configRoot *config.Root, inputConfig any) ([]deployplan.DependsOnEntry, error) {
	// Not every node has a lifecycle, e.g. permissions and grants.
	resource, ok := inputConfig.(interface {
		GetLifecycle() resources.LifecycleConfig
	})
	if !ok {
		return nil, nil
	}

	var result []deployplan.DependsOnEntry
	for _, dep := range resource.GetLifecycle().GetDependsOn() {
		target, err := configRoot.Resources.ResolveDependsOn(dep.Resource)
		if err != nil {
			return nil, fmt.Errorf("lifecycle.depends_on: %w", err)
		}
		result = append(result, deployplan.DependsOnEntry{Node: target, Label: lifecycleDependsOnLabel})
	}
	return result, nil
}

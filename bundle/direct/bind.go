package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go"
)

// ErrResourceAlreadyBound is returned when attempting to bind a resource
// that is already bound to a different ID in the state.
type ErrResourceAlreadyBound struct {
	ResourceKey string
	ExistingID  string
	NewID       string
}

func (e ErrResourceAlreadyBound) Error() string {
	if e.ExistingID != e.NewID {
		return fmt.Sprintf("Resource already managed\n\n"+
			"The bundle is already managing a resource for %s with ID '%s'.\n"+
			"To bind to a different resource with ID '%s', you must first unbind the existing resource.",
			e.ResourceKey, e.ExistingID, e.NewID)
	}
	return fmt.Sprintf("Resource already managed\n\nThe bundle is already managing resource for %s and it is bound to the requested ID %s.",
		e.ResourceKey, e.ExistingID)
}

// DMSBindMetadata holds binding data to publish after the bind commits.
type DMSBindMetadata struct {
	Serial        int
	ResourceState dstate.ResourceEntry
}

// BindResult contains the result of a bind operation including any detected changes.
type BindResult struct {
	// DMSMetadata is nil when deployment history is disabled.
	DMSMetadata *DMSBindMetadata
	// HasChanges is true if deploying after bind would make changes to the resource
	HasChanges bool
	// Action is the planned action for the bound resource (e.g., "skip", "update", "recreate")
	Action deployplan.ActionType
	// Plan is the plan a deploy after the bind would run; it is the one presented to the user.
	Plan *deployplan.Plan
	// BindPlan records the bound resource in the state without touching the backend. Applying it
	// to StatePath completes the bind.
	BindPlan *deployplan.Plan
	// recordsHistory is the caller's decision about the history marker (see Bind).
	recordsHistory *bool
	// currentUser is the binding principal's user name, which Apply takes like it does for deploy.
	currentUser string
	// configRoot is the config the plans were made from; applying BindPlan restores from it the
	// sensitive values planning redacted.
	configRoot *config.Root
	// TempStatePath is the path to the temporary state file BindPlan was applied to
	TempStatePath string
	// StatePath is the path to the final state file
	StatePath string
}

// Bind adds an existing workspace resource to a copy of the state and calculates the changes a
// deploy would make to it afterwards. It reuses the regular plan and apply:
//
//  1. Plan against the current state with the resource recorded at resourceID and an empty state.
//     The bound resource's entry is turned into a state-only update: applying it records the
//     resolved config as the resource's state, with no backend call (the bind plan).
//  2. Apply the bind plan to a copy of the state (state file + ".temp-bind") and plan again
//     against it. This is the plan presented to the user.
//
// Call FinalizeBind to apply the bind plan to the state, or Cancel to discard.
//
// recordsHistory decides whether the bound state carries the history marker; the caller derives
// it from the bundle's setting or the workspace's enrollment, as deploy does. nil keeps the
// marker the state already has, for when the enrollment check failed.
func (b *DeploymentBundle) Bind(ctx context.Context, client *databricks.WorkspaceClient, configRoot *config.Root, statePath, resourceKey, resourceID string, recordsHistory *bool) (*BindResult, error) {
	err := b.StateDB.Open(ctx, statePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{})
	if err != nil {
		// State that cannot be read is not the same as state without a binding:
		// the resource may well be managed already, and binding on top of it
		// would take over a resource whose ownership was never checked. A state
		// file that does not exist yet opens successfully as an empty one.
		return nil, fmt.Errorf("cannot check whether %s is already bound: %w", resourceKey, err)
	}
	existingID := b.StateDB.GetResourceID(resourceKey)
	data := b.StateDB.Data
	if _, err := b.StateDB.Finalize(ctx); err != nil {
		log.Warnf(ctx, "failed to finalize state: %v", err)
	}
	if existingID != "" {
		return nil, ErrResourceAlreadyBound{
			ResourceKey: resourceKey,
			ExistingID:  existingID,
			NewID:       resourceID,
		}
	}

	bindPlan, err := b.calculateBindPlan(ctx, client, configRoot, statePath, data, resourceKey, resourceID)
	if err != nil {
		return nil, err
	}

	tmpStatePath := statePath + ".temp-bind"

	// A temp state left by a bind that was killed at the prompt is not this bind's: the plan was
	// made against the state, not against it.
	for _, path := range []string{tmpStatePath, tmpStatePath + ".wal"} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	// Copy existing state to temp location if it exists
	if data, err := os.ReadFile(statePath); err == nil {
		if err := os.WriteFile(tmpStatePath, data, 0o600); err != nil {
			return nil, err
		}
	}

	// Apply takes the user for create recovery, which a bind's state-only update never reaches, so
	// a config without one (a library caller) binds as well.
	var currentUser string
	if user := configRoot.Workspace.CurrentUser; user != nil && user.User != nil {
		currentUser = user.UserName
	}
	if err := b.applyBindPlan(ctx, client, configRoot, tmpStatePath, bindPlan, recordsHistory, currentUser); err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}

	log.Infof(ctx, "Bound %s to id=%s (in temp state)", resourceKey, resourceID)

	// Plan against the temp state: this is the plan to present to the user (change between remote
	// resource and config).
	err = b.StateDB.Open(ctx, tmpStatePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{})
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}
	// FinalizeBind applies the same bind plan to the same state, so it records this entry at this
	// serial.
	var dmsMetadata *DMSBindMetadata
	if b.StateDB.RecordsHistory() {
		resourceState, _ := b.StateDB.GetResourceEntry(resourceKey)
		dmsMetadata = &DMSBindMetadata{Serial: b.StateDB.Data.Serial, ResourceState: resourceState}
	}
	plan, err := b.CalculatePlan(ctx, client, configRoot, nil)
	if _, ferr := b.StateDB.Finalize(ctx); ferr != nil {
		log.Warnf(ctx, "failed to finalize state: %v", ferr)
	}
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}

	// Check if the bound resource has changes
	result := &BindResult{
		DMSMetadata:    dmsMetadata,
		HasChanges:     false,
		Action:         deployplan.Skip,
		Plan:           plan,
		BindPlan:       bindPlan,
		recordsHistory: recordsHistory,
		currentUser:    currentUser,
		configRoot:     configRoot,
		TempStatePath:  tmpStatePath,
		StatePath:      statePath,
	}

	entry := plan.Plan[resourceKey]
	if entry != nil {
		result.Action = entry.Action
		// A state-only entry only records something in the state, so it changes nothing remotely.
		result.HasChanges = result.Action != deployplan.Skip && result.Action != deployplan.Undefined && !entry.IsStateOnly()
	}

	return result, nil
}

// calculateBindPlan plans against data with resourceKey recorded at resourceID and an empty
// state, and returns the plan that records the resource's resolved config as its state.
//
// The plan holds the bound resource as a state-only update. Its dependencies are kept as skipped
// entries: the graph needs every node an entry depends on, and the dependency edges are saved in
// the state alongside the resource.
func (b *DeploymentBundle) calculateBindPlan(ctx context.Context, client *databricks.WorkspaceClient, configRoot *config.Root, statePath string, data dstate.Database, resourceKey, resourceID string) (*deployplan.Plan, error) {
	data.State = maps.Clone(data.State)
	if data.State == nil {
		data.State = make(map[string]dstate.ResourceEntry)
	}
	// An empty state, like migrate records: the plan fills it in from the config.
	data.State[resourceKey] = dstate.ResourceEntry{ID: resourceID, State: json.RawMessage("{}")}

	b.StateDB.OpenWithData(statePath, data)
	b.bindResourceKey = resourceKey
	plan, err := b.CalculatePlan(ctx, client, configRoot, nil)
	b.bindResourceKey = ""
	if _, ferr := b.StateDB.Finalize(ctx); ferr != nil {
		log.Warnf(ctx, "failed to finalize state: %v", ferr)
	}
	if err != nil {
		return nil, err
	}

	// Created by the next deploy. They go before the selection: while they are in the plan, the
	// selection keeps what they reach, and the apply reads the bound resource from the backend to
	// resolve the references to it that these entries make.
	delete(plan.Plan, resourceKey+".permissions")
	delete(plan.Plan, resourceKey+".grants")

	if err := plan.FilterToSelected(ctx, []string{strings.TrimPrefix(resourceKey, "resources.")}); err != nil {
		return nil, err
	}
	for key, entry := range plan.Plan {
		if key != resourceKey {
			// Deployed, and recorded in the state, by the next deploy.
			plan.Plan[key] = &deployplan.PlanEntry{DependsOn: entry.DependsOn, Action: deployplan.Skip}
		}
	}

	entry := plan.Plan[resourceKey]
	// Applying anything else would deploy the resource: for an empty ID the plan has the entry as a
	// create, and the apply would call the backend before the user approved anything.
	if entry == nil || entry.Action != deployplan.Update || !entry.StateOnly {
		return nil, fmt.Errorf("internal error: the bind plan for %s must be a state-only update, got %v", resourceKey, entry)
	}
	// References planning could not resolve point at resources whose values are only known after
	// they are deployed. The state records them unresolved; the next deploy resolves them.
	entry.NewState.Refs = nil

	adapter, err := b.getAdapterForKey(resourceKey)
	if err != nil {
		return nil, err
	}
	// Copy the remote etag for opted-in resources and for Genie Spaces, whose existing plan diffs
	// also need the bound baseline. The etag comes from remote, not the user. Without it, consent
	// checks miss remote edits and the next plan can show a bogus update.
	if (adapter.ResourceConfig().RequireEtag || config.GetResourceTypeFromKey(resourceKey) == "genie_spaces") && entry.RemoteState != nil {
		etag, err := structaccess.Get(entry.RemoteState, structpath.NewStringKey(nil, "etag"))
		if err == nil && etag != nil {
			if etagStr, ok := etag.(string); ok && etagStr != "" {
				if err := b.setNewStateField(entry, resourceKey, "etag", etagStr); err != nil {
					return nil, err
				}
			}
		}
	}

	return plan, nil
}

// setNewStateField sets field of the state-only entry's new state, which RecordState saves at apply
// without a backend call.
func (b *DeploymentBundle) setNewStateField(entry *deployplan.PlanEntry, resourceKey, field string, value any) error {
	adapter, err := b.getAdapterForKey(resourceKey)
	if err != nil {
		return err
	}
	sv, err := entry.NewState.ToStructVar(adapter.StateType())
	if err != nil {
		return fmt.Errorf("%s: loading new state: %w", resourceKey, err)
	}
	if err := structaccess.Set(sv.Value, structpath.NewStringKey(nil, field), value); err != nil {
		return fmt.Errorf("%s: setting %s: %w", resourceKey, field, err)
	}
	return sv.SyncToJSON(entry.NewState)
}

// applyBindPlan applies the bind plan to the state at statePath with the regular deploy apply.
func (b *DeploymentBundle) applyBindPlan(ctx context.Context, client *databricks.WorkspaceClient, configRoot *config.Root, statePath string, bindPlan *deployplan.Plan, recordsHistory *bool, currentUser string) error {
	err := b.StateDB.Open(ctx, statePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{})
	if err != nil {
		return err
	}
	// The plan was made against this state, which may have changed or vanished while the user was
	// deciding.
	if err := ValidatePlanAgainstState(&b.StateDB, bindPlan); err != nil {
		_, _ = b.StateDB.Finalize(ctx)
		return err
	}
	// The marker follows the caller's decision, not the loaded state. The bind records its history
	// operation in phases.Bind, not through the state's recorder.
	if recordsHistory != nil {
		b.StateDB.SetHistoryMarker(*recordsHistory)
	}
	if err := b.StateDB.UpgradeToWrite(ctx); err != nil {
		_, _ = b.StateDB.Finalize(ctx)
		return err
	}

	err = b.InitForApply(ctx, client, bindPlan, configRoot)
	if err == nil {
		b.apply(ctx, client, bindPlan, currentUser, false, maxWaitUnset)
	}

	// Finalize even if Apply failed, so the state stays consistent with what was applied.
	_, ferr := b.StateDB.Finalize(ctx)
	if err != nil {
		return err
	}
	if logdiag.HasError(ctx) {
		return errors.New("recording the bound resource in the state failed")
	}
	return ferr
}

// FinalizeBind completes the bind operation by applying the bind plan to the state.
func (b *DeploymentBundle) FinalizeBind(ctx context.Context, client *databricks.WorkspaceClient, result *BindResult) error {
	defer result.Cancel()
	return b.applyBindPlan(ctx, client, result.configRoot, result.StatePath, result.BindPlan, result.recordsHistory, result.currentUser)
}

// Cancel cleans up temp state without committing changes.
func (result *BindResult) Cancel() {
	if result != nil && result.TempStatePath != "" {
		os.Remove(result.TempStatePath)
	}
}

// Unbind removes a resource from direct engine state without deleting
// the workspace resource. Also removes associated permissions/grants entries.
// recordsHistory decides whether the unbind records history, as for Bind.
func (b *DeploymentBundle) Unbind(ctx context.Context, statePath, resourceKey string, recordsHistory *bool) (*DMSUnbindMetadata, error) {
	if err := b.StateDB.Open(ctx, statePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}); err != nil {
		return nil, err
	}
	if recordsHistory != nil {
		b.StateDB.SetHistoryMarker(*recordsHistory)
	}
	if err := b.StateDB.UpgradeToWrite(ctx); err != nil {
		return nil, err
	}

	// Delete the main resource. An already unbound resource is still deleted so the serial moves,
	// as it always has, but only entries the state held are recorded as removed.
	_, held := b.StateDB.Data.State[resourceKey]
	if err := b.StateDB.DeleteState(ctx, resourceKey, false); err != nil {
		return nil, err
	}
	log.Infof(ctx, "Unbound %s", resourceKey)
	var removed []string
	if held {
		removed = append(removed, resourceKey)
	}

	// Also delete associated permissions/grants if they exist
	// These are stored as "resources.jobs.foo.permissions" or "resources.schemas.bar.grants"
	for _, key := range []string{resourceKey + ".permissions", resourceKey + ".grants"} {
		if _, ok := b.StateDB.Data.State[key]; !ok {
			continue
		}
		if err := b.StateDB.DeleteState(ctx, key, false); err != nil {
			return nil, err
		}
		log.Infof(ctx, "Unbound %s", key)
		removed = append(removed, key)
	}

	// Finalize commits the WAL under the next serial and then clears Data, so take it now.
	serial := b.StateDB.Data.Serial + 1
	if _, err := b.StateDB.Finalize(ctx); err != nil {
		return nil, err
	}
	if !b.StateDB.RecordsHistory() || len(removed) == 0 {
		return nil, nil
	}
	return &DMSUnbindMetadata{Serial: serial, Removed: removed}, nil
}

// DMSUnbindMetadata holds unbinding data to publish after the unbind commits. It is nil when
// deployment history is disabled or nothing was removed. Removed lists the dropped state keys.
type DMSUnbindMetadata struct {
	Serial  int
	Removed []string
}

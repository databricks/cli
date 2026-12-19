package direct

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/log"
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
	// Plan contains the full deployment plan for the bound resource
	Plan *deployplan.Plan
	// TempStatePath is the path to the temporary state file
	TempStatePath string
	// StatePath is the path to the final state file
	StatePath string
}

// Bind adds an existing workspace resource to a temporary state and calculates
// if there will be any changes when deploying.
//
// Flow:
// 1. Load current state file
// 2. Update id of the target resource
// 3. Update state path to temp file (state file + ".temp-bind")
// 4. Perform plan + update to populate state with resolved config
// 5. Calculate plan again - this is the plan presented to the user
//
// Call Finalize to commit the state or Cancel to discard.
//
// recordsHistory decides whether the bound state carries the history marker; the caller derives
// it from the bundle's setting or the workspace's enrollment, as deploy does. nil keeps the
// marker the state already has, for when the enrollment check failed.
func (b *DeploymentBundle) Bind(ctx context.Context, client *databricks.WorkspaceClient, configRoot *config.Root, statePath, resourceKey, resourceID string, recordsHistory *bool) (*BindResult, error) {
	// Check if the resource is already managed (bound to a different ID)
	var checkStateDB dstate.DeploymentState
	if err := checkStateDB.Open(ctx, statePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{}); err != nil {
		// State that cannot be read is not the same as state without a binding:
		// the resource may well be managed already, and binding on top of it
		// would take over a resource whose ownership was never checked. A state
		// file that does not exist yet opens successfully as an empty one.
		return nil, fmt.Errorf("cannot check whether %s is already bound: %w", resourceKey, err)
	}
	existingID := checkStateDB.GetResourceID(resourceKey)
	if _, err := checkStateDB.Finalize(ctx); err != nil {
		log.Warnf(ctx, "failed to finalize state: %v", err)
	}
	if existingID != "" {
		return nil, ErrResourceAlreadyBound{
			ResourceKey: resourceKey,
			ExistingID:  existingID,
			NewID:       resourceID,
		}
	}

	tmpStatePath := statePath + ".temp-bind"

	// Copy existing state to temp location if it exists
	if data, err := os.ReadFile(statePath); err == nil {
		if err := os.WriteFile(tmpStatePath, data, 0o600); err != nil {
			return nil, err
		}
	}

	// Open temp state
	err := b.StateDB.Open(ctx, tmpStatePath, dstate.ReadingFile, dstate.WithRecovery(false), dstate.OpenDmsArgs{})
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}
	// The marker follows the caller's decision, not the loaded state; the recorder stays
	// detached until approval.
	if recordsHistory != nil {
		b.StateDB.SetHistoryMarker(*recordsHistory)
	}
	if err := b.StateDB.UpgradeToWrite(); err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}

	// Save state with ID and empty state (like migrate does)
	err = b.StateDB.SaveState(ctx, resourceKey, resourceID, struct{}{}, nil)
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}

	// Finalize to persist temp state to disk
	_, err = b.StateDB.Finalize(ctx)
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}

	log.Infof(ctx, "Bound %s to id=%s (in temp state)", resourceKey, resourceID)

	// First plan + update: populate state with resolved config
	err = b.StateDB.Open(ctx, tmpStatePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{})
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}
	plan, err := b.CalculatePlan(ctx, client, configRoot)
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}
	if _, err := b.StateDB.Finalize(ctx); err != nil {
		log.Warnf(ctx, "failed to finalize state: %v", err)
	}

	// Populate the state with the resolved config
	entry := plan.Plan[resourceKey]
	sv, ok := b.StateCache.Load(resourceKey)
	if ok && sv != nil {
		var dependsOn []deployplan.DependsOnEntry
		if entry != nil {
			dependsOn = entry.DependsOn
		}

		// Copy etag from remote state for resources that use etag-based drift
		// detection (dashboards, genie spaces, and genie agents). The etag comes
		// from remote, not the user. If we don't store it in state, we won't
		// detect remote drift correctly and the next plan shows a bogus update.
		if (strings.Contains(resourceKey, ".dashboards.") || strings.Contains(resourceKey, ".genie_spaces.") || strings.Contains(resourceKey, ".genie_agents.")) && entry != nil && entry.RemoteState != nil {
			etag, err := structaccess.Get(entry.RemoteState, structpath.NewStringKey(nil, "etag"))
			if err == nil && etag != nil {
				if etagStr, ok := etag.(string); ok && etagStr != "" {
					_ = structaccess.Set(sv.Value, structpath.NewStringKey(nil, "etag"), etagStr)
				}
			}
		}

		// Preserve the generated application ID for references after binding.
		if strings.Contains(resourceKey, ".service_principals.") && entry != nil && entry.RemoteState != nil {
			applicationID, err := structaccess.Get(entry.RemoteState, structpath.NewStringKey(nil, "application_id"))
			if err == nil && applicationID != nil {
				_ = structaccess.Set(sv.Value, structpath.NewStringKey(nil, "application_id"), applicationID)
			}
		}

		adapter, err := b.getAdapterForKey(resourceKey)
		if err != nil {
			os.Remove(tmpStatePath)
			return nil, err
		}

		// Record the internal ID from the remote state, as every save during deploy does.
		if entry != nil {
			if err := adapter.RecordInternalID(sv.Value, entry.RemoteState); err != nil {
				os.Remove(tmpStatePath)
				return nil, fmt.Errorf("recording internal id: %w", err)
			}
		}

		// The state comes from the config, but bind deploys nothing.
		state, err := adapter.StateWithoutApply(sv.Value)
		if err != nil {
			os.Remove(tmpStatePath)
			return nil, fmt.Errorf("preparing state: %w", err)
		}

		// Compact hashed_fields fields so the persisted state stays small. Not needed for
		// correctness — the next plan (CalculatePlan) compacts the saved state on read.
		compacted, err := dresources.CompactState(adapter.ResourceConfig(), state)
		if err != nil {
			os.Remove(tmpStatePath)
			return nil, fmt.Errorf("compacting state: %w", err)
		}

		err = b.StateDB.Open(ctx, tmpStatePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{})
		if err != nil {
			os.Remove(tmpStatePath)
			return nil, err
		}
		if err := b.StateDB.UpgradeToWrite(); err != nil {
			os.Remove(tmpStatePath)
			return nil, err
		}

		err = b.StateDB.SaveState(ctx, resourceKey, resourceID, compacted, dependsOn)
		if err != nil {
			os.Remove(tmpStatePath)
			return nil, err
		}

		_, err = b.StateDB.Finalize(ctx)
		if err != nil {
			os.Remove(tmpStatePath)
			return nil, err
		}
	}

	// Second plan: this is the plan to present to the user (change between remote resource and config)
	err = b.StateDB.Open(ctx, tmpStatePath, dstate.ReadingFile, dstate.WithRecovery(true), dstate.OpenDmsArgs{})
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}
	var dmsMetadata *DMSBindMetadata
	if b.StateDB.RecordsHistory() {
		resourceState, _ := b.StateDB.GetResourceEntry(resourceKey)
		dmsMetadata = &DMSBindMetadata{Serial: b.StateDB.Data.Serial, ResourceState: resourceState}
	}
	plan, err = b.CalculatePlan(ctx, client, configRoot)
	if _, ferr := b.StateDB.Finalize(ctx); ferr != nil {
		log.Warnf(ctx, "failed to finalize state: %v", ferr)
	}
	if err != nil {
		os.Remove(tmpStatePath)
		return nil, err
	}

	// Check if the bound resource has changes
	result := &BindResult{
		DMSMetadata:   dmsMetadata,
		HasChanges:    false,
		Action:        deployplan.Skip,
		Plan:          plan,
		TempStatePath: tmpStatePath,
		StatePath:     statePath,
	}

	entry = plan.Plan[resourceKey]
	if entry != nil {
		result.Action = entry.Action
		// A state-only entry changes only the state, nothing remotely. The internal ID needs none:
		// bind recorded it above.
		result.HasChanges = result.Action != deployplan.Skip && result.Action != deployplan.Undefined && !entry.IsStateOnly()
	}

	return result, nil
}

// Finalize completes the bind operation by renaming the temp state to the final location.
func (result *BindResult) Finalize() error {
	if result == nil || result.TempStatePath == "" {
		return nil
	}
	return os.Rename(result.TempStatePath, result.StatePath)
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
	if err := b.StateDB.UpgradeToWrite(); err != nil {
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

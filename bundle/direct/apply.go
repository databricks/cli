package direct

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	bundleenv "github.com/databricks/cli/bundle/env"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/apierr"
)

func (d *DeploymentUnit) withResourceKey(ctx context.Context) context.Context {
	// Match plan output (e.g. "job_runs.foo"), not the internal "resources." form.
	return dresources.WithResourceKey(ctx, strings.TrimPrefix(d.ResourceKey, "resources."))
}

func (d *DeploymentUnit) Destroy(ctx context.Context, db *dstate.DeploymentState, entry *deployplan.PlanEntry) error {
	ctx = log.WithPrefix(ctx, "destroying "+d.ResourceKey)
	ctx = d.withResourceKey(ctx)
	id := db.GetResourceID(d.ResourceKey)
	if id == "" {
		log.Infof(ctx, "Cannot delete %s: missing from state", d.ResourceKey)
		return nil
	}

	return d.Delete(ctx, db, id, entry)
}

func (d *DeploymentUnit) Deploy(ctx context.Context, db *dstate.DeploymentState, newState any, actionType deployplan.ActionType, planEntry *deployplan.PlanEntry) error {
	ctx = log.WithPrefix(ctx, "deploying "+d.ResourceKey)
	ctx = d.withResourceKey(ctx)
	if actionType == deployplan.Create {
		if planEntry.Settling {
			oldID := db.GetResourceID(d.ResourceKey)
			if entry, _ := db.GetResourceEntry(d.ResourceKey); entry.DeletionPending {
				// An earlier recreate deleted the old resource and did not see it gone.
				if err := d.waitGone(dresources.WithResourceMaxWait(ctx, d.MaxWait), oldID); err != nil {
					return err
				}
				if err := db.DeleteState(ctx, d.ResourceKey, true); err != nil {
					return fmt.Errorf("deleting state: %w", err)
				}
				return d.Create(ctx, db, newState)
			}
			// The plan found the old resource being deleted (see PlanEntry.Settling).
			if err := d.waitDeleted(ctx, oldID); err != nil {
				return err
			}
		}
		return d.Create(ctx, db, newState)
	}

	oldID := db.GetResourceID(d.ResourceKey)
	if planEntry.ID != "" {
		// The plan found the resource through adoption or at its renamed ID.
		oldID = planEntry.ID
	}
	if oldID == "" {
		return errors.New("state entry not found")
	}
	switch actionType {
	case deployplan.Recreate:
		return d.Recreate(ctx, db, oldID, newState)
	case deployplan.Update:
		switch {
		case planEntry.ChangesID && planEntry.StateOnly:
			return d.Rekey(ctx, db, oldID, newState, planEntry)
		case planEntry.ChangesID:
			return d.UpdateWithID(ctx, db, oldID, newState, planEntry)
		case planEntry.StateOnly:
			err := d.RecordState(ctx, db, oldID, newState, planEntry)
			if err != nil || !planEntry.Settling {
				return err
			}
			return d.waitSettled(ctx, oldID, planEntry.RemoteState)
		default:
			return d.Update(ctx, db, oldID, newState, planEntry)
		}
	default:
		return fmt.Errorf("internal error: unexpected actionType: %#v", actionType)
	}
}

// Create creates the resource and records its state.
//
// A create request that fails uncertainly, for a resource with name_field and create_time_field, is
// recovered by looking the resource up by name (lookUpCreated) and binding it (bind). Limits:
//   - Ours is told from another only by create time and creator: a resource the same identity
//     creates under the name within the window is taken, and a later destroy deletes it. So after a
//     deletion freed the name during the deploy, a resource found is not taken.
//   - The lookup and a repeated create are not atomic.
//   - A deploy killed while waiting for a bound resource to settle leaves it untracked, and so does
//     a refusal of what is in fact ours; 'bundle deployment bind' takes it.
//   - A create rejected without having applied, or refused, drops a state entry at the name (see
//     dropStaleName); one that may have applied keeps it, and so does an entry that records an internal ID.
func (d *DeploymentUnit) Create(ctx context.Context, db *dstate.DeploymentState, newState any) error {
	var newID string
	var remoteState any
	var p progress
	// Set when DoCreate skipped or cut short a wait under MaxWait.
	notWaited := false
	// Set when DoCreate left the resource pending (see dresources.Pending).
	pending := false
	// createErr is the error of the latest DoCreate; err may replace it with a lookup's.
	var err, createErr error
	// The first create request, from which a resource found by name counts as created by this deploy.
	start := time.Now()
	// Set when the SDK may have applied an attempt of the latest DoCreate that then failed with
	// "already exists" (see httptransport.WriteMayHaveApplied).
	writeMayHaveApplied := false
	// released counts the repeats after a create rejected because a resource being deleted holds the
	// name. recovered counts the repeats after a lookup found the resource missing (see lookUpCreated).
	released, recovered := 0, 0
	for {
		// For DoCreate, retry feature is opt-in via retrySafe(err) error wrapper. A create that
		// reported progress is not repeated: the resource exists, and an update finishes it.
		_, err = retry.With(ctx, func(ctx context.Context, err error) bool {
			return p.id == "" && dresources.IsRetrySafe(ctx, err)
		}, func(context.Context) (struct{}, error) {
			var e error
			// Tracked per attempt, so that the SDK's own repeats are known (see writeMayHaveApplied).
			writeCtx := httptransport.WithWriteTracking(dresources.WithPending(dresources.WithNotWaited(dresources.WithResourceMaxWait(ctx, d.MaxWait), &notWaited), &pending))
			newID, remoteState, e = d.Adapter.DoCreate(d.withProgress(writeCtx, db, nil, &p), newState)
			writeMayHaveApplied = httptransport.WriteMayHaveApplied(writeCtx)
			return struct{}{}, e
		})
		err = dresources.UnwrapRetrySafe(err)
		createErr = err
		if err == nil || p.id != "" {
			break
		}
		// A create that failed uncertainly may have created the resource, and so may one the SDK
		// repeated that the backend rejects as existing. Looking it up by name tells, when the
		// resource names it (see name_field and create_time_field).
		if d.Adapter.ResourceConfig().CreateTimeField != "" && (httptransport.IsUncertainWrite(ctx, err) || dresources.IsAlreadyExists(err) && (recovered > 0 || writeMayHaveApplied)) {
			remote, found, freed, lookErr := d.lookUpCreated(ctx, newState, start, released > 0, err)
			if lookErr != nil {
				err = lookErr
				break
			}
			if found {
				return d.bind(ctx, db, newState, remote, err)
			}
			if freed {
				// A deletion released the name, as waitNameReleased below waits for one, and the create
				// is repeated after the same pause: the backend can hold a name briefly after the
				// resource is gone.
				if released == maxNameReleases {
					break
				}
				if pauseErr := retry.PauseFor(ctx, err, retry.Interval(ctx, time.Second<<released)); pauseErr != nil {
					err = pauseErr
					break
				}
				released++
				continue
			}
			if recovered == retry.MaxRetries {
				break
			}
			recovered++
			if pauseErr := retry.Pause(ctx, err); pauseErr != nil {
				err = pauseErr
				break
			}
			continue
		}
		if released == maxNameReleases {
			break
		}
		again, waitErr := d.waitNameReleased(ctx, newState, err, released)
		if waitErr != nil {
			err = waitErr
		}
		if !again {
			break
		}
		released++
	}
	if err != nil {
		if p.id != "" {
			return p.failed(err)
		}
		// A create that may have applied keeps the entry, unless the lookup refused what holds the
		// name: the next plan reads the resource there, which may be the one this create made. A
		// repeat after a lookup (recovered) follows an attempt that may have applied.
		if dresources.IsNotUsed(err) || !httptransport.IsUncertainWrite(ctx, createErr) && !writeMayHaveApplied && recovered == 0 {
			err = d.dropStaleName(ctx, db, newState, err)
		}
		if p.err != nil {
			return fmt.Errorf("%w (%w)", err, p.err)
		}
		// No need to prefix error, there is no ambiguity (only one operation - DoCreate) and no additional context (like id)
		return err
	}
	// An empty id would be saved as-is, and the next plan would treat the resource as missing and create it again.
	if newID == "" {
		return errors.New("create returned an empty resource id")
	}
	// The progress was recorded under p.id, so another id would leave that entry pointing at a
	// different object than the final state.
	if p.id != "" && newID != p.id {
		return fmt.Errorf("internal error: create returned id=%s, but reported progress for id=%s", newID, p.id)
	}

	log.Infof(ctx, "Created %s id=%#v", d.ResourceKey, newID)

	err = d.SetRemoteState(remoteState)
	if err != nil {
		return err
	}

	// A wait in DoCreate that MaxWait skipped or cut short leaves the resource as its last
	// progress report recorded it, so the next deploy applies the rest.
	savedState := newState
	if notWaited && p.id != "" {
		savedState = p.state
	}
	// Recorded before the wait so the new resource stays tracked if the wait fails or the deploy
	// is killed.
	err = d.saveState(ctx, db, newID, savedState, d.DependsOn, nil)
	if err != nil {
		return fmt.Errorf("saving state after creating id=%s: %w", newID, err)
	}
	// A progress report that could not be recorded fails the deploy, now that the state is saved.
	if p.err != nil {
		return p.err
	}

	// MaxWait already stopped a wait in DoCreate, which warned about it.
	if notWaited {
		d.createNotWaited = true
		return nil
	}
	if !pending {
		return nil
	}
	waitRemoteState, waited, err := d.settle(ctx, newID, remoteState, "its creation")
	if err != nil {
		return fmt.Errorf("waiting after creating id=%s: %w", newID, err)
	}
	d.createNotWaited = !waited
	return d.SetRemoteState(waitRemoteState)
}

// lookUpCreated looks up by name the resource that a create which failed with createErr may have
// created. It returns the resource to bind when this deployment created it. It returns found false
// when the resource is missing, freed when it waited for a resource being deleted that held the
// name to be gone, and an error when it is not this deployment's, which is returned in place of
// createErr. After released, a deletion freed the name during this deploy: then a resource found
// may be one another deployment created since, so it is not taken.
func (d *DeploymentUnit) lookUpCreated(ctx context.Context, newState any, start time.Time, released bool, createErr error) (remote any, found, freed bool, err error) {
	name := d.Adapter.Name(newState)
	// The read is retried as the create request is: one that fails uncertainly may still be answered.
	remote, err = retry.With(ctx, httptransport.IsUncertainWrite, func(ctx context.Context) (any, error) {
		return d.Adapter.DoRead(ctx, name)
	})
	if apierr.IsMissing(err) {
		return nil, false, false, nil
	}
	if err != nil {
		log.Warnf(ctx, "checking whether %s was created: %s", name, err)
		return nil, false, false, createErr
	}
	if status, _ := d.Adapter.Status(ctx, remote); status == dresources.StatusDeleting {
		// A resource being deleted holds the name: once it is gone, the create is repeated.
		if err := d.waitDeleted(ctx, name); err != nil {
			return nil, false, false, err
		}
		return nil, false, true, nil
	}
	if released {
		return nil, false, false, dresources.NotUsedError(name+" exists, but a deletion freed its name during this deploy, so it is not known to be created by this deployment", createErr)
	}
	if err := d.Adapter.CheckCreated(ctx, name, remote, start, createErr); err != nil {
		return nil, false, false, err
	}
	return remote, true, false, nil
}

// bind takes the resource that a create which failed with createErr created under its name: the
// config is recorded as the state, as a create that succeeded records it, and the resource is then
// updated by the diff the next plan would show between the two (see classifyChanges). A diff that
// needs a recreate is not taken: the error names the fields and wraps createErr. A resource still
// settling is diffed once it has settled, since until then its read need not show what the create
// requested (a serving endpoint's config is pending). When the wait fails or MaxWait stops it, only a
// recreate the read already shows is a reason not to take the resource (see visibleRecreateFields):
// it is recorded without the diff, which the next deploy applies.
func (d *DeploymentUnit) bind(ctx context.Context, db *dstate.DeploymentState, newState, remote any, createErr error) error {
	name := d.Adapter.Name(newState)
	// The ID as a create that succeeded records it: the backend's, which may differ in case from
	// the config's (UC lowercases a schema's name).
	found, err := d.Adapter.RemapState(remote)
	if err != nil {
		return fmt.Errorf("interpreting remote state id=%q: %w", name, err)
	}
	id := d.Adapter.Name(found)
	if id == "" {
		return fmt.Errorf("internal error: no id for %s found after the failed create request", name)
	}
	waited := true
	if status, _ := d.Adapter.Status(ctx, remote); status != dresources.StatusReady {
		// A recreate the read already shows is known before the wait.
		changes, err := d.bindChanges(ctx, newState, remote)
		if err != nil {
			return err
		}
		if fields := visibleRecreateFields(changes); fields != "" {
			return d.notTaken(ctx, db, newState, fields, createErr)
		}
		unsettled := remote
		settled, settledWaited, err := d.settle(ctx, name, remote, "its creation")
		if err != nil {
			// Ours by the lookup: untracked, it would make every later create fail, and destroy skip it.
			if saveErr := d.saveState(ctx, db, id, newState, d.DependsOn, unsettled); saveErr != nil {
				return fmt.Errorf("saving state id=%s: %w", id, saveErr)
			}
			return fmt.Errorf("waiting for %s, which a failed create request created: %w", name, err)
		}
		remote, waited = settled, settledWaited
	}
	var changes deployplan.Changes
	if waited {
		var err error
		changes, err = d.bindChanges(ctx, newState, remote)
		if err != nil {
			return err
		}
		if fields := recreateFields(changes); fields != "" {
			return d.notTaken(ctx, db, newState, fields, createErr)
		}
	}

	// Info, not Warn: the deploy got the resource it asked for, so there is nothing to act on.
	log.Infof(ctx, "using %s, created despite the failed create request: %s", id, strings.TrimSpace(diag.FormatAPIErrorSummary(createErr)))
	err = d.SetRemoteState(remote)
	if err != nil {
		return err
	}
	// Recorded before the update, so the resource stays tracked if the update fails.
	err = d.saveState(ctx, db, id, newState, d.DependsOn, remote)
	if err != nil {
		return fmt.Errorf("saving state id=%s: %w", id, err)
	}
	if !waited {
		d.createNotWaited = true
		return nil
	}
	if getMaxAction(changes) == deployplan.Skip {
		return nil
	}
	return d.Update(ctx, db, id, newState, &deployplan.PlanEntry{
		Changes:     changes,
		RemoteState: remote,
	})
}

// bindChanges is the diff bind updates the resource by. It is taken against the config, as the
// create would have recorded it: against the remote state as the saved one, a field the API marks
// as set (ForceSendFields, such as the route_optimized it returns for an endpoint whose config omits
// it) would count as a change.
func (d *DeploymentUnit) bindChanges(ctx context.Context, newState, remote any) (deployplan.Changes, error) {
	localState, err := dresources.CompactState(d.Adapter.ResourceConfig(), newState)
	if err != nil {
		return nil, err
	}
	changes, _, err := classifyChanges(ctx, d.Adapter, nil, false, d.Adapter.Name(newState), localState, remote, localState, newState, nil)
	return changes, err
}

// recreateFields lists, sorted and comma-separated, the fields whose change needs a recreate.
func recreateFields(changes deployplan.Changes) string {
	return joinFields(changes, func(ch *deployplan.ChangeDesc) bool { return ch.Action == deployplan.Recreate })
}

// visibleRecreateFields is recreateFields for the read of a resource still settling: only a field
// the read has a value for, such as an endpoint's type. One it leaves out, such as a serving
// endpoint's config while it is pending, may still become what the create requested.
func visibleRecreateFields(changes deployplan.Changes) string {
	return joinFields(changes, func(ch *deployplan.ChangeDesc) bool { return ch.Action == deployplan.Recreate && ch.Remote != nil })
}

// joinFields names each included field with the value the resource has and the one the config
// sets, e.g. `endpoint_type "STORAGE_OPTIMIZED" (config: "STANDARD")`.
func joinFields(changes deployplan.Changes, include func(*deployplan.ChangeDesc) bool) string {
	var fields []string
	for path, ch := range changes {
		if include(ch) {
			fields = append(fields, fmt.Sprintf("%s %s (config: %s)", path, fieldValue(ch.Remote), fieldValue(ch.New)))
		}
	}
	slices.Sort(fields)
	return strings.Join(fields, ", ")
}

func fieldValue(v any) string {
	if v == nil {
		return "unset"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// notTaken is the error for a resource found by name whose fields need a recreate (see dropStaleName).
func (d *DeploymentUnit) notTaken(ctx context.Context, db *dstate.DeploymentState, newState any, fields string, createErr error) error {
	name := d.Adapter.Name(newState)
	err := dresources.NotUsedError(fmt.Sprintf("%s exists with %s, which needs a recreate to match the config, so it is not taken as created by this deployment", name, fields), createErr)
	return d.dropStaleName(ctx, db, newState, err)
}

// dropStaleName drops the state entry of a resource whose create failed, if it is recorded at the
// name the create asked for (see name_field). The plan planned the create because the resource the
// entry recorded was missing, so the entry is stale; and as the name is the ID, it would now point
// at whatever holds the name, which the next deploy would update, or destroy delete. It returns
// createErr, the error the create fails with, saying how to manage the resource again in case it is
// the bundle's after all: one the plan found missing by a temporary 404, or one renamed back.
func (d *DeploymentUnit) dropStaleName(ctx context.Context, db *dstate.DeploymentState, newState any, createErr error) error {
	id := db.GetResourceID(d.ResourceKey)
	if d.Adapter.ResourceConfig().NameField == "" || id == "" || id != d.Adapter.Name(newState) {
		return createErr
	}
	if d.Adapter.HasInternalID() {
		// An entry with an internal ID tells ours from what holds the name (see internal_id_field):
		// the plan neither updates nor deletes another object there, and finds ours if it moved.
		saved, err := d.loadPersistedState(db)
		if err != nil {
			return fmt.Errorf("%w (%w)", createErr, err)
		}
		internalID, err := d.Adapter.InternalID(saved)
		if err != nil {
			return fmt.Errorf("%w (%w)", createErr, err)
		}
		if internalID != "" {
			return createErr
		}
	}
	if err := db.DeleteState(ctx, d.ResourceKey, false); err != nil {
		return fmt.Errorf("%w (%w)", createErr, err)
	}
	key := d.ResourceKey[strings.LastIndex(d.ResourceKey, ".")+1:]
	return fmt.Errorf("%w; %s is no longer recorded in the state; if it is this bundle's, run 'bundle deployment bind %s %s' to manage it again", createErr, id, key, id)
}

func (d *DeploymentUnit) Recreate(ctx context.Context, db *dstate.DeploymentState, oldID string, newState any) error {
	oldState, err := d.loadPersistedState(db)
	if err != nil {
		return err
	}

	// Note, unlike Delete(), we hard error on 403 here intentionally.
	// MANAGED_BY_PARENT is still disregarded — the subsequent Create with
	// replace_existing=true will reconfigure the parent-managed resource in
	// place, matching the Terraform provider's recreate behavior.
	// See Update for the context.
	deleteAttempts := 0
	err = retry.Delete(ctx, apierr.IsMissing, func(context.Context) error {
		deleteAttempts++
		return d.Adapter.DoDelete(retry.WithWritesRetried(ctx), oldID, oldState)
	})
	// Neither an adapter without DoDelete nor a first-attempt typed-missing result
	// establishes a deletion.
	deleted := d.Adapter.HasDoDelete() && err == nil
	managedByParent := isManagedByParent(err)
	if err != nil && !apierr.IsMissing(err) && !managedByParent {
		if !d.deleteConfirmedGone(ctx, oldID) {
			return fmt.Errorf("deleting old id=%s: %w", oldID, err)
		}
		logDeletedDespiteError(ctx, d.ResourceKey, oldID, err)
		// After accepted teardown, multiple engine-visible attempts permit counting
		// a delete, not proving causation. SDK-internal retries can be undercounted.
		deleted = deleteAttempts > 1
	}

	// Wait for asynchronous teardown to finish before re-creating the same name. The entry is
	// kept, marked, until the old resource is gone, so a deploy interrupted or failing here
	// resumes the wait (see dstate.ResourceEntry.DeletionPending). The general delete-wait stays
	// uncapped; we only pass the already-resolved RESOURCE_MAX_WAIT so a resource that opts in
	// can bound its own poll by it.
	if d.Adapter.HasWaitAfterDelete() {
		if err := db.MarkDeletionPending(ctx, d.ResourceKey, oldID); err != nil {
			return fmt.Errorf("recording pending deletion id=%s: %w", oldID, err)
		}
		if err := d.waitGone(dresources.WithResourceMaxWait(ctx, d.MaxWait), oldID); err != nil {
			return err
		}
	}

	// Drop the state entry so a subsequent failure of Create leaves no malformed (empty-ID)
	// entry behind. The next plan will see "no state" and retry as Create.
	//
	// Recorded as a recreate rather than a delete: if the create below fails, this is the
	// operation DMS is left with, and it says the resource is mid-recreate.
	err = db.DeleteState(ctx, d.ResourceKey, true)
	if err != nil {
		return fmt.Errorf("deleting state: %w", err)
	}
	d.recreateDeleted = deleted

	return d.Create(ctx, db, newState)
}

func (d *DeploymentUnit) Update(ctx context.Context, db *dstate.DeploymentState, id string, newState any, planEntry *deployplan.PlanEntry) error {
	if !d.Adapter.HasDoUpdate() {
		return fmt.Errorf("internal error: DoUpdate not implemented for resource %s", d.ResourceKey)
	}

	var p progress
	// With repeats the update, so the transport leaves its writes to With; its reads, such as
	// polling the operation it starts, keep the transport's retries. After a cut-off response the
	// backend applied the update, and some updates (an app deployment, a cluster start, a volume
	// rename) are not safe to apply twice, so only an update its resource marks retrySafe is
	// repeated then. An update that reported progress is not repeated in this deploy, as a create
	// is not: a resource whose update carries the planned etag would send an etag that its own
	// first write already replaced. The next deploy plans an update from a fresh read and
	// finishes it. DoUpdate also gets the resolved RESOURCE_MAX_WAIT, so a resource that waits
	// before its update can bound that wait by it.
	updateCtx := dresources.WithResourceMaxWait(ctx, d.MaxWait)
	pending := false
	remoteState, err := retry.With(updateCtx, func(ctx context.Context, err error) bool {
		return p.id == "" && isTransientOrRetrySafe(ctx, err)
	}, func(context.Context) (any, error) {
		return d.Adapter.DoUpdate(d.withProgress(dresources.WithPending(retry.WithWritesRetried(updateCtx), &pending), db, planEntry.RemoteState, &p), id, newState, planEntry)
	})
	if err != nil {
		if p.id != "" {
			return p.failed(err)
		}
		if p.err != nil {
			err = fmt.Errorf("%w (%w)", err, p.err)
		}
		return fmt.Errorf("updating id=%s: %w", id, err)
	}

	err = d.SetRemoteState(remoteState)
	if err != nil {
		return err
	}

	empty, err := d.Adapter.IsEmptyState(newState)
	if err != nil {
		return err
	}

	if empty {
		// The update emptied the resource out (e.g. all grants revoked). Keeping an entry
		// would report the node as tracked-and-unchanged forever, while a fresh deploy of
		// the same config plans no node at all; drop it so the two agree.
		err = db.DeleteState(ctx, d.ResourceKey, false)
		if err != nil {
			return fmt.Errorf("deleting state id=%s: %w", id, err)
		}
	} else {
		err = d.saveState(ctx, db, id, newState, d.DependsOn, planEntry.RemoteState)
		if err != nil {
			return fmt.Errorf("saving state id=%s: %w", id, err)
		}
	}
	// A progress report that could not be recorded fails the deploy, now that the state is saved.
	if p.err != nil {
		return p.err
	}

	// Also when the plan found the resource settling: a failed one then fails this entry and its
	// dependents, though the update itself did not leave it pending.
	if !pending && !planEntry.Settling {
		return nil
	}
	return d.waitAfterUpdate(ctx, id, remoteState)
}

// waitSettled waits for a resource the plan found settling (see PlanEntry.Settling). It reads the
// resource fresh: the plan's remote state can be old (a saved plan), and the resource may have
// recovered or failed since. Only with a zero cap, which skips the reads, is planned, the remote
// state the plan read, checked for a failure already in hand.
func (d *DeploymentUnit) waitSettled(ctx context.Context, id string, planned any) error {
	var known any
	if d.MaxWait == 0 {
		known = planned
	}
	remoteState, _, err := d.settle(ctx, id, known, "it to settle")
	if err != nil {
		return fmt.Errorf("waiting for id=%s: %w", id, err)
	}
	return d.SetRemoteState(remoteState)
}

// waitAfterUpdate waits for the resource to settle after an update that left it pending, starting
// from known, the remote state the update returned, and keeps the remote state that wait read.
func (d *DeploymentUnit) waitAfterUpdate(ctx context.Context, id string, known any) error {
	remoteState, _, err := d.settle(ctx, id, known, "its update")
	if err != nil {
		return fmt.Errorf("waiting after updating id=%s: %w", id, err)
	}
	return d.SetRemoteState(remoteState)
}

func (d *DeploymentUnit) UpdateWithID(ctx context.Context, db *dstate.DeploymentState, oldID string, newState any, planEntry *deployplan.PlanEntry) error {
	oldID, err := d.followParentRename(ctx, db, oldID, newState, planEntry)
	if err != nil {
		return err
	}

	var newID string
	var remoteState any
	pending := false
	// See Update for the context.
	_, err = retry.With(ctx, isTransientOrRetrySafe, func(context.Context) (struct{}, error) {
		var e error
		newID, remoteState, e = d.Adapter.DoUpdateWithID(dresources.WithPending(retry.WithWritesRetried(ctx), &pending), oldID, newState, planEntry)
		return struct{}{}, e
	})
	if err != nil {
		return fmt.Errorf("updating id=%s: %w", oldID, err)
	}
	// Same reason as in Create: an empty id must not replace the saved one.
	if newID == "" {
		return errors.New("update returned an empty resource id")
	}

	if oldID != newID {
		log.Infof(ctx, "Updated %s id=%#v (previously %#v)", d.ResourceKey, newID, oldID)
	} else {
		log.Infof(ctx, "Updated %s id=%#v", d.ResourceKey, newID)
	}

	err = d.SetRemoteState(remoteState)
	if err != nil {
		return err
	}

	err = d.saveState(ctx, db, newID, newState, d.DependsOn, planEntry.RemoteState)
	if err != nil {
		return fmt.Errorf("saving state id=%s: %w", oldID, err)
	}

	// See Update.
	if !pending && !planEntry.Settling {
		return nil
	}
	return d.waitAfterUpdate(ctx, newID, remoteState)
}

// followParentRename records a resource with no internal ID (a model, a secret) at the ID its
// parent's rename moved it to, before the update applies the resource's own changes there. The
// parent is applied first, so the move has already happened: if the update then fails, or the
// deploy is interrupted, the state still points at the resource. Without this, the next plan
// would find nothing at the old ID and nothing to recognize the resource by at its new one. A
// resource with an internal ID needs none of this: the plan finds it there (see findMoved). It
// returns the ID to update at.
func (d *DeploymentUnit) followParentRename(ctx context.Context, db *dstate.DeploymentState, oldID string, newState any, planEntry *deployplan.PlanEntry) (string, error) {
	if d.Adapter.HasInternalID() {
		return oldID, nil
	}

	var parentPaths []*structpath.PathNode
	for pathString, ch := range planEntry.Changes {
		if ch.Reason != deployplan.ReasonParentRenamed {
			continue
		}
		path, err := structpath.ParsePath(pathString)
		if err != nil {
			return "", err
		}
		parentPaths = append(parentPaths, path)
	}
	if len(parentPaths) == 0 {
		return oldID, nil
	}

	// The saved state with the parent fields of the new one: what the resource is after the move.
	state, err := d.loadPersistedState(db)
	if err != nil {
		return "", err
	}
	for _, path := range parentPaths {
		value, err := structaccess.Get(newState, path)
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", path, err)
		}
		if err := structaccess.Set(state, path, value); err != nil {
			return "", fmt.Errorf("setting %s: %w", path, err)
		}
	}
	movedID, err := d.Adapter.IDFromState(state)
	if err != nil {
		return "", err
	}
	if movedID == oldID {
		return oldID, nil
	}

	log.Infof(ctx, "Re-keyed %s id=%#v (previously %#v) after its parent's rename", d.ResourceKey, movedID, oldID)
	err = d.saveState(ctx, db, movedID, state, d.DependsOn, planEntry.RemoteState)
	if err != nil {
		return "", fmt.Errorf("saving state id=%s: %w", movedID, err)
	}
	return movedID, nil
}

// Rekey records the resource under the ID its new state gives it, without calling the backend: a
// rename already moved it there (see PlanEntry.StateOnly).
func (d *DeploymentUnit) Rekey(ctx context.Context, db *dstate.DeploymentState, oldID string, newState any, planEntry *deployplan.PlanEntry) error {
	newID, err := d.Adapter.IDFromState(newState)
	if err != nil {
		return err
	}
	log.Infof(ctx, "Re-keyed %s id=%#v (previously %#v)", d.ResourceKey, newID, oldID)

	err = d.saveState(ctx, db, newID, newState, d.DependsOn, planEntry.RemoteState)
	if err != nil {
		return fmt.Errorf("saving state id=%s: %w", newID, err)
	}
	return nil
}

// RecordState saves the resource's state at its ID without a backend call, for a state-only update
// (see PlanEntry.StateOnly). Three cases, which differ in what they keep:
//   - An adoption of a resource that already matches the config, or a saved state that lacks an
//     internal ID or holds a stale one (see staleInternalID). newState, the config-derived state,
//     is saved and the ID is recorded from the remote state.
//   - The backend already has changes the saved state lacks (ChangeDesc.StateOnly), as after an
//     update that applied but was not recorded. The saved state is kept with those changes copied
//     in from newState (see recordStateOnlyChanges).
//   - Only the recorded depends_on edges changed. The saved state is kept, since it can hold fields
//     the config does not, such as a dashboard's etag, and only the edges are saved. A planned
//     action the deploy lowered to a skip once delayed references resolved is saved this way too.
func (d *DeploymentUnit) RecordState(ctx context.Context, db *dstate.DeploymentState, id string, newState any, planEntry *deployplan.PlanEntry) error {
	persisted, err := d.loadPersistedState(db)
	if err != nil {
		return err
	}

	state := persisted
	stale := false
	if d.Adapter.HasInternalID() && planEntry.RemoteState != nil {
		remote, err := d.Adapter.RemapState(planEntry.RemoteState)
		if err != nil {
			return fmt.Errorf("remapping remote state id=%s: %w", id, err)
		}
		stale, err = staleInternalID(d.Adapter, persisted, remote)
		if err != nil {
			return fmt.Errorf("checking internal id id=%s: %w", id, err)
		}
	}
	// An edge-only update must keep the saved ID used to find moved resources.
	var planRemote any
	// An adoption has no owned state to keep, only at most a pending observation.
	switch {
	case stale || planEntry.Import:
		state = newState
		planRemote = planEntry.RemoteState
	case planEntry.Changes.IsStateOnly():
		state, err = recordStateOnlyChanges(persisted, newState, planEntry.Changes)
		if err != nil {
			return fmt.Errorf("recording changes the backend has id=%s: %w", id, err)
		}
	}

	err = d.saveState(ctx, db, id, state, d.DependsOn, planRemote)
	if err != nil {
		return fmt.Errorf("saving state id=%s: %w", id, err)
	}
	return nil
}

func (d *DeploymentUnit) Delete(ctx context.Context, db *dstate.DeploymentState, oldID string, entry *deployplan.PlanEntry) error {
	if entry.Settling {
		// An earlier delete went through and the plan found the resource still there (see
		// dstate.ResourceEntry.DeletionPending): only its wait is left. Every later deploy and
		// destroy resumes a wait that keeps failing, and unbind cannot drop a key that is no
		// longer in the config, so the error says how to stop waiting.
		if err := d.waitDeletedThenDrop(ctx, db, oldID); err != nil {
			return fmt.Errorf("resuming its deletion (to stop waiting and drop it from the state, run again with %s=0): %w", bundleenv.ResourceMaxWaitVariable, err)
		}
		return nil
	}

	oldState, err := d.loadPersistedState(db)
	if err != nil {
		return err
	}

	// A failed attempt may have deleted the resource. The retry then usually gets a NotFound,
	// otherwise the read in deleteConfirmedGone settles it.
	// See Update for the context.
	deleteAttempts := 0
	err = retry.Delete(ctx, apierr.IsMissing, func(context.Context) error {
		deleteAttempts++
		return d.Adapter.DoDelete(retry.WithWritesRetried(ctx), oldID, oldState)
	})
	deleted := d.Adapter.HasDoDelete() && err == nil
	waitAfterDelete := deleted
	deleteErr := err
	// A parent-managed resource may remain if its parent is kept or fails to delete.
	unbound := isManagedByParent(err)
	if err != nil && !apierr.IsMissing(err) && !isManagedByParent(err) {
		// Rather than failing delete and requiring user to unbind, we perform unbind automatically there.
		// Some services, e.g. jobs, return 403 for missing resources if caller did not have permissions to it when job existed.
		// In those cases 403 hides 404. In other cases, user not having permissions to resource but having in the bundle might
		// mean configuration error that user is trying to fix by removing resource from their bundle.
		if errors.Is(err, apierr.ErrPermissionDenied) {
			unbound = true
		} else if d.deleteConfirmedGone(ctx, oldID) {
			logDeletedDespiteError(ctx, d.ResourceKey, oldID, err)
			deleted = deleteAttempts > 1
			waitAfterDelete = true
		} else {
			err = fmt.Errorf("deleting id=%s: %w", oldID, err)
			db.RecordFailure(d.ResourceKey, oldID, nil, err)
			return err
		}
	}

	if waitAfterDelete && !unbound && d.Adapter.HasWaitAfterDelete() {
		// The entry stays, marked, until the wait ends, so a wait that fails or is interrupted is
		// resumed by the next deploy or destroy.
		if err := db.MarkDeletionPending(ctx, d.ResourceKey, oldID); err != nil {
			return fmt.Errorf("recording pending deletion id=%s: %w", oldID, err)
		}
		if err := d.waitDeletedThenDrop(ctx, db, oldID); err != nil {
			return err
		}
		entry.Deleted = deleted
		return nil
	}

	err = db.DeleteState(ctx, d.ResourceKey, false)
	if err != nil {
		return fmt.Errorf("deleting state id=%s: %w", oldID, err)
	}
	entry.Unbound = unbound
	if unbound {
		entry.UnboundByParent = isManagedByParent(deleteErr)
		if errors.Is(deleteErr, apierr.ErrPermissionDenied) {
			log.Warnf(ctx, "%s (id=%s); delete permission denied, remote deletion not confirmed: %s", deployplan.RemovedFromStateLine(d.ResourceKey), oldID, deleteErr)
		}
		return nil
	}
	entry.Deleted = deleted
	return nil
}

// waitDeletedThenDrop waits for the deleted resource at id to be gone, its entry marked as pending
// deletion, and then drops the entry. Successful deletes and accepted non-missing-error recovery
// can need it, even when a rejected first attempt cannot be counted; a first missing and known
// unbinding do not. A wait that fails or is interrupted keeps the marked entry for the next
// deploy or destroy to resume. One that RESOURCE_MAX_WAIT cuts short counts as done, as the cap
// asks.
func (d *DeploymentUnit) waitDeletedThenDrop(ctx context.Context, db *dstate.DeploymentState, id string) error {
	_, _, err := dresources.WaitCapped(dresources.WithResourceMaxWait(ctx, d.MaxWait), "its deletion", func(ctx context.Context) (struct{}, error) {
		// WaitCapped applies the cap. A resource that bounds its own poll by it would time out
		// first, as a failure rather than a cut-short wait.
		return struct{}{}, d.waitGone(dresources.WithResourceMaxWait(ctx, maxWaitUnset), id)
	})
	if err != nil {
		// A delete's failures are recorded here, not by the caller (see the DoDelete error above).
		db.RecordFailure(d.ResourceKey, id, nil, err)
		return err
	}
	if err := db.DeleteState(ctx, d.ResourceKey, false); err != nil {
		return fmt.Errorf("deleting state id=%s: %w", id, err)
	}
	return nil
}

// waitGone runs WaitAfterDelete for the resource at id. A NotFound means the resource is gone,
// which is the success the wait polls for.
func (d *DeploymentUnit) waitGone(ctx context.Context, id string) error {
	err := d.Adapter.WaitAfterDelete(ctx, id)
	if err != nil && !apierr.IsMissing(err) {
		return fmt.Errorf("waiting after deleting id=%s: %w", id, err)
	}
	return nil
}

// logDeletedDespiteError records a delete error on a resource that a read found missing or in
// terminal teardown (see deleteConfirmedGone). The user has nothing to act on, so it is a debug
// message. The usual cause is a retried delete whose
// earlier attempt was applied: the retry then fails on the missing resource, and not always with a
// NotFound (UC secrets have answered with a "Path resolution failed" error). The retry may also
// come from the SDK, inside a single DoDelete call.
func logDeletedDespiteError(ctx context.Context, resourceKey, id string, err error) {
	log.Debugf(ctx, "Treating %s id=%s as already deleted despite delete error: %s", resourceKey, id, err)
}

// deleteConfirmedGone reports whether a failed DoDelete can be treated as
// complete: the backend already removed the resource, or it is in a transient
// terminal-teardown state (e.g. an app in DELETING) that Status reports as StatusDeleting and a
// retried delete would keep rejecting. This closes the plan/apply gap for saved
// plans: Status is consulted at plan time, but with `deploy --plan` the resource
// may enter that state only after the plan is saved. We re-read rather than match
// the delete error because the backend returns a generic 400 BAD_REQUEST (see
// apps/src/utils/AppsStatusUtils.scala) that carries no distinct SDK sentinel.
func (d *DeploymentUnit) deleteConfirmedGone(ctx context.Context, id string) bool {
	remote, err := d.Adapter.DoRead(ctx, id)
	if apierr.IsMissing(err) {
		return true
	}
	if err != nil {
		return false
	}
	// A failed status's error says why it failed, which doesn't matter to a delete.
	status, _ := d.Adapter.Status(ctx, remote)
	return deletedAlready(status)
}

// deletedAlready reports whether a delete finds nothing left to delete in a resource with this
// status, though a GET still returns it.
func deletedAlready(status dresources.ResourceStatus) bool {
	switch status {
	case dresources.StatusDeleting:
		return true
	case dresources.StatusReady, dresources.StatusPending, dresources.StatusFailed:
		return false
	}
	return false
}

// saveState compacts the state (replacing fields declared in hashed_fields
// with content hashes, see dresources.CompactState) before persisting it. Fields already
// smaller than a hash placeholder are persisted as is. Sensitive fields are replaced by a
// placeholder value so secrets are never written to disk in plaintext.
//
// It first records the internal ID in state (see ResourceLifecycleConfig.InternalIDField), from the
// remote state the operation returned or else from planRemote, the object as the plan read it (nil
// for a new object).
func (d *DeploymentUnit) saveState(ctx context.Context, db *dstate.DeploymentState, newID string, state any, dependsOn []deployplan.DependsOnEntry, planRemote any) error {
	compacted, err := d.prepareState(state, planRemote)
	if err != nil {
		return err
	}
	return db.SaveState(ctx, d.ResourceKey, newID, compacted, dependsOn)
}

func (d *DeploymentUnit) prepareState(state, planRemote any) (any, error) {
	remote := d.RemoteState
	if remote == nil {
		remote = planRemote
	}
	err := d.Adapter.RecordInternalID(state, remote)
	if err != nil {
		return nil, fmt.Errorf("recording internal id: %w", err)
	}
	compacted, err := d.stateForRecording(state)
	if err != nil {
		return nil, err
	}
	return compacted, nil
}

func (d *DeploymentUnit) stateForRecording(state any) (any, error) {
	compacted, err := dresources.CompactState(d.Adapter.ResourceConfig(), state)
	if err != nil {
		return nil, fmt.Errorf("compacting state: %w", err)
	}
	if err := zeroSensitiveFields(d.Adapter, compacted); err != nil {
		return nil, fmt.Errorf("redacting state: %w", err)
	}
	return compacted, nil
}

// recordFailure records the failed apply in deployment history. For an adoption
// without owned state, use the plan's pre-update remote snapshot, never desired
// state. If preparing the snapshot fails, record only the failure status and cause.
// A failed adoption remains pending: observing assignments does not take ownership of them.
func (d *DeploymentUnit) recordFailure(db *dstate.DeploymentState, entry *deployplan.PlanEntry, cause error) error {
	var adoptedState *dstate.ResourceEntry
	defer func() {
		// Empty for a create that never got an ID, and for a recreate whose delete step already dropped it.
		resourceID := db.GetResourceID(d.ResourceKey)
		db.RecordFailure(d.ResourceKey, resourceID, adoptedState, cause)
	}()
	if entry.Import && db.RecordsHistory() {
		state, err := d.Adapter.RemapState(entry.RemoteState)
		if err != nil {
			return err
		}
		state, err = d.stateForRecording(state)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return err
		}
		adoptedState = &dstate.ResourceEntry{
			ID:              entry.ID,
			State:           raw,
			DependsOn:       entry.DependsOn,
			AdoptionPending: true,
		}
	}
	return nil
}

// isTransientOrRetrySafe is retry.IsTransient for an update, which also repeats an update its
// resource marked retrySafe after a cut-off response.
func isTransientOrRetrySafe(ctx context.Context, err error) bool {
	return retry.IsTransient(ctx, err) || dresources.IsRetrySafe(ctx, err)
}

func parseState(destType reflect.Type, raw json.RawMessage) (any, error) {
	destPtr := reflect.New(destType).Interface()
	err := json.Unmarshal(raw, destPtr)
	if err != nil {
		return nil, fmt.Errorf("unmarshaling into %s: %w", destType, err)
	}

	return reflect.ValueOf(destPtr).Elem().Interface(), nil
}

// recordStateOnlyChanges returns persisted with each top-level field that holds a change the backend
// already has (ChangeDesc.StateOnly) taken from newState. The rest of persisted is kept: it can
// hold fields the config does not, such as an etag or a job run's trigger fingerprint. A state whose
// top level is not a field, such as a permissions list, is one value, so newState is returned.
func recordStateOnlyChanges(persisted, newState any, changes deployplan.Changes) (any, error) {
	for path, change := range changes {
		if !change.StateOnly {
			continue
		}
		node, err := structpath.ParsePath(path)
		if err != nil {
			return nil, err
		}
		field := node.Prefix(1)
		if _, ok := field.StringKey(); !ok {
			return newState, nil
		}
		value, err := structaccess.Get(newState, field)
		if err != nil {
			return nil, err
		}
		if err := structaccess.Set(persisted, field, value); err != nil {
			return nil, err
		}
	}
	return persisted, nil
}

// loadPersistedState reads and parses the resource's last-persisted state for
// the DoDelete call. Returns a zero-value state pointer when nothing has been
// persisted yet (e.g. delete after a partial-create failure), so the call site
// always passes a typed value.
func (d *DeploymentUnit) loadPersistedState(db *dstate.DeploymentState) (any, error) {
	stateType := d.Adapter.StateType()
	dbentry, ok := db.GetResourceEntry(d.ResourceKey)
	if !ok || len(dbentry.State) == 0 {
		return reflect.New(stateType.Elem()).Interface(), nil
	}
	state, err := parseState(stateType, dbentry.State)
	if err != nil {
		return nil, fmt.Errorf("parsing persisted state: %w", err)
	}
	return state, nil
}

func (d *DeploymentUnit) refreshRemoteState(ctx context.Context, id string) error {
	if d.RemoteState != nil {
		return nil
	}
	remoteState, err := retry.With(ctx, retry.IsTransientRead, func(ctx context.Context) (any, error) {
		return d.Adapter.DoRead(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("failed to refresh remote state id=%s: %w", id, err)
	}
	return d.SetRemoteState(remoteState)
}

// progress is what a DoCreate or DoUpdate reported with dresources.Progress during one call.
type progress struct {
	// id, state and step are those of the last report; id is empty when there was none.
	id    string
	state any
	step  string
	// err is the first failure to record a report.
	err error
}

// withProgress returns ctx with dresources.Progress recording each report to db and to p.
// planRemote is the object as the plan read it, nil for a create (see saveState).
func (d *DeploymentUnit) withProgress(ctx context.Context, db *dstate.DeploymentState, planRemote any, p *progress) context.Context {
	return dresources.WithProgress(ctx, func(id string, state any, step string) {
		if p.err != nil {
			return
		}
		if id == "" {
			p.err = fmt.Errorf("internal error: progress of %q reported without an id", step)
			return
		}
		if reflect.TypeOf(state) != d.Adapter.StateType() {
			p.err = fmt.Errorf("internal error: progress state has type %T, expected %s", state, d.Adapter.StateType())
			return
		}
		p.id, p.state, p.step = id, state, step
		log.Infof(ctx, "Recording the progress of %s id=%#v before %s", d.ResourceKey, id, step)
		if err := d.saveState(ctx, db, id, state, d.DependsOn, planRemote); err != nil {
			p.err = fmt.Errorf("recording the progress of id=%s: %w", id, err)
		}
	})
}

// failed returns err, the failure of a call that reported progress, as the failure of its last step.
func (p *progress) failed(err error) error {
	if p.err != nil {
		err = fmt.Errorf("%w (%w)", err, p.err)
	}
	return &stepFailedError{step: p.step, err: err}
}

// stepFailedError is a failed DoCreate or DoUpdate that reported progress: the resource has what
// the progress recorded, and step failed (see applyError).
type stepFailedError struct {
	step string
	err  error
}

func (e *stepFailedError) Error() string { return e.step + " failed: " + e.err.Error() }
func (e *stepFailedError) Unwrap() error { return e.err }

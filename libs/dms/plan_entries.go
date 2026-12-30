package dms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
)

// FieldChangeAction is how a planned change to a field is applied to the resource.
type FieldChangeAction string

const (
	FieldChangeUpdate       FieldChangeAction = "FIELD_CHANGE_ACTION_UPDATE"
	FieldChangeUpdateWithID FieldChangeAction = "FIELD_CHANGE_ACTION_UPDATE_WITH_ID"
	FieldChangeRecreate     FieldChangeAction = "FIELD_CHANGE_ACTION_RECREATE"
)

// FieldChange is a planned change to one field of a resource, with its values as "bundle plan"
// prints them.
type FieldChange struct {
	Path   string            `json:"path"`
	Action FieldChangeAction `json:"action"`
	// OldValue and NewValue are nil when the field is not set on that side, and always nil
	// with ValuesOmitted: the service rejects values alongside it. Both are nil for a field the
	// plan prints as a group of the changed fields below it.
	OldValue      *string `json:"old_value,omitempty"`
	NewValue      *string `json:"new_value,omitempty"`
	ValuesOmitted bool    `json:"values_omitted,omitempty"`
}

// ResourceChanges are the planned changes of one resource of a version, in the order the
// history lists them.
type ResourceChanges struct {
	// Key is the resource key as the service spells it ("jobs.foo", see StatePrefix).
	Key     string
	Changes []FieldChange
}

// The request types of BatchCreatePlanEntries. Not in the SDK: the method stays at the
// DEVELOPMENT stage.
type planEntry struct {
	Changes            []FieldChange `json:"changes,omitempty"`
	OmittedChangeCount int           `json:"omitted_change_count,omitempty"`
}

type createPlanEntryRequest struct {
	Parent      string    `json:"parent"`
	PlanEntryID string    `json:"plan_entry_id"`
	PlanEntry   planEntry `json:"plan_entry"`
}

type batchCreatePlanEntriesRequest struct {
	Parent   string                   `json:"parent"`
	Requests []createPlanEntryRequest `json:"requests"`
}

const (
	maxPlanEntriesPerBatch = 100

	// The service stores an entry in at most 256 KiB and a version's entries in at most 1 MiB,
	// and rejects a longer path.
	maxPlanEntryBytes        = 256 * 1024
	maxVersionPlanEntryBytes = 1024 * 1024
	maxPlanEntryPathBytes    = 1024
)

// RecordPlanEntries creates a plan entry for each resource with BatchCreatePlanEntries, under the
// version versionName. Changes that would take an entry or the version past the service's limits
// are left out and counted in the entry's omitted_change_count. The first failed call is
// returned, and nothing after it is sent.
//
// A call answered with ALREADY_EXISTS repeats one the service stored but whose response was lost,
// such as the SDK's retry after a 503, so the next batch is still sent: only this deploy writes
// to its in-progress version, each resource is sent once, and the service stores a batch whole
// or not at all.
func RecordPlanEntries(ctx context.Context, w *databricks.WorkspaceClient, versionName string, resources []ResourceChanges) error {
	requests := fitPlanEntries(versionName, resources)
	if len(requests) == 0 {
		return nil
	}
	client, err := databricksclient.New(w.Config)
	if err != nil {
		return err
	}
	path := "/api/2.0/bundle/" + versionName + "/plan-entries:batchCreate"
	for batch := range slices.Chunk(requests, maxPlanEntriesPerBatch) {
		req := batchCreatePlanEntriesRequest{Parent: versionName, Requests: batch}
		err := client.Do(ctx, http.MethodPost, path, auth.WorkspaceIDHeaders(client.Config), nil, req, nil)
		if errors.Is(err, apierr.ErrAlreadyExists) {
			log.Debugf(ctx, "The service already stored this batch of planned changes: %s", err)
		} else if err != nil {
			return err
		}
	}
	log.Debugf(ctx, "Recorded the planned changes in %s", versionName)
	return nil
}

// fitPlanEntries builds the entries to create within the service's limits. Sizes are measured
// as the JSON the request carries, which is never smaller than what the service stores: the
// stored row names its fields by number and its action by a small enum. An entry keeps its
// RECREATE changes first, then the others in order, as long as they fit. A resource that cannot
// get even an empty entry within the version's limit, and every resource after it, gets none. A
// change with a path the service rejects is left out too, so the rest of the batch is kept: the
// empty path, the whole value of permissions or grants that a state written by an older CLI
// can hold, and one over the length limit.
func fitPlanEntries(versionName string, resources []ResourceChanges) []createPlanEntryRequest {
	versionLeft := maxVersionPlanEntryBytes
	var requests []createPlanEntryRequest
	for _, r := range resources {
		request := createPlanEntryRequest{
			Parent:      versionName,
			PlanEntryID: r.Key,
			// The largest count the entry can end up with, so the overhead covers its digits.
			PlanEntry: planEntry{OmittedChangeCount: len(r.Changes)},
		}
		size := jsonSize(request) + len(`,"changes":[]`)
		limit := min(maxPlanEntryBytes, versionLeft)
		if size > limit {
			break
		}

		kept := make([]bool, len(r.Changes))
		for _, recreate := range []bool{true, false} {
			for i, change := range r.Changes {
				if (change.Action == FieldChangeRecreate) != recreate || change.Path == "" || len(change.Path) > maxPlanEntryPathBytes {
					continue
				}
				// One more byte for the comma between changes.
				if changeSize := jsonSize(change) + 1; size+changeSize <= limit {
					kept[i] = true
					size += changeSize
				}
			}
		}

		for i, change := range r.Changes {
			if kept[i] {
				request.PlanEntry.Changes = append(request.PlanEntry.Changes, change)
			}
		}
		request.PlanEntry.OmittedChangeCount = len(r.Changes) - len(request.PlanEntry.Changes)
		versionLeft -= size
		requests = append(requests, request)
	}
	return requests
}

func jsonSize(v any) int {
	data, err := json.Marshal(v)
	if err != nil {
		// The request types hold only strings, numbers and booleans.
		panic(err)
	}
	return len(data)
}

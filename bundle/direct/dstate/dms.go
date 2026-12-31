package dstate

import (
	"encoding/json"
	"fmt"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/dms"
)

// RecordedState is what the CLI serializes into the DMS operation's state field. It wraps the
// config so dependencies and adoption provenance survive the round trip without
// colliding with actual resource fields.
type RecordedState struct {
	State           json.RawMessage             `json:"state"`
	DependsOn       []deployplan.DependsOnEntry `json:"depends_on,omitempty"`
	AdoptionPending bool                        `json:"adoption_pending,omitempty"`
	DeletionPending bool                        `json:"deletion_pending,omitempty"`
}

// applyDMSState fills in the resource state from what DMS recorded. For a deployment that uses DMS
// resources.json does not track state. The service is queried for state for resources and then they
// are filled in-place in DeploymentState.Data.State:
func (db *DeploymentState) applyDMSState(recorded []dms.Resource) error {
	if len(db.Data.State) > 0 {
		return fmt.Errorf("internal error: state file for a recorded deployment carries %d resources, expected none", len(db.Data.State))
	}

	// Built first and assigned together, so a malformed envelope leaves the state alone rather than
	// half filled.
	resources := make(map[string]ResourceEntry, len(recorded))
	stateIDs := make(map[string]string, len(recorded))
	for _, res := range recorded {
		entry, err := stateEntry(res)
		if err != nil {
			return err
		}
		resources[res.Key] = entry
		stateIDs[res.Key] = entry.ID
	}

	db.Data.State = resources
	db.stateIDs = stateIDs
	return nil
}

// stateEntry unwraps the envelope the write path recorded for a resource.
func stateEntry(res dms.Resource) (ResourceEntry, error) {
	var recorded RecordedState
	if res.State != "" {
		// The service stores state as an opaque string, so it arrives as the serialized
		// envelope the write side sent.
		if err := json.Unmarshal([]byte(res.State), &recorded); err != nil {
			return ResourceEntry{}, fmt.Errorf("interpreting state recorded for %s: %w", res.Key, err)
		}
	}

	return ResourceEntry{
		ID:              res.ID,
		State:           recorded.State,
		DependsOn:       recorded.DependsOn,
		AdoptionPending: recorded.AdoptionPending,
		DeletionPending: recorded.DeletionPending,
	}, nil
}

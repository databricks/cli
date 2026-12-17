package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRecordMissingInternalIDs pins which plan entries a migration takes the internal ID from:
// only a state-only update that records it (see staleInternalID). A state-only update that changes
// the ID only re-keys the state, and its remote state predates the parent's rename, so it is left
// to the deploy.
func TestRecordMissingInternalIDs(t *testing.T) {
	const key = "resources.volumes.v"
	const saved = `{"catalog_name":"main","schema_name":"s","name":"v","volume_type":"MANAGED"}`
	const recorded = `{"catalog_name":"main","schema_name":"s","name":"v","volume_type":"MANAGED","volume_id":"remote-volume-id"}`
	remote := &catalog.VolumeInfo{CatalogName: "main", SchemaName: "s", Name: "v", VolumeType: catalog.VolumeTypeManaged, VolumeId: "remote-volume-id"}

	tests := []struct {
		name  string
		entry deployplan.PlanEntry
		want  string
	}{
		{
			name:  "state-only update records the internal ID",
			entry: deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, RemoteState: remote},
			want:  recorded,
		},
		{
			name:  "state-only update that changes the ID is left to the deploy",
			entry: deployplan.PlanEntry{Action: deployplan.Update, StateOnly: true, ChangesID: true, RemoteState: remote},
			want:  saved,
		},
		{
			name:  "update that calls the backend is left to the deploy",
			entry: deployplan.PlanEntry{Action: deployplan.Update, RemoteState: remote},
			want:  saved,
		},
		{
			name:  "skip",
			entry: deployplan.PlanEntry{Action: deployplan.Skip, RemoteState: remote},
			want:  saved,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := &dstate.Database{State: map[string]dstate.ResourceEntry{
				key: {ID: "main.s.v", State: []byte(saved)},
			}}
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: &tt.entry}}

			require.NoError(t, RecordMissingInternalIDs(plan, data))
			assert.JSONEq(t, tt.want, string(data.State[key].State))
		})
	}
}

func TestRecordMissingInternalIDsSkipsEntriesMissingFromState(t *testing.T) {
	data := &dstate.Database{State: map[string]dstate.ResourceEntry{}}
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.volumes.v": {
			Action:      deployplan.Update,
			StateOnly:   true,
			RemoteState: &catalog.VolumeInfo{VolumeId: "remote-volume-id"},
		},
	}}

	require.NoError(t, RecordMissingInternalIDs(plan, data))
	assert.Empty(t, data.State)
}

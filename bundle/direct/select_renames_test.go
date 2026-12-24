package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckRenamesMoveOnlySelected(t *testing.T) {
	// Every resource is in the state; plan holds the selected ones, and those in renamed are renamed.
	state := map[string]string{
		"resources.catalogs.c":    "c",
		"resources.schemas.s1":    "c.s1",
		"resources.schemas.s2":    "c.s2",
		"resources.volumes.in_s1": "c.s1.v",
		"resources.volumes.in_s2": "c.s2.v",
		// Re-keyed after an earlier rename with the config's case; UC lowercased the schema's.
		"resources.volumes.mixed_case": "c.S2.Mixed",
		// Grants carry no full name of their own; they go with their resource.
		"resources.volumes.in_s2.grants": "volume/c.s2.v",
		"resources.registered_models.m":  "c.s1.m",
		// Named like s1, but in another catalog.
		"resources.volumes.elsewhere": "other.s1.v",
		// In a schema called like the catalog.
		"resources.volumes.in_c_s": "x.c.v",
	}

	tests := []struct {
		name     string
		selected []string
		renamed  []string
		caseOnly bool
		saved    bool
		wantErr  string
	}{
		{
			name:     "schema rename leaves out what is in it",
			selected: []string{"resources.schemas.s1"},
			renamed:  []string{"resources.schemas.s1"},
			wantErr:  "renaming schemas.s1 moves registered_models.m, volumes.in_s1 with it, but --select leaves them out; add them to --select, or deploy without --select",
		},
		{
			name:     "all moved resources selected",
			selected: []string{"resources.schemas.s1", "resources.volumes.in_s1", "resources.registered_models.m"},
			renamed:  []string{"resources.schemas.s1"},
		},
		{
			name:     "no rename",
			selected: []string{"resources.schemas.s1"},
		},
		{
			// The schema follows the catalog; what is in it is blamed on the catalog, all at once.
			name:     "catalog rename",
			selected: []string{"resources.catalogs.c", "resources.schemas.s1"},
			renamed:  []string{"resources.catalogs.c", "resources.schemas.s1"},
			wantErr:  "renaming catalogs.c moves registered_models.m, schemas.s2, volumes.in_s1, volumes.in_s2, volumes.mixed_case with it, but --select leaves them out; add them to --select, or deploy without --select",
		},
		{
			name:     "several resources",
			selected: []string{"resources.schemas.s2"},
			renamed:  []string{"resources.schemas.s2"},
			wantErr:  "renaming schemas.s2 moves volumes.in_s2, volumes.mixed_case with it, but --select leaves them out; add them to --select, or deploy without --select",
		},
		{
			name:     "single resource",
			selected: []string{"resources.schemas.s2", "resources.volumes.in_s2"},
			renamed:  []string{"resources.schemas.s2"},
			wantErr:  "renaming schemas.s2 moves volumes.mixed_case with it, but --select leaves it out; add it to --select, or deploy without --select",
		},
		{
			name:     "saved plan",
			selected: []string{"resources.schemas.s2", "resources.volumes.in_s2"},
			renamed:  []string{"resources.schemas.s2"},
			saved:    true,
			wantErr:  "renaming schemas.s2 moves volumes.mixed_case with it, but the plan leaves it out; make the plan again with it in --select, or without --select",
		},
		{
			name:     "case-only rename moves nothing",
			selected: []string{"resources.schemas.s2"},
			renamed:  []string{"resources.schemas.s2"},
			caseOnly: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapters, err := dresources.InitAll(nil)
			require.NoError(t, err)

			entries := map[string]dstate.ResourceEntry{}
			for key, id := range state {
				entries[key] = dstate.ResourceEntry{ID: id, State: []byte(`{}`)}
			}
			plan := deployplan.NewPlanDirect()
			for _, key := range tt.selected {
				plan.Plan[key] = &deployplan.PlanEntry{Action: deployplan.Skip}
			}
			for _, key := range tt.renamed {
				entry := &deployplan.PlanEntry{Action: deployplan.Update, ChangesID: true}
				if tt.caseOnly {
					entry.Changes = deployplan.Changes{"name": {Action: deployplan.Update, ChangesID: true, Old: "s2", New: "S2"}}
				}
				plan.Plan[key] = entry
			}

			b := &DeploymentBundle{Adapters: adapters}
			b.StateDB.OpenWithData("state.json", dstate.Database{State: entries})
			err = b.CheckRenamesMoveOnlySelected(nil, plan, tt.saved)
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.wantErr)
			}
		})
	}
}

package direct

import (
	"maps"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckRenamesMoveOnlySelected(t *testing.T) {
	// Every resource is in the state, by key and ID.
	state := map[string]string{
		"resources.catalogs.c":        "c",
		"resources.schemas.s1":        "c.s1",
		"resources.schemas.s1.grants": "schema/c.s1",
		"resources.schemas.s2":        "c.s2",
		"resources.volumes.in_s1":     "c.s1.v",
		"resources.volumes.in_s2":     "c.s2.v",
		// Re-keyed after an earlier rename with the config's case; UC lowercased the schema's.
		"resources.volumes.mixed_case":   "c.S2.Mixed",
		"resources.volumes.in_s2.grants": "volume/c.s2.v",
		"resources.registered_models.m":  "c.s1.m",
		// Moves with s1 too: its name is its full name (full_name_id_fields).
		"resources.vector_search_indexes.idx": "c.s1.idx",
		// Named like s1, but in another catalog.
		"resources.volumes.elsewhere": "other.s1.v",
		// In a schema called like the catalog.
		"resources.volumes.in_c_s": "x.c.v",
	}

	tests := []struct {
		name string
		// selected are in the plan with their grants, as --select puts them; deps are in it
		// without, as the dependencies of a selected resource; renamed are among them.
		selected   []string
		deps       []string
		renamed    []string
		caseOnly   bool
		remakePlan bool
		extraState map[string]string
		wantErr    string
	}{
		{
			name:     "schema rename leaves out what is in it",
			selected: []string{"resources.schemas.s1"},
			renamed:  []string{"resources.schemas.s1"},
			wantErr:  "renaming schemas.s1 moves registered_models.m, vector_search_indexes.idx, volumes.in_s1 with it, but --select leaves them out; add them to --select, or deploy without --select",
		},
		{
			name:     "all moved resources selected",
			selected: []string{"resources.schemas.s1", "resources.volumes.in_s1", "resources.registered_models.m", "resources.vector_search_indexes.idx"},
			renamed:  []string{"resources.schemas.s1"},
		},
		{
			// Nothing to check, so a resource type this CLI does not know is no error.
			name:       "no rename",
			selected:   []string{"resources.schemas.s1"},
			extraState: map[string]string{"resources.made_up.x": "c.s1.x"},
		},
		{
			// The schema follows the catalog; what is in it is blamed on the catalog, all at once.
			name:     "catalog rename",
			selected: []string{"resources.catalogs.c", "resources.schemas.s1"},
			renamed:  []string{"resources.catalogs.c", "resources.schemas.s1"},
			wantErr:  "renaming catalogs.c moves registered_models.m, schemas.s2, vector_search_indexes.idx, volumes.in_s1, volumes.in_s2, the grants of volumes.in_s2, volumes.mixed_case with it, but --select leaves them out; add them to --select, or deploy without --select (selecting a resource brings its grants)",
		},
		{
			name:     "several resources",
			selected: []string{"resources.schemas.s2"},
			renamed:  []string{"resources.schemas.s2"},
			wantErr:  "renaming schemas.s2 moves volumes.in_s2, the grants of volumes.in_s2, volumes.mixed_case with it, but --select leaves them out; add them to --select, or deploy without --select (selecting a resource brings its grants)",
		},
		{
			name:     "single resource",
			selected: []string{"resources.schemas.s2", "resources.volumes.in_s2"},
			renamed:  []string{"resources.schemas.s2"},
			wantErr:  "renaming schemas.s2 moves volumes.mixed_case with it, but --select leaves it out; add it to --select, or deploy without --select",
		},
		{
			name:       "saved plan narrowed when it was made",
			selected:   []string{"resources.schemas.s2", "resources.volumes.in_s2"},
			renamed:    []string{"resources.schemas.s2"},
			remakePlan: true,
			wantErr:    "renaming schemas.s2 moves volumes.mixed_case with it, but the plan leaves it out; make the plan again with it in --select, or without --select",
		},
		{
			// What is left out keeps names in the old case, which the next full deploy recreates.
			name:     "case-only rename",
			selected: []string{"resources.schemas.s2", "resources.volumes.in_s2"},
			renamed:  []string{"resources.schemas.s2"},
			caseOnly: true,
			wantErr:  "renaming schemas.s2 moves volumes.mixed_case with it, but --select leaves it out; add it to --select, or deploy without --select",
		},
		{
			// Its key ends in .grants, but it is a volume.
			name:       "volume named grants",
			selected:   []string{"resources.schemas.s1", "resources.volumes.in_s1", "resources.registered_models.m", "resources.vector_search_indexes.idx"},
			renamed:    []string{"resources.schemas.s1"},
			extraState: map[string]string{"resources.volumes.grants": "c.s1.grants"},
			wantErr:    "renaming schemas.s1 moves volumes.grants with it, but --select leaves it out; add it to --select, or deploy without --select",
		},
		{
			// A volume renamed as the dependency of another resource, without its grants. The
			// unchanged schema is a dependency without its grants too, which is fine; with no
			// catalog or schema renamed, a type this CLI does not know is no error either.
			name:       "renamed volume pulled in as a dependency",
			selected:   []string{"resources.registered_models.m"},
			deps:       []string{"resources.schemas.s1", "resources.volumes.in_s2"},
			renamed:    []string{"resources.volumes.in_s2"},
			extraState: map[string]string{"resources.made_up.x": "c.s1.x"},
			wantErr:    "renaming volumes.in_s2 moves the grants of volumes.in_s2 with it, but --select leaves them out; add them to --select, or deploy without --select (selecting a resource brings its grants)",
		},
		{
			// Selecting the volume plans the schema as its dependency, without the schema's grants.
			name:     "renamed parent pulled in as a dependency",
			selected: []string{"resources.volumes.in_s1", "resources.registered_models.m", "resources.vector_search_indexes.idx"},
			deps:     []string{"resources.schemas.s1"},
			renamed:  []string{"resources.schemas.s1"},
			wantErr:  "renaming schemas.s1 moves the grants of schemas.s1 with it, but --select leaves them out; add them to --select, or deploy without --select (selecting a resource brings its grants)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapters, err := dresources.InitAll(nil)
			require.NoError(t, err)

			ids := maps.Clone(state)
			maps.Copy(ids, tt.extraState)
			entries := map[string]dstate.ResourceEntry{}
			for key, id := range ids {
				entries[key] = dstate.ResourceEntry{ID: id, State: []byte(`{}`)}
			}
			plan := deployplan.NewPlanDirect()
			for _, key := range tt.selected {
				plan.Plan[key] = &deployplan.PlanEntry{Action: deployplan.Skip}
				if _, ok := ids[key+".grants"]; ok {
					plan.Plan[key+".grants"] = &deployplan.PlanEntry{Action: deployplan.Skip}
				}
			}
			for _, key := range tt.deps {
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
			err = b.CheckRenamesMoveOnlySelected(nil, plan, tt.remakePlan)
			if tt.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.wantErr)
			}
		})
	}
}

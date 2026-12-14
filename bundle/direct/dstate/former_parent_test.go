package dstate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/dms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRejectPlanOnlyDependenciesInState(test *testing.T) {
	path := filepath.Join(test.TempDir(), "state.json")
	var database DeploymentState
	require.NoError(test, database.Open(test.Context(), path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	dependency := deployplan.DependsOnEntry{Node: "resources.schemas.old", Label: "parent:schema_name", Kind: deployplan.FormerParentDependencyKind}
	err := database.SaveState(test.Context(), "resources.registered_models.child", "main.old.model", map[string]string{"name": "model"}, []deployplan.DependsOnEntry{dependency})
	require.ErrorContains(test, err, "unsupported dependency kind")
	_, err = json.Marshal(RecordedState{State: json.RawMessage(`{"name":"model"}`), DependsOn: []deployplan.DependsOnEntry{dependency}})
	require.ErrorContains(test, err, "unsupported dependency kind")
	ordinary := deployplan.DependsOnEntry{Node: "resources.schemas.new", Label: "parent:schema_name"}
	require.NoError(test, database.SaveState(test.Context(), "resources.registered_models.child", "main.new.model", map[string]string{"name": "model"}, []deployplan.DependsOnEntry{ordinary}))
	mustFinalize(test, &database)
	data, err := os.ReadFile(path)
	require.NoError(test, err)
	assert.NotContains(test, string(data), "former_parent")
	assert.Contains(test, string(data), "parent:schema_name")
}

func TestRejectPlanOnlyDependenciesOnStateRead(test *testing.T) {
	path := filepath.Join(test.TempDir(), "state.json")
	data := `{"state_version":2,"state":{"resources.registered_models.child":{"__id__":"main.old.model","state":{},"depends_on":[{"node":"resources.schemas.old","label":"parent:schema_name","kind":"former_parent"}]}}}`
	require.NoError(test, os.WriteFile(path, []byte(data), 0o600))
	var database DeploymentState
	err := database.Open(test.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{})
	require.ErrorContains(test, err, "unsupported dependency kind")
}

func TestRejectPlanOnlyDependenciesOnReplayAndDMSRead(test *testing.T) {
	path := filepath.Join(test.TempDir(), "state.json")
	state := `{"state_version":2,"lineage":"test-lineage","serial":1,"state":{}}`
	wal := "{\"state_version\":2,\"lineage\":\"test-lineage\",\"serial\":2}\n" + `{"k":"resources.registered_models.child","v":{"__id__":"main.old.model","state":{},"depends_on":[{"node":"resources.schemas.old","label":"parent:schema_name","kind":"former_parent"}]}}` + "\n"
	require.NoError(test, os.WriteFile(path, []byte(state), 0o600))
	require.NoError(test, os.WriteFile(path+walSuffix, []byte(wal), 0o600))
	var database DeploymentState
	err := database.Open(test.Context(), path, ReadingFile, WithRecovery(true), OpenDmsArgs{})
	require.ErrorContains(test, err, "unsupported dependency kind")
	assert.FileExists(test, path+walSuffix)
	stored, err := os.ReadFile(path)
	require.NoError(test, err)
	assert.JSONEq(test, state, string(stored))
	_, err = stateEntry(dms.Resource{Key: "resources.registered_models.child", ID: "main.old.model", State: `{"state":{},"depends_on":[{"node":"resources.schemas.old","label":"parent:schema_name","kind":"former_parent"}]}`})
	require.ErrorContains(test, err, "unsupported dependency kind")
}

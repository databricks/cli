package direct

import (
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const experimentKey = "resources.experiments.e"

func bundleWithExperiment(t *testing.T, action deployplan.ActionType, config *ml.CreateExperiment, refs map[string]string) *DeploymentBundle {
	t.Helper()
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)

	plan := deployplan.NewPlanDirect()
	plan.Plan[experimentKey] = &deployplan.PlanEntry{Action: action, NewState: &structvar.StructVarJSON{}}
	b := &DeploymentBundle{Adapters: adapters, Plan: plan}
	b.StateCache.Store(experimentKey, structvar.NewStructVar(config, refs))
	b.RemoteStateCache.Store(experimentKey, &ml.Experiment{Tags: []ml.ExperimentTag{
		{Key: "owner", Value: "remote"},
		{Key: "mlflow.experiment.sourceName", Value: "old-name"},
	}})
	return b
}

// A tag the configuration does not hold is matched by position, and an update may change it (a rename
// renames the source tag), so it is read after the update; a skipped experiment's remote tag is current.
func TestLookupReferencePreDeploy_UnconfiguredTag(t *testing.T) {
	config := &ml.CreateExperiment{Tags: []ml.ExperimentTag{{Key: "owner", Value: "configured"}}}
	path := structpath.MustParsePath(experimentKey + ".tags[1].value")

	_, err := bundleWithExperiment(t, deployplan.Update, config, nil).LookupReferencePreDeploy(t.Context(), path)
	assert.ErrorIs(t, err, errDelayed)

	value, err := bundleWithExperiment(t, deployplan.Skip, config, nil).LookupReferencePreDeploy(t.Context(), path)
	require.NoError(t, err)
	assert.Equal(t, "old-name", value)
}

// When only a tag's key is a reference, the remote tag it names is not known yet, so the configured value
// applies, as it did before references read the remote value.
func TestLookupReferencePreDeploy_TagKeyIsReference(t *testing.T) {
	config := &ml.CreateExperiment{Tags: []ml.ExperimentTag{{Key: "${resources.jobs.j.id}", Value: "v"}}}
	b := bundleWithExperiment(t, deployplan.Skip, config, map[string]string{"tags[0].key": "${resources.jobs.j.id}"})

	value, err := b.LookupReferencePreDeploy(t.Context(), structpath.MustParsePath(experimentKey+".tags[0].value"))
	require.NoError(t, err)
	assert.Equal(t, "v", value)
}

// A configured element without a plain key is still the configuration's own, so an update does not delay it.
func TestLookupReferencePreDeploy_ConfiguredTagWithoutKey(t *testing.T) {
	config := &ml.CreateExperiment{Tags: []ml.ExperimentTag{{Value: "configured"}}}
	b := bundleWithExperiment(t, deployplan.Update, config, nil)

	value, err := b.LookupReferencePreDeploy(t.Context(), structpath.MustParsePath(experimentKey+".tags[0].value"))
	require.NoError(t, err)
	assert.Equal(t, "remote", value)
}

// After an update, an unconfigured tag read by position whose remote value is empty (and so omitted) is that
// empty value.
func TestLookupReferencePostDeploy_UnconfiguredEmptyTag(t *testing.T) {
	config := &ml.CreateExperiment{Tags: []ml.ExperimentTag{{Key: "owner", Value: "configured"}}}
	b := bundleWithExperiment(t, deployplan.Update, config, nil)
	b.RemoteStateCache.Store(experimentKey, &ml.Experiment{Tags: []ml.ExperimentTag{
		{Key: "owner", Value: "remote"},
		{Key: "mlflow.note.content"},
	}})

	value, err := b.LookupReferencePostDeploy(t.Context(), structpath.MustParsePath(experimentKey+".tags[1].value"))
	require.NoError(t, err)
	assert.Empty(t, value)
}

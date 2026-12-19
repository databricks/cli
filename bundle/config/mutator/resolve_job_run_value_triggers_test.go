package mutator_test

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resolveResourceVariables(t *testing.T, b *bundle.Bundle) {
	diags := bundle.ApplySeq(t.Context(), b,
		mutator.SnapshotJobRunValueTriggers(),
		mutator.ResolveVariableReferencesOnlyResources(),
		mutator.RecordJobRunValueTriggers(),
	)
	require.NoError(t, diags.Error())
}

func TestResolveJobRunValueTriggers(t *testing.T) {
	root, diags := config.LoadFromBytes("databricks.yml", []byte(`
variables:
  a: {default: "1"}
  m: {type: complex, default: {z: 1, a: [x, 2]}}
resources:
  job_runs:
    run:
      job_id: 1
      lifecycle:
        triggers:
          - on_value_change: ${var.a}
          - on_value_change: "1"
          - on_value_change: ${var.m}
          - on_value_change: ${resources.jobs.j.id}
          - on_value_change: 5
          - on_bundle_deploy: true
    plain:
      job_id: 2
`))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}

	require.NoError(t, bundle.Apply(t.Context(), b, mutator.SetVariables()).Error())
	resolveResourceVariables(t, b)

	// Python reorders the already resolved triggers; its resources are resolved again.
	triggers := b.Config.Resources.JobRuns["run"].Lifecycle.Triggers
	slices.Reverse(triggers)
	n := len(triggers)
	sources := make([][]int, n)
	for i := range sources {
		sources[i] = []int{n - 1 - i}
	}
	b.Config.UpdateSequence(structpath.MustParsePath("resources.job_runs.run.lifecycle.triggers"), sources)
	resolveResourceVariables(t, b)

	require.NoError(t, bundle.Apply(t.Context(), b, mutator.ResolveJobRunValueTriggers()).Error())
	assert.Equal(t, map[string]string{
		"${var.a}":               "1",
		"1":                      "1",
		"${var.m}":               `{"a":["x",2],"z":1}`,
		"${resources.jobs.j.id}": "${resources.jobs.j.id}",
		"5":                      "5",
	}, b.Config.Resources.JobRuns["run"].Lifecycle.TriggersState.OnValueChange)
	assert.Nil(t, b.Config.Resources.JobRuns["plain"].Lifecycle)
}

package mutator_test

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/dyn"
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
  ver: {default: 3.10}
  id: {default: 0042}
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
          - on_value_change: ${var.ver}
          - on_value_change: ${var.id}
          - on_value_change: 2.50
          - on_bundle_deploy: true
    plain:
      job_id: 2
`))
	require.NoError(t, diags.Error())
	b := &bundle.Bundle{Config: *root}

	require.NoError(t, bundle.Apply(t.Context(), b, mutator.SetVariables()).Error())
	resolveResourceVariables(t, b)

	// Python reorders the already resolved triggers; its resources are resolved again.
	require.NoError(t, b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		path := dyn.MustPathFromString("resources.job_runs.run.lifecycle.triggers")
		triggers, err := dyn.GetByPath(v, path)
		if err != nil {
			return v, err
		}
		reversed := slices.Clone(triggers.MustSequence())
		slices.Reverse(reversed)
		return dyn.SetByPath(v, path, dyn.V(reversed))
	}))
	resolveResourceVariables(t, b)

	require.NoError(t, bundle.Apply(t.Context(), b, mutator.ResolveJobRunValueTriggers()).Error())
	assert.Equal(t, map[string]string{
		"${var.a}":               "1",
		"1":                      "1",
		"${var.m}":               `{"a":["x",2],"z":1}`,
		"${resources.jobs.j.id}": "${resources.jobs.j.id}",
		"5":                      "5",
		"${var.ver}":             "3.10",
		"${var.id}":              "0042",
		"2.50":                   "2.50",
	}, b.Config.Resources.JobRuns["run"].Lifecycle.TriggersState.OnValueChange)
	assert.Nil(t, b.Config.Resources.JobRuns["plain"].Lifecycle)

	// What earlier CLI versions stored, which formatted the unquoted numbers.
	assert.Equal(t, map[string]map[string]string{"run": {
		"${var.a}":               "1",
		"1":                      "1",
		"${var.m}":               `{"a":["x",2],"z":1}`,
		"${resources.jobs.j.id}": "${resources.jobs.j.id}",
		"5":                      "5",
		"${var.ver}":             "3.1",
		"${var.id}":              "42",
		"2.5":                    "2.5",
	}}, b.JobRunLegacyValueTriggers)
}

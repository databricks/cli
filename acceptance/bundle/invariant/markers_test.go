package invariant

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const markersConfig = `resources:
  jobs:
    foo:
      name: test # ADD: description: added
      timeout_seconds: 60 # CHANGE_TO: 120
      max_concurrent_runs: 1 # (stale state)CHANGE_TO: 2
      tags:
        a: x # CHANGE_TO[tags]: y
        b: x # CHANGE_TO[tags]: "z"
      tasks:
        - task_key: t # ADD: notebook_task: {notebook_path: /x}
          libraries:
            - whl: a.whl # CHANGE_TO: b.whl
            - whl: c.whl # ADD: - whl: d.whl`

func TestParseMarkers(t *testing.T) {
	markers := ParseMarkers(markersConfig)
	require.Len(t, markers, 8)
	assert.Equal(t, Marker{Line: 4, Kind: "ADD", Value: "description: added"}, markers[0])
	assert.Equal(t, Marker{Line: 6, Kind: "CHANGE_TO", Value: "2", Disabled: "stale state"}, markers[2])
	assert.Equal(t, Marker{Line: 9, Kind: "CHANGE_TO", Group: "tags", Value: `"z"`}, markers[4])

	steps := MarkerSteps(markers)
	require.Len(t, steps, 6)
	assert.Len(t, steps[2], 2, "the tags group is one step")
}

func TestApplyMarkers(t *testing.T) {
	got, err := ApplyMarkers(markersConfig, ParseMarkers(markersConfig))
	require.NoError(t, err)
	assert.Equal(t, `resources:
  jobs:
    foo:
      name: test
      description: added
      timeout_seconds: 120
      max_concurrent_runs: 2
      tags:
        a: y
        b: "z"
      tasks:
        - task_key: t
          notebook_task: {notebook_path: /x}
          libraries:
            - whl: b.whl
            - whl: c.whl
            - whl: d.whl`, got)
}

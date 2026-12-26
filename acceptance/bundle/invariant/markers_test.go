package invariant

import (
	"os"
	"path/filepath"
	"strings"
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
	markers, err := ParseMarkers(markersConfig)
	require.NoError(t, err)
	require.Len(t, markers, 8)
	assert.Equal(t, Marker{Line: 4, Kind: "ADD", Value: "description: added"}, markers[0])
	assert.Equal(t, Marker{Line: 6, Kind: "CHANGE_TO", Value: "2", Disabled: "stale state"}, markers[2])
	assert.Equal(t, Marker{Line: 9, Kind: "CHANGE_TO", Group: "tags", Value: `"z"`}, markers[4])

	steps := MarkerSteps(markers)
	require.Len(t, steps, 6)
	assert.Len(t, steps[2], 2, "the tags group is one step")
}

func TestApplyMarkers(t *testing.T) {
	markers, err := ParseMarkers(markersConfig)
	require.NoError(t, err)
	got, err := ApplyMarkers(markersConfig, markers)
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

func TestParseMarkersRejectsMalformed(t *testing.T) {
	for _, line := range []string{
		"foo: v1 # CHANGE_TO v2",
		"foo: v1 # ()CHANGE_TO: v2",
		"foo: v1 # ADD comment: x",
		"name: foo # CHANGE_TO: bar # ADD: comment: hi",
		"foo: v1 # CAN_REMOVE CHANGE_TO: v2",
		"  # ADD: comment: hi",
		"  # CHANGE_TO: v2",
		"# note # CHANGE_TO: v2",
		"  # note # ADD: x: 1",
		"- # CHANGE_TO: x",
		"foo: v1 # CHANGE_TO:",
		"foo: v1 # ADD:   ",
	} {
		_, err := ParseMarkers(line)
		assert.Error(t, err, line)
	}
}

func TestApplyMarkersListScalarWithColon(t *testing.T) {
	config := "urls:\n  - s3://bucket # CHANGE_TO: s3://b2"
	markers, err := ParseMarkers(config)
	require.NoError(t, err)
	got, err := ApplyMarkers(config, markers)
	require.NoError(t, err)
	assert.Equal(t, "urls:\n  - s3://b2", got)
}

func TestWriteMarkers(t *testing.T) {
	configDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "job.yml.tmpl"), []byte(markersConfig), 0o600))
	out := t.TempDir()
	require.NoError(t, WriteMarkers(out, configDir))
	got, err := os.ReadFile(filepath.Join(out, "markers.tsv"))
	require.NoError(t, err)
	// Rows join with tabs: an enabled row ends in an empty reason column.
	want := [][]string{
		{"config", "line", "marker", "status", "reason"},
		{"job", "4", "ADD: description: added", "enabled", ""},
		{"job", "5", "CHANGE_TO: 120", "enabled", ""},
		{"job", "6", "CHANGE_TO: 2", "disabled", "stale state"},
		{"job", "8", "CHANGE_TO[tags]: y", "enabled", ""},
		{"job", "9", `CHANGE_TO[tags]: "z"`, "enabled", ""},
		{"job", "11", "ADD: notebook_task: {notebook_path: /x}", "enabled", ""},
		{"job", "13", "CHANGE_TO: b.whl", "enabled", ""},
		{"job", "14", "ADD: - whl: d.whl", "enabled", ""},
	}
	var b strings.Builder
	for _, row := range want {
		b.WriteString(strings.Join(row, "\t") + "\n")
	}
	assert.Equal(t, b.String(), string(got))
}

func TestParseMarkersDisabledGroupMember(t *testing.T) {
	markers, err := ParseMarkers("tags:\n  a: x # CHANGE_TO[t]: y\n  b: x # (fails)CHANGE_TO[t]: z\n  c: x # CHANGE_TO: y")
	require.NoError(t, err)
	assert.Equal(t, "fails (group t)", markers[0].Disabled)
	assert.Equal(t, "fails", markers[1].Disabled)
	steps := MarkerSteps(markers)
	require.Len(t, steps, 1)
	assert.Equal(t, 4, steps[0][0].Line)
}

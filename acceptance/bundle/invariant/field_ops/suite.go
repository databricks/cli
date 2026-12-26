// Package fieldops applies the field-op markers of a config (# CHANGE_TO:, # ADD:, see
// invariant.Marker) one step at a time after the first deploy. Each step must plan a change and
// deploy without drift.
package fieldops

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/stretchr/testify/require"
)

func init() {
	invariant.Register("field_ops", run)
}

func run(v invariant.Variant) {
	t := v.T()
	configPath := filepath.Join(v.TmpDir(), "databricks.yml")
	raw, err := os.ReadFile(configPath)
	require.NoError(t, err)
	markers, err := invariant.ParseMarkers(string(raw))
	require.NoError(t, err)
	steps := invariant.MarkerSteps(markers)
	if len(steps) == 0 {
		t.Skip("the config has no enabled field-op marker")
	}

	v.MustCLI("bundle", "deploy")
	invariant.VerifyNoDrift(v)

	var applied []invariant.Marker
	for _, step := range steps {
		applied = append(applied, step...)
		config, err := invariant.ApplyMarkers(string(raw), applied)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(configPath, []byte(config), 0o600))
		where := fmt.Sprintf("after the markers on lines %v", markerLines(step))
		if slices.ContainsFunc(step, func(m invariant.Marker) bool { return m.Kind == "RECREATE_TO" }) {
			invariant.VerifyRecreate(v, where)
		} else {
			invariant.VerifyChange(v, where)
		}
		stdout, stderr, err := v.RunCLI("bundle", "deploy", "--auto-approve")
		require.NoErrorf(t, err, "deploy %s failed:\n%s%s", where, stdout, stderr)
		invariant.VerifyNoDriftAfter(v, where)
	}
}

func markerLines(step []invariant.Marker) []int {
	var lines []int
	for _, m := range step {
		lines = append(lines, m.Line)
	}
	return lines
}

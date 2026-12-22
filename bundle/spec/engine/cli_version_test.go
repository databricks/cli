package engine

import (
	"testing"

	"github.com/databricks/cli/libs/diag"
	"github.com/stretchr/testify/assert"
)

// The version constraint of the bundle is checked at the load against the version of the run.
func TestCLIVersionConstraint(t *testing.T) {
	for _, tc := range []struct {
		constraint, version string
		want                []string
	}{
		{">= 0.100.0", "0.200.0", nil},
		{">= 0.300.0", "0.200.0", []string{"error Databricks CLI version constraint not satisfied. Required: >= 0.300.0, current: 0.200.0"}},
		{">= 0.300.0", "0.200.0-dev+abc", []string{"warning Ignoring Databricks CLI version constraint for development build. Required: >= 0.300.0, current: 0.200.0-dev+abc"}},
		{"1.x", "0.200.0", []string{`error invalid version constraint "1.x" specified. Please specify the version constraint in the format (>=) 0.0.0(, <= 1.0.0)`}},
	} {
		dir := writeBundle(t, map[string]string{"databricks.yml": "bundle:\n  name: v\n  databricks_cli_version: \"" + tc.constraint + "\"\n"})
		_, diags := Open(t.Context(), dir, OpenInputs{CLIVersion: tc.version})
		var got []string
		for _, d := range diags {
			assert.Empty(t, d.Paths)
			assert.Empty(t, d.Locations)
			sev := "error"
			if d.Severity == diag.Warning {
				sev = "warning"
			}
			got = append(got, sev+" "+d.Summary)
		}
		assert.Equal(t, tc.want, got, tc.constraint+" "+tc.version)
	}
}

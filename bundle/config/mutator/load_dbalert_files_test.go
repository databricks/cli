package mutator_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadDBAlertFiles(t *testing.T) {
	dir := t.TempDir()

	alertJSON := `{
  "query_lines": [
    "SELECT * FROM table",
    "WHERE value > 100"
  ],
  "schedule": {
    "quartz_cron_expression": "0 0 12 * * ?",
    "timezone_id": "UTC"
  },
  "evaluation": {
    "execution_condition": "ALL_ROWS_MATCH",
    "condition": {
      "op": "GREATER_THAN",
      "operand": {
        "column": {
          "name": "value"
        }
      },
      "threshold": {
        "value": {
          "double_value": 100.0
        }
      }
    }
  }
}`

	err := os.WriteFile(filepath.Join(dir, "alert.dbalert.json"), []byte(alertJSON), 0o644)
	require.NoError(t, err)

	b := &bundle.Bundle{
		BundleRootPath: dir,
		Config: config.Root{
			Resources: config.Resources{
				Alerts: map[string]*resources.Alert{
					"my_alert": {
						FilePath: filepath.Join(dir, "alert.dbalert.json"),
						AlertV2: sql.AlertV2{
							DisplayName: "Test Alert",
							WarehouseId: "abc123",
						},
					},
				},
			},
		},
	}

	bundletest.SetLocation(b, "resources.alerts.my_alert", []diag.Location{{
		File: filepath.Join(dir, "databricks.yml"),
	}})

	// Note: This test only verifies that the mutator doesn't error when a file_path is set.
	// The full functionality is tested in acceptance tests where the bundle is properly initialized.
	diags := bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles())
	require.NoError(t, diags.Error())

	assert.Equal(t, "Test Alert", b.Config.Resources.Alerts["my_alert"].DisplayName)
	assert.Equal(t, "abc123", b.Config.Resources.Alerts["my_alert"].WarehouseId)
	assert.Equal(t, "SELECT * FROM table\nWHERE value > 100\n", b.Config.Resources.Alerts["my_alert"].QueryText)
}

func TestLoadDBAlertFilesRelativeToBundleRoot(t *testing.T) {
	dir := t.TempDir()

	alertJSON := `{
  "query_lines": [
    "SELECT 1"
  ]
}`

	err := os.WriteFile(filepath.Join(dir, "alert.dbalert.json"), []byte(alertJSON), 0o644)
	require.NoError(t, err)

	b := &bundle.Bundle{
		BundleRootPath: dir,
		Config: config.Root{
			Resources: config.Resources{
				Alerts: map[string]*resources.Alert{
					"my_alert": {
						FilePath: "alert.dbalert.json",
						AlertV2: sql.AlertV2{
							DisplayName: "Test Alert",
							WarehouseId: "abc123",
						},
					},
				},
			},
		},
	}

	bundletest.SetLocation(b, "resources.alerts.my_alert", []diag.Location{{
		File: filepath.Join(dir, "databricks.yml"),
	}})

	diags := bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles())
	require.NoError(t, diags.Error())

	assert.Equal(t, "SELECT 1\n", b.Config.Resources.Alerts["my_alert"].QueryText)
}

func TestLoadDBAlertFilesParentPath(test *testing.T) {
	cases := []struct {
		name     string
		yamlPath string
		filePath string
		expected string
		conflict bool
	}{
		{
			name:     "YAML placement",
			yamlPath: "/Workspace/Shared/generated",
			expected: "/Workspace/Shared/generated",
		},
		{
			name:     "sidecar placement",
			filePath: "/Workspace/Shared/sidecar",
			expected: "/Workspace/Shared/sidecar",
		},
		{
			name:     "matching placement",
			yamlPath: "/Workspace/Shared/same",
			filePath: "/Workspace/Shared/same",
			expected: "/Workspace/Shared/same",
		},
		{
			name:     "conflicting placement",
			yamlPath: "/Workspace/Shared/generated",
			filePath: "/Workspace/Shared/sidecar",
			conflict: true,
		},
	}
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			directory := test.TempDir()
			data, err := json.Marshal(sql.AlertV2{ParentPath: item.filePath})
			require.NoError(test, err)
			require.NoError(test, os.WriteFile(filepath.Join(directory, "alert.dbalert.json"), data, 0o644))
			current := &bundle.Bundle{
				BundleRootPath: directory,
				Config: config.Root{Resources: config.Resources{Alerts: map[string]*resources.Alert{
					"my_alert": {
						FilePath: "alert.dbalert.json",
						AlertV2:  sql.AlertV2{ParentPath: item.yamlPath},
					},
				}}},
			}
			bundletest.SetLocation(current, "resources.alerts.my_alert", []diag.Location{{File: filepath.Join(directory, "databricks.yml")}})
			location := diag.Location{File: filepath.ToSlash(filepath.Join(directory, "databricks.yml")), Line: 8, Column: 20}
			bundletest.SetLocation(current, "resources.alerts.my_alert.parent_path", []diag.Location{location})
			diags := bundle.Apply(test.Context(), current, mutator.LoadDBAlertFiles())
			if item.conflict {
				require.ErrorContains(test, diags.Error(), "parent_path for alert my_alert conflicts with parent_path")
				require.Len(test, diags, 1)
				assert.Equal(test, structpath.NewPathSlice("resources", "alerts", "my_alert", "parent_path"), diags[0].Paths)
				assert.Equal(test, []diag.Location{location}, diags[0].Locations)
				return
			}
			require.NoError(test, diags.Error())
			assert.Equal(test, item.expected, current.Config.Resources.Alerts["my_alert"].ParentPath)
		})
	}
}

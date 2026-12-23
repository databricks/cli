package mutator_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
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

// A resource that a Python mutator updated is normalized again, with the fields
// the first pass loaded from the file and the defaults set since still there.
func TestLoadDBAlertFilesTwice(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.dbalert.json"), []byte(`{"query_lines": ["SELECT 1"], "custom_description": "from file"}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.dbalert.json"), []byte(`{"query_text": "SELECT 2"}`), 0o644))

	b := &bundle.Bundle{
		BundleRootPath: dir,
		Config: config.Root{
			Resources: config.Resources{
				Alerts: map[string]*resources.Alert{
					"my_alert": {
						FilePath: "a.dbalert.json",
						AlertV2:  sql.AlertV2{DisplayName: "Test Alert", WarehouseId: "abc123"},
					},
				},
			},
		},
	}
	bundletest.SetLocation(b, "resources.alerts.my_alert", []diag.Location{{File: filepath.Join(dir, "databricks.yml")}})
	require.NoError(t, bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles()).Error())
	bundle.ApplyFuncContext(t.Context(), b, func(ctx context.Context, b *bundle.Bundle) {
		b.Config.Resources.Alerts["my_alert"].ParentPath = "/Workspace/resources"
		b.Config.Resources.Alerts["my_alert"].DisplayName = "Updated Alert"
	})
	require.NoError(t, bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles()).Error())

	alert := b.Config.Resources.Alerts["my_alert"]
	assert.Equal(t, "Updated Alert", alert.DisplayName)
	assert.Equal(t, "/Workspace/resources", alert.ParentPath)
	assert.Equal(t, "SELECT 1\n", alert.QueryText)
	assert.Equal(t, "from file", alert.CustomDescription)

	// The content is not loaded again from a file_path a Python mutator changed.
	bundle.ApplyFuncContext(t.Context(), b, func(ctx context.Context, b *bundle.Bundle) {
		b.Config.Resources.Alerts["my_alert"].FilePath = "b.dbalert.json"
	})
	diags := bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles())
	require.Len(t, diags, 1)
	assert.Equal(t, "file_path changed from a.dbalert.json to b.dbalert.json after the content was loaded; Python mutators cannot change file_path", diags[0].Summary)
}

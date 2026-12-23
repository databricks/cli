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
	"github.com/databricks/cli/libs/dyn"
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
// the first pass loaded from the file still set unless the mutator cleared them.
func TestLoadDBAlertFilesAfterPythonMutator(t *testing.T) {
	tests := []struct {
		name string
		// mutate is what the Python mutator does between the two passes; the
		// alert already has a default parent_path, as after the initialize phase.
		mutate func(a *resources.Alert)
		// keepOnly, when set, leaves only these fields, as Python output omits unset ones.
		keepOnly  []string
		wantQuery string
		wantDesc  string
		// wantParent is the parent_path after the second pass, if set.
		wantParent string
		wantErr    string
	}{
		{
			name:      "fields and defaults are kept",
			mutate:    func(a *resources.Alert) { a.DisplayName = "Updated Alert" },
			wantQuery: "SELECT 1\n",
			wantDesc:  "from file",
		},
		{
			name:      "edited field is kept",
			mutate:    func(a *resources.Alert) { a.QueryText = "SELECT 3" },
			wantQuery: "SELECT 3",
			wantDesc:  "from file",
		},
		{
			name:      "cleared alert is loaded again",
			mutate:    func(a *resources.Alert) {},
			keepOnly:  []string{"display_name", "warehouse_id", "file_path"},
			wantQuery: "SELECT 1\n",
			wantDesc:  "from file",
		},
		{
			name:      "another file is loaded when the fields are cleared",
			mutate:    func(a *resources.Alert) { a.FilePath = "b.dbalert.json" },
			keepOnly:  []string{"display_name", "warehouse_id", "file_path"},
			wantQuery: "SELECT 2",
		},
		{
			name:       "cleared alert is loaded again and keeps its default parent_path",
			mutate:     func(a *resources.Alert) {},
			keepOnly:   []string{"display_name", "warehouse_id", "file_path", "parent_path"},
			wantQuery:  "SELECT 1\n",
			wantDesc:   "from file",
			wantParent: "/Workspace/resources",
		},
		{
			name:    "another file with the old fields is rejected",
			mutate:  func(a *resources.Alert) { a.FilePath = "b.dbalert.json" },
			wantErr: "file_path changed from a.dbalert.json to b.dbalert.json after the content was loaded; to load the new file, also unset the fields loaded from it, such as custom_description",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
				a := b.Config.Resources.Alerts["my_alert"]
				a.ParentPath = "/Workspace/resources"
				tt.mutate(a)
			})
			if tt.keepOnly != nil {
				bundletest.Mutate(t, b, func(v dyn.Value) (dyn.Value, error) {
					return dyn.MapByPath(v, dyn.MustPathFromString("resources.alerts.my_alert"), func(_ dyn.Path, a dyn.Value) (dyn.Value, error) {
						kept := map[string]dyn.Value{}
						for _, k := range tt.keepOnly {
							kept[k] = a.Get(k)
						}
						return dyn.V(kept), nil
					})
				})
			}
			diags := bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles())

			if tt.wantErr != "" {
				require.Len(t, diags, 1)
				assert.Equal(t, tt.wantErr, diags[0].Summary)
				return
			}
			require.NoError(t, diags.Error())
			alert := b.Config.Resources.Alerts["my_alert"]
			assert.Equal(t, tt.wantQuery, alert.QueryText)
			assert.Equal(t, tt.wantDesc, alert.CustomDescription)
			if tt.wantParent != "" {
				assert.Equal(t, tt.wantParent, alert.ParentPath)
			}
		})
	}
}

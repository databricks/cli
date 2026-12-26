package mutator_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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

// A resource that a Python mutator updated is normalized again, with the fields
// the first pass loaded from the file still set unless the mutator cleared them.
func TestLoadDBAlertFilesAfterPythonMutator(t *testing.T) {
	const (
		// a.dbalert.json sets none of the fields the bundle sets after the load.
		fileA = `{"query_lines": ["SELECT 1"], "custom_description": "from file", "schedule": {"quartz_cron_schedule": "0 0 * * * ?", "timezone_id": "UTC"}}`
		// b.dbalert.json sets parent_path and run_as itself.
		fileB = `{"query_text": "SELECT 2", "parent_path": "/from/file", "run_as": {"user_name": "file-user"}, "schedule": {"quartz_cron_schedule": "0 0 * * * ?", "timezone_id": "UTC"}}`
	)
	// What the initialize phase sets on the alert after the first load.
	bundleRunAs := &sql.AlertV2RunAs{ServicePrincipalName: "bundle-sp"}
	const defaultParent = "/Workspace/resources"
	// The fields a mutator keeps when it clears the content but keeps the defaults.
	clearedKeepingDefaults := []string{"display_name", "warehouse_id", "file_path", "parent_path", "run_as"}

	tests := []struct {
		name string
		// mutate is what the Python mutator does between the two passes.
		mutate func(a *resources.Alert)
		// inline starts with an alert that has no file_path, which the mutator sets.
		inline bool
		preset string
		// keepOnly, when set, leaves only these fields, as Python output omits unset ones.
		keepOnly   []string
		wantQuery  string
		wantDesc   string
		wantParent string
		wantRunAs  *sql.AlertV2RunAs
		wantPause  sql.SchedulePauseStatus
		wantErr    string
	}{
		{
			name:       "fields and defaults are kept",
			mutate:     func(a *resources.Alert) { a.DisplayName = "Updated Alert" },
			preset:     config.Paused,
			wantPause:  sql.SchedulePauseStatusPaused,
			wantQuery:  "SELECT 1\n",
			wantDesc:   "from file",
			wantParent: defaultParent,
			wantRunAs:  bundleRunAs,
		},
		{
			name:       "edited field is kept",
			mutate:     func(a *resources.Alert) { a.QueryText = "SELECT 3" },
			preset:     config.Paused,
			wantPause:  sql.SchedulePauseStatusPaused,
			wantQuery:  "SELECT 3",
			wantDesc:   "from file",
			wantParent: defaultParent,
			wantRunAs:  bundleRunAs,
		},
		{
			name:      "cleared alert is loaded again",
			mutate:    func(a *resources.Alert) {},
			keepOnly:  []string{"display_name", "warehouse_id", "file_path"},
			preset:    config.Paused,
			wantPause: sql.SchedulePauseStatusPaused,
			wantQuery: "SELECT 1\n",
			wantDesc:  "from file",
		},
		{
			name:       "cleared alert is loaded again and keeps the bundle's parent_path and run_as",
			mutate:     func(a *resources.Alert) {},
			keepOnly:   clearedKeepingDefaults,
			preset:     config.Paused,
			wantPause:  sql.SchedulePauseStatusPaused,
			wantQuery:  "SELECT 1\n",
			wantDesc:   "from file",
			wantParent: defaultParent,
			wantRunAs:  bundleRunAs,
		},
		{
			name:       "another file is loaded when the fields are cleared, and its parent_path and run_as win",
			mutate:     func(a *resources.Alert) { a.FilePath = "b.dbalert.json" },
			keepOnly:   clearedKeepingDefaults,
			preset:     config.Paused,
			wantPause:  sql.SchedulePauseStatusPaused,
			wantQuery:  "SELECT 2",
			wantParent: "/from/file",
			wantRunAs:  &sql.AlertV2RunAs{UserName: "file-user"},
		},
		{
			name:       "reload applies an UNPAUSED preset",
			mutate:     func(a *resources.Alert) {},
			keepOnly:   clearedKeepingDefaults,
			preset:     config.Unpaused,
			wantPause:  sql.SchedulePauseStatusUnpaused,
			wantQuery:  "SELECT 1\n",
			wantDesc:   "from file",
			wantParent: defaultParent,
			wantRunAs:  bundleRunAs,
		},
		{
			name:       "reload without a preset leaves the pause status unset",
			mutate:     func(a *resources.Alert) {},
			keepOnly:   clearedKeepingDefaults,
			wantQuery:  "SELECT 1\n",
			wantDesc:   "from file",
			wantParent: defaultParent,
			wantRunAs:  bundleRunAs,
		},
		{
			name:      "inline alert moved to a file gets the pause preset",
			inline:    true,
			mutate:    func(a *resources.Alert) { a.FilePath = "a.dbalert.json" },
			keepOnly:  []string{"display_name", "warehouse_id", "file_path"},
			preset:    config.Paused,
			wantPause: sql.SchedulePauseStatusPaused,
			wantQuery: "SELECT 1\n",
			wantDesc:  "from file",
		},
		{
			name:    "another file with the old fields is rejected",
			preset:  config.Paused,
			mutate:  func(a *resources.Alert) { a.FilePath = "b.dbalert.json" },
			wantErr: "file_path changed from a.dbalert.json to b.dbalert.json after the content was loaded; to load the new file, also unset the fields loaded from it, such as custom_description",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "a.dbalert.json"), []byte(fileA), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "b.dbalert.json"), []byte(fileB), 0o644))

			b := &bundle.Bundle{
				BundleRootPath: dir,
				Config: config.Root{
					Presets: config.Presets{TriggerPauseStatus: tt.preset},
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
			if tt.inline {
				b.Config.Resources.Alerts["my_alert"] = &resources.Alert{
					DisplayName: "Test Alert",
					WarehouseId: "abc123",
					QueryText:   "SELECT 9",
					Schedule:    sql.CronSchedule{QuartzCronSchedule: "0 0 * * * ?", TimezoneId: "UTC"},
				}
			}
			bundletest.SetLocation(b, "resources.alerts.my_alert", []diag.Location{{File: filepath.Join(dir, "databricks.yml")}})

			require.NoError(t, bundle.Apply(t.Context(), b, mutator.LoadDBAlertFiles()).Error())
			bundle.ApplyFuncContext(t.Context(), b, func(ctx context.Context, b *bundle.Bundle) {
				a := b.Config.Resources.Alerts["my_alert"]
				a.ParentPath = defaultParent
				a.RunAs = bundleRunAs
				mutator.ApplyAlertTriggerPauseStatus(&a.AlertV2, b.Config.Presets.TriggerPauseStatus)
				tt.mutate(a)
			})
			if tt.keepOnly != nil {
				alertPath := structpath.NewPath(nil, "resources", "alerts", "my_alert")
				for k := range b.Config.View().Lookup(alertPath).MapItems() {
					if !slices.Contains(tt.keepOnly, k) {
						require.NoError(t, b.Config.Delete(structpath.NewStringKey(alertPath, k)))
					}
				}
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
			assert.Equal(t, tt.wantParent, alert.ParentPath)
			// Reading the file lists its fields in ForceSendFields; a non-empty field is
			// sent either way, so compare the fields.
			if tt.wantRunAs == nil {
				assert.Nil(t, alert.RunAs)
			} else if assert.NotNil(t, alert.RunAs) {
				assert.Equal(t, tt.wantRunAs.UserName, alert.RunAs.UserName)
				assert.Equal(t, tt.wantRunAs.ServicePrincipalName, alert.RunAs.ServicePrincipalName)
			}
			assert.Equal(t, tt.wantPause, alert.Schedule.PauseStatus)
		})
	}
}

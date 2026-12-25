package resourcemutator_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/vfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigureDashboardSerializedDashboard(t *testing.T) {
	const fileName = "dashboard.lvdash.json"

	tests := []struct {
		name string
		// filePath is set on the resource as-is (already sync-root-relative).
		filePath string
		// writeFile creates filePath with fileContents before the mutator runs.
		writeFile           bool
		fileContents        string
		setSerialized       bool
		serializedDashboard any
		// wantSerialized is the expected serialized_dashboard after a successful run.
		wantSerialized any
		// wantErr, when non-empty, is a substring expected in the diagnostics.
		wantErr string
	}{
		{
			// The file is read verbatim, so formatting and the trailing newline
			// are preserved (unlike the inline path, which re-marshals).
			name:           "file_path reads file contents verbatim",
			filePath:       fileName,
			writeFile:      true,
			fileContents:   `{"pages": 1}` + "\n",
			wantSerialized: `{"pages": 1}` + "\n",
		},
		{
			// Inline maps are marshaled to a compact JSON string with sorted keys
			// so config and state hold an identical string and don't drift.
			name:                "inline map is marshaled to a JSON string",
			setSerialized:       true,
			serializedDashboard: map[string]any{"pages": 1},
			wantSerialized:      `{"pages":1}`,
		},
		{
			name:                "inline string is left unchanged",
			setSerialized:       true,
			serializedDashboard: `{"pages":1}`,
			wantSerialized:      `{"pages":1}`,
		},
		{
			// Neither field set: the absent field must pass through, not error.
			name:           "neither file_path nor serialized_dashboard passes through",
			wantSerialized: nil,
		},
		{
			name:                "both file_path and serialized_dashboard is rejected",
			filePath:            fileName,
			setSerialized:       true,
			serializedDashboard: map[string]any{"pages": 1},
			wantErr:             "both file_path and serialized_dashboard are set; specify only one",
		},
		{
			name:                "non-structured serialized_dashboard is rejected",
			setSerialized:       true,
			serializedDashboard: true,
			wantErr:             "serialized_dashboard must be a string or map, got bool",
		},
		{
			name:                "inline sequence is rejected",
			setSerialized:       true,
			serializedDashboard: []any{map[string]any{"version": 1}},
			wantErr:             "serialized_dashboard must be a string or map, got sequence",
		},
		{
			name:     "unreadable file_path is an error",
			filePath: "does_not_exist.json",
			wantErr:  "failed to read serialized dashboard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.writeFile {
				require.NoError(t, os.WriteFile(filepath.Join(dir, tt.filePath), []byte(tt.fileContents), 0o600))
			}

			dash := &resources.Dashboard{
				DisplayName: "My Dashboard",
				FilePath:    tt.filePath,
			}
			if tt.setSerialized {
				dash.SerializedDashboard = tt.serializedDashboard
			}

			b := &bundle.Bundle{
				SyncRootPath:   dir,
				BundleRootPath: dir,
				SyncRoot:       vfs.MustNew(dir),
				Config: config.Root{
					Resources: config.Resources{
						Dashboards: map[string]*resources.Dashboard{"my_dashboard": dash},
					},
				},
			}

			diags := bundle.ApplySeq(t.Context(), b, resourcemutator.ConfigureDashboardSerializedDashboard())

			if tt.wantErr != "" {
				require.Error(t, diags.Error())
				assert.ErrorContains(t, diags.Error(), tt.wantErr)
				return
			}

			require.NoError(t, diags.Error())
			assert.Equal(t, tt.wantSerialized, b.Config.Resources.Dashboards["my_dashboard"].SerializedDashboard)
		})
	}
}

// A resource that a Python mutator updated is normalized again, with the content
// the first pass read from file_path still set unless the mutator changed it.
func TestConfigureDashboardSerializedDashboardAfterPythonMutator(t *testing.T) {
	tests := []struct {
		name string
		// mutate is what the Python mutator does between the two passes.
		mutate  func(r *resources.Dashboard)
		want    any
		wantErr string
	}{
		{
			name:   "content is kept",
			mutate: func(r *resources.Dashboard) {},
			want:   `{"pages": 1}`,
		},
		{
			name:   "edited string is kept",
			mutate: func(r *resources.Dashboard) { r.SerializedDashboard = `{"edited": true}` },
			want:   `{"edited": true}`,
		},
		{
			name:   "map is marshaled to a string",
			mutate: func(r *resources.Dashboard) { r.SerializedDashboard = map[string]any{"edited": true} },
			want:   `{"edited":true}`,
		},
		{
			name:    "list is rejected",
			mutate:  func(r *resources.Dashboard) { r.SerializedDashboard = []any{1} },
			wantErr: "serialized_dashboard must be a string or map, got sequence",
		},
		{
			name:   "cleared content is loaded again",
			mutate: func(r *resources.Dashboard) { r.SerializedDashboard = nil },
			want:   `{"pages": 1}`,
		},
		{
			name: "another file is loaded when the content is cleared",
			mutate: func(r *resources.Dashboard) {
				r.FilePath = "b.lvdash.json"
				r.SerializedDashboard = nil
			},
			want: `{"pages": 2}`,
		},
		{
			name:    "another file with the old content is rejected",
			mutate:  func(r *resources.Dashboard) { r.FilePath = "b.lvdash.json" },
			wantErr: "file_path changed from a.lvdash.json to b.lvdash.json after the content was loaded; to load the new file, also unset serialized_dashboard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "a.lvdash.json"), []byte(`{"pages": 1}`), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "b.lvdash.json"), []byte(`{"pages": 2}`), 0o600))

			b := &bundle.Bundle{
				SyncRootPath:   dir,
				BundleRootPath: dir,
				SyncRoot:       vfs.MustNew(dir),
				Config: config.Root{
					Resources: config.Resources{
						Dashboards: map[string]*resources.Dashboard{"my_dashboard": {DisplayName: "My Dashboard", FilePath: "a.lvdash.json"}},
					},
				},
			}

			require.NoError(t, bundle.Apply(t.Context(), b, resourcemutator.ConfigureDashboardSerializedDashboard()).Error())
			bundle.ApplyFuncContext(t.Context(), b, func(ctx context.Context, b *bundle.Bundle) {
				tt.mutate(b.Config.Resources.Dashboards["my_dashboard"])
			})
			diags := bundle.Apply(t.Context(), b, resourcemutator.ConfigureDashboardSerializedDashboard())

			if tt.wantErr != "" {
				assert.ErrorContains(t, diags.Error(), tt.wantErr)
				return
			}
			require.NoError(t, diags.Error())
			assert.Equal(t, tt.want, b.Config.Resources.Dashboards["my_dashboard"].SerializedDashboard)
		})
	}
}

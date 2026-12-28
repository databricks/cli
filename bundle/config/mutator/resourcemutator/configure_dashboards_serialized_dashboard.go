package resourcemutator

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/databricks/cli/bundle/config/rules"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

const (
	filePathFieldName            = "file_path"
	serializedDashboardFieldName = "serialized_dashboard"
)

type configureDashboardSerializedDashboard struct{}

func ConfigureDashboardSerializedDashboard() bundle.Mutator {
	return &configureDashboardSerializedDashboard{}
}

func (c configureDashboardSerializedDashboard) Name() string {
	return "ConfigureDashboardSerializedDashboard"
}

func (c configureDashboardSerializedDashboard) Apply(_ context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics

	dashboards := b.Config.Resources.Dashboards
	for _, name := range slices.Sorted(maps.Keys(dashboards)) {
		d := dashboards[name]
		if d == nil {
			continue
		}
		sdPath := structpath.NewPath(nil, "resources", "dashboards", name, serializedDashboardFieldName)

		// Include "serialized_dashboard" field if "file_path" is set.
		// Note: the Terraform resource supports "file_path" natively, but we read the contents of the dashboard here
		// to be able to read file contents in Databricks Workspace (reading a dashboard file via file system fails there)
		if d.FilePath != "" {
			resourcePath := structpath.NewPath(nil, "resources", "dashboards", name)
			if d.SerializedDashboard == nil {
				contents, err := b.SyncRoot.ReadFile(d.FilePath)
				if err != nil {
					return diags.Extend(diag.FromErr(fmt.Errorf("failed to read serialized dashboard from file_path %s: %w", d.FilePath, err)))
				}
				if err := b.Config.Set(sdPath, string(contents)); err != nil {
					return diags.Extend(diag.FromErr(err))
				}
				b.MarkResourceFileLoaded(resourcePath.String(), d.FilePath)
				continue
			}

			// file_path and serialized_dashboard are two ways to provide the same
			// content. Accepting both is ambiguous, so reject it instead of
			// silently picking one. Content an earlier pass loaded from this
			// file_path is not a conflict: a Python mutator updated the resource,
			// and may have edited the content, so it is normalized as inline below.
			loaded, wasLoaded := b.ResourceFileLoaded(resourcePath.String())
			if !wasLoaded {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   "both file_path and serialized_dashboard are set; specify only one",
					Locations: b.Config.GetLocationsOfExact(sdPath),
				})
				continue
			}
			// The content may be the old file's or the mutator's own, so it is
			// neither kept nor replaced without the user saying which.
			if loaded != d.FilePath {
				diags = diags.Append(diag.Diagnostic{
					Severity:  diag.Error,
					Summary:   mutator.FilePathChangedSummary(loaded, d.FilePath, "serialized_dashboard"),
					Locations: b.Config.GetLocationsOfExact(structpath.NewStringKey(resourcePath, filePathFieldName)),
				})
				continue
			}
		}

		// Marshal an inline structured serialized_dashboard to a JSON string.
		// Absent (neither it nor file_path is set) is left for backend validation.
		s, ok, kind, err := rules.InlineJSON(d.SerializedDashboard)
		if err != nil {
			return diags.Extend(diag.FromErr(fmt.Errorf("failed to marshal inline serialized_dashboard: %w", err)))
		}
		if kind != "" {
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   "serialized_dashboard must be a string or map, got " + kind,
				Locations: b.Config.GetLocationsOfExact(sdPath),
			})
			continue
		}
		if ok {
			if err := b.Config.Set(sdPath, s); err != nil {
				return diags.Extend(diag.FromErr(err))
			}
		}
	}

	return diags
}

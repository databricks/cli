package validate

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/structs/structpath"
)

type validateVolumePath struct {
	bundle.RO
}

func (m *validateVolumePath) Name() string {
	return "validate:volume-path"
}

func (m *validateVolumePath) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	var diags diag.Diagnostics
	// A bundle deployed before non-absolute paths were rejected must still be destroyable.
	notAbsoluteSeverity := diag.Error
	if b.AllowStarInResourceKey {
		notAbsoluteSeverity = diag.Warning
	}

	// Define paths to check and their corresponding config field names
	pathChecks := []struct {
		path       string
		configName string
		configPath *structpath.PathNode
	}{
		{b.Config.Workspace.RootPath, "workspace.root_path", structpath.NewPath(nil, "workspace", "root_path")},
		{b.Config.Workspace.FilePath, "workspace.file_path", structpath.NewPath(nil, "workspace", "file_path")},
		{b.Config.Workspace.StatePath, "workspace.state_path", structpath.NewPath(nil, "workspace", "state_path")},
		{b.Config.Workspace.ResourcePath, "workspace.resource_path", structpath.NewPath(nil, "workspace", "resource_path")},
		{b.Config.Workspace.ArtifactPath, "workspace.artifact_path", structpath.NewPath(nil, "workspace", "artifact_path")},
	}

	// Check each path
	for _, check := range pathChecks {
		// Later steps join a non-absolute path onto /Workspace as text, so "dbfs:/x" would
		// become "/Workspacedbfs:/x". A path that starts with a reference is left for later
		// resolution: in an immutable deployment, file_path and artifact_path point into the
		// snapshot resource. Only a leading reference can resolve to an absolute path.
		if check.path != "" && !strings.HasPrefix(check.path, "/") && !strings.HasPrefix(check.path, "${") {
			example := "/Workspace/..."
			if check.configName == "workspace.artifact_path" {
				example = "/Workspace/... or /Volumes/..."
			}
			diags = diags.Append(diag.Diagnostic{
				Severity:  notAbsoluteSeverity,
				Summary:   fmt.Sprintf("%s %s is not an absolute path: it must start with /, for example %s", check.configName, check.path, example),
				Detail:    "For more information, see https://docs.databricks.com/aws/en/dev-tools/bundles/settings#workspace",
				Locations: b.Config.GetLocationsOf(check.configPath),
				Paths:     []*structpath.PathNode{check.configPath},
			})

			// The other paths default to paths under root_path, so report only root_path.
			if check.configName == "workspace.root_path" {
				return diags
			}
			continue
		}

		if check.configName != "workspace.artifact_path" && strings.HasPrefix(check.path, "/Volumes/") {
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("%s %s starts with /Volumes. /Volumes can only be used with workspace.artifact_path.", check.configName, check.path),
				Detail:    "For more information, see https://docs.databricks.com/aws/en/dev-tools/bundles/settings#workspace",
				Locations: b.Config.GetLocationsOf(check.configPath),
				Paths:     []*structpath.PathNode{check.configPath},
			})

			// Return early for root path validation
			if check.configName == "workspace.root_path" {
				return diags
			}
		}
	}

	return diags
}

func ValidateVolumePath() bundle.ReadOnlyMutator {
	return &validateVolumePath{}
}

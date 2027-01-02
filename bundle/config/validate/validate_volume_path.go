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
		// Uploads put "/Workspace" in front of artifact_path as text, so a relative one would
		// name a new folder at the workspace root ("/Workspacemy/artifacts").
		{b.Config.Workspace.ArtifactPath, "workspace.artifact_path", structpath.NewPath(nil, "workspace", "artifact_path")},
	}

	// Check each path
	for _, check := range pathChecks {
		// The workspace API rejects a path that does not start with "/", so fail here
		// instead of at the first request. A path that starts with a reference is left for
		// later resolution: in an immutable deployment, file_path points into the snapshot
		// resource.
		// A source-linked deployment ignores file_path (with a warning) and never sends it, and
		// an immutable one uploads artifacts into the snapshot whatever artifact_path says.
		ignored := (check.configName == "workspace.file_path" && b.IsSourceLinkedDeployment()) ||
			(check.configName == "workspace.artifact_path" && b.IsImmutableFolder())
		if check.path != "" && !ignored && !strings.HasPrefix(check.path, "/") && !strings.HasPrefix(check.path, "${") {
			detail := "For more information, see https://docs.databricks.com/aws/en/dev-tools/bundles/settings#workspace"
			if check.configName == "workspace.root_path" && strings.HasPrefix(check.path, "~/") {
				detail = "~/ is expanded only in a root_path written as is, not in a value that comes from a variable. " + detail
			}
			diags = diags.Append(diag.Diagnostic{
				Severity:  diag.Error,
				Summary:   fmt.Sprintf("%s %s is not an absolute path: it must start with /", check.configName, check.path),
				Detail:    detail,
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

package rules

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/dbr"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/structs/structpath"
)

var (
	syncModePath               = structpath.MustParsePath("workspace.sync_mode")
	sourceLinkedDeploymentPath = structpath.MustParsePath("presets.source_linked_deployment")
	immutableFolderPath        = structpath.MustParsePath("experimental.immutable_folder")
	filePathPath               = structpath.MustParsePath("workspace.file_path")
)

// syncModeDecision is the sync mode a deployment gets, and the telemetry of a source-linked one
// (nil when it is not).
type syncModeDecision struct {
	mode                       config.SyncMode
	sourceLinkedNonDevelopment *bool
}

// The sync mode: workspace.sync_mode, or the one the deprecated settings select. In-place is
// available only in the Databricks Workspace (overwrite elsewhere), and a development deployment
// there gets it by default.
//
//spec:let
//spec:arg syncMode     workspace.sync_mode@raw
//spec:arg filePath     workspace.file_path@raw
//spec:arg syncRootPath b.SyncRootPath
func syncModeChoice(ctx context.Context, syncMode config.SyncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment *bool, bundleMode config.Mode, syncRootPath, filePath string) (syncModeDecision, diag.Diagnostics) {
	diags := deprecatedSyncModeWarnings(syncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment)
	d := syncModeDecision{mode: syncMode}
	if syncMode != "" && !slices.Contains(syncMode.Values(), syncMode) {
		return d, diags.Append(diag.Diagnostic{
			Severity: diag.Error,
			Summary:  fmt.Sprintf("invalid value %q for workspace.sync_mode (expected one of %v)", syncMode, syncMode.Values()),
			Paths:    []*structpath.PathNode{syncModePath},
		})
	}
	mode := config.EffectiveSyncMode(syncMode, experimentalImmutableFolder, presetsSourceLinkedDeployment)
	if mode != "" && mode != config.SyncModeInPlace {
		return d, diags
	}
	isDatabricksWorkspace := dbr.RunsOnRuntime(ctx) && strings.HasPrefix(syncRootPath, "/Workspace/")
	if mode == config.SyncModeInPlace {
		path := syncModePath
		if syncMode == "" {
			path = sourceLinkedDeploymentPath
		}
		if !isDatabricksWorkspace {
			d.mode = config.SyncModeOverwrite
			return d, diags.Append(diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  "source-linked deployment is available only in the Databricks Workspace",
				Paths:    []*structpath.PathNode{path},
			})
		}
		d.sourceLinkedNonDevelopment = new(bundleMode != config.Development)
		if bundleMode != config.Development {
			diags = diags.Append(diag.Diagnostic{
				Severity: diag.Warning,
				Summary:  "source-linked deployment in non-development mode is deprecated and will not be supported in a future release",
				Paths:    []*structpath.PathNode{path},
			})
		}
	}
	if isDatabricksWorkspace && bundleMode == config.Development {
		d.mode = config.SyncModeInPlace
	}
	if filePath != "" && config.EffectiveSyncMode(d.mode, experimentalImmutableFolder, presetsSourceLinkedDeployment) == config.SyncModeInPlace {
		diags = diags.Append(diag.Diagnostic{
			Severity: diag.Warning,
			Summary:  "workspace.file_path setting will be ignored in source-linked deployment mode",
			Detail:   "In source-linked deployment files are not copied to the destination and resources use source files instead",
			Paths:    []*structpath.PathNode{filePathPath},
		})
	}
	return d, diags
}

func deprecatedSyncModeWarnings(syncMode config.SyncMode, immutableFolder, sourceLinkedDeployment *bool) diag.Diagnostics {
	var diags diag.Diagnostics
	var override *structpath.PathNode
	if syncMode != "" {
		override = syncModePath
	}
	effective := config.EffectiveSyncMode(syncMode, immutableFolder, sourceLinkedDeployment)
	if config.IsExplicitlyEnabled(immutableFolder) {
		diags = diags.Append(deprecatedSyncModeWarning(immutableFolderPath, override, effective))
		if override == nil {
			override = immutableFolderPath
		}
	}
	if sourceLinkedDeployment != nil {
		diags = diags.Append(deprecatedSyncModeWarning(sourceLinkedDeploymentPath, override, effective))
	}
	return diags
}

func deprecatedSyncModeWarning(path, override *structpath.PathNode, effective config.SyncMode) diag.Diagnostic {
	summary := fmt.Sprintf("%s is deprecated, please set workspace.sync_mode to %q instead", path, effective)
	if override != nil {
		summary = fmt.Sprintf("%s is deprecated and ignored because %s is set, please remove it", path, override)
	}
	return diag.Diagnostic{
		Severity: diag.Warning,
		Summary:  summary,
		Paths:    []*structpath.PathNode{path},
	}
}

// __TEST_DATABRICKS_IMMUTABLE_FOLDER lets the full test suite run on the immutable folder code
// path without modifying any databricks.yml files.
//
//spec:set workspace.sync_mode
func syncMode(ctx context.Context, syncModeChoice syncModeDecision) config.SyncMode {
	if env.Get(ctx, "__TEST_DATABRICKS_IMMUTABLE_FOLDER") != "" {
		return config.SyncModeImmutable
	}
	return syncModeChoice.mode
}

//spec:output Telemetry.SourceLinkedSetForNonDevelopment
func sourceLinkedTelemetry(syncModeChoice syncModeDecision) (*bool, bool) {
	return syncModeChoice.sourceLinkedNonDevelopment, syncModeChoice.sourceLinkedNonDevelopment != nil
}

package phases

import (
	"context"

	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/apps"
	"github.com/databricks/cli/bundle/artifacts"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	pythonmutator "github.com/databricks/cli/bundle/config/mutator/python"
	"github.com/databricks/cli/bundle/config/validate"
	"github.com/databricks/cli/bundle/deploy/metadata"
	"github.com/databricks/cli/bundle/permissions"
	"github.com/databricks/cli/bundle/scripts"
	"github.com/databricks/cli/bundle/trampoline"
	"github.com/databricks/cli/libs/log"
)

// The initialize phase fills in defaults and connects to the workspace.
// Interpolation of fields referring to the "bundle" and "workspace" keys
// happens upon completion of this phase.
func Initialize(ctx context.Context, b *bundle.Bundle) {
	log.Info(ctx, "Phase: initialize")

	bundle.ApplySeqContext(ctx, b,
		// Reads (dynamic): resources.internal_immutable_snapshots (and other internal keys)
		// Fails if the user's configuration sets an internal resource type.
		mutator.RejectInternalResources(),

		// Reads (dynamic): resource.*.*
		// Checks that none of resources.<type>.<key> is nil. Raises error otherwise.
		validate.AllResourcesHaveValues(),
		validate.NoInterpolationInAuthConfig(),
		validate.NoInterpolationInBundleName(),
		validate.ValidateEngine(),
		validate.Scripts(),
		mutator.ValidateSecretValueIsVariable(),

		// Updates (dynamic): sync.{paths,include,exclude} (makes them relative to bundle root rather than to definition file)
		// Rewrites sync paths to be relative to the bundle root instead of the file they were defined in.
		mutator.RewriteSyncPaths(),

		// Reads (dynamic): sync.paths (checks that it is absent)
		// Updates (typed): b.Config.Sync.Paths (default set to ["."])
		// Configure the default sync path to equal the bundle root if not explicitly configured.
		// By default, this means all files in the bundle root directory are synchronized.
		mutator.SyncDefaultPath(),

		// Figure out if the sync root path is identical or an ancestor of the bundle root path.
		// If it is an ancestor, this updates all paths to be relative to the sync root path.
		// Reads (typed): b.Config.Sync.Paths (calculates longest common parent together with bundle root).
		// Updates (typed) b.{SyncRoot,SyncRootPath}  (set to calculated sync root, which is either bundle root or some parent of bundle root)
		// Updates (typed) b.Config.{Sync,Include,Exclude} they set to be relative to SyncRootPath instead of bundle root
		mutator.SyncInferRoot(),

		// Updates (typed): b.Cache (initializes cache for API responses)
		// Initialize cache before any mutator that might need it
		mutator.InitializeCache(),

		// Reads (typed): b.Config.Workspace.CurrentUser (checks if it's already set)
		// Reads (typed): b.Cache (uses cache for current user API call)
		// Updates (typed): b.Config.Workspace.CurrentUser (sets user information from API)
		// Updates (typed): b.Tagging (configures tagging object based on current cloud)
		mutator.PopulateCurrentUser(),

		// Updates (typed): b.WorktreeRoot (sets to SyncRoot if no git repo found, otherwise to git worktree root)
		// Updates (typed): b.Config.Bundle.Git.{ActualBranch,Branch,Commit,OriginURL,BundleRootPath} (sets values based on git repository details)
		// Loads git repository information and updates bundle configuration with git details
		mutator.LoadGitDetails(),

		// Reads (typed): b.Config.Workspace.SyncMode, b.Config.Presets.SourceLinkedDeployment, b.Config.Experimental.ImmutableFolder (warns about the deprecated settings)
		// Updates (typed): b.Config.Workspace.SyncMode (in-place for development deployments in the Databricks Workspace, overwrite where in-place is unavailable)
		// This mutator needs to be run before variable interpolation and defining default workspace paths
		// because it affects how workspace variables are resolved.
		mutator.ApplySyncMode(),

		// Reads (env): __TEST_DATABRICKS_IMMUTABLE_FOLDER (non-empty value enables immutable folder mode)
		// Updates (typed): b.Config.Workspace.SyncMode (forces to immutable when env var is set)
		// Allows running the full test suite against the immutable folder code path without
		// modifying any databricks.yml files.
		mutator.OverrideImmutableFolder(),

		// Reads (typed): b.Config.Workspace.RootPath (checks if it's already set)
		// Reads (typed): b.Config.Bundle.Name, b.Config.Bundle.Target (used to construct default path)
		// Updates (typed): b.Config.Workspace.RootPath (sets to ~/.bundle/{name}/{target} if not set)
		mutator.DefineDefaultWorkspaceRoot(),

		// Reads (typed): b.Config.Workspace.RootPath (checks if it's already set)
		// Reads (typed): b.Config.Workspace.CurrentUser (used to expand ~ in path)
		// Updates (typed): b.Config.Workspace.RootPath (expands ~ to user's home directory if present)
		mutator.ExpandWorkspaceRoot(),

		// Reads (typed): b.Config.Workspace.RootPath (used to construct default paths)
		// Updates (typed): b.Config.Workspace.{FilePath,ResourcePath,ArtifactPath,StatePath} (sets default paths if not already set)
		mutator.DefineDefaultWorkspacePaths(),

		// Reads (dynamic): workspace.{root_path,file_path,artifact_path,state_path,resource_path} (reads paths to prepend prefix)
		// Updates (dynamic): workspace.{root_path,file_path,artifact_path,state_path,resource_path} (prepends "/Workspace" to paths that don't already have specific prefixes)
		mutator.PrependWorkspacePrefix(),

		// Reads (dynamic): * (strings) (searches for strings with workspace path variables prefixed with "/Workspace")
		// Updates (dynamic): * (strings) (removes "/Workspace" prefix from workspace path variables)
		// Finds and removes "/Workspace" prefix from all strings in bundle configuration.
		// This mutator needs to be run before variable interpolation because it
		// searches for strings with variable references in them.
		mutator.RewriteWorkspacePrefix(),

		// Collect telemetry on $${} and \${} escape patterns before variable resolution.
		mutator.CollectEscapeTelemetry(),

		// Reads (dynamic): variables.* (checks if there's a value assigned to variable already or if it has lookup reference)
		// Updates (dynamic): variables.*.value (sets values from environment variables, variable files, or defaults)
		// Resolves and sets values for bundle variables in the following order: from environment variables, from variable files and then defaults
		mutator.SetVariables(),

		// Reads (dynamic): * (strings) (searches for references to variables)
		// Updates (dynamic): variables.*.sensitive (marks variables used as the value of a sensitive resource field)
		// Rejects references to sensitive variables outside sensitive resource fields and other sensitive variables.
		// Runs after SetVariables so values passed via --var, environment or file are checked too, and before
		// any resolution while references are still visible.
		validate.SensitiveVariableReferences(),

		// Reads (dynamic): variables.*.lookup (checks for variable references in lookup fields)
		// Updates (dynamic): variables.*.lookup (resolves variable references in lookup fields)
		// Prevents circular references between lookup variables
		mutator.ResolveVariableReferencesInLookup(),

		// Reads (dynamic): variables.*.lookup (checks for variables with lookup fields)
		// Updates (dynamic): variables.*.value (sets values based on resolved lookups)
		mutator.ResolveLookupVariables(),

		// Reads (dynamic): * (strings) (searches for variable references in string values)
		// Updates (dynamic): * (except 'resources') (strings) (resolves variable references to their actual values)
		// Resolves variable references in configuration (except resources) using bundle, workspace,
		// and variables prefixes
		mutator.ResolveVariableReferencesWithoutResources(),

		// Reads (dynamic): workspace.state_path, bundle.name, variables (texts of unquoted numbers)
		// Updates (typed): b.LegacyStatePath, b.LegacyStatePathCauses
		// Records the state path earlier CLI versions used, which differs from the current one
		// when an unquoted number in it is now kept as written. Runs after the workspace paths
		// are resolved.
		mutator.RecordLegacyStatePath(),

		// Check for invalid use of /Volumes in workspace paths
		validate.ValidateVolumePath(),

		// ApplyTargetMode sets default values for 'presets' section.
		//
		// It must run before ProcessStaticResources and PythonMutator using
		// ApplyPresets through ResourceProcessor.
		resourcemutator.ApplyTargetMode(),

		// Reads (typed): b.SyncRoot (checks if bundle root is in /Workspace/)
		// Updates (typed): b.SyncRoot (replaces with extension-aware path when running on Databricks Runtime)
		// Configure use of WSFS for reads if the CLI is running on Databricks.
		mutator.ConfigureWSFS(),

		// Static resources (e.g. YAML) are already loaded, we initialize and normalize them before Python
		resourcemutator.ProcessStaticResources(),

		pythonmutator.PythonMutator(pythonmutator.PythonMutatorPhaseLoadResources),
		pythonmutator.PythonMutator(pythonmutator.PythonMutatorPhaseApplyMutators),
		// This is the last mutator that can change bundle resources.
		//
		// After PythonMutator, mutators must not change bundle resources, or such changes are not
		// going to be visible in Python code.

		// Reads (typed): b.Config.Permissions, b.Config.Resources.SecretScopes
		// Warns about top-level permissions that name no principal or several. Runs after
		// PythonMutator so it also sees secret scopes defined in Python.
		resourcemutator.WarnIgnoredBundlePermissions(),

		// Reads (dynamic): resources.*.*
		// Rejects resource keys containing "." or "[": the direct engine cannot resolve them.
		// Only warns when b.AllowStarInResourceKey is set (destroy, summary, unbind).
		// Runs after PythonMutator so it also sees resources defined in Python.
		validate.NoPathSyntaxInResourceKey(),

		// Reads (typed): resources.{catalogs,schemas,volumes}.*.{name,catalog_name,schema_name}
		// Warns about UC names that several bundle resources define. Runs after PythonMutator
		// so it sees the whole configuration once.
		resourcemutator.WarnDuplicateUCNames(),

		// Reads (dynamic and typed): resources.*.** (searches for ${resources.*} references), resources.*.*.{grants,permissions,lifecycle.depends_on}
		// Updates (typed): resources.pipelines.*.lifecycle.depends_on (adds the grants and permissions of the resources a pipeline depends on)
		// Runs after all Python mutators so that it sees the final config, including pipelines and grants added from Python.
		resourcemutator.CapturePipelineDependencies(),

		// Warn when the deprecated pipeline-level development property is set by the user.
		// Must run after PythonMutator to see development values set by Python mutators.
		validate.PipelineDevelopmentDeprecated(),

		// Store job_runs on_value_change values in triggers_state. Must run after
		// PythonMutator: triggers_state is not declared by the PyDABs JobRunLifecycle
		// model, so exposing it to Python would fail resource loading.
		mutator.ResolveJobRunValueTriggers(),

		// Compute resources.volumes.*.volume_path and resolve references to it. Must run after
		// PythonMutator: volume_path is computed and read-only, not declared by the PyDABs Volume
		// model, so exposing it to Python would fail resource loading (like "deployment" below).
		mutator.InitializeVolumePaths(),
		mutator.ResolveVolumePathReferencesOnlyResources(),

		// Default the `source` field on job tasks (GIT for git_source jobs, else
		// WORKSPACE). Runs after PythonMutator so it sees the final git_source/tasks
		// and does not expose the injected default to Python code, while remaining
		// visible in `bundle validate`/`summary`.
		resourcemutator.ApplyDefaultTaskSource(),

		// Drop empty-string values on omitempty resource fields so they are not
		// force-sent to the backend. Runs after variable resolution (a variable may
		// resolve to "") and after all resource mutations, before validation so that
		// required fields (no omitempty) still error if empty.
		mutator.DropEmptyStrings(),

		// Record in telemetry whether --select was used. Selectors are validated once
		// state is open (process.go) and resolved against the computed plan
		// (Plan.FilterToSelected), so resources removed from config and planned for
		// deletion are selectable too.
		mutator.MarkSelectUsed(),

		// Validate all required fields are set. This is run after variable interpolation and PyDABs mutators
		// since they can also set and modify resources.
		validate.Required(),

		// Validate that all fields with enum values specified are set to a valid value.
		validate.Enum(),

		// Validate that no dashboard etags are set. They are purely internal state and should not be set by the user.
		validate.ValidateDashboardEtags(),

		// Validate that no genie space etags are set. They are purely internal state and should not be set by the user.
		validate.ValidateGenieSpaceEtags(),

		// Validate that deployment_id / version_id are not set on jobs or pipelines.
		// They are set by the CLI to track the bundle deployment and must not be set by the user.
		validate.ValidateDeploymentFields(),

		// Reject configured job_runs.idempotency_token; the CLI sets it on run-now.
		validate.ValidateJobRunIdempotencyToken(),

		// Reads (dynamic): resources.*.*
		// Rejects resource keys containing "*"; they can't be referenced and --select treats "*" as a pattern.
		// Runs after PythonMutator so resources defined in Python are checked too.
		validate.NoStarInResourceKey(),

		// Reads (dynamic): resources.postgres_data_apis.*
		// Rejects a Data API that sets nothing besides parent; the API would reject it at deploy time.
		validate.PostgresDataApiSettings(),

		// Reads (dynamic): libraries.LibraryListPatterns() (cluster, cluster policy and job task libraries)
		// Rejects a library entry that sets no library type (e.g. "wheel:" instead of "whl:").
		// Only warns when b.AllowStarInResourceKey is set (destroy, summary, unbind).
		validate.LibraryType(),

		// Reject invalid job_runs.lifecycle.triggers (empty, false, prevent_destroy).
		mutator.ValidateJobRunTriggers(),

		// Reads (dynamic): resources.*.*.lifecycle.depends_on
		// Rejects entries that point to a missing or ambiguous resource, or to the resource itself.
		validate.LifecycleDependsOn(),

		// Reads (dynamic): * (strings) (searches for ${resources.*} references)
		// Errors when a cross-resource reference points to a Terraform-only field
		// with no DABs equivalent.
		validate.TFOnlyReferences(),

		// Reads (typed): b.Config.Permissions (checks if current user or their groups have CAN_MANAGE permissions)
		// Reads (typed): b.Config.Workspace.CurrentUser (gets current user information)
		// Provides diagnostic recommendations if the current deployment identity isn't explicitly granted CAN_MANAGE permissions
		permissions.PermissionDiagnostics(),

		mutator.TranslatePaths(),

		// Reads (dynamic): resources.apps.*.thumbnail_path
		// Updates (dynamic): resources.apps.*.thumbnail
		// Must run after PythonMutator: thumbnail is internal and not declared by the PyDABs App
		// model, so exposing it to Python would fail resource loading. And after TranslatePaths,
		// which makes thumbnail_path relative to the sync root for apps from YAML and Python alike.
		resourcemutator.ConfigureAppThumbnail(),

		// Reads (typed): b.Config.Experimental.PythonWheelWrapper, b.Config.Workspace.SyncMode (checks Python wheel wrapper and deployment mode settings)
		// Reads (dynamic): resources.jobs.*.tasks (checks for tasks with local libraries and incompatible DBR versions)
		// Provides warnings when Python wheel tasks are used with DBR < 13.3 or when wheel wrapper is incompatible with source-linked deployment
		trampoline.WrapperWarning(),

		// Reads (typed): b.Config.Presets.ArtifactsDynamicVersion (checks if artifacts preset is enabled)
		// Updates (typed): b.Config.Artifacts[].DynamicVersion (sets to true when preset is enabled)
		// Applies the artifacts_dynamic_version preset to enable dynamic versioning on all artifacts
		mutator.ApplyArtifactsDynamicVersion(),

		// Reads (typed): b.Config.Artifacts, b.BundleRootPath (checks artifact configurations and bundle path)
		// Updates (typed): b.Config.Artifacts (auto-creates Python wheel artifact if none defined but setup.py exists)
		// Updates (dynamic): artifacts.*.{path,build_command,files.*.source} (sets default paths, build commands, and makes relative paths absolute)
		// Prepares artifacts by cleaning build directories, expanding file globs, and configuring Python wheel builds
		artifacts.Prepare(),

		// Reads (dynamic): resources.apps.*.source_code_path, resources.apps.*.config (checks for duplicate source code paths and deprecated config sections)
		// Validates app configurations by detecting duplicate source code paths and warning about deprecated config sections
		apps.Validate(),

		resourcemutator.ValidateTargetMode(),
		// Reads (typed): b.Config.Workspace.RootPath (checks if path is in shared workspace)
		// Reads (typed): b.Config.Permissions (checks if users group has CAN_MANAGE permission)
		// Validates that when using a shared workspace path, appropriate permissions are configured
		permissions.ValidateSharedRootPermissions(),

		// Annotate resources with "deployment" metadata.
		//
		// We don't include this step into initializeResources because these mutators set fields that are
		// not part of the bundle schema, and they are not meant to be specified or overridden by the user.
		// For example, PythonMutator reports that "deployment" is not a valid field.
		//
		// Reads (typed): b.Config.Resources.Jobs (checks job configurations)
		// Updates (typed): b.Config.Resources.Jobs[].JobSettings.{Deployment,EditMode,Format} (sets deployment metadata, locks UI editing, and sets format to multi-task)
		// Annotates jobs with bundle deployment metadata and configures job settings for bundle deployments
		metadata.AnnotateJobs(),

		// Reads (typed): b.Config.Resources.Pipelines (checks pipeline configurations)
		// Updates (typed): b.Config.Resources.Pipelines[].CreatePipeline.Deployment (sets deployment metadata for bundle deployments)
		// Annotates pipelines with bundle deployment metadata
		metadata.AnnotatePipelines(),

		// Reads (typed): b.Config.Experimental.Scripts["post_init"] (checks if script is defined)
		// Executes the post_init script hook defined in the bundle configuration
		scripts.Execute(config.ScriptPostInit),
	)

	// Variables have their final values now; record them for the fields that
	// were set through a ${var.*} reference.
	b.Bitmap.ResolveVariables(b.Config.Value())
}

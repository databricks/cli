package protos

type BundleDeployEvent struct {
	// UUID associated with the bundle itself. Set in the `bundle.uuid` field in the bundle configuration.
	BundleUuid string `json:"bundle_uuid,omitempty"`

	// UUID associated with the deployment.
	DeploymentId string `json:"deployment_id,omitempty"`

	// Error message encountered during the bundle deploy command, if any.
	ErrorMessage string `json:"error_message,omitempty"`

	// Deprecated: superseded by ResourcesMetadata.Resources[*].Count, which covers
	// every resource type rather than this hand-maintained subset. Both are
	// populated during the transition; do not add fields here for new types.
	ResourceCount                     int64 `json:"resource_count"`
	ResourceJobCount                  int64 `json:"resource_job_count"`
	ResourcePipelineCount             int64 `json:"resource_pipeline_count"`
	ResourceModelCount                int64 `json:"resource_model_count"`
	ResourceExperimentCount           int64 `json:"resource_experiment_count"`
	ResourceModelServingEndpointCount int64 `json:"resource_model_serving_endpoint_count"`
	ResourceRegisteredModelCount      int64 `json:"resource_registered_model_count"`
	ResourceQualityMonitorCount       int64 `json:"resource_quality_monitor_count"`
	ResourceSchemaCount               int64 `json:"resource_schema_count"`
	ResourceVolumeCount               int64 `json:"resource_volume_count"`
	ResourceClusterCount              int64 `json:"resource_cluster_count"`
	ResourceDashboardCount            int64 `json:"resource_dashboard_count"`
	ResourceAppCount                  int64 `json:"resource_app_count"`

	// IDs of resources managed by the bundle. Some resources like volumes or schemas
	// do not expose a numerical or UUID identifier and are tracked by name. Those
	// resources are not tracked here since the names are PII.
	ResourceJobIDs       []string `json:"resource_job_ids,omitempty"`
	ResourcePipelineIDs  []string `json:"resource_pipeline_ids,omitempty"`
	ResourceClusterIDs   []string `json:"resource_cluster_ids,omitempty"`
	ResourceDashboardIDs []string `json:"resource_dashboard_ids,omitempty"`

	// Per-resource-type metadata (counts and state-size statistics).
	ResourcesMetadata *BundleResourcesMetadata `json:"resources_metadata,omitempty"`

	DeploymentHistory *BundleDeploymentHistory `json:"deployment_history,omitempty"`

	// How the deploy decided whether to record deployment history.
	DeploymentHistoryCheck DeploymentHistoryCheck `json:"deployment_history_check,omitempty"`

	// Failed deployment history calls, at most 20. Kept out of DeploymentHistory, which is
	// set only once a version exists, so failures before that are reported too.
	DeploymentHistoryErrors []DeploymentHistoryError `json:"deployment_history_errors,omitempty"`

	// Usage of Python support (PyDABs). Set only when the bundle declares
	// Python resource loaders or mutators.
	Pydabs *BundleDeployPydabs `json:"pydabs,omitempty"`

	// Git metadata of the source the bundle was deployed from. Nil when the
	// bundle root is not inside a git repository.
	Git *BundleGitInfo `json:"git,omitempty"`

	// True when the bundle was deployed from a workspace folder: the CLI ran on a
	// Databricks cluster with the bundle source under /Workspace/, rather than
	// from a local checkout. A deployment attribute, not git metadata, so it sits
	// beside Git rather than inside it.
	FromWorkspaceFolder bool `json:"from_workspace_folder,omitempty"`

	// Whether the bundle root is inside a git repository, regardless of
	// `bundle.git` overrides. A pointer so that false is sent explicitly, and
	// the field is omitted only when git detection did not run or failed.
	InGitRepo *bool `json:"in_git_repo,omitempty"`

	// The bundle bitmap: one bit per field of the append-only schema in
	// bundle/bitmap, set for each config field the bundle sets and each boolean
	// telemetry flag measured, with the values of boolean fields. "bm1." then
	// base64 of raw DEFLATE; decode with 'databricks bundle bitmap decode' or the decoder in
	// databricks-bundles. Field names, not values: map keys such as resource
	// names are recorded as "*". Omitted when the configuration did not load.
	BundleBitmap string `json:"bundle_bitmap,omitempty"`

	// Coarse size of the local git repository the bundle was deployed from.
	// Nil outside a local `.git` checkout or when it could not be read.
	GitRepoSize *BundleGitRepoSize `json:"git_repo_size,omitempty"`

	Experimental *BundleDeployExperimental `json:"experimental,omitempty"`
}

// BundleGitInfo mirrors the universe proto. Git provenance the CLI resolves during
// deploy: from `.git` locally, or from the workspace API when deploying from a
// Databricks Git folder. Values set under `bundle.git` in the configuration take
// precedence. Mirrors the git_info sent to the Deployment Metadata Service.
type BundleGitInfo struct {
	// URL of the "origin" remote, with any userinfo (credentials) stripped.
	OriginURL string `json:"origin_url,omitempty"`

	// Branch deployed from.
	Branch string `json:"branch,omitempty"`

	// Full SHA of the HEAD commit deployed.
	Commit string `json:"commit,omitempty"`
}

// BundleGitRepoSize mirrors the universe proto. Only buckets are sent, never
// exact values. A bucket is empty when the repository does not have it yet.
type BundleGitRepoSize struct {
	// Bucketed entry count from the git index header.
	TrackedFileCount GitTrackedFileCountBucket `json:"tracked_file_count,omitempty"`

	// Bucketed total size of the git object store: pack files plus loose objects.
	PackSize GitPackSizeBucket `json:"pack_size,omitempty"`
}

// BundleDeploymentHistory measures history recording for one deployment version.
type BundleDeploymentHistory struct {
	// Number of resource operations staged for this deployment version.
	StagedOperationCount int64 `json:"staged_operation_count"`
	// Peak number of queued resource keys, excluding the in-flight upload.
	PeakPendingUpdateCount int64 `json:"peak_pending_update_count"`
	// Resource operations still queued when Drain ends, excluding the active upload.
	QueuedUpdateCountAtTimeout int64 `json:"queued_update_count_at_timeout"`
	// Failed update-building or upload attempts.
	// Later successful updates do not clear the count.
	RecordingAttemptFailureCount int64 `json:"recording_attempt_failure_count"`
	// Successful upload attempts. Repeated updates to a resource count separately.
	RecordingAttemptSuccessCount int64 `json:"recording_attempt_success_count"`
	// Resource operations whose final history update uploaded successfully.
	OperationRecordingSuccessCount int64 `json:"operation_recording_success_count"`
	// Resource operations whose final history update failed to build or upload.
	OperationRecordingFailureCount int64 `json:"operation_recording_failure_count"`
	// Staged resource operations with no completed final history update.
	OperationRecordingPendingCount int64 `json:"operation_recording_pending_count"`
}

// DeploymentHistoryError mirrors the universe proto. One failed deployment history call.
type DeploymentHistoryError struct {
	Operation DeploymentHistoryOperation `json:"operation,omitempty"`

	ErrorCode DeploymentHistoryErrorCode `json:"error_code,omitempty"`

	// Zero when the call got no HTTP response.
	HTTPStatus int32 `json:"http_status,omitempty"`

	// Whether the failure failed the deploy rather than only its history.
	Fatal bool `json:"fatal"`

	// The error message as received. May contain user content, so it stays in-region.
	ErrorMessage string `json:"error_message,omitempty"`
}

// These metrics are experimental and are often added in an adhoc manner. There
// are no guarantees for these metrics and they maybe removed in the future without
// any notice.
type BundleDeployExperimental struct {
	// Number of configuration files in the bundle.
	ConfigurationFileCount int64 `json:"configuration_file_count"`

	// Number of variables in the bundle
	VariableCount        int64 `json:"variable_count"`
	ComplexVariableCount int64 `json:"complex_variable_count"`
	LookupVariableCount  int64 `json:"lookup_variable_count"`

	// Number of targets in the bundle
	TargetCount int64 `json:"target_count"`

	// Whether a field is set or not. If a configuration field is not present in this
	// map then it is not tracked by this field.
	// Keys are the full path of the field in the configuration tree.
	// Examples: "bundle.terraform.exec_path", "bundle.git.branch" etc.
	SetFields []BoolMapEntry `json:"set_fields,omitempty"`

	// Values for boolean configuration fields like `experimental.python_wheel_wrapper` or just any
	// boolean values that we want to track.
	// We don't need to define protos to track boolean values and can simply write those
	// values to this map to track them.
	BoolValues []BoolMapEntry `json:"bool_values,omitempty"`

	BundleMode BundleMode `json:"bundle_mode,omitempty"`

	WorkspaceArtifactPathType BundleDeployArtifactPathType `json:"workspace_artifact_path_type,omitempty"`

	// Execution time per mutator for a selected subset of mutators.
	BundleMutatorExecutionTimeMs []IntMapEntry `json:"bundle_mutator_execution_time_ms,omitempty"`

	// Number of files in the synced source tree considered for upload: the full
	// set, not the incremental delta actually transferred (an incremental deploy
	// reports the full count even when nothing changed). The set is whatever the
	// bundle's sync settings select (sync paths/include/exclude); artifacts
	// (wheels/jars) upload via a separate path and are not counted.
	UploadFileCount int64 `json:"upload_file_count"`

	// Histogram of the sizes (in bytes) of the files uploaded to the workspace.
	// Fixed-length and positional: entry i counts files whose size falls in
	// [bound[i-1], bound[i]); the last entry counts files at least as large as
	// the last bound. A histogram is sent instead of one entry per file to keep
	// the event small for bundles with many files.
	//
	// Bucket upper bounds (exclusive), a power-of-2 ladder kept in sync with
	// uploadFileSizeBucketBounds in bundle/phases/telemetry.go. Treat as frozen:
	// changing them changes the meaning of every entry.
	//   256 B, 512 B, 1 KiB, 2 KiB, 4 KiB, 8 KiB, 16 KiB, 32 KiB, 64 KiB, 128 KiB,
	//   256 KiB, 512 KiB, 1 MiB, 2 MiB, 4 MiB, 8 MiB, 16 MiB, 32 MiB, 64 MiB
	//   (the 20th bucket is >= 64 MiB)
	UploadFileSizes []int64 `json:"upload_file_sizes,omitempty"`

	// Local cache measurements in milliseconds (compute duration, potential savings, etc.)
	LocalCacheMeasurementsMs []IntMapEntry `json:"local_cache_measurements_ms,omitempty"`
}

// BundleResourcesMetadata mirrors the universe proto. Per-resource-type counts
// and state-size metadata for one bundle deployment.
//
// Counts cover all resources. Sizes are only reported for the direct engine: the direct engine stores each
// resource's state as a JSON blob in resources.json, so a size is len(state) and
// nothing is serialized at telemetry time. Entries from the removed Terraform engine (older CLI versions) carry counts only.
type BundleResourcesMetadata struct {
	// Engine that ran the deploy: "direct" or "terraform".
	StateEngine string `json:"state_engine,omitempty"`

	// Size in bytes of the direct engine's resources.json on disk.
	StateFileSizeBytes int64 `json:"state_file_size_bytes,omitempty"`

	// One entry per resource type declared in the configuration, plus types that
	// exist only in state: sub-resources such as "jobs.permissions", and types
	// being removed from the bundle.
	Resources []ResourceMetadata `json:"resources,omitempty"`
}

// ResourceMetadata holds metadata about resources of a single type within one
// bundle deployment.
type ResourceMetadata struct {
	// Resource type name: "jobs", "pipelines", "schemas", ...
	ResourceType string `json:"resource_type,omitempty"`

	// Number of resources of this type declared in the bundle configuration, or the
	// number of state entries for a type that exists only in state. Replaces the
	// deprecated BundleDeployEvent.Resource*Count fields.
	Count int64 `json:"count,omitempty"`

	// State-size statistics across resources of this type, each measured as
	// len(state) of the JSON blob stored in resources.json. Zero when the type has
	// no state: a terraform deploy, or a resource declared but not yet deployed.
	StateSizeMaxBytes    int64 `json:"state_size_max_bytes,omitempty"`
	StateSizeMeanBytes   int64 `json:"state_size_mean_bytes,omitempty"`
	StateSizeMedianBytes int64 `json:"state_size_median_bytes,omitempty"`
}

// BundleDeployPydabs mirrors the universe proto. Usage of Python support
// (PyDABs) in one bundle deployment.
type BundleDeployPydabs struct {
	// Number of resource loaders declared at 'python/resources' (or 'experimental/python/resources').
	ResourceLoadersCount int64 `json:"resource_loaders_count"`

	// Number of resource mutators declared at 'python/mutators' (or 'experimental/python/mutators').
	ResourceMutatorsCount int64 `json:"resource_mutators_count"`

	// Number of resources defined in Python.
	AddedResourcesCount int64 `json:"added_resources_count"`

	// Number of resources modified by Python mutators, including resources
	// defined in Python, so this can overlap with AddedResourcesCount.
	UpdatedResourcesCount int64 `json:"updated_resources_count"`

	// One entry per resource type added or updated by Python, ordered by type name.
	Resources []PydabsResourceTypeCount `json:"resources,omitempty"`

	// Configuration section the user declared Python support in: 'python',
	// 'experimental/python', or both.
	ConfigSection PydabsConfigSection `json:"config_section,omitempty"`
}

// PydabsResourceTypeCount holds PyDABs counts for a single resource type.
type PydabsResourceTypeCount struct {
	// Resource type name, same values as ResourceMetadata.ResourceType.
	ResourceType string `json:"resource_type,omitempty"`

	// Number of resources of this type defined in Python.
	AddedCount int64 `json:"added_count"`

	// Number of resources of this type modified by Python mutators.
	UpdatedCount int64 `json:"updated_count"`
}

type BoolMapEntry struct {
	Key   string `json:"key,omitempty"`
	Value bool   `json:"value"`
}

type IntMapEntry struct {
	Key   string `json:"key,omitempty"`
	Value int64  `json:"value"`
}

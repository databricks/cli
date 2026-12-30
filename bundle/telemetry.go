package bundle

import (
	"reflect"
	"slices"

	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// Telemetry holds the boolean flags reported with a deploy. It is the single
// source of the deploy event's bool_values (see BoolValues) and of the
// telemetry.* bits of the bundle bitmap (see bundle/bitmap). It lives on Bundle,
// not on the config, so users cannot set it.
//
// The field type says what was measured:
//   - bool: a flag reported only when true; absence means "not seen".
//   - *bool: a measured value; nil when the measurement did not run.
//   - BoolSet: a measurement taken several times (e.g. once per artifact);
//     bool_values reports whether any measurement was true, and the bitmap
//     records each value it took.
//
// The bitmap names a field's bits by its `metric` tag when it has one, else by
// its Go name in snake case (e.g. "telemetry.select_used"). The tag is only for
// the legacy bool_values map, which lists the fields that have one; a new field
// needs no tag, and must not be renamed once released, since that renames its bits.
//
// Not here: the has_<task_type> keys, which the bitmap already records as config
// fields (resources.jobs.*.tasks[*].<type>_task), the local.cache.* keys,
// which describe the local user cache rather than the bundle, and the
// identity_me.* keys, which measure the identity API alongside the
// current-user read. All are written to Metrics.BoolValues directly.
type Telemetry struct {
	PythonWheelWrapperIsSet     *bool   `metric:"python_wheel_wrapper_is_set"`
	ArtifactDynamicVersionIsSet BoolSet `metric:"artifact_dynamic_version_is_set"`
	ArtifactBuildCommandIsSet   BoolSet `metric:"artifact_build_command_is_set"`
	ArtifactFilesIsSet          BoolSet `metric:"artifact_files_is_set"`
	PresetsNamePrefixIsSet      *bool   `metric:"presets_name_prefix_is_set"`
	// The lifecycle.started values set across the resources of each type.
	AppLifecycleStarted          BoolSet `metric:"app_lifecycle_started"`
	ClusterLifecycleStarted      BoolSet `metric:"cluster_lifecycle_started"`
	DeploymentHistoryEnabled     *bool   `metric:"deployment_history_enabled"`
	SqlWarehouseLifecycleStarted BoolSet `metric:"sql_warehouse_lifecycle_started"`
	SelectUsed                   bool    `metric:"select_used"`
	// Whether a resource key contains "*", which validation rejects.
	ResourceKeyHasStar bool

	// Whether the deploy registered an immutable snapshot. Derived from the snapshot
	// resource, not from experimental.immutable_folder: the flag may change, and the
	// resource is what the deploy actually uploads.
	ImmutableSnapshotUsed *bool `metric:"immutable_snapshot_used"`

	// Outcome of an automatic migration of terraform state to the direct engine.
	//   - migrate_error:        state conversion itself errored.
	//   - migrate_warnings:     the conversion emitted warnings (e.g. resources the direct engine can't represent).
	//   - migrate_state_missing: the terraform state was pulled, but its local file was gone
	//                            when the migration read it. Nothing was converted. When a
	//                            concurrent deploy migrated it, a retry picks up the direct state.
	DirectMigrateError        bool `metric:"direct_migrate_error"`
	DirectMigrateWarnings     bool `metric:"direct_migrate_warnings"`
	DirectMigrateStateMissing bool `metric:"direct_migrate_state_missing"`
	// True when the post-convert plan check failed; the migration was not committed.
	DirectMigratePlanError bool `metric:"direct_migrate_plan_error"`
	// True when the migrated state's first plan would recreate (destroy + create) an
	// existing resource. The migration still commits; the recreate is a genuine pending
	// change gated by the deploy's --auto-approve, and this only records how often it happens.
	DirectMigrateRecreatePlanned bool `metric:"direct_migrate_recreate_planned"`

	// Recorded when an automatic post-deploy migration to the direct engine
	// actually ran (state was rewritten). Exactly one of the three keys is true;
	// all are absent when auto-migration did not run. If both config and env
	// set direct, bundle.engine wins per ValidateEngineSetting, so via_config
	// covers the "durable opt-in" population and via_env covers the
	// "env-var only" population.
	//   - via_config:  bundle.engine = "direct" was set in the bundle config.
	//   - via_env:     only DATABRICKS_BUNDLE_ENGINE=direct was set.
	//   - via_default: neither was set, so the migration came from the default.
	//                  This is the population that did not ask for anything.
	DirectAutoMigrateViaConfig  bool `metric:"direct_migrated_via_config"`
	DirectAutoMigrateViaEnv     bool `metric:"direct_migrated_via_env"`
	DirectAutoMigrateViaDefault bool `metric:"direct_migrated_via_default"`

	// Whether the (deprecated) terraform engine was explicitly opted into, and via
	// which source. Independent: both can be present when config and env both
	// request terraform. Emitted only when true; absence means "not opted in via
	// this source", so the population still on terraform can be sliced by source.
	//   - engine_terraform_config: bundle.engine = "terraform" in the bundle config.
	//   - engine_terraform_env:    DATABRICKS_BUNDLE_ENGINE=terraform in the environment.
	EngineTerraformConfig bool `metric:"engine_terraform_config"`
	EngineTerraformEnv    bool `metric:"engine_terraform_env"`

	// Whether workspace.state_path is under /Workspace/Shared.
	StatePathIsShared *bool `metric:"state_path_is_shared"`

	// Whether this deploy is compatible with an automatic migration of the deployment
	// state to a dedicated state storage service (DMS). Deploying a bundle requires
	// write access (CAN_EDIT or higher) to the state folder; after migration that is
	// governed by the permissions on the deployment object instead.
	//
	// When the bundle has no permissions section, the migration can mirror the state
	// folder's ACLs onto the deployment (CAN_EDIT -> CAN_EDIT, CAN_MANAGE ->
	// CAN_MANAGE), preserving everyone's access wherever the state lives. When a
	// permissions section is set, the migration applies exactly those permissions, so
	// anyone with write access to the state folder who is not declared with
	// CAN_MANAGE would lose the ability to deploy.
	//
	// Exactly one of the three keys below is recorded per deploy:
	//   - auto: no permissions section (folder ACLs are mirrored), or every principal
	//           with write access to the state folder is declared.
	//   - only_self_undeclared: a permissions section is set and the only principal
	//           with undeclared write access is the deploying user. The migration
	//           grants the deploying user CAN_MANAGE on the deployment object, so this
	//           is auto-migratable if we choose to preserve that grant on future
	//           deploys. Recorded separately to measure how common this case is.
	//   - not:  a permissions section is set and the state folder has undeclared write
	//           access from a principal other than the deploying user.
	DMSCompatAuto               bool `metric:"dms_compat_auto"`
	DMSCompatOnlySelfUndeclared bool `metric:"dms_compat_only_self_undeclared"`
	DMSCompatNot                bool `metric:"dms_compat_not"`

	// Breakdown dimensions recorded on every deploy alongside the verdict above, so the
	// DMS auto-migration population can be sliced without inferring it from the verdict.
	// Each is an independent boolean.

	// Whether a top-level permissions section is set. The no-permissions case is always
	// auto-migration compatible (folder ACLs are mirrored), so this separates the two
	// populations that both land on dms_compat_auto.
	PermissionsSectionSet *bool `metric:"permissions_section_set"`

	// Where the deployment state folder lives. Exactly one of StatePathIsShared,
	// StatePathInDeployerHome, StatePathInOtherUserHome, and StatePathOther is true per
	// deploy. StatePathOther is any other /Workspace folder (not a user home or shared).
	StatePathInDeployerHome  *bool `metric:"state_path_in_deployer_home"`
	StatePathInOtherUserHome *bool `metric:"state_path_in_other_user_home"`
	StatePathOther           *bool `metric:"state_path_other"`

	// Which principal types have undeclared write access to the state folder — the
	// access an auto-migration governed by the permissions section would drop. These can
	// co-occur; all false when the deploy is auto-migration compatible.
	DMSUndeclaredDeployingUser    *bool `metric:"dms_undeclared_deploying_user"`
	DMSUndeclaredOtherUser        *bool `metric:"dms_undeclared_other_user"`
	DMSUndeclaredServicePrincipal *bool `metric:"dms_undeclared_service_principal"`
	DMSUndeclaredGroup            *bool `metric:"dms_undeclared_group"`

	// Task-type usage is recorded generically at deploy as one "has_<task_type>" key
	// per task type present in the bundle (e.g. has_notebook_task, has_ai_runtime_task);
	// see collectTaskTypes in bundle/phases. The two keys below are extra
	// ai_runtime_task-specific dimensions, recorded for each job that declares an
	// ai_runtime_task, so a false value means "has a job with an ai_runtime_task that is
	// not scheduled / not multi-task". GPU type and count are intentionally not recorded here.
	AiRuntimeTaskScheduled BoolSet `metric:"ai_runtime_task_scheduled"`
	AiRuntimeTaskMultitask BoolSet `metric:"ai_runtime_task_multitask"`

	SkipArtifactCleanup              *bool `metric:"skip_artifact_cleanup"`
	SourceLinkedSetForNonDevelopment *bool `metric:"source_linked_set_for_non_development"`
	ConfigHasDoubleDollarBrace       bool  `metric:"config_has_double_dollar_brace"`
	ConfigHasDoubleDollar            bool  `metric:"config_has_double_dollar"`
	ConfigHasBackslashDollarBrace    bool  `metric:"config_has_backslash_dollar_brace"`
	ConfigHasBackslashDollar         bool  `metric:"config_has_backslash_dollar"`
	ArtifactsReferenceUsed           bool  `metric:"artifacts_reference_used"`
	UseLegacyRunAs                   *bool `metric:"experimental.use_legacy_run_as"`
	RunAsSet                         *bool `metric:"run_as_set"`
	HasTfOnlyReferences              bool  `metric:"has_tf_only_references"`
	HasServerlessCompute             *bool `metric:"has_serverless_compute"`
	HasClassicJobCompute             *bool `metric:"has_classic_job_compute"`
	HasClassicInteractiveCompute     *bool `metric:"has_classic_interactive_compute"`

	// Whether a configuration file, or the output of Python code, has a key
	// repeated in a mapping. It is a warning for now; this measures how many
	// deploys an error would break.
	YAMLDuplicateKeys bool

	// Whether a reference embedded in a longer string resolved to a null value,
	// which writes the text "<nil>" into the string. This measures how many
	// deploys a change of that text would affect.
	EmbeddedReferenceToNull bool

	// Where an unquoted YAML number in a string field has a text that differs from how
	// the CLI formats it (`name: 007` is sent as "7", `version: 3.10` as "3.1"), grouped
	// by what keeping the text as written would change for a deployed bundle. This
	// measures how many deploys such a change would affect (see RecordNumberTextTelemetry).
	YAMLNumberInDeploymentPath bool // the bundle name or a workspace path: the bundle would move
	YAMLNumberInResourceID     bool // a resource ID, or the name prefix: it would be recreated
	YAMLNumberInRecreateField  bool // another recreate_on_changes field: it would be recreated
	YAMLNumberInRenameField    bool // an updatable_id_fields field: it would be renamed
	YAMLNumberInJobRunTrigger  bool // a job_run on_value_change: the run would fire again
	YAMLNumberInExternalID     bool // a field naming another object by ID, e.g. policy_id
	YAMLNumberInOtherString    bool // any other string field: its value would update

	// Whether such a number reached a string field through a reference: to a variable, the
	// bundle name or another resource's field.
	YAMLNumberViaReference bool

	// How such numbers are written: with a leading zero (007), with a trailing zero after
	// the decimal point (3.10), or otherwise (1e3, 0x1F, 1_000, +12, .5).
	YAMLNumberLeadingZero   bool
	YAMLNumberTrailingZero  bool
	YAMLNumberOtherSpelling bool
}

// BoolValues returns the flags that have a metric tag as deploy-event entries, in
// field order: a true
// bool, the value of a non-nil *bool, and for a BoolSet whether any of its
// measurements was true.
func (t *Telemetry) BoolValues() []protos.BoolMapEntry {
	var out []protos.BoolMapEntry
	v := reflect.ValueOf(t).Elem()
	for i := range v.NumField() {
		key := v.Type().Field(i).Tag.Get("metric")
		if key == "" {
			continue
		}
		switch f := v.Field(i).Interface().(type) {
		case bool:
			if f {
				out = append(out, protos.BoolMapEntry{Key: key, Value: true})
			}
		case *bool:
			if f != nil {
				out = append(out, protos.BoolMapEntry{Key: key, Value: *f})
			}
		case BoolSet:
			// One entry per key: consumers read bool_values as a map, so a key
			// repeated with both values would keep whichever came last. The bitmap
			// records both.
			if values := f.Values(); len(values) > 0 {
				out = append(out, protos.BoolMapEntry{Key: key, Value: values[0]})
			}
		}
	}
	return out
}

// BoolSet is a measurement that can be taken several times, e.g. once per
// artifact. It records which values it took: true, false, or both.
type BoolSet struct { //nolint:recvcheck // pointer receiver for SetBool, value for Values: reflection reads Telemetry by value
	seenTrue, seenFalse bool
}

// SetBool records that the measurement took value v.
func (s *BoolSet) SetBool(v bool) {
	if v {
		s.seenTrue = true
	} else {
		s.seenFalse = true
	}
}

// Values returns the values the measurement took, true before false.
func (s BoolSet) Values() []bool {
	var values []bool
	if s.seenTrue {
		values = append(values, true)
	}
	if s.seenFalse {
		values = append(values, false)
	}
	return values
}

// MarkYAMLDuplicateKeys records whether loading a YAML document reported a
// duplicate key.
func (t *Telemetry) MarkYAMLDuplicateKeys(diags diag.Diagnostics) {
	if slices.ContainsFunc(diags, func(d diag.Diagnostic) bool { return d.ID == diag.YAMLDuplicateKey }) {
		t.YAMLDuplicateKeys = true
	}
}

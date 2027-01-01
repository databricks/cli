package configsync

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/convert"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
)

type OperationType string

const (
	OperationUnknown OperationType = "unknown"
	OperationAdd     OperationType = "add"
	OperationRemove  OperationType = "remove"
	OperationReplace OperationType = "replace"
	OperationSkip    OperationType = "skip"
)

type ConfigChangeDesc struct {
	Operation OperationType `json:"operation"`
	Value     any           `json:"value,omitempty"` // Normalized remote value (nil for remove operations)
	// Reason says why a skipped change was left unapplied.
	Reason string `json:"reason,omitempty"`

	// LocalEdit reports that the local config value for this field differs from
	// the last-deployed state, so applying this change overwrites a not-yet-
	// deployed local edit. Telemetry-only; direct engine only (the terraform
	// sync snapshot has no per-field base). Not part of the command output.
	LocalEdit bool `json:"-"`

	// dropsConfigOnlyFields marks a change that would drop fields only the config sets,
	// which ResolveChanges leaves unapplied.
	dropsConfigOnlyFields bool

	// remoteUnchanged marks a change whose remote value is still the deployed one, such as
	// a local library path a failed build left in the config: leaving it unapplied loses no
	// remote edit. DropRebuiltLibraries clears it on a change that also stands for a library
	// removed from its list in the workspace.
	remoteUnchanged bool

	// holdsRebuiltLibrary marks a change that DropRebuiltLibraries found to hold libraries changed
	// in the workspace along with the deployed path of a library the build rebuilt. Writing it
	// would put that path in place of the local one, so ResolveChanges leaves it unapplied.
	holdsRebuiltLibrary bool

	// keptZero marks a removal keepRemoteZero turned into the remote's false or 0. ResolveChanges
	// leaves it unapplied where a target preset would override the written zero on deploy, and
	// in a mapping a YAML anchor shares, as it does the removal; in the latter, it holds back
	// the resource's other changes.
	keptZero bool

	// elements writes a list replace as changes to its elements, which ResolveChanges applies
	// all together or not at all.
	elements []elementChange
}

type ResourceChanges map[string]*ConfigChangeDesc

type Changes map[string]ResourceChanges

func normalizeValue(v any) (any, error) {
	dynValue, err := convert.FromTyped(v, dyn.NilValue)
	if err != nil {
		return nil, fmt.Errorf("failed to convert value of type %T: %w", v, err)
	}

	return dynValue.AsAny(), nil
}

func convertChangeDesc(path string, cd *deployplan.ChangeDesc) (*ConfigChangeDesc, error) {
	// Use cd.New (current config) to decide whether the field exists "on the config side".
	// cd.Old (saved state) must not be considered: when the user has already synced a rename
	// locally (cd.New == nil for the old key) but state still holds the prior key, including
	// cd.Old in this check would classify the change as Replace and fail later in
	// resolveSelectors because the old key no longer exists in the YAML.
	hasConfigValue := cd.New != nil
	normalizedValue, err := normalizeValue(cd.Remote)
	if err != nil {
		return nil, fmt.Errorf("failed to normalize remote value: %w", err)
	}

	normalizedValue = resetValueIfNeeded(path, normalizedValue)

	var op OperationType
	if normalizedValue == nil && hasConfigValue {
		op = OperationRemove
	} else if normalizedValue != nil && hasConfigValue {
		op = OperationReplace
	} else if normalizedValue != nil && !hasConfigValue {
		op = OperationAdd
	} else {
		op = OperationSkip
	}

	return &ConfigChangeDesc{
		Operation: op,
		Value:     normalizedValue,
	}, nil
}

// isPermissionsOrGrantsSubResource reports whether a plan resource key is a
// permissions or grants sub-resource ("resources.<type>.<name>.permissions" /
// ".grants"). It classifies the key structurally via config.GetNodeAndType,
// which keys on the path component (index 3), so a resource literally named
// "permissions" ("resources.jobs.permissions") is not misclassified.
func isPermissionsOrGrantsSubResource(resourceKey string) bool {
	path, err := dyn.NewPathFromString(resourceKey)
	if err != nil {
		return false
	}
	_, nodeType := config.GetNodeAndType(path)
	return strings.HasSuffix(nodeType, ".permissions") || strings.HasSuffix(nodeType, ".grants")
}

// ExtractChanges extracts the map of remote-vs-config changes from a deploy
// plan, and the resources whose remote permissions could not be read or with a
// change left unapplied.
func ExtractChanges(ctx context.Context, b *bundle.Bundle, plan *deployplan.Plan) (Changes, []SkippedChange, error) {
	changes := make(Changes)
	// Read first: a job's ACL names the owner that skipJobRunAs compares run_as to.
	remote, skipped := readRemotePermissions(ctx, b, plan)
	owners := jobOwners(ctx, plan, remote)

	for resourceKey, entry := range plan.Plan {
		// permissions and grants are emitted as their own plan keys
		// ("resources.<type>.<name>.permissions" / ".grants"; see splitResourcePath
		// in bundle/direct/bundle_plan.go). Their fields (e.g. object_id) are
		// server-populated with no source location, so they cannot be written back
		// as is; permissions are added below under their parent resource instead,
		// and grants are skipped.
		if isPermissionsOrGrantsSubResource(resourceKey) {
			continue
		}

		resourceChanges := make(ResourceChanges)
		job, _ := entry.RemoteState.(*dresources.JobRemote)
		gitSource := job != nil && job.GitSource != nil
		configOnlyFields := false

		if entry.Changes != nil {
			for path, changeDesc := range entry.Changes {
				change, err := convertPlanChange(resourceKey, path, changeDesc, owners[resourceKey], b.Config.Presets.NamePrefix, gitSource)
				if err != nil {
					return nil, nil, fmt.Errorf("failed to compute config change for path %s: %w", path, err)
				}
				if change != nil {
					err = keepRemoteZero(change, resourceKey, path, changeDesc, entry.RemoteState, gitSource)
					if err != nil {
						return nil, nil, fmt.Errorf("failed to compute config change for path %s: %w", path, err)
					}
					// Old is the deployed state here.
					change.remoteUnchanged = structdiff.IsEqual(changeDesc.Old, changeDesc.Remote)
					resourceChanges[path] = change
					configOnlyFields = configOnlyFields || change.dropsConfigOnlyFields
				}
			}
		}

		// Reported so the caller sees the sync as partial: the change stays out of the file
		// and the next deploy restores what the remote dropped.
		if configOnlyFields {
			skipped = append(skipped, SkippedChange{ResourceKey: resourceKey, Reason: SkipReasonConfigOnlyFields})
		}

		if len(resourceChanges) != 0 {
			changes[resourceKey] = resourceChanges
		}

		log.Debugf(ctx, "Resource %s has %d changes", resourceKey, len(resourceChanges))
	}

	if err := addPermissionsChanges(changes, b, plan, remote); err != nil {
		return nil, nil, err
	}

	slices.SortStableFunc(skipped, func(a, b SkippedChange) int { return strings.Compare(a.ResourceKey, b.ResourceKey) })
	return changes, skipped, nil
}

// keepRemoteZero turns a removal of a bool or number the remote sets to false or 0 into that
// value, for example max_concurrent_runs: 0 set in the UI. Removing the field instead would let
// the backend default come back on the next deploy. The change holds only the zero, which
// cannot tell set from unset, so the remote object decides: it returns the field only when the
// API did. A zero that is a pinned backend default, such as timeout_seconds: 0, means the same
// as no value, so it is still removed.
func keepRemoteZero(change *ConfigChangeDesc, resourceKey, path string, changeDesc *deployplan.ChangeDesc, remoteState any, gitSource bool) error {
	if change.Operation != OperationRemove || !isZeroScalar(changeDesc.Remote) {
		return nil
	}
	node, err := structpath.ParsePath(path)
	if err != nil {
		return err
	}
	// A path the remote object cannot resolve counts as left out.
	if value, _ := structaccess.Get(remoteState, node); value == nil {
		return nil
	}
	return keepZero(change, resourceKey, node, changeDesc.Remote, gitSource)
}

// isZeroScalar reports whether v is a bool or number set to false or 0.
func isZeroScalar(v any) bool {
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return value.IsZero()
	default:
		return false
	}
}

// keepZero turns the removal change at path into remote, a bool or number the remote sets to
// false or 0, unless that zero is a pinned backend default.
func keepZero(change *ConfigChangeDesc, resourceKey string, node *structpath.PathNode, remoteValue any, gitSource bool) error {
	remote := reflect.ValueOf(remoteValue)
	// Behind a pointer, normalizeValue keeps the zero and converts it as it does other values.
	ptr := reflect.New(remote.Type())
	ptr.Elem().Set(remote)
	value, err := normalizeValue(ptr.Interface())
	if err != nil {
		return err
	}
	resourceType := config.GetResourceTypeFromKey(resourceKey)
	for _, rc := range []*dresources.ResourceLifecycleConfig{
		dresources.GetResourceConfig(resourceType),
		dresources.GetGeneratedResourceConfig(resourceType),
		syncRules(resourceType, gitSource),
	} {
		if isPinnedDefault(rc, node, value) {
			return nil
		}
	}
	change.Operation = OperationReplace
	change.Value = value
	change.keptZero = true
	return nil
}

// presetOverridesZero reports whether a preset of the bundle's target replaces a false or 0 at
// fieldPath on deploy: max_concurrent_runs under jobs_max_concurrent_runs, as in development
// mode, and pipeline development under pipelines_development.
func presetOverridesZero(b *bundle.Bundle, resourceKey, fieldPath string) bool {
	presets := b.Config.Presets
	switch config.GetResourceTypeFromKey(resourceKey) {
	case "jobs":
		return fieldPath == "max_concurrent_runs" && presets.JobsMaxConcurrentRuns != 0
	case "pipelines":
		return fieldPath == "development" && config.IsExplicitlyEnabled(presets.PipelinesDevelopment)
	}
	return false
}

// convertPlanChange converts a plan change at path in resourceKey, returning nil when there is
// nothing to write back. owner is the principal the resource runs as by default, if it is a job,
// and gitSource reports whether that job has git_source.
func convertPlanChange(resourceKey, path string, changeDesc *deployplan.ChangeDesc, owner, namePrefix string, gitSource bool) (*ConfigChangeDesc, error) {
	fullPath := resourceKey + "." + path
	// Policy-gated additions go on to FilterClusterPolicyValues, which decides what to write
	// back: it keeps values inside arrays, for example, even when the policy supplies them.
	if !changeDesc.CallsBackend() && changeDesc.Reason != deployplan.ReasonRemoteAddition &&
		changeDesc.Reason != deployplan.ReasonSetByPolicy && !keepSkippedBackendDefault(fullPath, changeDesc) {
		return nil, nil
	}
	// Runs before applyLifecycle, which lets every whole run_as through.
	if skipJobRunAs(fullPath, changeDesc, owner) {
		return nil, nil
	}
	// The plan also reports each field that differs inside an object the config and the remote
	// both hold, so the object is left to those changes and the fields they do not touch stay as
	// the file writes them.
	if diffedByField(changeDesc.New, changeDesc.Remote) {
		return nil, nil
	}
	synced, err := applyLifecycle(resourceKey, path, changeDesc, gitSource)
	var elements []elementChange
	dropsConfigOnlyFields := errors.Is(err, errConfigOnlyFields)
	if dropsConfigOnlyFields {
		var aligned bool
		elements, aligned, err = alignElements(resourceKey, path, changeDesc, owner, namePrefix, gitSource)
		if err != nil {
			return nil, fmt.Errorf("failed to align list elements: %w", err)
		}
		if aligned && len(elements) == 0 {
			return nil, nil
		}
		if !aligned {
			synced = changeDesc
		}
		dropsConfigOnlyFields = !aligned
	}
	if err != nil {
		return nil, fmt.Errorf("failed to apply lifecycle rules: %w", err)
	}
	if synced == nil {
		return nil, nil
	}

	change, err := convertChangeDesc(fullPath, synced)
	if err != nil {
		return nil, err
	}
	if change.Operation == OperationSkip {
		return nil, nil
	}
	// The state snapshot holds real per-field values, so New != Old
	// means the local config diverged from the last deploy and this
	// change overwrites that pending edit.
	if !structdiff.IsEqual(changeDesc.Old, changeDesc.New) {
		change.LocalEdit = true
	}
	change.Value = stripNamePrefix(fullPath, change.Value, namePrefix)
	change.dropsConfigOnlyFields = dropsConfigOnlyFields || (elements == nil && unwritableAppEnv(resourceKey, path, change.Value))
	change.elements = elements
	return change, nil
}

// unwritableAppEnv reports whether value, the normalized value written at path in resourceKey,
// holds an app env var with neither value nor value_from, or renames one. The Apps API returns
// env vars with their name only, so one added in the UI would be written without them, which
// deploy rejects, and a renamed one would keep the value of the env var it replaces. The path is
// matched apart from the resource key, which can hold dots.
func unwritableAppEnv(resourceKey, path string, value any) bool {
	if !strings.HasPrefix(resourceKey, "resources.apps.") {
		return false
	}
	var env []any
	switch {
	case matchPattern("config.env[*].name", path):
		return true
	case matchPattern("config", path):
		appConfig, _ := value.(map[string]any)
		env, _ = appConfig["env"].([]any)
	case matchPattern("config.env", path):
		env, _ = value.([]any)
	case matchPattern("config.env[*]", path):
		env = []any{value}
	}
	for _, element := range env {
		if m, _ := element.(map[string]any); m["value"] == nil && m["value_from"] == nil {
			return true
		}
	}
	return false
}

// diffedByField reports whether config and remote are both set and the same struct, which the
// plan's diff compares field by field.
func diffedByField(config, remote any) bool {
	c, r := indirect(reflect.ValueOf(config)), indirect(reflect.ValueOf(remote))
	return c.IsValid() && r.IsValid() && c.Type() == r.Type() &&
		c.Kind() == reflect.Struct && !structdiff.IsOpaqueStruct(c.Type())
}

func indirect(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

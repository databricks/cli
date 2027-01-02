package dresources

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structdiff"
	"github.com/databricks/cli/libs/structs/structpath"
	"go.yaml.in/yaml/v4"
)

// FieldRule represents a field path with its reason for inclusion.
type FieldRule struct {
	Field  *structpath.PatternNode `yaml:"field"`
	Reason string                  `yaml:"reason"`
}

// MatchesFieldRuleBidirectional reports whether path is the field a rule names, a field
// inside it, or a parent of it: the last is how a whole-resource or whole-block path
// matches a per-field rule.
func MatchesFieldRuleBidirectional(path *structpath.PathNode, pattern *structpath.PatternNode) bool {
	if path.HasPatternPrefix(pattern) {
		return true
	}
	if path.Len() < pattern.Len() {
		return path.HasPatternPrefix(pattern.Prefix(path.Len()))
	}
	return false
}

// TouchesSensitiveField reports whether path is a field the sensitive rules name, a field
// inside one, or holds one: a path that is a parent of a named field matches too.
func TouchesSensitiveField(rules []FieldRule, path *structpath.PathNode) bool {
	for _, rule := range rules {
		if MatchesFieldRuleBidirectional(path, rule.Field) {
			return true
		}
	}
	return false
}

// BackendDefaultRule represents a field that may be set by the backend as a default.
// When old and new are nil but remote is set, and the field matches, the change is skipped.
// If Values is non-empty, the remote value must match one of the allowed values. If WhenSet is
// set, the rule applies only while that path, from the same root as Field, is set and non-zero
// in the remote, such as the single-node settings, which the backend adds only to a cluster
// that reads back with is_single_node.
type BackendDefaultRule struct {
	Field   *structpath.PatternNode `yaml:"field"`
	Values  []json.RawMessage       `yaml:"values,omitempty"`
	WhenSet *structpath.PathNode    `yaml:"when_set,omitempty"`
}

// UnmarshalYAML implements custom YAML unmarshaling for BackendDefaultRule.
// Values are parsed from native YAML types and stored as JSON bytes.
func (b *BackendDefaultRule) UnmarshalYAML(unmarshal func(any) error) error {
	type helper struct {
		Field   *structpath.PatternNode `yaml:"field"`
		Values  []any                   `yaml:"values,omitempty"`
		WhenSet *structpath.PathNode    `yaml:"when_set,omitempty"`
	}
	var h helper
	if err := unmarshal(&h); err != nil {
		return err
	}
	b.Field = h.Field
	b.WhenSet = h.WhenSet
	for _, v := range h.Values {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b.Values = append(b.Values, json.RawMessage(raw))
	}
	return nil
}

// ProvidedIDRules returns the provided ID fields, the parent ID fields among them.
func (c *ResourceLifecycleConfig) ProvidedIDRules() []FieldRule {
	return append(slices.Clone(c.ProvidedIDFields), c.ParentIDFields...)
}

// IsBackendDefault reports whether remote, the remote value at path, matches any of
// the backend-default rules (and the rule's allowed values, if specified). remoteState is the
// resource as the remote reads back, for the rules' WhenSet; nil when unknown, which makes no
// value a backend default under a gated rule.
func (c *ResourceLifecycleConfig) IsBackendDefault(path *structpath.PathNode, remote, remoteState any) bool {
	return isBackendDefault(c.BackendDefaults, path, remote, remoteState)
}

// isBackendDefault matches remote at path against rules, whose fields and gates are relative to
// root, the remote object they apply to.
func isBackendDefault(rules []BackendDefaultRule, path *structpath.PathNode, remote, root any) bool {
	for _, rule := range rules {
		if !path.HasPatternPrefix(rule.Field) {
			continue
		}
		if rule.WhenSet != nil && !isSetIn(root, rule.WhenSet) {
			continue
		}
		if len(rule.Values) == 0 {
			return true
		}
		if matchesAllowedValue(remote, rule.Values) {
			return true
		}
	}
	return false
}

// matchesAllowedValue checks if the remote value matches one of the allowed JSON values.
// Each json.RawMessage is unmarshaled into the same type as remote for comparison.
func matchesAllowedValue(remote any, values []json.RawMessage) bool {
	remoteType := reflect.TypeOf(remote)
	for _, raw := range values {
		candidate := reflect.New(remoteType).Interface()
		if err := json.Unmarshal(raw, candidate); err != nil {
			continue
		}
		if structdiff.IsEqual(remote, reflect.ValueOf(candidate).Elem().Interface()) {
			return true
		}
	}
	return false
}

// RemoteAdditionRule marks a sub-object whose contents the backend co-owns whenever the
// object's WhenSet field is set. Inside such an object, a field the config never declared
// coming back set from the remote is an addition by the backend, not drift.
//
// When WhenSet is a cluster spec's policy_id, the planner checks such a field against the
// policy: against the definition this deploy leaves on a bundle policy, including one this
// deploy creates, and against the workspace's copy of any other. It is skipped as
// set_by_policy when the policy, the resource's backend_defaults or the rule's own
// BackendDefaults supply every value in it, and reported as an update otherwise, such as a
// value a removed policy element left behind. It stays remote_addition, unchecked, when the
// policy cannot be read, or the field is libraries, which a policy lists outside its
// definition.
//
// Field is a prefix pattern selecting the object (omitted = the resource root); WhenSet is a
// path within that object, relative to it, whose value gates the rule. BackendDefaults holds
// the values the backend adds to the object only while WhenSet is set, with fields relative
// to the object; only a policy_id gate reads them. A BackendDefaults rule's own WhenSet is
// relative to the object too and read from the remote object, such as the single-node
// settings, which the backend adds only to a cluster spec that reads back with is_single_node.
type RemoteAdditionRule struct {
	Field           *structpath.PatternNode `yaml:"field"`
	WhenSet         *structpath.PathNode    `yaml:"when_set"`
	BackendDefaults []BackendDefaultRule    `yaml:"backend_defaults,omitempty"`
}

// IsBackendDefault reports whether remote, the remote value at relPath within the object, is
// one of the rule's BackendDefaults. remoteObject is the object as the remote reads back, for
// their WhenSet; nil when unknown, which makes no value a backend default under a gated rule.
func (r RemoteAdditionRule) IsBackendDefault(relPath *structpath.PathNode, remote, remoteObject any) bool {
	return isBackendDefault(r.BackendDefaults, relPath, remote, remoteObject)
}

// isSetIn reports whether path holds a non-zero value in root. An explicit false is zero, so
// a cluster that reads back is_single_node: false is not single node.
func isSetIn(root any, path *structpath.PathNode) bool {
	value, err := structaccess.Get(root, path)
	return err == nil && value != nil && !reflect.ValueOf(value).IsZero()
}

// ResourceLifecycleConfig defines lifecycle behavior for a resource type.
type ResourceLifecycleConfig struct {
	// RequireEtag protects unacknowledged remote edits and requires DoReadEtag,
	// persisted deployment etags, and conditional updates using the planned etag.
	RequireEtag bool `yaml:"require_etag,omitempty"`

	// ImportOnPlan adopts existing update-only resources on the first deployment using
	// IDFromState. Requires DoUpdate and forbids DoDelete and InternalIDField.
	ImportOnPlan bool `yaml:"import_on_plan,omitempty"`

	// SettleTimeout bounds how long the framework waits for the resource to leave a pending or
	// deleting Status, in place of the framework's default. Set from how long the backend is known
	// to take, so a resource stuck there fails its deploy sooner.
	SettleTimeout time.Duration `yaml:"settle_timeout,omitempty"`

	// IgnoreRemoteChanges: field patterns where remote changes are ignored (output-only, policy-set).
	IgnoreRemoteChanges []FieldRule `yaml:"ignore_remote_changes,omitempty"`

	// IgnoreLocalChanges: field patterns where local changes are ignored (can't be updated via API).
	IgnoreLocalChanges []FieldRule `yaml:"ignore_local_changes,omitempty"`

	// InternalIDField: the state field holding the backend's own ID for the resource, which a rename
	// keeps (a volume's volume_id). Config never sets it: the framework records it from the remote
	// state on every save and skips its changes in the plan. When the resource is missing from its
	// recorded ID, the plan looks for it at the ID IDFromState gives it and takes what it finds only
	// if this field matches. That lookup needs IDFromState and DoUpdateWithID; a resource whose ID
	// never changes (a postgres project) has neither: the field is only recorded, and refreshed when
	// the remote one differs (see staleInternalID).
	// It also counts as a stable output (StableOutputFields) without being listed there.
	InternalIDField string `yaml:"internal_id_field,omitempty"`

	// NameField: the state field holding the resource's name, which the bundle chooses and the API
	// keeps unique (an app's name). The name is the ID, or with parent_id_fields composes it, as a
	// schema's catalog_name.name does through IDFromState. It must be the one field in
	// provided_id_fields or updatable_id_fields. When a create is rejected because the name is taken, the
	// framework reads the resource there, and if its Status says it is being deleted, waits for it
	// to be gone and creates it again. A create that fails uncertainly is recovered by reading the
	// resource there too (see CreateTimeField).
	NameField string `yaml:"name_field,omitempty"`

	// CreateTimeField: the remote field holding when the resource was created, an int64 in Unix
	// milliseconds, an *sdktime.Time or an RFC 3339 string. Requires NameField. A create that fails
	// uncertainly may have created the resource: the framework reads it by name and binds it, then
	// updates it to the config, if this deployment created it, that is, no earlier than the first
	// create request (see Adapter.CheckCreated). Otherwise the create's error is returned.
	CreateTimeField string `yaml:"create_time_field,omitempty"`

	// CreatorField: the remote field holding the user name or application id that created the
	// resource, a string. Requires CreateTimeField. Recovery also requires it to be the deploying
	// identity.
	CreatorField string `yaml:"creator_field,omitempty"`

	// RecreateOnChanges: field patterns that trigger delete + create when changed.
	RecreateOnChanges []FieldRule `yaml:"recreate_on_changes,omitempty"`

	// ProvidedIDFields: field patterns that compose the resource's ID — its name,
	// as opposed to a server-generated id. DoRead fetches by the ID recorded in
	// state (the value the backend returned, e.g. a lowercased full_name), not by
	// these config fields directly. So a remote-only difference on them can only be
	// the backend normalizing what we sent: the resource was found at its ID, and a
	// real out-of-band rename would change the ID and 404 (handled as resource-gone).
	// A local change recreates (delete + create). ParentIDFields are provided ID fields
	// too; read both through ProvidedIDRules.
	ProvidedIDFields []FieldRule `yaml:"provided_id_fields,omitempty"`

	// UpdatableIDFields: like ProvidedIDFields these compose the resource's
	// name-based ID, but the backend supports renaming in place. A local change
	// is applied with DoUpdateWithID (a rename; the ID changes) instead of delete + create. A
	// remote-only difference is still skipped (see classifyIDField) — DoRead found
	// the resource by its recorded ID, so it can only be backend normalization.
	UpdatableIDFields []FieldRule `yaml:"updatable_id_fields,omitempty"`

	// ParentIDFields: the ID fields that name the resource's parent (a volume's catalog_name and
	// schema_name). They are provided ID fields too, so they are not listed again under
	// provided_id_fields (see ProvidedIDRules). The backend moves the resource along with a
	// renamed parent, so a change to one of these that only follows the parent's rename re-keys
	// the resource instead of recreating it at its old ID (see followsParentRename and
	// addParentMoves). Any other field, such as a name that references the parent's name, is the
	// resource's own and never follows it. Requires IDFromState.
	ParentIDFields []FieldRule `yaml:"parent_id_fields,omitempty"`

	// NormalizeSlash: string field patterns the UC API strips trailing slashes from.
	// A change is skipped when local and remote differ only by trailing slashes.
	NormalizeSlash []FieldRule `yaml:"normalize_slash,omitempty"`

	// NormalizeCase: string field patterns the backend stores in a canonical case
	// (e.g. upper-case enums like a pipeline's channel/edition). A change is skipped
	// when local and remote differ only by case.
	NormalizeCase []FieldRule `yaml:"normalize_case,omitempty"`

	// IgnoreRemoteAdditions: objects whose fields the backend may add to when a gate field
	// is set. A field that is absent from both old and new state but present in the remote
	// is skipped (for a policy_id gate, only if the policy supplies it; see
	// RemoteAdditionRule); a disagreement between config and remote is still an update.
	IgnoreRemoteAdditions []RemoteAdditionRule `yaml:"ignore_remote_additions,omitempty"`

	// BackendDefaults: fields where the backend may set defaults.
	// When old and new are nil but remote is set, and the remote value matches allowed values (if specified), the change is skipped.
	BackendDefaults []BackendDefaultRule `yaml:"backend_defaults,omitempty"`

	// StableOutputFields: output-only fields the backend assigns at creation and
	// never changes on update — typically an AIP resource name derived from the
	// immutable ID (e.g. a postgres project's "name" = "projects/{project_id}").
	// The backend owns the value, so it is validated against RemoteType (from
	// which the resolver reads it); the field may or may not also appear in
	// StateType.
	//
	// A cross-resource reference to such a field (${resources.X.name}) resolves
	// from the remote cache during a keeps-ID update instead of being delayed
	// until after apply. Without this, a dependent that treats the reference as
	// part of its own immutable identity (a hierarchical parent/branch name)
	// recreates spuriously on every in-place update of the target. The same
	// applies to a backend-assigned ID that permissions use as their object_id
	// (permissionIDFields): delaying it plans a no-op permissions update. See
	// LookupReferencePreDeploy.
	//
	// This category only gates reference resolution; it never classifies a change,
	// so the FieldRule Reason is unused (it would never surface in a plan) and is
	// left unset in the YAML.
	StableOutputFields []FieldRule `yaml:"stable_output_fields,omitempty"`

	// HashedFields: field paths persisted to state as a content hash
	// ("sha256:<hex>") instead of the raw value. This is only valid
	// for large, equality-only fields that are never read back from state
	// (e.g. serialized dashboards).
	HashedFields []string `yaml:"hashed_fields,omitempty"`

	// SensitiveFields: fields that are sensitive and should not be logged.
	SensitiveFields []FieldRule `yaml:"sensitive_fields,omitempty"`
}

// Config is the root configuration structure for resource lifecycle behavior.
type Config struct {
	Resources map[string]ResourceLifecycleConfig `yaml:"resources"`
}

// One file per resource type under configs/: <resource_type>.yml holds the
// hand-written rules and <resource_type>.generated.yml the ones derived from the
// OpenAPI spec. A resource type without rules has no file. The file name is the
// resource type, so each file holds the rules directly with no enclosing keys.
// A file named after a sub-resource (grants.yml) applies to that sub-resource of
// every parent (catalogs.grants, schemas.grants, ...) that has no file of its own.
//
//go:embed configs/*.yml
var configFS embed.FS

const (
	configDir = "configs"
	ymlSuffix = ".yml"

	// generatedSuffix marks a generated file once ymlSuffix is trimmed.
	generatedSuffix = ".generated"
)

var empty = ResourceLifecycleConfig{
	RequireEtag:           false,
	ImportOnPlan:          false,
	SettleTimeout:         0,
	IgnoreRemoteChanges:   nil,
	IgnoreLocalChanges:    nil,
	InternalIDField:       "",
	NameField:             "",
	CreateTimeField:       "",
	CreatorField:          "",
	RecreateOnChanges:     nil,
	ProvidedIDFields:      nil,
	UpdatableIDFields:     nil,
	ParentIDFields:        nil,
	NormalizeSlash:        nil,
	NormalizeCase:         nil,
	IgnoreRemoteAdditions: nil,
	BackendDefaults:       nil,
	StableOutputFields:    nil,
	HashedFields:          nil,
	SensitiveFields:       nil,
}

// loadConfigs parses every embedded YAML file into the hand-written or the generated
// config, keyed by the resource type the file is named after.
var loadConfigs = sync.OnceValues(func() (*Config, *Config) {
	handWritten := &Config{Resources: map[string]ResourceLifecycleConfig{}}
	generated := &Config{Resources: map[string]ResourceLifecycleConfig{}}

	names, err := fs.Glob(configFS, configDir+"/*"+ymlSuffix)
	if err != nil {
		panic(err)
	}

	for _, name := range names {
		dst, resourceType := handWritten, strings.TrimSuffix(path.Base(name), ymlSuffix)
		if trimmed, ok := strings.CutSuffix(resourceType, generatedSuffix); ok {
			dst, resourceType = generated, trimmed
		}

		data, err := configFS.ReadFile(name)
		if err != nil {
			panic(err)
		}

		var rc ResourceLifecycleConfig
		if err := yaml.Unmarshal(data, &rc); err != nil {
			panic(fmt.Errorf("%s: %w", name, err))
		}

		_, isResourceType := SupportedResources[resourceType]
		for _, rt := range configResourceTypes(resourceType) {
			// A resource type's own file replaces the shared one, whichever is read first.
			if _, ok := dst.Resources[rt]; ok && !isResourceType {
				continue
			}
			dst.Resources[rt] = rc
		}
	}

	return handWritten, generated
})

// configResourceTypes returns the resource types a config file named name applies to: the
// resource type itself, or for a sub-resource name like "grants" every "<parent>.grants".
func configResourceTypes(name string) []string {
	if _, ok := SupportedResources[name]; ok {
		return []string{name}
	}
	var result []string
	for resourceType := range SupportedResources {
		if strings.HasSuffix(resourceType, "."+name) {
			result = append(result, resourceType)
		}
	}
	return result
}

// MustLoadConfig returns the configuration parsed from the configs/<resource_type>.yml files.
func MustLoadConfig() *Config {
	handWritten, _ := loadConfigs()
	return handWritten
}

// MustLoadGeneratedConfig returns the configuration parsed from the
// configs/<resource_type>.generated.yml files.
func MustLoadGeneratedConfig() *Config {
	_, generated := loadConfigs()
	return generated
}

// GetResourceConfig returns the lifecycle config for a given resource type.
// Returns nil if the resource type has no configuration.
func GetResourceConfig(resourceType string) *ResourceLifecycleConfig {
	cfg := MustLoadConfig()
	if rc, ok := cfg.Resources[resourceType]; ok {
		return &rc
	}
	return &empty
}

// GetGeneratedResourceConfig returns the generated lifecycle config for a given resource type.
// Returns nil if the resource type has no configuration.
func GetGeneratedResourceConfig(resourceType string) *ResourceLifecycleConfig {
	cfg := MustLoadGeneratedConfig()
	if rc, ok := cfg.Resources[resourceType]; ok {
		return &rc
	}
	return &empty
}

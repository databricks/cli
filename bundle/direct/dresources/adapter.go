package dresources

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/calladapt"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
)

type (
	Changes    = deployplan.Changes
	ChangeDesc = deployplan.ChangeDesc
	PlanEntry  = deployplan.PlanEntry
)

// IResource describes core methods for the resource implementation.
// The resources don't actually implement this interface, but implement the same methods with signatures with concrete types.
// The resources need to have all of the methods on IResource that are not marked [Optional].
type IResource interface {
	// New returns a new implementation instance for a given resource.
	// Note, this is a class method, it will be called with nil receiver.
	// The return value must be a pointer to a specific instance of the resource implementation, e.g. *ResourceJob.
	// Single instance is reused across all instances, so it must not store any resource-specific state.
	New(client *databricks.WorkspaceClient) any

	// [Optional] Configure passes the resource type this instance is registered under in SupportedResources
	// (e.g. "jobs.permissions"). One instance is created per resource type, so type-level lookups belong here
	// rather than in per-node methods, and an unsupported type fails at init instead of at plan time.
	// Example: func (r *ResourcePermissions) Configure(resourceType string) error
	Configure(resourceType string) error

	// [Optional] PrepareInputConfig converts the bundle config for a node into the value passed to PrepareState,
	// plus references that complete it but have no source in the config. References the config does have are
	// found by their config path, which must also be valid in the state type; an adapter that moves a config
	// field to another state path must return the references in it too. resourceKey is the full node,
	// e.g. "resources.jobs.foo.permissions". Sub-resources use it to reference their parent's id.
	// Resources that don't implement it receive their config unchanged and contribute no references.
	// Like the other resource methods, inputConfig is never nil, so it may be declared as a concrete
	// pointer and dereferenced: nodes are discovered from the config tree, so the key always exists.
	// Example: func (r *ResourceGrants) PrepareInputConfig(inputConfig *[]catalog.PrivilegeAssignment, resourceKey string) (*structvar.StructVar, error)
	PrepareInputConfig(inputConfig any, resourceKey string) (*structvar.StructVar, error)

	// PrepareState converts resource's config as defined by bundle schema to the concrete type used by create/update and persisted in the state.
	// Example: func (*ResourceJob) PrepareState(input *resources.Job) *jobs.JobSettings
	PrepareState(input any) any

	// [Required if type(remoteState) != type(state)] RemapState adapts remote state to local state type.
	// The adapted remote state will then be compared with newState to detect remote drift.
	// Adaptation is not necessary (but possible) if types already match.
	// Example: func (*ResourceJob) RemapState(jobs *jobs.Job) *jobs.JobSettings
	RemapState(input any) any

	// DoRead reads and returns remote state from the backend. The return type defines schema for remote field resolution.
	// Example: func (r *ResourceJob) DoRead(ctx context.Context, id string) (*jobs.Job, error)
	DoRead(ctx context.Context, id string) (remoteState any, e error)

	// [Required for require_etag] DoReadEtag reads the current nonempty etag without
	// fetching unrelated state needed only by planning, such as published content.
	DoReadEtag(ctx context.Context, id string) (string, error)

	// [Optional] DoDelete deletes the resource. The state argument is the last-persisted
	// state for the resource; resources that don't need it should accept it as
	// _ to satisfy the interface.
	// Omitting DoDelete declares that deleting the resource has no backend effect
	// (e.g. grants, permissions): the engine then treats a planned Delete as a
	// state-only cleanup (see PlanEntry.StateOnly) — it skips the remote read at
	// plan time, issues no delete call at apply, and omits the resource from
	// textual plan output and destructive-action prompts.
	// Example: func (r *ResourceJob) DoDelete(ctx context.Context, id string, _ *jobs.JobSettings) error
	DoDelete(ctx context.Context, id string, state any) error

	// [Optional] OverrideChangeDesc can implement custom logic to update a given ChangeDesc; it is run last after built-in classifiers and field triggers.
	// remoteState is nil when the resource is in state but missing remotely; the plan then creates it.
	OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, changedesc *ChangeDesc, remoteState any) error

	// DoCreate creates a new resource from the newState. Returns id of the resource and optionally remote state.
	// If remote state is available as part of the operation, return it; otherwise return nil.
	// Example: func (r *ResourceVolume) DoCreate(ctx context.Context, newState *VolumeState) (string, *catalog.VolumeInfo, error)
	DoCreate(ctx context.Context, newState any) (id string, remoteState any, e error)

	// [Optional] IsEmptyState reports that newState describes no resource at all: the planner
	// omits the node instead of planning a create, and apply drops the state entry instead of
	// persisting one, so plan and apply converge on "this node does not exist".
	// Example: func (*ResourceGrants) IsEmptyState(state *GrantsState) bool
	IsEmptyState(newState any) bool

	// [Optional] DoUpdate updates the resource. ID must not change as a result of this operation. Returns optionally remote state.
	// If remote state is available as part of the operation, return it; otherwise return nil.
	// Example: func (r *ResourceSchema) DoUpdate(ctx context.Context, id string, newState *SchemaState, entry *PlanEntry) (*catalog.SchemaInfo, error)
	DoUpdate(ctx context.Context, id string, newState any, entry *PlanEntry) (remoteState any, e error)

	// [Optional] DoUpdateWithID performs an update that may result in resource having a new ID. Returns new id and optionally remote state.
	// Example: func (r *ResourceCatalog) DoUpdateWithID(ctx context.Context, id string, newState *catalog.CreateCatalog, entry *PlanEntry) (string, *catalog.CatalogInfo, error)
	DoUpdateWithID(ctx context.Context, id string, newState any, entry *PlanEntry) (newID string, remoteState any, e error)

	// [Optional] StateWithoutApply returns the state to record for a resource that is recorded without being
	// deployed: bind takes over an existing resource, and migrate takes over a terraform deployment. That state
	// comes from the config, so it claims the config is applied. Leave out the fields the plan cannot check
	// against the remote (absent from RemoteType) when the CLI may not have applied them, so the next plan applies them.
	// Example: func (*ResourceApp) StateWithoutApply(state *AppState) *AppState
	StateWithoutApply(newState any) any

	// [Optional] WaitAfterDelete waits for the resource to be fully removed after DoDelete returns.
	// Useful for backends with asynchronous deletion: a follow-up create on the same name (recreate path)
	// would otherwise race with the in-progress teardown. State is dropped before this is called, so a
	// timeout here leaves the bundle consistent (resource was requested deleted, retry on next plan).
	WaitAfterDelete(ctx context.Context, id string) error

	// [Optional] KeyedSlices returns a map from path patterns to KeyFunc for comparing slices by key instead of by index.
	// Example: func (*ResourcePermissions) KeyedSlices(state *PermissionsState) map[string]any
	KeyedSlices() map[string]any

	// [Optional] Status classifies the remote state DoRead returned (see ResourceStatus). The plan
	// calls it, so it must not write. The error is non-nil exactly for StatusFailed and says why.
	// After a create or update, the framework reads the resource until it is no longer
	// StatusPending.
	// Example: func (r *ResourceJobRun) Status(ctx context.Context, remote *JobRunRemote) (ResourceStatus, error)
	Status(ctx context.Context, remoteState any) (ResourceStatus, error)

	// [Optional] IDFromState returns the ID the state gives the resource, for resource types whose ID
	// is built from their own fields (a UC full name). With it, an update that changes the ID only to
	// follow a parent's rename is applied without calling DoUpdateWithID (see PlanEntry.StateOnly).
	// Example: func (*ResourceVolume) IDFromState(state *VolumeState) string
	IDFromState(state any) string

	// [Optional] KeepsRemoteFieldOnUpdate reports whether an in-place update to newState leaves the
	// remote-only field at path as remoteState has it, though the field is not a stable output: its
	// value follows inputs the update may change. A reference to the field then resolves from
	// remoteState at plan time instead of after the update. managesPermissions says the plan has a
	// permissions node for the resource, whatever its action: that node may not be planned yet, and
	// the permissions it sets may change the owner. Return false when unsure: a true that does not
	// hold leaves dependents with a stale value. Only a scalar field may be kept: the deploy checks it
	// against a saved plan's value by its JSON encoding (see PlanEntry.KeptRemote).
	// Example: func (*ResourceJob) KeepsRemoteFieldOnUpdate(path *structpath.PathNode, newState *jobs.JobSettings, remoteState *JobRemote, managesPermissions bool) bool
	KeepsRemoteFieldOnUpdate(path *structpath.PathNode, newState, remoteState any, managesPermissions bool) bool
}

// Adapter wraps resource implementation, validates signatures and type consistency across methods
// and provides a unified interface. Every BoundCaller field must be listed in callers.
type Adapter struct {
	// Required:
	prepareState *calladapt.BoundCaller
	remapState   *calladapt.BoundCaller
	doRefresh    *calladapt.BoundCaller
	doCreate     *calladapt.BoundCaller

	// Optional:
	doReadEtag         *calladapt.BoundCaller
	doDelete           *calladapt.BoundCaller
	prepareInputConfig *calladapt.BoundCaller
	isEmptyState       *calladapt.BoundCaller
	doUpdate           *calladapt.BoundCaller
	doUpdateWithID     *calladapt.BoundCaller
	stateWithoutApply  *calladapt.BoundCaller
	waitAfterDelete    *calladapt.BoundCaller
	overrideChangeDesc *calladapt.BoundCaller
	status             *calladapt.BoundCaller
	idFromState        *calladapt.BoundCaller
	keepsRemoteField   *calladapt.BoundCaller
	keyedSlicesCall    *calladapt.BoundCaller

	resourceConfig          *ResourceLifecycleConfig
	generatedResourceConfig *ResourceLifecycleConfig
	keyedSlices             map[string]any

	// internalIDPath is InternalIDField, parsed; nil for a resource type without one.
	internalIDPath *structpath.PathNode

	// namePath is NameField, parsed; nil for a resource type without one.
	namePath *structpath.PathNode

	// createTimePath is CreateTimeField, parsed; nil for a resource type without one.
	createTimePath *structpath.PathNode
	// creatorPath is CreatorField, parsed; nil for a resource type without one.
	creatorPath *structpath.PathNode
}

// NewAdapter returns an adapter for resourceType backed by an implementation created with client.
// Everything derived from the implementation's type is computed once per process and shared; only
// New, Configure, KeyedSlices and the receiver binding run per call.
func NewAdapter(typedNil any, resourceType string, client *databricks.WorkspaceClient) (*Adapter, error) {
	newCall, err := getNewCall(typedNil)
	if err != nil {
		return nil, err
	}
	// Callers may pass a configured instance rather than a typed nil, and New may return it.
	outs, err := rebind(newCall, reflect.ValueOf(typedNil)).Call(client)
	if err != nil {
		return nil, err
	}
	if len(outs) != 1 {
		return nil, fmt.Errorf("internal error: New returned %d values, expected 1", len(outs))
	}
	impl := outs[0]
	receiver := reflect.ValueOf(impl)

	t := getAdapterTemplate(reflect.TypeOf(impl), resourceType)
	if t.configureErr != nil {
		return nil, t.configureErr
	}
	if t.configure != nil {
		_, err = rebind(t.configure, receiver).Call(resourceType)
		if err != nil {
			return nil, err
		}
	}

	if t.err != nil {
		return nil, t.err
	}
	adapter := t.adapter.bind(receiver)
	if adapter.keyedSlicesCall != nil {
		adapter.keyedSlices, err = loadKeyedSlices(adapter.keyedSlicesCall)
		if err != nil {
			return nil, err
		}
	}
	return adapter, nil
}

type newCallResult struct {
	call *calladapt.BoundCaller
	err  error
}

// newCalls maps the type of NewAdapter's typedNil to its *newCallResult. The cached caller has a
// typed nil receiver and must be rebound before use.
var newCalls sync.Map

func getNewCall(typedNil any) (*calladapt.BoundCaller, error) {
	key := reflect.TypeOf(typedNil)
	r, ok := newCalls.Load(key)
	if !ok {
		// Prepared on a typed nil so the cache doesn't keep the caller's instance alive.
		var receiver any
		if key != nil {
			receiver = reflect.Zero(key).Interface()
		}
		call, err := prepareCallRequired(receiver, "New")
		r, _ = newCalls.LoadOrStore(key, &newCallResult{call: call, err: err})
	}
	result := r.(*newCallResult)
	return result.call, result.err
}

type adapterTemplateKey struct {
	implType     reflect.Type
	resourceType string
}

// adapterTemplate holds what NewAdapter derives from the implementation type and resourceType.
// Its callers have a typed nil receiver and must be rebound before use. Errors are kept per
// stage so NewAdapter reports Configure errors before method and type errors, as when it computed
// everything per call. KeyedSlices errors now come after those.
type adapterTemplate struct {
	configure    *calladapt.BoundCaller
	configureErr error
	adapter      *Adapter
	err          error
}

// adapterTemplates maps adapterTemplateKey to *adapterTemplate. Building a template is
// deterministic, so when two goroutines build the same one at once, keeping either is fine.
var adapterTemplates sync.Map

func getAdapterTemplate(implType reflect.Type, resourceType string) *adapterTemplate {
	key := adapterTemplateKey{implType: implType, resourceType: resourceType}
	t, ok := adapterTemplates.Load(key)
	if !ok {
		t, _ = adapterTemplates.LoadOrStore(key, buildAdapterTemplate(implType, resourceType))
	}
	return t.(*adapterTemplate)
}

func buildAdapterTemplate(implType reflect.Type, resourceType string) *adapterTemplate {
	// Method lookup and validation only need the implementation's type, so a typed nil stands in
	// for it. This keeps the template from holding on to a client. A New that returns an
	// untyped nil leaves implNil nil, and PrepareCall reports it.
	var implNil any
	if implType != nil {
		implNil = reflect.Zero(implType).Interface()
	}

	configure, err := calladapt.PrepareCall(implNil, reflect.TypeFor[IResource](), "Configure")
	if err != nil {
		return &adapterTemplate{configure: nil, configureErr: err, adapter: nil, err: nil}
	}

	adapter := &Adapter{
		prepareState:            nil,
		remapState:              nil,
		doRefresh:               nil,
		doReadEtag:              nil,
		doDelete:                nil,
		doCreate:                nil,
		prepareInputConfig:      nil,
		isEmptyState:            nil,
		doUpdate:                nil,
		doUpdateWithID:          nil,
		stateWithoutApply:       nil,
		waitAfterDelete:         nil,
		overrideChangeDesc:      nil,
		status:                  nil,
		idFromState:             nil,
		keepsRemoteField:        nil,
		keyedSlicesCall:         nil,
		internalIDPath:          nil,
		namePath:                nil,
		createTimePath:          nil,
		creatorPath:             nil,
		resourceConfig:          GetResourceConfig(resourceType),
		generatedResourceConfig: GetGeneratedResourceConfig(resourceType),
		keyedSlices:             nil,
	}
	err = adapter.initMethods(implNil)
	if err == nil {
		err = adapter.validate()
	}
	if err != nil {
		adapter = nil
	}
	return &adapterTemplate{configure: configure, configureErr: nil, adapter: adapter, err: err}
}

// bind returns a copy of the template adapter whose callers use receiver. The rest (types,
// parsed paths, lifecycle configs) is read-only and shared between copies.
func (a *Adapter) bind(receiver reflect.Value) *Adapter {
	bound := *a
	for _, c := range bound.callers() {
		if *c != nil {
			*c = rebind(*c, receiver)
		}
	}
	return &bound
}

func rebind(c *calladapt.BoundCaller, receiver reflect.Value) *calladapt.BoundCaller {
	bound := *c
	bound.Receiver = receiver
	return &bound
}

// callers lists every BoundCaller field so bind can rebind them all;
// TestAdapterBindsAllCallers fails if one is missing.
func (a *Adapter) callers() [17]**calladapt.BoundCaller {
	return [...]**calladapt.BoundCaller{
		&a.prepareState,
		&a.remapState,
		&a.doRefresh,
		&a.doCreate,
		&a.doReadEtag,
		&a.doDelete,
		&a.prepareInputConfig,
		&a.isEmptyState,
		&a.doUpdate,
		&a.doUpdateWithID,
		&a.stateWithoutApply,
		&a.waitAfterDelete,
		&a.overrideChangeDesc,
		&a.status,
		&a.idFromState,
		&a.keepsRemoteField,
		&a.keyedSlicesCall,
	}
}

// loadKeyedSlices validates and calls KeyedSlices method, returning the resulting map.
func loadKeyedSlices(call *calladapt.BoundCaller) (map[string]any, error) {
	outs, err := call.Call()
	if err != nil {
		return nil, fmt.Errorf("failed to call KeyedSlices: %w", err)
	}
	result := outs[0].(map[string]any)
	return result, nil
}

func (a *Adapter) initMethods(resource any) error {
	err := calladapt.EnsureNoExtraMethods(resource, reflect.TypeFor[IResource]())
	if err != nil {
		return err
	}
	a.prepareState, err = prepareCallRequired(resource, "PrepareState")
	if err != nil {
		return err
	}

	// RemapState is optional when remote type already matches state type.
	a.remapState, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "RemapState")
	if err != nil {
		return err
	}

	a.doRefresh, err = prepareCallRequired(resource, "DoRead")
	if err != nil {
		return err
	}
	if a.resourceConfig.RequireEtag {
		a.doReadEtag, err = prepareCallRequired(resource, "DoReadEtag")
		if err != nil {
			return fmt.Errorf("require_etag: %w", err)
		}
	}

	a.doCreate, err = prepareCallRequired(resource, "DoCreate")
	if err != nil {
		return err
	}

	// Optional methods with varying signatures:

	// DoDelete is optional: a resource that omits it declares that deleting it has
	// no backend effect, and the engine handles the Delete as a state-only cleanup.
	a.doDelete, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "DoDelete")
	if err != nil {
		return err
	}

	a.prepareInputConfig, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "PrepareInputConfig")
	if err != nil {
		return err
	}

	a.isEmptyState, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "IsEmptyState")
	if err != nil {
		return err
	}

	a.doUpdate, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "DoUpdate")
	if err != nil {
		return err
	}

	a.doUpdateWithID, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "DoUpdateWithID")
	if err != nil {
		return err
	}

	a.stateWithoutApply, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "StateWithoutApply")
	if err != nil {
		return err
	}

	a.waitAfterDelete, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "WaitAfterDelete")
	if err != nil {
		return err
	}

	a.overrideChangeDesc, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "OverrideChangeDesc")
	if err != nil {
		return err
	}

	a.status, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "Status")
	if err != nil {
		return err
	}

	a.idFromState, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "IDFromState")
	if err != nil {
		return err
	}

	a.keepsRemoteField, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "KeepsRemoteFieldOnUpdate")
	if err != nil {
		return err
	}

	// Called per instance in NewAdapter, after Configure.
	a.keyedSlicesCall, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "KeyedSlices")
	if err != nil {
		return err
	}

	return nil
}

// validateTypes validates type matches for variadic triples of (name, actual, expected).
func validateTypes(triples ...any) error {
	if len(triples)%3 != 0 {
		return errors.New("validateTypes requires arguments in triples of (name, actual, expected)")
	}

	for i := 0; i < len(triples); i += 3 {
		name := triples[i].(string)
		actual := triples[i+1].(reflect.Type)
		expected := triples[i+2].(reflect.Type)

		if actual != expected {
			return fmt.Errorf("%s type mismatch: expected %v, got %v", name, expected, actual)
		}
	}
	return nil
}

func (a *Adapter) validate() error {
	stateType := a.StateType()
	err := validatePointerToStruct(stateType, "state type")
	if err != nil {
		return err
	}

	remoteType := a.RemoteType()
	err = validatePointerToStruct(remoteType, "remote type")
	if err != nil {
		return err
	}

	validations := []any{
		"PrepareState return", a.prepareState.OutTypes[0], stateType,
		"DoCreate newState", a.doCreate.InTypes[1], stateType,
	}

	// DoDelete is optional; validate its state argument only when implemented.
	if a.doDelete != nil {
		validations = append(validations, "DoDelete state", a.doDelete.InTypes[2], stateType)
	}

	// If RemapState is implemented, validate its signature.
	// Otherwise require remote type to equal state type so remapping isn't needed.
	if a.remapState != nil {
		validations = append(
			validations,
			"RemapState input", a.remapState.InTypes[0], remoteType,
			"RemapState return", a.remapState.OutTypes[0], stateType,
		)
	} else if remoteType != stateType {
		return fmt.Errorf("RemapState method not found and remote type %v must match state type %v", remoteType, stateType)
	}

	// Validate DoCreate: must return (string, remoteType, error)
	if len(a.doCreate.OutTypes) != 3 {
		return fmt.Errorf("DoCreate must return (string, remoteType, error), got %d return values", len(a.doCreate.OutTypes))
	}
	validations = append(validations, "DoCreate remoteState return", a.doCreate.OutTypes[1], remoteType)

	if a.isEmptyState != nil {
		validations = append(validations, "IsEmptyState newState", a.isEmptyState.InTypes[0], stateType)
	}

	// Validate DoUpdate: must return (remoteType, error) if implemented
	if a.doUpdate != nil {
		validations = append(validations, "DoUpdate newState", a.doUpdate.InTypes[2], stateType)
		if len(a.doUpdate.OutTypes) != 2 {
			return fmt.Errorf("DoUpdate must return (remoteType, error), got %d return values", len(a.doUpdate.OutTypes))
		}
		validations = append(validations, "DoUpdate remoteState return", a.doUpdate.OutTypes[0], remoteType)
	}

	if a.status != nil {
		validations = append(validations, "Status remoteState", a.status.InTypes[1], remoteType)
		if len(a.status.OutTypes) != 2 || a.status.OutTypes[0] != reflect.TypeFor[ResourceStatus]() {
			return errors.New("Status must return (ResourceStatus, error)")
		}
	}

	if a.idFromState != nil {
		validations = append(validations, "IDFromState state", a.idFromState.InTypes[0], stateType)
	}

	if a.keepsRemoteField != nil {
		validations = append(validations, "KeepsRemoteFieldOnUpdate newState", a.keepsRemoteField.InTypes[1], stateType)
		validations = append(validations, "KeepsRemoteFieldOnUpdate remoteState", a.keepsRemoteField.InTypes[2], remoteType)
	}
	if a.resourceConfig.SettleTimeout > 0 && a.status == nil {
		return errors.New("settle_timeout requires Status")
	}
	if a.resourceConfig.ImportOnPlan {
		if a.idFromState == nil {
			return errors.New("import_on_plan requires IDFromState")
		}
		if a.doUpdate == nil {
			return errors.New("import_on_plan requires DoUpdate")
		}
		if a.doDelete != nil || a.resourceConfig.InternalIDField != "" {
			return errors.New("import_on_plan is only supported without DoDelete or internal_id_field")
		}
	}

	if a.resourceConfig != nil && a.resourceConfig.InternalIDField != "" {
		path, err := structpath.ParsePath(a.resourceConfig.InternalIDField)
		if err != nil {
			return fmt.Errorf("internal_id_field: %w", err)
		}
		if err := structaccess.ValidatePath(stateType, path); err != nil {
			return fmt.Errorf("internal_id_field: %w", err)
		}
		a.internalIDPath = path
	}

	if a.resourceConfig != nil && a.resourceConfig.NameField != "" {
		path, err := structpath.ParsePath(a.resourceConfig.NameField)
		if err != nil {
			return fmt.Errorf("name_field: %w", err)
		}
		if err := structaccess.ValidatePath(stateType, path); err != nil {
			return fmt.Errorf("name_field: %w", err)
		}
		// The name is the ID, or composes it with the parent's: it must be the field that makes it.
		cfg := a.resourceConfig
		idFields := append(slices.Clone(cfg.ProvidedIDFields), cfg.UpdatableIDFields...)
		if len(idFields) != 1 || idFields[0].Field.String() != cfg.NameField {
			return fmt.Errorf("name_field %s must be the one field in provided_id_fields or updatable_id_fields", cfg.NameField)
		}
		a.namePath = path
	}

	if a.resourceConfig != nil && a.resourceConfig.CreateTimeField != "" {
		if a.namePath == nil {
			return errors.New("create_time_field requires name_field")
		}
		path, err := structpath.ParsePath(a.resourceConfig.CreateTimeField)
		if err != nil {
			return fmt.Errorf("create_time_field: %w", err)
		}
		t, err := structaccess.TypeAt(remoteType, path)
		if err != nil {
			return fmt.Errorf("create_time_field: %w", err)
		}
		// TypeAt dereferences pointers, so an *sdktime.Time is its struct type here.
		if t != reflect.TypeFor[int64]() && t != reflect.TypeFor[sdktime.Time]() && t != reflect.TypeFor[string]() {
			return fmt.Errorf("create_time_field must be an int64, *sdktime.Time or string in the remote type, not %s", t)
		}
		a.createTimePath = path
	}

	if a.resourceConfig != nil && a.resourceConfig.CreatorField != "" {
		if a.createTimePath == nil {
			return errors.New("creator_field requires create_time_field")
		}
		path, err := structpath.ParsePath(a.resourceConfig.CreatorField)
		if err != nil {
			return fmt.Errorf("creator_field: %w", err)
		}
		t, err := structaccess.TypeAt(remoteType, path)
		if err != nil {
			return fmt.Errorf("creator_field: %w", err)
		}
		if t != reflect.TypeFor[string]() {
			return fmt.Errorf("creator_field must be a string in the remote type, not %s", t)
		}
		a.creatorPath = path
	}

	if a.resourceConfig != nil && len(a.resourceConfig.ParentIDFields) > 0 && a.idFromState == nil {
		return errors.New("parent_id_fields requires IDFromState")
	}

	if a.doUpdateWithID != nil {
		validations = append(validations, "DoUpdateWithID newState", a.doUpdateWithID.InTypes[2], stateType)
		// DoUpdateWithID must return (string, remoteType, error)
		if len(a.doUpdateWithID.OutTypes) != 3 {
			return fmt.Errorf("DoUpdateWithID must return (string, remoteType, error), got %d return values", len(a.doUpdateWithID.OutTypes))
		}
		validations = append(validations, "DoUpdateWithID remoteState return", a.doUpdateWithID.OutTypes[1], remoteType)
	}

	if a.stateWithoutApply != nil {
		validations = append(
			validations,
			"StateWithoutApply newState", a.stateWithoutApply.InTypes[0], stateType,
			"StateWithoutApply return", a.stateWithoutApply.OutTypes[0], stateType,
		)
	}

	err = validateTypes(validations...)
	if err != nil {
		return err
	}

	// Validate resourceConfig consistency with DoUpdateWithID
	if a.overrideChangeDesc == nil {
		hasUpdateWithIDTrigger := a.resourceConfig != nil && len(a.resourceConfig.UpdatableIDFields) > 0
		if hasUpdateWithIDTrigger && a.doUpdateWithID == nil {
			return errors.New("resourceConfig has updatable_id_fields but DoUpdateWithID is not implemented")
		}
		if a.doUpdateWithID != nil && !hasUpdateWithIDTrigger {
			return errors.New("DoUpdateWithID is implemented but resourceConfig lacks updatable_id_fields")
		}
	}

	return nil
}

func (a *Adapter) InputConfigType() reflect.Type {
	return a.prepareState.InTypes[0]
}

func (a *Adapter) StateType() reflect.Type {
	return a.prepareState.OutTypes[0]
}

func (a *Adapter) RemoteType() reflect.Type {
	return a.doRefresh.OutTypes[0]
}

// ResourceConfig returns the hand-written lifecycle config of the adapter's resource type. It is
// shared by every adapter of the type and must not be modified; see WithResourceConfig.
func (a *Adapter) ResourceConfig() *ResourceLifecycleConfig {
	return a.resourceConfig
}

// GeneratedResourceConfig returns the generated lifecycle config of the adapter's resource type.
// Like ResourceConfig, it is shared and must not be modified.
func (a *Adapter) GeneratedResourceConfig() *ResourceLifecycleConfig {
	return a.generatedResourceConfig
}

// WithResourceConfig returns a copy of the adapter that uses cfg as its hand-written lifecycle
// config. Its methods are prepared and validated again for cfg, since the config decides some of
// them (require_etag requires DoReadEtag). It is for tests that try a policy without changing the
// config other adapters of the type share; production code uses the type's config.
func (a *Adapter) WithResourceConfig(cfg *ResourceLifecycleConfig) (*Adapter, error) {
	adapter := *a
	adapter.resourceConfig = cfg
	adapter.internalIDPath = nil
	adapter.namePath = nil
	adapter.createTimePath = nil
	adapter.creatorPath = nil
	for _, c := range adapter.callers() {
		*c = nil
	}
	err := adapter.initMethods(a.prepareState.Receiver.Interface())
	if err == nil {
		err = adapter.validate()
	}
	if err != nil {
		return nil, err
	}
	return &adapter, nil
}

// GetSensitiveFields returns the list of sensitive fields for the resource.
func (a *Adapter) GetSensitiveFields() []string {
	var fields []string
	for _, r := range a.resourceConfig.SensitiveFields {
		fields = append(fields, r.Field.String())
	}
	return fields
}

// FieldTriggersRecreate reports whether a local change to the field forces a
// delete + create. Both recreate_on_changes and provided_id_fields do this, so a
// caller that knows the ID is preserved can conclude the field is unchanged.
func (a *Adapter) FieldTriggersRecreate(path *structpath.PathNode) bool {
	for _, p := range a.resourceConfig.RecreateOnChanges {
		if path.HasPatternPrefix(p.Field) {
			return true
		}
	}
	for _, p := range a.resourceConfig.ProvidedIDRules() {
		if path.HasPatternPrefix(p.Field) {
			return true
		}
	}
	return false
}

// KeepsRemoteFieldOnUpdate reports whether an in-place update to newState keeps the remote-only
// field at path as remoteState has it; see IResource.KeepsRemoteFieldOnUpdate. It is false for a
// resource without the method.
func (a *Adapter) KeepsRemoteFieldOnUpdate(path *structpath.PathNode, newState, remoteState any, managesPermissions bool) (bool, error) {
	if a.keepsRemoteField == nil {
		return false, nil
	}
	outs, err := a.keepsRemoteField.Call(path, newState, remoteState, managesPermissions)
	if err != nil {
		return false, err
	}
	return outs[0].(bool), nil
}

// FieldIsStableOutput reports whether the field is an output-only value the
// backend fixes at creation and never changes on update (declared under
// stable_output_fields). Like FieldTriggersRecreate, a caller that knows the ID
// is preserved can conclude the field is unchanged, so its remote value is safe
// to read. The internal ID field (InternalIDField) is one too: the backend
// assigns it and keeps it across updates.
func (a *Adapter) FieldIsStableOutput(path *structpath.PathNode) bool {
	if a.IsInternalIDField(path) {
		return true
	}
	for _, p := range a.resourceConfig.StableOutputFields {
		if path.HasPatternPrefix(p.Field) {
			return true
		}
	}
	return false
}

// PrepareInputConfig converts the node's bundle config into the input for PrepareState and the
// references needed to complete it. Resources without PrepareInputConfig pass their config through.
func (a *Adapter) PrepareInputConfig(inputConfig any, resourceKey string) (*structvar.StructVar, error) {
	if a.prepareInputConfig == nil {
		return &structvar.StructVar{Value: inputConfig, Refs: nil}, nil
	}

	outs, err := a.prepareInputConfig.Call(inputConfig, resourceKey)
	if err != nil {
		return nil, err
	}
	return outs[0].(*structvar.StructVar), nil
}

func (a *Adapter) PrepareState(input any) (any, error) {
	outs, err := a.prepareState.Call(input)
	if err != nil {
		return nil, err
	}
	return outs[0], nil
}

func (a *Adapter) RemapState(remoteState any) (any, error) {
	if a.remapState == nil {
		return remoteState, nil
	}

	outs, err := a.remapState.Call(remoteState)
	if err != nil {
		return nil, err
	}
	return outs[0], nil
}

func (a *Adapter) DoRead(ctx context.Context, id string) (any, error) {
	outs, err := a.doRefresh.Call(ctx, id)
	if err != nil {
		return nil, err
	}
	return outs[0], nil
}

func (a *Adapter) DoReadEtag(ctx context.Context, id string) (string, error) {
	outs, err := a.doReadEtag.Call(ctx, id)
	if err != nil {
		return "", err
	}
	return outs[0].(string), nil
}

// HasDoDelete reports whether the resource implements DoDelete. When false, the
// resource's delete has no backend effect and the engine treats a planned Delete
// as a state-only cleanup.
func (a *Adapter) HasDoDelete() bool {
	return a.doDelete != nil
}

func (a *Adapter) DoDelete(ctx context.Context, id string, state any) error {
	if a.doDelete == nil {
		return nil // no-op: deleting this resource has no backend effect
	}
	_, err := a.doDelete.Call(ctx, id, state)
	return err
}

// normalizeNilPointer converts a nil pointer wrapped in an interface to a nil interface.
// This is needed because reflection can return a typed nil pointer as a non-nil interface.
func normalizeNilPointer(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	return v
}

func (a *Adapter) DoCreate(ctx context.Context, newState any) (string, any, error) {
	outs, err := a.doCreate.Call(ctx, newState)
	if err != nil {
		return "", nil, err
	}

	id := outs[0].(string)
	remoteState := normalizeNilPointer(outs[1])
	return id, remoteState, nil
}

// IsEmptyState reports whether newState describes no resource; false if not implemented.
func (a *Adapter) IsEmptyState(newState any) (bool, error) {
	if a.isEmptyState == nil {
		return false, nil
	}

	outs, err := a.isEmptyState.Call(newState)
	if err != nil {
		return false, err
	}
	return outs[0].(bool), nil
}

// HasDoUpdate returns true if the resource implements DoUpdate method.
func (a *Adapter) HasDoUpdate() bool {
	return a.doUpdate != nil
}

// DoUpdate updates the resource with the plan entry computed during plan.
// Returns remote state if available, otherwise nil.
func (a *Adapter) DoUpdate(ctx context.Context, id string, newState any, entry *PlanEntry) (any, error) {
	if a.doUpdate == nil {
		return nil, errors.New("internal error: DoUpdate not found")
	}

	outs, err := a.doUpdate.Call(ctx, id, newState, entry)
	if err != nil {
		return nil, err
	}

	remoteState := normalizeNilPointer(outs[0])
	return remoteState, nil
}

// HasDoUpdateWithID returns true if the resource implements DoUpdateWithID method.
func (a *Adapter) HasDoUpdateWithID() bool {
	return a.doUpdateWithID != nil
}

// DoUpdateWithID updates the resource and may change its ID. Returns newID and remoteState if available.
func (a *Adapter) DoUpdateWithID(ctx context.Context, oldID string, newState any, entry *PlanEntry) (string, any, error) {
	if a.doUpdateWithID == nil {
		return "", nil, errors.New("internal error: DoUpdateWithID not found")
	}

	outs, err := a.doUpdateWithID.Call(ctx, oldID, newState, entry)
	if err != nil {
		return "", nil, err
	}

	id := outs[0].(string)
	remoteState := normalizeNilPointer(outs[1])
	return id, remoteState, nil
}

// HasStatus reports whether the resource implements Status.
func (a *Adapter) HasStatus() bool {
	return a.status != nil
}

// Status calls the resource's Status; StatusReady if it doesn't implement it. A status method
// that breaks the error contract is reported as failed with an internal error.
func (a *Adapter) Status(ctx context.Context, remoteState any) (ResourceStatus, error) {
	if a.status == nil {
		return StatusReady, nil
	}
	outs, err := a.status.Call(ctx, remoteState)
	if outs == nil {
		return StatusFailed, err
	}
	status := outs[0].(ResourceStatus)
	if (status == StatusFailed) != (err != nil) {
		return StatusFailed, fmt.Errorf("internal error: Status returned %s with error %w", status, err)
	}
	return status, err
}

// StateWithoutApply returns the state bind and migrate record; newState itself if the resource
// doesn't implement this method.
func (a *Adapter) StateWithoutApply(newState any) (any, error) {
	if a.stateWithoutApply == nil {
		return newState, nil
	}

	outs, err := a.stateWithoutApply.Call(newState)
	if err != nil {
		return nil, err
	}
	return outs[0], nil
}

// WaitAfterDelete waits for the resource to be fully removed after DoDelete.
// If the resource doesn't implement this method, this is a no-op.
func (a *Adapter) WaitAfterDelete(ctx context.Context, id string) error {
	if a.waitAfterDelete == nil {
		return nil // no-op if not implemented
	}
	_, err := a.waitAfterDelete.Call(ctx, id)
	return err
}

// HasOverrideChangeDesc returns true if OverrideChangeDesc is defined for this resource impl
func (a *Adapter) HasOverrideChangeDesc() bool {
	return a.overrideChangeDesc != nil
}

// OverrideChangeDesc allows custom logic to override change classification.
func (a *Adapter) OverrideChangeDesc(ctx context.Context, path *structpath.PathNode, change *ChangeDesc, remoteState any) error {
	_, err := a.overrideChangeDesc.Call(ctx, path, change, remoteState)
	return err
}

// KeyedSlices returns a map from path patterns to KeyFunc for comparing slices by key.
// If the resource doesn't implement KeyedSlices, returns nil.
func (a *Adapter) KeyedSlices() map[string]any {
	return a.keyedSlices
}

// HasIDFromState reports whether the resource implements IDFromState.
func (a *Adapter) HasIDFromState() bool {
	return a.idFromState != nil
}

// HasInternalID reports whether the resource records an internal ID (see InternalIDField).
func (a *Adapter) HasInternalID() bool {
	return a.internalIDPath != nil
}

// IsInternalIDField reports whether path is the resource's internal ID field. It matches by
// prefix, like the field rules do.
func (a *Adapter) IsInternalIDField(path *structpath.PathNode) bool {
	return a.internalIDPath != nil && path.HasPrefix(a.internalIDPath)
}

// IDFromState returns the ID the state gives the resource; see IResource.IDFromState.
func (a *Adapter) IDFromState(state any) (string, error) {
	outs, err := a.idFromState.Call(state)
	if err != nil {
		return "", err
	}
	return outs[0].(string), nil
}

// InternalID returns the internal ID recorded in state (see InternalIDField).
func (a *Adapter) InternalID(state any) (string, error) {
	value, err := structaccess.Get(state, a.internalIDPath)
	if err != nil || value == nil {
		return "", err
	}
	id, _ := value.(string)
	return id, nil
}

// Name returns the ID that state names the resource by: NameField, composed with the parent's ID
// by IDFromState when the resource has one (a schema's is catalog.schema), or "" for a resource
// type without NameField.
func (a *Adapter) Name(state any) string {
	if a.namePath == nil {
		return ""
	}
	if a.idFromState != nil {
		id, err := a.IDFromState(state)
		if err != nil {
			return ""
		}
		return id
	}
	value, err := structaccess.Get(state, a.namePath)
	if err != nil {
		return ""
	}
	name, _ := value.(string)
	return name
}

// createTime returns when the remote resource was created (CreateTimeField), or false if the
// response omits it.
func (a *Adapter) createTime(remote any) (time.Time, bool) {
	value, err := structaccess.Get(remote, a.createTimePath)
	if err != nil {
		return time.Time{}, false
	}
	switch v := value.(type) {
	case int64:
		return unixMilliTime(v)
	case sdktime.Time:
		// structaccess.Get dereferences the *sdktime.Time field.
		return sdkTime(&v)
	case string:
		return rfc3339Time(v)
	}
	return time.Time{}, false
}

// creator returns the user name or application id that created the remote resource (CreatorField).
func (a *Adapter) creator(remote any) string {
	value, err := structaccess.Get(remote, a.creatorPath)
	if err != nil {
		return ""
	}
	creator, _ := value.(string)
	return creator
}

// RecordInternalID copies the internal ID from remoteState into state, which is about to be saved.
// Config never sets it, so without this the saved state would lose it.
func (a *Adapter) RecordInternalID(state, remoteState any) error {
	if a.internalIDPath == nil || remoteState == nil || reflect.ValueOf(remoteState).IsNil() {
		return nil
	}
	remapped, err := a.RemapState(remoteState)
	if err != nil {
		return err
	}
	id, err := a.InternalID(remapped)
	if err != nil || id == "" {
		return err
	}
	return structaccess.Set(state, a.internalIDPath, id)
}

// prepareCallRequired prepares a call and ensures the method is found.
func prepareCallRequired(resource any, methodName string) (*calladapt.BoundCaller, error) {
	caller, err := calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), methodName)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", methodName, err)
	}
	if caller == nil {
		return nil, fmt.Errorf("%s method not found", methodName)
	}
	return caller, nil
}

// validatePointerToStruct checks if the type is a pointer to a struct.
func validatePointerToStruct(t reflect.Type, context string) error {
	if t == nil {
		return fmt.Errorf("%s not set", context)
	}
	if t.Kind() != reflect.Pointer {
		return fmt.Errorf("%s must be a pointer, got %s", context, t.Kind())
	}
	if t.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("%s must be a pointer to struct, got pointer to %s", context, t.Elem().Kind())
	}
	return nil
}

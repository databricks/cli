package dresources

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/calladapt"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go"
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
	//
	// When the create request's outcome is unknown, the framework may find the resource it created instead (see
	// Creation), and what DoCreate does after the request does not run; UseFound does it for a found resource.
	// If the create is idempotent (a PUT, or a set of the desired value), wrap the error with retrySafe(err):
	// the framework then repeats the request instead. A DoCreate that reported Progress is neither repeated
	// nor recovered; wrap errors from other steps before any report with knownOutcome(err), so that they
	// do not start recovery.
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

	// [Optional] WaitAfterCreate waits for the resource to become ready after creation. It runs for a resource
	// the framework found after a create request with an unknown outcome too. Returns optionally updated remote state.
	// TODO: wait status should be persisted in the state.
	WaitAfterCreate(ctx context.Context, id string, newState any) (remoteState any, e error)

	// [Optional] StateBeforeWait returns the state to record right after DoCreate, before WaitAfterCreate runs:
	// newState without the fields that describe work only WaitAfterCreate does. Create records newState once
	// WaitAfterCreate succeeds, so a wait that fails, is interrupted or is cut short by the max wait leaves those
	// fields unrecorded, and the next plan applies them again. Return newState itself to record it only once.
	// Example: func (*ResourceApp) StateBeforeWait(state *AppState) *AppState
	StateBeforeWait(newState any) any

	// [Optional] StateWithoutApply returns the state to record for a resource that is recorded without being
	// deployed: bind takes over an existing resource, and migrate takes over a terraform deployment. That state
	// comes from the config, so it claims the config is applied. Leave out the fields the plan cannot check
	// against the remote (absent from RemoteType) when the CLI may not have applied them, so the next plan applies them.
	// Example: func (*ResourceApp) StateWithoutApply(state *AppState) *AppState
	StateWithoutApply(newState any) any

	// [Optional] WaitAfterUpdate waits for the resource to become ready after update. Returns optionally updated remote state.
	WaitAfterUpdate(ctx context.Context, id string, newState any, entry *PlanEntry) (remoteState any, e error)

	// [Optional] WaitAfterDelete waits for the resource to be fully removed after DoDelete returns.
	// Useful for backends with asynchronous deletion: a follow-up create on the same name (recreate path)
	// would otherwise race with the in-progress teardown. State is dropped before this is called, so a
	// timeout here leaves the bundle consistent (resource was requested deleted, retry on next plan).
	WaitAfterDelete(ctx context.Context, id string) error

	// [Optional] KeyedSlices returns a map from path patterns to KeyFunc for comparing slices by key instead of by index.
	// Example: func (*ResourcePermissions) KeyedSlices(state *PermissionsState) map[string]any
	KeyedSlices() map[string]any

	// [Optional] IsGone reports whether a remote resource should be treated as
	// already-deleted when planning a delete. Use for backends whose DELETE is
	// asynchronous and leaves the resource in a transient terminal-teardown state
	// (returned by GET, not 404) that rejects a second DELETE.
	// Example: func (*ResourceApp) IsGone(remote *AppRemote) bool
	IsGone(remoteState any) bool

	// [Optional] IDFromState returns the ID the state gives the resource, for resource types whose ID
	// is built from their own fields (a UC full name). With it, an update that changes the ID only to
	// follow a parent's rename is applied without calling DoUpdateWithID (see PlanEntry.StateOnly).
	// Example: func (*ResourceVolume) IDFromState(state *VolumeState) string
	//
	// It also names the resource a create request makes, which lets the framework find it when the request's
	// outcome is unknown (see Creation). Return "" if the state does not name it (an id left to the backend).
	IDFromState(state any) string

	// [Optional] Creation reports when, and by whom, the resource read as remoteState was created. With
	// IDFromState, it lets the framework recover from a create request whose outcome is unknown (a timeout, a
	// 5xx): the framework reads the resource at IDFromState(newState) and uses it if it was created after the
	// request was first sent and, with HasCreator, by the deploying user; while it is missing, the framework
	// repeats the request. Set HasCreator only if the API reports the creator reliably (Unity Catalog's
	// created_by). Without a create time, a found resource could predate the deploy, so do not implement it.
	// Example: func (*ResourceSchema) Creation(remote *catalog.SchemaInfo) Creation
	Creation(remoteState any) Creation

	// [Optional] FindCreated looks up the resource a create of state makes, for recovery as with Creation, and
	// returns the ID to record it under, its remote state and its Creation. Implement it instead of Creation
	// when the remote state lacks the create time (it comes from another read) or the backend assigns the ID
	// but the name is unique (a dashboard's workspace path). It fails with a 404 when the resource is missing,
	// returns an empty ID when the state does not name it, and is repeated as a whole on transient errors.
	// A lookup that matches a mark the create request put on the resource (a job's deployment history
	// version) sets Creation.ThisDeploy, which replaces the create-time check.
	// Example: func (r *ResourceDashboard) FindCreated(ctx context.Context, state *DashboardState) (string, *DashboardState, Creation, error)
	FindCreated(ctx context.Context, state any) (id string, remoteState any, creation Creation, e error)

	// [Optional] RepeatMayDuplicate reports that a repeated create request of state is not rejected when the
	// first one created the resource, as for jobs, whose names are not unique. Recovery then repeats the request
	// at most once, after a second lookup (see recoverCreate). Requires FindCreated.
	// Example: func (*ResourceJob) RepeatMayDuplicate(state *jobs.JobSettings) bool
	RepeatMayDuplicate(state any) bool

	// [Optional] RecoveryName names the resource a create of state makes in recovery messages, for a resource
	// whose ID means little to the user (a dashboard's ID, where its workspace path does). Defaults to
	// IDFromState(state).
	// Example: func (*ResourceDashboard) RecoveryName(state *DashboardState) string
	RecoveryName(state any) string

	// [Optional] UseFound does for a resource the framework found after a create request with an unknown outcome
	// (see Creation) what DoCreate does after its create request: a setting the API only accepts on update, a
	// publish, a wait that DoCreate does on the create operation, which recovery does not have. Returns the remote
	// state to use, or nil to use remoteState as read. Without it, the found resource is used as read.
	// Example: func (r *ResourceCatalog) UseFound(ctx context.Context, id string, newState *CatalogState, remoteState *catalog.CatalogInfo) (*catalog.CatalogInfo, error)
	UseFound(ctx context.Context, id string, newState, remoteState any) (any, error)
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
	waitAfterCreate    *calladapt.BoundCaller
	stateBeforeWait    *calladapt.BoundCaller
	stateWithoutApply  *calladapt.BoundCaller
	waitAfterUpdate    *calladapt.BoundCaller
	waitAfterDelete    *calladapt.BoundCaller
	overrideChangeDesc *calladapt.BoundCaller
	isGone             *calladapt.BoundCaller
	idFromState        *calladapt.BoundCaller
	keyedSlicesCall    *calladapt.BoundCaller
	findCreated        *calladapt.BoundCaller
	recoveryNameCall   *calladapt.BoundCaller
	repeatMayDup       *calladapt.BoundCaller
	creation           *calladapt.BoundCaller
	useFound           *calladapt.BoundCaller

	resourceConfig          *ResourceLifecycleConfig
	generatedResourceConfig *ResourceLifecycleConfig
	keyedSlices             map[string]any

	// internalIDPath is InternalIDField, parsed; nil for a resource type without one.
	internalIDPath *structpath.PathNode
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
		useFound:                nil,
		waitAfterCreate:         nil,
		stateBeforeWait:         nil,
		stateWithoutApply:       nil,
		waitAfterUpdate:         nil,
		waitAfterDelete:         nil,
		overrideChangeDesc:      nil,
		isGone:                  nil,
		idFromState:             nil,
		keyedSlicesCall:         nil,
		findCreated:             nil,
		recoveryNameCall:        nil,
		repeatMayDup:            nil,
		creation:                nil,
		internalIDPath:          nil,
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
func (a *Adapter) callers() [24]**calladapt.BoundCaller {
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
		&a.waitAfterCreate,
		&a.stateBeforeWait,
		&a.stateWithoutApply,
		&a.waitAfterUpdate,
		&a.waitAfterDelete,
		&a.overrideChangeDesc,
		&a.isGone,
		&a.idFromState,
		&a.keyedSlicesCall,
		&a.findCreated,
		&a.recoveryNameCall,
		&a.repeatMayDup,
		&a.creation,
		&a.useFound,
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

	a.waitAfterCreate, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "WaitAfterCreate")
	if err != nil {
		return err
	}

	a.stateBeforeWait, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "StateBeforeWait")
	if err != nil {
		return err
	}

	a.stateWithoutApply, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "StateWithoutApply")
	if err != nil {
		return err
	}

	a.waitAfterUpdate, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "WaitAfterUpdate")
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

	a.isGone, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "IsGone")
	if err != nil {
		return err
	}

	a.idFromState, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "IDFromState")
	if err != nil {
		return err
	}

	a.findCreated, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "FindCreated")
	if err != nil {
		return err
	}

	a.recoveryNameCall, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "RecoveryName")
	if err != nil {
		return err
	}

	a.repeatMayDup, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "RepeatMayDuplicate")
	if err != nil {
		return err
	}

	a.creation, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "Creation")
	if err != nil {
		return err
	}

	a.useFound, err = calladapt.PrepareCall(resource, reflect.TypeFor[IResource](), "UseFound")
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

	if a.isGone != nil {
		validations = append(validations, "IsGone remoteState", a.isGone.InTypes[0], remoteType)
	}

	if a.idFromState != nil {
		validations = append(validations, "IDFromState state", a.idFromState.InTypes[0], stateType)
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

	if a.findCreated != nil {
		if a.creation != nil {
			return errors.New("Creation is not used with FindCreated, which returns the creation itself")
		}
		if len(a.findCreated.OutTypes) != 4 {
			return fmt.Errorf("FindCreated must return (string, remoteType, Creation, error), got %d return values", len(a.findCreated.OutTypes))
		}
		validations = append(validations,
			"FindCreated state", a.findCreated.InTypes[1], stateType,
			"FindCreated remoteState return", a.findCreated.OutTypes[1], remoteType,
		)
	}

	if a.recoveryNameCall != nil {
		validations = append(validations, "RecoveryName state", a.recoveryNameCall.InTypes[0], stateType)
	}

	if a.repeatMayDup != nil {
		if a.findCreated == nil {
			return errors.New("RepeatMayDuplicate requires FindCreated")
		}
		validations = append(validations, "RepeatMayDuplicate state", a.repeatMayDup.InTypes[0], stateType)
	}

	if a.creation != nil {
		if a.idFromState == nil {
			return errors.New("Creation requires IDFromState")
		}
		validations = append(validations, "Creation remoteState", a.creation.InTypes[0], remoteType)
	}

	if a.useFound != nil {
		if a.creation == nil && a.findCreated == nil {
			return errors.New("UseFound requires Creation or FindCreated")
		}
		validations = append(validations,
			"UseFound newState", a.useFound.InTypes[2], stateType,
			"UseFound remoteState", a.useFound.InTypes[3], remoteType,
			"UseFound remoteState return", a.useFound.OutTypes[0], remoteType,
		)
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

	if a.waitAfterCreate != nil {
		validations = append(validations, "WaitAfterCreate newState", a.waitAfterCreate.InTypes[2], stateType)
		// WaitAfterCreate must return (remoteType, error)
		if len(a.waitAfterCreate.OutTypes) != 2 {
			return fmt.Errorf("WaitAfterCreate must return (remoteType, error), got %d return values", len(a.waitAfterCreate.OutTypes))
		}
		validations = append(validations, "WaitAfterCreate remoteState return", a.waitAfterCreate.OutTypes[0], remoteType)
	}

	if a.stateBeforeWait != nil {
		validations = append(
			validations,
			"StateBeforeWait newState", a.stateBeforeWait.InTypes[0], stateType,
			"StateBeforeWait return", a.stateBeforeWait.OutTypes[0], stateType,
		)
	}

	if a.stateWithoutApply != nil {
		validations = append(
			validations,
			"StateWithoutApply newState", a.stateWithoutApply.InTypes[0], stateType,
			"StateWithoutApply return", a.stateWithoutApply.OutTypes[0], stateType,
		)
	}

	if a.waitAfterUpdate != nil {
		validations = append(validations, "WaitAfterUpdate newState", a.waitAfterUpdate.InTypes[2], stateType)
		// WaitAfterUpdate must return (remoteType, error)
		if len(a.waitAfterUpdate.OutTypes) != 2 {
			return fmt.Errorf("WaitAfterUpdate must return (remoteType, error), got %d return values", len(a.waitAfterUpdate.OutTypes))
		}
		validations = append(validations, "WaitAfterUpdate remoteState return", a.waitAfterUpdate.OutTypes[0], remoteType)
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

// UseFound prepares a resource found after a create request with an unknown outcome; see
// IResource.UseFound. Without UseFound, or if it returns no remote state, remoteState is used.
func (a *Adapter) UseFound(ctx context.Context, id string, newState, remoteState any) (any, error) {
	if a.useFound == nil {
		return remoteState, nil
	}
	outs, err := a.useFound.Call(ctx, id, newState, remoteState)
	if err != nil {
		return nil, err
	}
	if used := normalizeNilPointer(outs[0]); used != nil {
		return used, nil
	}
	return remoteState, nil
}

// WaitAfterCreate waits for the resource to become ready after creation.
// If the resource doesn't implement this method, this is a no-op.
// Returns the updated remoteState if available, otherwise returns nil
func (a *Adapter) WaitAfterCreate(ctx context.Context, id string, newState any) (any, error) {
	if a.waitAfterCreate == nil {
		return nil, nil // no-op if not implemented
	}

	outs, err := a.waitAfterCreate.Call(ctx, id, newState)
	if err != nil {
		return nil, err
	}

	remoteState := normalizeNilPointer(outs[0])
	return remoteState, nil
}

// StateBeforeWait returns the state Create records before WaitAfterCreate; newState itself if
// the resource doesn't implement this method.
func (a *Adapter) StateBeforeWait(newState any) (any, error) {
	if a.stateBeforeWait == nil {
		return newState, nil
	}

	outs, err := a.stateBeforeWait.Call(newState)
	if err != nil {
		return nil, err
	}
	return outs[0], nil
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

// WaitAfterUpdate waits for the resource to become ready after update.
// If the resource doesn't implement this method, this is a no-op.
// Returns the updated remoteState if available, otherwise returns nil.
func (a *Adapter) WaitAfterUpdate(ctx context.Context, id string, newState any, entry *PlanEntry) (any, error) {
	if a.waitAfterUpdate == nil {
		return nil, nil // no-op if not implemented
	}

	outs, err := a.waitAfterUpdate.Call(ctx, id, newState, entry)
	if err != nil {
		return nil, err
	}

	remoteState := normalizeNilPointer(outs[0])
	return remoteState, nil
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

// IsGone reports whether the remote state represents an already-deleted resource
// for planning purposes. Resources that don't implement IsGone are never gone.
func (a *Adapter) IsGone(remoteState any) bool {
	if a.isGone == nil {
		return false
	}
	outs, err := a.isGone.Call(remoteState)
	if err != nil {
		return false
	}
	return outs[0].(bool)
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

// FindCreated looks up the resource a create of state makes; see IResource.FindCreated.
func (a *Adapter) FindCreated(ctx context.Context, state any) (string, any, Creation, error) {
	outs, err := a.findCreated.Call(ctx, state)
	if err != nil {
		return "", nil, unknownCreation, err
	}
	return outs[0].(string), normalizeNilPointer(outs[1]), outs[2].(Creation), nil
}

// RecoveryName names the resource in recovery messages; see IResource.RecoveryName.
func (a *Adapter) RecoveryName(state any) (string, error) {
	outs, err := a.recoveryNameCall.Call(state)
	if err != nil {
		return "", err
	}
	return outs[0].(string), nil
}

// RepeatMayDuplicate reports whether a repeated create of state may make a second resource; see
// IResource.RepeatMayDuplicate.
func (a *Adapter) RepeatMayDuplicate(state any) (bool, error) {
	if a.repeatMayDup == nil {
		return false, nil
	}
	outs, err := a.repeatMayDup.Call(state)
	if err != nil {
		return false, err
	}
	return outs[0].(bool), nil
}

// Creation reports when and by whom the resource was created; see IResource.Creation.
func (a *Adapter) Creation(remoteState any) (Creation, error) {
	outs, err := a.creation.Call(remoteState)
	if err != nil {
		return unknownCreation, err
	}
	return outs[0].(Creation), nil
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

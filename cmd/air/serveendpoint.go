package aircmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/cli/libs/textutil"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/retries"
	"github.com/databricks/databricks-sdk-go/service/serving"
)

// servingEndpointsPath is the serving endpoints API. Dedicated endpoints are created
// and configured under dedicatedEndpointsPath.
const (
	servingEndpointsPath   = "/api/2.0/serving-endpoints"
	dedicatedEndpointsPath = servingEndpointsPath + "/pt"
)

// workloadTypeCPU is the workload type of a replica without a GPU, the API's
// default.
const workloadTypeCPU = "CPU"

// commandOverrideEnvVar is the environment variable of a served entity whose value
// Model Serving starts in place of the command the version was registered with. The
// server takes it only as plain text, and only for a version registered with a
// command.
const commandOverrideEnvVar = "DATABRICKS_SERVING_CUSTOM_ENTRYPOINT_OVERRIDE"

// servingCompute is the serving compute of a version: the workload type of each
// replica, and the provisioned concurrency the endpoint scales between. ScaleToZero
// is set when the minimum is 0.
type servingCompute struct {
	WorkloadType   string
	MinConcurrency int
	MaxConcurrency int
	ScaleToZero    bool
}

// dedicatedCompute is the dedicated compute a dedicated served entity gets.
type dedicatedCompute struct {
	ComputeProfile        string
	ProvisionedModelUnits int64
}

// servedEntity is the one entity air serve puts on the endpoint: a version of the
// model on serving compute, or on dedicated compute when Dedicated is set.
type servedEntity struct {
	EntityName    string
	EntityVersion string
	// Serving is the serving compute.
	Serving servingCompute
	// Dedicated is the dedicated compute, nil for serving compute.
	Dedicated *dedicatedCompute
	// KeepCompute is set when the config names no compute. The compute above is then
	// the default, for an endpoint that is new or serves nothing yet: one that
	// serves the model keeps the compute it has (see withComputeOf).
	KeepCompute bool
	// FixedReplicas is set for a version served by its command, which Model Serving
	// runs on a fixed number of replicas, or on none to all of them where the
	// workspace lets it scale to zero.
	FixedReplicas bool
	// Command starts the model server in place of the command the version was
	// registered with, which starts it when Command is empty.
	Command string
}

// environmentVars are the environment variables air serve sets on the entity: the
// one that carries its command, when it has one, and no other.
func (e servedEntity) environmentVars() map[string]string {
	if e.Command == "" {
		return nil
	}
	return map[string]string{commandOverrideEnvVar: e.Command}
}

// withComputeOf returns e on the compute of served, what the endpoint named name
// serves, when e names no compute of its own and the endpoint serves one entity of
// e's model. It fails when the endpoint's compute can't be carried over to e: the
// default compute would resize the endpoint, which is what keeping its compute is
// there to prevent, so the config has to say what the endpoint should serve on.
func (e servedEntity) withComputeOf(name string, served []observedEntity) (servedEntity, error) {
	if !e.KeepCompute || len(served) != 1 || !strings.EqualFold(served[0].EntityName, e.EntityName) {
		return e, nil
	}
	s := served[0]
	name = textutil.EscapeControlOneLine(name)
	if e.Dedicated != nil {
		if s.ProvisionedModelUnits <= 0 || s.ComputeProfile == "" {
			return e, fmt.Errorf("endpoint %s doesn't report its model units, so they can't be kept: set compute.model_units to say what it should serve on", name)
		}
		e.Dedicated = &dedicatedCompute{ComputeProfile: s.ComputeProfile, ProvisionedModelUnits: s.ProvisionedModelUnits}
		return e, nil
	}
	// Where GPU APIs are off, the endpoint reports a CPU entity without its workload
	// type, the API's default.
	workloadType := s.WorkloadType
	if workloadType == "" {
		workloadType = workloadTypeCPU
	}
	// A version whose default is a GPU is served by its command, which needs one.
	if workloadType == workloadTypeCPU && e.Serving.WorkloadType != workloadTypeCPU {
		return e, fmt.Errorf("endpoint %s serves on CPU, and this version needs a GPU, so the endpoint's compute can't be kept: set compute.gpu to say what it should serve on", name)
	}
	// An endpoint sized by a workload size, as the UI creates one, reports no
	// concurrency range to send back.
	if s.MaxProvisionedConcurrency <= 0 {
		return e, fmt.Errorf("endpoint %s isn't sized in replicas, so its compute can't be kept: set compute.gpu to say what it should serve on", name)
	}
	// A range the endpoint scales over for a version not served by its command is
	// refused for one that is.
	if e.FixedReplicas && s.MinProvisionedConcurrency != 0 && s.MinProvisionedConcurrency != s.MaxProvisionedConcurrency {
		return e, fmt.Errorf("endpoint %s scales between %d and %d replicas, and this version is served by its command, which Model Serving runs on a fixed number of replicas, so the endpoint's compute can't be kept: set compute.gpu to the count it should serve on", name, s.MinProvisionedConcurrency/concurrencyPerReplica, s.MaxProvisionedConcurrency/concurrencyPerReplica)
	}
	e.Serving = servingCompute{
		WorkloadType:   workloadType,
		MinConcurrency: s.MinProvisionedConcurrency,
		MaxConcurrency: s.MaxProvisionedConcurrency,
		ScaleToZero:    s.ScaleToZeroEnabled,
	}
	return e, nil
}

// servingInput is the entity as the serving endpoints API takes it: its scale as a
// range of provisioned concurrency, which the API takes instead of a workload size.
// scale_to_zero_enabled and a minimum of 0 are sent even though they are zero values,
// since the server's defaults aren't known to be zero.
func (e servedEntity) servingInput() serving.ServedEntityInput {
	return serving.ServedEntityInput{
		EntityName:                e.EntityName,
		EntityVersion:             e.EntityVersion,
		WorkloadType:              serving.ServingModelWorkloadType(e.Serving.WorkloadType),
		MinProvisionedConcurrency: e.Serving.MinConcurrency,
		MaxProvisionedConcurrency: e.Serving.MaxConcurrency,
		ScaleToZeroEnabled:        e.Serving.ScaleToZero,
		EnvironmentVars:           e.environmentVars(),
		ForceSendFields:           []string{"MinProvisionedConcurrency", "ScaleToZeroEnabled"},
	}
}

// dedicatedServedEntity is a dedicated served entity as the dedicated endpoints API
// takes it. The SDK has no compute_profile, so these requests are sent as JSON. The
// entity_version is empty in a dry run, before the registration produces one.
type dedicatedServedEntity struct {
	EntityName            string `json:"entity_name"`
	EntityVersion         string `json:"entity_version,omitempty"`
	ProvisionedModelUnits int64  `json:"provisioned_model_units"`
	ComputeProfile        string `json:"compute_profile"`
}

// dedicatedEndpointConfig is the config of a dedicated endpoint.
type dedicatedEndpointConfig struct {
	ServedEntities []dedicatedServedEntity `json:"served_entities"`
}

// dedicatedEndpointUpdate replaces the config of a dedicated endpoint.
type dedicatedEndpointUpdate struct {
	Config dedicatedEndpointConfig `json:"config"`
}

// dedicatedEndpointRequest creates a dedicated endpoint.
type dedicatedEndpointRequest struct {
	Name   string                  `json:"name"`
	Config dedicatedEndpointConfig `json:"config"`
}

// dedicatedJSON is the entity as the dedicated endpoints API takes it.
func (e servedEntity) dedicatedJSON() dedicatedServedEntity {
	return dedicatedServedEntity{
		EntityName:            e.EntityName,
		EntityVersion:         e.EntityVersion,
		ProvisionedModelUnits: e.Dedicated.ProvisionedModelUnits,
		ComputeProfile:        e.Dedicated.ComputeProfile,
	}
}

// servingEndpoint is a serving endpoint as GET /api/2.0/serving-endpoints/{name}
// reports it, with the fields air serve reads. It replaces the SDK's type, which has
// no compute_profile for a dedicated served entity.
type servingEndpoint struct {
	Name          string                 `json:"name"`
	State         *serving.EndpointState `json:"state,omitempty"`
	Config        *endpointConfig        `json:"config,omitempty"`
	PendingConfig *endpointConfig        `json:"pending_config,omitempty"`
}

// endpointConfig is the served entities of an endpoint's current or pending config.
type endpointConfig struct {
	ServedEntities []observedEntity `json:"served_entities,omitempty"`
	// StartTime is when a pending config's update started, in milliseconds since the Unix
	// epoch. The server sends it for the pending config only.
	StartTime int64 `json:"start_time,omitempty"`
}

// observedEntity is a served entity as the endpoint reports it: a dedicated one by
// its units and profile, and any other by its workload type and concurrency range.
// State is how its deployment is going, with the server's reason when it failed.
type observedEntity struct {
	// Name is the served entity's name. air serve sends none, so the server gives the
	// model's name and version.
	Name                      string                    `json:"name"`
	EntityName                string                    `json:"entity_name"`
	EntityVersion             string                    `json:"entity_version"`
	WorkloadType              string                    `json:"workload_type"`
	MinProvisionedConcurrency int                       `json:"min_provisioned_concurrency"`
	MaxProvisionedConcurrency int                       `json:"max_provisioned_concurrency"`
	ScaleToZeroEnabled        bool                      `json:"scale_to_zero_enabled"`
	EnvironmentVars           map[string]string         `json:"environment_vars"`
	ProvisionedModelUnits     int64                     `json:"provisioned_model_units"`
	ComputeProfile            string                    `json:"compute_profile"`
	State                     *serving.ServedModelState `json:"state"`
}

// endpointAPI calls the serving endpoints API for air serve. Endpoints are read as
// JSON, and dedicated endpoints written so; serving compute is written through the SDK.
type endpointAPI struct {
	w       *databricks.WorkspaceClient
	api     *client.DatabricksClient
	headers map[string]string
}

func newEndpointAPI(w *databricks.WorkspaceClient) (*endpointAPI, error) {
	api, err := client.New(w.Config)
	if err != nil {
		return nil, withCode(codeInternalError, false, fmt.Errorf("failed to create API client: %w", err))
	}
	return &endpointAPI{w: w, api: api, headers: auth.WorkspaceIDHeaders(w.Config)}, nil
}

// read returns the endpoint named name, and the error the API gives when it doesn't
// exist. A transient failure is repeated.
func (e *endpointAPI) read(ctx context.Context, name string) (*servingEndpoint, error) {
	endpoint, err := retry.With(ctx, transientModelRequest, func(ctx context.Context) (*servingEndpoint, error) {
		endpoint := &servingEndpoint{}
		err := e.api.Do(ctx, http.MethodGet, servingEndpointsPath+"/"+name, e.headers, nil, nil, endpoint)
		return endpoint, err
	})
	return endpoint, describeEmptyAPIError(err)
}

// get returns the endpoint named name, or nil if it doesn't exist.
func (e *endpointAPI) get(ctx context.Context, name string) (*servingEndpoint, error) {
	endpoint, err := e.read(ctx, name)
	if errors.Is(err, apierr.ErrResourceDoesNotExist) {
		return nil, nil
	}
	return endpoint, err
}

// create creates the endpoint named name with entity. It returns once the API accepts
// the request, not once the endpoint is up.
func (e *endpointAPI) create(ctx context.Context, name string, entity servedEntity) error {
	if entity.Dedicated != nil {
		request := dedicatedEndpointRequest{
			Name:   name,
			Config: dedicatedEndpointConfig{ServedEntities: []dedicatedServedEntity{entity.dedicatedJSON()}},
		}
		return describeEmptyAPIError(e.api.Do(ctx, http.MethodPost, dedicatedEndpointsPath, e.headers, nil, request, nil))
	}
	_, err := e.w.ServingEndpoints.Create(ctx, serving.CreateServingEndpoint{
		Name:   name,
		Config: &serving.EndpointCoreConfigInput{ServedEntities: []serving.ServedEntityInput{entity.servingInput()}},
	})
	return describeEmptyAPIError(err)
}

// update replaces the endpoint named name's served entity with entity. It returns once
// the API accepts the update.
func (e *endpointAPI) update(ctx context.Context, name string, entity servedEntity) error {
	if entity.Dedicated != nil {
		update := dedicatedEndpointUpdate{Config: dedicatedEndpointConfig{ServedEntities: []dedicatedServedEntity{entity.dedicatedJSON()}}}
		return describeEmptyAPIError(e.api.Do(ctx, http.MethodPut, dedicatedEndpointsPath+"/"+name+"/config", e.headers, nil, update, nil))
	}
	_, err := e.w.ServingEndpoints.UpdateConfig(ctx, serving.EndpointCoreConfigInput{
		Name:           name,
		ServedEntities: []serving.ServedEntityInput{entity.servingInput()},
	})
	return describeEmptyAPIError(err)
}

// checkKind fails when the endpoint serves on dedicated compute and dedicated is
// false, or the reverse: the server converts neither kind of endpoint to the other.
// An endpoint that reports no served entity is taken as either kind.
func checkKind(endpoint *servingEndpoint, dedicated bool) error {
	served := append(currentEntities(endpoint), pendingEntities(endpoint)...)
	if len(served) == 0 {
		return nil
	}
	isDedicated := slices.ContainsFunc(served, func(e observedEntity) bool { return e.ComputeProfile != "" })
	if isDedicated == dedicated {
		return nil
	}
	kind, want := "serving compute", "dedicated compute"
	if isDedicated {
		kind, want = want, kind
	}
	return withCode(codeInvalidArgs, false, fmt.Errorf("endpoint %s serves on %s, and this version is served on %s; an endpoint can't change between the two, so set endpoint_name to another name", textutil.EscapeControlOneLine(endpoint.Name), kind, want))
}

// checkReplaceable fails unless the endpoint serves at most one entity, a version
// of model, in its current and pending configs. Replacing anything else would
// remove another model or a traffic split the user didn't ask to change. The
// endpoint lists every served model under served_entities too (served_models
// mirrors it), so served_entities covers both.
func checkReplaceable(endpoint *servingEndpoint, model string) error {
	for _, served := range [][]observedEntity{currentEntities(endpoint), pendingEntities(endpoint)} {
		if len(served) > 1 || (len(served) == 1 && !strings.EqualFold(served[0].EntityName, model)) {
			return withCode(codeInvalidArgs, false, fmt.Errorf("endpoint %s serves %s, and air serve replaces only a single version of %s; set endpoint_name to another name, or change this endpoint with databricks serving-endpoints update-config", textutil.EscapeControlOneLine(endpoint.Name), describeEntities(served), model))
		}
	}
	return nil
}

// serveOnEndpoint makes the endpoint named name serve only entity, calling progress
// on every poll. It creates the endpoint if it doesn't exist. An endpoint that
// serves the model keeps its compute when entity names none (see withComputeOf). An
// endpoint that already serves entity isn't updated. With watch, it waits until the endpoint is
// ready, including for an update to entity that an earlier air serve started;
// without it, it returns once the endpoint accepts the update. behindUpdate, when
// set, is called with the endpoint before waiting for an update in progress that
// isn't to entity. beforeUpdate, when set, is called with the endpoint just before
// an update replaces its served entity. It reports whether the endpoint serves
// entity and is ready.
func serveOnEndpoint(ctx context.Context, w *databricks.WorkspaceClient, name string, entity servedEntity, watch bool, behindUpdate, beforeUpdate func(*servingEndpoint), progress func(endpoint *servingEndpoint, own bool)) (bool, error) {
	e, err := newEndpointAPI(w)
	if err != nil {
		return false, err
	}
	endpoint, err := e.get(ctx, name)
	if err != nil {
		return false, err
	}
	if endpoint == nil {
		// The server checks an endpoint name's create rules only when it creates the
		// endpoint, so they are checked here, after the lookup and before the create.
		if err := validateNewEndpointName(name); err != nil {
			return false, withCode(codeInvalidArgs, false, err)
		}
		if err := e.create(ctx, name, entity); err != nil {
			return false, err
		}
		if err := checkTookCommand(ctx, e, name, entity); err != nil {
			return false, err
		}
		return watchServes(ctx, e, name, entity, watch, progress)
	}
	// An update to this version that is in progress is the one to wait for, on
	// whatever compute it asked for when entity names none.
	if pending, err := entity.withComputeOf(name, pendingEntities(endpoint)); err == nil && updating(endpoint) && servesOnly(pendingEntities(endpoint), pending) {
		return watchServes(ctx, e, name, pending, watch, progress)
	}
	// The checks read the pending config too, so an endpoint air serve won't change is
	// refused before waiting behind its update.
	if err := checkEndpoint(endpoint, entity); err != nil {
		return false, err
	}
	if updating(endpoint) {
		// The endpoint takes no other update until this one finishes, so this waits
		// even without watch. How that update ends doesn't matter: either way the
		// endpoint then takes this one.
		if behindUpdate != nil {
			behindUpdate(endpoint)
		}
		endpoint, err = waitNotUpdating(ctx, e, name, progress, nil)
		if err != nil {
			return false, err
		}
		if err := checkEndpoint(endpoint, entity); err != nil {
			return false, err
		}
	}
	entity, err = entity.withComputeOf(name, currentEntities(endpoint))
	if err != nil {
		return false, withCode(codeInvalidArgs, false, err)
	}
	if servesOnly(currentEntities(endpoint), entity) {
		return checkServes(endpoint, entity)
	}
	if beforeUpdate != nil {
		beforeUpdate(endpoint)
	}
	if err := e.update(ctx, name, entity); err != nil {
		return false, err
	}
	if err := checkTookCommand(ctx, e, name, entity); err != nil {
		return false, err
	}
	return watchServes(ctx, e, name, entity, watch, progress)
}

// checkTookCommand fails when the endpoint took the create or update air serve just
// sent without entity's command. A workspace where Model Serving doesn't replace a
// registered command leaves the command out of the request instead of refusing it,
// so only the endpoint shows that.
func checkTookCommand(ctx context.Context, e *endpointAPI, name string, entity servedEntity) error {
	if entity.Command == "" {
		return nil
	}
	endpoint, err := e.read(ctx, name)
	if err != nil {
		return fmt.Errorf("endpoint %s took the request, but air serve couldn't read it back to check engine.command: %w", textutil.EscapeControlOneLine(name), err)
	}
	// What the endpoint took is its pending config while it updates, and its current
	// config once it serves it.
	took := pendingEntities(endpoint)
	if len(took) == 0 {
		took = currentEntities(endpoint)
	}
	if servesAsRegistered(took, entity) {
		return errCommandLeftOut(name, entity)
	}
	return nil
}

// servesAsRegistered reports whether served is entity without the command entity
// has, which is what an endpoint serves when Model Serving left the command out.
func servesAsRegistered(served []observedEntity, entity servedEntity) bool {
	if entity.Command == "" {
		return false
	}
	entity.Command = ""
	return servesOnly(served, entity)
}

// errCommandLeftOut says that the endpoint named name took entity without its
// command. The same request would meet the same answer, so it isn't retryable.
func errCommandLeftOut(name string, entity servedEntity) error {
	return withCode(codeInvalidArgs, false, fmt.Errorf("endpoint %s took version %s of %s without engine.command: Model Serving left the command out, as it does in a workspace that doesn't replace a registered command yet, so the endpoint is set to start the command the version was registered with. Run air serve without engine to keep that, or register a version with the command you want and serve it without engine", textutil.EscapeControlOneLine(name), entity.EntityVersion, entity.EntityName))
}

// checkEndpoint fails when air serve won't make endpoint serve entity: it serves
// something else, or is of the other kind.
func checkEndpoint(endpoint *servingEndpoint, entity servedEntity) error {
	if err := checkReplaceable(endpoint, entity.EntityName); err != nil {
		return err
	}
	return checkKind(endpoint, entity.Dedicated != nil)
}

// watchServes waits for the endpoint's update to entity to finish when watch is set.
func watchServes(ctx context.Context, e *endpointAPI, name string, entity servedEntity, watch bool, progress func(endpoint *servingEndpoint, own bool)) (bool, error) {
	if !watch {
		return false, nil
	}
	return waitServes(ctx, e, name, entity, progress)
}

// waitNotUpdating waits until the endpoint has no update in progress, calling
// progress on every poll. When own is set, the update is air serve's, deploying
// own, and its failure is an error; another update's failure only frees the
// endpoint. Each poll repeats a transient failure, which ends the SDK's own wait:
// an endpoint can take many minutes to start. Creates and config updates aren't
// repeated this way, since a repeat after an applied write would fail.
func waitNotUpdating(ctx context.Context, e *endpointAPI, name string, progress func(endpoint *servingEndpoint, own bool), own *servedEntity) (*servingEndpoint, error) {
	return retries.Poll(ctx, untilDeadline(ctx), func() (*servingEndpoint, *retries.Err) {
		endpoint, err := e.read(ctx, name)
		if err != nil {
			return nil, retries.Halt(err)
		}
		if progress != nil {
			progress(endpoint, own != nil)
		}
		var state serving.EndpointStateConfigUpdate
		if endpoint.State != nil {
			state = endpoint.State.ConfigUpdate
		}
		switch state {
		case serving.EndpointStateConfigUpdateNotUpdating:
			return endpoint, nil
		case serving.EndpointStateConfigUpdateUpdateFailed, serving.EndpointStateConfigUpdateUpdateCanceled:
			if own == nil {
				return endpoint, nil
			}
			return nil, retries.Halt(updateFailure(ctx, e, name, endpoint, *own, state, runtime.GOOS))
		default:
			return nil, retries.Continues(string(state))
		}
	})
}

// isUpdateFailure reports whether err is the endpoint's own report that the update failed,
// as updateFailure makes it. Other errors, a stop among them, are not.
func isUpdateFailure(err error) bool {
	coded, ok := errors.AsType[*modelError](err)
	return ok && coded.code == codeEndpointUpdateFailed
}

// updateFailure is the error for air serve's update of endpoint named name to entity,
// ending in state. A canceled update is worth sending again. A failed one isn't marked
// retryable: whether another try helps depends on why it failed, which the error
// says when the endpoint reports it. A failed update keeps what it was deploying in
// the pending config, with the reason in that entity's state; a reason there for
// anything but entity is another update's. The deployment ends failed or aborted,
// such as when no capacity came or the server didn't start in time; both say why.
// The reason is the one in the endpoint's state, when it has one.
//
// A failed deployment of a served version (replicas) gets the logs commands, quoted for
// goos's shell and with the profile, unless the served name is in the current config; see
// servedModelLogsHint. It also shows the last lines of its service log. A dedicated endpoint
// has no logs: its error lists the newest events of the endpoint, and the command that lists
// them. The events are read when the update has failed, within failureReadTimeout, so an event
// the server writes a moment later may not be in the list; the command lists them again. Each
// event carries the config version it was written for. The endpoint read gives no version for
// the failing update, so the list shows each version rather than filtering by one.
func updateFailure(ctx context.Context, e *endpointAPI, name string, endpoint *servingEndpoint, entity servedEntity, state serving.EndpointStateConfigUpdate, goos string) error {
	dedicated := entity.Dedicated != nil
	if state != serving.EndpointStateConfigUpdateUpdateFailed {
		return fmt.Errorf("the endpoint's update ended in %s\n\n%s", state, servingUIPointer(dedicated))
	}
	var reason, hint, served string
	var failed bool
	for _, pending := range pendingEntities(endpoint) {
		stopped := pending.State != nil && (pending.State.Deployment == serving.ServedModelStateDeploymentDeploymentFailed ||
			pending.State.Deployment == serving.ServedModelStateDeploymentDeploymentAborted)
		if !stopped || !strings.EqualFold(pending.EntityName, entity.EntityName) || pending.EntityVersion != entity.EntityVersion {
			continue
		}
		reason = oneLine(pending.State.DeploymentStateMessage)
		failed = pending.State.Deployment == serving.ServedModelStateDeploymentDeploymentFailed
		// The logs commands read the current config when the served name is in it, so
		// they would show that version, not this failed one. An aborted deployment gets no
		// logs commands: it may never have started a server, and its reason is already in
		// the message. A dedicated endpoint has no logs, and its served entities have no
		// names to read them by.
		hint, served = "", ""
		if failed && logsNameable(endpoint, pending, dedicated) {
			hint = servedModelLogsHint(goos, e.w.Config.Profile, name, pending.Name)
			served = pending.Name
		}
	}
	message := "the endpoint's update ended in UPDATE_FAILED"
	if reason != "" {
		message += ": " + reason
	}
	if dedicated {
		events := e.recentEvents(ctx, name)
		message += "\n\n" + eventsSection(goos, e.w.Config.Profile, name, events)
		return &modelError{code: codeEndpointUpdateFailed, err: errors.New(message), details: errorDetails{Events: events}}
	}
	var logLines []string
	if hint != "" {
		logLines = e.serviceLogLines(ctx, name, served)
	}
	switch {
	case hint != "" && len(logLines) > 0:
		message += "\n\n" + logsBlock(logLines) + "\n\n" + hint
	case hint != "":
		message += "\n\n" + hint
	case failed || reason == "":
		message += "\n\n" + servingUIPointer(false)
	}
	return &modelError{code: codeEndpointUpdateFailed, err: errors.New(message), details: errorDetails{Logs: logLines}}
}

// servingUIPointer says where to look when the error names no logs command. A dedicated
// endpoint has events but no logs.
func servingUIPointer(dedicated bool) string {
	if dedicated {
		return "Check its events in the Serving UI"
	}
	return "Check its events and logs in the Serving UI"
}

// maxEvents is how many of an endpoint's newest events an update error lists.
const maxEvents = 5

// failureReadTimeout bounds each read an update error makes, of a dedicated endpoint's events
// or a served version's service log. A read that runs past it counts as failed, so a slow read
// can't hold the error back. It is a variable so that tests can shorten it.
var failureReadTimeout = 10 * time.Second

// endpointEvents is the events of an endpoint, as its events API returns them. Fields
// air serve doesn't read are ignored; a field of another type fails the read.
type endpointEvents struct {
	Events []endpointEvent `json:"events"`
}

type endpointEvent struct {
	ConfigVersion eventConfigVersion `json:"config_version"`
	EventType     string             `json:"event_type"`
	Message       string             `json:"message"`
	// Timestamp is in milliseconds since the Unix epoch.
	Timestamp int64 `json:"timestamp"`
}

// eventConfigVersion is the config version an event was written for. It is display-only, so it
// is read leniently: a number or a quoted integer is the version, and any other value is none.
// It never fails the decode of the events.
type eventConfigVersion int

func (v *eventConfigVersion) UnmarshalJSON(b []byte) error {
	var n int
	if json.Unmarshal(b, &n) == nil {
		*v = eventConfigVersion(n)
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		if n, err := strconv.Atoi(s); err == nil {
			*v = eventConfigVersion(n)
			return nil
		}
	}
	*v = 0
	return nil
}

// recentEvents returns the newest maxEvents events of the endpoint named name, newest first,
// of every type. It returns none when the events can't be read or decoded, and nothing is then
// said about them.
func (e *endpointAPI) recentEvents(ctx context.Context, name string) []errorEvent {
	ctx, cancel := context.WithTimeout(ctx, failureReadTimeout)
	defer cancel()
	var response endpointEvents
	if err := e.api.Do(ctx, http.MethodGet, servingEndpointsPath+"/"+name+"/events", e.headers, nil, nil, &response); err != nil {
		return nil
	}
	events := response.Events
	slices.SortStableFunc(events, func(a, b endpointEvent) int { return cmp.Compare(b.Timestamp, a.Timestamp) })
	events = events[:min(len(events), maxEvents)]
	shown := make([]errorEvent, 0, len(events))
	for _, event := range events {
		shown = append(shown, errorEvent{
			Time:          eventTime(event.Timestamp),
			ConfigVersion: int(event.ConfigVersion),
			Type:          cutLine(outputLine(event.EventType)),
			Message:       cutLine(outputLine(event.Message)),
		})
	}
	return shown
}

// eventTime is when an event was written, in the RFC 3339 form of the air envelopes, or ""
// when the server sent none.
func eventTime(millis int64) string {
	if millis <= 0 {
		return ""
	}
	return time.UnixMilli(millis).UTC().Format(time.RFC3339)
}

// eventsSection says what the endpoint's latest events are, and how to list them again.
// It names no reason: the events carry a config version, which the endpoint read doesn't give
// for the failing update, so the list shows each version rather than filtering by one. Without
// events, it only gives the command that lists them.
func eventsSection(goos, profile, name string, events []errorEvent) string {
	command := eventsCommand(goos, profile, name)
	if len(events) == 0 {
		if command == "" {
			return servingUIPointer(true)
		}
		return "To list its events, run:\n  " + command
	}
	var b strings.Builder
	b.WriteString("Latest events on the endpoint, newest first:")
	for _, event := range events {
		when := event.Time
		if when == "" {
			when = "unknown time"
		}
		// Each part is shown when there is one, so an event with neither a message nor a type
		// shows its time alone.
		parts := []string{when}
		if event.ConfigVersion > 0 {
			parts = append(parts, fmt.Sprintf("config version %d", event.ConfigVersion))
		}
		text := event.Message
		if text == "" {
			text = event.Type
		}
		if text != "" {
			parts = append(parts, text)
		}
		b.WriteString("\n  " + strings.Join(parts, "  "))
	}
	if command != "" {
		b.WriteString("\nTo list its events again, run:\n  " + command)
	}
	return b.String()
}

// eventsCommand is the command that lists the events of the endpoint named name, quoted for
// goos's shell and with profile, so it reaches the same workspace. It is empty when a value
// can't be quoted for that shell.
func eventsCommand(goos, profile, name string) string {
	path, ok := shellquote.Arg(goos, servingEndpointsPath+"/"+name+"/events")
	if !ok {
		return ""
	}
	args := []string{"databricks", "api", "get", path}
	if profile != "" {
		quoted, ok := shellquote.Arg(goos, profile)
		if !ok {
			return ""
		}
		args = append(args, "-p", quoted)
	}
	return strings.Join(args, " ")
}

// oneLine is s on one line, with terminal control characters escaped, or "" when s is only
// control characters: such a message or name is treated as missing.
func oneLine(s string) string {
	if textutil.IsControlOnly(s) {
		return ""
	}
	return textutil.EscapeControlOneLine(strings.Join(strings.Fields(s), " "))
}

// outputLine is oneLine for a line of the model server's output (a service log line or
// an event text), whose colors are its own: they are removed rather than shown as
// escapes, as cmdio does for a local process's output.
func outputLine(s string) string {
	if textutil.IsControlOnly(s) {
		return ""
	}
	return textutil.EscapeControlStripColors(strings.Join(strings.Fields(s), " "))
}

// Limits on the service log lines and event texts an update error shows: at most maxLogLines
// lines of a log, and every line or event text cut to maxLogChars characters.
const (
	maxLogLines = 20
	maxLogChars = 200
)

// cutLine cuts line to maxLogChars characters, ending in "..." when it has to.
func cutLine(line string) string {
	if runes := []rune(line); len(runes) > maxLogChars {
		return string(runes[:maxLogChars-3]) + "..."
	}
	return line
}

// serviceLogLines returns the last lines of the service log of served on the endpoint named
// name, for an update error to show before the commands that read the whole log. Colors are
// removed, other control characters escaped and blank lines dropped. It returns nil when the
// log can't be read in time or has no lines, and the error then names only the commands.
func (e *endpointAPI) serviceLogLines(ctx context.Context, name, served string) []string {
	ctx, cancel := context.WithTimeout(ctx, failureReadTimeout)
	defer cancel()
	logs, err := e.w.ServingEndpoints.Logs(ctx, serving.LogsRequest{Name: name, ServedModelName: served})
	if err != nil {
		return nil
	}
	var lines []string
	for line := range strings.SplitSeq(logs.Logs, "\n") {
		// Whitespace becomes single spaces before control characters are escaped, so that
		// a tab between two words shows as a space.
		line = outputLine(line)
		if line == "" {
			continue
		}
		lines = append(lines, cutLine(line))
	}
	return lines[max(0, len(lines)-maxLogLines):]
}

// logsBlock is the heading and the indented lines of a service log in an update error.
func logsBlock(lines []string) string {
	return "Last lines of the service logs:\n  " + strings.Join(lines, "\n  ")
}

// servedNameRunning reports whether the endpoint's current config serves an entity with
// served's name. The server names an entity by its model and version, so the same version
// on other compute has the same name, and the logs commands for that name read the running
// replicas, not the pending ones: they are not named for such an entity. An empty name
// names nothing, so it is never running.
func servedNameRunning(endpoint *servingEndpoint, served observedEntity) bool {
	if served.Name == "" {
		return false
	}
	return slices.ContainsFunc(currentEntities(endpoint), func(o observedEntity) bool { return o.Name == served.Name })
}

// logsNameable reports whether the logs commands can name served, a pending entity of
// endpoint, given the kind of endpoint: a named entity of a served-version (replicas)
// endpoint, whose name the current config doesn't run (see servedNameRunning). A model-units
// (dedicated) endpoint has no logs to read. This is the one rule for naming logs commands,
// in an update's error and in the wait.
func logsNameable(endpoint *servingEndpoint, served observedEntity, dedicated bool) bool {
	return !dedicated && served.Name != "" && !servedNameRunning(endpoint, served)
}

// servedModelLogsHint names the two commands that read the logs of served on endpoint,
// quoted for goos's shell and with profile, so they reach the same workspace. The
// service logs hold why the model server didn't start and the build logs why the image
// didn't build; the state doesn't tell those apart, so both are named. It is empty when
// a value can't be quoted for that shell: a command without the profile would reach
// another workspace.
func servedModelLogsHint(goos, profile, endpoint, served string) string {
	logs := servedModelCommand("logs", goos, profile, endpoint, served)
	build := servedModelCommand("build-logs", goos, profile, endpoint, served)
	if logs == "" || build == "" {
		return ""
	}
	return "To read the service logs, run:\n  " + logs + "\nTo read the build logs, run:\n  " + build
}

// servedModelCommand is the serving-endpoints command sub, which reads served on
// endpoint, quoted for goos's shell and with profile. It is empty when a value can't
// be quoted for that shell.
func servedModelCommand(sub, goos, profile, endpoint, served string) string {
	var args []string
	for _, value := range []string{endpoint, served} {
		quoted, ok := shellquote.Arg(goos, value)
		if !ok {
			return ""
		}
		args = append(args, quoted)
	}
	if profile != "" {
		quoted, ok := shellquote.Arg(goos, profile)
		if !ok {
			return ""
		}
		args = append(args, "-p", quoted)
	}
	return strings.Join(append([]string{"databricks", "serving-endpoints", sub}, args...), " ")
}

// waitServes waits until the endpoint's update finishes, then checks that it
// serves entity.
func waitServes(ctx context.Context, e *endpointAPI, name string, entity servedEntity, progress func(endpoint *servingEndpoint, own bool)) (bool, error) {
	endpoint, err := waitNotUpdating(ctx, e, name, progress, &entity)
	if err != nil {
		return false, err
	}
	return checkServes(endpoint, entity)
}

// errEndpointNotReady reports an endpoint that serves the version but isn't ready.
// Running air serve again doesn't make it ready; it reports success once the
// endpoint recovers, so the error isn't marked retryable.
var errEndpointNotReady = errors.New("endpoint isn't ready")

// checkServes reports whether endpoint serves only entity and is ready to serve,
// failing when it doesn't.
func checkServes(endpoint *servingEndpoint, entity servedEntity) (bool, error) {
	name := textutil.EscapeControlOneLine(endpoint.Name)
	if !servesOnly(currentEntities(endpoint), entity) {
		// checkTookCommand reports this first, unless the endpoint didn't show what
		// it took when that read it.
		if servesAsRegistered(currentEntities(endpoint), entity) {
			return false, errCommandLeftOut(name, entity)
		}
		return false, fmt.Errorf("endpoint %s was changed to serve %s while air serve waited for it", name, describeEntities(currentEntities(endpoint)))
	}
	if endpoint.State == nil || endpoint.State.Ready != serving.EndpointStateReadyReady {
		// A dedicated endpoint has no logs, so its pointer names its events only.
		pointer := "; check its events and logs in the Serving UI"
		if entity.Dedicated != nil {
			pointer = ". Check its events in the Serving UI"
		}
		return false, withCode(codeEndpointNotReady, false, fmt.Errorf("%w: endpoint %s serves version %s of %s but isn't ready%s", errEndpointNotReady, name, entity.EntityVersion, entity.EntityName, pointer))
	}
	return true, nil
}

func updating(endpoint *servingEndpoint) bool {
	return endpoint.State != nil && endpoint.State.ConfigUpdate == serving.EndpointStateConfigUpdateInProgress
}

func currentEntities(endpoint *servingEndpoint) []observedEntity {
	if endpoint.Config == nil {
		return nil
	}
	return endpoint.Config.ServedEntities
}

func pendingEntities(endpoint *servingEndpoint) []observedEntity {
	if endpoint.PendingConfig == nil {
		return nil
	}
	return endpoint.PendingConfig.ServedEntities
}

// describeEntities names served entities for an error, e.g. "version 2 of a.b.c".
func describeEntities(served []observedEntity) string {
	if len(served) == 0 {
		return "nothing"
	}
	names := make([]string, 0, len(served))
	for _, s := range served {
		name := textutil.EscapeControlOneLine(s.EntityName)
		if s.EntityVersion == "" {
			names = append(names, name)
			continue
		}
		names = append(names, fmt.Sprintf("version %s of %s", textutil.EscapeControlOneLine(s.EntityVersion), name))
	}
	return strings.Join(names, " and ")
}

// servesOnly reports whether served is exactly entity. A dedicated entity must match
// its units and compute profile; any other must match its workload type, concurrency
// range and scale-to-zero setting, and have only the environment variables air serve
// sets: the one that carries entity's command, when it has one.
func servesOnly(served []observedEntity, entity servedEntity) bool {
	if len(served) != 1 {
		return false
	}
	s := served[0]
	// Unity Catalog names are case-insensitive, and the endpoint reports them as
	// Unity Catalog stores them.
	if !strings.EqualFold(s.EntityName, entity.EntityName) || s.EntityVersion != entity.EntityVersion {
		return false
	}
	if entity.Dedicated != nil {
		return s.ProvisionedModelUnits == entity.Dedicated.ProvisionedModelUnits && s.ComputeProfile == entity.Dedicated.ComputeProfile
	}
	// Where GPU APIs are off, the endpoint reports a CPU entity without its workload
	// type, the API's default.
	workloadType := s.WorkloadType
	if workloadType == "" {
		workloadType = workloadTypeCPU
	}
	return workloadType == entity.Serving.WorkloadType &&
		s.MinProvisionedConcurrency == entity.Serving.MinConcurrency &&
		s.MaxProvisionedConcurrency == entity.Serving.MaxConcurrency &&
		s.ScaleToZeroEnabled == entity.Serving.ScaleToZero &&
		maps.Equal(s.EnvironmentVars, entity.environmentVars())
}

// untilDeadline is the timeout of a poll: the time left before ctx's deadline,
// which air serve sets from --timeout. Without a deadline it is negative, with which
// retries.Poll waits until ctx is done.
func untilDeadline(ctx context.Context) time.Duration {
	deadline, ok := ctx.Deadline()
	if !ok {
		return -1
	}
	return time.Until(deadline)
}

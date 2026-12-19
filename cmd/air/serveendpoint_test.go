package aircmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEndpoints is a stateful fake of the serving endpoints API for one endpoint.
// A create or config update is applied at once, and the endpoint then reports
// finalState (READY and NOT_UPDATING unless a test sets otherwise).
type fakeEndpoints struct {
	t          *testing.T
	mu         sync.Mutex
	endpoint   *servingEndpoint
	finalState serving.EndpointState
	// writes names every create and config update: "create" and "update" for serving
	// compute, "create dedicated" and "update dedicated" for dedicated compute.
	writes []string
	// rawWrites holds the body of every create and config update, as sent.
	rawWrites []string
	// gets counts the GETs of an existing endpoint. Those numbered in failOnGets
	// answer 500, those in cutOffOnGets end mid-body, and from readyAfterGets on
	// (when set) the endpoint is ready.
	gets           int
	failOnGets     map[int]bool
	cutOffOnGets   map[int]bool
	readyAfterGets int
	// onRead, when set, is called with the number of each GET of the endpoint, under the
	// fake's lock, before it answers: a test can change the endpoint between reads.
	onRead func(read int)
	// pendingUpdates makes a config update pending, in progress and started now, as the
	// server reports an update that is under way; otherwise it replaces the current config.
	pendingUpdates bool
	// failure, when set, is why every create and config update fails: what it was
	// deploying goes to the pending config, with this reason in its state, and the
	// current config stays as it was. deployFails makes them fail the same way with
	// no reason, as a dedicated endpoint's update does.
	failure     string
	deployFails bool
	// dropsVars makes every create and config update leave out the entities'
	// environment variables, as a workspace does with a command it doesn't take.
	dropsVars bool
	// events is what the events read answers with, in the order given. eventsRaw, when
	// set, is the body it answers with instead; eventsFail answers it with an error, and
	// eventsDelay holds it back until the request is abandoned. eventReads counts the reads.
	events      []fakeEvent
	eventsRaw   string
	eventsFail  bool
	eventsDelay time.Duration
	// onEvents, when set, runs as the events read arrives, and the read then waits until the
	// client has given up on it.
	onEvents   func()
	eventReads int
	// failAfterGets, when set, makes the endpoint's update fail from that GET on: a
	// pending update the endpoint is making fails while air serve waits for it.
	failAfterGets int
	// serviceLog is the body the service log read answers with, and an error when it
	// is nil; logsFail answers it with an error. logNames holds the served name of each read.
	serviceLog *string
	logsFail   bool
	logsDelay  time.Duration
	// onLogs, when set, runs as the service log read arrives, and the read then waits until the
	// client has given up on it.
	onLogs   func()
	logNames []string
}

// fakeEvent is an event the events read answers with, written at timestamp (milliseconds
// since the Unix epoch) for configVersion.
type fakeEvent struct {
	eventType     string
	message       string
	timestamp     int64
	configVersion int
}

// withDeadline returns the test's context with a deadline, which the model
// commands always set from --timeout.
func withDeadline(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(fastRetries(t.Context()), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func newFakeEndpoints(t *testing.T, existing *servingEndpoint) *fakeEndpoints {
	return &fakeEndpoints{
		t:          t,
		endpoint:   existing,
		finalState: serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating},
	}
}

// waitUntilAbandoned holds a request its client has given up on, so the client's read fails
// rather than being answered. The wait is bounded, so a client that never gives up can't hang
// the test.
func waitUntilAbandoned(r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(10 * time.Second):
	}
}

func (f *fakeEndpoints) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == servingEndpointsPath:
		var req serving.CreateServingEndpoint
		if !f.decode(w, r, &req) {
			return
		}
		f.writes = append(f.writes, "create")
		var entities []observedEntity
		for _, e := range req.Config.ServedEntities {
			entities = append(entities, observeServing(e))
		}
		f.endpoint = &servingEndpoint{Name: req.Name, State: &f.finalState}
		f.deploy(entities)
	case r.Method == http.MethodPost && r.URL.Path == dedicatedEndpointsPath:
		var req dedicatedEndpointRequest
		if !f.decode(w, r, &req) {
			return
		}
		f.writes = append(f.writes, "create dedicated")
		f.endpoint = &servingEndpoint{Name: req.Name, State: &f.finalState}
		f.deploy(observeDedicated(req.Config.ServedEntities))
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, dedicatedEndpointsPath+"/"):
		var req dedicatedEndpointUpdate
		if !f.decode(w, r, &req) {
			return
		}
		// As the server does, which reads the entities from the request's config.
		if len(req.Config.ServedEntities) == 0 {
			http.Error(w, `{"error_code": "INVALID_PARAMETER_VALUE", "message": "config is required for dedicated inference"}`, http.StatusBadRequest)
			return
		}
		if f.updateConflicts(w) {
			return
		}
		f.writes = append(f.writes, "update dedicated")
		f.deploy(observeDedicated(req.Config.ServedEntities))
		f.endpoint.State = &f.finalState
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/config"):
		var req serving.EndpointCoreConfigInput
		if !f.decode(w, r, &req) {
			return
		}
		if f.updateConflicts(w) {
			return
		}
		f.writes = append(f.writes, "update")
		var entities []observedEntity
		for _, e := range req.ServedEntities {
			entities = append(entities, observeServing(e))
		}
		if f.pendingUpdates {
			for i := range entities {
				entities[i].State = &serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentCreating, DeploymentStateMessage: "Deploying served entities."}
			}
			f.endpoint.PendingConfig = &endpointConfig{ServedEntities: entities, StartTime: time.Now().UnixMilli()}
		} else {
			f.deploy(entities)
		}
		f.endpoint.State = &f.finalState
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events"):
		f.eventReads++
		if f.onEvents != nil {
			f.onEvents()
			waitUntilAbandoned(r)
		}
		if f.eventsDelay > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(f.eventsDelay):
			}
		}
		if f.eventsFail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "Something went wrong."}`))
			return
		}
		if f.eventsRaw != "" {
			_, _ = w.Write([]byte(f.eventsRaw))
			return
		}
		var events endpointEvents
		for _, event := range f.events {
			events.Events = append(events.Events, endpointEvent{ConfigVersion: eventConfigVersion(event.configVersion), EventType: event.eventType, Message: event.message, Timestamp: event.timestamp})
		}
		assert.NoError(f.t, json.NewEncoder(w).Encode(events))
		return
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/served-models/") && strings.HasSuffix(r.URL.Path, "/logs"):
		parts := strings.Split(r.URL.Path, "/")
		f.logNames = append(f.logNames, parts[len(parts)-2])
		if f.onLogs != nil {
			f.onLogs()
			waitUntilAbandoned(r)
		}
		if f.logsDelay > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(f.logsDelay):
			}
		}
		if f.logsFail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "Something went wrong."}`))
			return
		}
		if f.serviceLog == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code": "NOT_FOUND", "message": "No API found."}`))
			return
		}
		assert.NoError(f.t, json.NewEncoder(w).Encode(serving.ServerLogsResponse{Logs: *f.serviceLog}))
		return
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, servingEndpointsPath+"/"):
		if f.endpoint != nil {
			f.gets++
			if f.onRead != nil {
				f.onRead(f.gets)
			}
			if f.failAfterGets > 0 && f.gets >= f.failAfterGets && updating(f.endpoint) {
				f.endpoint.State = &serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
			}
			if f.failOnGets[f.gets] {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "Something went wrong."}`))
				return
			}
			if f.cutOffOnGets[f.gets] {
				// The server closes a connection whose handler wrote less than it
				// declared, so the client's read of the body ends early.
				w.Header().Set("Content-Length", "1000")
				_, _ = w.Write([]byte(`{"name": "qwen-chat"`))
				return
			}
			if f.readyAfterGets > 0 && f.gets >= f.readyAfterGets {
				f.endpoint.State = &readyState
			}
		}
		if f.endpoint == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "Endpoint not found"}`))
			return
		}
	default:
		_, _ = w.Write([]byte(`{}`))
		return
	}
	assert.NoError(f.t, json.NewEncoder(w).Encode(f.endpoint))
}

// deploy applies a create or config update of entities: they become the endpoint's
// config, or, when failure is set, its pending config with the reason.
func (f *fakeEndpoints) deploy(entities []observedEntity) {
	if f.dropsVars {
		for i := range entities {
			entities[i].EnvironmentVars = nil
		}
	}
	if f.failure == "" && !f.deployFails {
		f.endpoint.Config = &endpointConfig{ServedEntities: entities}
		f.endpoint.PendingConfig = nil
		return
	}
	for i := range entities {
		entities[i].State = &serving.ServedModelState{
			Deployment:             serving.ServedModelStateDeploymentDeploymentFailed,
			DeploymentStateMessage: f.failure,
		}
	}
	f.endpoint.PendingConfig = &endpointConfig{ServedEntities: entities}
}

// updateConflicts answers a config update that arrives while the endpoint is updating.
func (f *fakeEndpoints) updateConflicts(w http.ResponseWriter) bool {
	if !updating(f.endpoint) {
		return false
	}
	w.WriteHeader(http.StatusConflict)
	_, _ = w.Write([]byte(`{"error_code": "RESOURCE_CONFLICT", "message": "The endpoint is being updated."}`))
	return true
}

// decode reads a request body into v, failing the request (not the handler
// goroutine) when it can't.
func (f *fakeEndpoints) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, err := io.ReadAll(r.Body)
	if !assert.NoError(f.t, err) || !assert.NoError(f.t, json.Unmarshal(raw, v)) {
		w.WriteHeader(http.StatusInternalServerError)
		return false
	}
	f.rawWrites = append(f.rawWrites, string(raw))
	return true
}

// observeServing is a served entity with serving compute, as the endpoint reports it.
func observeServing(e serving.ServedEntityInput) observedEntity {
	return observedEntity{
		Name:                      servedName(e.EntityName, e.EntityVersion),
		EntityName:                e.EntityName,
		EntityVersion:             e.EntityVersion,
		WorkloadType:              string(e.WorkloadType),
		MinProvisionedConcurrency: e.MinProvisionedConcurrency,
		MaxProvisionedConcurrency: e.MaxProvisionedConcurrency,
		ScaleToZeroEnabled:        e.ScaleToZeroEnabled,
		EnvironmentVars:           e.EnvironmentVars,
	}
}

// observeDedicated are dedicated served entities, as the endpoint reports them. The
// server names none, since air serve sends none and a dedicated entity has no name.
func observeDedicated(entities []dedicatedServedEntity) []observedEntity {
	var out []observedEntity
	for _, e := range entities {
		out = append(out, observedEntity{
			EntityName:            e.EntityName,
			EntityVersion:         e.EntityVersion,
			ProvisionedModelUnits: e.ProvisionedModelUnits,
			ComputeProfile:        e.ComputeProfile,
		})
	}
	return out
}

// servedName is the name the server gives a served entity of serving compute that air
// serve sends without one: the last part of the model's Unity Catalog name, and its
// version.
func servedName(entityName, version string) string {
	return entityName[strings.LastIndex(entityName, ".")+1:] + "-" + version
}

// observe is entity as the endpoint reports it once it serves it.
func observe(entity servedEntity) observedEntity {
	if entity.Dedicated != nil {
		return observedEntity{
			EntityName:            entity.EntityName,
			EntityVersion:         entity.EntityVersion,
			ProvisionedModelUnits: entity.Dedicated.ProvisionedModelUnits,
			ComputeProfile:        entity.Dedicated.ComputeProfile,
		}
	}
	return observedEntity{
		Name:                      servedName(entity.EntityName, entity.EntityVersion),
		EntityName:                entity.EntityName,
		EntityVersion:             entity.EntityVersion,
		WorkloadType:              entity.Serving.WorkloadType,
		MinProvisionedConcurrency: entity.Serving.MinConcurrency,
		MaxProvisionedConcurrency: entity.Serving.MaxConcurrency,
		ScaleToZeroEnabled:        entity.Serving.ScaleToZero,
		EnvironmentVars:           entity.environmentVars(),
	}
}

func (f *fakeEndpoints) start() *httptest.Server {
	srv := httptest.NewServer(f)
	f.t.Cleanup(srv.Close)
	return srv
}

// testEntity is a version of the test model on serving compute: one or two replicas
// of GPU_MEDIUM.
func testEntity(version string) servedEntity {
	return servedEntity{
		EntityName:    "main.models.qwen",
		EntityVersion: version,
		Serving:       servingCompute{WorkloadType: "GPU_MEDIUM", MinConcurrency: 4, MaxConcurrency: 8},
	}
}

// testDedicatedEntity is a version of the test model on dedicated compute.
func testDedicatedEntity(version string) servedEntity {
	return servedEntity{
		EntityName:    "main.models.qwen",
		EntityVersion: version,
		Dedicated:     &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 600},
	}
}

func endpointServing(entity servedEntity, state serving.EndpointState) *servingEndpoint {
	return &servingEndpoint{
		Name:   "qwen-chat",
		Config: &endpointConfig{ServedEntities: []observedEntity{observe(entity)}},
		State:  &state,
	}
}

var readyState = serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating}

func TestServeOnEndpointCreatesAMissingEndpoint(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	srv := fake.start()

	ready, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	require.NoError(t, err)
	assert.True(t, ready)
	assert.Equal(t, []string{"create"}, fake.writes)
	assert.Equal(t, "3", fake.endpoint.Config.ServedEntities[0].EntityVersion)
}

func TestServeOnEndpointWithoutWatchReturnsOnceAccepted(t *testing.T) {
	tests := []struct {
		name       string
		existing   *servingEndpoint
		wantWrites []string
	}{
		{
			name:       "a missing endpoint",
			wantWrites: []string{"create"},
		},
		{
			name:       "another version",
			existing:   endpointServing(testEntity("2"), readyState),
			wantWrites: []string{"update"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, tt.existing)
			srv := fake.start()
			polls := 0
			ready, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), false, nil, nil, func(*servingEndpoint, bool) { polls++ })
			require.NoError(t, err)
			assert.False(t, ready)
			assert.Equal(t, tt.wantWrites, fake.writes)
			assert.Zero(t, polls, "nothing is waited for")
		})
	}
}

func TestServeOnEndpointWithoutWatchDoesntWaitForItsOwnPendingUpdate(t *testing.T) {
	existing := endpointServing(testEntity("2"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("3"))}}
	fake := newFakeEndpoints(t, existing)
	srv := fake.start()

	ready, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), false, nil, nil, nil)
	require.NoError(t, err)
	assert.False(t, ready)
	assert.Empty(t, fake.writes)
}

func TestServeOnEndpointWithoutWatchReportsAServedVersion(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("3"), readyState))
	srv := fake.start()

	ready, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), false, nil, nil, nil)
	require.NoError(t, err)
	assert.True(t, ready)
	assert.Empty(t, fake.writes)
}

func TestServeOnEndpointRefusesAnotherModelBeforeWaitingBehindItsUpdate(t *testing.T) {
	other := testEntity("5")
	other.EntityName = "main.models.llama"
	existing := endpointServing(other, serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(other)}}
	fake := newFakeEndpoints(t, existing)
	srv := fake.start()

	polls := 0
	behindUpdate := func(*servingEndpoint) {
		assert.Fail(t, "the endpoint is refused, so nothing waits behind its update")
	}
	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), false, behindUpdate, nil, func(*servingEndpoint, bool) { polls++ })
	assert.ErrorContains(t, err, "endpoint qwen-chat serves version 5 of main.models.llama")
	assert.Zero(t, polls)
	assert.Empty(t, fake.writes)
}

func TestServeOnEndpointUpdatesOnceAnotherUpdateFails(t *testing.T) {
	existing := endpointServing(testEntity("1"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("2"))}}
	fake := newFakeEndpoints(t, existing)
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, func(endpoint *servingEndpoint, _ bool) {
		// The other update fails after the first poll, which frees the endpoint.
		if updating(endpoint) {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			fake.endpoint = endpointServing(testEntity("1"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed})
		}
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"update"}, fake.writes)
	assert.Equal(t, "3", fake.endpoint.Config.ServedEntities[0].EntityVersion)
}

func TestServeOnEndpointUpdatesAnotherVersion(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	srv := fake.start()

	behindUpdate := func(*servingEndpoint) {
		assert.Fail(t, "the endpoint isn't updating")
	}
	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, behindUpdate, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"update"}, fake.writes)
}

func TestServeOnEndpointCallsBeforeUpdateOnlyBeforeAnUpdate(t *testing.T) {
	tests := []struct {
		name        string
		existing    *servingEndpoint
		wantVersion []string
	}{
		{
			name:        "an endpoint serving another version",
			existing:    endpointServing(testEntity("2"), readyState),
			wantVersion: []string{"2"},
		},
		{
			name: "a missing endpoint",
		},
		{
			name:     "an endpoint already serving the version",
			existing: endpointServing(testEntity("3"), readyState),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, tt.existing)
			srv := fake.start()

			var seen []string
			beforeUpdate := func(endpoint *servingEndpoint) {
				// The update hasn't been sent yet.
				assert.Empty(t, fake.writes)
				for _, served := range currentEntities(endpoint) {
					seen = append(seen, served.EntityVersion)
				}
			}
			_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, beforeUpdate, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.wantVersion, seen)
		})
	}
}

func TestUntilDeadline(t *testing.T) {
	// Without a deadline, a negative timeout makes retries.Poll wait until the
	// context is done.
	assert.Negative(t, untilDeadline(t.Context()))

	ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	left := untilDeadline(ctx)
	assert.Positive(t, left)
	assert.LessOrEqual(t, left, time.Hour)
}

func TestServeOnEndpointUpdatesChangedCompute(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("3"), readyState))
	srv := fake.start()
	entity := testEntity("3")
	entity.Serving.MaxConcurrency = 16

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"update"}, fake.writes)
}

// resizedEntity is version on other compute than testEntity's: two fixed replicas.
func resizedEntity(version string) servedEntity {
	entity := testEntity(version)
	entity.Serving = servingCompute{WorkloadType: "GPU_MEDIUM", MinConcurrency: 8, MaxConcurrency: 8}
	return entity
}

// A config that names no compute moves the endpoint to the version and leaves the
// compute it has, which someone sized on purpose.
func TestServeOnEndpointKeepsTheComputeOfAnEndpointThatExists(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(resizedEntity("2"), readyState))
	srv := fake.start()
	entity := testEntity("3")
	entity.KeepCompute = true

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"update"}, fake.writes)
	assert.Equal(t, []observedEntity{observe(resizedEntity("3"))}, fake.endpoint.Config.ServedEntities)

	// The version is served now, so serving it again changes nothing, though the
	// default compute isn't what the endpoint has.
	_, err = serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"update"}, fake.writes)
}

func TestServeOnEndpointKeepsTheModelUnitsOfADedicatedEndpoint(t *testing.T) {
	small := testDedicatedEntity("2")
	small.Dedicated.ProvisionedModelUnits = 33
	fake := newFakeEndpoints(t, endpointServing(small, readyState))
	srv := fake.start()
	entity := testDedicatedEntity("3")
	entity.KeepCompute = true

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"update dedicated"}, fake.writes)
	require.Len(t, fake.rawWrites, 1)
	assert.JSONEq(t, `{"config": {"served_entities": [{"entity_name": "main.models.qwen", "entity_version": "3", "provisioned_model_units": 33, "compute_profile": "COMPUTE_PROFILE_LOW_LATENCY"}]}}`, fake.rawWrites[0])

	_, err = serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.NoError(t, err)
	assert.Len(t, fake.writes, 1)
}

// An update to the version that an earlier air serve started on other compute is
// the one to wait for, not one to replace.
func TestServeOnEndpointWaitsForAPendingUpdateOnOtherCompute(t *testing.T) {
	existing := endpointServing(resizedEntity("2"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(resizedEntity("3"))}}
	fake := newFakeEndpoints(t, existing)
	srv := fake.start()
	entity := testEntity("3")
	entity.KeepCompute = true

	behindUpdate := func(*servingEndpoint) {
		assert.Fail(t, "the update in progress is to this version, not another")
	}
	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, behindUpdate, nil, func(*servingEndpoint, bool) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.endpoint = endpointServing(resizedEntity("3"), readyState)
	})
	require.NoError(t, err)
	assert.Empty(t, fake.writes)
}

func TestWithComputeOf(t *testing.T) {
	keep := testEntity("3")
	keep.KeepCompute = true
	resized := resizedEntity("3")
	resized.KeepCompute = true
	onCPU := servedEntity{EntityName: "main.models.qwen", EntityVersion: "3", Serving: servingCompute{WorkloadType: "CPU", MinConcurrency: 4, MaxConcurrency: 4}, KeepCompute: true}
	onGPU := onCPU
	onGPU.Serving = resized.Serving
	dedicated := testDedicatedEntity("3")
	dedicated.KeepCompute = true
	small := dedicated
	small.Dedicated = &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 33}

	otherCase := observe(resizedEntity("2"))
	otherCase.EntityName = "Main.Models.Qwen"
	otherModel := observe(resizedEntity("2"))
	otherModel.EntityName = "main.models.other"
	scaledToZero := observe(resizedEntity("2"))
	scaledToZero.MinProvisionedConcurrency, scaledToZero.ScaleToZeroEnabled = 0, true
	toZero := resized
	toZero.Serving.MinConcurrency, toZero.Serving.ScaleToZero = 0, true
	command := keep
	command.FixedReplicas = true
	resizedCommand := resized
	resizedCommand.FixedReplicas = true

	tests := []struct {
		name    string
		entity  servedEntity
		served  []observedEntity
		want    servedEntity
		wantErr string
	}{
		{
			name:   "the endpoint's replicas",
			entity: keep,
			served: []observedEntity{observe(resizedEntity("2"))},
			want:   resized,
		},
		{
			name:   "a name in another case",
			entity: keep,
			served: []observedEntity{otherCase},
			want:   resized,
		},
		{
			name:   "an endpoint that scales to zero",
			entity: keep,
			served: []observedEntity{scaledToZero},
			want:   toZero,
		},
		{
			name:   "a GPU endpoint for a version whose default is CPU",
			entity: onCPU,
			served: []observedEntity{observe(resizedEntity("2"))},
			want:   onGPU,
		},
		{
			name:   "the endpoint's model units",
			entity: dedicated,
			served: []observedEntity{{EntityName: "main.models.qwen", EntityVersion: "2", ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 33}},
			want:   small,
		},
		{
			name:   "a config that names compute",
			entity: testEntity("3"),
			served: []observedEntity{observe(resizedEntity("2"))},
			want:   testEntity("3"),
		},
		{
			name:   "nothing served yet",
			entity: keep,
			want:   keep,
		},
		{
			name:   "another model, which air serve refuses elsewhere",
			entity: keep,
			served: []observedEntity{otherModel},
			want:   keep,
		},
		{
			name:   "two entities, which air serve refuses elsewhere",
			entity: keep,
			served: []observedEntity{observe(resizedEntity("1")), observe(resizedEntity("2"))},
			want:   keep,
		},
		{
			name:    "an endpoint sized by a workload size",
			entity:  keep,
			served:  []observedEntity{{EntityName: "main.models.qwen", EntityVersion: "2", WorkloadType: "GPU_MEDIUM"}},
			wantErr: "endpoint qwen-chat isn't sized in replicas, so its compute can't be kept: set compute.gpu to say what it should serve on",
		},
		{
			name:    "a CPU endpoint for a version that needs a GPU",
			entity:  keep,
			served:  []observedEntity{{EntityName: "main.models.qwen", EntityVersion: "2", MinProvisionedConcurrency: 4, MaxProvisionedConcurrency: 4}},
			wantErr: "endpoint qwen-chat serves on CPU, and this version needs a GPU, so the endpoint's compute can't be kept: set compute.gpu to say what it should serve on",
		},
		{
			name:    "a range for a version served by its command",
			entity:  command,
			served:  []observedEntity{observe(testEntity("2"))},
			wantErr: "endpoint qwen-chat scales between 1 and 2 replicas, and this version is served by its command, which Model Serving runs on a fixed number of replicas, so the endpoint's compute can't be kept: set compute.gpu to the count it should serve on",
		},
		{
			name:   "a fixed count for a version served by its command",
			entity: command,
			served: []observedEntity{observe(resizedEntity("2"))},
			want:   resizedCommand,
		},
		{
			name:    "a dedicated endpoint without its units",
			entity:  dedicated,
			served:  []observedEntity{{EntityName: "main.models.qwen", ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY"}},
			wantErr: "endpoint qwen-chat doesn't report its model units, so they can't be kept: set compute.model_units to say what it should serve on",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.entity.withComputeOf("qwen-chat", tt.served)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// Falling back to the default compute would resize the endpoint, so air serve asks
// for compute and sends nothing.
func TestServeOnEndpointRefusesWhenItCannotKeepTheCompute(t *testing.T) {
	sized := &servingEndpoint{
		Name:   "qwen-chat",
		Config: &endpointConfig{ServedEntities: []observedEntity{{EntityName: "main.models.qwen", EntityVersion: "2", WorkloadType: "GPU_MEDIUM"}}},
		State:  &readyState,
	}
	fake := newFakeEndpoints(t, sized)
	srv := fake.start()
	entity := testEntity("3")
	entity.KeepCompute = true

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.ErrorContains(t, err, "endpoint qwen-chat isn't sized in replicas")
	code, retryable := modelErrorCode(err)
	assert.Equal(t, codeInvalidArgs, code)
	assert.False(t, retryable)
	assert.Empty(t, fake.writes)
}

func TestServeOnEndpointLeavesAServedVersion(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("3"), readyState))
	srv := fake.start()
	// Unity Catalog reports names lowercased.
	entity := testEntity("3")
	entity.EntityName = "Main.Models.Qwen"

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", entity, true, nil, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, fake.writes)
}

func TestServeOnEndpointCreatesADedicatedEndpoint(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	srv := fake.start()

	ready, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	require.NoError(t, err)
	assert.True(t, ready)
	assert.Equal(t, []string{"create dedicated"}, fake.writes)
	assert.Equal(t, "COMPUTE_PROFILE_LOW_LATENCY", fake.endpoint.Config.ServedEntities[0].ComputeProfile)
	require.Len(t, fake.rawWrites, 1)
	assert.JSONEq(t, `{
		"name": "qwen-chat",
		"config": {"served_entities": [{
			"entity_name": "main.models.qwen",
			"entity_version": "3",
			"provisioned_model_units": 600,
			"compute_profile": "COMPUTE_PROFILE_LOW_LATENCY"
		}]}
	}`, fake.rawWrites[0])
}

func TestServeOnEndpointUpdatesADedicatedEndpointWhenItsCapacityChanges(t *testing.T) {
	tests := []struct {
		name     string
		entity   servedEntity
		wantBody string
	}{
		{
			name:     "units",
			entity:   servedEntity{EntityName: "main.models.qwen", EntityVersion: "3", Dedicated: &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_LOW_LATENCY", ProvisionedModelUnits: 900}},
			wantBody: `{"config": {"served_entities": [{"entity_name": "main.models.qwen", "entity_version": "3", "provisioned_model_units": 900, "compute_profile": "COMPUTE_PROFILE_LOW_LATENCY"}]}}`,
		},
		{
			name:     "profile",
			entity:   servedEntity{EntityName: "main.models.qwen", EntityVersion: "3", Dedicated: &dedicatedCompute{ComputeProfile: "COMPUTE_PROFILE_FAST", ProvisionedModelUnits: 600}},
			wantBody: `{"config": {"served_entities": [{"entity_name": "main.models.qwen", "entity_version": "3", "provisioned_model_units": 600, "compute_profile": "COMPUTE_PROFILE_FAST"}]}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, endpointServing(testDedicatedEntity("3"), readyState))
			srv := fake.start()

			_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", tt.entity, true, nil, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, []string{"update dedicated"}, fake.writes)
			require.Len(t, fake.rawWrites, 1)
			assert.JSONEq(t, tt.wantBody, fake.rawWrites[0])
		})
	}
}

func TestServeOnEndpointLeavesADedicatedVersion(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testDedicatedEntity("3"), readyState))
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, fake.writes)
}

func TestServeOnEndpointRefusesToChangeAnEndpointsKind(t *testing.T) {
	tests := []struct {
		name     string
		existing servedEntity
		entity   servedEntity
		wantErr  string
	}{
		{
			name:     "serving compute to dedicated",
			existing: testEntity("3"),
			entity:   testDedicatedEntity("3"),
			wantErr:  "endpoint qwen-chat serves on serving compute, and this version is served on dedicated compute",
		},
		{
			name:     "dedicated to serving compute",
			existing: testDedicatedEntity("3"),
			entity:   testEntity("3"),
			wantErr:  "endpoint qwen-chat serves on dedicated compute, and this version is served on serving compute",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, endpointServing(tt.existing, readyState))
			srv := fake.start()

			_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", tt.entity, true, nil, nil, nil)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, fake.writes)
		})
	}
}

func TestServeOnEndpointWaitsForItsOwnPendingUpdate(t *testing.T) {
	existing := endpointServing(testEntity("2"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("3"))}}
	fake := newFakeEndpoints(t, existing)
	srv := fake.start()

	polls := 0
	behindUpdate := func(*servingEndpoint) {
		assert.Fail(t, "the update in progress is to this version, not another")
	}
	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, behindUpdate, nil, func(*servingEndpoint, bool) {
		// The pending update finishes after the first poll.
		polls++
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.endpoint = endpointServing(testEntity("3"), readyState)
	})
	require.NoError(t, err)
	assert.Empty(t, fake.writes)
	assert.Positive(t, polls)
}

func TestServeOnEndpointWaitsForAnotherUpdateBeforeUpdating(t *testing.T) {
	existing := endpointServing(testEntity("1"), serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress})
	existing.PendingConfig = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("2"))}}
	fake := newFakeEndpoints(t, existing)
	srv := fake.start()

	var behind []string
	behindUpdate := func(endpoint *servingEndpoint) {
		// Called before the wait, with the update the endpoint is making.
		assert.Empty(t, fake.writes)
		behind = append(behind, describeEntities(pendingEntities(endpoint)))
	}
	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, behindUpdate, nil, func(endpoint *servingEndpoint, _ bool) {
		// The other update finishes after the first poll.
		if updating(endpoint) {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			fake.endpoint = endpointServing(testEntity("2"), readyState)
		}
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"version 2 of main.models.qwen"}, behind)
	assert.Equal(t, []string{"update"}, fake.writes)
	assert.Equal(t, "3", fake.endpoint.Config.ServedEntities[0].EntityVersion)
}

func TestServeOnEndpointRefusesToReplaceOtherEntities(t *testing.T) {
	other := testEntity("5")
	other.EntityName = "main.models.llama"
	split := endpointServing(testEntity("2"), readyState)
	split.Config.ServedEntities = append(split.Config.ServedEntities, observe(testEntity("1")))
	tests := []struct {
		name     string
		existing *servingEndpoint
		wantErr  string
	}{
		{
			name:     "another model",
			existing: endpointServing(other, readyState),
			wantErr:  "endpoint qwen-chat serves version 5 of main.models.llama, and air serve replaces only a single version of main.models.qwen",
		},
		{
			name:     "a traffic split",
			existing: split,
			wantErr:  "endpoint qwen-chat serves version 2 of main.models.qwen and version 1 of main.models.qwen",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, tt.existing)
			w := newTestWorkspaceClient(t, fake.start().URL)

			_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testEntity("3"), true, nil, nil, nil)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, fake.writes)
		})
	}
}

func TestServeOnEndpointWaitsThroughTransientFailures(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	// The endpoint starts over three polls, and the first GET of each fails: more
	// failures than one request may retry, spread over the wait.
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	fake.failOnGets = map[int]bool{1: true, 3: true, 5: true}
	fake.readyAfterGets = 6
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"create"}, fake.writes)
	assert.Equal(t, 6, fake.gets)
}

func TestServeOnEndpointWaitsThroughACutOffResponse(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.cutOffOnGets = map[int]bool{1: true}
	srv := fake.start()

	ready, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	require.NoError(t, err)
	assert.True(t, ready)
	assert.Equal(t, 2, fake.gets)
}

func TestServeOnEndpointReportsAFailedUpdate(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.ErrorContains(t, err, "the endpoint's update ended in UPDATE_FAILED\n\nCheck its events and logs in the Serving UI")
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "ENDPOINT_UPDATE_FAILED", code)
	assert.False(t, retryable)
}

func TestServeOnEndpointReportsWhyAnUpdateFailed(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.failure = "Model server crashed before it became ready (exit code 3).\nPlease see service logs.\x1b[31m"
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	require.Error(t, err)
	// The reason is the server's text: it's put on one line, with its control
	// characters escaped.
	assert.Equal(t, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3). Please see service logs.\\u001b[31m\n\n"+
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3\n"+
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3", err.Error())
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "ENDPOINT_UPDATE_FAILED", code)
	assert.False(t, retryable)
}

func TestServeOnEndpointReportsWhyAnUpdateOfAnEndpointFailed(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.failure = "Model server crashed before it became ready (exit code 3)."
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.ErrorContains(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).")
	assert.Equal(t, []string{"update"}, fake.writes)
	assert.Equal(t, "2", fake.endpoint.Config.ServedEntities[0].EntityVersion)
}

func TestServeOnEndpointNamesTheLogsOfAFailedUpdate(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.failure = "Model server crashed before it became ready (exit code 3)."
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"

	_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n"+
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p dev\n"+
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p dev")
}

// updateFailureOf is updateFailure of endpoint for entity, named qwen-chat, with the
// endpoint's events and service logs read from a fake of the endpoints API, under the
// profile dev.
func updateFailureOf(t *testing.T, fake *fakeEndpoints, endpoint *servingEndpoint, entity servedEntity, state serving.EndpointStateConfigUpdate) error {
	t.Helper()
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"
	e, err := newEndpointAPI(w)
	require.NoError(t, err)
	return updateFailure(withDeadline(t), e, "qwen-chat", endpoint, entity, state, "linux")
}

// nameless is endpoint with no name in the reply.
func nameless(endpoint *servingEndpoint) *servingEndpoint {
	endpoint.Name = ""
	return endpoint
}

// pendingOf is entity as a pending config of an endpoint reports it, in deployment, with
// message as the reason in its state.
func pendingOf(entity servedEntity, deployment serving.ServedModelStateDeployment, message string) *servingEndpoint {
	pending := observe(entity)
	pending.State = &serving.ServedModelState{Deployment: deployment, DeploymentStateMessage: message}
	return &servingEndpoint{Name: "qwen-chat", PendingConfig: &endpointConfig{ServedEntities: []observedEntity{pending}}}
}

func TestUpdateFailure(t *testing.T) {
	const noReason = "\n\nCheck its events and logs in the Serving UI"
	// A dedicated endpoint has no logs, so its error lists the events, which this fake has none of.
	const noEvents = "\n\nTo list its events, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events -p dev"
	const failed = serving.ServedModelStateDeploymentDeploymentFailed
	// The version is also served under its name, so the logs commands read that
	// version, not the failed one.
	servedAlready := pendingOf(testEntity("3"), failed, "Model server crashed.")
	servedAlready.Config = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("3"))}}
	// Without a reason, the endpoint has no message of its own to point at the logs.
	silent := pendingOf(testEntity("3"), failed, "")
	silent.Config = servedAlready.Config
	for _, tt := range []struct {
		name      string
		endpoint  *servingEndpoint
		entity    servedEntity
		state     serving.EndpointStateConfigUpdate
		message   string
		code      string
		retryable bool
	}{
		{
			name:     "the version's deployment failed",
			endpoint: pendingOf(testEntity("3"), failed, "Model server crashed."),
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message: "the endpoint's update ended in UPDATE_FAILED: Model server crashed.\n\n" +
				"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p dev\n" +
				"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p dev",
			code: "ENDPOINT_UPDATE_FAILED",
		},
		{
			// A served entity with no name has no logs commands to name.
			name: "the version's deployment failed with no name",
			endpoint: func() *servingEndpoint {
				unnamed := pendingOf(testEntity("3"), failed, "Model server crashed.")
				unnamed.PendingConfig.ServedEntities[0].Name = ""
				return unnamed
			}(),
			entity:  testEntity("3"),
			state:   serving.EndpointStateConfigUpdateUpdateFailed,
			message: "the endpoint's update ended in UPDATE_FAILED: Model server crashed." + noReason,
			code:    "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment failed, and the endpoint also serves it under the same name",
			endpoint: servedAlready,
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED: Model server crashed.\n\nCheck its events and logs in the Serving UI",
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the reason is for another version, left by an earlier update",
			endpoint: pendingOf(testEntity("2"), failed, "Model server crashed."),
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment failed without a reason, and the endpoint also serves it under the same name",
			endpoint: silent,
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// Such as no capacity, or a server that didn't start in time.
			name:     "the version's deployment was aborted",
			endpoint: pendingOf(testEntity("3"), serving.ServedModelStateDeploymentDeploymentAborted, "Model server crashed."),
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED: Model server crashed.",
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment was aborted without a reason",
			endpoint: pendingOf(testEntity("3"), serving.ServedModelStateDeploymentDeploymentAborted, ""),
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment hadn't ended",
			endpoint: pendingOf(testEntity("3"), serving.ServedModelStateDeploymentDeploymentCreating, "Model server crashed."),
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "no pending config",
			endpoint: &servingEndpoint{Name: "qwen-chat"},
			entity:   testEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// A dedicated endpoint has no logs, so its error lists its events. Without a
			// reason in its state, the events are all the error can say.
			name:     "a dedicated update that failed with no reason",
			endpoint: pendingOf(testDedicatedEntity("3"), failed, ""),
			entity:   testDedicatedEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noEvents,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// The commands name the endpoint the caller asked for, not the reply's name.
			name:     "a dedicated update whose reply names no endpoint",
			endpoint: nameless(pendingOf(testDedicatedEntity("3"), failed, "")),
			entity:   testDedicatedEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noEvents,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// The reason in the endpoint's state is kept, and the events follow it.
			name:     "a dedicated update that failed with a reason in its state",
			endpoint: pendingOf(testDedicatedEntity("3"), failed, "Model server crashed."),
			entity:   testDedicatedEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED: Model server crashed." + noEvents,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "a dedicated deployment was aborted without a reason",
			endpoint: pendingOf(testDedicatedEntity("3"), serving.ServedModelStateDeploymentDeploymentAborted, ""),
			entity:   testDedicatedEntity("3"),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noEvents,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// A canceled update is not the endpoint's failure report: a stop during the wait is
			// still the stop, and nothing is read for it.
			name:      "a dedicated update that was canceled",
			endpoint:  pendingOf(testDedicatedEntity("3"), serving.ServedModelStateDeploymentDeploymentAborted, ""),
			entity:    testDedicatedEntity("3"),
			state:     serving.EndpointStateConfigUpdateUpdateCanceled,
			message:   "the endpoint's update ended in UPDATE_CANCELED\n\nCheck its events in the Serving UI",
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
		{
			// Someone canceled the update, so sending it again can work.
			name:      "canceled",
			endpoint:  pendingOf(testEntity("3"), serving.ServedModelStateDeploymentDeploymentAborted, "Model server crashed."),
			entity:    testEntity("3"),
			state:     serving.EndpointStateConfigUpdateUpdateCanceled,
			message:   "the endpoint's update ended in UPDATE_CANCELED" + noReason,
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
	} {
		fake := newFakeEndpoints(t, tt.endpoint)
		err := updateFailureOf(t, fake, tt.endpoint, tt.entity, tt.state)
		assert.EqualError(t, err, tt.message, tt.name)
		code, retryable := modelErrorCode(err)
		assert.Equal(t, tt.code, code, tt.name)
		assert.Equal(t, tt.retryable, retryable, tt.name)
		assert.Equal(t, tt.code == codeEndpointUpdateFailed, isUpdateFailure(err), tt.name)
		if tt.state == serving.EndpointStateConfigUpdateUpdateCanceled {
			assert.Zero(t, fake.eventReads, tt.name)
		}
	}
}

func TestServedModelLogsHint(t *testing.T) {
	for _, tt := range []struct {
		name    string
		goos    string
		profile string
		want    string
	}{
		{
			name:    "a POSIX shell quotes a profile with a space",
			goos:    "linux",
			profile: "my dev",
			want: "To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p 'my dev'\n" +
				"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p 'my dev'",
		},
		{
			name:    "cmd.exe and PowerShell quote it in double quotes",
			goos:    "windows",
			profile: "my dev",
			want: "To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p \"my dev\"\n" +
				"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p \"my dev\"",
		},
		{
			// Stripping the character would name another profile, so no hint is printed.
			name:    "a profile with a control character gets no hint",
			goos:    "linux",
			profile: "dev\x1b[31m",
			want:    "",
		},
		{
			name:    "no profile",
			goos:    "linux",
			profile: "",
			want: "To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3\n" +
				"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3",
		},
		{
			// PowerShell expands $ inside double quotes, so no quoting keeps it literal.
			name:    "a profile cmd.exe and PowerShell can't quote gets no hint",
			goos:    "windows",
			profile: "dev$1",
			want:    "",
		},
	} {
		assert.Equal(t, tt.want, servedModelLogsHint(tt.goos, tt.profile, "qwen-chat", "qwen-3"), tt.name)
	}
}

func TestServedModelLogsHintQuotesNames(t *testing.T) {
	for _, tt := range []struct {
		name     string
		goos     string
		endpoint string
		served   string
		want     string
	}{
		{
			name:     "a POSIX shell quotes an endpoint name with a space",
			goos:     "linux",
			endpoint: "qwen chat",
			served:   "qwen-3",
			want:     "To read the service logs, run:\n  databricks serving-endpoints logs 'qwen chat' qwen-3\nTo read the build logs, run:\n  databricks serving-endpoints build-logs 'qwen chat' qwen-3",
		},
		{
			name:     "a POSIX shell quotes a served name with a space",
			goos:     "linux",
			endpoint: "qwen-chat",
			served:   "qwen 3",
			want:     "To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat 'qwen 3'\nTo read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat 'qwen 3'",
		},
		{
			name:     "a POSIX shell escapes a single quote in a served name",
			goos:     "linux",
			endpoint: "qwen-chat",
			served:   "qwen'3",
			want:     "To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat 'qwen'\\''3'\nTo read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat 'qwen'\\''3'",
		},
		{
			name:     "cmd.exe and PowerShell quote an endpoint name with a space in double quotes",
			goos:     "windows",
			endpoint: "qwen chat",
			served:   "qwen-3",
			want:     "To read the service logs, run:\n  databricks serving-endpoints logs \"qwen chat\" qwen-3\nTo read the build logs, run:\n  databricks serving-endpoints build-logs \"qwen chat\" qwen-3",
		},
		{
			// PowerShell expands $ inside double quotes, so the name can't be printed safely.
			name:     "a served name cmd.exe and PowerShell can't quote gets no hint",
			goos:     "windows",
			endpoint: "qwen-chat",
			served:   "qwen$3",
			want:     "",
		},
		{
			name:     "a served name with a control character gets no hint",
			goos:     "linux",
			endpoint: "qwen-chat",
			served:   "qwen\x1b[31m3",
			want:     "",
		},
	} {
		assert.Equal(t, tt.want, servedModelLogsHint(tt.goos, "", tt.endpoint, tt.served), tt.name)
	}
}

func TestUpdateFailureWithoutLogsCommandsWhenTheProfileCannotBeQuoted(t *testing.T) {
	endpoint := pendingOf(testEntity("3"), serving.ServedModelStateDeploymentDeploymentFailed, "Model server crashed.")
	fake := newFakeEndpoints(t, endpoint)
	fake.serviceLog = new(string)
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev$1"
	e, err := newEndpointAPI(w)
	require.NoError(t, err)

	err = updateFailure(withDeadline(t), e, "qwen-chat", endpoint, testEntity("3"), serving.EndpointStateConfigUpdateUpdateFailed, "windows")
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed.\n\nCheck its events and logs in the Serving UI")
	// Without a hint, no log is read either.
	assert.Empty(t, fake.logNames)
}

func TestServeOnEndpointReportsAnEndpointThatIsNotReady(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("3"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating}))
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "endpoint isn't ready: endpoint qwen-chat serves version 3 of main.models.qwen but isn't ready; check its events and logs in the Serving UI")
}

// A dedicated endpoint has no logs, so the pointer names its events only.
func TestServeOnEndpointReportsADedicatedEndpointThatIsNotReady(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testDedicatedEntity("3"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating}))
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "endpoint isn't ready: endpoint qwen-chat serves version 3 of main.models.qwen but isn't ready. Check its events in the Serving UI")
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "ENDPOINT_NOT_READY", code)
	assert.False(t, retryable)
	assert.Equal(t, 0, fake.eventReads)
}

// The config version is display-only. A number or a quoted integer shows; any other value drops
// only that version, and the events still list.
func TestServeOnEndpointReadsAConfigVersionLeniently(t *testing.T) {
	for _, tt := range []struct {
		name    string
		version string
		line    string
	}{
		{
			name:    "a quoted integer",
			version: `"3"`,
			line:    "  2026-12-17T01:05:35Z  config version 3  Configuration deployment failed.",
		},
		{
			name:    "a value that isn't an integer",
			version: `"soon"`,
			line:    "  2026-12-17T01:05:35Z  Configuration deployment failed.",
		},
		{
			name:    "an object",
			version: `{"n": 3}`,
			line:    "  2026-12-17T01:05:35Z  Configuration deployment failed.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, nil)
			fake.deployFails = true
			fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
			fake.eventsRaw = fmt.Sprintf(`{"events": [{"event_type": "ENDPOINT_UPDATE_EVENT", "message": "Configuration deployment failed.", "timestamp": 1797469535000, "config_version": %s}]}`, tt.version)
			srv := fake.start()

			_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
			assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
				"Latest events on the endpoint, newest first:\n"+tt.line+"\n"+
				"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
		})
	}
}

// The events of a dedicated update that fails are listed newest first, whatever order the
// server gives them in, each with its time, and with the command that lists them again.
func TestServeOnEndpointListsTheEventsOfAFailedDedicatedUpdate(t *testing.T) {
	for _, tt := range []struct {
		name   string
		events []fakeEvent
	}{
		{
			name: "newest first",
			events: []fakeEvent{
				{eventType: "ENDPOINT_UPDATE_EVENT", message: "Configuration deployment failed.", timestamp: 1797469535000, configVersion: 3},
				{eventType: "ENDPOINT_MODEL_SCAN_EVENT", message: "Model preparation attempt failed during scan (EXAMPLE_CODE).", timestamp: 1797469534000, configVersion: 2},
			},
		},
		{
			name: "oldest first",
			events: []fakeEvent{
				{eventType: "ENDPOINT_MODEL_SCAN_EVENT", message: "Model preparation attempt failed during scan (EXAMPLE_CODE).", timestamp: 1797469534000, configVersion: 2},
				{eventType: "ENDPOINT_UPDATE_EVENT", message: "Configuration deployment failed.", timestamp: 1797469535000, configVersion: 3},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, nil)
			fake.deployFails = true
			fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
			fake.events = tt.events
			srv := fake.start()
			w := newTestWorkspaceClient(t, srv.URL)
			w.Config.Profile = "dev"

			_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
			assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
				"Latest events on the endpoint, newest first:\n"+
				"  2026-12-17T01:05:35Z  config version 3  Configuration deployment failed.\n"+
				"  2026-12-17T01:05:34Z  config version 2  Model preparation attempt failed during scan (EXAMPLE_CODE).\n"+
				"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events -p dev")
			code, retryable := modelErrorCode(err)
			assert.Equal(t, "ENDPOINT_UPDATE_FAILED", code)
			assert.False(t, retryable)
			assert.NotZero(t, fake.eventReads, "the events were read")
			assert.Empty(t, fake.logNames)
		})
	}
}

// At most maxEvents of the newest events are listed.
func TestServeOnEndpointListsOnlyTheNewestEvents(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.deployFails = true
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	var events []fakeEvent
	var want strings.Builder
	for i := range maxEvents + 2 {
		events = append(events, fakeEvent{eventType: "ENDPOINT_UPDATE_EVENT", message: fmt.Sprintf("Event %d.", i), timestamp: 1797469534000 + int64(i)*1000})
	}
	fake.events = events
	for i := maxEvents + 1; i >= 2; i-- {
		fmt.Fprintf(&want, "\n  2026-12-17T01:05:%02dZ  Event %d.", 34+i, i)
	}
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\nLatest events on the endpoint, newest first:"+want.String()+
		"\nTo list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
}

// An event of any type is listed, the generic one included.
func TestServeOnEndpointListsAGenericEvent(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.deployFails = true
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.events = []fakeEvent{{eventType: "ENDPOINT_UPDATE_EVENT", message: "Configuration deployment failed.", timestamp: 1797469535000}}
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
		"Latest events on the endpoint, newest first:\n  2026-12-17T01:05:35Z  Configuration deployment failed.\n"+
		"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
}

// The reason the endpoint's state gives is kept, and the events follow it.
func TestServeOnEndpointKeepsTheReasonOfADedicatedUpdate(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.deployFails = true
	fake.failure = "Model server crashed."
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.events = []fakeEvent{{eventType: "ENDPOINT_MODEL_SCAN_EVENT", message: "Model preparation attempt failed during scan (EXAMPLE_CODE).", timestamp: 1797469534000}}
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed.\n\n"+
		"Latest events on the endpoint, newest first:\n  2026-12-17T01:05:34Z  Model preparation attempt failed during scan (EXAMPLE_CODE).\n"+
		"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
}

// A resumed wait, for an update this run didn't send, lists the events too.
func TestServeOnEndpointListsTheEventsOfAResumedWait(t *testing.T) {
	pending := observe(testDedicatedEntity("3"))
	pending.State = &serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentFailed}
	fake := newFakeEndpoints(t, &servingEndpoint{
		Name:          "qwen-chat",
		State:         &serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress},
		PendingConfig: &endpointConfig{ServedEntities: []observedEntity{pending}},
	})
	fake.failAfterGets = 2
	fake.events = []fakeEvent{{eventType: "ENDPOINT_MODEL_SCAN_EVENT", message: "Model preparation attempt failed during scan (EXAMPLE_CODE).", timestamp: 1797469534000}}
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
		"Latest events on the endpoint, newest first:\n  2026-12-17T01:05:34Z  Model preparation attempt failed during scan (EXAMPLE_CODE).\n"+
		"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
	// The wait sent nothing: it only waited for the update another run sent.
	assert.Empty(t, fake.writes)
	assert.NotZero(t, fake.eventReads, "the events were read")
}

// When the events can't be read, decoded or are empty, the error gives only the command
// that lists them: it says nothing about reasons, and a failed read changes nothing else.
func TestServeOnEndpointPrintsOnlyTheCommandWhenTheEventsCannotBeRead(t *testing.T) {
	const command = "\n\nTo list its events, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events -p dev"
	for _, tt := range []struct {
		name   string
		events []fakeEvent
		raw    string
		fails  bool
	}{
		{
			name:  "the read fails",
			fails: true,
		},
		{
			name: "there are no events",
		},
		{
			name: "a field has an unexpected type",
			raw:  `{"events": [{"event_type": "ENDPOINT_UPDATE_EVENT", "message": "x", "timestamp": "soon"}]}`,
		},
		{
			name: "the body isn't JSON",
			raw:  `not json`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, nil)
			fake.deployFails = true
			fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
			fake.events = tt.events
			fake.eventsRaw = tt.raw
			fake.eventsFail = tt.fails
			srv := fake.start()
			w := newTestWorkspaceClient(t, srv.URL)
			w.Config.Profile = "dev"

			_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
			assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED"+command)
			code, retryable := modelErrorCode(err)
			assert.Equal(t, "ENDPOINT_UPDATE_FAILED", code)
			assert.False(t, retryable)
			assert.NotZero(t, fake.eventReads, "the events were read")
		})
	}
}

// A read of the events that runs past failureReadTimeout counts as failed: a slow read doesn't
// hold the error back.
func TestServeOnEndpointDoesNotWaitLongForSlowEvents(t *testing.T) {
	restore := failureReadTimeout
	failureReadTimeout = 200 * time.Millisecond
	t.Cleanup(func() { failureReadTimeout = restore })

	fake := newFakeEndpoints(t, nil)
	fake.deployFails = true
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.eventsDelay = time.Minute
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"

	start := time.Now()
	_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
		"To list its events, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events -p dev")
}

// A served version's service log is read with the same deadline: a slow log leaves the commands
// alone, as an unreadable one does.
func TestServeOnEndpointNamesNoLogLinesWhenTheLogIsSlow(t *testing.T) {
	restore := failureReadTimeout
	failureReadTimeout = 200 * time.Millisecond
	t.Cleanup(func() { failureReadTimeout = restore })

	fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	fake.deployFails = true
	fake.failure = "Model server crashed before it became ready (exit code 3)."
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	logs := "line"
	fake.serviceLog = &logs
	fake.logsDelay = time.Minute
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"

	start := time.Now()
	_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n"+
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p dev\n"+
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p dev")
}

// Event texts are on one line without control characters, and cut by characters, not bytes.
func TestServeOnEndpointCleansAndCutsEventTexts(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.deployFails = true
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.events = []fakeEvent{{
		eventType: "ENDPOINT_MODEL_SCAN_EVENT",
		message:   "\x1b[31mModel\tpreparation  failed\x1b[0m " + strings.Repeat("é", 250),
		timestamp: 1797469534000,
	}}
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"

	_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	// "Model preparation failed " is 25 characters; with 172 more, the text is 197 and "..." follows.
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
		"Latest events on the endpoint, newest first:\n  2026-12-17T01:05:34Z  Model preparation failed "+strings.Repeat("é", 172)+"...\n"+
		"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events -p dev")
}

// An event with no time or message is shown by what it has: its time is unknown, and its type
// stands for its text, cleaned like a message: its colors removed and its other control
// characters escaped.
func TestServeOnEndpointShowsAnEventWithNoTimeOrMessage(t *testing.T) {
	fake := newFakeEndpoints(t, nil)
	fake.deployFails = true
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	fake.events = []fakeEvent{{eventType: "ENDPOINT_\x1b[31mUPDATE\x1b[0m_EVENT\x07"}}
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
		"Latest events on the endpoint, newest first:\n  unknown time  ENDPOINT_UPDATE_EVENT\\u0007\n"+
		"To list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
}

// An event with neither a time nor a message shows what it has, and no trailing spaces: its
// time alone, or its type cut like a message when the type is all there is.
func TestServeOnEndpointShowsWhatAnEventHas(t *testing.T) {
	for _, tt := range []struct {
		name  string
		event fakeEvent
		line  string
	}{
		{
			name:  "a time alone",
			event: fakeEvent{timestamp: 1797469535000},
			line:  "  2026-12-17T01:05:35Z",
		},
		{
			name:  "a long type alone",
			event: fakeEvent{eventType: strings.Repeat("T", 250), timestamp: 1797469535000},
			line:  "  2026-12-17T01:05:35Z  " + strings.Repeat("T", 197) + "...",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, nil)
			fake.deployFails = true
			fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
			fake.events = []fakeEvent{tt.event}
			srv := fake.start()

			_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testDedicatedEntity("3"), true, nil, nil, nil)
			assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED\n\n"+
				"Latest events on the endpoint, newest first:\n"+tt.line+
				"\nTo list its events again, run:\n  databricks api get /api/2.0/serving-endpoints/qwen-chat/events")
		})
	}
}

// A tab between two words of a service log line keeps them apart.
func TestServeOnEndpointKeepsTheWordsOfALogLine(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	fake.deployFails = true
	fake.failure = "Model server crashed before it became ready (exit code 3)."
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	logs := "error:\tmodel load failed\x1b[31m  at step 3\n"
	fake.serviceLog = &logs
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"

	_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n"+
		"Last lines of the service logs:\n  error: model load failed at step 3\n\n"+
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p dev\n"+
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p dev")
}

// cutLine cuts by characters, not bytes, and keeps a line that fits as it is.
func TestCutLine(t *testing.T) {
	assert.Equal(t, strings.Repeat("é", 200), cutLine(strings.Repeat("é", 200)))
	cut := cutLine(strings.Repeat("é", 250))
	assert.Equal(t, strings.Repeat("é", 197)+"...", cut)
	assert.Len(t, []rune(cut), 200)
}

// A served version whose update fails names the last lines of its service log before the
// commands that read the whole log. Only the last 20 lines show, each cut to 200 characters,
// and their control characters and blank lines are dropped.
func TestServeOnEndpointNamesTheLastLinesOfAFailedServedVersion(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
	fake.deployFails = true
	fake.failure = "Model server crashed before it became ready (exit code 3)."
	fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
	var log strings.Builder
	for i := 1; i <= 25; i++ {
		switch i {
		case 6:
			fmt.Fprintf(&log, "\x1b[31mline %02d\x1b[0m\n", i)
		case 7:
			log.WriteString("   \n")
		case 25:
			fmt.Fprintf(&log, "line %02d %s\n", i, strings.Repeat("x", 300))
		default:
			fmt.Fprintf(&log, "line %02d\n", i)
		}
	}
	logs := log.String()
	fake.serviceLog = &logs
	srv := fake.start()
	w := newTestWorkspaceClient(t, srv.URL)
	w.Config.Profile = "dev"

	_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testEntity("3"), true, nil, nil, nil)
	// Lines 1 to 4 are past the last 20 non-blank ones.
	lines := []string{"line 05", "line 06"}
	for i := 8; i <= 24; i++ {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	lines = append(lines, "line 25 "+strings.Repeat("x", 189)+"...")
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n"+
		"Last lines of the service logs:\n  "+strings.Join(lines, "\n  ")+"\n\n"+
		"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p dev\n"+
		"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p dev")
	assert.Equal(t, []string{"qwen-3"}, fake.logNames)
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "ENDPOINT_UPDATE_FAILED", code)
	assert.False(t, retryable)
}

// A served version whose log is empty, or can't be read, gets the commands alone.
func TestServeOnEndpointNamesNoLogLinesWithoutAny(t *testing.T) {
	for _, tt := range []struct {
		name     string
		log      string
		logsFail bool
	}{
		{
			name: "an empty log",
		},
		{
			name: "a log of blank lines",
			log:  "\n  \n",
		},
		{
			name:     "the log can't be read",
			logsFail: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newFakeEndpoints(t, endpointServing(testEntity("2"), readyState))
			fake.deployFails = true
			fake.failure = "Model server crashed before it became ready (exit code 3)."
			fake.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateUpdateFailed}
			fake.serviceLog = &tt.log
			fake.logsFail = tt.logsFail
			srv := fake.start()
			w := newTestWorkspaceClient(t, srv.URL)
			w.Config.Profile = "dev"

			_, err := serveOnEndpoint(withDeadline(t), w, "qwen-chat", testEntity("3"), true, nil, nil, nil)
			assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3).\n\n"+
				"To read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-3 -p dev\n"+
				"To read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-3 -p dev")
		})
	}
}

func TestDedicatedEntityJSON(t *testing.T) {
	entity := testDedicatedEntity("3")
	raw, err := json.Marshal(entity.dedicatedJSON())
	require.NoError(t, err)
	assert.JSONEq(t, `{"entity_name": "main.models.qwen", "entity_version": "3", "provisioned_model_units": 600, "compute_profile": "COMPUTE_PROFILE_LOW_LATENCY"}`, string(raw))
}

func TestServesOnly(t *testing.T) {
	entity := testEntity("3")
	assert.True(t, servesOnly([]observedEntity{observe(entity)}, entity))
	assert.False(t, servesOnly(nil, entity))
	assert.False(t, servesOnly([]observedEntity{observe(entity), observe(testEntity("2"))}, entity))

	// air serve sets no environment variables, so an endpoint with any is updated.
	withVars := observe(entity)
	withVars.EnvironmentVars = map[string]string{"HF_TOKEN": "{{secrets/llm/hf_token}}"}
	assert.False(t, servesOnly([]observedEntity{withVars}, entity))

	// Except the one that carries a command: an entity with a command is served only
	// by an endpoint that starts that command, and one without only by an endpoint
	// that starts the registered one.
	started := testEntity("3")
	started.Command = "python serve.py --context 4096"
	assert.True(t, servesOnly([]observedEntity{observe(started)}, started))
	assert.False(t, servesOnly([]observedEntity{observe(started)}, entity))
	assert.False(t, servesOnly([]observedEntity{observe(entity)}, started))
	changed := started
	changed.Command = "python serve.py --context 8192"
	assert.False(t, servesOnly([]observedEntity{observe(started)}, changed))
	withBoth := observe(started)
	withBoth.EnvironmentVars["HF_TOKEN"] = "{{secrets/llm/hf_token}}"
	assert.False(t, servesOnly([]observedEntity{withBoth}, started))

	// Where GPU APIs are off, the endpoint leaves out a CPU entity's workload type.
	cpu := testEntity("3")
	cpu.Serving.WorkloadType = "CPU"
	reported := observe(cpu)
	reported.WorkloadType = ""
	assert.True(t, servesOnly([]observedEntity{reported}, cpu))
	assert.False(t, servesOnly([]observedEntity{reported}, entity), "a missing workload type is CPU, not a GPU")

	scaled := observe(entity)
	scaled.ScaleToZeroEnabled = true
	assert.False(t, servesOnly([]observedEntity{scaled}, entity))

	for _, observed := range []func(*observedEntity){
		func(o *observedEntity) { o.MinProvisionedConcurrency = 8 },
		func(o *observedEntity) { o.MaxProvisionedConcurrency = 16 },
		func(o *observedEntity) { o.WorkloadType = "GPU_XLARGE" },
	} {
		other := observe(entity)
		observed(&other)
		assert.False(t, servesOnly([]observedEntity{other}, entity), "%+v", other)
	}
}

// The check after a create or update reports a command left out first. This one
// covers an endpoint that didn't show what it took by then.
func TestCheckServesReportsACommandLeftOut(t *testing.T) {
	started := testEntity("3")
	started.Command = "python serve.py --context 4096"

	_, err := checkServes(endpointServing(testEntity("3"), readyState), started)
	assert.ErrorContains(t, err, "endpoint qwen-chat took version 3 of main.models.qwen without engine.command: Model Serving left the command out")
	code, retryable := modelErrorCode(err)
	assert.Equal(t, codeInvalidArgs, code)
	assert.False(t, retryable)

	_, err = checkServes(endpointServing(testEntity("2"), readyState), started)
	assert.ErrorContains(t, err, "endpoint qwen-chat was changed to serve version 2 of main.models.qwen while air serve waited for it")
}

func TestServesOnlyDedicated(t *testing.T) {
	entity := testDedicatedEntity("3")
	assert.True(t, servesOnly([]observedEntity{observe(entity)}, entity))
	assert.False(t, servesOnly([]observedEntity{observe(testEntity("3"))}, entity), "serving compute isn't a dedicated entity")
	assert.False(t, servesOnly([]observedEntity{observe(entity)}, testEntity("3")), "a dedicated entity isn't serving compute")
}

// An entity is running when the current config serves an entity with its name, and an empty
// name names nothing, so it is never running, even beside a current entity with no name.
func TestServedNameRunning(t *testing.T) {
	current := &servingEndpoint{Config: &endpointConfig{ServedEntities: []observedEntity{{Name: "qwen-3"}, {Name: ""}}}}
	assert.True(t, servedNameRunning(current, observedEntity{Name: "qwen-3"}))
	assert.False(t, servedNameRunning(current, observedEntity{Name: "qwen-4"}))
	assert.False(t, servedNameRunning(current, observedEntity{Name: ""}))
	assert.False(t, servedNameRunning(&servingEndpoint{}, observedEntity{Name: ""}))
}

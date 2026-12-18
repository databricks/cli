package aircmd

import (
	"context"
	"encoding/json"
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
	// current config stays as it was.
	failure string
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
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, servingEndpointsPath+"/"):
		if f.endpoint != nil {
			f.gets++
			if f.onRead != nil {
				f.onRead(f.gets)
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
	if f.failure == "" {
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

// observeDedicated are dedicated served entities, as the endpoint reports them.
func observeDedicated(entities []dedicatedServedEntity) []observedEntity {
	var out []observedEntity
	for _, e := range entities {
		out = append(out, observedEntity{
			Name:                  servedName(e.EntityName, e.EntityVersion),
			EntityName:            e.EntityName,
			EntityVersion:         e.EntityVersion,
			ProvisionedModelUnits: e.ProvisionedModelUnits,
			ComputeProfile:        e.ComputeProfile,
		})
	}
	return out
}

// servedName is the name the server gives a served entity air serve sends without
// one: the last part of the model's Unity Catalog name, and its version.
func servedName(entityName, version string) string {
	return entityName[strings.LastIndex(entityName, ".")+1:] + "-" + version
}

// observe is entity as the endpoint reports it once it serves it.
func observe(entity servedEntity) observedEntity {
	if entity.Dedicated != nil {
		return observedEntity{
			Name:                  servedName(entity.EntityName, entity.EntityVersion),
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
	// The reason is the server's text: it's put on one line, without terminal
	// escape sequences.
	assert.Equal(t, "the endpoint's update ended in UPDATE_FAILED: Model server crashed before it became ready (exit code 3). Please see service logs.\n\n"+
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

func TestUpdateFailure(t *testing.T) {
	failed := func(version string, deployment serving.ServedModelStateDeployment) *servingEndpoint {
		pending := observe(testEntity(version))
		pending.State = &serving.ServedModelState{Deployment: deployment, DeploymentStateMessage: "Model server crashed."}
		return &servingEndpoint{Name: "qwen-chat", PendingConfig: &endpointConfig{ServedEntities: []observedEntity{pending}}}
	}
	const noReason = "\n\nCheck its events and logs in the Serving UI"
	// The version is also served under its name, so the logs commands read that
	// version, not the failed one.
	servedAlready := failed("3", serving.ServedModelStateDeploymentDeploymentFailed)
	servedAlready.Config = &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("3"))}}
	// Without a reason, the endpoint has no message of its own to point at the logs.
	silentPending := observe(testEntity("3"))
	silentPending.State = &serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentFailed}
	silent := &servingEndpoint{
		Name:          "qwen-chat",
		Config:        &endpointConfig{ServedEntities: []observedEntity{observe(testEntity("3"))}},
		PendingConfig: &endpointConfig{ServedEntities: []observedEntity{silentPending}},
	}
	for _, tt := range []struct {
		name      string
		endpoint  *servingEndpoint
		state     serving.EndpointStateConfigUpdate
		message   string
		code      string
		retryable bool
	}{
		{
			name:     "the version's deployment failed",
			endpoint: failed("3", serving.ServedModelStateDeploymentDeploymentFailed),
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
				unnamed := failed("3", serving.ServedModelStateDeploymentDeploymentFailed)
				unnamed.PendingConfig.ServedEntities[0].Name = ""
				return unnamed
			}(),
			state:   serving.EndpointStateConfigUpdateUpdateFailed,
			message: "the endpoint's update ended in UPDATE_FAILED: Model server crashed." + noReason,
			code:    "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment failed, and the endpoint also serves it under the same name",
			endpoint: servedAlready,
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED: Model server crashed.\n\nCheck its events and logs in the Serving UI",
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the reason is for another version, left by an earlier update",
			endpoint: failed("2", serving.ServedModelStateDeploymentDeploymentFailed),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment failed without a reason, and the endpoint also serves it under the same name",
			endpoint: silent,
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// Such as no capacity, or a server that didn't start in time.
			name:     "the version's deployment was aborted",
			endpoint: failed("3", serving.ServedModelStateDeploymentDeploymentAborted),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED: Model server crashed.",
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "the version's deployment hadn't ended",
			endpoint: failed("3", serving.ServedModelStateDeploymentDeploymentCreating),
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			name:     "no pending config",
			endpoint: &servingEndpoint{Name: "qwen-chat"},
			state:    serving.EndpointStateConfigUpdateUpdateFailed,
			message:  "the endpoint's update ended in UPDATE_FAILED" + noReason,
			code:     "ENDPOINT_UPDATE_FAILED",
		},
		{
			// Someone canceled the update, so sending it again can work.
			name:      "canceled",
			endpoint:  failed("3", serving.ServedModelStateDeploymentDeploymentAborted),
			state:     serving.EndpointStateConfigUpdateUpdateCanceled,
			message:   "the endpoint's update ended in UPDATE_CANCELED" + noReason,
			code:      "INTERNAL_ERROR",
			retryable: true,
		},
	} {
		err := updateFailure(tt.endpoint, testEntity("3"), tt.state, "linux", "dev")
		assert.EqualError(t, err, tt.message, tt.name)
		code, retryable := modelErrorCode(err)
		assert.Equal(t, tt.code, code, tt.name)
		assert.Equal(t, tt.retryable, retryable, tt.name)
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

func TestUpdateFailureWithoutLogsCommandsWhenTheProfileCannotBeQuoted(t *testing.T) {
	pending := observe(testEntity("3"))
	pending.State = &serving.ServedModelState{Deployment: serving.ServedModelStateDeploymentDeploymentFailed, DeploymentStateMessage: "Model server crashed."}
	endpoint := &servingEndpoint{Name: "qwen-chat", PendingConfig: &endpointConfig{ServedEntities: []observedEntity{pending}}}

	err := updateFailure(endpoint, testEntity("3"), serving.EndpointStateConfigUpdateUpdateFailed, "windows", "dev$1")
	assert.EqualError(t, err, "the endpoint's update ended in UPDATE_FAILED: Model server crashed.\n\nCheck its events and logs in the Serving UI")
}

func TestServeOnEndpointReportsAnEndpointThatIsNotReady(t *testing.T) {
	fake := newFakeEndpoints(t, endpointServing(testEntity("3"), serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateNotUpdating}))
	srv := fake.start()

	_, err := serveOnEndpoint(withDeadline(t), newTestWorkspaceClient(t, srv.URL), "qwen-chat", testEntity("3"), true, nil, nil, nil)
	assert.ErrorContains(t, err, "endpoint qwen-chat serves version 3 of main.models.qwen but isn't ready")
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

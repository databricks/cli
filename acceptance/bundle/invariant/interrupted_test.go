package invariant

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
)

const (
	before = testserver.FaultBadGateway
	after  = testserver.FaultBadGatewayLate
	job    = "resources.jobs.foo"
)

var normalize = pathNormalizer("abc")

// jobCreate is a job's create as the reference sent it: a planning read, the create, a poll sent
// twice, and the permissions, which are a node of their own.
var jobCreate = []testserver.RecordedRequest{
	{Key: "GET /api/2.0/policies/clusters/list", Method: "GET", Path: "/api/2.0/policies/clusters/list", Resource: job, Status: 200},
	{Key: "POST /api/2.2/jobs/create", Method: "POST", Path: "/api/2.2/jobs/create", Resource: job, Status: 200},
	{Key: "POST /api/2.1/unity-catalog/schemas", Method: "POST", Path: "/api/2.1/unity-catalog/schemas", Resource: "resources.schemas.bar", Status: 200},
	{Key: "GET /api/2.2/jobs/get", Method: "GET", Path: "/api/2.2/jobs/get", Resource: job, Status: 200},
	{Key: "PUT /api/2.0/permissions/jobs/123", Method: "PUT", Path: "/api/2.0/permissions/jobs/123", Resource: job + ".permissions", Status: 200},
	{Key: "GET /api/2.2/jobs/get", Method: "GET", Path: "/api/2.2/jobs/get", Resource: job, Status: 200},
	{Key: "GET /api/2.0/permissions/jobs/123", Method: "GET", Path: "/api/2.0/permissions/jobs/123", Resource: job + ".permissions", Status: 200},
}

// retriedCreate is a create the backend rejects, then the folder made, and the create sent again.
var retriedCreate = []testserver.RecordedRequest{
	{Key: "POST /api/2.2/jobs/create", Method: "POST", Path: "/api/2.2/jobs/create", Resource: job, Status: 404},
	{Key: "POST /api/2.0/workspace/mkdirs", Method: "POST", Path: "/api/2.0/workspace/mkdirs", Resource: job, Status: 200},
	{Key: "POST /api/2.2/jobs/create", Method: "POST", Path: "/api/2.2/jobs/create", Resource: job, Status: 200},
	{Key: "GET /api/2.2/jobs/get", Method: "GET", Path: "/api/2.2/jobs/get", Resource: job, Status: 200},
}

func TestChangeSteps(t *testing.T) {
	assert.Equal(t, []changeStep{
		{name: "jobs-create", key: "POST /api/2.2/jobs/create", occurrence: 1, first: true},
		{name: "jobs-get", key: "GET /api/2.2/jobs/get", occurrence: 1, read: true},
	}, changeSteps(job, jobCreate, normalize))

	// The same path with another method gets the method as a suffix.
	assert.Equal(t, []changeStep{
		{name: "permissions-jobs", key: "PUT /api/2.0/permissions/jobs/[ID]", occurrence: 1, first: true},
		{name: "permissions-jobs-get", key: "GET /api/2.0/permissions/jobs/[ID]", occurrence: 1, read: true},
	}, changeSteps(job+".permissions", jobCreate, normalize))

	// The steps start at the create the backend accepted, the second one.
	assert.Equal(t, []changeStep{
		{name: "jobs-create", key: "POST /api/2.2/jobs/create", occurrence: 2, first: true},
		{name: "jobs-get", key: "GET /api/2.2/jobs/get", occurrence: 1, read: true},
	}, changeSteps(job, retriedCreate, normalize))

	// A node with only reads has no create.
	assert.Nil(t, changeSteps(job, jobCreate[:1], normalize))
}

func TestPathNormalizer(t *testing.T) {
	assert.Equal(t, "/api/2.1/unity-catalog/permissions/schema/main.test-schema-[NAME]", normalize("/api/2.1/unity-catalog/permissions/schema/main.test-schema-abc"))
	assert.Equal(t, "/api/2.0/permissions/jobs/[ID]", normalize("/api/2.0/permissions/jobs/123"))
	assert.Equal(t, "/api/zero-ops/v1/agents/[ID]", normalize("/api/zero-ops/v1/agents/a1b2"))
	assert.Equal(t, "unity-catalog-permissions-schema", stepName("/api/2.1/unity-catalog/permissions/schema/main.test-schema-[NAME]"))
	assert.Equal(t, "zero-ops-agents", stepName("/api/zero-ops/v1/agents/[ID]"))
}

func TestResourceFault(t *testing.T) {
	steps := changeSteps(job, jobCreate, normalize)
	tests := []struct {
		name string
		step changeStep
		kind string
		// wantFailed maps the index of each request the fault fails to its fault kind.
		wantFailed map[int]string
	}{
		{
			name:       "the create fails, and every later request of the job, not of its permissions",
			step:       steps[0],
			kind:       before,
			wantFailed: map[int]string{1: before, 3: lastingFault, 5: lastingFault},
		},
		{
			name:       "the interrupted request gets the subtest's kind",
			step:       steps[0],
			kind:       after,
			wantFailed: map[int]string{1: after, 3: lastingFault, 5: lastingFault},
		},
		{
			name:       "a later step lets the create through",
			step:       steps[1],
			kind:       before,
			wantFailed: map[int]string{3: before, 5: lastingFault},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fault := &resourceFault{target: job, step: tt.step, kind: tt.kind, normalize: normalize}
			for i, r := range jobCreate {
				assert.Equal(t, tt.wantFailed[i], fault.FaultKind(r), "request %d", i)
			}
			assert.True(t, fault.fired())
		})
	}

	t.Run("a retried create starts at the occurrence the backend accepted", func(t *testing.T) {
		fault := &resourceFault{target: job, step: changeSteps(job, retriedCreate, normalize)[0], kind: before, normalize: normalize}
		var got []string
		for _, r := range retriedCreate {
			got = append(got, fault.FaultKind(r))
		}
		assert.Equal(t, []string{"", "", before, lastingFault}, got)
	})
}

func TestWant(t *testing.T) {
	first := changeStep{first: true}
	later := changeStep{}
	laterRead := changeStep{read: true}
	tests := []struct {
		name          string
		fault         *resourceFault
		stateRecorded bool
		waitFailed    bool
		readSettled   bool
		want          []string
	}{
		{
			name:  "create failed before it applied",
			fault: &resourceFault{action: "create", step: first, kind: before},
			want:  []string{"create"},
		},
		{
			name:  "create applied",
			fault: &resourceFault{action: "create", step: first, kind: after},
			want:  []string{"update"},
		},
		{
			name:          "create recorded, a later read failed, the remote settled",
			fault:         &resourceFault{action: "create", step: laterRead, kind: before},
			stateRecorded: true,
			readSettled:   true,
			want:          []string{"update", "skip"},
		},
		{
			name:          "create recorded, a later read failed, the remote still settling",
			fault:         &resourceFault{action: "create", step: laterRead, kind: before},
			stateRecorded: true,
			want:          []string{"update"},
		},
		{
			name:        "create not recorded, a later read failed",
			fault:       &resourceFault{action: "create", step: laterRead, kind: before},
			readSettled: true,
			want:        []string{"update"},
		},
		{
			name:          "create recorded, a later write failed",
			fault:         &resourceFault{action: "create", step: later, kind: before},
			stateRecorded: true,
			readSettled:   true,
			want:          []string{"update"},
		},
		{
			name:  "create interrupted later",
			fault: &resourceFault{action: "create", step: later, kind: before},
			want:  []string{"update"},
		},
		{
			name:  "update failed before it applied",
			fault: &resourceFault{action: "update", step: first, kind: before},
			want:  []string{"update"},
		},
		{
			name:  "update applied, state not recorded",
			fault: &resourceFault{action: "update", step: first, kind: after},
			want:  []string{"update"},
		},
		{
			name:          "update recorded, a later read failed",
			fault:         &resourceFault{action: "update", step: later, kind: before},
			stateRecorded: true,
			want:          []string{"skip"},
		},
		{
			name:          "update recorded, a read in the wait after it failed, the remote settled",
			fault:         &resourceFault{action: "update", step: laterRead, kind: before},
			stateRecorded: true,
			waitFailed:    true,
			readSettled:   true,
			want:          []string{"update", "skip"},
		},
		{
			name:          "update recorded, a read in the wait after it failed, the remote still settling",
			fault:         &resourceFault{action: "update", step: laterRead, kind: before},
			stateRecorded: true,
			waitFailed:    true,
			want:          []string{"update"},
		},
		{
			name:        "update not recorded, a read in the wait after it failed",
			fault:       &resourceFault{action: "update", step: laterRead, kind: before},
			waitFailed:  true,
			readSettled: true,
			want:        []string{"update"},
		},
		{
			name:          "update recorded, a write in the wait after it failed",
			fault:         &resourceFault{action: "update", step: later, kind: before},
			stateRecorded: true,
			waitFailed:    true,
			readSettled:   true,
			want:          []string{"update"},
		},
		{
			name:          "delete applied, the wait after it failed",
			fault:         &resourceFault{action: "delete", step: later, kind: before},
			stateRecorded: true,
			want:          []string{""},
		},
		{
			name:          "delete failed before it applied, the state dropped the node",
			fault:         &resourceFault{action: "delete", step: first, kind: before},
			stateRecorded: true,
			want:          []string{"delete"},
		},
		{
			name:  "delete",
			fault: &resourceFault{action: "delete", step: later, kind: after},
			want:  []string{"delete"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.fault.want(tt.stateRecorded, tt.waitFailed, tt.readSettled))
		})
	}
}

func TestSettled(t *testing.T) {
	endpoint := func(configUpdate string) json.RawMessage {
		return json.RawMessage(`{"endpoint_details": {"state": {"config_update": "` + configUpdate + `", "ready": "NOT_READY"}}}`)
	}
	assert.True(t, settled("resources.model_serving_endpoints.foo", endpoint("NOT_UPDATING")))
	assert.False(t, settled("resources.model_serving_endpoints.foo", endpoint("IN_PROGRESS")))
	assert.False(t, settled("resources.model_serving_endpoints.foo", nil))
	// An app's remote can't show that its start or update is done.
	assert.False(t, settled("resources.apps.foo", json.RawMessage(`{"compute_status": {"state": "ACTIVE"}}`)))
}

func TestDependents(t *testing.T) {
	plan := interruptedPlan{Plan: map[string]planEntry{
		"resources.jobs.foo":             {},
		"resources.jobs.foo.permissions": {DependsOn: []dependsOn{{Node: "resources.jobs.foo"}}},
		"resources.jobs.bar":             {DependsOn: []dependsOn{{Node: "resources.jobs.foo"}}},
		"resources.jobs.baz":             {DependsOn: []dependsOn{{Node: "resources.jobs.bar"}}},
		"resources.schemas.s":            {DependsOn: []dependsOn{{Node: "resources.jobs.foo.permissions"}}},
		"resources.jobs.other":           {},
	}}
	assert.Equal(t, []string{"resources.jobs.bar", "resources.jobs.baz", "resources.jobs.foo.permissions", "resources.schemas.s"}, dependents(plan, "resources.jobs.foo"))
	assert.Equal(t, []string{"resources.schemas.s"}, dependents(plan, "resources.jobs.foo.permissions"))
	assert.Empty(t, dependents(plan, "resources.jobs.other"))
}

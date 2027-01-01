package dresources

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withoutDeployWait skips the wait for the deployment of the new app, for tests of the create
// request alone.
func withoutDeployWait(ctx context.Context) context.Context {
	return WithResourceMaxWait(ctx, 0)
}

// A create rejected because the name is taken comes back as is, without a read: when no create of
// ours was uncertain, the framework reads the app at its name and, if it is being deleted, waits
// for it to be gone and creates it again (name_field).
func TestAppDoCreate_LeavesATakenNameToTheFramework(t *testing.T) {
	server := testserver.New(t)
	createCallCount := 0
	getCallCount := 0
	server.Handle("POST", "/api/2.0/apps", func(req testserver.Request) any {
		createCallCount++
		return testserver.Response{
			StatusCode: 409,
			Body: map[string]string{
				"error_code": "ALREADY_EXISTS",
				"message":    "Failed to create app test-app. An app with the same name already exists.",
			},
		}
	})
	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		getCallCount++
		return apps.App{Name: req.Vars["name"]}
	})
	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	_, _, err = r.DoCreate(t.Context(), &AppState{Name: "test-app"})
	require.Error(t, err)
	assert.True(t, IsAlreadyExists(err))
	assert.Equal(t, 1, createCallCount)
	assert.Equal(t, 0, getCallCount)
}

// TestAppDoCreate_RecoversWhileAppIsDeleting verifies that a create request that times out while
// an earlier app of the same name is DELETING waits for the deletion, as a create rejected with
// "already exists" does, rather than failing because the app found predates the request.
func TestAppDoCreate_RecoversWhileAppIsDeleting(t *testing.T) {
	server := testserver.New(t)

	// The old app is DELETING until the third create request.
	const deletedAtCreate = 3
	createCallCount := 0

	server.Handle("POST", "/api/2.0/apps", func(req testserver.Request) any {
		createCallCount++
		switch {
		case createCallCount == 1:
			return testserver.Response{
				StatusCode: 504,
				Body:       map[string]string{"error_code": "DEADLINE_EXCEEDED", "message": ""},
			}
		case createCallCount < deletedAtCreate:
			return testserver.Response{
				StatusCode: 409,
				Body: map[string]string{
					"error_code": "ALREADY_EXISTS",
					"message":    "An app with the same name already exists.",
				},
			}
		}
		return apps.App{
			Name:          "test-app",
			ComputeStatus: &apps.ComputeStatus{State: apps.ComputeStateActive},
		}
	})

	getCallCount := 0
	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		getCallCount++
		// The lookup after the timed-out create fails too; it is retried, not skipped.
		if getCallCount == 1 {
			return testserver.Response{
				StatusCode: 500,
				Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": ""},
			}
		}
		return apps.App{
			Name:          req.Vars["name"],
			CreateTime:    "2020-01-01T00:00:00Z",
			Creator:       testserver.TestUser.UserName,
			ComputeStatus: &apps.ComputeStatus{State: apps.ComputeStateDeleting},
		}
	})

	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	ctx := env.Set(withoutDeployWait(t.Context()), retry.IntervalMsVariable, "1")
	ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)
	name, _, err := r.DoCreate(ctx, &AppState{Name: "test-app"})

	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, deletedAtCreate, createCallCount)
}

func TestAppDoUpdate_UpdateMaskHasAllFields(t *testing.T) {
	// iterate over all apps.App fields using reflection and ensure that UpdateMaskFields contains all of them.
	config := GetGeneratedResourceConfig("apps")
	require.NotNil(t, config)
	// forward_user_access_token is not supported, so it's not in UpdateMaskFields.
	nonUpdatableFields := []string{"forward_user_access_token"}
	for _, field := range config.IgnoreRemoteChanges {
		nonUpdatableFields = append(nonUpdatableFields, field.Field.String())
	}

	for _, field := range config.RecreateOnChanges {
		nonUpdatableFields = append(nonUpdatableFields, field.Field.String())
	}

	config = GetResourceConfig("apps")
	require.NotNil(t, config)
	for _, field := range config.IgnoreRemoteChanges {
		nonUpdatableFields = append(nonUpdatableFields, field.Field.String())
	}

	for _, field := range config.RecreateOnChanges {
		nonUpdatableFields = append(nonUpdatableFields, field.Field.String())
	}

	// provided_id_fields recreate on local changes, so they are not updatable either.
	for _, field := range config.ProvidedIDFields {
		nonUpdatableFields = append(nonUpdatableFields, field.Field.String())
	}

	fields := reflect.TypeFor[apps.App]()
	var allFields []string
	for field := range fields.Fields() {
		jsonTag := field.Tag.Get("json")
		if jsonTag == "" || jsonTag == "-" {
			continue
		}
		jsonTag = strings.TrimSuffix(jsonTag, ",omitempty")
		allFields = append(allFields, jsonTag)
		if !slices.Contains(nonUpdatableFields, jsonTag) {
			assert.Contains(t, UpdateMaskFields, jsonTag, "field %s is not in UpdateMaskFields and not marked as non-updatable", jsonTag)
		}
	}

	for _, field := range UpdateMaskFields {
		assert.Contains(t, allFields, field, "field %s is in UpdateMaskFields but not in apps.App struct", field)
	}
}

func TestAppUpdateMask_ComputeSizeFollowsBody(t *testing.T) {
	tests := []struct {
		name        string
		computeSize apps.ComputeSize
		wantCompute bool
	}{
		{name: "declared", computeSize: apps.ComputeSizeLarge, wantCompute: true},
		{name: "undeclared", computeSize: "", wantCompute: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mask := strings.Split(appUpdateMask(&apps.App{ComputeSize: tt.computeSize}, &PlanEntry{}), ",")
			assert.Equal(t, tt.wantCompute, slices.Contains(mask, "compute_size"))
			assert.Contains(t, mask, "description")
		})
	}
}

func TestAppUpdateMask_ComputeInstancesFollowBody(t *testing.T) {
	tests := []struct {
		name    string
		app     apps.App
		changes deployplan.Changes
		wantMin bool
		wantMax bool
	}{
		{
			name:    "declared",
			app:     apps.App{ComputeMinInstances: 1, ComputeMaxInstances: 3},
			wantMin: true,
			wantMax: true,
		},
		{
			name:    "only compute_min_instances declared",
			app:     apps.App{ComputeMinInstances: 1},
			wantMin: true,
			wantMax: false,
		},
		{
			name:    "undeclared",
			wantMin: false,
			wantMax: false,
		},
		{
			name:    "explicit zero",
			app:     apps.App{ForceSendFields: []string{"ComputeMinInstances", "ComputeMaxInstances"}},
			wantMin: true,
			wantMax: true,
		},
		{
			name: "removed from config",
			changes: deployplan.Changes{
				"compute_min_instances": {Action: deployplan.Update},
				"compute_max_instances": {Action: deployplan.Update},
			},
			wantMin: true,
			wantMax: true,
		},
		{
			name:    "only compute_max_instances removed from config",
			changes: deployplan.Changes{"compute_max_instances": {Action: deployplan.Update}},
			wantMin: false,
			wantMax: true,
		},
		{
			name: "undeclared, remote-only values skipped",
			changes: deployplan.Changes{
				"compute_min_instances": {Action: deployplan.Skip},
				"compute_max_instances": {Action: deployplan.Skip},
			},
			wantMin: false,
			wantMax: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mask := strings.Split(appUpdateMask(&tt.app, &PlanEntry{Changes: tt.changes}), ",")
			assert.Equal(t, tt.wantMin, slices.Contains(mask, "compute_min_instances"))
			assert.Equal(t, tt.wantMax, slices.Contains(mask, "compute_max_instances"))
			assert.Contains(t, mask, "description")
		})
	}
}

func TestAppUpdateMask_UserApiScopes(t *testing.T) {
	tests := []struct {
		name       string
		scopes     []string
		changes    deployplan.Changes
		wantScopes bool
	}{
		{name: "declared", scopes: []string{"sql"}, wantScopes: true},
		{name: "undeclared", wantScopes: false},
		{
			name:       "undeclared, remote-only scopes skipped",
			changes:    deployplan.Changes{"user_api_scopes": {Action: deployplan.Skip}},
			wantScopes: false,
		},
		{
			name:       "removed from config",
			changes:    deployplan.Changes{"user_api_scopes": {Action: deployplan.Update}},
			wantScopes: true,
		},
		{
			name:       "unrelated change",
			changes:    deployplan.Changes{"description": {Action: deployplan.Update}},
			wantScopes: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := &PlanEntry{Changes: tt.changes}
			mask := strings.Split(appUpdateMask(&apps.App{UserApiScopes: tt.scopes}, entry), ",")
			assert.Equal(t, tt.wantScopes, slices.Contains(mask, "user_api_scopes"))
			assert.Contains(t, mask, "description")
		})
	}
}

// TestAppRequestBody_StripsSourceCodePathFromForceSendFields verifies that
// appRequestBody removes SourceCodePath from ForceSendFields even when the plan
// JSON round-trip has forced it in — reproduces the v1.14.0 regression where
// "source_code_path": "" was sent in the UpdateApp body, causing a 400.
func TestAppRequestBody_StripsSourceCodePathFromForceSendFields(t *testing.T) {
	config := &AppState{
		Name:           "my-app",
		SourceCodePath: "/Workspace/Users/me/app",
		// Simulate ForceSendFields as populated by marshal.Unmarshal when the
		// plan entry is deserialized from JSON (ToStructVar calls json.Unmarshal,
		// which calls apps.App.UnmarshalJSON -> marshal.Unmarshal, which adds
		// every basic-type field present in the JSON to ForceSendFields).
		ForceSendFields: []string{"Name", "SourceCodePath"},
	}

	body := appRequestBody(config)

	// SourceCodePath must be cleared and absent from ForceSendFields so that
	// the SDK's marshal.Marshal omits it from the request body.
	assert.Empty(t, body.SourceCodePath)
	assert.NotContains(t, body.ForceSendFields, "SourceCodePath")

	// Verify the field is absent from the marshaled JSON (the root cause of the 400).
	data, err := json.Marshal(body)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m))
	assert.NotContains(t, m, "source_code_path", "source_code_path must not appear in the UpdateApp request body")

	// Other ForceSendFields entries must be preserved.
	assert.Contains(t, body.ForceSendFields, "Name")
}

func TestWithMissingServicePrincipalHint(t *testing.T) {
	assert.NoError(t, withMissingServicePrincipalHint(nil, "myapp"))

	other := errors.New("some other error")
	assert.Same(t, other, withMissingServicePrincipalHint(other, "myapp"))

	apiErr := &apierr.APIError{
		StatusCode: 400,
		ErrorCode:  "BAD_REQUEST",
		Message:    "App: myapp's service principal does not exist or is deleted. App cannot run without a valid service principal. Please delete your app.",
	}
	computeErr := errors.New("failed to reach ACTIVE, got ERROR: App service principal does not exist or is deleted, application cannot run without a valid service principal. Please delete the app and re-create it.")
	capitalizedErr := errors.New("Service principal does not exist or is deleted")

	for _, err := range []error{apiErr, fmt.Errorf("wrapped: %w", apiErr), computeErr, capitalizedErr} {
		got := withMissingServicePrincipalHint(err, "myapp")
		assert.ErrorIs(t, got, err)
		assert.Contains(t, got.Error(), `delete it with "databricks apps delete myapp"`)
	}
}

const (
	appComputeUpdatingDeleteMessage = "Cannot delete app test-app as it is not terminal with state UPDATING, " +
		"and was updated less than 20 minutes ago. Please wait before trying again."
	appComputeUpdatingUpdateMessage = "Cannot update app test-app as its compute is in UPDATING state. " +
		"App compute needs to be ACTIVE or STOPPED to update."
	appComputeStartingDeployMessage = "Cannot deploy app test-app as it is not in RUNNING state: it is still starting. " +
		"Please wait until it is RUNNING and try again."
)

func appBadRequest(message string) testserver.Response {
	return testserver.Response{
		StatusCode: 400,
		Body:       map[string]string{"error_code": "BAD_REQUEST", "message": message},
	}
}

// fakeAppCompute serves GET /api/2.0/apps/{name} and the start/stop endpoints. GET returns the
// states in transitional first, then settled; start and stop change settled. A nil settled makes
// GET return 404 once transitional is used up.
type fakeAppCompute struct {
	transitional []apps.ComputeState
	settled      *apps.ComputeState
	gets         int
	starts       int
	stops        int
}

func (f *fakeAppCompute) register(t *testing.T, server *testserver.Server) {
	t.Setenv(retry.IntervalMsVariable, "1")
	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		f.gets++
		state := f.settled
		if f.gets <= len(f.transitional) {
			state = &f.transitional[f.gets-1]
		}
		if state == nil {
			return testserver.Response{
				StatusCode: 404,
				Body:       map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "App not found."},
			}
		}
		return apps.App{Name: req.Vars["name"], ComputeStatus: &apps.ComputeStatus{State: *state}}
	})
	server.Handle("POST", "/api/2.0/apps/{name}/start", func(req testserver.Request) any {
		f.starts++
		f.settled = new(apps.ComputeStateActive)
		return apps.App{Name: req.Vars["name"], ComputeStatus: &apps.ComputeStatus{State: apps.ComputeStateActive}}
	})
	server.Handle("POST", "/api/2.0/apps/{name}/stop", func(req testserver.Request) any {
		f.stops++
		f.settled = new(apps.ComputeStateStopped)
		return apps.App{Name: req.Vars["name"], ComputeStatus: &apps.ComputeStatus{State: apps.ComputeStateStopped}}
	})
}

func newAppForServer(t *testing.T, server *testserver.Server) *ResourceApp {
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)
	return (&ResourceApp{}).New(client)
}

func TestAppDoDelete_RetriesWhileComputeSettles(t *testing.T) {
	tests := []struct {
		name    string
		compute fakeAppCompute
		// deleteMessages are the 400 messages DELETE returns in order; later calls succeed.
		deleteMessages []string
		wantDeletes    int
		wantGets       int
		wantErr        string
	}{
		{
			name:           "retries after compute leaves UPDATING",
			compute:        fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateUpdating}, settled: new(apps.ComputeStateActive)},
			deleteMessages: []string{appComputeUpdatingDeleteMessage},
			wantDeletes:    2,
			wantGets:       2,
		},
		{
			name:           "retries after compute leaves STARTING",
			compute:        fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateStarting}, settled: new(apps.ComputeStateActive)},
			deleteMessages: []string{"Cannot delete app test-app as it is not terminal with state STARTING, and was updated less than 20 minutes ago. Please wait before trying again."},
			wantDeletes:    2,
			wantGets:       2,
		},
		{
			name:           "retries when compute settled before the first read",
			compute:        fakeAppCompute{settled: new(apps.ComputeStateActive)},
			deleteMessages: []string{appComputeUpdatingDeleteMessage},
			wantDeletes:    2,
			wantGets:       1,
		},
		{
			name:           "treats an app gone while waiting as deleted",
			compute:        fakeAppCompute{},
			deleteMessages: []string{appComputeUpdatingDeleteMessage},
			wantDeletes:    1,
			wantGets:       1,
		},
		{
			name:           "returns the last 400 when retries run out",
			compute:        fakeAppCompute{settled: new(apps.ComputeStateActive)},
			deleteMessages: slices.Repeat([]string{appComputeUpdatingDeleteMessage}, retry.MaxRetries+1),
			wantDeletes:    retry.MaxRetries + 1,
			wantGets:       retry.MaxRetries,
			wantErr:        "not terminal with state UPDATING",
		},
		{
			name:           "does not retry a delete of a DELETING app",
			compute:        fakeAppCompute{settled: new(apps.ComputeStateDeleting)},
			deleteMessages: []string{"Cannot delete app test-app as it is not terminal with state DELETING, and was updated less than 20 minutes ago. Please wait before trying again."},
			wantDeletes:    1,
			wantErr:        "state DELETING",
		},
		{
			name:           "does not retry other bad requests",
			compute:        fakeAppCompute{settled: new(apps.ComputeStateUpdating)},
			deleteMessages: []string{"Invalid app name."},
			wantDeletes:    1,
			wantErr:        "Invalid app name.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			compute := tc.compute
			compute.register(t, server)
			deletes := 0
			server.Handle("DELETE", "/api/2.0/apps/{name}", func(req testserver.Request) any {
				deletes++
				if deletes <= len(tc.deleteMessages) {
					return appBadRequest(tc.deleteMessages[deletes-1])
				}
				return apps.App{Name: req.Vars["name"]}
			})
			r := newAppForServer(t, server)

			err := r.DoDelete(t.Context(), "test-app", nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantDeletes, deletes)
			assert.Equal(t, tc.wantGets, compute.gets)
		})
	}
}

// TestAppDoDelete_WaitFailureKeepsTheBadRequest checks that a failed wait does not change how
// the apply layer classifies the error: it stays the 400, not the GET's 403.
func TestAppDoDelete_WaitFailureKeepsTheBadRequest(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: 403,
			Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "no access"},
		}
	})
	deletes := 0
	server.Handle("DELETE", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		deletes++
		return appBadRequest(appComputeUpdatingDeleteMessage)
	})
	r := newAppForServer(t, server)

	err := r.DoDelete(t.Context(), "test-app", nil)
	require.ErrorContains(t, err, "not terminal with state UPDATING")
	require.ErrorContains(t, err, "waiting for the app compute to settle failed: no access")
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	require.True(t, ok)
	assert.Equal(t, 400, apiErr.StatusCode)
	assert.NotErrorIs(t, err, apierr.ErrPermissionDenied)
	assert.Equal(t, 1, deletes)
}

// dropGets fails every other GET of path, starting with the first, up to drops of them, the way
// a connection closed by the HTTP/2 health check fails, and sends every other request to base.
type dropGets struct {
	base    http.RoundTripper
	path    string
	drops   int
	seen    int
	dropped int
}

func (d *dropGets) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Path == d.path {
		i := d.seen
		d.seen++
		if i%2 == 0 && d.dropped < d.drops {
			d.dropped++
			return nil, errors.New("http2: client connection lost")
		}
	}
	return d.base.RoundTrip(r)
}

// Dropped polls while waiting for a busy compute to settle must not fail the delete. Each
// successful read starts the retry budget over, so more drops than it allows in a row still pass
// when reads succeed in between.
func TestAppDoDelete_SettleWaitRetriesLostConnection(t *testing.T) {
	tests := []struct {
		name         string
		transitional []apps.ComputeState
		drops        int
	}{
		{
			name:  "one dropped poll",
			drops: 1,
		},
		{
			name:         "dropped polls between successful reads",
			transitional: []apps.ComputeState{apps.ComputeStateUpdating, apps.ComputeStateUpdating, apps.ComputeStateUpdating},
			drops:        retry.MaxRetries + 2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := env.Set(t.Context(), retry.FakeClockVariable, "1")
			server := testserver.New(t)
			compute := fakeAppCompute{transitional: tc.transitional, settled: new(apps.ComputeStateActive)}
			compute.register(t, server)
			deletes := 0
			server.Handle("DELETE", "/api/2.0/apps/{name}", func(req testserver.Request) any {
				deletes++
				if deletes == 1 {
					return appBadRequest(appComputeUpdatingDeleteMessage)
				}
				return apps.App{Name: req.Vars["name"]}
			})
			testserver.AddDefaultHandlers(server)
			transport := &dropGets{base: http.DefaultTransport, path: "/api/2.0/apps/test-app", drops: tc.drops}
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: transport})
			require.NoError(t, err)
			r := (&ResourceApp{}).New(client)

			require.NoError(t, r.DoDelete(ctx, "test-app", nil))
			assert.Equal(t, tc.drops, transport.dropped)
			assert.Equal(t, 2, deletes)
			assert.Equal(t, len(tc.transitional)+1, compute.gets)
		})
	}
}

func TestAppDoUpdate_RetriesWhileComputeSettles(t *testing.T) {
	tests := []struct {
		name string
		// planStarted is the compute started state recorded at plan time.
		planStarted bool
		// lifecycleStarted is lifecycle.started in the config; nil means not set.
		lifecycleStarted *bool
		compute          fakeAppCompute
		// updateMessage is the 400 message of the first update; empty means the UPDATING one.
		updateMessage string
		wantUpdates   int
		wantStarts    int
		wantStops     int
		wantDeploys   int
		wantMissing   bool
	}{
		{
			name:        "retries after compute leaves UPDATING",
			planStarted: true,
			compute:     fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateUpdating}, settled: new(apps.ComputeStateActive)},
			wantUpdates: 2,
		},
		{
			name:          "retries after compute leaves STARTING",
			planStarted:   true,
			compute:       fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateStarting}, settled: new(apps.ComputeStateActive)},
			updateMessage: "Cannot update app test-app as its compute is in STARTING state. App compute needs to be ACTIVE or STOPPED to update.",
			wantUpdates:   2,
		},
		{
			name:             "starts an app that settled to STOPPED",
			planStarted:      true,
			lifecycleStarted: new(true),
			compute:          fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateStopping}, settled: new(apps.ComputeStateStopped)},
			wantUpdates:      2,
			wantStarts:       1,
			wantDeploys:      1,
		},
		{
			name:             "does not stop an app that settled to STOPPED",
			planStarted:      true,
			lifecycleStarted: new(false),
			compute:          fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateStopping}, settled: new(apps.ComputeStateStopped)},
			wantUpdates:      2,
		},
		{
			name:             "does not start an app that settled to ACTIVE",
			planStarted:      false,
			lifecycleStarted: new(true),
			compute:          fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateStarting}, settled: new(apps.ComputeStateActive)},
			wantUpdates:      2,
			wantDeploys:      1,
		},
		{
			name:        "fails with not found when the app is gone while waiting",
			planStarted: true,
			compute:     fakeAppCompute{},
			wantUpdates: 1,
			wantMissing: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			compute := tc.compute
			compute.register(t, server)
			updates := 0
			server.Handle("POST", "/api/2.0/apps/{name}/update", func(req testserver.Request) any {
				updates++
				if updates == 1 {
					return appBadRequest(cmp.Or(tc.updateMessage, appComputeUpdatingUpdateMessage))
				}
				return apps.AppUpdate{Status: &apps.AppUpdateUpdateStatus{State: apps.AppUpdateUpdateStatusUpdateStateSucceeded}}
			})
			server.Handle("GET", "/api/2.0/apps/{name}/update", func(req testserver.Request) any {
				return apps.AppUpdate{Status: &apps.AppUpdateUpdateStatus{State: apps.AppUpdateUpdateStatusUpdateStateSucceeded}}
			})
			deploys := 0
			succeeded := apps.AppDeployment{
				DeploymentId: "deploy-1",
				Status:       &apps.AppDeploymentStatus{State: apps.AppDeploymentStateSucceeded},
			}
			server.Handle("POST", "/api/2.0/apps/{name}/deployments", func(req testserver.Request) any {
				deploys++
				return succeeded
			})
			server.Handle("GET", "/api/2.0/apps/{name}/deployments/{deployment_id}", func(req testserver.Request) any {
				return succeeded
			})
			r := newAppForServer(t, server)

			config := &AppState{Name: "test-app", Description: "new", SourceCodePath: "/Workspace/app"}
			if tc.lifecycleStarted != nil {
				config.Lifecycle = &StateLifecycle{Started: tc.lifecycleStarted}
			}
			entry := &PlanEntry{
				Changes:     deployplan.Changes{"description": {Action: deployplan.Update}},
				RemoteState: &AppRemote{Lifecycle: &StateLifecycle{Started: new(tc.planStarted)}},
			}
			_, err := r.DoUpdate(t.Context(), "test-app", config, entry)
			if tc.wantMissing {
				require.ErrorContains(t, err, "app is gone")
				assert.True(t, apierr.IsMissing(err), "want a not-found error, got %v", err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantUpdates, updates)
			assert.Equal(t, tc.wantStarts, compute.starts)
			assert.Equal(t, tc.wantStops, compute.stops)
			assert.Equal(t, tc.wantDeploys, deploys)
		})
	}
}

// TestAppRetryMessages_SuppressedInAcceptanceTests guards the wording: the warnings only
// appear when a cloud run hits the race, so they must match SuppressLines.warn_retry.
func TestAppRetryMessages_SuppressedInAcceptanceTests(t *testing.T) {
	raw, err := os.ReadFile("../../../acceptance/test.toml")
	require.NoError(t, err)
	// The checkout may have CRLF line endings (Windows).
	m := regexp.MustCompile(`(?m)^SuppressLines\.warn_retry = '(.*)'\r?$`).FindSubmatch(raw)
	require.NotNil(t, m, "SuppressLines.warn_retry not found in acceptance/test.toml")
	pattern := regexp.MustCompile(string(m[1]))
	assert.Regexp(t, pattern, "Warn: "+computeUpdatingRetryMessage("test-app"))
	assert.Regexp(t, pattern, "Warn: "+appDeletingRetryMessage("test-app"))
}

func TestAppStateWithoutApply(t *testing.T) {
	r := &ResourceApp{}

	noThumbnail := &AppState{SourceCodeDigest: "digest"}
	assert.Same(t, noThumbnail, r.StateWithoutApply(noThumbnail))

	withThumbnail := &AppState{Thumbnail: "aW1hZ2U=", SourceCodeDigest: "digest"}
	got := r.StateWithoutApply(withThumbnail)
	assert.Equal(t, &AppState{SourceCodeDigest: "digest"}, got)
	assert.Equal(t, "aW1hZ2U=", withThumbnail.Thumbnail, "the input state must not change")
}

// appCreateScript plays the given responses, in order, to the app create and get requests. A
// response is an apps.App or a testserver.Response for an error.
type appCreateScript struct {
	creates []any
	gets    []any
	// transport, if set, sits under the client's tracked transport, as in createTestFeature.
	transport http.RoundTripper

	createCount int
	getCount    int
}

func (s *appCreateScript) doCreate(t *testing.T) (string, error) {
	server := testserver.New(t)
	server.Handle("POST", "/api/2.0/apps", func(req testserver.Request) any {
		s.createCount++
		require.LessOrEqual(t, s.createCount, len(s.creates), "unexpected create request")
		return s.creates[s.createCount-1]
	})
	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		s.getCount++
		require.LessOrEqual(t, s.getCount, len(s.gets), "unexpected get request")
		return s.gets[s.getCount-1]
	})
	testserver.AddDefaultHandlers(server)

	cfg := &databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: s.transport}
	if s.transport != nil {
		httptransport.RetryReads((*config.Config)(cfg))
	}
	client, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	r := (&ResourceApp{}).New(client)
	// As bundle apply sends it (see apply.go).
	ctx := env.Set(httptransport.WithWriteTracking(withoutDeployWait(t.Context())), retry.IntervalMsVariable, "1")
	ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)
	name, _, err := r.DoCreate(ctx, &AppState{Name: "test-app"})
	return name, err
}

var (
	appTimeout = testserver.Response{
		StatusCode: 504,
		Body:       map[string]string{"error_code": "DEADLINE_EXCEEDED", "message": ""},
	}
	appNotFound = testserver.Response{
		StatusCode: 404,
		Body:       map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "App test-app does not exist."},
	}
	appAlreadyExists = testserver.Response{
		StatusCode: 409,
		Body:       map[string]string{"error_code": "ALREADY_EXISTS", "message": "An app with the same name already exists."},
	}
)

func testApp(created time.Time, state apps.ComputeState) apps.App {
	return apps.App{
		Name:          "test-app",
		CreateTime:    created.UTC().Format(time.RFC3339),
		Creator:       testserver.TestUser.UserName,
		ComputeStatus: &apps.ComputeStatus{State: state},
	}
}

func TestAppDoCreate_UsesAppAnEarlierUncertainCreateMade(t *testing.T) {
	// The first create times out while an old app is DELETING. Its request lands once the old app
	// is gone, so the next create is rejected because our own app holds the name.
	s := &appCreateScript{
		creates: []any{appTimeout, appAlreadyExists},
		gets: []any{
			testApp(time.Now().Add(-time.Hour), apps.ComputeStateDeleting),
			testApp(time.Now(), apps.ComputeStateStopped),
		},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 2, s.createCount)
}

// After an uncertain create, a create rejected because the name is taken by an app that reads as
// missing is repeated: the old app went away in between. The framework handles this without an
// uncertain create (name_field), but only DoCreate knows when the uncertain request was sent.
func TestAppDoCreate_RepeatsAfterAnUncertainCreateWhenTheNameIsFreed(t *testing.T) {
	s := &appCreateScript{
		creates: []any{appTimeout, appAlreadyExists, testApp(time.Now(), apps.ComputeStateStopped)},
		gets: []any{
			testApp(time.Now().Add(-time.Hour), apps.ComputeStateDeleting),
			appNotFound,
		},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 3, s.createCount)
	assert.Equal(t, 2, s.getCount)
}

// After an uncertain create, a read that fails other than with a 404 leaves the create's own
// rejection as the error.
func TestAppDoCreate_KeepsTheRejectionWhenTheLookupIsDenied(t *testing.T) {
	denied := testserver.Response{
		StatusCode: 403,
		Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "not allowed"},
	}
	s := &appCreateScript{
		creates: []any{appTimeout, appAlreadyExists},
		gets: []any{
			testApp(time.Now().Add(-time.Hour), apps.ComputeStateDeleting),
			denied,
		},
	}
	_, err := s.doCreate(t)
	require.Error(t, err)
	assert.True(t, IsAlreadyExists(err), "expected the create's rejection, got %v", err)
	assert.Equal(t, 2, s.createCount)
}

func TestAppDoCreate_RejectsAppThatPredatesTheUncertainCreate(t *testing.T) {
	// As above, but the app that holds the name was created before the first create was sent.
	s := &appCreateScript{
		creates: []any{appTimeout, appAlreadyExists},
		gets: []any{
			testApp(time.Now().Add(-2*time.Hour), apps.ComputeStateDeleting),
			testApp(time.Now().Add(-time.Hour), apps.ComputeStateStopped),
		},
	}
	_, err := s.doCreate(t)
	require.ErrorContains(t, err, "app test-app exists but was not created by this deployment")
}

func TestAppDoCreate_LooksUpOnceAfterUnappliedTimeout(t *testing.T) {
	// The timed-out create was not applied: one lookup finds no app, and the create is repeated.
	s := &appCreateScript{
		creates: []any{appTimeout, testApp(time.Now(), apps.ComputeStateStopped)},
		gets:    []any{appNotFound},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 1, s.getCount)
}

func TestAppDoCreate_GivesUpWhenTheLookupKeepsFailing(t *testing.T) {
	// The lookup after the timed-out create fails on every attempt of its retries; recovery does
	// not look again, and the create error is returned.
	lookupFails := testserver.Response{
		StatusCode: 500,
		Body:       map[string]string{"error_code": "INTERNAL_ERROR", "message": ""},
	}
	s := &appCreateScript{
		creates: []any{appTimeout},
		gets:    []any{lookupFails, lookupFails, lookupFails},
	}
	_, err := s.doCreate(t)
	requireStatus(t, err, 504)
	assert.Equal(t, 1, s.createCount)
	assert.Equal(t, 1+retry.MaxRetries, s.getCount)
}

func TestAppDoCreate_UsesAppAfterSDKRetriedReset(t *testing.T) {
	// The first create lands but its connection is reset; the SDK repeats it, and the repeat is
	// rejected because our own app holds the name.
	s := &appCreateScript{
		creates:   []any{testApp(time.Now(), apps.ComputeStateStopped), appAlreadyExists},
		gets:      []any{testApp(time.Now(), apps.ComputeStateStopped)},
		transport: &resetFirstCreate{},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 2, s.createCount, "the SDK repeats the reset create")
	assert.Equal(t, 1, s.getCount)
}

func TestAppDoCreate_RejectsTakenNameAfterSDKRetriedReset(t *testing.T) {
	// As above, but the app that holds the name was created before the first create was sent.
	s := &appCreateScript{
		creates:   []any{appAlreadyExists, appAlreadyExists},
		gets:      []any{testApp(time.Now().Add(-time.Hour), apps.ComputeStateStopped)},
		transport: &resetFirstCreate{},
	}
	_, err := s.doCreate(t)
	require.ErrorContains(t, err, "app test-app exists but was not created by this deployment")
	requireStatus(t, err, 409)
}

// A deployment refused while the compute is still starting, as after a deploy whose wait for a new
// app failed, is repeated once the compute settles.
func TestAppDoUpdate_DeploysOnceComputeLeavesStarting(t *testing.T) {
	server := testserver.New(t)
	compute := fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateStarting}, settled: new(apps.ComputeStateActive)}
	compute.register(t, server)
	succeeded := apps.AppDeployment{
		DeploymentId: "deploy-1",
		Status:       &apps.AppDeploymentStatus{State: apps.AppDeploymentStateSucceeded},
	}
	deploys := 0
	server.Handle("POST", "/api/2.0/apps/{name}/deployments", func(req testserver.Request) any {
		deploys++
		// Refused until a read has found the compute settled.
		if compute.gets <= len(compute.transitional) {
			return appBadRequest(appComputeStartingDeployMessage)
		}
		return succeeded
	})
	server.Handle("GET", "/api/2.0/apps/{name}/deployments/{deployment_id}", func(req testserver.Request) any {
		return succeeded
	})
	r := newAppForServer(t, server)

	config := &AppState{Name: "test-app", SourceCodePath: "/Workspace/app", Lifecycle: &StateLifecycle{Started: new(true)}}
	entry := &PlanEntry{
		Changes:     deployplan.Changes{"source_code_path": {Action: deployplan.Update}},
		RemoteState: &AppRemote{Lifecycle: &StateLifecycle{Started: new(true)}},
	}
	_, err := r.DoUpdate(t.Context(), "test-app", config, entry)
	require.NoError(t, err)
	assert.Equal(t, 0, compute.starts)
	// appdeploy.Deploy repeats the deployment once on its own; the third follows the wait.
	assert.Equal(t, 3, deploys)
}

// loseResponse sends every request to base and counts the deployment requests. For the first
// times requests that lose accepts, it drops the response and returns err, or, with body set, a
// 200 with that body: the backend applied the request, and the client can't tell.
type loseResponse struct {
	base        http.RoundTripper
	lose        func(*http.Request) bool
	err         error
	body        string
	times       int
	lost        int
	deployments int
}

func isDeploymentRequest(r *http.Request) bool {
	return r.Method == http.MethodPost && r.URL.Path == "/api/2.0/apps/test-app/deployments"
}

func (l *loseResponse) RoundTrip(r *http.Request) (*http.Response, error) {
	if isDeploymentRequest(r) {
		l.deployments++
	}
	resp, err := l.base.RoundTrip(r)
	if err != nil || l.lost >= l.times || !l.lose(r) {
		return resp, err
	}
	resp.Body.Close()
	l.lost++
	if l.body != "" {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(l.body)),
			Request:    r,
		}, nil
	}
	return nil, l.err
}

// A new app with started: true is deployed right after its create. A deployment request that
// may have been applied is not sent again, by Deploy or by the retries of the wait for the new
// app: each one starts another deployment. A failed read on the way is still retried.
func TestAppDoCreate_DeploysOnce(t *testing.T) {
	isAppRead := func(r *http.Request) bool {
		return r.Method == http.MethodGet && r.URL.Path == "/api/2.0/apps/test-app"
	}
	windowsReset := &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("wsarecv", syscall.Errno(10054))}
	tests := []struct {
		name    string
		lose    func(*http.Request) bool
		err     error
		body    string
		times   int
		wantErr bool
	}{
		{name: "deployment request closed before the response", lose: isDeploymentRequest, err: io.EOF, times: 1, wantErr: true},
		{name: "deployment request reset on Windows", lose: isDeploymentRequest, err: windowsReset, times: 1, wantErr: true},
		// Deploy returning the error must not repeat the wait for the new app, which deploys it.
		{name: "every deployment request closed before the response", lose: isDeploymentRequest, err: io.EOF, times: 10, wantErr: true},
		// The SDK can't parse the answer, so it can't tell whether the deployment started.
		{name: "deployment answered with a body that is not JSON", lose: isDeploymentRequest, body: "<html>OK</html>", times: 1, wantErr: true},
		{name: "read of the new app closed before the response", lose: isAppRead, err: io.EOF, times: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			transport := &loseResponse{base: http.DefaultTransport, lose: tc.lose, err: tc.err, body: tc.body, times: tc.times}
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: transport})
			require.NoError(t, err)
			r := (&ResourceApp{}).New(client)
			ctx := env.Set(cmdio.MockDiscard(t.Context()), retry.IntervalMsVariable, "1")
			ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)

			_, _, err = r.DoCreate(ctx, &AppState{
				Name: "test-app", SourceCodePath: "/Workspace/Users/tester@databricks.com/app",
				Lifecycle: &StateLifecycle{Started: new(true)},
			})
			assert.Equal(t, 1, transport.deployments)
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, retry.ErrNotRepeatable)
				if tc.err != nil {
					assert.ErrorIs(t, err, tc.err)
				}
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// sdkRepeatsDeployment applies the first deployment request and resets its connection, which the
// SDK answers by sending the request again, and rejects that repeat with rejection, as the API
// does while the deployment the first one started is in progress or has the compute starting.
type sdkRepeatsDeployment struct {
	base        http.RoundTripper
	rejection   string
	deployments int
}

func (s *sdkRepeatsDeployment) RoundTrip(r *http.Request) (*http.Response, error) {
	if !isDeploymentRequest(r) {
		return s.base.RoundTrip(r)
	}
	s.deployments++
	switch s.deployments {
	case 1:
		resp, err := s.base.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		resp.Body.Close()
		return nil, errors.New("read tcp 127.0.0.1:1->127.0.0.1:2: read: connection reset by peer")
	case 2:
		body, err := json.Marshal(map[string]string{"error_code": "INVALID_PARAMETER_VALUE", "message": s.rejection})
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(body)),
			Request:    r,
		}, nil
	}
	return s.base.RoundTrip(r)
}

// The rejection of the SDK's own repeat of a deployment request that may have been applied does
// not make Deploy, or the wait for a starting compute around it, send it again, and the error is
// not one a caller repeats.
func TestAppDoCreate_DeploysOnceAfterSDKRepeat(t *testing.T) {
	for _, rejection := range []string{
		"Cannot deploy app test-app as there is an active deployment in progress.",
		"Cannot deploy app test-app as it is not in RUNNING state: it is still starting. Please wait until it is RUNNING and try again.",
	} {
		t.Run(rejection, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			transport := &sdkRepeatsDeployment{base: http.DefaultTransport, rejection: rejection}
			cfg := &databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: transport}
			httptransport.RetryReads((*config.Config)(cfg))
			client, err := databricks.NewWorkspaceClient(cfg)
			require.NoError(t, err)
			r := (&ResourceApp{}).New(client)
			ctx := env.Set(cmdio.MockDiscard(t.Context()), retry.IntervalMsVariable, "1")
			ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)

			_, _, err = r.DoCreate(ctx, &AppState{
				Name: "test-app", SourceCodePath: "/Workspace/Users/tester@databricks.com/app",
				Lifecycle: &StateLifecycle{Started: new(true)},
			})
			require.Error(t, err)
			assert.ErrorIs(t, err, retry.ErrNotRepeatable)
			assert.False(t, retry.IsTransient(ctx, err))
			assert.Equal(t, 2, transport.deployments)
		})
	}
}

// stoppedNewApp reports the new app's compute as STOPPED on its first read, as when a new app comes
// up without it, so the create starts it, and answers the first failStarts start requests with a
// 500, after sending them on if applyStarts is set.
type stoppedNewApp struct {
	base        http.RoundTripper
	failStarts  int
	applyStarts bool
	reads       int
	starts      int
	deployments int
}

func (s *stoppedNewApp) RoundTrip(r *http.Request) (*http.Response, error) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/2.0/apps/test-app/start":
		s.starts++
		if s.starts <= s.failStarts {
			if s.applyStarts {
				resp, err := s.base.RoundTrip(r)
				if err != nil {
					return nil, err
				}
				resp.Body.Close()
			}
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error_code": "INTERNAL_ERROR", "message": "Injected fault"}`)),
				Request:    r,
			}, nil
		}
	case isDeploymentRequest(r):
		s.deployments++
	}
	resp, err := s.base.RoundTrip(r)
	if err != nil || r.Method != http.MethodGet || r.URL.Path != "/api/2.0/apps/test-app" {
		return resp, err
	}
	s.reads++
	if s.reads > 1 {
		return resp, nil
	}
	var app map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&app); err != nil {
		return nil, err
	}
	resp.Body.Close()
	app["compute_status"] = map[string]string{"state": string(apps.ComputeStateStopped)}
	body, err := json.Marshal(app)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Del("Content-Length")
	return resp, nil
}

// A start of a new app that fails with a 500 is sent again, since a start that was applied is
// rejected and then read (see appdeploy.Start), up to MaxRetries times. The deployment follows
// only a successful start.
func TestAppDoCreate_RetriesTheStart(t *testing.T) {
	for _, tc := range []struct {
		name            string
		failStarts      int
		applyStarts     bool
		wantStarts      int
		wantDeployments int
	}{
		{name: "one failed start", failStarts: 1, wantStarts: 2, wantDeployments: 1},
		// The repeat is rejected because the compute is ACTIVE, and Start reads it instead.
		{name: "one start applied, then answered with a 500", failStarts: 1, applyStarts: true, wantStarts: 2, wantDeployments: 1},
		{name: "every start fails", failStarts: 10, wantStarts: retry.MaxRetries + 1, wantDeployments: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := testserver.New(t)
			testserver.AddDefaultHandlers(server)
			transport := &stoppedNewApp{base: http.DefaultTransport, failStarts: tc.failStarts, applyStarts: tc.applyStarts}
			client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: transport})
			require.NoError(t, err)
			r := (&ResourceApp{}).New(client)
			ctx := env.Set(cmdio.MockDiscard(t.Context()), retry.IntervalMsVariable, "1")
			ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)

			_, _, err = r.DoCreate(ctx, &AppState{
				Name: "test-app", SourceCodePath: "/Workspace/Users/tester@databricks.com/app",
				Lifecycle: &StateLifecycle{Started: new(true)},
			})
			assert.Equal(t, tc.wantStarts, transport.starts)
			assert.Equal(t, tc.wantDeployments, transport.deployments)
			if tc.wantDeployments == 0 {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

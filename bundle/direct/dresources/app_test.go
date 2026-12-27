package dresources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAppDoCreate_RetriesWhenAppIsDeleting verifies that DoCreate retries while
// an app already exists but is in DELETING state, and warns about the wait once.
// withoutDeployWait skips the wait for the deployment of the new app, for tests of the create
// request alone.
func withoutDeployWait(ctx context.Context) context.Context {
	return WithResourceMaxWait(ctx, 0)
}

func TestAppDoCreate_RetriesWhenAppIsDeleting(t *testing.T) {
	server := testserver.New(t)

	createCallCount := 0
	getCallCount := 0

	server.Handle("POST", "/api/2.0/apps", func(req testserver.Request) any {
		createCallCount++
		if createCallCount <= 2 {
			return testserver.Response{
				StatusCode: 409,
				Body: map[string]string{
					"error_code": "ALREADY_EXISTS",
					"message":    "Failed to create app test-app. An app with the same name already exists.",
				},
			}
		}
		return apps.App{
			Name: "test-app",
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateActive,
			},
		}
	})

	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		getCallCount++
		// The old app is deleting until the create that succeeds replaces it.
		state := apps.ComputeStateDeleting
		if createCallCount > 2 {
			state = apps.ComputeStateActive
		}
		return apps.App{
			Name: req.Vars["name"],
			ComputeStatus: &apps.ComputeStatus{
				State: state,
			},
		}
	})

	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	var logs bytes.Buffer
	ctx := log.NewContext(t.Context(), slog.New(slog.NewTextHandler(&logs, nil)))
	name, _, err := r.DoCreate(ctx, &AppState{Name: "test-app"})

	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 3, createCallCount, "expected Create to be called three times (2 retries)")
	assert.Equal(t, 3, getCallCount, "expected Get to be called after each rejected create, and once to wait for the new app")
	assert.Equal(t, 1, strings.Count(logs.String(), appDeletingRetryMessage("test-app")), logs.String())
}

// TestAppDoCreate_StopsWhenAppCannotBeRead verifies that DoCreate returns the create's error,
// without retrying, when the read of the existing app fails with something other than not found.
func TestAppDoCreate_StopsWhenAppCannotBeRead(t *testing.T) {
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
		return testserver.Response{
			StatusCode: 403,
			Body: map[string]string{
				"error_code": "PERMISSION_DENIED",
				"message":    "User does not have permission to read the app.",
			},
		}
	})

	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	_, _, err = r.DoCreate(t.Context(), &AppState{Name: "test-app"})

	require.ErrorIs(t, err, apierr.ErrAlreadyExists)
	assert.Equal(t, 1, createCallCount, "expected Create to be called once")
	assert.Equal(t, 1, getCallCount, "expected Get to be called once to check app state")
}

// TestAppDoCreate_StopsWhenNameStaysTakenButAppIsNotFound verifies that DoCreate gives up with
// the create's error when the name stays taken while reads keep finding no app.
func TestAppDoCreate_StopsWhenNameStaysTakenButAppIsNotFound(t *testing.T) {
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
		return testserver.Response{
			StatusCode: 404,
			Body: map[string]string{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    "App not found.",
			},
		}
	})

	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	_, _, err = r.DoCreate(t.Context(), &AppState{Name: "test-app"})

	require.ErrorIs(t, err, apierr.ErrAlreadyExists)
	assert.Equal(t, 1+maxAppCreateRetriesAfterNotFound, createCallCount)
	assert.Equal(t, 1+maxAppCreateRetriesAfterNotFound, getCallCount)
}

// TestAppDoCreate_StopsWhenAppIsActive verifies that DoCreate does not retry when an app
// with the same name exists and is not being deleted.
func TestAppDoCreate_StopsWhenAppIsActive(t *testing.T) {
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
		return apps.App{
			Name: req.Vars["name"],
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateActive,
			},
		}
	})

	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	_, _, err = r.DoCreate(t.Context(), &AppState{Name: "test-app"})

	require.ErrorIs(t, err, apierr.ErrAlreadyExists)
	assert.Equal(t, 1, createCallCount, "expected Create to be called once")
	assert.Equal(t, 1, getCallCount, "expected Get to be called once to check app state")
}

// TestAppDoCreate_RetriesWhenGetReturnsNotFound verifies that DoCreate retries
// when the app was just deleted between the create call and the get call.
func TestAppDoCreate_RetriesWhenGetReturnsNotFound(t *testing.T) {
	server := testserver.New(t)

	createCallCount := 0
	getCallCount := 0

	server.Handle("POST", "/api/2.0/apps", func(req testserver.Request) any {
		createCallCount++
		if createCallCount == 1 {
			return testserver.Response{
				StatusCode: 409,
				Body: map[string]string{
					"error_code": "ALREADY_EXISTS",
					"message":    "Failed to create app test-app. An app with the same name already exists.",
				},
			}
		}
		return apps.App{
			Name: "test-app",
			ComputeStatus: &apps.ComputeStatus{
				State: apps.ComputeStateActive,
			},
		}
	})

	server.Handle("GET", "/api/2.0/apps/{name}", func(req testserver.Request) any {
		getCallCount++
		return testserver.Response{
			StatusCode: 404,
			Body: map[string]string{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    "App not found.",
			},
		}
	})

	testserver.AddDefaultHandlers(server)

	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:  server.URL,
		Token: "testtoken",
	})
	require.NoError(t, err)

	r := (&ResourceApp{}).New(client)
	name, _, err := r.DoCreate(withoutDeployWait(t.Context()), &AppState{Name: "test-app"})

	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 2, createCallCount, "expected Create to be called twice")
	assert.Equal(t, 1, getCallCount, "expected Get to be called once to check app state")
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

	ctx := env.Set(withoutDeployWait(t.Context()), retry.IntervalMsVariable, "1")
	ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)
	name, _, err := createLikeDeploy[AppRemote](t, ctx, "apps", client, &AppState{Name: "test-app"})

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

func TestAppDoUpdate_RetriesWhileComputeSettles(t *testing.T) {
	tests := []struct {
		name string
		// planStarted is the compute started state recorded at plan time.
		planStarted bool
		// lifecycleStarted is lifecycle.started in the config; nil means not set.
		lifecycleStarted *bool
		compute          fakeAppCompute
		wantUpdates      int
		wantStarts       int
		wantStops        int
		wantDeploys      int
		wantMissing      bool
	}{
		{
			name:        "retries after compute leaves UPDATING",
			planStarted: true,
			compute:     fakeAppCompute{transitional: []apps.ComputeState{apps.ComputeStateUpdating}, settled: new(apps.ComputeStateActive)},
			wantUpdates: 2,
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
					return appBadRequest(appComputeUpdatingUpdateMessage)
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
	// thumbnail is the app's thumbnail in the config.
	thumbnail string

	createCount int
	getCount    int
	// thumbnails are the thumbnails uploaded.
	thumbnails []string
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
	server.Handle("PATCH", "/api/2.0/apps/{name}/thumbnail", func(req testserver.Request) any {
		var body apps.UpdateAppThumbnailRequest
		require.NoError(t, json.Unmarshal(req.Body, &body))
		require.NotNil(t, body.AppThumbnail)
		s.thumbnails = append(s.thumbnails, body.AppThumbnail.Thumbnail)
		return apps.App{Name: req.Vars["name"]}
	})
	testserver.AddDefaultHandlers(server)

	cfg := &databricks.Config{Host: server.URL, Token: "testtoken", HTTPTransport: s.transport}
	if s.transport != nil {
		httptransport.RetryReads((*config.Config)(cfg))
	}
	client, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	ctx := env.Set(withoutDeployWait(t.Context()), retry.IntervalMsVariable, "1")
	ctx = WithCurrentUser(ctx, testserver.TestUser.UserName)
	name, _, err := createLikeDeploy[AppRemote](t, ctx, "apps", client, &AppState{Name: "test-app", Thumbnail: s.thumbnail})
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

var appCanceled = testserver.Response{
	StatusCode: 499,
	Body:       map[string]string{"error_code": "CANCELLED", "message": ""},
}

func TestAppDoCreate_UsesAppALandedCanceledCreateMadeAfterDeletionWait(t *testing.T) {
	// The first create is rejected while the old app is DELETING. The next one lands but its
	// response is 499, so the app holding the name is ours.
	created := time.Now().Add(time.Second)
	s := &appCreateScript{
		creates: []any{appAlreadyExists, appCanceled},
		gets: []any{
			testApp(time.Now().Add(-time.Hour), apps.ComputeStateDeleting),
			testApp(created, apps.ComputeStateStopped),
		},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 2, s.createCount)
	assert.Equal(t, 2, s.getCount)
}

func TestAppDoCreate_UploadsThumbnailOfRecoveredApp(t *testing.T) {
	// The timed-out create was applied: recovery uses the app, and uploads the thumbnail that
	// DoCreate would have uploaded after the create.
	s := &appCreateScript{
		creates:   []any{appTimeout},
		gets:      []any{testApp(time.Now(), apps.ComputeStateStopped)},
		thumbnail: "aW1hZ2U=",
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 1, s.createCount)
	assert.Equal(t, []string{"aW1hZ2U="}, s.thumbnails)
}

func TestAppDoCreate_WaitsOutDeletionAcrossTimeouts(t *testing.T) {
	// Every create times out while the old app is DELETING: each waits for the deletion, as a
	// create rejected with "already exists" does, instead of spending recovery's repeats.
	old := testApp(time.Now().Add(-time.Hour), apps.ComputeStateDeleting)
	s := &appCreateScript{
		creates: []any{appTimeout, appTimeout, appTimeout, testApp(time.Now(), apps.ComputeStateStopped)},
		gets:    []any{old, old, old},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 4, s.createCount)
}

func TestAppDoCreate_StopsAfterNotFoundLimitAfterSDKRetriedReset(t *testing.T) {
	// The SDK repeats a reset create, and every create is rejected while the app cannot be read:
	// DoCreate repeats the create maxAppCreateRetriesAfterNotFound times, and recovery does not
	// repeat it again, since its lookup cannot read the app either.
	creates := slices.Repeat([]any{appAlreadyExists}, 2+maxAppCreateRetriesAfterNotFound)
	s := &appCreateScript{
		creates:   creates,
		gets:      slices.Repeat([]any{appNotFound}, 1+maxAppCreateRetriesAfterNotFound),
		transport: &resetFirstCreate{},
	}
	_, err := s.doCreate(t)
	requireStatus(t, err, 409)
	assert.Equal(t, 2+maxAppCreateRetriesAfterNotFound, s.createCount)
}

func TestAppDoCreate_UsesTheAppTheConflictCheckFound(t *testing.T) {
	// The SDK repeats a reset create that landed, and the repeat is rejected. DoCreate's read
	// finds our app and hands it to recovery, so a failing second read cannot leave it untracked.
	s := &appCreateScript{
		creates:   []any{testApp(time.Now(), apps.ComputeStateStopped), appAlreadyExists},
		gets:      []any{testApp(time.Now(), apps.ComputeStateStopped)},
		transport: &resetFirstCreate{},
	}
	name, err := s.doCreate(t)
	require.NoError(t, err)
	assert.Equal(t, "test-app", name)
	assert.Equal(t, 1, s.getCount, "recovery does not read the app again")
}

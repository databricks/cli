package aircmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Canned fake responses that stand for an error rather than a body.
const (
	conflictResponse       = "conflict"
	serverErrorResponse    = "server error"
	notFinalizableResponse = "not finalizable"
	notImplementedResponse = "not implemented"
	cutOffResponse         = "cut off"
	unavailableResponse    = "unavailable"
	gatewayTimeoutResponse = "gateway timeout"
	forbiddenResponse      = "forbidden"
	notFoundResponse       = "not found"
	// hangingResponse is a listing that never answers.
	hangingResponse = "hangs"
)

// fakeModelServing serves registerModelPackage with responses, the staging status
// API with statuses, and finalizeModelPackage with finalizations, each in turn and
// then repeating the last; statuses default to SUCCEEDED, and finalizations to the
// finalized version. It records every request. A listing of the checkpoint's folder
// gets sourceListing, by default one file. Other paths are served by endpoints
// when set, else get an empty object (the SDK's config probe).
type fakeModelServing struct {
	t         *testing.T
	mu        sync.Mutex
	responses []string
	statuses  []string
	// statusDelay is how long each staging status call takes to answer.
	statusDelay      time.Duration
	finalizations    []string
	bodies           []registerModelPackageRequest
	statusRequests   []stagingStatusRequest
	finalizeRequests []finalizeModelPackageRequest
	endpoints        http.HandlerFunc
	// sourceListing is the body of a listing of the checkpoint's folder, or one of
	// the canned responses; sourceListings counts the listings.
	sourceListing  string
	sourceListings int
}

const (
	// Any listing counts, so a test sees one sent for a source that isn't a volume:
	// for models:/m-1 the path is /api/2.0/fs/directoriesmodels:/m-1.
	sourceDirectoriesPath = "/api/2.0/fs/directories"
	oneFileListing        = `{"contents": [{"path": "/Volumes/main/models/weights/qwen3_8b/config.json", "is_directory": false}]}`
	emptyListing          = `{}`
)

// listings is how many times the checkpoint's folder was listed.
func (f *fakeModelServing) listings() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sourceListings
}

func newFakeModelServing(t *testing.T, responses ...string) *fakeModelServing {
	return &fakeModelServing{t: t, responses: responses}
}

func (f *fakeModelServing) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case registerModelPackagePath:
		// However the request is sent, it declares JSON and its length.
		assert.Equal(f.t, "application/json", r.Header.Get("Content-Type"))
		assert.Positive(f.t, r.ContentLength)
		var body registerModelPackageRequest
		if !f.decode(w, r, &body) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.bodies = append(f.bodies, body)
		f.respond(w, f.responses, len(f.bodies))
	case stagingStatusPath:
		var body stagingStatusRequest
		if !f.decode(w, r, &body) {
			return
		}
		// A status call that takes longer than the poll interval, as a stalled one does.
		time.Sleep(f.statusDelay)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.statusRequests = append(f.statusRequests, body)
		statuses := f.statuses
		if len(statuses) == 0 {
			statuses = []string{statusSucceeded}
		}
		f.respond(w, statuses, len(f.statusRequests))
	case finalizeModelPackagePath:
		var body finalizeModelPackageRequest
		if !f.decode(w, r, &body) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.finalizeRequests = append(f.finalizeRequests, body)
		finalizations := f.finalizations
		if len(finalizations) == 0 {
			finalizations = []string{finalizedResponse}
		}
		f.respond(w, finalizations, len(f.finalizeRequests))
	default:
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, sourceDirectoriesPath) {
			f.mu.Lock()
			f.sourceListings++
			listing := f.sourceListing
			f.mu.Unlock()
			switch listing {
			case "":
				listing = oneFileListing
			case hangingResponse:
				// It ends when the client gives up on it.
				<-r.Context().Done()
				return
			}
			f.respond(w, []string{listing}, 1)
			return
		}
		if f.endpoints != nil {
			f.endpoints(w, r)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}
}

// decode reads a request body into v, failing the request (not the handler
// goroutine) when it can't.
func (f *fakeModelServing) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	raw, err := io.ReadAll(r.Body)
	if !assert.NoError(f.t, err) || !assert.NoError(f.t, json.Unmarshal(raw, v)) {
		w.WriteHeader(http.StatusInternalServerError)
		return false
	}
	return true
}

// respond writes the nth (1-based) of responses, repeating the last.
func (f *fakeModelServing) respond(w http.ResponseWriter, responses []string, n int) {
	switch body := responses[min(n, len(responses))-1]; body {
	case conflictResponse:
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error_code": "RESOURCE_CONFLICT", "message": "The idempotency key can't be used for this registration. Use a new key."}`))
	case serverErrorResponse:
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "Something went wrong."}`))
	case notFinalizableResponse:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error_code": "BAD_REQUEST", "message": "Version 3 of model main.models.qwen can't be finalized yet: the checkpoint's weights haven't been copied into it."}`))
	case notImplementedResponse:
		w.WriteHeader(http.StatusNotImplemented)
		_, _ = w.Write([]byte(`{"error_code": "NOT_IMPLEMENTED", "message": "This API isn't available in this workspace."}`))
	case gatewayTimeoutResponse:
		// A gateway's own answer, which has no message.
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error_code": "DEADLINE_EXCEEDED", "message": ""}`))
	case notFoundResponse:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error_code": "NOT_FOUND", "message": "The directory being accessed is not found."}`))
	case forbiddenResponse:
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code": "PERMISSION_DENIED", "message": "User does not have READ VOLUME on the volume."}`))
	case unavailableResponse:
		// An answer the SDK repeats a request after, where it can.
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error_code": "TEMPORARILY_UNAVAILABLE", "message": "The service is temporarily unavailable."}`))
	case cutOffResponse:
		// The server closes a connection whose handler wrote less than it declared,
		// so the client's read of the body ends early.
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte(`{"model_id": "m-1"`))
	default:
		_, _ = w.Write([]byte(body))
	}
}

func (f *fakeModelServing) start() *httptest.Server {
	srv := httptest.NewServer(f)
	f.t.Cleanup(srv.Close)
	return srv
}

func (f *fakeModelServing) requests() []registerModelPackageRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]registerModelPackageRequest(nil), f.bodies...)
}

const (
	stagingInProgress = `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3", "ready": false,
		"staging_status": {"state": "IN_PROGRESS", "model_artifact": {"state": "IN_PROGRESS"}, "environment_artifact": {"state": "SUCCEEDED"}}}`
	stagingSucceeded = `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3", "ready": false,
		"staging_status": {"state": "SUCCEEDED", "model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`
	stagingReady = `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3", "ready": true,
		"staging_status": {"state": "SUCCEEDED", "model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`
	stagingFailed = `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3", "ready": false,
		"staging_status": {"state": "FAILED", "model_artifact": {"state": "FAILED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`

	statusInProgress = `{"status": {"state": "IN_PROGRESS", "model_artifact": {"state": "IN_PROGRESS"}, "environment_artifact": {"state": "SUCCEEDED"}}}`
	statusSucceeded  = `{"status": {"state": "SUCCEEDED", "model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`
	statusFailed     = `{"status": {"state": "FAILED", "model_artifact": {"state": "FAILED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`

	finalizedResponse = `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3",
		"staging_status": {"state": "IN_PROGRESS", "model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "IN_PROGRESS"}}}`
)

// fastRetries shortens the pause before air models register repeats a failed request.
func fastRetries(ctx context.Context) context.Context {
	return env.Set(ctx, retry.IntervalMsVariable, "1")
}

func checkpointRequest() registerModelPackageRequest {
	return registerModelPackageRequest{
		ModelSource:    "/Volumes/main/models/weights/qwen3_8b",
		UCModel:        "main.models.qwen",
		IdempotencyKey: "key-1",
		Engine: &modelPackageEngine{
			Environment: modelPackageEnvironment{Version: "6"},
			Command:     "python -m vllm.entrypoints.openai.api_server --model qwen3_8b",
			Task:        "llm/v1/chat",
		},
	}
}

func registerTestCheckpoint(t *testing.T, fake *fakeModelServing, req registerModelPackageRequest) (*registerModelPackageResponse, []string, error) {
	t.Helper()
	srv := fake.start()
	var states []string
	resp, err := registerAndFinalize(fastRetries(t.Context()), newTestWorkspaceClient(t, srv.URL), req, time.Millisecond, func(r *registerModelPackageResponse) {
		states = append(states, r.weightsState())
	})
	return resp, states, err
}

func TestCleanFailureMessage(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    string
	}{
		{
			name:    "no reason",
			message: "",
			want:    "",
		},
		{
			name:    "blank reason",
			message: " \t\r\n ",
			want:    "",
		},
		{
			name:    "line break reads as a space",
			message: "Databricks couldn't copy the weights.\nTry again.",
			want:    "Databricks couldn't copy the weights. Try again.",
		},
		{
			name:    "carriage return and tab read as spaces",
			message: "One.\r\n\tTwo.",
			want:    "One. Two.",
		},
		{
			name:    "control character is escaped",
			message: "One. \x07 Two.",
			want:    `One. \u0007 Two.`,
		},
		{
			name:    "escape sequence is escaped",
			message: "\x1b[31mOne\x1b[0m.",
			want:    `\u001b[31mOne\u001b[0m.`,
		},
		{
			name:    "a reason with no full stop gets one",
			message: "Quota exceeded",
			want:    "Quota exceeded.",
		},
		{
			name:    "a question or exclamation mark ends the reason",
			message: "Is the key revoked?",
			want:    "Is the key revoked?",
		},
		{
			name:    "a reason ending in a multi-byte character gets a full stop",
			message: "Quota exceeded é",
			want:    "Quota exceeded é.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, cleanFailureMessage(tt.message))
		})
	}
}

func TestRegisterAndFinalizePollsStagingThenFinalizes(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	fake.statuses = []string{statusInProgress, statusSucceeded}
	req := checkpointRequest()

	resp, states, err := registerTestCheckpoint(t, fake, req)
	require.NoError(t, err)
	assert.True(t, resp.Ready)
	assert.Equal(t, "3", resp.ModelVersion)
	assert.Equal(t, []string{"IN_PROGRESS", "IN_PROGRESS", "SUCCEEDED"}, states)

	// One registration; the status is polled for the registered version until the
	// weights are copied, and the version is then finalized.
	assert.Equal(t, []registerModelPackageRequest{req}, fake.requests())
	assert.Equal(t, []stagingStatusRequest{{Model: "main.models.qwen", ModelVersion: "3"}, {Model: "main.models.qwen", ModelVersion: "3"}}, fake.statusRequests)
	assert.Equal(t, []finalizeModelPackageRequest{{UCModel: "main.models.qwen", ModelVersion: "3"}}, fake.finalizeRequests)
}

func TestRegisterAndFinalizeReportsTheFinalizedStagingStatus(t *testing.T) {
	fake := newFakeModelServing(t, stagingSucceeded)

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.NoError(t, err)
	// The environment is still being staged when the version is finalized.
	assert.Equal(t, stagingStateInProgress, resp.environmentState())
	assert.Empty(t, fake.statusRequests)
}

func TestRegisterAndFinalizeReturnsAReadyVersion(t *testing.T) {
	fake := newFakeModelServing(t, stagingReady)

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.NoError(t, err)
	assert.True(t, resp.Ready)
	assert.Empty(t, fake.statusRequests)
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterAndFinalizeRequiresAnIdempotencyKey(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	req := checkpointRequest()
	req.IdempotencyKey = ""

	resp, states, err := registerTestCheckpoint(t, fake, req)
	assert.ErrorContains(t, err, "needs an idempotency key")
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "INVALID_ARGS", code)
	assert.False(t, retryable)
	assert.Nil(t, resp)
	assert.Empty(t, states)
	assert.Empty(t, fake.requests())
}

func TestRegisterAndFinalizeReportsFailedStaging(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	fake.statuses = []string{statusFailed}

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.ErrorIs(t, err, errStagingFailed)
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "STAGING_FAILED", code)
	assert.True(t, retryable)
	assert.Equal(t, "3", resp.ModelVersion)
	assert.Len(t, fake.requests(), 1)
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterAndFinalizeReportsAFailureTheRegistrationReports(t *testing.T) {
	fake := newFakeModelServing(t, stagingFailed)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.ErrorIs(t, err, errStagingFailed)
	assert.Empty(t, fake.statusRequests)
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterAndFinalizeReturnsWhyTheServerWontFinalize(t *testing.T) {
	notStaged := strings.ReplaceAll(stagingInProgress, "IN_PROGRESS", "NOT_STAGED")
	fake := newFakeModelServing(t, notStaged)
	fake.finalizations = []string{notFinalizableResponse}

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	_, ok := errors.AsType[*finalizeError](err)
	assert.True(t, ok)
	assert.ErrorContains(t, err, "haven't been copied into it")
	assert.False(t, resp.Ready)
	// A version with no staging record isn't polled; the server says what to do.
	assert.Empty(t, fake.statusRequests)
	assert.Len(t, fake.finalizeRequests, 1)
}

// Staging statuses that break the contract: the server always reports a known state
// for both the weights and the serving environment.
var malformedStagingStatuses = map[string]struct {
	status  string
	wantErr string
}{
	"no status": {
		status:  `null`,
		wantErr: "it has no staging status",
	},
	"no weights": {
		status:  `{"state": "IN_PROGRESS", "environment_artifact": {"state": "SUCCEEDED"}}`,
		wantErr: "its staging status has no state for the weights",
	},
	"weights without a state": {
		status:  `{"state": "IN_PROGRESS", "model_artifact": {}, "environment_artifact": {"state": "SUCCEEDED"}}`,
		wantErr: "its staging status has no state for the weights",
	},
	"unknown weights state": {
		status:  `{"state": "IN_PROGRESS", "model_artifact": {"state": "COPYING"}, "environment_artifact": {"state": "SUCCEEDED"}}`,
		wantErr: `unknown state "COPYING" for the weights`,
	},
	"no environment": {
		status:  `{"state": "IN_PROGRESS", "model_artifact": {"state": "IN_PROGRESS"}}`,
		wantErr: "its staging status has no state for the serving environment",
	},
	"unknown environment state": {
		status:  `{"state": "IN_PROGRESS", "model_artifact": {"state": "IN_PROGRESS"}, "environment_artifact": {"state": "BUILDING"}}`,
		wantErr: `unknown state "BUILDING" for the serving environment`,
	},
	"control characters in the state": {
		status:  `{"state": "IN_PROGRESS", "model_artifact": {"state": "X\u001b[31m"}, "environment_artifact": {"state": "SUCCEEDED"}}`,
		wantErr: `unknown state "X\x1b[31m" for the weights`,
	},
}

func TestRegisterAndFinalizeRejectsAMalformedRegistrationStatus(t *testing.T) {
	for name, tt := range malformedStagingStatuses {
		t.Run(name, func(t *testing.T) {
			fake := newFakeModelServing(t, `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3", "ready": false, "staging_status": `+tt.status+`}`)

			resp, states, err := registerTestCheckpoint(t, fake, checkpointRequest())
			assert.ErrorContains(t, err, "air models register can't read Model Serving's response about version 3 of main.models.qwen: ")
			assert.ErrorContains(t, err, tt.wantErr)
			assert.Nil(t, resp)
			assert.Empty(t, states)
			assert.Empty(t, fake.statusRequests)
			assert.Empty(t, fake.finalizeRequests)
		})
	}
}

func TestRegisterAndFinalizeRejectsAMalformedPolledStatus(t *testing.T) {
	for name, tt := range malformedStagingStatuses {
		t.Run(name, func(t *testing.T) {
			fake := newFakeModelServing(t, stagingInProgress)
			fake.statuses = []string{`{"status": ` + tt.status + `}`, statusSucceeded}

			resp, states, err := registerTestCheckpoint(t, fake, checkpointRequest())
			assert.ErrorContains(t, err, tt.wantErr)
			code, retryable := modelErrorCode(err)
			assert.Equal(t, codeInternalError, code)
			assert.True(t, retryable)
			// It stops at the malformed status instead of reading it as progress.
			assert.Equal(t, []string{"IN_PROGRESS"}, states)
			assert.Len(t, fake.statusRequests, 1)
			assert.Empty(t, fake.finalizeRequests)
			assert.False(t, resp.Ready)
		})
	}
}

func TestRegisterAndFinalizeRejectsAMalformedFinalizedStatus(t *testing.T) {
	for name, tt := range malformedStagingStatuses {
		t.Run(name, func(t *testing.T) {
			fake := newFakeModelServing(t, stagingSucceeded)
			fake.finalizations = []string{`{"model_version": "3", "staging_status": ` + tt.status + `}`}

			resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
			_, ok := errors.AsType[*finalizeError](err)
			assert.True(t, ok)
			assert.ErrorContains(t, err, tt.wantErr)
			assert.False(t, resp.Ready)
		})
	}
}

func TestRegisterAndFinalizeUsesTheFinalizedStatusAsItIs(t *testing.T) {
	environmentFailed := strings.Replace(stagingSucceeded, `"environment_artifact": {"state": "SUCCEEDED"}`, `"environment_artifact": {"state": "FAILED"}`, 1)
	fake := newFakeModelServing(t, environmentFailed)
	fake.finalizations = []string{`{"model_version": "3", "staging_status": {"state": "SUCCEEDED", "model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`}

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.NoError(t, err)
	// The finalize response's status replaces the registration's, not merged with it.
	assert.Equal(t, stagingStateSucceeded, resp.environmentState())
}

func TestRegisterAndFinalizeRejectsAnotherFinalizedVersion(t *testing.T) {
	fake := newFakeModelServing(t, stagingSucceeded)
	fake.finalizations = []string{`{"model_version": "4"}`}

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	_, ok := errors.AsType[*finalizeError](err)
	assert.True(t, ok)
	assert.ErrorContains(t, err, `the server finalized version "4" instead`)
}

func TestRegisterAndFinalizeRejectsARegistrationWithoutAVersion(t *testing.T) {
	fake := newFakeModelServing(t, `{"model_id": "m-1", "uc_model": "main.models.qwen", "ready": false}`)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	assert.ErrorContains(t, err, "registering a version of main.models.qwen returned no version")
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterAndFinalizeRejectsAVersionThatIsntANumber(t *testing.T) {
	fake := newFakeModelServing(t, `{"model_id": "m-1", "uc_model": "main.models.qwen", "model_version": "3; rm", "ready": false, "staging_status": {"model_artifact": {"state": "SUCCEEDED"}, "environment_artifact": {"state": "SUCCEEDED"}}}`)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	assert.ErrorContains(t, err, `registering a version of main.models.qwen returned "3; rm", which isn't a version number`)
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegisterAndFinalizeRetriesTransientErrors(t *testing.T) {
	fake := newFakeModelServing(t, serverErrorResponse, stagingInProgress)
	fake.statuses = []string{serverErrorResponse, statusSucceeded}
	fake.finalizations = []string{serverErrorResponse, finalizedResponse}

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.NoError(t, err)
	assert.True(t, resp.Ready)
	assert.Len(t, fake.requests(), 2)
	assert.Len(t, fake.statusRequests, 2)
	assert.Len(t, fake.finalizeRequests, 2)
}

func TestRegisterAndFinalizeRetriesACutOffResponse(t *testing.T) {
	fake := newFakeModelServing(t, cutOffResponse, stagingInProgress)
	fake.statuses = []string{cutOffResponse, statusSucceeded}
	fake.finalizations = []string{cutOffResponse, finalizedResponse}

	resp, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	require.NoError(t, err)
	assert.True(t, resp.Ready)
	assert.Len(t, fake.requests(), 2)
	assert.Len(t, fake.statusRequests, 2)
	assert.Len(t, fake.finalizeRequests, 2)
}

func TestRegisterAndFinalizeDoesNotRepeatAnUnimplementedRequest(t *testing.T) {
	fake := newFakeModelServing(t, notImplementedResponse)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	assert.ErrorContains(t, err, "This API isn't available in this workspace.")
	assert.Len(t, fake.requests(), 1)
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "NOT_IMPLEMENTED", code)
	assert.False(t, retryable)
}

func TestRegisterAndFinalizeDescribesAnErrorWithoutAMessage(t *testing.T) {
	fake := newFakeModelServing(t, gatewayTimeoutResponse)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	assert.EqualError(t, err, "API request failed with 504 Gateway Timeout (DEADLINE_EXCEEDED) from POST "+registerModelPackagePath)
	assert.Len(t, fake.requests(), retry.MaxRetries+1)
	code, retryable := modelErrorCode(err)
	assert.Equal(t, "DEADLINE_EXCEEDED", code)
	assert.True(t, retryable)
}

func TestRegisterAndFinalizeGivesUpOnPersistentErrors(t *testing.T) {
	fake := newFakeModelServing(t, serverErrorResponse)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	assert.ErrorContains(t, err, "Something went wrong.")
	assert.Len(t, fake.requests(), retry.MaxRetries+1)
}

func TestRegisterAndFinalizeReturnsServerErrors(t *testing.T) {
	fake := newFakeModelServing(t, conflictResponse)

	_, _, err := registerTestCheckpoint(t, fake, checkpointRequest())
	assert.ErrorContains(t, err, "The idempotency key can't be used for this registration")
	assert.Len(t, fake.requests(), 1)
}

func TestRegisterAndFinalizeStopsWhenCanceled(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	srv := fake.start()
	ctx, cancel := context.WithCancel(t.Context())

	_, err := registerAndFinalize(ctx, newTestWorkspaceClient(t, srv.URL), checkpointRequest(), time.Hour, func(*registerModelPackageResponse) { cancel() })
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, fake.finalizeRequests)
}

func TestRegistrationRequestForCommandJSON(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, commandRegisterConfig)
	require.NoError(t, err)
	raw, err := json.Marshal(cfg.registrationRequest("k"))
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"model_source": "/Volumes/main/models/weights/qwen3_8b",
		"uc_model": "main.models.qwen",
		"idempotency_key": "k",
		"engine": {
			"environment": {"version": "6", "dependencies": ["einops==0.8.0"]},
			"command": "python -m vllm.entrypoints.openai.api_server --model qwen3_8b --port 8080",
			"task": "llm/v1/chat"
		}
	}`, string(raw))
}

func TestRegistrationRequestForDedicatedJSON(t *testing.T) {
	cfg, err := loadRegisterConfigText(t, dedicatedRegisterConfig)
	require.NoError(t, err)
	raw, err := json.Marshal(cfg.registrationRequest("k"))
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"model_source": "/Volumes/main/models/weights/qwen3_8b",
		"uc_model": "main.models.qwen",
		"idempotency_key": "k"
	}`, string(raw))
}

func TestRegisterModelPackageRequestJSON(t *testing.T) {
	raw, err := json.Marshal(checkpointRequest())
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"model_source": "/Volumes/main/models/weights/qwen3_8b",
		"uc_model": "main.models.qwen",
		"idempotency_key": "key-1",
		"engine": {
			"environment": {"version": "6"},
			"command": "python -m vllm.entrypoints.openai.api_server --model qwen3_8b",
			"task": "llm/v1/chat"
		}
	}`, string(raw))
}

func TestDedicatedRegistrationRequestJSON(t *testing.T) {
	req := registerModelPackageRequest{
		ModelSource:    "/Volumes/main/models/weights/qwen3_8b",
		UCModel:        "main.models.qwen",
		IdempotencyKey: "k",
	}
	raw, err := json.Marshal(req)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"model_source": "/Volumes/main/models/weights/qwen3_8b",
		"uc_model": "main.models.qwen",
		"idempotency_key": "k"
	}`, string(raw))
}

func TestRegistrationRequestDependenciesJSON(t *testing.T) {
	req := checkpointRequest()
	req.Engine.Environment.Dependencies = []string{"einops==0.8.0"}
	raw, err := json.Marshal(req.Engine.Environment)
	require.NoError(t, err)
	assert.JSONEq(t, `{"version": "6", "dependencies": ["einops==0.8.0"]}`, string(raw))
}

func TestStagingStatusAndFinalizeRequestJSON(t *testing.T) {
	raw, err := json.Marshal(stagingStatusRequest{Model: "main.models.qwen", ModelVersion: "3"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model": "main.models.qwen", "model_version": "3"}`, string(raw))

	raw, err = json.Marshal(finalizeModelPackageRequest{UCModel: "main.models.qwen", ModelVersion: "3"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"uc_model": "main.models.qwen", "model_version": "3"}`, string(raw))
}

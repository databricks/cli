package internal

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recorderStep is one request the CLI sends and the response the proxy relays.
type recorderStep struct {
	method string
	url    string
	status int
	body   string
}

// recordedSummaries runs steps through a recorder that drops failed attempts, as the proxy does,
// and returns "METHOD path" for each request left in out.requests.txt.
func recordedSummaries(t *testing.T, steps []recorderStep) []string {
	dir := t.TempDir()
	r := newRequestRecorder(t, nil, dir, true)
	for _, step := range steps {
		u, err := url.Parse(step.url)
		require.NoError(t, err)
		request := &testserver.Request{Method: step.method, URL: u}
		r.record(request)
		r.noteResponse(request, &testserver.EncodedResponse{StatusCode: step.status, Body: []byte(step.body)})
	}

	data, err := os.ReadFile(filepath.Join(dir, "out.requests.txt"))
	require.NoError(t, err)
	var summaries []string
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	for {
		var logged LoggedRequest
		err := decoder.Decode(&logged)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		summaries = append(summaries, logged.Method+" "+logged.Path)
	}
	return summaries
}

const (
	testProjectPath = "/api/2.0/postgres/projects/p"
	testBranchPath  = testProjectPath + "/branches/b"
	testInitBranch  = `{"name": "projects/p/branches/b", "status": {"current_state": "INIT"}}`
	testReadyBranch = `{"name": "projects/p/branches/b", "status": {"current_state": "READY"}}`
)

func TestRequestRecorderDropsWaitForRecoveredBranch(t *testing.T) {
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodPost, url: testProjectPath + "/branches?branch_id=b", status: http.StatusGatewayTimeout},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testInitBranch},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testReadyBranch},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testReadyBranch},
	})
	assert.Equal(t, []string{"POST " + testProjectPath + "/branches", "GET " + testBranchPath}, got)
}

func TestRequestRecorderEndsWaitAtNextNonGet(t *testing.T) {
	// The CLI stops waiting while the branch is still INIT (timeout), moves on, and reads the
	// branch again later, e.g. in the next plan: that read is not part of the wait.
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodPost, url: testProjectPath + "/branches?branch_id=b", status: http.StatusGatewayTimeout},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testInitBranch},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testInitBranch},
		{method: http.MethodPost, url: "/api/2.0/workspace-files/import-file/state.json", status: http.StatusOK},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testInitBranch},
	})
	assert.Equal(t, []string{
		"POST " + testProjectPath + "/branches",
		"POST /api/2.0/workspace-files/import-file/state.json",
		"GET " + testBranchPath,
	}, got)
}

func TestRequestRecorderKeepsReadsOfRecoveredEndpoint(t *testing.T) {
	// A recovered endpoint is read until pending_state is empty, whatever its current_state, so
	// its reads are not treated as a wait: only the lookup that found it is dropped.
	endpointPath := testBranchPath + "/endpoints/e"
	initEndpoint := `{"name": "projects/p/branches/b/endpoints/e", "status": {"current_state": "INIT"}}`
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodPost, url: testBranchPath + "/endpoints?endpoint_id=e", status: http.StatusGatewayTimeout},
		{method: http.MethodGet, url: endpointPath, status: http.StatusOK, body: initEndpoint},
		{method: http.MethodGet, url: endpointPath, status: http.StatusOK, body: initEndpoint},
	})
	assert.Equal(t, []string{"POST " + testBranchPath + "/endpoints", "GET " + endpointPath}, got)
}

func TestRequestRecorderDropsDefaultBranchReadOfRecoveredProject(t *testing.T) {
	project := `{"name": "projects/p", "status": {"default_branch": "projects/p/branches/b"}}`
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodPost, url: "/api/2.0/postgres/projects?project_id=p", status: http.StatusGatewayTimeout},
		{method: http.MethodGet, url: testProjectPath, status: http.StatusOK, body: project},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testInitBranch},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testReadyBranch},
		{method: http.MethodGet, url: testBranchPath, status: http.StatusOK, body: testReadyBranch},
	})
	assert.Equal(t, []string{"POST /api/2.0/postgres/projects", "GET " + testBranchPath}, got)
}

func TestRequestRecorderKeepsCreateWhosePollRecovered(t *testing.T) {
	// A poll answered with a transient error makes the create count as failed only until a later
	// poll succeeds: the CLI then finishes the operation instead of repeating the create, so an
	// identical create later in the script is a second request, not a repeat of the first.
	create := "/api/2.0/postgres/projects?project_id=p"
	poll := testProjectPath + "/operations/op1"
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodPost, url: create, status: http.StatusOK, body: `{"name": "projects/p/operations/op1"}`},
		{method: http.MethodGet, url: poll, status: http.StatusInternalServerError},
		{method: http.MethodGet, url: poll, status: http.StatusOK, body: `{"name": "projects/p/operations/op1", "done": true}`},
		{method: http.MethodPost, url: create, status: http.StatusOK, body: `{"name": "projects/p/operations/op2", "done": true}`},
	})
	assert.Equal(t, []string{
		"POST /api/2.0/postgres/projects",
		"GET " + poll,
		"POST /api/2.0/postgres/projects",
	}, got)
}

func TestRequestRecorderDropsDeleteRejectedAsBusy(t *testing.T) {
	busy := `{"error_code": "ABORTED", "message": "Another operation on this project is pending. Please try again later."}`
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodDelete, url: testProjectPath, status: http.StatusConflict, body: busy},
		{method: http.MethodDelete, url: testProjectPath, status: http.StatusConflict, body: busy},
		{method: http.MethodDelete, url: testProjectPath, status: http.StatusOK, body: `{"name": "projects/p/operations/op1", "done": true}`},
	})
	assert.Equal(t, []string{"DELETE " + testProjectPath}, got)
}

func TestRequestRecorderDropsEndpointDeleteRejectedDuringReconciliation(t *testing.T) {
	endpoint := testBranchPath + "/endpoints/e"
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodDelete, url: endpoint, status: http.StatusConflict, body: `{"error_code": "INVALID_STATE", "message": "Endpoint reconciliation still in progress"}`},
		{method: http.MethodDelete, url: endpoint, status: http.StatusOK, body: `{"name": "projects/p/operations/op1", "done": true}`},
	})
	assert.Equal(t, []string{"DELETE " + endpoint}, got)
}

func TestRequestRecorderKeepsUpdateRejectedAsAborted(t *testing.T) {
	// An etag conflict on an update is also ABORTED, but the CLI does not repeat it: a second
	// identical update later in the script is a separate request.
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodPatch, url: testProjectPath, status: http.StatusConflict, body: `{"error_code": "ABORTED"}`},
		{method: http.MethodPatch, url: testProjectPath, status: http.StatusOK, body: `{"name": "projects/p/operations/op1", "done": true}`},
	})
	assert.Equal(t, []string{"PATCH " + testProjectPath, "PATCH " + testProjectPath}, got)
}

func TestRequestRecorderKeepsRequestRejectedWithOtherConflict(t *testing.T) {
	// Only ABORTED marks a busy resource; the CLI does not repeat a request after another 409.
	got := recordedSummaries(t, []recorderStep{
		{method: http.MethodDelete, url: testProjectPath, status: http.StatusConflict, body: `{"error_code": "RESOURCE_CONFLICT"}`},
		{method: http.MethodDelete, url: testProjectPath, status: http.StatusOK, body: `{"name": "projects/p/operations/op1", "done": true}`},
	})
	assert.Equal(t, []string{"DELETE " + testProjectPath, "DELETE " + testProjectPath}, got)
}

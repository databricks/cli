package testserver

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	sdkworkspace "github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testVersion = "deployments/1/versions/1"

// workspaceWithStagedCreates holds deployment 1 at version 1 with a staged create per key.
func workspaceWithStagedCreates(keys ...string) *FakeWorkspace {
	workspace := NewFakeWorkspace("http://test.test", "token")
	d := &DmsDeployment{
		Versions: map[string]*bundledeployments.Version{
			"1": {Name: testVersion, VersionId: "1", Status: bundledeployments.VersionStatusVersionStatusInProgress},
		},
		Resources:  map[string]bundledeployments.Resource{},
		Operations: map[string]*bundledeployments.Operation{},
	}
	for _, key := range keys {
		name := testVersion + "/operations/" + key
		d.Operations[name] = &bundledeployments.Operation{
			Name:        name,
			ResourceKey: key,
			ActionType:  bundledeployments.OperationActionTypeOperationActionTypeCreate,
			Status:      operationStatusPending,
		}
	}
	workspace.DmsDeployments["1"] = d
	return workspace
}

// createdEntry records a successful create of key at sequence.
func createdEntry(key string, sequence int) string {
	return fmt.Sprintf(`{"operation": {"name": %q, "sequence_id": %d, "state": "{}", "resource_id": "id-%s", "error_message": "", "status": "OPERATION_STATUS_SUCCEEDED"}, "update_mask": "state,error_message,resource_id,status"}`,
		testVersion+"/operations/"+key, sequence, key)
}

func batchUpdate(workspace *FakeWorkspace, entries ...string) Response {
	return workspace.BatchUpdateOperations(Request{
		Body: []byte(`{"requests": [` + strings.Join(entries, ",") + `]}`),
	}, "1", "1")
}

func TestGetVersion(t *testing.T) {
	workspace := workspaceWithStagedCreates()
	workspace.DmsDeployments["1"].Versions = map[string]*bundledeployments.Version{}

	response := workspace.CreateVersion(Request{
		URL:  &url.URL{RawQuery: "version_id=1"},
		Body: []byte(`{"source":{"kind":"VERSION_SOURCE_KIND_AUTO_DEPLOY","auto_deploy_attempt":"attempt-1"},"operations":[{"resource_key":"jobs.a","action_type":"OPERATION_ACTION_TYPE_CREATE"}]}`),
	}, "1")
	require.Equal(t, 0, response.StatusCode)

	response = workspace.GetVersion("1", "1")
	require.Equal(t, 0, response.StatusCode)
	version := response.Body.(bundledeployments.Version)
	assert.Equal(t, "attempt-1", version.Source.AutoDeployAttempt)
	assert.Empty(t, version.Operations)
	assert.Equal(t, 404, workspace.GetVersion("1", "missing").StatusCode)
	assert.Equal(t, 404, workspace.GetVersion("missing", "1").StatusCode)
}

func TestBatchUpdateOperationsAppliesEveryUpdateInOrder(t *testing.T) {
	workspace := workspaceWithStagedCreates("jobs.a", "jobs.b")

	response := batchUpdate(workspace, createdEntry("jobs.b", 0), createdEntry("jobs.a", 0))

	require.Equal(t, 0, response.StatusCode)
	operations := response.Body.(map[string]any)["operations"].([]map[string]any)
	require.Len(t, operations, 2)
	assert.Equal(t, testVersion+"/operations/jobs.b", operations[0]["name"])
	assert.Equal(t, testVersion+"/operations/jobs.a", operations[1]["name"])
	assert.Equal(t, "1", operations[0]["sequence_id"])
	d := workspace.DmsDeployments["1"]
	assert.Equal(t, "id-jobs.a", d.Resources["jobs.a"].ResourceId)
	assert.Equal(t, "id-jobs.b", d.Resources["jobs.b"].ResourceId)
}

func TestBatchUpdateOperationsRejectsTheWholeBatch(t *testing.T) {
	workspace := workspaceWithStagedCreates("jobs.a", "jobs.b")

	// jobs.b is still at sequence 0, so the second entry is stale.
	response := batchUpdate(workspace, createdEntry("jobs.a", 0), createdEntry("jobs.b", 1))

	assert.Equal(t, 409, response.StatusCode)
	d := workspace.DmsDeployments["1"]
	assert.Equal(t, int64(0), d.Operations[testVersion+"/operations/jobs.a"].SequenceId)
	assert.Empty(t, d.Resources)
}

func TestBatchUpdateOperationsRejectsMalformedBatches(t *testing.T) {
	tooMany := make([]string, maxBatchOperationUpdates+1)
	for i := range tooMany {
		tooMany[i] = createdEntry(fmt.Sprintf("jobs.j%d", i), 0)
	}
	otherVersion := strings.Replace(createdEntry("jobs.a", 0), testVersion, "deployments/1/versions/2", 1)

	for name, entries := range map[string][]string{
		"empty":         nil,
		"too many":      tooMany,
		"repeated":      {createdEntry("jobs.a", 0), createdEntry("jobs.a", 0)},
		"other version": {otherVersion},
	} {
		t.Run(name, func(t *testing.T) {
			workspace := workspaceWithStagedCreates("jobs.a")

			response := batchUpdate(workspace, entries...)

			assert.Equal(t, 400, response.StatusCode)
			assert.Empty(t, workspace.DmsDeployments["1"].Resources)
		})
	}
}

func TestUpdateOperationStatusOnlyFailure(test *testing.T) {
	for _, testCase := range []struct {
		name              string
		sequenceID        int64
		requestSequenceID int64
		resourcePresent   bool
		mask              string
		wantStatus        int
	}{
		{
			name: "untracked initial failure",
			mask: "error_message,status",
		},
		{
			name:            "tracked projection is unchanged",
			resourcePresent: true,
			mask:            "error_message,status",
		},
		{
			name:              "last observed sequence",
			sequenceID:        7,
			requestSequenceID: 7,
			resourcePresent:   true,
			mask:              "error_message,status",
		},
		{
			name:              "stale sequence is rejected",
			sequenceID:        7,
			requestSequenceID: 6,
			resourcePresent:   true,
			mask:              "error_message,status",
			wantStatus:        409,
		},
		{
			name:            "masked absent state cannot clear an update",
			resourcePresent: true,
			mask:            "state,error_message,status",
			wantStatus:      400,
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			workspace := workspaceWithStagedCreates("jobs.a")
			deployment := workspace.DmsDeployments["1"]
			operation := deployment.Operations[testVersion+"/operations/jobs.a"]
			operation.ActionType = bundledeployments.OperationActionTypeOperationActionTypeUpdate
			operation.SequenceId = testCase.sequenceID
			expectedResources := map[string]bundledeployments.Resource{}
			if testCase.resourcePresent {
				resource := bundledeployments.Resource{
					ResourceKey: "jobs.a",
					ResourceId:  "id-jobs.a",
					State:       `{"state":{"name":"original"}}`,
				}
				deployment.Resources["jobs.a"] = resource
				expectedResources["jobs.a"] = resource
			}
			originalOperation := *operation
			response := workspace.UpdateOperation(Request{
				URL: &url.URL{RawQuery: "update_mask=" + testCase.mask},
				Body: fmt.Appendf(nil, `{"sequence_id":%d,"status":"OPERATION_STATUS_FAILED","error_message":"original read denied"}`,
					testCase.requestSequenceID),
			}, "1", "1", "jobs.a")

			require.Equal(test, testCase.wantStatus, response.StatusCode, "%v", response.Body)
			assert.Equal(test, expectedResources, deployment.Resources)
			if testCase.wantStatus != 0 {
				assert.Equal(test, originalOperation, *operation)
				return
			}
			assert.Equal(test, bundledeployments.OperationActionTypeOperationActionTypeUpdate, operation.ActionType)
			assert.Equal(test, bundledeployments.OperationStatusOperationStatusFailed, operation.Status)
			assert.Equal(test, "original read denied", operation.ErrorMessage)
			assert.Empty(test, operation.State)
			assert.Empty(test, operation.ResourceId)
			assert.Equal(test, testCase.sequenceID+1, operation.SequenceId)
		})
	}
}

func createVersion(workspace *FakeWorkspace, versionID, previous string) Response {
	body := `{"operations":[{"resource_key":"jobs.a","action_type":"OPERATION_ACTION_TYPE_CREATE"}]`
	if previous != "" {
		body += `,"previous_version_id":"` + previous + `"`
	}
	return workspace.CreateVersion(Request{URL: &url.URL{RawQuery: "version_id=" + versionID}, Body: []byte(body + "}")}, "1")
}

func TestVersionLease(t *testing.T) {
	workspace := workspaceWithStagedCreates()
	d := workspace.DmsDeployments["1"]
	d.Versions = map[string]*bundledeployments.Version{}

	require.Equal(t, 0, createVersion(workspace, "1", "").StatusCode)

	// The open version holds the deployment.
	response := createVersion(workspace, "2", "1")
	require.Equal(t, 400, response.StatusCode)
	assert.Contains(t, fmt.Sprint(response.Body), "is locked by version 1")

	// A stale previous_version_id is rejected before the lease is looked at.
	response = createVersion(workspace, "2", "")
	require.Equal(t, 400, response.StatusCode)
	assert.Contains(t, fmt.Sprint(response.Body), "previous_version_id is outdated")

	// Once the lease lapses, the version reads as interrupted, still takes heartbeats, and the
	// next create closes it as LEASE_EXPIRED.
	workspace.DmsLeaseDuration = time.Nanosecond
	assert.Equal(t, versionStatusInterrupted, workspace.GetVersion("1", "1").Body.(bundledeployments.Version).Status)
	require.Equal(t, 0, createVersion(workspace, "2", "1").StatusCode)
	assert.Equal(t, bundledeployments.VersionCompleteVersionCompleteLeaseExpired, d.Versions["1"].CompletionReason)

	// The client of the expired version can't complete it or heartbeat any more.
	complete := func(versionID, reason string) Response {
		return workspace.CompleteVersion(Request{Body: []byte(`{"completion_reason":"` + reason + `"}`)}, "1", versionID)
	}
	assert.Equal(t, 400, complete("1", "VERSION_COMPLETE_SUCCESS").StatusCode)
	assert.Equal(t, 400, workspace.Heartbeat("1", "1").StatusCode)

	// A completion is idempotent for its own reason only.
	require.Equal(t, 0, complete("2", "VERSION_COMPLETE_SUCCESS").StatusCode)
	assert.Equal(t, 0, complete("2", "VERSION_COMPLETE_SUCCESS").StatusCode)
	assert.Equal(t, 400, complete("2", "VERSION_COMPLETE_FAILURE").StatusCode)
	assert.Equal(t, bundledeployments.DeploymentStatusDeploymentStatusActive, d.Deployment.Status)
}

func TestDeleteDeploymentTrashes(t *testing.T) {
	workspace := workspaceWithStagedCreates()
	require.Equal(t, 0, workspace.DeleteDeployment("1").StatusCode)
	// The records stay readable; writes and a second delete are rejected.
	assert.Equal(t, 0, workspace.GetVersion("1", "1").StatusCode)
	assert.Equal(t, 404, workspace.Heartbeat("1", "1").StatusCode)
	response := workspace.DeleteDeployment("1")
	assert.Equal(t, 400, response.StatusCode)
	assert.Contains(t, fmt.Sprint(response.Body), "already deleted")
}

func TestDmsCrashCreateDeploymentNode(t *testing.T) {
	workspace := NewFakeWorkspace("http://test.test", "token")
	workspace.WorkspaceMkdirs(sdkworkspace.Mkdirs{Path: "/Workspace/state"})
	create := func() Response {
		return workspace.CreateDeployment(Request{Body: []byte(`{"initial_parent_path": "/Workspace/state"}`)})
	}
	workspace.DmsCrash = func(point DmsCrashPoint) bool { return point == DmsCrashCreateDeploymentNode }
	require.Equal(t, 500, create().StatusCode)
	assert.Empty(t, workspace.DmsDeployments)
	assert.Contains(t, workspace.files, "/Workspace/state/"+dmsDeploymentNodeName)

	// The retry finds the node and finishes the create in place.
	workspace.DmsCrash = nil
	require.Equal(t, 0, create().StatusCode)
	assert.Len(t, workspace.DmsDeployments, 1)
}

func TestCreateVersionCaps(t *testing.T) {
	workspace := workspaceWithStagedCreates()
	d := workspace.DmsDeployments["1"]
	d.Versions = map[string]*bundledeployments.Version{}

	// Too many staged operations is a hard cap, a 400 the client doesn't retry.
	var ops []string
	for i := range maxOperationsPerVersion + 1 {
		ops = append(ops, fmt.Sprintf(`{"resource_key":"jobs.j%d","action_type":"OPERATION_ACTION_TYPE_CREATE"}`, i))
	}
	response := workspace.CreateVersion(Request{URL: &url.URL{RawQuery: "version_id=1"}, Body: []byte(`{"operations":[` + strings.Join(ops, ",") + `]}`)}, "1")
	assert.Equal(t, 400, response.StatusCode)

	// So is the number of versions of a deployment.
	for i := 1; i <= maxVersionsPerDeployment; i++ {
		d.Versions[strconv.Itoa(i)] = &bundledeployments.Version{Status: bundledeployments.VersionStatusVersionStatusCompleted}
	}
	d.Deployment.LastVersionId = strconv.Itoa(maxVersionsPerDeployment)
	response = createVersion(workspace, strconv.Itoa(maxVersionsPerDeployment+1), strconv.Itoa(maxVersionsPerDeployment))
	assert.Equal(t, 400, response.StatusCode)
	assert.Contains(t, fmt.Sprint(response.Body), "maximum of 250 versions")
}

func TestListResourcesPages(t *testing.T) {
	workspace := workspaceWithStagedCreates()
	d := workspace.DmsDeployments["1"]
	for i := range 45 {
		key := fmt.Sprintf("jobs.j%02d", i)
		d.Resources[key] = bundledeployments.Resource{ResourceKey: key}
	}
	list := func(query string) bundledeployments.ListResourcesResponse {
		response := workspace.ListResources(Request{URL: &url.URL{RawQuery: query}}, "1")
		require.Equal(t, 0, response.StatusCode)
		return response.Body.(bundledeployments.ListResourcesResponse)
	}
	var keys []string
	token := ""
	for pages := 1; ; pages++ {
		page := list(url.Values{"page_token": {token}}.Encode())
		assert.LessOrEqual(t, len(page.Resources), dmsDefaultPageSize)
		for _, r := range page.Resources {
			keys = append(keys, r.ResourceKey)
		}
		token = page.NextPageToken
		if token == "" {
			assert.Equal(t, 3, pages)
			break
		}
	}
	assert.Len(t, keys, 45)
	assert.Len(t, list("page_size=1000").Resources, 45)
	assert.Len(t, list("page_size=5").Resources, 5)
}

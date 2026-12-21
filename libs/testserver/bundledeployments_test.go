package testserver

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testVersion = "deployments/1/versions/1"

// workspaceWithStagedCreates holds deployment 1 at version 1 with a staged create per key.
func workspaceWithStagedCreates(keys ...string) *FakeWorkspace {
	workspace := NewFakeWorkspace("http://test.test", "token")
	d := &DmsDeployment{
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

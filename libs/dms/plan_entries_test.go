package dms

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testVersionName = "deployments/1/versions/2"

func changeOfSize(path string, action FieldChangeAction, size int) FieldChange {
	return FieldChange{Path: path, Action: action, NewValue: new(strings.Repeat("x", size))}
}

func keptPaths(entry planEntry) []string {
	var paths []string
	for _, change := range entry.Changes {
		paths = append(paths, change.Path)
	}
	return paths
}

func TestFitPlanEntriesKeepsEntriesThatFit(t *testing.T) {
	requests := fitPlanEntries(testVersionName, []ResourceChanges{
		{Key: "jobs.foo", Changes: []FieldChange{changeOfSize("name", FieldChangeUpdate, 10)}},
		{Key: "schemas.bar", Changes: []FieldChange{changeOfSize("catalog_name", FieldChangeRecreate, 10)}},
	})
	require.Len(t, requests, 2)
	assert.Equal(t, createPlanEntryRequest{
		Parent:      testVersionName,
		PlanEntryID: "jobs.foo",
		PlanEntry:   planEntry{Changes: []FieldChange{changeOfSize("name", FieldChangeUpdate, 10)}},
	}, requests[0])
	assert.Equal(t, "schemas.bar", requests[1].PlanEntryID)
	assert.Equal(t, []string{"catalog_name"}, keptPaths(requests[1].PlanEntry))
}

func TestFitPlanEntriesKeepsRecreateChangesFirst(t *testing.T) {
	requests := fitPlanEntries(testVersionName, []ResourceChanges{{
		Key: "schemas.foo",
		Changes: []FieldChange{
			changeOfSize("a", FieldChangeUpdate, 100*1024),
			changeOfSize("b", FieldChangeUpdate, 100*1024),
			changeOfSize("c", FieldChangeUpdateWithID, 10),
			changeOfSize("d", FieldChangeRecreate, 100*1024),
		},
	}})
	require.Len(t, requests, 1)
	entry := requests[0].PlanEntry
	// d fits first, then a; b no longer fits, and the small c still does.
	assert.Equal(t, []string{"a", "c", "d"}, keptPaths(entry))
	assert.Equal(t, 1, entry.OmittedChangeCount)
	assert.LessOrEqual(t, jsonSize(requests[0]), maxPlanEntryBytes)
}

func TestFitPlanEntriesLeavesOutPathsTheServiceRejects(t *testing.T) {
	requests := fitPlanEntries(testVersionName, []ResourceChanges{{
		Key: "jobs.foo",
		Changes: []FieldChange{
			changeOfSize("", FieldChangeUpdate, 10),
			changeOfSize(strings.Repeat("p", maxPlanEntryPathBytes+1), FieldChangeUpdate, 10),
			changeOfSize("name", FieldChangeUpdate, 10),
		},
	}})
	require.Len(t, requests, 1)
	assert.Equal(t, []string{"name"}, keptPaths(requests[0].PlanEntry))
	assert.Equal(t, 2, requests[0].PlanEntry.OmittedChangeCount)
}

func TestFitPlanEntriesStaysWithinTheVersionLimit(t *testing.T) {
	var resources []ResourceChanges
	for range 1000 {
		resources = append(resources, ResourceChanges{
			Key:     "jobs.foo",
			Changes: []FieldChange{changeOfSize("name", FieldChangeUpdate, 200*1024)},
		})
	}
	requests := fitPlanEntries(testVersionName, resources)

	total := 0
	for i, request := range requests {
		size := jsonSize(request)
		assert.LessOrEqual(t, size, maxPlanEntryBytes)
		total += size
		if i < 5 {
			assert.Len(t, request.PlanEntry.Changes, 1)
		} else {
			// The version has no room left for the change, only for an entry that counts it.
			assert.Empty(t, request.PlanEntry.Changes)
			assert.Equal(t, 1, request.PlanEntry.OmittedChangeCount)
		}
	}
	assert.LessOrEqual(t, total, maxVersionPlanEntryBytes)
	// Once not even an empty entry fits, the rest of the resources get none.
	assert.Greater(t, len(requests), 5)
	assert.Less(t, len(requests), len(resources))
}

func TestRecordPlanEntriesSendsAtMostAHundredEntriesPerCallAndStopsAtAFailedCall(t *testing.T) {
	var resources []ResourceChanges
	for i := range maxPlanEntriesPerBatch + 1 {
		resources = append(resources, ResourceChanges{Key: fmt.Sprintf("jobs.job_%d", i), Changes: []FieldChange{changeOfSize("name", FieldChangeUpdate, 1)}})
	}
	path := "/api/2.0/bundle/" + testVersionName + "/plan-entries:batchCreate"

	for _, failFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("failFirst=%v", failFirst), func(t *testing.T) {
			server := testserver.New(t)
			var sizes []int
			server.Handle("POST", path, func(req testserver.Request) any {
				var batch batchCreatePlanEntriesRequest
				require.NoError(t, json.Unmarshal(req.Body, &batch))
				sizes = append(sizes, len(batch.Requests))
				if failFirst {
					return testserver.Response{
						StatusCode: http.StatusBadRequest,
						Headers:    map[string][]string{"Content-Type": {"application/json"}},
						Body:       map[string]string{"error_code": "FAILED_PRECONDITION", "message": "recording changes is turned off"},
					}
				}
				return map[string]any{}
			})

			err := RecordPlanEntries(t.Context(), enrollmentsClient(t, server), testVersionName, resources)
			if failFirst {
				require.ErrorContains(t, err, "recording changes is turned off")
				assert.Equal(t, []int{maxPlanEntriesPerBatch}, sizes)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, []int{maxPlanEntriesPerBatch, 1}, sizes)
		})
	}
}

func TestRecordPlanEntriesSendsTheNextBatchAfterARetryOfAStoredOne(t *testing.T) {
	var resources []ResourceChanges
	for i := range maxPlanEntriesPerBatch + 1 {
		resources = append(resources, ResourceChanges{Key: fmt.Sprintf("jobs.job_%d", i), Changes: []FieldChange{changeOfSize("name", FieldChangeUpdate, 1)}})
	}
	server := testserver.New(t)
	var sizes []int
	server.Handle("POST", "/api/2.0/bundle/"+testVersionName+"/plan-entries:batchCreate", func(req testserver.Request) any {
		var batch batchCreatePlanEntriesRequest
		require.NoError(t, json.Unmarshal(req.Body, &batch))
		sizes = append(sizes, len(batch.Requests))
		jsonError := func(status int, code, message string) testserver.Response {
			return testserver.Response{
				StatusCode: status,
				Headers:    map[string][]string{"Content-Type": {"application/json"}},
				Body:       map[string]string{"error_code": code, "message": message},
			}
		}
		switch len(sizes) {
		case 1:
			// The service stored the first batch, but the client gets a 503 and the SDK retries it.
			return jsonError(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE", "the response was lost")
		case 2:
			return jsonError(http.StatusConflict, "ALREADY_EXISTS", "requests[0]: the plan entry already exists")
		}
		return map[string]any{}
	})

	err := RecordPlanEntries(t.Context(), enrollmentsClient(t, server), testVersionName, resources)
	require.NoError(t, err)
	assert.Equal(t, []int{maxPlanEntriesPerBatch, maxPlanEntriesPerBatch, 1}, sizes)
}

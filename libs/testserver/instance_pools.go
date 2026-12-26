package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/compute"
)

func (s *FakeWorkspace) InstancePoolsCreate(req Request) any {
	// Unmarshal into the stored (GET) type directly: CreateInstancePool and
	// GetInstancePool share JSON field names, so every config field is carried over.
	var pool compute.GetInstancePool
	if err := json.Unmarshal(req.Body, &pool); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	// Observed on AWS, 2026-12.
	for _, existing := range s.InstancePools {
		if existing.InstancePoolName == pool.InstancePoolName {
			return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
				fmt.Sprintf("Instance Pool with name: %s already exists.", pool.InstancePoolName))
		}
	}

	id := s.nextUUID()
	pool.InstancePoolId = id
	pool.State = compute.InstancePoolStateActive
	s.InstancePools[id] = pool

	return Response{Body: compute.CreateInstancePoolResponse{InstancePoolId: id}}
}

// builtinInstancePools are the pools that every workspace lists, which InstancePools
// doesn't hold.
var builtinInstancePools = []compute.InstancePoolAndStats{
	{
		InstancePoolName: "DEFAULT Test Instance Pool",
		InstancePoolId:   TestDefaultInstancePoolId,
	},
	{
		InstancePoolName: "some-test-instance-pool",
		InstancePoolId:   "1234",
	},
}

// instancePoolExists reports whether a pool is one that a test created or one that every
// workspace lists. Call with s.mu held.
func (s *FakeWorkspace) instancePoolExists(instancePoolId string) bool {
	_, ok := s.InstancePools[instancePoolId]
	return ok || slices.ContainsFunc(builtinInstancePools, func(pool compute.InstancePoolAndStats) bool {
		return pool.InstancePoolId == instancePoolId
	})
}

func (s *FakeWorkspace) InstancePoolsList(req Request) any {
	defer s.LockUnlock()()

	// The pools that every workspace lists, then the pools a test created, in the order
	// of their ID, each with the fields that get returns.
	pools := slices.Clone(builtinInstancePools)
	for _, id := range slices.Sorted(maps.Keys(s.InstancePools)) {
		var pool compute.InstancePoolAndStats
		if err := jsonConvert(s.InstancePools[id], &pool); err != nil {
			return Response{StatusCode: 500, Body: fmt.Sprintf("internal error: %s", err)}
		}
		pools = append(pools, pool)
	}
	return compute.ListInstancePools{InstancePools: pools}
}

func (s *FakeWorkspace) InstancePoolsGet(req Request, instancePoolId string) any {
	defer s.LockUnlock()()

	pool, ok := s.InstancePools[instancePoolId]
	if !ok {
		return Response{StatusCode: 404}
	}

	return Response{Body: pool}
}

func (s *FakeWorkspace) InstancePoolsEdit(req Request) any {
	var request compute.EditInstancePool
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	pool, ok := s.InstancePools[request.InstancePoolId]
	if !ok {
		return Response{StatusCode: 404}
	}

	// Edit only accepts a subset of fields; overwrite those and keep the rest
	// (immutable fields like aws_attributes, disk_spec) as stored.
	pool.InstancePoolName = request.InstancePoolName
	pool.NodeTypeId = request.NodeTypeId
	pool.MinIdleInstances = request.MinIdleInstances
	pool.MaxCapacity = request.MaxCapacity
	pool.IdleInstanceAutoterminationMinutes = request.IdleInstanceAutoterminationMinutes
	pool.CustomTags = request.CustomTags
	pool.RemoteDiskThroughput = request.RemoteDiskThroughput
	pool.TotalInitialRemoteDiskSize = request.TotalInitialRemoteDiskSize
	s.InstancePools[request.InstancePoolId] = pool

	return Response{}
}

func (s *FakeWorkspace) InstancePoolsDelete(req Request) any {
	var request compute.DeleteInstancePool
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	if _, ok := s.InstancePools[request.InstancePoolId]; !ok {
		return Response{StatusCode: 404}
	}

	delete(s.InstancePools, request.InstancePoolId)

	return Response{}
}

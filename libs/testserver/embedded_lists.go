package testserver

import (
	"maps"
	"slices"

	"github.com/databricks/databricks-sdk-go/service/compute"
)

// The default handlers list a fixed set of clusters and instance pools, which tests rely on.
// An embedded server lists the ones created on the workspace too, after the fixed ones and in
// the order of their IDs, so that an object it was asked to create can be found by name.

// clustersListWithStored lists fixedClusters and the workspace's clusters.
func (s *FakeWorkspace) clustersListWithStored() compute.ListClustersResponse {
	defer s.LockUnlock()()

	clusters := slices.Clone(fixedClusters)
	for _, id := range slices.Sorted(maps.Keys(s.Clusters)) {
		clusters = append(clusters, s.Clusters[id])
	}
	return compute.ListClustersResponse{Clusters: clusters}
}

// instancePoolsListWithStored lists fixedInstancePools and the workspace's pools.
func (s *FakeWorkspace) instancePoolsListWithStored() compute.ListInstancePools {
	defer s.LockUnlock()()

	pools := slices.Clone(fixedInstancePools)
	for _, id := range slices.Sorted(maps.Keys(s.InstancePools)) {
		var pool compute.InstancePoolAndStats
		if err := jsonConvert(s.InstancePools[id], &pool); err == nil {
			pools = append(pools, pool)
		}
	}
	return compute.ListInstancePools{InstancePools: pools}
}

// addEmbeddedListHandlers registers the lists above. It must run before AddDefaultHandlers:
// the first registration of a route wins.
func addEmbeddedListHandlers(s *Server) {
	s.Handle("GET", "/api/2.1/clusters/list", func(req Request) any {
		return req.Workspace.clustersListWithStored()
	})
	s.Handle("GET", "/api/2.0/instance-pools/list", func(req Request) any {
		return req.Workspace.instancePoolsListWithStored()
	})
}

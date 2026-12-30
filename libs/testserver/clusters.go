package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"

	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

func (s *FakeWorkspace) ClustersCreate(req Request) any {
	var request compute.ClusterDetails
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	clusterId := s.nextUUID()
	request.ClusterId = clusterId
	// Clusters start in PENDING state when created; ClustersGet transitions them to RUNNING.
	request.State = compute.StatePending

	// Match cloud behavior: SINGLE_USER clusters automatically get single_user_name set
	// to the current user. This enables terraform drift detection when the bundle config
	// doesn't specify single_user_name.
	if request.DataSecurityMode == compute.DataSecurityModeSingleUser && request.SingleUserName == "" {
		request.SingleUserName = s.CurrentUser().UserName
	}

	// Apply the attached cluster policy before computing defaults, matching the backend:
	// policy values feed the defaults below (e.g. driver_node_type_id from node_type_id).
	if msg := s.applyClusterPolicy(&request, request.PolicyId, applyPolicyDefaultValues(req.Body)); msg != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", msg)
	}
	clusterFixUps(&request)

	// The cluster GET API returns apply_policy_default_values only under .spec, not at the top
	// level (compute.ClusterDetails has no such field, so it is dropped by the unmarshal above).
	// Snapshot it from the raw body so re-reads match cloud.
	request.Spec = specSnapshot(req.Body)

	s.Clusters[clusterId] = request

	return Response{
		Body: compute.ClusterDetails{
			ClusterId: clusterId,
		},
	}
}

// specSnapshot mirrors how the cluster GET API returns apply_policy_default_values under .spec
// (it is absent from compute.ClusterDetails and thus invisible at the top level of a re-read).
// Returns nil when the field is unset so re-reads of clusters that don't use it are unchanged;
// a nil .spec reads back as false, which is what the field's absence means anyway.
func specSnapshot(body []byte) *compute.ClusterSpec {
	var spec compute.ClusterSpec
	if err := json.Unmarshal(body, &spec); err != nil {
		return nil
	}
	if !spec.ApplyPolicyDefaultValues {
		return nil
	}
	return &compute.ClusterSpec{
		ApplyPolicyDefaultValues: true,
	}
}

func (s *FakeWorkspace) ClustersResize(req Request) any {
	var request compute.ResizeCluster
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()
	cluster, ok := s.Clusters[request.ClusterId]
	if !ok {
		return Response{StatusCode: 404}
	}

	// Only running clusters can be resized; match the real API behavior.
	if cluster.State != compute.StateRunning {
		return apiError(400, "INVALID_STATE", "Cluster is not running")
	}

	cluster.NumWorkers = request.NumWorkers
	cluster.Autoscale = request.Autoscale
	s.Clusters[request.ClusterId] = cluster

	return Response{}
}

func (s *FakeWorkspace) ClustersEdit(req Request) any {
	var request compute.ClusterDetails
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()
	existing, ok := s.Clusters[request.ClusterId]
	if !ok {
		return Response{StatusCode: 404}
	}

	// Preserve runtime-only fields that the Edit API request doesn't include.
	request.State = existing.State
	request.ClusterId = existing.ClusterId
	// Apply the attached cluster policy before computing defaults, matching the backend:
	// policy values feed the defaults below (e.g. driver_node_type_id from node_type_id).
	if msg := s.applyClusterPolicy(&request, request.PolicyId, applyPolicyDefaultValues(req.Body)); msg != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE", msg)
	}
	clusterFixUps(&request)
	// Refresh the .spec snapshot from the new settings, matching cloud behavior on edit.
	request.Spec = specSnapshot(req.Body)
	s.Clusters[request.ClusterId] = request
	// A pending enforcement's changes were computed from the settings this edit replaced,
	// so the fake drops it rather than write them back over the edit. The backend's
	// behavior here isn't pinned.
	delete(s.clusterPendingEnforcements, request.ClusterId)

	// Clear venv cache when cluster is edited to match cloud behavior where
	// cluster edits trigger restarts that clear library caches.
	s.dropClusterVenv(request.ClusterId)

	return Response{}
}

// dropClusterVenv drops the cached Python venv of a cluster. Callers must hold the
// workspace lock.
func (s *FakeWorkspace) dropClusterVenv(clusterID string) {
	if env, ok := s.clusterVenvs[clusterID]; ok {
		os.RemoveAll(env.dir)
		delete(s.clusterVenvs, clusterID)
	}
}

func setDefault(obj any, path string, value any) {
	if val, _ := structaccess.GetByString(obj, path); val == nil {
		_ = structaccess.SetByString(obj, path, value)
	}
}

// clusterFixUps applies server-side defaults that the real API sets.
func clusterFixUps(cluster *compute.ClusterDetails) {
	gcp := cluster.GcpAttributes
	if gcp != nil {
		setDefault(gcp, "first_on_demand", 1)
		setDefault(gcp, "use_preemptible_executors", false)
	} else if cluster.AwsAttributes == nil {
		cluster.AwsAttributes = &compute.AwsAttributes{
			Availability: compute.AwsAvailabilitySpotWithFallback,
			ZoneId:       "us-east-1c",
		}
		cluster.AwsAttributes.ForceSendFields = append(
			cluster.AwsAttributes.ForceSendFields,
			"Availability",
			"ZoneId",
		)
	}

	cluster.ForceSendFields = append(cluster.ForceSendFields, "EnableElasticDisk")

	if cluster.DriverNodeTypeId == "" && cluster.NodeTypeId != "" {
		cluster.DriverNodeTypeId = cluster.NodeTypeId
	}

	applySingleNodeDefaults(cluster.IsSingleNode, cluster.Kind, &cluster.SparkConf, &cluster.CustomTags)
}

// applySingleNodeDefaults mirrors the Clusters API expanding is_single_node on a CLASSIC_PREVIEW
// cluster into the legacy single-node settings, which then read back next to the flag.
// num_workers is also forced to 0 but that is the Go zero value already. The Jobs API does the
// same for a new_cluster spec with a cluster policy (applyClusterSpecPolicy); one without a
// policy reads back as authored.
// https://docs.databricks.com/api/workspace/clusters/create#is_single_node
func applySingleNodeDefaults(isSingleNode bool, kind compute.Kind, sparkConf, customTags *map[string]string) {
	if !isSingleNode || kind != compute.KindClassicPreview {
		return
	}
	if *sparkConf == nil {
		*sparkConf = map[string]string{}
	}
	(*sparkConf)["spark.databricks.cluster.profile"] = "singleNode"
	(*sparkConf)["spark.master"] = "local[*, 4]"
	if *customTags == nil {
		*customTags = map[string]string{}
	}
	(*customTags)["ResourceClass"] = "SingleNode"
}

func (s *FakeWorkspace) ClustersGet(req Request, clusterId string) any {
	defer s.LockUnlock()()

	cluster, ok := s.Clusters[clusterId]
	if !ok {
		return clusterDoesNotExist(clusterId)
	}

	// Simulate cluster startup: transition PENDING → RUNNING so that WaitGetClusterRunning
	// resolves without hanging. Real clusters move through these states asynchronously.
	if cluster.State == compute.StatePending {
		cluster.State = compute.StateRunning
		s.Clusters[clusterId] = cluster
	}

	return Response{
		Body: cluster,
	}
}

// ClustersDelete terminates a cluster (sets state to TERMINATED without removing it).
func (s *FakeWorkspace) ClustersDelete(req Request) any {
	var request compute.DeleteCluster
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	defer s.LockUnlock()()

	cluster, ok := s.Clusters[request.ClusterId]
	if !ok {
		return Response{StatusCode: 404}
	}

	cluster.State = compute.StateTerminated
	s.Clusters[request.ClusterId] = cluster
	s.applyPendingEnforcement(request.ClusterId)

	return Response{}
}

func (s *FakeWorkspace) ClustersStart(req Request) any {
	var request compute.StartCluster
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}
	defer s.LockUnlock()()

	cluster, ok := s.Clusters[request.ClusterId]
	if !ok {
		return Response{StatusCode: 404}
	}

	// The API rejects starting a running cluster, although its docs say that starting
	// a cluster that is not TERMINATED does nothing. Other non-terminated states aren't modeled.
	if cluster.State == compute.StateRunning {
		return apiError(400, "INVALID_STATE",
			fmt.Sprintf("Cluster %s is in unexpected state Running.", request.ClusterId))
	}

	cluster.State = compute.StateRunning
	s.Clusters[request.ClusterId] = cluster

	return Response{}
}

// ClustersList lists two fixed clusters that tests look up by name, then the workspace's own.
func (s *FakeWorkspace) ClustersList() compute.ListClustersResponse {
	defer s.LockUnlock()()

	clusters := []compute.ClusterDetails{
		{ClusterName: "some-test-cluster", ClusterId: "4321"},
		{ClusterName: "some-other-cluster", ClusterId: "9876"},
	}
	for _, id := range slices.Sorted(maps.Keys(s.Clusters)) {
		clusters = append(clusters, s.Clusters[id])
	}
	return compute.ListClustersResponse{Clusters: clusters}
}

func (s *FakeWorkspace) ClustersPermanentDelete(req Request) any {
	var request compute.PermanentDeleteCluster
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()
	if _, ok := s.Clusters[request.ClusterId]; !ok {
		return clusterDoesNotExist(request.ClusterId)
	}
	delete(s.Clusters, request.ClusterId)
	delete(s.clusterPendingEnforcements, request.ClusterId)
	return Response{}
}

// clusterDoesNotExist is how the cloud answers clusters/get, clusters/permanent-delete and
// libraries/cluster-status for a missing cluster: 400 INVALID_PARAMETER_VALUE rather than 404.
func clusterDoesNotExist(clusterId string) Response {
	return apiError(http.StatusBadRequest, "INVALID_PARAMETER_VALUE",
		"Cluster "+clusterId+" does not exist")
}

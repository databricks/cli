package testserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/structs/structtag"
	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/compute"
)

// policyMapAttributes are the cluster attributes that hold a map, whose keys, as in
// spark_conf.spark.sql.shuffle.partitions, can hold dots.
var policyMapAttributes = []string{"spark_conf", "spark_env_vars", "custom_tags"}

// clusterAttributeNames are the JSON names of the fields of a cluster.
var clusterAttributeNames = sync.OnceValue(func() map[string]bool {
	names := map[string]bool{}
	clusterType := reflect.TypeFor[compute.ClusterDetails]()
	for field := range clusterType.Fields() {
		names[structtag.JSONTag(field.Tag.Get("json")).Name()] = true
	}
	return names
})

// policyPath splits the path of a policy element into the keys of the cluster's JSON
// shape, keeping the key of a map attribute whole.
func policyPath(path string) []string {
	segments := strings.Split(path, ".")
	if slices.Contains(policyMapAttributes, segments[0]) && len(segments) > 1 {
		return []string{segments[0], strings.Join(segments[1:], ".")}
	}
	return segments
}

// policyPatchValue returns the value that a policy element sets at attribute, a path
// from policyPath. A map attribute holds strings, which a policy can give as a number or
// a boolean.
func policyPatchValue(attribute []string, value any) any {
	if len(attribute) == 2 && slices.Contains(policyMapAttributes, attribute[0]) {
		return fmt.Sprint(value)
	}
	return value
}

// policyAttribute returns policyPath(path), or nil for an element that has no single map
// path in a cluster's JSON shape, which clusterPolicyChanges doesn't check and
// applyClusterPolicy doesn't fill in: a virtual attribute, such as cluster_type or
// dbus_per_hour, the elements of an array attribute, such as
// init_scripts.*.volumes.destination, a wildcard over the keys of a map attribute,
// such as spark_conf.*, and the log delivery aliases of cluster_log_conf.
func policyAttribute(path string) []string {
	segments := policyPath(path)
	if !clusterAttributeNames()[segments[0]] {
		return nil
	}
	if len(segments) == 2 && slices.Contains(policyMapAttributes, segments[0]) {
		if segments[1] == "*" {
			return nil
		}
		return segments
	}
	if segments[0] == "cluster_log_conf" || slices.ContainsFunc(segments, isArrayIndex) {
		return nil
	}
	return segments
}

func isArrayIndex(segment string) bool {
	_, err := strconv.Atoi(segment)
	return segment == "*" || err == nil
}

// clusterPolicyChanges returns the changes that make cluster comply with its policy, one
// for each fixed element whose value the cluster doesn't have, which a cluster gets when
// its policy is edited after the cluster was, and the patch of the cluster's JSON shape
// that makes them. Callers must hold the workspace lock.
func (s *FakeWorkspace) clusterPolicyChanges(cluster compute.ClusterDetails) ([]compute.ClusterSettingsChange, map[string]any) {
	definition, ok := s.currentPolicyDefinition(cluster.PolicyId)
	if !ok {
		return nil, nil
	}
	doc := clusterDocument(cluster)

	var changes []compute.ClusterSettingsChange
	patch := map[string]any{}
	for _, path := range slices.Sorted(maps.Keys(definition)) {
		element := definition[path]
		attribute := policyAttribute(path)
		if element.Type != "fixed" || attribute == nil {
			continue
		}
		change := compute.ClusterSettingsChange{Field: path, NewValue: fmt.Sprint(element.Value)}
		if existing, ok := lookup(doc, attribute); ok {
			if clusterpolicy.ValueEquals(element.Value, existing) {
				continue
			}
			change.PreviousValue = fmt.Sprint(existing)
			// Sent also when empty, so that a set attribute is told apart from a
			// missing one.
			change.ForceSendFields = []string{"PreviousValue"}
		}
		changes = append(changes, change)
		setPatch(patch, attribute, policyPatchValue(attribute, element.Value))
	}
	return changes, patch
}

// clusterDocument returns cluster, a struct with cluster-spec JSON tags or a pointer to one,
// in its JSON shape, which policy paths address, with numbers as the float64 values that
// clusterpolicy.ValueEquals compares.
func clusterDocument(cluster any) map[string]any {
	// A stored cluster or a decoded spec always encodes, so neither call can fail.
	raw, _ := json.Marshal(cluster)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	return doc
}

// applyClusterPatch writes the values of patch, a patch from clusterPolicyChanges, to the
// cluster with the given ID. Callers must hold the workspace lock.
func (s *FakeWorkspace) applyClusterPatch(clusterID string, patch map[string]any) error {
	var cluster compute.ClusterDetails
	if err := json.Unmarshal(patchedClusterJSON(s.Clusters[clusterID], patch), &cluster); err != nil {
		return err
	}
	s.Clusters[clusterID] = cluster
	// Enforcement edits the cluster, which clears its library caches as clusters/edit
	// does.
	s.dropClusterVenv(clusterID)
	delete(s.clusterPendingEnforcements, clusterID)
	return nil
}

// patchedClusterJSON returns cluster, a struct with cluster-spec JSON tags or a pointer to
// one, in its JSON shape with the values of patch, a patch of policy values, merged in.
func patchedClusterJSON(cluster any, patch map[string]any) []byte {
	// The SDK decoder replaces a struct's ForceSendFields with the fields of the JSON it
	// decodes, so the patch goes into the cluster's whole JSON shape, which is decoded
	// again, and a zero value the cluster sent stays sent. A stored cluster always
	// encodes and decodes, and so does a patch of policy values.
	raw, _ := json.Marshal(cluster)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var doc map[string]any
	_ = decoder.Decode(&doc)
	mergeClusterPatch(doc, patch)
	raw, _ = json.Marshal(doc)
	return raw
}

// mergeClusterPatch writes the values of patch into doc, merging the maps they both hold.
func mergeClusterPatch(doc, patch map[string]any) {
	for key, value := range patch {
		child, isMap := value.(map[string]any)
		existing, hasMap := doc[key].(map[string]any)
		if isMap && hasMap {
			mergeClusterPatch(existing, child)
			continue
		}
		doc[key] = value
	}
}

// pendingClusterEnforcement is an enforcement that waits for its cluster to terminate,
// with the patch it was scheduled with, which a later policy edit doesn't change.
type pendingClusterEnforcement struct {
	enforcement compute.PendingEnforcement
	patch       map[string]any
}

// applyPendingEnforcement makes the changes that an enforcement scheduled for a cluster,
// which waited for it to terminate. Callers must hold the workspace lock.
func (s *FakeWorkspace) applyPendingEnforcement(clusterID string) {
	pending, ok := s.clusterPendingEnforcements[clusterID]
	if !ok {
		return
	}
	// A failed enforcement stays pending, as the backend retries it.
	_ = s.applyClusterPatch(clusterID, pending.patch)
}

// policyViolation describes the violation that change fixes. The backend's wording is not
// pinned: a set attribute follows the message that a create gives when it breaks a fixed
// element, and a missing one says it is not set.
func policyViolation(change compute.ClusterSettingsChange) string {
	if !slices.Contains(change.ForceSendFields, "PreviousValue") {
		return fmt.Sprintf("must be %s (is not set)", change.NewValue)
	}
	return fmt.Sprintf("must be %s (is %q)", change.NewValue, change.PreviousValue)
}

// clusterCompliance is the compliance of a cluster with its policy, a cluster without a
// policy being compliant. Callers must hold the workspace lock.
func (s *FakeWorkspace) clusterCompliance(cluster compute.ClusterDetails) compute.ClusterCompliance {
	compliance := compute.ClusterCompliance{
		ClusterId:   cluster.ClusterId,
		IsCompliant: true,
		// Sent also when false, so that a cluster that doesn't comply says so.
		ForceSendFields: []string{"IsCompliant"},
	}
	if pending, ok := s.clusterPendingEnforcements[cluster.ClusterId]; ok {
		compliance.PendingEnforcement = &pending.enforcement
	}
	changes, _ := s.clusterPolicyChanges(cluster)
	for _, change := range changes {
		if compliance.Violations == nil {
			compliance.Violations = map[string]string{}
		}
		compliance.Violations[change.Field] = policyViolation(change)
		compliance.IsCompliant = false
	}
	return compliance
}

func (s *FakeWorkspace) ClusterComplianceGet(req Request) Response {
	defer s.LockUnlock()()

	clusterID := req.URL.Query().Get("cluster_id")
	cluster, ok := s.Clusters[clusterID]
	if !ok {
		return clusterDoesNotExist(clusterID)
	}
	compliance := s.clusterCompliance(cluster)
	return Response{Body: compute.GetClusterComplianceResponse{
		IsCompliant:        compliance.IsCompliant,
		PendingEnforcement: compliance.PendingEnforcement,
		Violations:         compliance.Violations,
		ForceSendFields:    compliance.ForceSendFields,
	}}
}

func (s *FakeWorkspace) ClusterComplianceList(req Request) Response {
	defer s.LockUnlock()()

	policyID := req.URL.Query().Get("policy_id")
	if _, ok := s.ClusterPolicies[policyID]; !ok {
		return clusterPolicyNotFound(policyID)
	}

	var clusters []compute.ClusterCompliance
	for _, id := range slices.Sorted(maps.Keys(s.Clusters)) {
		if cluster := s.Clusters[id]; cluster.PolicyId == policyID {
			clusters = append(clusters, s.clusterCompliance(cluster))
		}
	}
	page, nextPageToken, errResponse := pageByOffset(req, clusters, "page_size")
	if errResponse != nil {
		return *errResponse
	}
	return Response{Body: compute.ListClusterCompliancesResponse{
		Clusters:      page,
		NextPageToken: nextPageToken,
	}}
}

// ClusterComplianceCancelPending cancels the enforcement that waits for a cluster to
// terminate.
func (s *FakeWorkspace) ClusterComplianceCancelPending(req Request) Response {
	var request compute.CancelPendingClusterEnforcementRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	if _, ok := s.Clusters[request.ClusterId]; !ok {
		return clusterDoesNotExist(request.ClusterId)
	}
	if _, ok := s.clusterPendingEnforcements[request.ClusterId]; !ok && !request.AllowMissing {
		return Response{
			StatusCode: http.StatusNotFound,
			Body: map[string]string{
				"error_code": "RESOURCE_DOES_NOT_EXIST",
				"message":    fmt.Sprintf("Cluster %s has no pending enforcement.", request.ClusterId),
			},
		}
	}
	delete(s.clusterPendingEnforcements, request.ClusterId)
	return Response{Body: compute.CancelPendingClusterEnforcementResponse{}}
}

// ClusterComplianceEnforce edits a cluster so that it complies with its policy: a running
// cluster restarts for it, a terminated one is edited, and a cluster in another state is
// rejected. With WAIT_FOR_TERMINATION, a cluster that isn't terminated is edited once it
// is.
func (s *FakeWorkspace) ClusterComplianceEnforce(req Request) Response {
	var request compute.EnforceClusterComplianceRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: http.StatusBadRequest,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	cluster, ok := s.Clusters[request.ClusterId]
	if !ok {
		return clusterDoesNotExist(request.ClusterId)
	}
	changes, patch := s.clusterPolicyChanges(cluster)
	response := compute.EnforceClusterComplianceResponse{
		Changes:    changes,
		HasChanges: len(changes) > 0,
	}
	switch {
	case request.ValidateOnly:
	case len(changes) == 0:
		response.EnforceResult = compute.EnforcePolicyComplianceForClusterResponseEnforceResultNoChanges
	case request.EnforceMode == compute.EnforcePolicyComplianceForClusterEnforceModeWaitForTermination && cluster.State != compute.StateTerminated:
		s.clusterPendingEnforcements[cluster.ClusterId] = pendingClusterEnforcement{
			enforcement: compute.PendingEnforcement{
				EnforcementStatus: compute.PendingEnforcementEnforcementStatusActive,
				InitiateTime:      sdktime.New(time.UnixMilli(req.nowMilli()).UTC()),
				InitiatorUser:     s.CurrentUser().UserName,
				TargetChanges:     changes,
			},
			patch: patch,
		}
		response.EnforceResult = compute.EnforcePolicyComplianceForClusterResponseEnforceResultDeferred
	case cluster.State != compute.StateRunning && cluster.State != compute.StateTerminated:
		// The message follows the one that clusters/start gives for a cluster in the
		// wrong state.
		return Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]string{
				"error_code": "INVALID_STATE",
				"message":    fmt.Sprintf("Cluster %s is in unexpected state %s.", cluster.ClusterId, cluster.State),
			},
		}
	default:
		if err := s.applyClusterPatch(cluster.ClusterId, patch); err != nil {
			return Response{
				StatusCode: http.StatusBadRequest,
				Body: map[string]string{
					"error_code": "INVALID_PARAMETER_VALUE",
					"message":    err.Error(),
				},
			}
		}
		response.EnforceResult = compute.EnforcePolicyComplianceForClusterResponseEnforceResultApplied
	}
	return Response{Body: response}
}

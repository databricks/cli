package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// JobsGetPolicyCompliance reports whether the clusters of a job comply with the current
// definitions of their policies. A job breaks one only after the policy is edited, since
// creating or resetting the job applies it.
func (s *FakeWorkspace) JobsGetPolicyCompliance(req Request) Response {
	id := req.URL.Query().Get("job_id")
	jobID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("Failed to parse job id: %s: %v", id, err),
		}
	}

	defer s.LockUnlock()()

	job, ok := s.Jobs[jobID]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Job %d does not exist.", jobID)},
		}
	}
	violations, _ := s.jobPolicyViolations(job.Settings, "")
	return Response{Body: jobs.GetPolicyComplianceResponse{
		IsCompliant: len(violations) == 0,
		Violations:  violations,
		// The API sends is_compliant for a job that doesn't comply too, as false.
		ForceSendFields: []string{"IsCompliant"},
	}}
}

// JobsListPolicyCompliance lists the compliance of the jobs with a cluster that uses the
// request's policy, in the order of their IDs, page_size at a time.
func (s *FakeWorkspace) JobsListPolicyCompliance(req Request) Response {
	policyID := req.URL.Query().Get("policy_id")

	defer s.LockUnlock()()

	if _, ok := s.ClusterPolicies[policyID]; !ok {
		return clusterPolicyNotFound(policyID)
	}
	var compliance []jobs.JobCompliance
	for _, jobID := range slices.Sorted(maps.Keys(s.Jobs)) {
		violations, usesPolicy := s.jobPolicyViolations(s.Jobs[jobID].Settings, policyID)
		if !usesPolicy {
			continue
		}
		compliance = append(compliance, jobs.JobCompliance{
			JobId:       jobID,
			IsCompliant: len(violations) == 0,
			Violations:  violations,
			// The API sends is_compliant for a job that doesn't comply too, as false.
			ForceSendFields: []string{"IsCompliant"},
		})
	}

	page, nextPageToken, invalid := pageByOffset(req, compliance, "page_size")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: jobs.ListJobComplianceForPolicyResponse{Jobs: page, NextPageToken: nextPageToken}}
}

// jobPolicyViolations checks the clusters of a job that use policyID, or any policy when
// policyID is empty, and reports whether the job has one. Each key is the path of the
// cluster spec in the job settings, then the attribute's path, as in the API reference's
// example job_clusters[<key>].new_cluster.<path>; the form for task clusters is assumed.
func (s *FakeWorkspace) jobPolicyViolations(settings *jobs.JobSettings, policyID string) (map[string]string, bool) {
	var violations map[string]string
	usesPolicy := false
	check := func(prefix string, spec *compute.ClusterSpec) {
		if spec == nil || spec.PolicyId == "" || (policyID != "" && spec.PolicyId != policyID) {
			return
		}
		usesPolicy = true
		for path, message := range s.clusterPolicyViolations(spec) {
			if violations == nil {
				violations = map[string]string{}
			}
			violations[prefix+path] = message
		}
	}
	for _, cluster := range settings.JobClusters {
		check("job_clusters["+cluster.JobClusterKey+"].new_cluster.", cluster.NewCluster)
	}
	for _, task := range settings.Tasks {
		check("tasks["+task.TaskKey+"].new_cluster.", task.NewCluster)
		if task.ForEachTask != nil {
			check("tasks["+task.TaskKey+"].for_each_task.task.new_cluster.", task.ForEachTask.Task.NewCluster)
		}
	}
	return violations, usesPolicy
}

// clusterPolicyViolations returns the attributes of spec that applyClusterPolicy rejects
// against the current definition of its policy, keyed by their path.
func (s *FakeWorkspace) clusterPolicyViolations(spec *compute.ClusterSpec) map[string]string {
	policy, ok := s.ClusterPolicies[spec.PolicyId]
	if !ok {
		return nil
	}
	definition, err := clusterpolicy.ParseDefinition(policy.Definition)
	if err != nil {
		return nil
	}
	// spec was decoded from a request, so re-encoding it cannot fail.
	raw, _ := json.Marshal(spec)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)

	violations := fixedValueMismatches(definition, doc)
	for _, path := range missingFixedAutoscale(definition, doc) {
		violations[path] = fixedValueMissing(path)
	}
	return violations
}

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

// JobsEnforcePolicyCompliance brings the clusters of a job in line with the current
// definitions of their policies, as enforceJobPolicies does, and updates the job unless the
// request sets validate_only. It returns the job's settings after the changes either way.
func (s *FakeWorkspace) JobsEnforcePolicyCompliance(req Request) Response {
	var request jobs.EnforcePolicyComplianceRequest
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			StatusCode: 400,
			Body:       fmt.Sprintf("request parsing error: %s", err),
		}
	}

	defer s.LockUnlock()()

	job, ok := s.Jobs[request.JobId]
	if !ok {
		return Response{
			StatusCode: 404,
			Body:       map[string]string{"message": fmt.Sprintf("Job %d does not exist.", request.JobId)},
		}
	}
	// Change a copy, so validate_only leaves the stored job as it was. The stored settings
	// were decoded from a request, so copying them cannot fail.
	var settings jobs.JobSettings
	_ = jsonConvert(job.Settings, &settings)
	changes := s.enforceJobPolicies(&settings)
	if len(changes) > 0 && !request.ValidateOnly {
		job.Settings = &settings
		s.Jobs[request.JobId] = job
	}
	return Response{Body: jobs.EnforcePolicyComplianceResponse{
		HasChanges:        len(changes) > 0,
		JobClusterChanges: changes,
		Settings:          &settings,
	}}
}

// enforceJobPolicies applies the policies of the clusters in settings, as
// enforceClusterPolicy does, and returns a change for each attribute it set, with its field
// keyed as jobPolicyViolations keys a violation.
func (s *FakeWorkspace) enforceJobPolicies(settings *jobs.JobSettings) []jobs.EnforcePolicyComplianceForJobResponseJobClusterSettingsChange {
	var changes []jobs.EnforcePolicyComplianceForJobResponseJobClusterSettingsChange
	enforce := func(prefix string, spec *compute.ClusterSpec) {
		if spec == nil {
			return
		}
		for _, change := range s.enforceClusterPolicy(spec) {
			change.Field = prefix + change.Field
			changes = append(changes, change)
		}
	}
	for i := range settings.JobClusters {
		cluster := &settings.JobClusters[i]
		enforce("job_clusters["+cluster.JobClusterKey+"].new_cluster.", cluster.NewCluster)
	}
	for i := range settings.Tasks {
		task := &settings.Tasks[i]
		enforce("tasks["+task.TaskKey+"].new_cluster.", task.NewCluster)
		if task.ForEachTask != nil {
			enforce("tasks["+task.TaskKey+"].for_each_task.task.new_cluster.", task.ForEachTask.Task.NewCluster)
		}
	}
	return changes
}

// enforceClusterPolicy sets each attribute of spec that a "fixed" element of its policy's
// current definition names to the element's value, whether spec left it out or set another
// one, and returns a change for each in the order of their paths, with no previous value for
// one that spec left out. The API reports each value as a string for a person to read. A
// fixed-size cluster gets the fixed autoscale bounds and keeps its num_workers, as the API's
// handling of it hasn't been observed. A path that names no JSON key of the spec isn't
// enforced: a wildcard, an array index such as init_scripts.0, or a log-delivery alias such
// as cluster_log_conf.path.
func (s *FakeWorkspace) enforceClusterPolicy(spec *compute.ClusterSpec) []jobs.EnforcePolicyComplianceForJobResponseJobClusterSettingsChange {
	policy, ok := s.ClusterPolicies[spec.PolicyId]
	if !ok {
		return nil
	}
	definition, err := clusterpolicy.ParseDefinition(policy.Definition)
	if err != nil {
		return nil
	}
	before := clusterSpecDocument(spec)

	var changes []jobs.EnforcePolicyComplianceForJobResponseJobClusterSettingsChange
	for _, path := range slices.Sorted(maps.Keys(definition)) {
		element := definition[path]
		keys := policyAttributeKeys(path)
		// A wildcard constrains the entries that spec has, so it names no key to set.
		if element.Type != "fixed" || element.Value == nil || slices.Contains(keys, "*") {
			continue
		}
		previous, hadPrevious := lookup(before, keys)
		if hadPrevious && clusterpolicy.ValueEquals(element.Value, previous) {
			continue
		}
		// Unmarshal each attribute onto spec on its own, so one that spec can't take leaves
		// the others to apply, and only the changed attributes join its ForceSendFields, as
		// in applyClusterPolicy.
		patch := map[string]any{}
		setPatch(patch, keys, element.Value)
		raw, _ := json.Marshal(patch)
		_ = json.Unmarshal(raw, spec)
		// An attribute that spec has no field for, such as cluster_type, isn't set.
		if applied, ok := lookup(clusterSpecDocument(spec), keys); !ok || !clusterpolicy.ValueEquals(element.Value, applied) {
			continue
		}
		change := jobs.EnforcePolicyComplianceForJobResponseJobClusterSettingsChange{
			Field:    path,
			NewValue: fmt.Sprint(element.Value),
		}
		if hadPrevious {
			change.PreviousValue = fmt.Sprint(previous)
		}
		changes = append(changes, change)
	}
	return changes
}

// clusterSpecDocument returns the JSON shape of spec, which was decoded from a request, so
// re-encoding it cannot fail.
func clusterSpecDocument(spec *compute.ClusterSpec) map[string]any {
	raw, _ := json.Marshal(spec)
	var doc map[string]any
	_ = json.Unmarshal(raw, &doc)
	return doc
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

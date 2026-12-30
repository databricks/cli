package testserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
)

// policyFamilyDefinition mimics the real backend: a policy created from a policy
// family has its definition computed from the family and returned on read, even
// though the config never sets definition. One fixed key is enough to reproduce a
// non-empty server-computed definition so tests exercise the backend_defaults
// suppression for definition (see cluster_policies.yml).
func policyFamilyDefinition(familyID string) string {
	return fmt.Sprintf(`{"policy_family":{"type":"fixed","value":%q}}`, familyID)
}

// policyDefinitionFromFamily is the definition the backend computes for a policy created from
// a family: the family's definition with each element of the overrides added or replacing
// the family's element for that attribute.
func policyDefinitionFromFamily(familyID, overrides string) (string, error) {
	definition := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(policyFamilyDefinition(familyID)), &definition); err != nil {
		return "", err
	}
	if overrides != "" {
		var elements map[string]json.RawMessage
		if err := json.Unmarshal([]byte(overrides), &elements); err != nil {
			return "", fmt.Errorf("invalid policy_family_definition_overrides: %w", err)
		}
		maps.Copy(definition, elements)
	}
	out, err := json.Marshal(definition)
	return string(out), err
}

// builtinPolicyFamilies are the policy families that every workspace has.
var builtinPolicyFamilies = []compute.PolicyFamily{
	{PolicyFamilyId: "personal-vm", Name: "Personal Compute", Definition: policyFamilyDefinition("personal-vm")},
	{PolicyFamilyId: "job-cluster", Name: "Job Compute", Definition: policyFamilyDefinition("job-cluster")},
}

func PolicyFamiliesList(req Request) Response {
	page, nextPageToken, invalid := pageByOffset(req, builtinPolicyFamilies, "max_results")
	if invalid != nil {
		return *invalid
	}
	return Response{Body: compute.ListPolicyFamiliesResponse{PolicyFamilies: page, NextPageToken: nextPageToken}}
}

// clusterPolicyNotFound is the backend's error for a policy ID that names no policy.
func clusterPolicyNotFound(policyID string) Response {
	return apiError(404, "RESOURCE_DOES_NOT_EXIST",
		fmt.Sprintf("Can't find a cluster policy with id: %s.", policyID))
}

func (s *FakeWorkspace) ClusterPoliciesCreate(req Request) any {
	// Unmarshal into the stored (GET) type directly: CreatePolicy and Policy
	// share JSON field names, so every config field is carried over.
	var policy compute.Policy
	if err := json.Unmarshal(req.Body, &policy); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	// The backend rejects definition and policy_family_id together.
	if policy.Definition != "" && policy.PolicyFamilyId != "" {
		return apiError(400, "INVALID_PARAMETER_VALUE",
			"policy_family_id and definition cannot be used together")
	}

	if policy.Definition == "" && policy.PolicyFamilyId != "" {
		definition, err := policyDefinitionFromFamily(policy.PolicyFamilyId, policy.PolicyFamilyDefinitionOverrides)
		if err != nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
		}
		policy.Definition = definition
	}

	defer s.LockUnlock()()

	// Policy names are unique in the workspace.
	for _, existing := range s.ClusterPolicies {
		if existing.Name == policy.Name {
			return Response{
				StatusCode: 400,
				Body: map[string]string{
					"error_code": "INVALID_PARAMETER_VALUE",
					"message":    fmt.Sprintf("Cluster Policy with name `%s` already exists", policy.Name),
				},
			}
		}
	}

	creatorName := userForToken(req.Token).UserName
	id := s.nextUUID()
	policy.ForceSendFields = omitEmptyPolicyFields(policy.ForceSendFields)
	policy.PolicyId = id
	policy.CreatedAtTimestamp = s.nowMilli()
	policy.CreatorUserName = creatorName
	s.ClusterPolicies[id] = policy

	// The backend grants the creator CAN_USE on a new policy.
	creator := iam.AccessControlResponse{
		DisplayName:    creatorName,
		AllPermissions: []iam.Permission{{PermissionLevel: "CAN_USE", ForceSendFields: []string{"Inherited"}}},
	}
	if creatorName == TestUserSP.UserName {
		creator.ServicePrincipalName = creatorName
	} else {
		creator.UserName = creatorName
	}
	objectID := "/cluster-policies/" + id
	s.Permissions[objectID] = iam.ObjectPermissions{
		ObjectId:          objectID,
		ObjectType:        "cluster-policy",
		AccessControlList: []iam.AccessControlResponse{creator},
	}

	return Response{Body: compute.CreatePolicyResponse{PolicyId: id}}
}

func (s *FakeWorkspace) ClusterPoliciesList(req Request) any {
	defer s.LockUnlock()()

	ids := make([]string, 0, len(s.ClusterPolicies))
	for id := range s.ClusterPolicies {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	policies := make([]compute.Policy, 0, len(ids))
	for _, id := range ids {
		policies = append(policies, s.ClusterPolicies[id])
	}

	return Response{Body: compute.ListPoliciesResponse{Policies: policies}}
}

func (s *FakeWorkspace) ClusterPoliciesGet(req Request, policyId string) any {
	defer s.LockUnlock()()

	policy, ok := s.ClusterPolicies[policyId]
	if !ok {
		return clusterPolicyNotFound(policyId)
	}

	return Response{Body: policy}
}

func (s *FakeWorkspace) ClusterPoliciesEdit(req Request) any {
	var request compute.EditPolicy
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	policy, ok := s.ClusterPolicies[request.PolicyId]
	if !ok {
		return clusterPolicyNotFound(request.PolicyId)
	}

	// Edit is a full replace of the writable fields; server-set fields
	// (policy_id, created_at_timestamp, creator_user_name, is_default) are kept as stored.
	policy.Name = request.Name
	policy.Definition = request.Definition
	policy.Description = request.Description
	policy.Libraries = request.Libraries
	policy.MaxClustersPerUser = request.MaxClustersPerUser
	policy.PolicyFamilyDefinitionOverrides = request.PolicyFamilyDefinitionOverrides
	policy.PolicyFamilyId = request.PolicyFamilyId
	if policy.Definition == "" && policy.PolicyFamilyId != "" {
		definition, err := policyDefinitionFromFamily(policy.PolicyFamilyId, policy.PolicyFamilyDefinitionOverrides)
		if err != nil {
			return apiError(400, "INVALID_PARAMETER_VALUE", err.Error())
		}
		policy.Definition = definition
	}
	policy.ForceSendFields = omitEmptyPolicyFields(policy.ForceSendFields)
	s.ClusterPolicies[request.PolicyId] = policy

	return Response{}
}

// omitEmptyPolicyFields drops the writable fields from forceSend, the fields a request body named.
// The API leaves an empty one out of a GET, e.g. a description that an edit cleared (observed on
// AWS, 2026-12).
func omitEmptyPolicyFields(forceSend []string) []string {
	writable := []string{"Name", "Definition", "Description", "MaxClustersPerUser", "PolicyFamilyDefinitionOverrides", "PolicyFamilyId"}
	return slices.DeleteFunc(slices.Clone(forceSend), func(field string) bool { return slices.Contains(writable, field) })
}

func (s *FakeWorkspace) ClusterPoliciesDelete(req Request) any {
	var request compute.DeletePolicy
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{StatusCode: 400, Body: fmt.Sprintf("request parsing error: %s", err)}
	}

	defer s.LockUnlock()()

	if _, ok := s.ClusterPolicies[request.PolicyId]; !ok {
		return clusterPolicyNotFound(request.PolicyId)
	}

	delete(s.ClusterPolicies, request.PolicyId)

	return Response{}
}

// applyClusterPolicy fills in attributes the request omitted from the policy attached via
// policyID. It returns the backend's validation message when the spec breaks a "fixed"
// element, or "" when the spec is acceptable; callers must hold the workspace lock and
// surface a non-empty message as a 400. The message is the Clusters API's; the Jobs API
// prefixes it (applyClusterSpecPolicy).
//
// spec is a pointer to any struct with cluster-spec JSON tags (compute.ClusterDetails or
// compute.ClusterSpec); the policy's attribute paths are applied against its JSON shape so
// one implementation covers both.
func (s *FakeWorkspace) applyClusterPolicy(spec any, policyID string, applyDefaults bool) string {
	definition, ok := s.currentPolicyDefinition(policyID)
	if !ok || len(definition) == 0 {
		return ""
	}

	// doc is only read, to test whether an attribute is already present; the spec itself is
	// updated from patch below, so decoded numbers are never written back.
	doc := clusterDocument(spec)

	// A "fixed" element enforces its value as well as supplying it; anything else only
	// supplies a default, which the request is free to override.
	if mismatches := fixedValueMismatches(definition, doc); len(mismatches) > 0 {
		return mismatches[slices.Min(slices.Collect(maps.Keys(mismatches)))]
	}
	if missing := missingFixedAutoscale(definition, doc); len(missing) > 0 {
		failures := make([]string, len(missing))
		for i, path := range missing {
			failures[i] = fixedValueMissing(path)
		}
		return strings.Join(failures, "; ")
	}
	skipAutoscale := fixedSizeCluster(doc)

	// Collect only the attributes the request omitted, then unmarshal just those back onto
	// the spec. Unmarshaling the whole document instead would rebuild ForceSendFields from
	// every key present, which makes fields the backend omits (e.g. the Jobs API dropping
	// apply_policy_default_values) serialize as explicit zeros.
	patch := map[string]any{}
	for _, path := range slices.Sorted(maps.Keys(definition)) {
		element := definition[path]
		value := element.EffectiveValue(applyDefaults)
		if value == nil {
			continue
		}
		if skipAutoscale && strings.HasPrefix(path, "autoscale.") {
			continue
		}
		// A path with no single map path in the spec's JSON shape would leave a stray key
		// or an empty object, or, as an array index does, fail the decode of the whole
		// patch.
		segments := policyAttribute(path)
		if segments == nil {
			continue
		}
		if _, ok := lookup(doc, segments); ok {
			continue
		}
		setPatch(patch, segments, policyPatchValue(segments, value))
	}
	if len(patch) > 0 {
		raw, _ := json.Marshal(patch)
		_ = json.Unmarshal(raw, spec)
	}
	return ""
}

// currentPolicyDefinition returns the current definition of the policy policyID, and false
// when no such policy exists or its definition doesn't parse.
func (s *FakeWorkspace) currentPolicyDefinition(policyID string) (clusterpolicy.Definition, bool) {
	policy, ok := s.ClusterPolicies[policyID]
	if !ok {
		return nil, false
	}
	definition, err := clusterpolicy.ParseDefinition(policy.Definition)
	return definition, err == nil
}

// fixedValueMismatches returns the backend's validation message for each attribute of doc, the
// JSON shape of a cluster spec, whose value breaks a "fixed" element of definition, keyed by
// the attribute's path. An attribute that doc leaves out breaks nothing here, since the spec
// may have no field for it, such as the policy_family of a family's definition.
func fixedValueMismatches(definition clusterpolicy.Definition, doc map[string]any) map[string]string {
	mismatches := map[string]string{}
	for path, element := range definition {
		if element.Type != "fixed" || element.Value == nil {
			continue
		}
		segments := policyPath(path)
		existing, ok := lookup(doc, segments)
		if !ok || clusterpolicy.ValueEquals(element.Value, existing) {
			continue
		}
		// Message shape copied from the real backend for a nested attribute
		// ("custom_tags, CostCenter must be ..."); the wording for a top-level
		// attribute has not been observed, so it is only approximated here.
		mismatches[path] = fmt.Sprintf("Validation failed for %s must be %v (is %q)",
			strings.Join(segments, ", "), element.Value, existing)
	}
	return mismatches
}

// fixedSizeCluster reports whether doc, the JSON shape of a cluster spec, asks for a
// fixed-size cluster.
//
// A request that sets num_workers (even 0) without autoscale asks for a fixed-size
// cluster: the backend then does not fill autoscale from the policy, and a fixed
// autoscale element fails as missing. Pinned against a real workspace for jobs/create and
// clusters/create by acceptance/bundle/resources/jobs/cluster_policy/autoscale_from_policy;
// job updates and clusters/edit are assumed to validate the same way.
func fixedSizeCluster(doc map[string]any) bool {
	_, hasNumWorkers := doc["num_workers"]
	_, hasAutoscale := doc["autoscale"]
	return hasNumWorkers && !hasAutoscale
}

// missingFixedAutoscale returns the autoscale bounds that a "fixed" element of definition
// requires and doc leaves out because it asks for a fixed-size cluster.
func missingFixedAutoscale(definition clusterpolicy.Definition, doc map[string]any) []string {
	if !fixedSizeCluster(doc) {
		return nil
	}
	var missing []string
	// The backend lists min_workers before max_workers whatever the definition order.
	for _, path := range []string{"autoscale.min_workers", "autoscale.max_workers"} {
		if element, ok := definition[path]; ok && element.Type == "fixed" && element.Value != nil {
			missing = append(missing, path)
		}
	}
	return missing
}

// fixedValueMissing is the backend's message for an attribute that a "fixed" element requires.
func fixedValueMissing(path string) string {
	return fmt.Sprintf("Validation failed for %s, the value must be present", path)
}

// lookup returns the value at the given key path in doc.
func lookup(doc map[string]any, path []string) (any, bool) {
	for _, key := range path[:len(path)-1] {
		child, ok := doc[key].(map[string]any)
		if !ok {
			return nil, false
		}
		doc = child
	}
	value, ok := doc[path[len(path)-1]]
	return value, ok
}

// setPatch records value in patch at the given key path, creating intermediate maps.
func setPatch(patch map[string]any, path []string, value any) {
	for _, key := range path[:len(path)-1] {
		next, ok := patch[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			patch[key] = next
		}
		patch = next
	}
	patch[path[len(path)-1]] = value
}

// applyPolicyDefaultValues reads apply_policy_default_values from a raw cluster request body.
// compute.ClusterDetails has no such field, so it cannot be read off the decoded request.
func applyPolicyDefaultValues(body []byte) bool {
	var spec compute.ClusterSpec
	if err := json.Unmarshal(body, &spec); err != nil {
		return false
	}
	return spec.ApplyPolicyDefaultValues
}

// applyJobClusterPolicies applies attached cluster policies to every cluster spec a job can
// carry. Callers must hold the workspace lock.
//
// The Pipelines API does not expand cluster policies into the stored spec: a pipeline cluster
// with a policy_id reads back exactly as authored, verified against a real workspace by
// acceptance/bundle/resources/pipelines/cluster_policy. So there is
// deliberately no pipeline equivalent.
func (s *FakeWorkspace) applyJobClusterPolicies(settings *jobs.JobSettings) string {
	msg := ""
	forEachJobClusterSpec(settings, func(_ string, spec *compute.ClusterSpec) {
		if msg == "" {
			msg = s.applyClusterSpecPolicy(spec)
		}
	})
	return msg
}

// forEachJobClusterSpec calls fn with each new cluster that settings hold, in order, and with
// its path in the settings, such as job_clusters[main].new_cluster., which the compliance
// routes put before the path of each of its attributes.
func forEachJobClusterSpec(settings *jobs.JobSettings, fn func(prefix string, spec *compute.ClusterSpec)) {
	for _, cluster := range settings.JobClusters {
		if cluster.NewCluster != nil {
			fn("job_clusters["+cluster.JobClusterKey+"].new_cluster.", cluster.NewCluster)
		}
	}
	for _, task := range settings.Tasks {
		if task.NewCluster != nil {
			fn("tasks["+task.TaskKey+"].new_cluster.", task.NewCluster)
		}
		if task.ForEachTask != nil && task.ForEachTask.Task.NewCluster != nil {
			fn("tasks["+task.TaskKey+"].for_each_task.task.new_cluster.", task.ForEachTask.Task.NewCluster)
		}
	}
}

func (s *FakeWorkspace) applyClusterSpecPolicy(spec *compute.ClusterSpec) string {
	if spec == nil {
		return ""
	}
	versionOmitted := spec.SparkVersion == ""
	if msg := s.applyClusterPolicy(spec, spec.PolicyId, spec.ApplyPolicyDefaultValues); msg != "" {
		return "Cluster validation error: " + msg
	}
	// Reported in https://github.com/databricks/cli/issues/9573: a CLASSIC_PREVIEW job cluster
	// whose policy supplies spark_version auto:latest-ml reads back with use_ml_runtime: true and
	// the resolved version without "-ml", such as 19.x-scala2.13. The fake server keeps the
	// literal auto: value instead of resolving it, as it does for every other auto: version, so
	// only use_ml_runtime is modeled, and only for the version that was measured.
	policyMLVersion := versionOmitted && spec.SparkVersion == "auto:latest-ml"
	if policyMLVersion && spec.Kind == compute.KindClassicPreview && !slices.Contains(spec.ForceSendFields, "UseMlRuntime") {
		spec.UseMlRuntime = true
	}
	// Reported in https://github.com/databricks/cli/issues/9573: a job cluster spec with a policy
	// reads back with the single-node settings, whether the policy or the request sets
	// is_single_node.
	if spec.PolicyId != "" {
		applySingleNodeDefaults(spec.IsSingleNode, spec.Kind, &spec.SparkConf, &spec.CustomTags)
	}
	return ""
}

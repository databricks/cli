package testserver

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// enforcementWorkspace holds job 1, whose job cluster and task clusters break policy p1's
// fixed spark_version and custom tag, a fixed Spark conf whose key holds dots, and fixed
// autoscale bounds, and whose existing cluster the API leaves alone. The own task's cluster
// leaves p1's tag out, which isn't a violation. The conf policy fixes its Spark conf and an
// environment variable as a JSON number and a boolean, and also fixes paths that name no
// key of a cluster spec, which change nothing.
func enforcementWorkspace() *FakeWorkspace {
	workspace := policyWorkspace()
	workspace.ClusterPolicies["conf"] = compute.Policy{
		PolicyId: "conf",
		Definition: `{
			"spark_conf.spark.sql.shuffle.partitions": {"type": "fixed", "value": 7},
			"spark_env_vars.DEBUG": {"type": "fixed", "value": true},
			"cluster_type": {"type": "fixed", "value": "job"},
			"cluster_log_conf.path": {"type": "fixed", "value": "dbfs:/logs"},
			"init_scripts.0.volumes.destination": {"type": "fixed", "value": "/Volumes/a/b/c/init.sh"},
			"spark_conf.*": {"type": "fixed", "value": "any"}
		}`,
	}
	workspace.Jobs = map[int64]jobs.Job{1: {JobId: 1, Settings: &jobs.JobSettings{
		JobClusters: []jobs.JobCluster{{
			JobClusterKey: "shared",
			NewCluster: &compute.ClusterSpec{
				PolicyId:     "p1",
				SparkVersion: "other",
				CustomTags:   map[string]string{"Fixed": "changed", "Mine": "yes"},
			},
		}},
		Tasks: []jobs.Task{
			{TaskKey: "own", NewCluster: &compute.ClusterSpec{PolicyId: "p1", SparkVersion: "other", NumWorkers: 2}},
			{TaskKey: "existing", ExistingClusterId: "abc"},
			{TaskKey: "conf", NewCluster: &compute.ClusterSpec{
				PolicyId:     "conf",
				SparkConf:    map[string]string{"spark.sql.shuffle.partitions": "200"},
				SparkEnvVars: map[string]string{"DEBUG": "false"},
			}},
			{TaskKey: "sized", NewCluster: &compute.ClusterSpec{PolicyId: "autoscale", NumWorkers: 2}},
		},
	}}}
	return workspace
}

func enforceCompliance(t *testing.T, workspace *FakeWorkspace, request jobs.EnforcePolicyComplianceRequest) Response {
	t.Helper()
	body, err := json.Marshal(request)
	require.NoError(t, err)
	return workspace.JobsEnforcePolicyCompliance(Request{Body: body})
}

func TestJobsEnforcePolicyCompliance(t *testing.T) {
	wantChanges := []jobs.EnforcePolicyComplianceForJobResponseJobClusterSettingsChange{
		{Field: "job_clusters[shared].new_cluster.custom_tags.Fixed", PreviousValue: "changed", NewValue: "f"},
		{Field: "job_clusters[shared].new_cluster.spark_version", PreviousValue: "other", NewValue: "policy-version"},
		{Field: "tasks[own].new_cluster.spark_version", PreviousValue: "other", NewValue: "policy-version"},
		{Field: "tasks[conf].new_cluster.spark_conf.spark.sql.shuffle.partitions", PreviousValue: "200", NewValue: "7"},
		{Field: "tasks[conf].new_cluster.spark_env_vars.DEBUG", PreviousValue: "false", NewValue: "true"},
		{Field: "tasks[sized].new_cluster.autoscale.max_workers", NewValue: "4"},
		{Field: "tasks[sized].new_cluster.autoscale.min_workers", NewValue: "1"},
	}
	tests := []struct {
		name              string
		validateOnly      bool
		wantStoredVersion string
		wantCompliant     bool
	}{
		{
			name:              "validate_only previews the changes",
			validateOnly:      true,
			wantStoredVersion: "other",
		},
		{
			name:              "without validate_only the job changes",
			wantStoredVersion: "policy-version",
			wantCompliant:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workspace := enforcementWorkspace()
			response := enforceCompliance(t, workspace, jobs.EnforcePolicyComplianceRequest{JobId: 1, ValidateOnly: tt.validateOnly})
			require.Equal(t, 0, response.StatusCode)
			body, ok := response.Body.(jobs.EnforcePolicyComplianceResponse)
			require.True(t, ok)

			assert.True(t, body.HasChanges)
			assert.Equal(t, wantChanges, body.JobClusterChanges)
			require.NotNil(t, body.Settings)
			shared := body.Settings.JobClusters[0].NewCluster
			assert.Equal(t, "policy-version", shared.SparkVersion)
			assert.Equal(t, map[string]string{"Fixed": "f", "Mine": "yes"}, shared.CustomTags)
			own := body.Settings.Tasks[0].NewCluster
			assert.Equal(t, "policy-version", own.SparkVersion)
			assert.Nil(t, own.CustomTags)
			assert.Equal(t, 2, own.NumWorkers)
			assert.Equal(t, "abc", body.Settings.Tasks[1].ExistingClusterId)
			conf := body.Settings.Tasks[2].NewCluster
			assert.Equal(t, map[string]string{"spark.sql.shuffle.partitions": "7"}, conf.SparkConf)
			assert.Equal(t, map[string]string{"DEBUG": "true"}, conf.SparkEnvVars)
			assert.Nil(t, conf.ClusterLogConf)
			sized := body.Settings.Tasks[3].NewCluster
			require.NotNil(t, sized.Autoscale)
			assert.Equal(t, 1, sized.Autoscale.MinWorkers)
			assert.Equal(t, 4, sized.Autoscale.MaxWorkers)
			assert.Equal(t, 2, sized.NumWorkers)

			assert.Equal(t, tt.wantStoredVersion, workspace.Jobs[1].Settings.JobClusters[0].NewCluster.SparkVersion)
			compliance := workspace.JobsGetPolicyCompliance(Request{URL: &url.URL{RawQuery: "job_id=1"}})
			complianceBody, ok := compliance.Body.(jobs.GetPolicyComplianceResponse)
			require.True(t, ok)
			assert.Equal(t, tt.wantCompliant, complianceBody.IsCompliant)
		})
	}
}

func TestJobsEnforcePolicyComplianceOfACompliantJob(t *testing.T) {
	workspace := enforcementWorkspace()
	enforceCompliance(t, workspace, jobs.EnforcePolicyComplianceRequest{JobId: 1})

	response := enforceCompliance(t, workspace, jobs.EnforcePolicyComplianceRequest{JobId: 1})
	require.Equal(t, 0, response.StatusCode)
	body, ok := response.Body.(jobs.EnforcePolicyComplianceResponse)
	require.True(t, ok)
	assert.False(t, body.HasChanges)
	assert.Empty(t, body.JobClusterChanges)
	// The response holds a copy of the settings, whose ForceSendFields can differ, so compare
	// what each sends.
	want, err := json.Marshal(workspace.Jobs[1].Settings)
	require.NoError(t, err)
	got, err := json.Marshal(body.Settings)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got))
}

// A policy edited to fix an attribute that the job's cluster leaves out doesn't make the job
// break it, so get-compliance and enforce-compliance agree that nothing needs to change.
func TestJobsEnforcePolicyComplianceOfAJobThatLeavesAFixedAttributeOut(t *testing.T) {
	workspace := policyWorkspace()
	workspace.Jobs = map[int64]jobs.Job{1: {JobId: 1, Settings: &jobs.JobSettings{
		JobClusters: []jobs.JobCluster{{
			JobClusterKey: "main",
			NewCluster:    &compute.ClusterSpec{PolicyId: "p1", SparkVersion: "policy-version"},
		}},
	}}}

	compliance := workspace.JobsGetPolicyCompliance(Request{URL: &url.URL{RawQuery: "job_id=1"}})
	complianceBody, ok := compliance.Body.(jobs.GetPolicyComplianceResponse)
	require.True(t, ok)
	assert.True(t, complianceBody.IsCompliant)

	response := enforceCompliance(t, workspace, jobs.EnforcePolicyComplianceRequest{JobId: 1})
	require.Equal(t, 0, response.StatusCode)
	body, ok := response.Body.(jobs.EnforcePolicyComplianceResponse)
	require.True(t, ok)
	assert.False(t, body.HasChanges)
	assert.Empty(t, body.JobClusterChanges)
	assert.Nil(t, workspace.Jobs[1].Settings.JobClusters[0].NewCluster.CustomTags)
}

// A zero value that the job's cluster sends, such as num_workers 0 for a single-node
// cluster, stays sent once enforcement changes another attribute.
func TestJobsEnforcePolicyComplianceKeepsAZeroTheClusterSends(t *testing.T) {
	workspace := policyWorkspace()
	workspace.Jobs = map[int64]jobs.Job{1: {JobId: 1, Settings: &jobs.JobSettings{
		JobClusters: []jobs.JobCluster{{
			JobClusterKey: "main",
			NewCluster: &compute.ClusterSpec{
				PolicyId:        "p1",
				SparkVersion:    "other",
				NumWorkers:      0,
				ForceSendFields: []string{"NumWorkers"},
			},
		}},
	}}}

	response := enforceCompliance(t, workspace, jobs.EnforcePolicyComplianceRequest{JobId: 1})
	require.Equal(t, 0, response.StatusCode)
	body, ok := response.Body.(jobs.EnforcePolicyComplianceResponse)
	require.True(t, ok)
	require.NotNil(t, body.Settings)

	want := `{"num_workers":0,"policy_id":"p1","spark_version":"policy-version"}`
	got, err := json.Marshal(body.Settings.JobClusters[0].NewCluster)
	require.NoError(t, err)
	assert.JSONEq(t, want, string(got))
	stored, err := json.Marshal(workspace.Jobs[1].Settings.JobClusters[0].NewCluster)
	require.NoError(t, err)
	assert.JSONEq(t, want, string(stored))
}

func TestJobsEnforcePolicyComplianceOfAMissingJob(t *testing.T) {
	response := enforceCompliance(t, enforcementWorkspace(), jobs.EnforcePolicyComplianceRequest{JobId: 2})
	assert.Equal(t, 404, response.StatusCode)
	assert.Equal(t, map[string]string{"message": "Job 2 does not exist."}, response.Body)
}

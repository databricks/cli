package testserver

import (
	"encoding/json"
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPolicyAttribute(t *testing.T) {
	for _, tt := range []struct {
		path string
		want []string
	}{
		{
			path: "spark_version",
			want: []string{"spark_version"},
		},
		{
			path: "autoscale.min_workers",
			want: []string{"autoscale", "min_workers"},
		},
		{
			path: "spark_conf.spark.sql.shuffle.partitions",
			want: []string{"spark_conf", "spark.sql.shuffle.partitions"},
		},
		{
			path: "custom_tags.CostCenter",
			want: []string{"custom_tags", "CostCenter"},
		},
		{path: "cluster_type"},
		{path: "policy_family"},
		{path: "spark_conf.*"},
		{path: "init_scripts.*.volumes.destination"},
		{path: "ssh_public_keys.0"},
		{path: "cluster_log_conf.path"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			assert.Equal(t, tt.want, policyAttribute(tt.path))
		})
	}
}

func TestClusterComplianceViolations(t *testing.T) {
	workspace := NewFakeWorkspace("http://test.test", "token")
	workspace.ClusterPolicies["p"] = compute.Policy{
		PolicyId:   "p",
		Definition: `{"spark_version": {"type": "fixed", "value": "15.4"}, "custom_tags.Team": {"type": "fixed", "value": "eng"}}`,
	}
	cluster := compute.ClusterDetails{ClusterId: "c", PolicyId: "p", SparkVersion: "13.3"}

	compliance := workspace.clusterCompliance(cluster)

	assert.False(t, compliance.IsCompliant)
	assert.Equal(t, map[string]string{
		"spark_version":    `must be 15.4 (is "13.3")`,
		"custom_tags.Team": "must be eng (is not set)",
	}, compliance.Violations)
}

func TestClusterComplianceEnforceKeepsSentZeroValues(t *testing.T) {
	workspace := NewFakeWorkspace("http://test.test", "token")
	workspace.ClusterPolicies["p"] = compute.Policy{
		PolicyId:   "p",
		Definition: `{"spark_version": {"type": "fixed", "value": "15.4"}, "enable_elastic_disk": {"type": "fixed", "value": false}, "autoscale.min_workers": {"type": "fixed", "value": 1}}`,
	}
	// The cluster sends enable_elastic_disk and autoscale.max_workers, which are zero.
	workspace.Clusters["c"] = compute.ClusterDetails{
		ClusterId:       "c",
		PolicyId:        "p",
		SparkVersion:    "13.3",
		State:           compute.StateTerminated,
		Autoscale:       &compute.AutoScale{MaxWorkers: 0, ForceSendFields: []string{"MaxWorkers"}},
		ForceSendFields: []string{"EnableElasticDisk"},
	}

	enforced := workspace.ClusterComplianceEnforce(Request{Body: []byte(`{"cluster_id": "c"}`)})
	require.Equal(t, 0, enforced.StatusCode)

	compliance := workspace.clusterCompliance(workspace.Clusters["c"])
	assert.True(t, compliance.IsCompliant)
	assert.Empty(t, compliance.Violations)
	raw, err := json.Marshal(workspace.Clusters["c"])
	require.NoError(t, err)
	assert.JSONEq(t, `{"autoscale": {"max_workers": 0, "min_workers": 1}, "cluster_id": "c", "enable_elastic_disk": false, "policy_id": "p", "spark_version": "15.4", "state": "TERMINATED"}`, string(raw))
}

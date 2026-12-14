package testserver

import (
	"testing"

	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/stretchr/testify/assert"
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

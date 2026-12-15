package testserver

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A "fixed" element both supplies and enforces its value; a "defaultValue" element only
// supplies one, and only when the request sets apply_policy_default_values.
const testPolicyDefinition = `{
	"spark_version": {"type": "fixed", "value": "policy-version"},
	"custom_tags.Fixed": {"type": "fixed", "value": "f"},
	"custom_tags.Default": {"type": "unlimited", "defaultValue": "d"},
	"node_type_id": {"type": "unlimited", "defaultValue": "policy-node"}
}`

// Keys sort max before min, but the backend reports min first.
const testAutoscalePolicyDefinition = `{
	"autoscale.max_workers": {"type": "fixed", "value": 4},
	"autoscale.min_workers": {"type": "fixed", "value": 1}
}`

// A policy path names a Spark conf key whole, though the key holds dots, and a JSON number
// sets the conf's string.
const testSparkConfPolicyDefinition = `{
	"spark_conf.spark.sql.shuffle.partitions": {"type": "fixed", "value": 7},
	"spark_version": {"type": "fixed", "value": "policy-version"}
}`

// Besides spark_version, these paths name no key of a cluster spec: a wildcard, a field a
// cluster spec doesn't have, an array index and a log-delivery alias.
const testUnsettablePolicyDefinition = `{
	"spark_version": {"type": "fixed", "value": "policy-version"},
	"spark_conf.*": {"type": "fixed", "value": "any"},
	"cluster_type": {"type": "fixed", "value": "job"},
	"init_scripts.0.volumes.destination": {"type": "fixed", "value": "/Volumes/a/b/c/init.sh"},
	"cluster_log_conf.path": {"type": "fixed", "value": "dbfs:/logs"}
}`

func policyWorkspace() *FakeWorkspace {
	return &FakeWorkspace{ClusterPolicies: map[string]compute.Policy{
		"p1":         {PolicyId: "p1", Definition: testPolicyDefinition},
		"autoscale":  {PolicyId: "autoscale", Definition: testAutoscalePolicyDefinition},
		"spark-conf": {PolicyId: "spark-conf", Definition: testSparkConfPolicyDefinition},
		"unsettable": {PolicyId: "unsettable", Definition: testUnsettablePolicyDefinition},
	}}
}

func TestApplyClusterPolicy(t *testing.T) {
	tests := []struct {
		name          string
		policyID      string
		spec          compute.ClusterSpec
		want          string
		wantForceSend []string
		wantErr       string
	}{
		{
			name:          "fixed applies without apply_policy_default_values, defaultValue does not",
			policyID:      "p1",
			spec:          compute.ClusterSpec{PolicyId: "p1"},
			want:          `{"custom_tags":{"Fixed":"f"},"policy_id":"p1","spark_version":"policy-version"}`,
			wantForceSend: []string{"SparkVersion"},
		},
		{
			name:          "defaultValue applies with apply_policy_default_values",
			policyID:      "p1",
			spec:          compute.ClusterSpec{PolicyId: "p1", ApplyPolicyDefaultValues: true},
			want:          `{"apply_policy_default_values":true,"custom_tags":{"Default":"d","Fixed":"f"},"node_type_id":"policy-node","policy_id":"p1","spark_version":"policy-version"}`,
			wantForceSend: []string{"NodeTypeId", "SparkVersion"},
		},
		{
			name:          "a defaultValue does not override what the request supplied",
			policyID:      "p1",
			spec:          compute.ClusterSpec{PolicyId: "p1", ApplyPolicyDefaultValues: true, NodeTypeId: "user-node"},
			want:          `{"apply_policy_default_values":true,"custom_tags":{"Default":"d","Fixed":"f"},"node_type_id":"user-node","policy_id":"p1","spark_version":"policy-version"}`,
			wantForceSend: []string{"SparkVersion"},
		},
		{
			name:          "policy tags merge into tags the request supplied",
			policyID:      "p1",
			spec:          compute.ClusterSpec{PolicyId: "p1", CustomTags: map[string]string{"Mine": "yes"}},
			want:          `{"custom_tags":{"Fixed":"f","Mine":"yes"},"policy_id":"p1","spark_version":"policy-version"}`,
			wantForceSend: []string{"SparkVersion"},
		},
		{
			name:          "a Spark conf key that holds dots fills in next to the request's keys",
			policyID:      "spark-conf",
			spec:          compute.ClusterSpec{PolicyId: "spark-conf", SparkConf: map[string]string{"spark.speculation": "true"}},
			want:          `{"policy_id":"spark-conf","spark_conf":{"spark.speculation":"true","spark.sql.shuffle.partitions":"7"},"spark_version":"policy-version"}`,
			wantForceSend: []string{"SparkVersion"},
		},
		{
			name:          "a path that names no key of a cluster spec leaves the spec alone",
			policyID:      "unsettable",
			spec:          compute.ClusterSpec{PolicyId: "unsettable"},
			want:          `{"policy_id":"unsettable","spark_version":"policy-version"}`,
			wantForceSend: []string{"SparkVersion"},
		},
		{
			name:     "a value contradicting a fixed element is rejected",
			policyID: "p1",
			spec:     compute.ClusterSpec{PolicyId: "p1", SparkVersion: "user-version"},
			wantErr:  `Validation failed for spark_version must be policy-version (is "user-version")`,
		},
		{
			name:     "a tag contradicting a fixed element is rejected",
			policyID: "p1",
			spec:     compute.ClusterSpec{PolicyId: "p1", CustomTags: map[string]string{"Fixed": "mine"}},
			wantErr:  `Validation failed for custom_tags, Fixed must be f (is "mine")`,
		},
		{
			name:     "fixed autoscale fills a spec that sets neither num_workers nor autoscale",
			policyID: "autoscale",
			spec:     compute.ClusterSpec{PolicyId: "autoscale"},
			want:     `{"autoscale":{"max_workers":4,"min_workers":1},"policy_id":"autoscale"}`,
		},
		{
			name:     "fixed autoscale is missing when the spec sets num_workers 0",
			policyID: "autoscale",
			spec:     compute.ClusterSpec{PolicyId: "autoscale", ForceSendFields: []string{"NumWorkers"}},
			wantErr:  "Validation failed for autoscale.min_workers, the value must be present; Validation failed for autoscale.max_workers, the value must be present",
		},
		{
			name:     "fixed autoscale is missing when the spec sets num_workers",
			policyID: "autoscale",
			spec:     compute.ClusterSpec{PolicyId: "autoscale", NumWorkers: 2},
			wantErr:  "Validation failed for autoscale.min_workers, the value must be present; Validation failed for autoscale.max_workers, the value must be present",
		},
		{
			name:     "no policy attached leaves the spec untouched",
			policyID: "",
			spec:     compute.ClusterSpec{SparkVersion: "v"},
			want:     `{"spark_version":"v"}`,
		},
		{
			name:     "unknown policy leaves the spec untouched",
			policyID: "missing",
			spec:     compute.ClusterSpec{PolicyId: "missing", SparkVersion: "v"},
			want:     `{"policy_id":"missing","spark_version":"v"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := tt.spec
			msg := policyWorkspace().applyClusterPolicy(&spec, tt.policyID, spec.ApplyPolicyDefaultValues)

			if tt.wantErr != "" {
				assert.Equal(t, tt.wantErr, msg)
				return
			}
			require.Empty(t, msg)

			got, err := json.Marshal(&spec)
			require.NoError(t, err)
			assert.JSONEq(t, tt.want, string(got))
			// Only attributes the policy actually supplied may become force-sent. Anything
			// else would serialize as an explicit zero and break the fake's ability to model
			// fields the real API drops (the Jobs API drops apply_policy_default_values).
			assert.Equal(t, tt.wantForceSend, spec.ForceSendFields)
		})
	}
}

func TestFixedValueMismatches(t *testing.T) {
	tests := []struct {
		name       string
		definition string
		doc        map[string]any
		want       map[string]string
	}{
		{
			name:       "a value other than the fixed one",
			definition: `{"spark_version": {"type": "fixed", "value": "16.4.x-scala2.12"}}`,
			doc:        map[string]any{"spark_version": "15.4.x-scala2.12"},
			want: map[string]string{
				"spark_version": `Validation failed for spark_version must be 16.4.x-scala2.12 (is "15.4.x-scala2.12")`,
			},
		},
		{
			name:       "a Spark conf whose key holds dots",
			definition: `{"spark_conf.spark.sql.shuffle.partitions": {"type": "fixed", "value": "7"}}`,
			doc:        map[string]any{"spark_conf": map[string]any{"spark.sql.shuffle.partitions": "200"}},
			want: map[string]string{
				"spark_conf.spark.sql.shuffle.partitions": `Validation failed for spark_conf, spark.sql.shuffle.partitions must be 7 (is "200")`,
			},
		},
		{
			name:       "an attribute the spec leaves out, such as a family's policy_family",
			definition: policyFamilyDefinition("job-cluster"),
			doc:        map[string]any{"spark_version": "15.4.x-scala2.12"},
			want:       map[string]string{},
		},
		{
			name:       "an element that isn't fixed",
			definition: `{"node_type_id": {"type": "unlimited", "defaultValue": "i3.xlarge"}}`,
			doc:        map[string]any{"node_type_id": "m5.large"},
			want:       map[string]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			definition, err := clusterpolicy.ParseDefinition(tt.definition)
			require.NoError(t, err)
			assert.Equal(t, tt.want, fixedValueMismatches(definition, tt.doc))
		})
	}
}

// The compliance routes must report what creating the cluster rejects (TestApplyClusterPolicy).
func TestClusterPolicyViolations(t *testing.T) {
	tests := []struct {
		name string
		spec compute.ClusterSpec
		want map[string]string
	}{
		{
			name: "a value other than the fixed one",
			spec: compute.ClusterSpec{PolicyId: "p1", SparkVersion: "other", CustomTags: map[string]string{"Fixed": "f"}},
			want: map[string]string{
				"spark_version": `Validation failed for spark_version must be policy-version (is "other")`,
			},
		},
		{
			name: "a fixed-size cluster without the fixed autoscale bounds",
			spec: compute.ClusterSpec{PolicyId: "autoscale", NumWorkers: 2},
			want: map[string]string{
				"autoscale.max_workers": "Validation failed for autoscale.max_workers, the value must be present",
				"autoscale.min_workers": "Validation failed for autoscale.min_workers, the value must be present",
			},
		},
		{
			name: "an autoscaling cluster with the fixed bounds",
			spec: compute.ClusterSpec{PolicyId: "autoscale", Autoscale: &compute.AutoScale{MinWorkers: 1, MaxWorkers: 4}},
			want: map[string]string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, policyWorkspace().clusterPolicyViolations(&tt.spec))
		})
	}
}

package configsync_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/clusterpolicy"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/configsync"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/jsonloader"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestFilterClusterPolicyValuesFiltersPolicyAppliedValues(t *testing.T) {
	tests := []struct {
		name          string
		attribute     string
		definition    string
		config        any
		remote        any
		applyDefaults bool
		noPolicy      bool
		wantLookup    bool
		want          any
	}{
		{
			name:       "fixed S3 log configuration dropped",
			wantLookup: true,
			attribute:  "cluster_log_conf",
			definition: `{"cluster_log_conf.type":{"type":"fixed","value":"S3"},"cluster_log_conf.path":{"type":"fixed","value":"s3://logs"},"cluster_log_conf.region":{"type":"fixed","value":"us-west-2"}}`,
			remote:     map[string]any{"s3": map[string]any{"destination": "s3://logs", "region": "us-west-2"}},
		},
		{
			name:          "partial log match keeps complete destination",
			wantLookup:    true,
			attribute:     "cluster_log_conf",
			definition:    `{"cluster_log_conf.type":{"type":"fixed","value":"S3"},"cluster_log_conf.path":{"type":"fixed","value":"s3://logs"},"cluster_log_conf.region":{"type":"unlimited","defaultValue":"us-west-2"}}`,
			applyDefaults: true,
			remote:        map[string]any{"s3": map[string]any{"destination": "s3://logs", "region": "us-east-1"}},
			want:          map[string]any{"s3": map[string]any{"destination": "s3://logs", "region": "us-east-1"}},
		},
		{
			name:       "edited log destination keeps required field and drops policy region",
			wantLookup: true,
			attribute:  "cluster_log_conf",
			definition: `{"cluster_log_conf.path":{"type":"unlimited"},"cluster_log_conf.region":{"type":"fixed","value":"us-west-2"}}`,
			remote:     map[string]any{"s3": map[string]any{"destination": "s3://user-logs", "region": "us-west-2"}},
			want:       map[string]any{"s3": map[string]any{"destination": "s3://user-logs"}},
		},
		{
			name:       "required parent retains user field and drops optional policy sibling",
			wantLookup: true,
			attribute:  "workload_type",
			definition: `{"workload_type.clients.notebooks":{"type":"fixed","value":false}}`,
			remote:     map[string]any{"clients": map[string]any{"jobs": true, "notebooks": false}},
			want:       map[string]any{"clients": map[string]any{"jobs": true}},
		},
		{
			name:       "partial struct match drops optional policy fields",
			wantLookup: true,
			attribute:  "autoscale",
			definition: `{"autoscale.min_workers":{"type":"fixed","value":1}}`,
			remote:     map[string]any{"min_workers": int64(1), "max_workers": int64(4)},
			want:       map[string]any{"max_workers": int64(4)},
		},
		{
			name:      "authored zero scalar is kept",
			attribute: "num_workers",
			config:    int64(0),
			remote:    int64(2),
			want:      int64(2),
		},
		{
			name:      "authored false scalar is kept",
			attribute: "enable_local_disk_encryption",
			config:    false,
			remote:    true,
			want:      true,
		},
		{
			name:       "fixed scalar dropped when absent from config",
			wantLookup: true,
			attribute:  "autotermination_minutes",
			definition: `{"autotermination_minutes":{"type":"fixed","value":60}}`,
			remote:     int64(60),
		},
		{
			name:       "fixed value dropped without apply flag",
			wantLookup: true,
			attribute:  "spark_env_vars",
			definition: `{"spark_env_vars.ENV":{"type":"fixed","value":"dev"}}`,
			remote:     map[string]any{"ENV": "dev"},
		},
		{
			name:       "fixed tag dropped and UI tag kept",
			wantLookup: true,
			attribute:  "custom_tags",
			definition: `{"custom_tags.Environment":{"type":"fixed","value":"dev"}}`,
			remote:     map[string]any{"Environment": "dev", "Owner": "user"},
			want:       map[string]any{"Owner": "user"},
		},
		{
			// The policy changed after deploy; the explicitly authored field still syncs.
			name:       "authored field takes remote value",
			wantLookup: false,
			attribute:  "spark_env_vars",
			definition: `{"spark_env_vars.ENV":{"type":"fixed","value":"dev"}}`,
			config:     map[string]any{"ENV": "other"},
			remote:     map[string]any{"ENV": "dev"},
			want:       map[string]any{"ENV": "dev"},
		},
		{
			name:       "authored false is kept in whole object changes",
			wantLookup: false,
			attribute:  "workload_type",
			definition: `{"workload_type.clients.notebooks":{"type":"fixed","value":false}}`,
			config:     map[string]any{"clients": map[string]any{"notebooks": false, "jobs": true}},
			remote:     map[string]any{"clients": map[string]any{"notebooks": false, "jobs": false}},
			want:       map[string]any{"clients": map[string]any{"notebooks": false, "jobs": false}},
		},
		{
			name:       "authored zero is kept in whole object changes",
			wantLookup: false,
			attribute:  "autoscale",
			definition: `{"autoscale.min_workers":{"type":"fixed","value":0}}`,
			config:     map[string]any{"min_workers": int64(0), "max_workers": int64(4)},
			remote:     map[string]any{"min_workers": int64(0), "max_workers": int64(8)},
			want:       map[string]any{"min_workers": int64(0), "max_workers": int64(8)},
		},
		{
			// A version picked in the UI looks like the one auto: resolves to; keep it.
			name:          "version under an auto: default kept",
			wantLookup:    true,
			attribute:     "spark_version",
			definition:    `{"spark_version":{"type":"unlimited","defaultValue":"auto:latest-lts"}}`,
			remote:        "18.x-scala2.13",
			applyDefaults: true,
			want:          "18.x-scala2.13",
		},
		{
			name:          "default dropped with apply flag",
			wantLookup:    true,
			attribute:     "spark_env_vars",
			definition:    `{"spark_env_vars.ENV":{"type":"allowlist","values":["dev","prod"],"defaultValue":"dev"}}`,
			remote:        map[string]any{"ENV": "dev"},
			applyDefaults: true,
		},
		{
			name:       "default kept without apply flag",
			wantLookup: true,
			attribute:  "spark_env_vars",
			definition: `{"spark_env_vars.ENV":{"type":"allowlist","values":["dev","prod"],"defaultValue":"dev"}}`,
			remote:     map[string]any{"ENV": "dev"},
			want:       map[string]any{"ENV": "dev"},
		},
		{
			name:          "non-default value kept",
			wantLookup:    true,
			attribute:     "spark_env_vars",
			definition:    `{"spark_env_vars.ENV":{"type":"allowlist","values":["dev","prod"],"defaultValue":"dev"}}`,
			remote:        map[string]any{"ENV": "prod"},
			applyDefaults: true,
			want:          map[string]any{"ENV": "prod"},
		},
		{
			name:       "policy-only subtree with fixed false is dropped",
			wantLookup: true,
			attribute:  "workload_type",
			definition: `{"workload_type.clients.notebooks":{"type":"fixed","value":false}}`,
			remote:     map[string]any{"clients": map[string]any{"notebooks": false}},
		},
		{
			name:          "zero default dropped",
			wantLookup:    true,
			attribute:     "autoscale",
			definition:    `{"autoscale.min_workers":{"type":"range","minValue":0,"defaultValue":0}}`,
			remote:        map[string]any{"min_workers": int64(0)},
			applyDefaults: true,
		},
		{
			name:       "dotted map key matched as one key",
			wantLookup: true,
			attribute:  "spark_conf",
			definition: `{"spark_conf.spark.sql.shuffle.partitions":{"type":"fixed","value":"7"}}`,
			remote:     map[string]any{"spark.sql.shuffle.partitions": "7", "spark.sql.adaptive.enabled": "true"},
			want:       map[string]any{"spark.sql.adaptive.enabled": "true"},
		},
		{
			name:       "indexed rule drops whole array",
			wantLookup: true,
			attribute:  "init_scripts",
			definition: `{"init_scripts.0.volumes.destination":{"type":"fixed","value":"/Volumes/c/s/v/init.sh"}}`,
			remote:     []any{map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/init.sh"}}},
		},
		{
			name:       "wildcard rule drops whole array",
			wantLookup: true,
			attribute:  "init_scripts",
			definition: `{"init_scripts.*.volumes.destination":{"type":"fixed","value":"/Volumes/c/s/v/init.sh"}}`,
			remote:     []any{map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/init.sh"}}},
		},
		{
			name:       "policy-only replacement keeps authored array",
			wantLookup: true,
			attribute:  "init_scripts",
			definition: `{"init_scripts.0.volumes.destination":{"type":"fixed","value":"/Volumes/c/s/v/policy.sh"}}`,
			config:     []any{map[string]any{"workspace": map[string]any{"destination": "/Workspace/init.sh"}}},
			remote:     []any{map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/policy.sh"}}},
		},
		{
			// The policy changed after deploy; the backend rejects any other value for a fixed field.
			name:       "stale fixed value dropped",
			wantLookup: true,
			attribute:  "custom_tags",
			definition: `{"custom_tags.Environment":{"type":"fixed","value":"prod"}}`,
			remote:     map[string]any{"Environment": "dev", "Owner": "user"},
			want:       map[string]any{"Owner": "user"},
		},
		{
			name:          "numeric default matches string map value",
			wantLookup:    true,
			attribute:     "spark_conf",
			definition:    `{"spark_conf.spark.sql.shuffle.partitions":{"type":"unlimited","defaultValue":7}}`,
			applyDefaults: true,
			remote:        map[string]any{"spark.sql.shuffle.partitions": "7"},
		},
		{
			name:       "partial array match keeps whole array",
			wantLookup: true,
			attribute:  "init_scripts",
			definition: `{"init_scripts.0.volumes.destination":{"type":"fixed","value":"/Volumes/c/s/v/policy.sh"}}`,
			remote: []any{
				map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/policy.sh"}},
				map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/user.sh"}},
			},
			want: []any{
				map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/policy.sh"}},
				map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/user.sh"}},
			},
		},
		{
			name:       "log destination matches policy type and path",
			wantLookup: true,
			attribute:  "cluster_log_conf",
			definition: `{"cluster_log_conf.type":{"type":"fixed","value":"DBFS"},"cluster_log_conf.path":{"type":"fixed","value":"dbfs:/logs"}}`,
			remote:     map[string]any{"dbfs": map[string]any{"destination": "dbfs:/logs"}},
		},
		{
			name:          "log destination edits remain managed",
			wantLookup:    true,
			attribute:     "cluster_log_conf",
			definition:    `{"cluster_log_conf.type":{"type":"fixed","value":"DBFS"},"cluster_log_conf.path":{"type":"unlimited","defaultValue":"dbfs:/logs"}}`,
			applyDefaults: true,
			remote:        map[string]any{"dbfs": map[string]any{"destination": "dbfs:/user-logs"}},
			want:          map[string]any{"dbfs": map[string]any{"destination": "dbfs:/user-logs"}},
		},
		{
			name:       "tags without a policy sync",
			wantLookup: false,
			attribute:  "custom_tags",
			noPolicy:   true,
			remote:     map[string]any{"Owner": "user"},
			want:       map[string]any{"Owner": "user"},
		},
		{
			name:       "log configuration without a policy syncs",
			wantLookup: false,
			attribute:  "cluster_log_conf",
			noPolicy:   true,
			remote:     map[string]any{"dbfs": map[string]any{"destination": "dbfs:/user-logs"}},
			want:       map[string]any{"dbfs": map[string]any{"destination": "dbfs:/user-logs"}},
		},
		{
			name:       "unconstrained values sync",
			wantLookup: true,
			attribute:  "custom_tags",
			definition: `{}`,
			remote:     map[string]any{"Owner": "user"},
			want:       map[string]any{"Owner": "user"},
		},
		{
			name:       "volume log destination matches policy type and path",
			wantLookup: true,
			attribute:  "cluster_log_conf",
			definition: `{"cluster_log_conf.type":{"type":"fixed","value":"VOLUMES"},"cluster_log_conf.path":{"type":"fixed","value":"/Volumes/c/s/v/logs"}}`,
			remote:     map[string]any{"volumes": map[string]any{"destination": "/Volumes/c/s/v/logs"}},
		},
		{
			name:       "authored sibling preserves required destination without policy lookup",
			wantLookup: false,
			attribute:  "cluster_log_conf",
			config:     map[string]any{"s3": map[string]any{"region": "us-west-2"}},
			remote:     map[string]any{"s3": map[string]any{"destination": "s3://logs", "region": "us-east-1"}},
			want:       map[string]any{"s3": map[string]any{"destination": "s3://logs", "region": "us-east-1"}},
		},
	}

	for _, location := range []string{"task", "shared", "for_each", "standalone"} {
		for _, tt := range tests {
			t.Run(location+"/"+tt.name, func(t *testing.T) {
				config := map[string]any{"policy_id": "policy", "apply_policy_default_values": tt.applyDefaults}
				if tt.config != nil {
					config[tt.attribute] = tt.config
				}
				remote := map[string]any{"policy_id": "policy", tt.attribute: tt.remote}
				if tt.noPolicy {
					delete(config, "policy_id")
					delete(remote, "policy_id")
				}
				key, prefix, configRoot := policyClusterLocation(location, config)
				_, _, remoteRoot := policyClusterLocation(location, remote)
				path := prefix + tt.attribute
				remoteState := typedPolicyResource(t, location, remoteRoot)
				remoteValue, err := structaccess.GetByString(remoteState, path)
				require.NoError(t, err)
				entry := &deployplan.PlanEntry{
					RemoteState: remoteState,
					Changes: deployplan.Changes{path: {
						Action: deployplan.Update,
						New:    tt.config,
						Remote: remoteValue,
					}},
				}
				b := policyTestBundle(t, key, configRoot)
				// Only policy retrieval is mocked; the actual comparison and filtering run.
				client := mocks.NewMockWorkspaceClient(t)
				b.SetWorkpaceClient(client.WorkspaceClient)
				if tt.wantLookup {
					client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
						Return(&compute.Policy{Definition: tt.definition}, nil).Once()
				}

				changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}})
				require.NoError(t, err)
				assert.Empty(t, skipped)
				if tt.want == nil {
					assert.Empty(t, changes)
				} else {
					require.Contains(t, changes, key)
					require.Contains(t, changes[key], path)
					assert.Equal(t, tt.want, changes[key][path].Value)
				}
			})
		}
	}
}

func TestFilterClusterPolicyValuesSkipsResourceOnPolicyLookupError(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		reason string
	}{
		{"permission denied", apierr.ErrPermissionDenied, configsync.SkipReasonClusterPolicyPermissionDenied},
		{"service unavailable", errors.New("policy service unavailable"), configsync.SkipReasonClusterPolicyReadFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := policyTestBundle(t, "resources.clusters.test", map[string]any{"policy_id": "policy"})
			client := mocks.NewMockWorkspaceClient(t)
			b.SetWorkpaceClient(client.WorkspaceClient)
			client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").Return(nil, tt.err).Once()
			entry := &deployplan.PlanEntry{
				RemoteState: &dresources.ClusterRemote{PolicyId: "policy"},
				Changes: deployplan.Changes{
					"spark_env_vars": {Action: deployplan.Update, Remote: map[string]any{"ENV": "dev"}},
				},
			}
			changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.clusters.test": entry}})
			require.NoError(t, err)
			assert.Empty(t, changes)
			assert.Equal(t, []configsync.SkippedChange{{
				ResourceKey: "resources.clusters.test", Reason: tt.reason, PolicyID: "policy", Error: tt.err.Error(),
			}}, skipped)
		})
	}
}

func TestFilterClusterPolicyValuesSkipsResourceWhenPolicyIsMissing(t *testing.T) {
	b := policyTestBundle(t, "resources.clusters.test", map[string]any{
		"policy_id": "policy", "cluster_name": "before",
	})
	require.NoError(t, b.Config.Mutate(func(v dyn.Value) (dyn.Value, error) {
		return dyn.SetByPath(v, dyn.MustPathFromString("resources.clusters.other"), dyn.V(map[string]dyn.Value{
			"cluster_name": dyn.V("other-before"),
		}))
	}))
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	// Looked up once for the resource even though two additions depend on it.
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
		Return(nil, apierr.ErrResourceDoesNotExist).Once()
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.clusters.test": {
			RemoteState: &dresources.ClusterRemote{
				PolicyId: "policy", ClusterName: "after",
				CustomTags:   map[string]string{"environment": "dev"},
				SparkEnvVars: map[string]string{"ENVIRONMENT": "dev"},
			},
			Changes: deployplan.Changes{
				"cluster_name":   {Action: deployplan.Update, Old: "before", New: "before", Remote: "after"},
				"custom_tags":    {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: map[string]string{"environment": "dev"}},
				"spark_env_vars": {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: map[string]string{"ENVIRONMENT": "dev"}},
			},
		},
		"resources.clusters.other": {
			RemoteState: &dresources.ClusterRemote{ClusterName: "other-after"},
			Changes: deployplan.Changes{
				"cluster_name": {Action: deployplan.Update, Old: "other-before", New: "other-before", Remote: "other-after"},
			},
		},
	}}
	changes, skipped, err := filterPolicyTestChanges(t, b, plan)
	require.NoError(t, err)
	// The unrelated cluster_name edit is held back too: it may pair with a skipped change.
	assert.Equal(t, configsync.Changes{"resources.clusters.other": {
		"cluster_name": {Operation: configsync.OperationReplace, Value: "other-after"},
	}}, changes)
	assert.Equal(t, []configsync.SkippedChange{
		{ResourceKey: "resources.clusters.test", Reason: configsync.SkipReasonClusterPolicyNotFound, PolicyID: "policy"},
	}, skipped)
}

func TestFilterClusterPolicyValuesUsesRemotePolicyPerCluster(t *testing.T) {
	config := map[string]any{"job_clusters": []any{
		map[string]any{"job_cluster_key": "explicit", "new_cluster": map[string]any{
			"policy_id": "old-policy", "spark_env_vars": map[string]any{"ENV": "authored"},
		}},
		map[string]any{"job_cluster_key": "omitted", "new_cluster": map[string]any{"policy_id": "old-policy"}},
		map[string]any{"job_cluster_key": "also_omitted", "new_cluster": map[string]any{"policy_id": "old-policy"}},
	}}
	remote := map[string]any{"job_clusters": []any{
		map[string]any{"job_cluster_key": "also_omitted", "new_cluster": map[string]any{
			"policy_id": "new-policy", "spark_env_vars": map[string]any{"ENV": "dev"},
		}},
		map[string]any{"job_cluster_key": "omitted", "new_cluster": map[string]any{
			"policy_id": "new-policy", "spark_env_vars": map[string]any{"ENV": "dev"},
		}},
		map[string]any{"job_cluster_key": "explicit", "new_cluster": map[string]any{
			"policy_id": "new-policy", "spark_env_vars": map[string]any{"ENV": "dev"},
		}},
	}}
	env, authored := map[string]any{"ENV": "dev"}, map[string]any{"ENV": "authored"}
	entry := &deployplan.PlanEntry{
		RemoteState: typedPolicyResource(t, "shared", remote),
		Changes: deployplan.Changes{
			"job_clusters[job_cluster_key='explicit'].new_cluster.spark_env_vars":     {Action: deployplan.Update, Old: authored, New: authored, Remote: env},
			"job_clusters[job_cluster_key='omitted'].new_cluster.spark_env_vars":      {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: env},
			"job_clusters[job_cluster_key='also_omitted'].new_cluster.spark_env_vars": {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: env},
		},
	}
	b := policyTestBundle(t, "resources.jobs.test", config)
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	// Both omitted clusters use the remote policy, fetched once despite the different config ID.
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "new-policy").
		Return(&compute.Policy{Definition: `{"spark_env_vars.ENV":{"type":"fixed","value":"dev"}}`}, nil).Once()

	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.jobs.test": entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	assert.Equal(t, configsync.Changes{"resources.jobs.test": {
		"job_clusters[job_cluster_key='explicit'].new_cluster.spark_env_vars": {Operation: configsync.OperationReplace, Value: env},
	}}, changes)
}

func TestFilterClusterPolicyValuesDropsPolicyValueAtDottedLeaf(t *testing.T) {
	key, prefix, config := policyClusterLocation("task", map[string]any{
		"policy_id":  "policy",
		"spark_conf": map[string]any{"spark.sql.adaptive.enabled": "true"},
	})
	_, _, remote := policyClusterLocation("task", map[string]any{
		"policy_id":  "policy",
		"spark_conf": map[string]any{"spark.sql.adaptive.enabled": "true", "spark.sql.shuffle.partitions": "7"},
	})
	b := policyTestBundle(t, key, config)
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
		Return(&compute.Policy{Definition: `{"spark_conf.spark.sql.shuffle.partitions":{"type":"fixed","value":"7"}}`}, nil).Once()
	entry := &deployplan.PlanEntry{
		Action:      deployplan.Skip,
		RemoteState: typedPolicyResource(t, "task", remote),
		Changes: deployplan.Changes{prefix + "spark_conf['spark.sql.shuffle.partitions']": {
			Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: "7",
		}},
	}
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	assert.Empty(t, changes)
}

// The Jobs API adds the single-node settings to a job cluster spec only when it has a policy and
// is_single_node (https://github.com/databricks/cli/issues/9573), so only there are they not
// written back.
func TestFilterClusterPolicyValuesDropsSingleNodeSettingsOnlySingleNodeWithPolicy(t *testing.T) {
	sparkConf := map[string]any{"spark.databricks.cluster.profile": "singleNode", "spark.master": "local[*, 4]"}
	for _, location := range []string{"task", "shared", "for_each"} {
		for _, tt := range []struct {
			name       string
			withPolicy bool
			// singleNode: the remote spec reads back with is_single_node.
			singleNode bool
			// dropped: the backend added the settings, so nothing is written back.
			dropped bool
		}{
			{
				name:       "with policy",
				withPolicy: true,
				singleNode: true,
				dropped:    true,
			},
			{
				name:       "without policy",
				singleNode: true,
			},
			{
				// Set out of band on a spec that is not single node, such as a legacy
				// single-node cluster: the backend did not add them, so they are the user's edit.
				name:       "with policy, not single node",
				withPolicy: true,
			},
		} {
			t.Run(location+"/"+tt.name, func(t *testing.T) {
				config := map[string]any{}
				remote := map[string]any{"spark_conf": sparkConf, "custom_tags": map[string]any{"ResourceClass": "SingleNode"}}
				if tt.singleNode {
					remote["is_single_node"] = true
				}
				if tt.withPolicy {
					config["policy_id"] = "policy"
					remote["policy_id"] = "policy"
					remote["custom_tags"] = map[string]any{"CostCenter": "from-policy", "ResourceClass": "SingleNode"}
				}
				key, prefix, configRoot := policyClusterLocation(location, config)
				_, _, remoteRoot := policyClusterLocation(location, remote)
				remoteState := typedPolicyResource(t, location, remoteRoot)
				changes := deployplan.Changes{}
				for _, field := range []string{"spark_conf", "custom_tags"} {
					value, err := structaccess.GetByString(remoteState, prefix+field)
					require.NoError(t, err)
					changes[prefix+field] = &deployplan.ChangeDesc{Action: deployplan.Update, Remote: value}
					if tt.dropped {
						changes[prefix+field] = &deployplan.ChangeDesc{Action: deployplan.Skip, Reason: deployplan.ReasonSetByPolicy, Remote: value}
					}
				}
				b := policyTestBundle(t, key, configRoot)
				client := mocks.NewMockWorkspaceClient(t)
				b.SetWorkpaceClient(client.WorkspaceClient)
				if tt.withPolicy {
					client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
						Return(&compute.Policy{Definition: `{"custom_tags.CostCenter":{"type":"fixed","value":"from-policy"}}`}, nil).Once()
				}

				entry := &deployplan.PlanEntry{RemoteState: remoteState, Changes: changes}
				filtered, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}})
				require.NoError(t, err)
				assert.Empty(t, skipped)
				if tt.dropped {
					assert.Empty(t, filtered)
					return
				}
				assert.Equal(t, configsync.Changes{key: {
					prefix + "spark_conf":  {Operation: configsync.OperationAdd, Value: sparkConf},
					prefix + "custom_tags": {Operation: configsync.OperationAdd, Value: map[string]any{"ResourceClass": "SingleNode"}},
				}}, filtered)
			})
		}
	}
}

// The backend stores an ML version the policy supplies without "-ml" and sets use_ml_runtime
// (https://github.com/databricks/cli/issues/9573). use_ml_runtime is dropped with that version
// and written with it, so the config never gets the version without its ML runtime.
func TestFilterClusterPolicyValuesSyncsUseMLRuntimeWithPolicyVersion(t *testing.T) {
	const resolved = "19.x-scala2.13"
	tests := []struct {
		name          string
		definition    string
		applyDefaults bool
		// remoteVersion is the stored spark_version, resolved when empty.
		remoteVersion string
		sparkVersion  string
		// want lists the fields written back.
		want []string
	}{
		{
			name:       "fixed ML version",
			definition: `{"spark_version":{"type":"fixed","value":"auto:latest-ml"}}`,
		},
		{
			// The resolved version is written back, as for any auto: default.
			name:          "ML default with apply flag",
			definition:    `{"spark_version":{"type":"unlimited","defaultValue":"auto:latest-ml"}}`,
			applyDefaults: true,
			want:          []string{"spark_version", "use_ml_runtime"},
		},
		{
			// Not what the backend stores, but the version equals the default, so it is dropped.
			name:          "ML default stored as is with apply flag",
			definition:    `{"spark_version":{"type":"unlimited","defaultValue":"auto:latest-ml"}}`,
			applyDefaults: true,
			remoteVersion: "auto:latest-ml",
		},
		{
			name:       "ML default without apply flag",
			definition: `{"spark_version":{"type":"unlimited","defaultValue":"auto:latest-ml"}}`,
			want:       []string{"spark_version", "use_ml_runtime"},
		},
		{
			name:       "version without ML",
			definition: `{"spark_version":{"type":"fixed","value":"auto:latest-lts"}}`,
			want:       []string{"use_ml_runtime"},
		},
		{
			name:         "version declared in the config",
			definition:   `{"spark_version":{"type":"fixed","value":"auto:latest-ml"}}`,
			sparkVersion: resolved,
			want:         []string{"use_ml_runtime"},
		},
	}
	for _, location := range []string{"task", "shared", "for_each"} {
		for _, tt := range tests {
			t.Run(location+"/"+tt.name, func(t *testing.T) {
				remoteVersion := tt.remoteVersion
				if remoteVersion == "" {
					remoteVersion = resolved
				}
				config := map[string]any{"policy_id": "policy", "apply_policy_default_values": tt.applyDefaults}
				if tt.sparkVersion != "" {
					config["spark_version"] = tt.sparkVersion
				}
				remote := map[string]any{"policy_id": "policy", "spark_version": remoteVersion, "use_ml_runtime": true}
				key, prefix, configRoot := policyClusterLocation(location, config)
				_, _, remoteRoot := policyClusterLocation(location, remote)
				changes := deployplan.Changes{prefix + "use_ml_runtime": {Action: deployplan.Skip, Reason: deployplan.ReasonSetByPolicy, Remote: true}}
				// A version the config declares is the stored one, so the plan has no change for it.
				if tt.sparkVersion == "" {
					changes[prefix+"spark_version"] = &deployplan.ChangeDesc{Action: deployplan.Skip, Reason: deployplan.ReasonSetByPolicy, Remote: remoteVersion}
				}
				b := policyTestBundle(t, key, configRoot)
				client := mocks.NewMockWorkspaceClient(t)
				b.SetWorkpaceClient(client.WorkspaceClient)
				client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
					Return(&compute.Policy{Definition: tt.definition}, nil).Once()
				entry := &deployplan.PlanEntry{RemoteState: typedPolicyResource(t, location, remoteRoot), Changes: changes}

				filtered, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}})
				require.NoError(t, err)
				assert.Empty(t, skipped)
				if len(tt.want) == 0 {
					assert.Empty(t, filtered)
					return
				}
				want := configsync.ResourceChanges{}
				for _, field := range tt.want {
					want[prefix+field] = &configsync.ConfigChangeDesc{Operation: configsync.OperationAdd, Value: remote[field]}
				}
				assert.Equal(t, configsync.Changes{key: want}, filtered)
			})
		}
	}
}

func TestFilterClusterPolicyValuesKeepsCompleteLogConfigurationWhenStorageChanges(t *testing.T) {
	key, prefix, config := policyClusterLocation("task", map[string]any{
		"policy_id": "policy", "apply_policy_default_values": true,
		"cluster_log_conf": map[string]any{"dbfs": map[string]any{"destination": "dbfs:/old-logs"}},
	})
	newDestination := map[string]any{"destination": "s3://logs", "region": "us-east-1"}
	_, _, remote := policyClusterLocation("task", map[string]any{
		"policy_id": "policy", "cluster_log_conf": map[string]any{"s3": newDestination},
	})
	remoteState := typedPolicyResource(t, "task", remote)
	path := prefix + "cluster_log_conf.s3"
	remoteValue, err := structaccess.GetByString(remoteState, path)
	require.NoError(t, err)
	entry := &deployplan.PlanEntry{
		RemoteState: remoteState,
		Changes: deployplan.Changes{
			path:                             {Action: deployplan.Update, Remote: remoteValue},
			prefix + "cluster_log_conf.dbfs": {Action: deployplan.Update, New: map[string]any{"destination": "dbfs:/old-logs"}},
		},
	}
	b := policyTestBundle(t, key, config)
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
		Return(&compute.Policy{Definition: `{"cluster_log_conf.type":{"type":"fixed","value":"S3"},"cluster_log_conf.path":{"type":"fixed","value":"s3://logs"},"cluster_log_conf.region":{"type":"unlimited","defaultValue":"us-west-2"}}`}, nil).Once()

	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	require.Contains(t, changes, key)
	require.Contains(t, changes[key], path)
	assert.Equal(t, newDestination, changes[key][path].Value)
	assert.Equal(t, configsync.OperationRemove, changes[key][prefix+"cluster_log_conf.dbfs"].Operation)
}

func TestFilterClusterPolicyValuesUsesEffectivePolicyFamilyDefinition(t *testing.T) {
	b := policyTestBundle(t, "resources.clusters.test", map[string]any{"policy_id": "family-policy"})
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	// GET supplies the merged definition; the bundle does not own this policy.
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "family-policy").Return(&compute.Policy{
		PolicyFamilyId:                  "job-cluster",
		PolicyFamilyDefinitionOverrides: `{"custom_tags.Environment":{"type":"fixed","value":"dev"}}`,
		Definition:                      `{"custom_tags.Inherited":{"type":"fixed","value":"family"},"custom_tags.Environment":{"type":"fixed","value":"dev"}}`,
	}, nil).Once()
	remoteTags := map[string]string{"Inherited": "family", "Environment": "dev", "Owner": "user"}
	entry := &deployplan.PlanEntry{
		RemoteState: &dresources.ClusterRemote{PolicyId: "family-policy", CustomTags: remoteTags},
		Changes: deployplan.Changes{
			"custom_tags": {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: remoteTags},
		},
	}
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.clusters.test": entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	require.Contains(t, changes, "resources.clusters.test")
	require.Contains(t, changes["resources.clusters.test"], "custom_tags")
	assert.Equal(t, map[string]any{"Owner": "user"}, changes["resources.clusters.test"]["custom_tags"].Value)
}

func TestFilterClusterPolicyValuesDropsPolicyAdditionBesideAuthoredField(t *testing.T) {
	b := policyTestBundle(t, "resources.clusters.test", map[string]any{
		"policy_id": "policy", "autoscale": map[string]any{"max_workers": int64(4)},
	})
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
		Return(&compute.Policy{Definition: `{"autoscale.min_workers":{"type":"fixed","value":1}}`}, nil).Once()
	entry := &deployplan.PlanEntry{
		RemoteState: &dresources.ClusterRemote{PolicyId: "policy", Autoscale: &compute.AutoScale{MinWorkers: 1, MaxWorkers: 8}},
		Changes: deployplan.Changes{
			"autoscale.max_workers": {Action: deployplan.Update, Old: 4, New: 4, Remote: 8},
			"autoscale.min_workers": {Action: deployplan.Skip, Reason: deployplan.ReasonRemoteAddition, Remote: 1},
		},
	}
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.clusters.test": entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	require.Contains(t, changes, "resources.clusters.test")
	assert.Equal(t, configsync.ResourceChanges{
		"autoscale.max_workers": {Operation: configsync.OperationReplace, Value: int64(8)},
	}, changes["resources.clusters.test"])
}

func TestFilterClusterPolicyValuesDropsReplacementLeftWithAuthoredValue(t *testing.T) {
	b := policyTestBundle(t, "resources.clusters.test", map[string]any{
		"policy_id": "policy", "custom_tags": map[string]any{"Owner": "user"},
	})
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
		Return(&compute.Policy{Definition: `{"custom_tags.Environment":{"type":"fixed","value":"dev"}}`}, nil).Once()
	remoteTags := map[string]string{"Environment": "dev", "Owner": "user"}
	entry := &deployplan.PlanEntry{
		RemoteState: &dresources.ClusterRemote{PolicyId: "policy", CustomTags: remoteTags},
		Changes:     deployplan.Changes{"custom_tags": {Action: deployplan.Update, New: map[string]string{"Owner": "user"}, Remote: remoteTags}},
	}
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.clusters.test": entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	assert.Empty(t, changes)
}

func TestFilterClusterPolicyValuesKeepsPolicyValuesInsidePositionalArray(t *testing.T) {
	b := policyTestBundle(t, "resources.clusters.test", map[string]any{
		"policy_id": "policy", "init_scripts": []any{map[string]any{"workspace": map[string]any{"destination": "/Workspace/init.sh"}}},
	})
	volumeScript := &compute.VolumesStorageInfo{Destination: "/Volumes/c/s/v/init.sh"}
	entry := &deployplan.PlanEntry{
		RemoteState: &dresources.ClusterRemote{PolicyId: "policy", InitScripts: []compute.InitScriptInfo{{Volumes: volumeScript}}},
		Changes:     deployplan.Changes{"init_scripts[0].volumes": {Action: deployplan.Update, Remote: volumeScript}},
	}
	// Array positions must be preserved regardless of whether the value matches a policy.
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.clusters.test": entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	require.Contains(t, changes, "resources.clusters.test")
	require.Contains(t, changes["resources.clusters.test"], "init_scripts[0].volumes")
	assert.Equal(t, map[string]any{"destination": "/Volumes/c/s/v/init.sh"}, changes["resources.clusters.test"]["init_scripts[0].volumes"].Value)
}

func TestFilterClusterPolicyValuesDropsPolicyOnlyObjectAtChangeRoot(t *testing.T) {
	b := policyTestBundle(t, "resources.clusters.test", map[string]any{"policy_id": "policy"})
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	client.GetMockClusterPoliciesAPI().EXPECT().GetByPolicyId(mock.Anything, "policy").
		Return(&compute.Policy{Definition: `{"workload_type.clients.notebooks":{"type":"fixed","value":false}}`}, nil).Once()
	remote := typedPolicyResource(t, "standalone", map[string]any{
		"policy_id": "policy", "workload_type": map[string]any{"clients": map[string]any{"notebooks": false}},
	})
	clients, err := structaccess.GetByString(remote, "workload_type.clients")
	require.NoError(t, err)
	entry := &deployplan.PlanEntry{
		RemoteState: remote,
		Changes:     deployplan.Changes{"workload_type.clients": {Action: deployplan.Update, Remote: clients}},
	}
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{"resources.clusters.test": entry}})
	require.NoError(t, err)
	assert.Empty(t, skipped)
	assert.Empty(t, changes)
}

func TestFilterClusterPolicyValuesRejectsInvalidAuthoredPath(t *testing.T) {
	key := "resources.clusters.test"
	b := policyTestBundle(t, key, map[string]any{"policy_id": "policy"})
	client := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(client.WorkspaceClient)
	entry := &deployplan.PlanEntry{
		RemoteState: &dresources.ClusterRemote{PolicyId: "policy"},
		Changes: deployplan.Changes{
			"unrecognized_field": {Action: deployplan.Update, Remote: "value"},
		},
	}
	changes, skipped, err := filterPolicyTestChanges(t, b, &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{key: entry}})
	require.ErrorContains(t, err, "reading authored field unrecognized_field")
	assert.Nil(t, changes)
	assert.Nil(t, skipped)
}

func policyClusterLocation(location string, cluster map[string]any) (resourceKey, pathPrefix string, root map[string]any) {
	switch location {
	case "task":
		return "resources.jobs.test", "tasks[task_key='main'].new_cluster.", map[string]any{
			"tasks": []any{map[string]any{"task_key": "main", "new_cluster": cluster}},
		}
	case "shared":
		return "resources.jobs.test", "job_clusters[job_cluster_key='main'].new_cluster.", map[string]any{
			"job_clusters": []any{map[string]any{"job_cluster_key": "main", "new_cluster": cluster}},
		}
	case "for_each":
		return "resources.jobs.test", "tasks[task_key='each'].for_each_task.task.new_cluster.", map[string]any{
			"tasks": []any{map[string]any{"task_key": "each", "for_each_task": map[string]any{
				"task": map[string]any{"task_key": "main", "new_cluster": cluster},
			}}},
		}
	default:
		return "resources.clusters.test", "", cluster
	}
}

func typedPolicyResource(t *testing.T, location string, value map[string]any) any {
	t.Helper()
	var resource any = &dresources.JobRemote{}
	if location == "standalone" {
		resource = &dresources.ClusterRemote{}
	}
	data, err := json.Marshal(value)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, resource))
	return resource
}

func policyTestBundle(t *testing.T, resourceKey string, config map[string]any) *bundle.Bundle {
	t.Helper()
	parts := strings.Split(resourceKey, ".")
	data, err := json.Marshal(map[string]any{"resources": map[string]any{
		parts[1]: map[string]any{parts[2]: config},
	}})
	require.NoError(t, err)
	value, err := jsonloader.LoadJSON(data, "test config")
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(_ dyn.Value) (dyn.Value, error) {
		return value, nil
	}))
	return b
}

func filterPolicyTestChanges(t *testing.T, b *bundle.Bundle, plan *deployplan.Plan) (configsync.Changes, []configsync.SkippedChange, error) {
	t.Helper()
	changes, _, err := configsync.ExtractChanges(t.Context(), b, plan)
	require.NoError(t, err)
	inputs := []any{plan, changes}
	for _, entry := range plan.Plan {
		// RemoteState is excluded from the plan's JSON representation.
		inputs = append(inputs, entry.RemoteState)
	}
	before, err := json.Marshal(inputs)
	require.NoError(t, err)
	policies := clusterpolicy.NewLoader(b.WorkspaceClient(t.Context()).ClusterPolicies)
	filtered, skipped, filterErr := configsync.FilterClusterPolicyValues(t.Context(), b, plan, policies, changes)
	after, err := json.Marshal(inputs)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "policy filtering must not mutate the plan or input changes")
	return filtered, skipped, filterErr
}

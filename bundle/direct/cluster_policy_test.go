package direct

import (
	"cmp"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const testPolicyDefinition = `{
	"custom_tags.CostCenter": {"type": "fixed", "value": "from-policy"},
	"custom_tags.Team": {"type": "unlimited", "defaultValue": "data", "isOptional": true},
	"spark_version": {"type": "fixed", "value": "15.4.x-scala2.12"},
	"autotermination_minutes": {"type": "range", "maxValue": 60, "defaultValue": 30},
	"data_security_mode": {"type": "allowlist", "values": ["SINGLE_USER"], "defaultValue": "SINGLE_USER"},
	"init_scripts.*.volumes.destination": {"type": "fixed", "value": "/Volumes/c/s/v/init.sh"}
}`

func TestRemoteAdditionCheckedAgainstPolicy(t *testing.T) {
	tests := []struct {
		name          string
		field         string
		remote        any
		applyDefaults bool
		definition    string
		action        deployplan.ActionType
		reason        string
		details       string
	}{
		{
			name:    "fixed scalar",
			field:   "spark_version",
			remote:  "15.4.x-scala2.12",
			action:  deployplan.Skip,
			reason:  deployplan.ReasonSetByPolicy,
			details: "policy fixed id=p1",
		},
		{
			name:    "map with only a fixed key",
			field:   "custom_tags",
			remote:  map[string]string{"CostCenter": "from-policy"},
			action:  deployplan.Skip,
			reason:  deployplan.ReasonSetByPolicy,
			details: "policy fixed id=p1",
		},
		{
			name:   "map with a key the policy does not supply",
			field:  "custom_tags",
			remote: map[string]string{"CostCenter": "from-policy", "Owner": "someone"},
			action: deployplan.Update,
		},
		{
			// A policy element removed after the value was applied leaves the value behind.
			name:   "key no element supplies",
			field:  "spark_env_vars['PIP_INDEX_URL']",
			remote: "https://pypi.example.test/simple",
			action: deployplan.Update,
		},
		{
			name:          "integer default with apply_policy_default_values",
			field:         "autotermination_minutes",
			remote:        30,
			applyDefaults: true,
			action:        deployplan.Skip,
			reason:        deployplan.ReasonSetByPolicy,
			details:       "policy default id=p1",
		},
		{
			name:          "enum default with apply_policy_default_values",
			field:         "data_security_mode",
			remote:        compute.DataSecurityModeSingleUser,
			applyDefaults: true,
			action:        deployplan.Skip,
			reason:        deployplan.ReasonSetByPolicy,
			details:       "policy default id=p1",
		},
		{
			name:          "value other than the default",
			field:         "autotermination_minutes",
			remote:        45,
			applyDefaults: true,
			action:        deployplan.Update,
		},
		{
			name:          "map with a fixed key and a default key",
			field:         "custom_tags",
			remote:        map[string]string{"CostCenter": "from-policy", "Team": "data"},
			applyDefaults: true,
			action:        deployplan.Skip,
			reason:        deployplan.ReasonSetByPolicy,
			details:       "policy id=p1",
		},
		{
			// The backend adds ResourceClass to single-node clusters (backend_defaults).
			name:    "map with a fixed key and a backend default",
			field:   "custom_tags",
			remote:  map[string]string{"CostCenter": "from-policy", "ResourceClass": "SingleNode"},
			action:  deployplan.Skip,
			reason:  deployplan.ReasonSetByPolicy,
			details: "policy id=p1",
		},
		{
			name:    "array element under a wildcard rule",
			field:   "init_scripts",
			remote:  []compute.InitScriptInfo{{Volumes: &compute.VolumesStorageInfo{Destination: "/Volumes/c/s/v/init.sh"}}},
			action:  deployplan.Skip,
			reason:  deployplan.ReasonSetByPolicy,
			details: "policy fixed id=p1",
		},
		{
			name:   "array element the policy does not supply",
			field:  "init_scripts",
			remote: []compute.InitScriptInfo{{Workspace: &compute.WorkspaceStorageInfo{Destination: "/Users/someone/init.sh"}}},
			action: deployplan.Update,
		},
		{
			// The backend stores the version auto:latest-lts resolves to.
			name:          "version resolved from an auto: default",
			field:         "spark_version",
			remote:        "18.x-scala2.13",
			definition:    `{"spark_version": {"type": "unlimited", "defaultValue": "auto:latest-lts"}}`,
			applyDefaults: true,
			action:        deployplan.Skip,
			reason:        deployplan.ReasonSetByPolicy,
			details:       "policy default id=p1",
		},
		{
			// Only spark_version resolves: other fields under the same policy still drift.
			name:          "other field under an auto: default",
			field:         "custom_tags",
			remote:        map[string]string{"Owner": "someone"},
			definition:    `{"spark_version": {"type": "unlimited", "defaultValue": "auto:latest-lts"}}`,
			applyDefaults: true,
			action:        deployplan.Update,
		},
		{
			name:          "version other than a literal default",
			field:         "spark_version",
			remote:        "18.x-scala2.13",
			definition:    `{"spark_version": {"type": "unlimited", "defaultValue": "15.4.x-scala2.12"}}`,
			applyDefaults: true,
			action:        deployplan.Update,
		},
		{
			name:       "version resolved from a fixed auto: element",
			field:      "spark_version",
			remote:     "18.x-scala2.13",
			definition: `{"spark_version": {"type": "fixed", "value": "auto:latest-lts"}}`,
			action:     deployplan.Skip,
			reason:     deployplan.ReasonSetByPolicy,
			details:    "policy fixed id=p1",
		},
		{
			// The policy's libraries are not part of its definition.
			name:   "library",
			field:  "libraries[whl='/Workspace/policy/lib.whl']",
			remote: compute.Library{Whl: "/Workspace/policy/lib.whl"},
			action: deployplan.Skip,
			reason: deployplan.ReasonRemoteAddition,
		},
		{
			// Without apply_policy_default_values the backend does not apply defaults.
			name:   "default without apply_policy_default_values",
			field:  "autotermination_minutes",
			remote: 30,
			action: deployplan.Update,
		},
	}

	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
			definition := cmp.Or(tt.definition, testPolicyDefinition)
			api.EXPECT().GetByPolicyId(mock.Anything, "p1").Return(&compute.Policy{Definition: definition}, nil).Maybe()

			newState := &dresources.ClusterState{PolicyId: "p1", ApplyPolicyDefaultValues: tt.applyDefaults}
			changes := deployplan.Changes{tt.field: &deployplan.ChangeDesc{Remote: tt.remote}}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), true, nil), changes, newState, nil, nil))
			assert.Equal(t, tt.action, changes[tt.field].Action)
			assert.Equal(t, tt.reason, changes[tt.field].Reason)
			assert.Equal(t, tt.details, changes[tt.field].ReasonDetails)
		})
	}
}

// A job cluster's fields are checked by their path relative to the cluster spec.
func TestRemoteAdditionCheckedAgainstPolicyInJobCluster(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	api.EXPECT().GetByPolicyId(mock.Anything, "p1").Return(&compute.Policy{Definition: testPolicyDefinition}, nil).Once()

	newState := &jobs.JobSettings{JobClusters: []jobs.JobCluster{{
		JobClusterKey: "c",
		NewCluster:    &compute.ClusterSpec{PolicyId: "p1"},
	}}}
	const fixed = "job_clusters[job_cluster_key='c'].new_cluster.spark_version"
	const leftOver = "job_clusters[job_cluster_key='c'].new_cluster.spark_env_vars['PIP_INDEX_URL']"
	changes := deployplan.Changes{
		fixed:    &deployplan.ChangeDesc{Remote: "15.4.x-scala2.12"},
		leftOver: &deployplan.ChangeDesc{Remote: "https://pypi.example.test/simple"},
	}
	require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), true, nil), changes, newState, nil, nil))
	assert.Equal(t, deployplan.ReasonSetByPolicy, changes[fixed].Reason)
	assert.Equal(t, deployplan.Update, changes[leftOver].Action)
}

// The Jobs API adds the single-node settings to a cluster spec with a policy at every location
// a job holds one (https://github.com/databricks/cli/issues/9573). The profile and ResourceClass
// keys are pinned to the values it adds, so another value there is still drift. A spec without
// a policy reads back as authored, so there the same keys are an out-of-band edit.
func TestSingleNodeSettingsInJobClusterSpecs(t *testing.T) {
	tests := []struct {
		name     string
		policyID string
		field    string
		remote   any
		action   deployplan.ActionType
		reason   string
	}{
		{
			name:     "spark_conf with only single-node keys",
			policyID: "p1",
			field:    "spark_conf",
			remote:   map[string]string{"spark.databricks.cluster.profile": "singleNode", "spark.master": "local[*, 4]"},
			action:   deployplan.Skip,
			reason:   deployplan.ReasonSetByPolicy,
		},
		{
			name:     "spark.master key, as when spark_conf declares other keys",
			policyID: "p1",
			field:    "spark_conf['spark.master']",
			remote:   "local[*, 4]",
			action:   deployplan.Skip,
			reason:   deployplan.ReasonSetByPolicy,
		},
		{
			name:     "custom_tags with a policy tag and the single-node tag",
			policyID: "p1",
			field:    "custom_tags",
			remote:   map[string]string{"CostCenter": "from-policy", "ResourceClass": "SingleNode"},
			action:   deployplan.Skip,
			reason:   deployplan.ReasonSetByPolicy,
		},
		{
			name:     "profile other than singleNode",
			policyID: "p1",
			field:    "spark_conf['spark.databricks.cluster.profile']",
			remote:   "serverless",
			action:   deployplan.Update,
		},
		{
			name:     "ResourceClass other than SingleNode",
			policyID: "p1",
			field:    "custom_tags['ResourceClass']",
			remote:   "Other",
			action:   deployplan.Update,
		},
		{
			name:   "spark_conf with only single-node keys without a policy",
			field:  "spark_conf",
			remote: map[string]string{"spark.databricks.cluster.profile": "singleNode", "spark.master": "local[*, 4]"},
			action: deployplan.Update,
		},
		{
			name:   "spark.master without a policy",
			field:  "spark_conf['spark.master']",
			remote: "local[*, 4]",
			action: deployplan.Update,
		},
		{
			name:   "ResourceClass SingleNode without a policy",
			field:  "custom_tags",
			remote: map[string]string{"ResourceClass": "SingleNode"},
			action: deployplan.Update,
		},
	}

	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	locations := map[string]string{
		"job cluster":   "job_clusters[job_cluster_key='c'].new_cluster.",
		"task cluster":  "tasks[task_key='t'].new_cluster.",
		"for_each task": "tasks[task_key='f'].for_each_task.task.new_cluster.",
	}
	for _, tt := range tests {
		spec := &compute.ClusterSpec{PolicyId: tt.policyID}
		newState := &jobs.JobSettings{
			JobClusters: []jobs.JobCluster{{JobClusterKey: "c", NewCluster: spec}},
			Tasks: []jobs.Task{
				{TaskKey: "t", NewCluster: spec},
				{TaskKey: "f", ForEachTask: &jobs.ForEachTask{Task: jobs.Task{TaskKey: "inner", NewCluster: spec}}},
			},
		}
		for location, prefix := range locations {
			t.Run(tt.name+"/"+location, func(t *testing.T) {
				api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
				api.EXPECT().GetByPolicyId(mock.Anything, "p1").Return(&compute.Policy{Definition: testPolicyDefinition}, nil).Maybe()

				field := prefix + tt.field
				changes := deployplan.Changes{field: &deployplan.ChangeDesc{Remote: tt.remote}}
				require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), true, nil), changes, newState, nil, nil))
				assert.Equal(t, tt.action, changes[field].Action)
				assert.Equal(t, tt.reason, changes[field].Reason)
			})
		}
	}
}

// When the policy cannot be read, remote-only values stay skipped as before and the failure
// is reported once per policy, not once per field.
func TestRemoteAdditionWhenPolicyCannotBeRead(t *testing.T) {
	ctx := logdiag.InitContext(t.Context())
	logdiag.SetCollect(ctx, true)
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	api.EXPECT().GetByPolicyId(mock.Anything, "p1").Return(nil, apierr.ErrPermissionDenied).Once()

	newState := &dresources.ClusterState{PolicyId: "p1"}
	changes := deployplan.Changes{
		"spark_version":                   &deployplan.ChangeDesc{Remote: "15.4.x-scala2.12"},
		"spark_env_vars['PIP_INDEX_URL']": &deployplan.ChangeDesc{Remote: "https://pypi.example.test/simple"},
	}
	require.NoError(t, addPerFieldActions(ctx, adapter, newClusterPolicies(clusterpolicy.NewLoader(api), true, nil), changes, newState, nil, nil))
	for field, change := range changes {
		assert.Equal(t, deployplan.Skip, change.Action, field)
		assert.Equal(t, deployplan.ReasonRemoteAddition, change.Reason, field)
	}
	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "cluster policy p1")
}

// A job pointed at a policy this deploy creates still holds the reference: it is not read.
func TestRemoteAdditionWithUnresolvedPolicyReference(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()

	newState := &dresources.ClusterState{PolicyId: "${resources.cluster_policies.p.id}"}
	changes := deployplan.Changes{"spark_version": &deployplan.ChangeDesc{Remote: "15.4.x-scala2.12"}}
	require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), true, nil), changes, newState, nil, nil))
	assert.Equal(t, deployplan.Skip, changes["spark_version"].Action)
	assert.Equal(t, deployplan.ReasonRemoteAddition, changes["spark_version"].Reason)
}

// A policy the bundle manages is named by its resource key.
func TestPolicyReasonDetailsNamesBundlePolicy(t *testing.T) {
	keys := clusterPolicyKeys(map[string]dstate.ResourceEntry{
		"resources.cluster_policies.my_policy": {ID: "p1"},
		"resources.jobs.my_job":                {ID: "p1"},
	})
	policies := newClusterPolicies(nil, false, keys)
	assert.Equal(t, "policy fixed key=my_policy id=p1", policies.policyReasonDetails("fixed", "p1"))
	assert.Equal(t, "policy fixed id=p2", policies.policyReasonDetails("fixed", "p2"))
}

// Two keys bound to one policy would name either at random; the ID gets no key instead.
func TestClusterPolicyKeysLeavesOutSharedIDs(t *testing.T) {
	keys := clusterPolicyKeys(map[string]dstate.ResourceEntry{
		"resources.cluster_policies.a": {ID: "shared"},
		"resources.cluster_policies.b": {ID: "shared"},
		"resources.cluster_policies.c": {ID: "own"},
	})
	assert.Equal(t, map[string]string{"own": "resources.cluster_policies.c"}, keys)
}

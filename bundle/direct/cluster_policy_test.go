package direct

import (
	"cmp"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/clusterpolicy"
	"github.com/databricks/cli/libs/dagrun"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/structs/structvar"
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
		// singleNode: the cluster reads back with is_single_node.
		singleNode bool
		definition string
		action     deployplan.ActionType
		reason     string
		details    string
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
			name:       "map with a fixed key and a backend default",
			field:      "custom_tags",
			remote:     map[string]string{"CostCenter": "from-policy", "ResourceClass": "SingleNode"},
			singleNode: true,
			action:     deployplan.Skip,
			reason:     deployplan.ReasonSetByPolicy,
			details:    "policy id=p1",
		},
		{
			// On a cluster that is not single node, ResourceClass is the user's.
			name:   "map with a fixed key and a single-node tag on a cluster that is not single node",
			field:  "custom_tags",
			remote: map[string]string{"CostCenter": "from-policy", "ResourceClass": "SingleNode"},
			action: deployplan.Update,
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
			remoteState := &dresources.ClusterRemote{IsSingleNode: tt.singleNode}
			changes := deployplan.Changes{tt.field: &deployplan.ChangeDesc{Remote: tt.remote}}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), noPlannedPolicies, true, nil, allInBundle), changes, newState, remoteState, nil))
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
	require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), noPlannedPolicies, true, nil, allInBundle), changes, newState, nil, nil))
	assert.Equal(t, deployplan.ReasonSetByPolicy, changes[fixed].Reason)
	assert.Equal(t, deployplan.Update, changes[leftOver].Action)
}

// The Jobs API adds the single-node settings to a cluster spec with a policy and is_single_node
// at every location a job holds one (https://github.com/databricks/cli/issues/9573). The profile
// and ResourceClass keys are pinned to the values it adds, so another value there is still drift.
// A spec without a policy or without is_single_node reads back as authored, so there the same
// keys are an out-of-band edit.
func TestSingleNodeSettingsInJobClusterSpecs(t *testing.T) {
	tests := []struct {
		name     string
		policyID string
		// singleNode: the remote spec reads back with is_single_node.
		singleNode bool
		field      string
		remote     any
		action     deployplan.ActionType
		reason     string
	}{
		{
			name:       "spark_conf with only single-node keys",
			policyID:   "p1",
			singleNode: true,
			field:      "spark_conf",
			remote:     map[string]string{"spark.databricks.cluster.profile": "singleNode", "spark.master": "local[*, 4]"},
			action:     deployplan.Skip,
			reason:     deployplan.ReasonSetByPolicy,
		},
		{
			name:       "spark.master key, as when spark_conf declares other keys",
			policyID:   "p1",
			singleNode: true,
			field:      "spark_conf['spark.master']",
			remote:     "local[*, 4]",
			action:     deployplan.Skip,
			reason:     deployplan.ReasonSetByPolicy,
		},
		{
			name:       "custom_tags with a policy tag and the single-node tag",
			policyID:   "p1",
			singleNode: true,
			field:      "custom_tags",
			remote:     map[string]string{"CostCenter": "from-policy", "ResourceClass": "SingleNode"},
			action:     deployplan.Skip,
			reason:     deployplan.ReasonSetByPolicy,
		},
		{
			// Single-node settings set out of band on a spec that is not single node, such as
			// a legacy single-node cluster: the backend did not add them.
			name:     "spark_conf with only single-node keys on a spec that is not single node",
			policyID: "p1",
			field:    "spark_conf",
			remote:   map[string]string{"spark.databricks.cluster.profile": "singleNode", "spark.master": "local[*]"},
			action:   deployplan.Update,
		},
		{
			name:     "spark.master on a spec that is not single node",
			policyID: "p1",
			field:    "spark_conf['spark.master']",
			remote:   "local[*]",
			action:   deployplan.Update,
		},
		{
			name:     "ResourceClass SingleNode on a spec that is not single node",
			policyID: "p1",
			field:    "custom_tags",
			remote:   map[string]string{"ResourceClass": "SingleNode"},
			action:   deployplan.Update,
		},
		{
			name:       "profile other than singleNode",
			policyID:   "p1",
			singleNode: true,
			field:      "spark_conf['spark.databricks.cluster.profile']",
			remote:     "serverless",
			action:     deployplan.Update,
		},
		{
			name:       "ResourceClass other than SingleNode",
			policyID:   "p1",
			singleNode: true,
			field:      "custom_tags['ResourceClass']",
			remote:     "Other",
			action:     deployplan.Update,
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
	settings := func(spec *compute.ClusterSpec) jobs.JobSettings {
		return jobs.JobSettings{
			JobClusters: []jobs.JobCluster{{JobClusterKey: "c", NewCluster: spec}},
			Tasks: []jobs.Task{
				{TaskKey: "t", NewCluster: spec},
				{TaskKey: "f", ForEachTask: &jobs.ForEachTask{Task: jobs.Task{TaskKey: "inner", NewCluster: spec}}},
			},
		}
	}
	for _, tt := range tests {
		newState := settings(&compute.ClusterSpec{PolicyId: tt.policyID})
		remoteState := &dresources.JobRemote{JobSettings: settings(&compute.ClusterSpec{PolicyId: tt.policyID, IsSingleNode: tt.singleNode})}
		for location, prefix := range locations {
			t.Run(tt.name+"/"+location, func(t *testing.T) {
				api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
				api.EXPECT().GetByPolicyId(mock.Anything, "p1").Return(&compute.Policy{Definition: testPolicyDefinition}, nil).Maybe()

				field := prefix + tt.field
				changes := deployplan.Changes{field: &deployplan.ChangeDesc{Remote: tt.remote}}
				require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), noPlannedPolicies, true, nil, allInBundle), changes, &newState, remoteState, nil))
				assert.Equal(t, tt.action, changes[field].Action)
				assert.Equal(t, tt.reason, changes[field].Reason)
			})
		}
	}
}

// The backend adds the single-node settings to a single-node spec under any policy, so a
// bundle policy skips them whatever this deploy leaves it with, even a definition the backend
// computes. A policy tag next to them is still checked against that definition.
func TestSingleNodeSettingsUnderBundlePolicy(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	// Strict: a bundle policy is not read.
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	keys := map[string]string{"p1": "resources.cluster_policies.my_policy"}
	sparkConf := "job_clusters[job_cluster_key='c'].new_cluster.spark_conf"
	customTags := "job_clusters[job_cluster_key='c'].new_cluster.custom_tags"

	for _, tt := range []struct {
		name       string
		policyID   string
		known      bool
		details    string
		tagsAction deployplan.ActionType
	}{
		{
			name:       "planned definition",
			policyID:   "p1",
			known:      true,
			details:    "policy key=my_policy id=p1",
			tagsAction: deployplan.Skip,
		},
		{
			name:       "policy this deploy creates",
			policyID:   "${resources.cluster_policies.my_policy.id}",
			known:      true,
			details:    "policy key=my_policy",
			tagsAction: deployplan.Skip,
		},
		{
			// A changed policy based on a policy family: the backend computes its definition.
			name:       "definition unknown",
			policyID:   "p1",
			details:    "policy key=my_policy id=p1",
			tagsAction: deployplan.Update,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			planned := func(key string) (string, string, bool) {
				assert.Equal(t, "resources.cluster_policies.my_policy", key)
				if !tt.known {
					return "", "", false
				}
				return testPolicyDefinition, "", true
			}
			newState := &jobs.JobSettings{JobClusters: []jobs.JobCluster{{JobClusterKey: "c", NewCluster: &compute.ClusterSpec{PolicyId: tt.policyID}}}}
			changes := deployplan.Changes{
				sparkConf:  &deployplan.ChangeDesc{Remote: map[string]string{"spark.databricks.cluster.profile": "singleNode", "spark.master": "local[*, 4]"}},
				customTags: &deployplan.ChangeDesc{Remote: map[string]string{"CostCenter": "from-policy", "ResourceClass": "SingleNode"}},
			}
			// The policy fixes is_single_node, so the spec reads back with it.
			remoteState := &dresources.JobRemote{JobClusters: []jobs.JobCluster{{JobClusterKey: "c", NewCluster: &compute.ClusterSpec{PolicyId: "p1", IsSingleNode: true}}}}
			policies := newClusterPolicies(clusterpolicy.NewLoader(api), planned, true, keys, allInBundle)
			require.NoError(t, addPerFieldActions(t.Context(), adapter, policies, changes, newState, remoteState, nil))
			assert.Equal(t, deployplan.Skip, changes[sparkConf].Action)
			assert.Equal(t, deployplan.ReasonSetByPolicy, changes[sparkConf].Reason)
			assert.Equal(t, tt.details, changes[sparkConf].ReasonDetails)
			assert.Equal(t, tt.tagsAction, changes[customTags].Action)
		})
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
	require.NoError(t, addPerFieldActions(ctx, adapter, newClusterPolicies(clusterpolicy.NewLoader(api), noPlannedPolicies, true, nil, allInBundle), changes, newState, nil, nil))
	for field, change := range changes {
		assert.Equal(t, deployplan.Skip, change.Action, field)
		assert.Equal(t, deployplan.ReasonRemoteAddition, change.Reason, field)
	}
	diags := logdiag.FlushCollected(ctx)
	require.Len(t, diags, 1)
	assert.Contains(t, diags[0].Summary, "cluster policy p1")
}

// A job pointed at a policy this deploy creates still holds the reference. The policy is the
// bundle's, so the value is checked against its planned definition and nothing is read.
func TestRemoteAdditionWithUnresolvedPolicyReference(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	planned := func(key string) (string, string, bool) {
		assert.Equal(t, "resources.cluster_policies.p", key)
		return `{"spark_version": {"type": "fixed", "value": "15.4.x-scala2.12"}}`, "", true
	}

	newState := &dresources.ClusterState{PolicyId: "${resources.cluster_policies.p.id}"}
	changes := deployplan.Changes{"spark_version": &deployplan.ChangeDesc{Remote: "15.4.x-scala2.12"}}
	require.NoError(t, addPerFieldActions(t.Context(), adapter, newClusterPolicies(clusterpolicy.NewLoader(api), planned, true, nil, allInBundle), changes, newState, nil, nil))
	assert.Equal(t, deployplan.Skip, changes["spark_version"].Action)
	assert.Equal(t, deployplan.ReasonSetByPolicy, changes["spark_version"].Reason)
	assert.Equal(t, "policy fixed key=p", changes["spark_version"].ReasonDetails)
}

// noPlannedPolicies is the planned-definition source of a bundle without cluster policies.
func noPlannedPolicies(string) (string, string, bool) { return "", "", false }

// allInBundle keeps every policy in the state in the bundle.
func allInBundle(string) bool { return true }

func TestPolicyReasonDetails(t *testing.T) {
	assert.Equal(t, "policy fixed key=my_policy id=p1", policyReasonDetails("fixed", "resources.cluster_policies.my_policy", "p1"))
	assert.Equal(t, "policy fixed id=p2", policyReasonDetails("fixed", "", "p2"))
	// A policy this deploy creates has no ID yet.
	assert.Equal(t, "policy default key=new", policyReasonDetails("default", "resources.cluster_policies.new", "${resources.cluster_policies.new.id}"))
}

func TestClusterPolicyBundleKey(t *testing.T) {
	keys := clusterPolicyKeys(map[string]dstate.ResourceEntry{
		"resources.cluster_policies.my_policy": {ID: "p1"},
		"resources.jobs.my_job":                {ID: "p2"},
	}, allInBundle)
	policies := newClusterPolicies(nil, noPlannedPolicies, false, keys, func(key string) bool {
		return key != "resources.cluster_policies.removed"
	})
	for policyID, want := range map[string]string{
		"p1":                                   "resources.cluster_policies.my_policy",
		"${resources.cluster_policies.new.id}": "resources.cluster_policies.new",
		"${resources.cluster_policies.new.policy_id}": "resources.cluster_policies.new",
		// A reference left to a policy removed from the config names no bundle policy.
		"${resources.cluster_policies.removed.id}": "",
		"p2":                                     "",
		"external":                               "",
		"${resources.jobs.my_job.id}":            "",
		"${resources.cluster_policies.new.name}": "",
	} {
		key, ok := policies.bundleKey(policyID)
		assert.Equal(t, want != "", ok, policyID)
		assert.Equal(t, want, key, policyID)
	}
}

// A policy the bundle manages is checked against the definition the plan gives it, without
// reading it: the strict mock fails on any GET.
func TestRemoteAdditionCheckedAgainstPlannedDefinition(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	keys := map[string]string{"p1": "resources.cluster_policies.my_policy"}

	for _, tt := range []struct {
		name    string
		planned string
		current string
		known   bool
		action  deployplan.ActionType
		details string
	}{
		{
			name:    "element still in the planned definition",
			planned: `{"spark_env_vars.PIP_INDEX_URL": {"type": "fixed", "value": "https://pypi.example.test/simple"}}`,
			known:   true,
			action:  deployplan.Skip,
			details: "policy fixed key=my_policy id=p1",
		},
		{
			// The deploy that removes the element also clears its leftover value.
			name:    "element removed by this deploy",
			planned: `{"spark_version": {"type": "fixed", "value": "15.4.x-scala2.12"}}`,
			known:   true,
			action:  deployplan.Update,
		},
		{
			// A changed policy based on a policy family: the backend computes its definition.
			name:   "definition unknown",
			action: deployplan.Update,
		},
		{
			// Changing the policy does not rewrite the job's old value.
			name:    "fixed element added by this deploy",
			planned: `{"spark_env_vars.PIP_INDEX_URL": {"type": "fixed", "value": "https://new.example.test/simple"}}`,
			current: `{}`,
			known:   true,
			action:  deployplan.Update,
		},
		{
			name:    "fixed element changed by this deploy, value already new",
			planned: `{"spark_env_vars.PIP_INDEX_URL": {"type": "fixed", "value": "https://pypi.example.test/simple"}}`,
			current: `{"spark_env_vars.PIP_INDEX_URL": {"type": "fixed", "value": "https://old.example.test/simple"}}`,
			known:   true,
			action:  deployplan.Skip,
			details: "policy fixed key=my_policy id=p1",
		},
		{
			// A failed job update or a deploy of the policy alone leaves the old value
			// after the policy changed: later plans still report it.
			name:    "unchanged fixed element with another value",
			planned: `{"spark_env_vars.PIP_INDEX_URL": {"type": "fixed", "value": "https://other.example.test/simple"}}`,
			current: `{"spark_env_vars.PIP_INDEX_URL": {"type": "fixed", "value": "https://other.example.test/simple"}}`,
			known:   true,
			action:  deployplan.Update,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			planned := func(key string) (string, string, bool) {
				assert.Equal(t, "resources.cluster_policies.my_policy", key)
				return tt.planned, tt.current, tt.known
			}
			policies := newClusterPolicies(clusterpolicy.NewLoader(api), planned, true, keys, allInBundle)
			field := "spark_env_vars['PIP_INDEX_URL']"
			changes := deployplan.Changes{field: &deployplan.ChangeDesc{Remote: "https://pypi.example.test/simple"}}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, policies, changes, &dresources.ClusterState{PolicyId: "p1"}, nil, nil))
			assert.Equal(t, tt.action == deployplan.Skip, changes[field].Reason == deployplan.ReasonSetByPolicy)
			assert.Equal(t, tt.action, changes[field].Action)
			assert.Equal(t, tt.details, changes[field].ReasonDetails)
		})
	}
}

func TestClusterPolicyIDs(t *testing.T) {
	jobsConfig := dresources.GetResourceConfig("jobs")
	settings := &jobs.JobSettings{
		JobClusters: []jobs.JobCluster{
			{JobClusterKey: "a", NewCluster: &compute.ClusterSpec{PolicyId: "p1"}},
			{JobClusterKey: "b", NewCluster: &compute.ClusterSpec{PolicyId: "${resources.cluster_policies.x.id}"}},
		},
		Tasks: []jobs.Task{
			{TaskKey: "t", NewCluster: &compute.ClusterSpec{PolicyId: "p2"}},
			{TaskKey: "f", ForEachTask: &jobs.ForEachTask{Task: jobs.Task{TaskKey: "inner", NewCluster: &compute.ClusterSpec{PolicyId: "p1"}}}},
		},
	}
	assert.Equal(t, []string{"p1", "p2"}, clusterPolicyIDs(jobsConfig, settings))
	assert.Equal(t, []string{"p3"}, clusterPolicyIDs(dresources.GetResourceConfig("clusters"), &dresources.ClusterState{PolicyId: "p3"}))
}

// The definition a bundle policy has after this deploy: the config's when it has one, the
// policy's own read when it comes from an unchanged policy family, and unknown when this
// deploy changes a family-based policy.
func TestPlannedClusterPolicyDefinition(t *testing.T) {
	const key = "resources.cluster_policies.p"
	for _, tt := range []struct {
		name    string
		config  *compute.CreatePolicy
		action  deployplan.ActionType
		changes deployplan.Changes
		remote  string
		want    string
		known   bool
	}{
		{
			name:   "definition in the config",
			config: &compute.CreatePolicy{Definition: `{"a":{"type":"fixed","value":"new"}}`},
			action: deployplan.Update,
			remote: `{"a":{"type":"fixed","value":"old"}}`,
			want:   `{"a":{"type":"fixed","value":"new"}}`,
			known:  true,
		},
		{
			name:   "unchanged policy family",
			config: &compute.CreatePolicy{PolicyFamilyId: "personal-vm"},
			action: deployplan.Skip,
			remote: `{"a":{"type":"fixed","value":"family"}}`,
			want:   `{"a":{"type":"fixed","value":"family"}}`,
			known:  true,
		},
		{
			name:    "changed policy family",
			config:  &compute.CreatePolicy{PolicyFamilyId: "personal-vm", PolicyFamilyDefinitionOverrides: `{}`},
			action:  deployplan.Update,
			changes: deployplan.Changes{"policy_family_definition_overrides": {Action: deployplan.Update}},
			remote:  `{"a":{"type":"fixed","value":"family"}}`,
		},
		{
			// A rename keeps the definition the backend computes from the family.
			name:    "renamed policy family",
			config:  &compute.CreatePolicy{Name: "new", PolicyFamilyId: "personal-vm"},
			action:  deployplan.Update,
			changes: deployplan.Changes{"name": {Action: deployplan.Update}, "policy_family_id": {Action: deployplan.Skip}},
			remote:  `{"a":{"type":"fixed","value":"family"}}`,
			want:    `{"a":{"type":"fixed","value":"family"}}`,
			known:   true,
		},
		{
			name:   "created by this deploy",
			config: &compute.CreatePolicy{Definition: `{"a":{"type":"fixed","value":"new"}}`},
			action: deployplan.Create,
			want:   `{"a":{"type":"fixed","value":"new"}}`,
			known:  true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := &DeploymentBundle{}
			b.StateCache.Store(key, structvar.NewStructVar(tt.config, nil))
			if tt.remote != "" {
				b.RemoteStateCache.Store(key, &compute.Policy{Definition: tt.remote})
			} else {
				// The planner stores no remote state for a resource it creates.
				b.RemoteStateCache.Store(key, nil)
			}
			plan := deployplan.NewPlanDirect()
			plan.Plan[key] = &deployplan.PlanEntry{Action: tt.action, Changes: tt.changes}
			got, current, known := b.plannedClusterPolicyDefinition(plan, key)
			assert.Equal(t, tt.known, known)
			assert.Equal(t, tt.want, got)
			if tt.known {
				assert.Equal(t, tt.remote, current)
			}
		})
	}
}

// Two keys bound to one policy would name either at random; the ID gets no key instead.
func TestClusterPolicyKeysLeavesOutSharedIDs(t *testing.T) {
	keys := clusterPolicyKeys(map[string]dstate.ResourceEntry{
		"resources.cluster_policies.a": {ID: "shared"},
		"resources.cluster_policies.b": {ID: "shared"},
		"resources.cluster_policies.c": {ID: "own"},
	}, allInBundle)
	assert.Equal(t, map[string]string{"own": "resources.cluster_policies.c"}, keys)
}

// A policy this deploy deletes is still in the workspace: a spec naming it by ID is checked
// against the workspace's copy, so its key is left out.
func TestClusterPolicyKeysLeavesOutDeletedPolicies(t *testing.T) {
	keys := clusterPolicyKeys(map[string]dstate.ResourceEntry{
		"resources.cluster_policies.kept":    {ID: "p1"},
		"resources.cluster_policies.removed": {ID: "p2"},
		// A permissions entry is no policy.
		"resources.cluster_policies.kept.permissions": {ID: "/cluster-policies/p1"},
	}, func(key string) bool { return key != "resources.cluster_policies.removed" })
	assert.Equal(t, map[string]string{"p1": "resources.cluster_policies.kept"}, keys)
}

// A literal-ID dependency on a policy whose definition refers to the resource would close a
// cycle, so it is left out; the other one is added.
func TestAddClusterPolicyDependsOnSkipsCycles(t *testing.T) {
	const (
		helper = "resources.jobs.helper"
		other  = "resources.jobs.other"
		policy = "resources.cluster_policies.my_policy"
	)
	dep := deployplan.DependsOnEntry{Node: policy, Label: clusterPolicyGate}
	plan := deployplan.NewPlanDirect()
	plan.Plan[policy] = &deployplan.PlanEntry{DependsOn: []deployplan.DependsOnEntry{{Node: helper, Label: "${resources.jobs.helper.id}"}}}
	plan.Plan[helper] = &deployplan.PlanEntry{}
	plan.Plan[other] = &deployplan.PlanEntry{}
	addClusterPolicyDependsOn(plan, map[string][]deployplan.DependsOnEntry{helper: {dep}, other: {dep}})
	assert.Empty(t, plan.Plan[helper].DependsOn)
	assert.Equal(t, []deployplan.DependsOnEntry{dep}, plan.Plan[other].DependsOn)

	// The resource without the dependency reads the policy from the workspace.
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	api.EXPECT().GetByPolicyId(mock.Anything, "p1").Return(&compute.Policy{Definition: `{}`}, nil).Once()
	policies := newClusterPolicies(clusterpolicy.NewLoader(api), noPlannedPolicies, true, map[string]string{"p1": policy}, allInBundle)
	cfg := dresources.GetResourceConfig("clusters")
	value := &dresources.ClusterState{PolicyId: "p1"}
	_, _, status := policies.forResource(plan.Plan[helper], value, cfg).definition(t.Context(), "p1")
	assert.Equal(t, definitionKnown, status)
	_, key, status := policies.forResource(plan.Plan[other], value, cfg).definition(t.Context(), "p1")
	assert.Equal(t, definitionUnknown, status)
	assert.Equal(t, policy, key)
}

// A version rule this deploy makes automatic does not rewrite the job's version, so the
// version is reported; an unchanged automatic rule accepts any version.
func TestRemoteAdditionAutoSparkVersionChangedByDeploy(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["clusters"], "clusters", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	const auto = `{"spark_version": {"type": "fixed", "value": "auto:latest-lts"}}`
	for _, tt := range []struct {
		name    string
		current string
		action  deployplan.ActionType
	}{
		{
			name:    "made automatic by this deploy",
			current: `{"spark_version": {"type": "fixed", "value": "15.4.x-scala2.12"}}`,
			action:  deployplan.Update,
		},
		{
			name:    "automatic before",
			current: auto,
			action:  deployplan.Skip,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			planned := func(string) (string, string, bool) { return auto, tt.current, true }
			policies := newClusterPolicies(clusterpolicy.NewLoader(api), planned, true, map[string]string{"p1": "resources.cluster_policies.my_policy"}, allInBundle)
			changes := deployplan.Changes{"spark_version": &deployplan.ChangeDesc{Remote: "15.4.x-scala2.12"}}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, policies, changes, &dresources.ClusterState{PolicyId: "p1"}, nil, nil))
			assert.Equal(t, tt.action, changes["spark_version"].Action)
		})
	}
}

// The backend stores an ML version the policy supplies without "-ml" and sets use_ml_runtime
// (https://github.com/databricks/cli/issues/9573).
func TestUseMLRuntimeSuppliedByPolicy(t *testing.T) {
	adapter, err := dresources.NewAdapter(dresources.SupportedResources["jobs"], "jobs", nil)
	require.NoError(t, err)
	api := mocks.NewMockWorkspaceClient(t).GetMockClusterPoliciesAPI()
	const fixedML = `{"spark_version": {"type": "fixed", "value": "auto:latest-ml"}}`
	const defaultML = `{"spark_version": {"type": "unlimited", "defaultValue": "auto:latest-ml"}}`
	for _, tt := range []struct {
		name          string
		planned       string
		current       string
		applyDefaults bool
		sparkVersion  string
		action        deployplan.ActionType
		details       string
	}{
		{
			name:    "fixed ML version",
			planned: fixedML,
			action:  deployplan.Skip,
			details: "policy fixed key=my_policy id=p1",
		},
		{
			name:          "ML default with apply_policy_default_values",
			planned:       defaultML,
			applyDefaults: true,
			action:        deployplan.Skip,
			details:       "policy default key=my_policy id=p1",
		},
		{
			name:    "ML default without apply_policy_default_values",
			planned: defaultML,
			action:  deployplan.Update,
		},
		{
			name:    "version without ML",
			planned: `{"spark_version": {"type": "fixed", "value": "auto:latest-lts"}}`,
			action:  deployplan.Update,
		},
		{
			// The update drops the value the earlier version of the policy left.
			name:    "ML version replaced by this deploy",
			planned: `{"spark_version": {"type": "fixed", "value": "auto:latest-lts"}}`,
			current: fixedML,
			action:  deployplan.Update,
		},
		{
			name:         "version declared in the config",
			planned:      fixedML,
			sparkVersion: "16.4.x-scala2.12",
			action:       deployplan.Update,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			planned := func(string) (string, string, bool) { return tt.planned, tt.current, true }
			policies := newClusterPolicies(clusterpolicy.NewLoader(api), planned, true, map[string]string{"p1": "resources.cluster_policies.my_policy"}, allInBundle)
			newState := &jobs.JobSettings{JobClusters: []jobs.JobCluster{{
				JobClusterKey: "c",
				NewCluster:    &compute.ClusterSpec{PolicyId: "p1", ApplyPolicyDefaultValues: tt.applyDefaults, SparkVersion: tt.sparkVersion},
			}}}
			const field = "job_clusters[job_cluster_key='c'].new_cluster.use_ml_runtime"
			changes := deployplan.Changes{field: &deployplan.ChangeDesc{Remote: true}}
			require.NoError(t, addPerFieldActions(t.Context(), adapter, policies, changes, newState, nil, nil))
			assert.Equal(t, tt.action, changes[field].Action)
			assert.Equal(t, tt.details, changes[field].ReasonDetails)
		})
	}
}

// A literal policy ID only orders the job after the policy: applying the policy does not read
// it back for the job, as it does for a reference.
func TestLiteralPolicyIDIsNotAReferringDependent(t *testing.T) {
	const policy = "resources.cluster_policies.my_policy"
	assert.False(t, isReferenceEdge(clusterPolicyGate))
	g := dagrun.NewGraph()
	g.AddNode(policy)
	g.AddNode("resources.jobs.by_id")
	g.AddNode("resources.jobs.by_reference")
	g.AddDirectedEdge(policy, "resources.jobs.by_id", clusterPolicyGate)
	assert.False(t, hasReferringDependents(g, policy))
	g.AddDirectedEdge(policy, "resources.jobs.by_reference", "${resources.cluster_policies.my_policy.id}")
	assert.True(t, hasReferringDependents(g, policy))
}

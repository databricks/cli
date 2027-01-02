package configsync

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dresources"
	"github.com/databricks/cli/libs/dyn"
	"github.com/databricks/cli/libs/dyn/yamlloader"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/cli/libs/structs/structvar"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertChangeDesc(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		cd      *deployplan.ChangeDesc
		wantOp  OperationType
		wantVal any
	}{
		{
			name:    "add: new in remote only",
			path:    "resources.jobs.my_job.description",
			cd:      &deployplan.ChangeDesc{Old: nil, New: nil, Remote: "remote-desc"},
			wantOp:  OperationAdd,
			wantVal: "remote-desc",
		},
		{
			name:    "remove: in config, missing from remote",
			path:    "resources.jobs.my_job.description",
			cd:      &deployplan.ChangeDesc{Old: "state-desc", New: "config-desc", Remote: nil},
			wantOp:  OperationRemove,
			wantVal: nil,
		},
		{
			name:    "replace: differs between config and remote",
			path:    "resources.jobs.my_job.description",
			cd:      &deployplan.ChangeDesc{Old: "state-desc", New: "config-desc", Remote: "remote-desc"},
			wantOp:  OperationReplace,
			wantVal: "remote-desc",
		},
		{
			name:    "skip: absent everywhere",
			path:    "resources.jobs.my_job.description",
			cd:      &deployplan.ChangeDesc{Old: nil, New: nil, Remote: nil},
			wantOp:  OperationSkip,
			wantVal: nil,
		},
		// Regression: rename-back-and-forth. State holds the old key (user did not
		// redeploy after the first sync), config holds the intermediate key, and
		// remote now matches the original. The element at this path is missing from
		// config, so the change must be Add — Replace would error in resolveSelectors
		// because the keyed element no longer exists in the YAML.
		{
			name: "add: rename-back path, state has it but config does not",
			path: "resources.jobs.my_job.tasks[task_key='new_task']",
			cd: &deployplan.ChangeDesc{
				Old:    map[string]any{"task_key": "new_task"},
				New:    nil,
				Remote: map[string]any{"task_key": "new_task"},
			},
			wantOp:  OperationAdd,
			wantVal: map[string]any{"task_key": "new_task"},
		},
		{
			name: "skip: state has it, config and remote do not",
			path: "resources.jobs.my_job.tasks[task_key='gone']",
			cd: &deployplan.ChangeDesc{
				Old:    map[string]any{"task_key": "gone"},
				New:    nil,
				Remote: nil,
			},
			wantOp:  OperationSkip,
			wantVal: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := convertChangeDesc(tt.path, tt.cd)
			require.NoError(t, err)
			assert.Equal(t, tt.wantOp, got.Operation)
			assert.Equal(t, tt.wantVal, got.Value)
		})
	}
}

// TestConvertPlanChangeServerSideDefaults covers the fields config-remote-sync must not write
// back, whether the resource configs or defaults.yml cover them, as the plan reports them.
func TestConvertPlanChangeServerSideDefaults(t *testing.T) {
	tests := []struct {
		name        string
		resourceKey string
		path        string
		gitSource   bool
		cd          *deployplan.ChangeDesc
		want        *ConfigChangeDesc
	}{
		{
			name:        "dashboard etag promoted to an update",
			resourceKey: "resources.dashboards.my_dashboard",
			path:        "etag",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "1", Remote: "2"},
		},
		{
			name:        "dashboard published",
			resourceKey: "resources.dashboards.my_dashboard",
			path:        "published",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: true, New: true, Remote: false},
		},
		{
			name:        "job edit_mode set by the CLI",
			resourceKey: "resources.jobs.my_job",
			path:        "edit_mode",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "UI_LOCKED", New: "UI_LOCKED", Remote: "EDITABLE"},
		},
		{
			name:        "job deployment set by the CLI",
			resourceKey: "resources.jobs.my_job",
			path:        "deployment.metadata_file_path",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "/a", New: "/a", Remote: "/b"},
		},
		{
			name:        "task added in the UI keeps only what the user set",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='new']",
			cd: &deployplan.ChangeDesc{Action: deployplan.Update, Remote: map[string]any{
				"task_key":              "new",
				"run_if":                "ALL_SUCCESS",
				"disabled":              false,
				"timeout_seconds":       0,
				"email_notifications":   map[string]any{"no_alert_for_skipped_runs": false},
				"webhook_notifications": map[string]any{},
				"notebook_task":         map[string]any{"notebook_path": "/nb", "source": "WORKSPACE"},
				"new_cluster": map[string]any{
					"spark_version":       "16.4.x-scala2.12",
					"node_type_id":        "i3.xlarge",
					"enable_elastic_disk": true,
					"data_security_mode":  "SINGLE_USER",
					"single_user_name":    "user@example.com",
					"aws_attributes":      map[string]any{"availability": "SPOT"},
				},
			}},
			want: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{
				"task_key":      "new",
				"notebook_task": map[string]any{"notebook_path": "/nb"},
				"new_cluster":   map[string]any{"spark_version": "16.4.x-scala2.12", "node_type_id": "i3.xlarge", "single_user_name": "user@example.com"},
			}},
		},
		{
			name:        "job cluster added in the UI keeps only what the user set",
			resourceKey: "resources.jobs.my_job",
			path:        "job_clusters[job_cluster_key='shared']",
			cd: &deployplan.ChangeDesc{Action: deployplan.Update, Remote: map[string]any{
				"job_cluster_key": "shared",
				"new_cluster": map[string]any{
					"spark_version":       "16.4.x-scala2.12",
					"enable_elastic_disk": true,
					"data_security_mode":  "SINGLE_USER",
					"single_user_name":    "user@example.com",
				},
			}},
			want: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{
				"job_cluster_key": "shared",
				"new_cluster":     map[string]any{"spark_version": "16.4.x-scala2.12", "single_user_name": "user@example.com"},
			}},
		},
		{
			name:        "for_each task and pipeline task added in the UI",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='loop']",
			cd: &deployplan.ChangeDesc{Action: deployplan.Update, Remote: map[string]any{
				"task_key":      "loop",
				"pipeline_task": map[string]any{"pipeline_id": "123", "full_refresh": false},
				"for_each_task": map[string]any{"inputs": "[1]", "task": map[string]any{
					"task_key":              "inner",
					"disabled":              false,
					"timeout_seconds":       0,
					"email_notifications":   map[string]any{},
					"webhook_notifications": map[string]any{},
					"notebook_task":         map[string]any{"notebook_path": "nb", "source": "GIT"},
					"new_cluster": map[string]any{
						"spark_version":       "16.4.x-scala2.12",
						"enable_elastic_disk": false,
						"data_security_mode":  "SINGLE_USER",
						"single_user_name":    "user@example.com",
					},
				}},
			}},
			want: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{
				"task_key":      "loop",
				"pipeline_task": map[string]any{"pipeline_id": "123"},
				"for_each_task": map[string]any{"inputs": "[1]", "task": map[string]any{
					"task_key":      "inner",
					"notebook_task": map[string]any{"notebook_path": "nb", "source": "GIT"},
					"new_cluster":   map[string]any{"spark_version": "16.4.x-scala2.12", "enable_elastic_disk": false, "data_security_mode": "SINGLE_USER", "single_user_name": "user@example.com"},
				}},
			}},
		},
		{
			name:        "workspace notebook task added in the UI to a job with git_source",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='new']",
			gitSource:   true,
			cd: &deployplan.ChangeDesc{Action: deployplan.Update, Remote: map[string]any{
				"task_key":      "new",
				"notebook_task": map[string]any{"notebook_path": "/nb", "source": "WORKSPACE"},
				"for_each_task": map[string]any{"inputs": "[1]", "task": map[string]any{
					"task_key":      "inner",
					"notebook_task": map[string]any{"notebook_path": "/inner", "source": "WORKSPACE"},
				}},
			}},
			want: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{
				"task_key":      "new",
				"notebook_task": map[string]any{"notebook_path": "/nb", "source": "WORKSPACE"},
				"for_each_task": map[string]any{"inputs": "[1]", "task": map[string]any{
					"task_key":      "inner",
					"notebook_task": map[string]any{"notebook_path": "/inner", "source": "WORKSPACE"},
				}},
			}},
		},
		{
			name:        "task the config and the remote both hold is left to its per-field changes",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='new']",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: jobs.Task{
					TaskKey:        "new",
					TimeoutSeconds: 60,
					NewCluster:     &compute.ClusterSpec{SparkVersion: "16.4.x-scala2.12", DataSecurityMode: compute.DataSecurityModeSingleUser},
				},
				Remote: &jobs.Task{
					TaskKey:        "new",
					MaxRetries:     2,
					TimeoutSeconds: 60,
					NewCluster: &compute.ClusterSpec{
						SparkVersion:     "16.4.x-scala2.12",
						DataSecurityMode: compute.DataSecurityModeSingleUser,
						SingleUserName:   "user@example.com",
					},
				},
			},
		},
		{
			name:        "task added by an earlier sync and not deployed yet",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='new']",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    jobs.Task{TaskKey: "new", NotebookTask: &jobs.NotebookTask{NotebookPath: "/nb"}},
				Remote: &jobs.Task{
					TaskKey:      "new",
					RunIf:        jobs.RunIfAllSuccess,
					NotebookTask: &jobs.NotebookTask{NotebookPath: "/nb", Source: jobs.SourceWorkspace},
				},
			},
		},
		{
			name:        "empty default the config sets and the remote leaves out",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='a'].disabled",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, New: false},
		},
		{
			name:        "empty email default the config sets and the remote leaves out",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='a'].email_notifications",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, New: &jobs.TaskEmailNotifications{}},
		},
		{
			name:        "default the config sets and the UI cleared",
			resourceKey: "resources.jobs.my_job",
			path:        "tasks[task_key='a'].new_cluster.data_security_mode",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, New: "SINGLE_USER"},
			want:        &ConfigChangeDesc{Operation: OperationRemove},
		},
		{
			name:        "pipeline storage set locally before a deploy",
			resourceKey: "resources.pipelines.my_pipeline",
			path:        "storage",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Recreate, Old: "dbfs:/pipelines/generated", New: "dbfs:/custom", Remote: "dbfs:/pipelines/generated"},
		},
		{
			name:        "experiment artifact_location removed locally before a deploy",
			resourceKey: "resources.experiments.my_experiment",
			path:        "artifact_location",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Recreate, Old: "dbfs:/custom", Remote: "dbfs:/custom"},
		},
		{
			name:        "cluster enable_elastic_disk set in config and computed by the backend",
			resourceKey: "resources.clusters.my_cluster",
			path:        "enable_elastic_disk",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: false, New: false, Remote: true},
		},
		{
			name:        "app env var removed in the UI while the config sets input-only values",
			resourceKey: "resources.apps.my_app",
			path:        "config.env",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "A", "value": "x"},
					map[string]any{"name": "B", "value_from": "secret"},
				},
				Remote: []any{map[string]any{"name": "B"}},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value:     []any{map[string]any{"name": "B"}},
				elements:  []elementChange{{path: "config.env[0]", change: &ConfigChangeDesc{Operation: OperationRemove}}},
			},
		},
		{
			// Renaming a to c would give c the input-only fields the config sets for a.
			name:        "served entities replaced in the UI by one with another name",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small", "burst_scaling_enabled": true},
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small"},
				},
				Remote: []any{map[string]any{"name": "c", "entity_name": "m", "workload_size": "Small"}},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value:     []any{map[string]any{"name": "c", "entity_name": "m", "workload_size": "Small"}},
				elements: []elementChange{
					{path: "config.served_entities[0]", change: &ConfigChangeDesc{Operation: OperationRemove}},
					{path: "config.served_entities[1]", change: &ConfigChangeDesc{Operation: OperationRemove}},
					{path: "config.served_entities[2]", change: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{"name": "c", "entity_name": "m", "workload_size": "Small"}}},
				},
			},
		},
		{
			// The Jobs API does not return conditions, so the remote cannot tell which was removed.
			name:        "one of two triggers that differ only in their condition removed in the UI",
			resourceKey: "resources.jobs.my_job",
			path:        "triggers",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}, "condition": "ALL_UPDATED"}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}, "condition": "ANY_UPDATED"}},
				},
				Remote: []any{map[string]any{"table_update": map[string]any{"table_names": []any{"a"}}}},
			},
			want: &ConfigChangeDesc{
				Operation:             OperationReplace,
				Value:                 []any{map[string]any{"table_update": map[string]any{"table_names": []any{"a"}}}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// The Jobs API does not return conditions, so the remote cannot tell which trigger is new.
			name:        "trigger added in the UI before one on the same tables",
			resourceKey: "resources.jobs.my_job",
			path:        "triggers",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}, "condition": "ALL_UPDATED"}},
				},
				Remote: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}}},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}}},
				},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// Moving B would remove it and add it again without its value_from.
			name:        "app env var moved in the UI while another is added",
			resourceKey: "resources.apps.my_app",
			path:        "config.env",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "A", "value": "x"},
					map[string]any{"name": "B", "value_from": "secret"},
				},
				Remote: []any{map[string]any{"name": "B"}, map[string]any{"name": "A"}, map[string]any{"name": "C"}},
			},
			want: &ConfigChangeDesc{
				Operation:             OperationReplace,
				Value:                 []any{map[string]any{"name": "B"}, map[string]any{"name": "A"}, map[string]any{"name": "C"}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// The Apps API does not return C's value, and deploy rejects an env var without one.
			name:        "app env var added in the UI while the config sets input-only values",
			resourceKey: "resources.apps.my_app",
			path:        "config.env",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "A", "value": "x"},
					map[string]any{"name": "B", "value_from": "secret"},
				},
				Remote: []any{map[string]any{"name": "A"}, map[string]any{"name": "C"}, map[string]any{"name": "B"}},
			},
			want: &ConfigChangeDesc{
				Operation:             OperationReplace,
				Value:                 []any{map[string]any{"name": "A"}, map[string]any{"name": "C"}, map[string]any{"name": "B"}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// Renaming A to C adds C, which has no value.
			name:        "app env vars replaced in the UI by one with another name",
			resourceKey: "resources.apps.my_app",
			path:        "config.env",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "A", "value": "x"},
					map[string]any{"name": "B", "value_from": "secret"},
				},
				Remote: []any{map[string]any{"name": "C"}},
			},
			want: &ConfigChangeDesc{
				Operation:             OperationReplace,
				Value:                 []any{map[string]any{"name": "C"}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// The plan compares lists of the same length by position: C would get A's value.
			name:        "app env var replaced in the UI by one with another name in a list of the same length",
			resourceKey: "resources.apps.my_app",
			path:        "config.env[0].name",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "A", New: "A", Remote: "C"},
			want:        &ConfigChangeDesc{Operation: OperationReplace, Value: "C", dropsConfigOnlyFields: true},
		},
		{
			name:        "app env var added in the UI while the config sets no env",
			resourceKey: "resources.apps.my_app",
			path:        "config.env",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Remote: []any{map[string]any{"name": "C"}}},
			want: &ConfigChangeDesc{
				Operation:             OperationAdd,
				Value:                 []any{map[string]any{"name": "C"}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			name:        "app config with an env var added in the UI",
			resourceKey: "resources.apps.my_app",
			path:        "config",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				Remote: map[string]any{"command": []any{"python", "app.py"}, "env": []any{map[string]any{"name": "C"}}},
			},
			want: &ConfigChangeDesc{
				Operation:             OperationAdd,
				Value:                 map[string]any{"command": []any{"python", "app.py"}, "env": []any{map[string]any{"name": "C"}}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			name:        "app env var renamed in the UI in an app whose key holds a dot",
			resourceKey: "resources.apps.my.app",
			path:        "config.env[0].name",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "A", New: "A", Remote: "C"},
			want:        &ConfigChangeDesc{Operation: OperationReplace, Value: "C", dropsConfigOnlyFields: true},
		},
		{
			// The API does not return openai_api_key_plaintext, so b would be written without a key.
			name:        "served entity with a plaintext credential added in the UI",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    []any{map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small", "burst_scaling_enabled": true}},
				Remote: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small"},
					map[string]any{"name": "b", "external_model": map[string]any{"name": "gpt", "provider": "openai", "openai_config": map[string]any{"openai_api_type": "openai"}}},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small"},
					map[string]any{"name": "b", "external_model": map[string]any{"name": "gpt", "provider": "openai", "openai_config": map[string]any{"openai_api_type": "openai"}}},
				},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// The access key ID is a secret reference, but the secret access key can be plaintext.
			name:        "served entity with an external model added in the UI with a secret reference",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    []any{map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small", "burst_scaling_enabled": true}},
				Remote: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small"},
					map[string]any{"name": "b", "external_model": map[string]any{"name": "claude", "provider": "amazon-bedrock", "amazon_bedrock_config": map[string]any{"aws_access_key_id": "{{secrets/s/id}}"}}},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small"},
					map[string]any{"name": "b", "external_model": map[string]any{"name": "claude", "provider": "amazon-bedrock", "amazon_bedrock_config": map[string]any{"aws_access_key_id": "{{secrets/s/id}}"}}},
				},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// The UI replaced a's secret reference with a plaintext key, which the API does not return.
			name:        "served entity's credential removed in the UI while another one is added",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "a", "external_model": map[string]any{"name": "gpt", "provider": "openai", "openai_config": map[string]any{"openai_api_key": "{{secrets/s/k}}"}}, "burst_scaling_enabled": true},
				},
				Remote: []any{
					map[string]any{"name": "a", "external_model": map[string]any{"name": "gpt", "provider": "openai", "openai_config": map[string]any{}}},
					map[string]any{"name": "b", "entity_name": "m", "workload_size": "Small"},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"name": "a", "external_model": map[string]any{"name": "gpt", "provider": "openai", "openai_config": map[string]any{}}},
					map[string]any{"name": "b", "entity_name": "m", "workload_size": "Small"},
				},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// Shifting every trigger up one would take fewer edits, and move each condition to
			// another trigger.
			name:        "first trigger removed in the UI while the config sets input-only conditions",
			resourceKey: "resources.jobs.my_job",
			path:        "triggers",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}, "condition": "ALL_UPDATED"}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"b"}, "condition": "ANY_UPDATED"}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"c"}, "condition": "ALL_UPDATED"}},
				},
				Remote: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"b"}}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"c"}}},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"b"}}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"c"}}},
				},
				elements: []elementChange{{path: "triggers[0]", change: &ConfigChangeDesc{Operation: OperationRemove}}},
			},
		},
		{
			// A trigger has no name, so which one the UI removed and which one it changed cannot
			// be told: keeping a's condition for the changed trigger may be wrong.
			name:        "one trigger removed and another changed in the UI",
			resourceKey: "resources.jobs.my_job",
			path:        "triggers",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"table_update": map[string]any{"table_names": []any{"a"}, "condition": "ALL_UPDATED"}},
					map[string]any{"table_update": map[string]any{"table_names": []any{"b"}, "condition": "ANY_UPDATED"}},
				},
				Remote: []any{map[string]any{"table_update": map[string]any{"table_names": []any{"renamed"}}}},
			},
			want: &ConfigChangeDesc{
				Operation:             OperationReplace,
				Value:                 []any{map[string]any{"table_update": map[string]any{"table_names": []any{"renamed"}}}},
				dropsConfigOnlyFields: true,
			},
		},
		{
			name:        "served entity changed while another is added and the config sets an input-only value",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small", "burst_scaling_enabled": false},
				},
				Remote: []any{
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small"},
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Medium"},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small"},
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Medium"},
				},
				elements: []elementChange{
					{path: "config.served_entities[0].workload_size", change: &ConfigChangeDesc{Operation: OperationReplace, Value: "Medium"}},
					{path: "config.served_entities[0]", change: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small"}}},
				},
			},
		},
		{
			name:        "served entity changed while another is added",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    []any{map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small"}},
				Remote: []any{
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small", "burst_scaling_enabled": true},
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Medium"},
				},
			},
			want: &ConfigChangeDesc{Operation: OperationReplace, Value: []any{
				map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small"},
				map[string]any{"name": "a", "entity_name": "m", "workload_size": "Medium"},
			}},
		},
		{
			// Moving a and b, both edited, would remove and add them again without their
			// input-only fields.
			name:        "served entities moved and edited in the UI while another is added",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Small", "burst_scaling_enabled": false},
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Small", "burst_scaling_enabled": false},
				},
				Remote: []any{
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Medium"},
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Medium"},
					map[string]any{"name": "c", "entity_name": "o", "workload_size": "Small"},
				},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value: []any{
					map[string]any{"name": "b", "entity_name": "n", "workload_size": "Medium"},
					map[string]any{"name": "a", "entity_name": "m", "workload_size": "Medium"},
					map[string]any{"name": "c", "entity_name": "o", "workload_size": "Small"},
				},
				dropsConfigOnlyFields: true,
			},
		},
		{
			// The backend names a served entity the config leaves unnamed, which is not a rename.
			name:        "served entity removed in the UI next to one the backend named",
			resourceKey: "resources.model_serving_endpoints.my_endpoint",
			path:        "config.served_entities",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New: []any{
					map[string]any{"entity_name": "m", "workload_size": "Small"},
					map[string]any{"entity_name": "n", "workload_size": "Small", "burst_scaling_enabled": false},
				},
				Remote: []any{map[string]any{"name": "n-1", "entity_name": "n", "workload_size": "Small"}},
			},
			want: &ConfigChangeDesc{
				Operation: OperationReplace,
				Value:     []any{map[string]any{"name": "n-1", "entity_name": "n", "workload_size": "Small"}},
				elements:  []elementChange{{path: "config.served_entities[0]", change: &ConfigChangeDesc{Operation: OperationRemove}}},
			},
		},
		{
			name:        "volume storage_location the config does not set",
			resourceKey: "resources.volumes.my_volume",
			path:        "storage_location",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Remote: "s3://bucket/volume"},
		},
		{
			name:        "job performance_target default once the config drops it",
			resourceKey: "resources.jobs.my_job",
			path:        "performance_target",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "PERFORMANCE_OPTIMIZED", Remote: "PERFORMANCE_OPTIMIZED"},
		},
		{
			name:        "job performance_target changed in the UI",
			resourceKey: "resources.jobs.my_job",
			path:        "performance_target",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Remote: "STANDARD"},
			want:        &ConfigChangeDesc{Operation: OperationAdd, Value: "STANDARD"},
		},
		{
			name:        "job email_notifications default once the config drops it",
			resourceKey: "resources.jobs.my_job",
			path:        "email_notifications",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"on_failure": []any{"a@example.com"}},
				Remote: map[string]any{"no_alert_for_skipped_runs": false},
			},
		},
		{
			name:        "pipeline continuous default once the config drops it",
			resourceKey: "resources.pipelines.my_pipeline",
			path:        "continuous",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: true, Remote: false},
		},
		{
			name:        "cluster aws_attributes",
			resourceKey: "resources.clusters.my_cluster",
			path:        "aws_attributes",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				Old:    map[string]any{"availability": "ON_DEMAND"},
				New:    map[string]any{"availability": "ON_DEMAND"},
				Remote: map[string]any{"availability": "SPOT"},
			},
		},
		{
			name:        "cluster driver_node_type_id default once the config drops it",
			resourceKey: "resources.clusters.my_cluster",
			path:        "driver_node_type_id",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "i3.xlarge", Remote: "i3.xlarge"},
		},
		{
			name:        "cluster driver_node_type_id set in config and changed in the UI",
			resourceKey: "resources.clusters.my_cluster",
			path:        "driver_node_type_id",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "i3.xlarge", New: "i3.xlarge", Remote: "i3.2xlarge"},
			want:        &ConfigChangeDesc{Operation: OperationReplace, Value: "i3.2xlarge"},
		},
		{
			name:        "cluster data_security_mode default",
			resourceKey: "resources.clusters.my_cluster",
			path:        "data_security_mode",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Remote: "SINGLE_USER"},
		},
		{
			name:        "cluster custom_tags added in the UI next to the single-node default",
			resourceKey: "resources.clusters.my_cluster",
			path:        "custom_tags",
			cd: &deployplan.ChangeDesc{Action: deployplan.Update, Remote: map[string]any{
				"ResourceClass": "SingleNode",
				"team":          "data",
			}},
			want: &ConfigChangeDesc{Operation: OperationAdd, Value: map[string]any{"team": "data"}},
		},
		{
			name:        "cluster custom_tags saved by an earlier sync and changed in the UI",
			resourceKey: "resources.clusters.my_cluster",
			path:        "custom_tags",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"team": "data"},
				Remote: map[string]any{"ResourceClass": "SingleNode", "team": "ops"},
			},
			want: &ConfigChangeDesc{Operation: OperationReplace, Value: map[string]any{"team": "ops"}},
		},
		{
			name:        "schema properties saved by an earlier sync and not deployed yet",
			resourceKey: "resources.schemas.my_schema",
			path:        "properties",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"team": "data"},
				Remote: map[string]any{"owner": "root", "team": "data"},
			},
		},
		{
			name:        "schema owner property set in config and not deployed yet",
			resourceKey: "resources.schemas.my_schema",
			path:        "properties",
			cd: &deployplan.ChangeDesc{
				Action: deployplan.Update,
				New:    map[string]any{"owner": "alice"},
				Remote: map[string]any{"owner": "root"},
			},
			want: &ConfigChangeDesc{Operation: OperationReplace, Value: map[string]any{"owner": "root"}},
		},
		{
			name:        "registered model owner default once the config drops it",
			resourceKey: "resources.registered_models.my_model",
			path:        "owner",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "user@example.com", Remote: "user@example.com"},
		},
		{
			name:        "sql warehouse min_num_clusters changed in the UI",
			resourceKey: "resources.sql_warehouses.my_warehouse",
			path:        "min_num_clusters",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: 1, New: 1, Remote: 2},
		},
		{
			// The digest has no remote value, so a local source change (an update with a nil
			// remote) must not be reported as a field to remove from the config.
			name:        "app source_code_digest after a local source change",
			resourceKey: "resources.apps.my_app",
			path:        "source_code_digest",
			cd:          &deployplan.ChangeDesc{Action: deployplan.Update, Old: "sha256:old", New: "sha256:new"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := convertPlanChange(tt.resourceKey, tt.path, tt.cd, "", "", tt.gitSource)
			require.NoError(t, err)
			if got != nil {
				got.LocalEdit = false
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestApplyLifecycleBracketIgnoreRuleOnPlainKey covers an ignore_remote_changes rule that names a
// plain-name map key in bracket form. No rule in the resource configs or defaults.yml does that
// today, so the test swaps in a synthetic one.
func TestApplyLifecycleBracketIgnoreRuleOnPlainKey(t *testing.T) {
	pattern, err := structpath.ParsePattern("custom_tags['team']")
	require.NoError(t, err)
	orig := loadSyncRules
	t.Cleanup(func() { loadSyncRules = orig })
	loadSyncRules = func() map[string]dresources.ResourceLifecycleConfig {
		return map[string]dresources.ResourceLifecycleConfig{
			"clusters": {IgnoreRemoteChanges: []dresources.FieldRule{{Field: pattern}}},
		}
	}

	// Replacing the map with the remote one would drop the team tag, which only the config sets.
	_, err = applyLifecycle("resources.clusters.my_cluster", "custom_tags", &deployplan.ChangeDesc{
		Action: deployplan.Update,
		Old:    map[string]any{"team": "data"},
		New:    map[string]any{"team": "data"},
		Remote: map[string]any{"cost_center": "42"},
	}, false)
	assert.ErrorIs(t, err, errConfigOnlyFields)
}

func TestDiffedByField(t *testing.T) {
	tests := []struct {
		name           string
		config, remote any
		want           bool
	}{
		{"task in the config and the remote", jobs.Task{TaskKey: "a"}, &jobs.Task{TaskKey: "a", MaxRetries: 2}, true},
		{"map", map[string]string{"a": "1"}, map[string]string{"a": "2"}, false},
		{"task added in the UI", nil, &jobs.Task{TaskKey: "a"}, false},
		{"task removed in the UI", &jobs.Task{TaskKey: "a"}, (*jobs.Task)(nil), false},
		{"map the config leaves empty", map[string]string(nil), map[string]string{"a": "1"}, false},
		{"list", []jobs.Task{{TaskKey: "a"}}, []jobs.Task{{TaskKey: "b"}}, false},
		{"scalar", 1, 2, false},
		{"opaque struct", *duration.New(time.Second), *duration.New(time.Minute), false},
		{"different types", jobs.Task{}, jobs.JobCluster{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, diffedByField(tt.config, tt.remote))
		})
	}
}

// TestSyncRulesFields validates that every field pattern in defaults.yml exists in the
// StateType of its resource, so a typo does not turn a rule off.
func TestSyncRulesFields(t *testing.T) {
	rules := loadSyncRules()
	assert.NotEmpty(t, rules)
	for resourceType, rc := range rules {
		resource, ok := dresources.SupportedResources[resourceType]
		require.True(t, ok, "unknown resource type %s", resourceType)
		adapter, err := dresources.NewAdapter(resource, resourceType, nil)
		require.NoError(t, err)
		for _, rule := range rc.IgnoreRemoteChanges {
			assert.NoError(t, structaccess.ValidatePattern(adapter.StateType(), rule.Field), "%s ignore_remote_changes: %s", resourceType, rule.Field)
		}
		for _, rule := range rc.BackendDefaults {
			assert.NoError(t, structaccess.ValidatePattern(adapter.StateType(), rule.Field), "%s backend_defaults: %s", resourceType, rule.Field)
		}
	}
}

func TestStripNamePrefix(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		value  any
		prefix string
		want   any
	}{
		{
			name:   "job name with normal prefix",
			path:   "resources.jobs.my_job.name",
			value:  "[dev user] my_job",
			prefix: "[dev user] ",
			want:   "my_job",
		},
		{
			name:   "pipeline name with normal prefix",
			path:   "resources.pipelines.my_pipeline.name",
			value:  "[dev user] my_pipeline",
			prefix: "[dev user] ",
			want:   "my_pipeline",
		},
		{
			name:   "dashboard display_name with prefix",
			path:   "resources.dashboards.my_dash.display_name",
			value:  "[dev user] my_dash",
			prefix: "[dev user] ",
			want:   "my_dash",
		},
		{
			name:   "zero ops agent display_name with prefix",
			path:   "resources.zero_ops_agents.my_agent.display_name",
			value:  "[dev user] my_agent",
			prefix: "[dev user] ",
			want:   "my_agent",
		},
		{
			name:   "zero ops agent display_name without prefix",
			path:   "resources.zero_ops_agents.my_agent.display_name",
			value:  "my_agent",
			prefix: "[dev user] ",
			want:   "my_agent",
		},
		{
			name:   "name does not start with prefix",
			path:   "resources.jobs.my_job.name",
			value:  "my_job",
			prefix: "[dev user] ",
			want:   "my_job",
		},
		{
			name:   "empty prefix is noop",
			path:   "resources.jobs.my_job.name",
			value:  "[dev user] my_job",
			prefix: "",
			want:   "[dev user] my_job",
		},
		{
			name:   "non-name field is not stripped",
			path:   "resources.jobs.my_job.description",
			value:  "[dev user] some description",
			prefix: "[dev user] ",
			want:   "[dev user] some description",
		},
		{
			name:   "non-string value is unchanged",
			path:   "resources.jobs.my_job.name",
			value:  42,
			prefix: "[dev user] ",
			want:   42,
		},
		{
			name:   "nil value is unchanged",
			path:   "resources.jobs.my_job.name",
			value:  nil,
			prefix: "[dev user] ",
			want:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stripNamePrefix(tt.path, tt.value, tt.prefix)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMatchPattern(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		path    string
		want    bool
	}{
		{
			name:    "exact match",
			pattern: "timeout_seconds",
			path:    "timeout_seconds",
			want:    true,
		},
		{
			name:    "exact match no match",
			pattern: "timeout_seconds",
			path:    "other_field",
			want:    false,
		},
		{
			name:    "array wildcard match",
			pattern: "tasks[*].run_if",
			path:    "tasks[task_key='my_task'].run_if",
			want:    true,
		},
		{
			name:    "array wildcard no match",
			pattern: "tasks[*].run_if",
			path:    "tasks[task_key='my_task'].disabled",
			want:    false,
		},
		{
			name:    "nested array wildcard match",
			pattern: "tasks[*].new_cluster.azure_attributes.availability",
			path:    "tasks[task_key='task1'].new_cluster.azure_attributes.availability",
			want:    true,
		},
		{
			name:    "job_clusters array wildcard match",
			pattern: "job_clusters[*].new_cluster.aws_attributes.availability",
			path:    "job_clusters[job_cluster_key='cluster1'].new_cluster.aws_attributes.availability",
			want:    true,
		},
		{
			name:    "wildcard segment match",
			pattern: "*.timeout_seconds",
			path:    "timeout_seconds",
			want:    false,
		},
		{
			name:    "different array prefix no match",
			pattern: "tasks[*].run_if",
			path:    "jobs[task_key='my_task'].run_if",
			want:    false,
		},
		{
			name:    "nested path match",
			pattern: "tasks[*].notebook_task.source",
			path:    "tasks[task_key='notebook'].notebook_task.source",
			want:    true,
		},
		{
			name:    "path shorter than pattern",
			pattern: "tasks[*].new_cluster.azure_attributes",
			path:    "tasks[task_key='task1'].new_cluster",
			want:    false,
		},
		{
			name:    "path longer than pattern",
			pattern: "tasks[*].new_cluster",
			path:    "tasks[task_key='task1'].new_cluster.azure_attributes",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := matchPattern(tt.pattern, tt.path)
			assert.Equal(t, tt.want, got, "matchPattern(%q, %q)", tt.pattern, tt.path)
		})
	}
}

// ExtractChanges must not return permissions/grants sub-resources under their own
// plan keys: their fields (e.g. the server-populated object_id) have no source
// location, so resolving them would fail the whole sync. Permissions are written
// under their parent resource instead (see TestExtractChangesDeclaredPermissions),
// and grants are skipped.
func TestExtractChangesSkipsPermissionsAndGrants(t *testing.T) {
	ctx := t.Context()

	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.my_job": {
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, New: nil, Remote: "remote-desc"},
			},
		},
		"resources.jobs.my_job.permissions": {
			Changes: deployplan.Changes{
				"object_id": {Action: deployplan.Update, New: nil, Remote: "/jobs/123"},
			},
		},
		"resources.schemas.my_schema.grants": {
			Changes: deployplan.Changes{
				"[0].privileges": {Action: deployplan.Update, New: nil, Remote: []any{"SELECT"}},
			},
		},
		// A resource literally named "permissions" is a regular resource, not a
		// permissions sub-resource, so its changes must be kept (structural
		// classification via config.GetNodeAndType, not a suffix match).
		"resources.jobs.permissions": {
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, New: nil, Remote: "kept"},
			},
		},
	}}

	changes, _, err := ExtractChanges(ctx, &bundle.Bundle{}, plan)
	require.NoError(t, err)

	_, hasPerms := changes["resources.jobs.my_job.permissions"]
	assert.False(t, hasPerms, "permissions sub-resource must be skipped")
	_, hasGrants := changes["resources.schemas.my_schema.grants"]
	assert.False(t, hasGrants, "grants sub-resource must be skipped")

	job, hasJob := changes["resources.jobs.my_job"]
	require.True(t, hasJob, "regular resource changes must be kept")
	assert.Contains(t, job, "description")

	namedPerms, hasNamedPerms := changes["resources.jobs.permissions"]
	require.True(t, hasNamedPerms, "a resource named permissions must not be skipped")
	assert.Contains(t, namedPerms, "description")
}

func TestExtractChangesDeclaredPermissions(t *testing.T) {
	value, err := yamlloader.LoadYAML("databricks.yml", strings.NewReader(`
resources:
  jobs:
    my_job:
      permissions:
        - level: CAN_VIEW
          user_name: viewer@example.com
        - level: CAN_VIEW
          user_name: gone@example.com
        - level: CAN_MANAGE
          user_name: edited@example.com
`))
	require.NoError(t, err)
	// FixPermissions adds the current user's entry, with no location.
	value, err = dyn.Set(value, "resources.jobs.my_job.permissions", dyn.V(append(
		value.Get("resources").Get("jobs").Get("my_job").Get("permissions").MustSequence(),
		dyn.V(map[string]dyn.Value{"level": dyn.V("IS_OWNER"), "user_name": dyn.V("me@example.com")}),
	)))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return value, nil }))

	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.my_job": {},
		"resources.jobs.my_job.permissions": {
			Action:      deployplan.Update,
			RemoteState: &dresources.PermissionsState{ObjectID: "/jobs/123"},
			Changes: deployplan.Changes{
				"[user_name='viewer@example.com'].level": {
					Action: deployplan.Update, Old: "CAN_VIEW", New: "CAN_VIEW", Remote: "CAN_MANAGE",
				},
				"[group_name='data-team']": {
					Action: deployplan.Update,
					Remote: dresources.StatePermission{Level: iam.PermissionLevelCanView, GroupName: "data-team"},
				},
				"[user_name='gone@example.com']": {
					Action: deployplan.Update,
					Old:    dresources.StatePermission{Level: iam.PermissionLevelCanView, UserName: "gone@example.com"},
					New:    dresources.StatePermission{Level: iam.PermissionLevelCanView, UserName: "gone@example.com"},
				},
				"[user_name='edited@example.com'].level": {
					Action: deployplan.Update, Old: "CAN_VIEW", New: "CAN_MANAGE", Remote: "CAN_VIEW",
				},
				"[user_name='me@example.com'].level": {
					Action: deployplan.Update, Old: "IS_OWNER", New: "IS_OWNER", Remote: "CAN_MANAGE",
				},
				"object_id": {Action: deployplan.Update, Remote: "/jobs/456"},
			},
		},
	}}

	changes, _, err := ExtractChanges(t.Context(), b, plan)
	require.NoError(t, err)
	assert.Equal(t, Changes{
		"resources.jobs.my_job": {
			"permissions[user_name='viewer@example.com'].level": {Operation: OperationReplace, Value: "CAN_MANAGE"},
			"permissions[group_name='data-team']": {
				Operation: OperationAdd,
				Value:     map[string]any{"level": "CAN_VIEW", "group_name": "data-team"},
			},
			"permissions[user_name='gone@example.com']": {Operation: OperationRemove},
			"permissions[user_name='edited@example.com'].level": {
				Operation: OperationReplace, Value: "CAN_VIEW", LocalEdit: true, remoteUnchanged: true,
			},
		},
	}, changes)
}

func TestExtractChangesAmbiguousPermissions(t *testing.T) {
	value, err := yamlloader.LoadYAML("databricks.yml", strings.NewReader(`
resources:
  jobs:
    my_job:
      permissions:
        - level: CAN_VIEW
          user_name: shared@example.com
        - level: CAN_MANAGE
          user_name: shared@example.com
`))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return value, nil }))

	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.my_job": {},
		"resources.jobs.my_job.permissions": {
			Action:      deployplan.Update,
			RemoteState: &dresources.PermissionsState{ObjectID: "/jobs/123"},
			Changes: deployplan.Changes{
				// Both declared entries resolve to this principal, so the level edit
				// cannot be attributed to one of them.
				"[user_name='shared@example.com'].level": {
					Action: deployplan.Update, Old: "CAN_MANAGE", New: "CAN_VIEW", Remote: "CAN_VIEW",
				},
			},
		},
	}}

	changes, skipped, err := ExtractChanges(t.Context(), b, plan)
	require.NoError(t, err)
	assert.Equal(t, Changes{
		"resources.jobs.my_job": {
			"permissions[user_name='shared@example.com'].level": {
				Operation: OperationSkip,
				Reason:    ambiguousPermissionsReason,
			},
		},
	}, changes)
	assert.Equal(t, []SkippedChange{{
		ResourceKey: "resources.jobs.my_job",
		Reason:      SkipReasonAmbiguousPermissions,
		Entries:     []string{"[user_name='shared@example.com']", "[user_name='shared@example.com']"},
	}}, skipped)
}

func TestExtractChangesAmbiguousWholeListPermissions(t *testing.T) {
	value, err := yamlloader.LoadYAML("databricks.yml", strings.NewReader(`
resources:
  jobs:
    my_job:
      permissions:
        - level: CAN_VIEW
          user_name: shared@example.com
        - level: CAN_MANAGE
          user_name: shared@example.com
`))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return value, nil }))

	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.my_job": {},
		"resources.jobs.my_job.permissions": {
			Action:      deployplan.Update,
			RemoteState: &dresources.PermissionsState{ObjectID: "/jobs/123"},
			Changes: deployplan.Changes{
				// No path: the change covers the whole list.
				"": {
					Action: deployplan.Update,
					Old:    dresources.StatePermission{Level: iam.PermissionLevelCanView, UserName: "shared@example.com"},
					Remote: dresources.StatePermission{Level: iam.PermissionLevelCanManage, UserName: "shared@example.com"},
				},
			},
		},
	}}

	changes, skipped, err := ExtractChanges(t.Context(), b, plan)
	require.NoError(t, err)
	assert.Equal(t, Changes{
		"resources.jobs.my_job": {
			"permissions[user_name='shared@example.com']": {
				Operation: OperationSkip,
				Reason:    ambiguousPermissionsReason,
			},
		},
	}, changes)
	assert.Equal(t, []SkippedChange{{
		ResourceKey: "resources.jobs.my_job",
		Reason:      SkipReasonAmbiguousPermissions,
		Entries:     []string{"[user_name='shared@example.com']", "[user_name='shared@example.com']"},
	}}, skipped)
}

func TestExtractChangesServicePrincipalPermissionsAreSkipped(t *testing.T) {
	changes := Changes{}
	skipped, err := addDeclaredPermissionsChanges(t.Context(), changes, nil, "resources.service_principals.sp1.permissions", &deployplan.PlanEntry{
		Action:      deployplan.Update,
		RemoteState: &dresources.ServicePrincipalPermissionsState{},
		Changes: deployplan.Changes{
			"[principal='groups/team'].can_use": {
				Action: deployplan.Update,
				Old:    false,
				New:    false,
				Remote: true,
			},
		},
	}, true)
	require.NoError(t, err)
	assert.Empty(t, changes)
	assert.Equal(t, []SkippedChange{{
		ResourceKey: "resources.service_principals.sp1",
		Reason:      SkipReasonServicePrincipalPermissionsNotMapped,
	}}, skipped)
}

func TestExtractChangesServicePrincipalUserName(t *testing.T) {
	const principal = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	value, err := yamlloader.LoadYAML("databricks.yml", strings.NewReader(`
resources:
  jobs:
    my_job:
      permissions:
        - level: CAN_VIEW
          user_name: aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee
`))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return value, nil }))

	for _, tc := range []struct {
		name    string
		changes deployplan.Changes
		want    *ConfigChangeDesc
		path    string
	}{
		{
			name: "level",
			changes: deployplan.Changes{
				"[service_principal_name='" + principal + "'].level": {Action: deployplan.Update, Old: "CAN_VIEW", New: "CAN_VIEW", Remote: "CAN_MANAGE"},
			},
			path: "permissions[user_name='" + principal + "'].level",
			want: &ConfigChangeDesc{Operation: OperationReplace, Value: "CAN_MANAGE"},
		},
		{
			name: "whole list removal",
			changes: deployplan.Changes{
				"": {Action: deployplan.Update, Old: []dresources.StatePermission{{UserName: principal}}},
			},
			path: "permissions[user_name='" + principal + "']",
			want: &ConfigChangeDesc{Operation: OperationRemove},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
				"resources.jobs.my_job":             {},
				"resources.jobs.my_job.permissions": {Action: deployplan.Update, RemoteState: &dresources.PermissionsState{}, Changes: tc.changes},
			}}
			changes, _, err := ExtractChanges(t.Context(), b, plan)
			require.NoError(t, err)
			assert.Equal(t, tc.want, changes["resources.jobs.my_job"][tc.path])
		})
	}
}

func TestWithoutCurrentUserDefaults(t *testing.T) {
	permissions := []dresources.StatePermission{
		{Level: iam.PermissionLevelIsOwner, UserName: "me@example.com"},
		{Level: iam.PermissionLevelCanManage, ServicePrincipalName: "me@example.com"},
		{Level: iam.PermissionLevelIsOwner, UserName: "owner@example.com"},
		{Level: iam.PermissionLevelCanManage, UserName: "other@example.com"},
		{Level: iam.PermissionLevelCanView, GroupName: "users"},
	}

	assert.Equal(t, []dresources.StatePermission{
		{Level: iam.PermissionLevelIsOwner, UserName: "owner@example.com"},
		{Level: iam.PermissionLevelCanManage, UserName: "other@example.com"},
		{Level: iam.PermissionLevelCanView, GroupName: "users"},
	}, withoutCurrentUserDefaults(permissions, "me@example.com", "jobs"))
}

func TestWithoutCurrentUserDefaultsClusterPolicy(t *testing.T) {
	permissions := []dresources.StatePermission{
		{Level: iam.PermissionLevelCanUse, ServicePrincipalName: "me@example.com"},
		{Level: iam.PermissionLevelCanUse, UserName: "other@example.com"},
		{Level: iam.PermissionLevelCanUse, GroupName: "users"},
	}

	assert.Equal(t, []dresources.StatePermission{
		{Level: iam.PermissionLevelCanUse, UserName: "other@example.com"},
		{Level: iam.PermissionLevelCanUse, GroupName: "users"},
	}, withoutCurrentUserDefaults(permissions, "me@example.com", "cluster_policies"))

	creatorOnly := []dresources.StatePermission{
		{Level: iam.PermissionLevelCanUse, UserName: "me@example.com"},
	}
	assert.Empty(t, withoutCurrentUserDefaults(creatorOnly, "me@example.com", "cluster_policies"))
}

func TestPermissionsReadSkip(t *testing.T) {
	denied := &apierr.APIError{StatusCode: 403, ErrorCode: "PERMISSION_DENIED", Message: "no access"}
	assert.Equal(t, SkippedChange{
		ResourceKey: "resources.jobs.my_job",
		Reason:      SkipReasonPermissionsPermissionDenied,
		Error:       "no access",
	}, permissionsReadSkip("resources.jobs.my_job", denied))

	assert.Equal(t, SkippedChange{
		ResourceKey: "resources.jobs.my_job",
		Reason:      SkipReasonPermissionsReadFailed,
		Error:       "unexpected object_id",
	}, permissionsReadSkip("resources.jobs.my_job", errors.New("unexpected object_id")))
}

func TestUnreadPermissionsAdapters(t *testing.T) {
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &bundle.Bundle{}
	b.DeploymentBundle.Adapters = adapters

	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.jobs.unmanaged":                {Action: deployplan.Skip},
		"resources.jobs.declared":                 {Action: deployplan.Skip},
		"resources.jobs.declared.permissions":     {Action: deployplan.Skip},
		"resources.jobs.removed":                  {Action: deployplan.Update},
		"resources.jobs.removed.permissions":      {Action: deployplan.Delete},
		"resources.jobs.undeployed":               {Action: deployplan.Skip},
		"resources.jobs.undeployed.permissions":   {Action: deployplan.Create},
		"resources.jobs.not_deployed":             {Action: deployplan.Create},
		"resources.jobs.not_deployed.permissions": {Action: deployplan.Create},
		"resources.pipelines.unmanaged":           {Action: deployplan.Skip},
		"resources.secret_scopes.scope":           {Action: deployplan.Skip},
		"resources.schemas.schema":                {Action: deployplan.Skip},
		"resources.schemas.schema.grants":         {Action: deployplan.Skip},
	}}

	assert.ElementsMatch(t,
		[]string{"resources.jobs.unmanaged", "resources.jobs.removed", "resources.jobs.undeployed", "resources.pipelines.unmanaged"},
		slices.Collect(maps.Keys(unreadPermissionsAdapters(b, plan))),
	)
}

func TestAddUndeployedPermissionsChanges(t *testing.T) {
	value, err := yamlloader.LoadYAML("databricks.yml", strings.NewReader(`
resources:
  jobs:
    my_job:
      permissions:
        - level: CAN_MANAGE
          user_name: viewer@example.com
        - level: CAN_VIEW
          user_name: gone@example.com
        - level: CAN_VIEW
          group_name: users
`))
	require.NoError(t, err)
	// FixPermissions adds the current user's entry, with no location.
	value, err = dyn.Set(value, "resources.jobs.my_job.permissions", dyn.V(append(
		value.Get("resources").Get("jobs").Get("my_job").Get("permissions").MustSequence(),
		dyn.V(map[string]dyn.Value{"level": dyn.V("IS_OWNER"), "user_name": dyn.V("me@example.com")}),
	)))
	require.NoError(t, err)
	adapters, err := dresources.InitAll(nil)
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return value, nil }))
	b.DeploymentBundle.Adapters = adapters
	b.DeploymentBundle.StateCache.Store("resources.jobs.my_job.permissions", &structvar.StructVar{
		Value: &dresources.PermissionsState{EmbeddedSlice: []dresources.StatePermission{
			{Level: iam.PermissionLevelCanManage, UserName: "viewer@example.com"},
			{Level: iam.PermissionLevelCanView, UserName: "gone@example.com"},
			{Level: iam.PermissionLevelCanView, GroupName: "users"},
			{Level: iam.PermissionLevelIsOwner, UserName: "me@example.com"},
		}},
	})

	changes := make(Changes)
	_, err = addUndeployedPermissionsChanges(t.Context(), changes, b, "resources.jobs.my_job", []dresources.StatePermission{
		{Level: iam.PermissionLevelCanManage, UserName: "me@example.com"},
		{Level: iam.PermissionLevelCanView, UserName: "viewer@example.com"},
		{Level: iam.PermissionLevelCanView, GroupName: "users"},
		{Level: iam.PermissionLevelCanManageRun, UserName: "late@example.com"},
	})
	require.NoError(t, err)
	assert.Equal(t, Changes{
		"resources.jobs.my_job": {
			"permissions[user_name='viewer@example.com'].level": {Operation: OperationReplace, Value: "CAN_VIEW", LocalEdit: true},
			"permissions[user_name='gone@example.com']":         {Operation: OperationRemove, LocalEdit: true},
			"permissions[user_name='late@example.com']": {
				Operation: OperationAdd,
				Value:     map[string]any{"level": "CAN_MANAGE_RUN", "user_name": "late@example.com"},
			},
		},
	}, changes)
}

func TestLookupDeployedFieldReadsRemoteState(t *testing.T) {
	b := &bundle.Bundle{}
	b.DeploymentBundle.RemoteStateCache.Store("resources.model_serving_endpoints.my_endpoint",
		&dresources.ModelServingEndpointRemote{EndpointId: "abc123"})

	value, err := lookupDeployedField(b, "resources.model_serving_endpoints.my_endpoint", "endpoint_id")
	require.NoError(t, err)
	assert.Equal(t, "abc123", value)
}

func TestExtractChangesEmptyRemotePermissions(t *testing.T) {
	value, err := yamlloader.LoadYAML("databricks.yml", strings.NewReader(`
resources:
  apps:
    my_app:
      permissions:
        - level: CAN_USE
          group_name: users
`))
	require.NoError(t, err)
	b := &bundle.Bundle{}
	require.NoError(t, b.Config.Mutate(func(dyn.Value) (dyn.Value, error) { return value, nil }))

	declared := []dresources.StatePermission{{Level: "CAN_USE", GroupName: "users"}}
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.apps.my_app": {},
		"resources.apps.my_app.permissions": {
			Action:      deployplan.Update,
			RemoteState: &dresources.PermissionsState{ObjectID: "/apps/my_app"},
			Changes: deployplan.Changes{
				"": {Action: deployplan.Update, Old: declared, New: declared},
			},
		},
	}}

	changes, _, err := ExtractChanges(t.Context(), b, plan)
	require.NoError(t, err)
	assert.Equal(t, Changes{
		"resources.apps.my_app": {
			"permissions[group_name='users']": {Operation: OperationRemove},
		},
	}, changes)
}

func TestExtractChangesSkipsLifecycleFields(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.genie_spaces.my_space": {
			Changes: deployplan.Changes{
				// OverrideChangeDesc promotes etag drift to an update for deploy.
				"etag":  {Action: deployplan.Update, Old: "1", Remote: "2"},
				"title": {Action: deployplan.Update, Old: "a", New: "a", Remote: "b"},
			},
		},
		"resources.pipelines.my_pipeline": {
			Changes: deployplan.Changes{
				// Not one of the backend default's allowed values, so it is a real edit.
				"configuration['spark.sql.ansi.enabled']": {Action: deployplan.Update, Old: "true", Remote: "false"},
			},
		},
		"resources.pipelines.other_pipeline": {
			Changes: deployplan.Changes{
				// A remote-only map holding a backend default next to a real addition.
				"configuration": {Action: deployplan.Update, Remote: map[string]string{
					"spark.sql.ansi.enabled": "true",
					"custom.key":             "value",
				}},
			},
		},
		"resources.model_serving_endpoints.my_endpoint": {
			Changes: deployplan.Changes{
				// GET returns no telemetry_config, so the plan reports the whole
				// object, and table_names under it is input_only.
				"telemetry_config": {
					Action: deployplan.Update,
					Old:    &serving.TelemetryConfig{TableNames: &serving.UnityCatalogTableNames{LogsTable: "main.default.logs"}},
					New:    &serving.TelemetryConfig{TableNames: &serving.UnityCatalogTableNames{LogsTable: "main.default.logs"}},
				},
			},
		},
		"resources.jobs.my_job": {
			Changes: deployplan.Changes{
				// A task added remotely keeps its fields, including node_type_id, minus the
				// backend-managed ones and defaults pinned to a value.
				"tasks[task_key='loop']": {Action: deployplan.Update, Remote: map[string]any{
					"task_key": "loop",
					"for_each_task": map[string]any{"task": map[string]any{"new_cluster": map[string]any{
						"spark_version":  "16.4.x-scala2.12",
						"node_type_id":   "i3.xlarge",
						"aws_attributes": map[string]any{"availability": "SPOT"},
					}}},
					"run_if": "ALL_SUCCESS",
				}},
				// input_only: never returned by GET, so a local edit would be removed.
				"trigger.table_update.condition": {Action: deployplan.Update, Old: "ANY_UPDATED", New: "ALL_UPDATED"},
				// Backend default the config no longer sets.
				"format": {Action: deployplan.Update, Old: "MULTI_TASK", Remote: "MULTI_TASK"},
				// A principal kind switch must still be synced.
				"run_as.service_principal_name": {Action: deployplan.Skip, Reason: deployplan.ReasonBackendDefault, Remote: "sp"},
			},
		},
	}}

	changes, _, err := ExtractChanges(t.Context(), &bundle.Bundle{}, plan)
	require.NoError(t, err)

	assert.Equal(t, ResourceChanges{
		"title": {Operation: OperationReplace, Value: "b"},
	}, changes["resources.genie_spaces.my_space"])
	assert.Equal(t, ResourceChanges{
		"configuration['spark.sql.ansi.enabled']": {Operation: OperationAdd, Value: "false", LocalEdit: true},
	}, changes["resources.pipelines.my_pipeline"])
	assert.Equal(t, ResourceChanges{
		"configuration": {Operation: OperationAdd, Value: map[string]any{"custom.key": "value"}},
	}, changes["resources.pipelines.other_pipeline"])
	assert.NotContains(t, changes, "resources.model_serving_endpoints.my_endpoint")
	assert.Equal(t, ResourceChanges{
		"tasks[task_key='loop']": {Operation: OperationAdd, Value: map[string]any{
			"task_key": "loop",
			"for_each_task": map[string]any{"task": map[string]any{"new_cluster": map[string]any{
				"spark_version": "16.4.x-scala2.12",
				"node_type_id":  "i3.xlarge",
			}}},
		}},
		"run_as.service_principal_name": {Operation: OperationAdd, Value: "sp"},
	}, changes["resources.jobs.my_job"])
}

func TestExtractChangesReportsConfigOnlyFieldsSkip(t *testing.T) {
	plan := &deployplan.Plan{Plan: map[string]*deployplan.PlanEntry{
		"resources.apps.my_app": {
			Changes: deployplan.Changes{
				// Replacing the whole config would drop A's value, which only the config sets, and
				// only a list is written element by element.
				"config": {
					Action: deployplan.Update,
					New:    map[string]any{"env": []any{map[string]any{"name": "A", "value": "x"}}},
					Remote: map[string]any{"env": []any{map[string]any{"name": "A"}}, "command": []any{"run"}},
				},
				"description": {Action: deployplan.Update, Old: "a", New: "a", Remote: "b"},
			},
		},
		"resources.apps.other_app": {
			Changes: deployplan.Changes{
				"description": {Action: deployplan.Update, Old: "a", New: "a", Remote: "b"},
			},
		},
	}}

	changes, skipped, err := ExtractChanges(t.Context(), &bundle.Bundle{}, plan)
	require.NoError(t, err)
	assert.Equal(t, ResourceChanges{
		"config": {
			Operation:             OperationReplace,
			Value:                 map[string]any{"env": []any{map[string]any{"name": "A"}}, "command": []any{"run"}},
			LocalEdit:             true,
			dropsConfigOnlyFields: true,
		},
		"description": {Operation: OperationReplace, Value: "b"},
	}, changes["resources.apps.my_app"])
	assert.Equal(t, []SkippedChange{{ResourceKey: "resources.apps.my_app", Reason: SkipReasonConfigOnlyFields}}, skipped)
}

// Policy-gated additions reach FilterClusterPolicyValues whichever reason the plan gives them:
// it, not the plan, decides what to write back.
func TestConvertPlanChangeKeepsPolicyGatedAdditions(t *testing.T) {
	for _, reason := range []string{deployplan.ReasonRemoteAddition, deployplan.ReasonSetByPolicy} {
		t.Run(reason, func(t *testing.T) {
			cd := &deployplan.ChangeDesc{Action: deployplan.Skip, Reason: reason, Remote: "/Volumes/c/s/v/init.sh"}
			got, err := convertPlanChange("resources.jobs.my_job", "job_clusters[job_cluster_key='c'].new_cluster.init_scripts[1].volumes.destination", cd, "", "", false)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, OperationAdd, got.Operation)
		})
	}
}

package structaccess_test

import (
	"reflect"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/structs/structaccess"
	"github.com/databricks/cli/libs/structs/structpath"
	"github.com/databricks/databricks-sdk-go/service/apps"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/require"
)

func TestGet_ConfigRoot_JobTagsAccess(t *testing.T) {
	root := config.Root{
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"my_job": {
					ID:           "jobid",
					BaseResource: resources.BaseResource{URL: "joburl"},
					JobSettings: jobs.JobSettings{
						Name: "example",
						Tasks: []jobs.Task{
							{
								TaskKey:      "t1",
								NotebookTask: &jobs.NotebookTask{NotebookPath: "/Workspace/Users/user@example.com/nb"},
							},
						},
						Tags: map[string]string{
							"env":  "dev",
							"team": "platform",
						},
					},
				},
			},
			Apps: map[string]*resources.App{
				"my_app": {
					BaseResource: resources.BaseResource{URL: "app_outer_url"},
					App: apps.App{
						Url: "app_inner_url",
					},
				},
			},
		},
	}

	// Access a value inside the tags map
	v, err := structaccess.GetByString(root, "resources.jobs.my_job.tags.env")
	require.NoError(t, err)
	require.Equal(t, "dev", v)
	require.NoError(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tags.env"))
	require.NoError(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tags.anything"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tags.env.inner"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tags1"))

	// Array indexing test (1)
	v, err = structaccess.GetByString(root, "resources.jobs.my_job.tasks[0].task_key")
	require.NoError(t, err)
	require.Equal(t, "t1", v)
	require.NoError(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tasks[0].task_key"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tasks[0].task_key.inner"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tasks[0].task_key1"))

	// Array indexing test (2)
	v, err = structaccess.GetByString(root, "resources.jobs.my_job.tasks[0].notebook_task.notebook_path")
	require.NoError(t, err)
	require.Equal(t, "/Workspace/Users/user@example.com/nb", v)
	require.NoError(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tasks[0].notebook_task.notebook_path"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tasks[0].notebook_task.notebook_path.inner"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.jobs.my_job.tasks[0].notebook_task.notebook_path1"))

	// Test ambiguous field access: outer is ignored because it has bundle tag
	v, err = structaccess.GetByString(root, "resources.apps.my_app.url")
	require.NoError(t, err)
	require.Equal(t, "app_inner_url", v)
	require.NoError(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.apps.my_app.url"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.apps.my_app.url.inner"))
	require.Error(t, structaccess.ValidateByString(reflect.TypeFor[config.Root](), "resources.apps.my_app.url1"))
}

// A bundle resource embeds a config struct that embeds the SDK request struct, so its
// fields sit two levels down. Get, Set and ValidatePath all have to reach them, and
// ForceSendFields belongs to the struct that declares the field.
func TestGetSet_DoublyEmbeddedField(t *testing.T) {
	project := &resources.PostgresProject{} //exhaustruct:ignore
	project.ProjectId = "p"

	require.NoError(t, structaccess.ValidateByString(reflect.TypeOf(project), "budget_policy_id"))

	require.NoError(t, structaccess.SetByString(project, "budget_policy_id", "abc"))
	require.Equal(t, "abc", project.BudgetPolicyId)

	value, err := structaccess.GetByString(project, "budget_policy_id")
	require.NoError(t, err)
	require.Equal(t, "abc", value)

	// An explicit empty value is recorded on ProjectSpec, which declares the field.
	require.NoError(t, structaccess.SetByString(project, "budget_policy_id", ""))
	require.Contains(t, project.ForceSendFields, "BudgetPolicyId")

	value, err = structaccess.GetByString(project, "budget_policy_id")
	require.NoError(t, err)
	// The empty string, not nil: that is what separates an explicit "" from an absent field.
	require.Equal(t, any(""), value)

	// And dropping it again leaves the field absent.
	require.NoError(t, structaccess.SetByString(project, "budget_policy_id", nil))
	require.NotContains(t, project.ForceSendFields, "BudgetPolicyId")
	value, err = structaccess.GetByString(project, "budget_policy_id")
	require.NoError(t, err)
	require.Nil(t, value)
}

func TestTypeAt_ConfigRoot(t *testing.T) {
	root := reflect.TypeFor[config.Root]()
	for path, kind := range map[string]reflect.Kind{
		"resources.jobs.my_job.name":                                   reflect.String,
		"resources.jobs.my_job.tags":                                   reflect.Map,
		"resources.jobs.my_job.tags.env":                               reflect.String,
		"resources.jobs.my_job.tasks":                                  reflect.Slice,
		"resources.jobs.my_job.tasks[0]":                               reflect.Struct,
		"resources.jobs.my_job.tasks[0].task_key":                      reflect.String,
		"resources.jobs.my_job.email_notifications":                    reflect.Struct,
		"resources.jobs.my_job.max_concurrent_runs":                    reflect.Int,
		"resources.jobs.my_job.tasks[0].notebook_task":                 reflect.Struct,
		"resources.cluster_policies.p.definition":                      reflect.Interface,
		"resources.jobs.my_job.tasks[0].notebook_task.base_parameters": reflect.Map,
	} {
		typ, err := structaccess.TypeAt(root, structpath.MustParsePath(path))
		require.NoError(t, err, path)
		require.Equal(t, kind, typ.Kind(), path)
	}

	_, err := structaccess.TypeAt(root, structpath.MustParsePath("resources.jobs.my_job.tags1"))
	require.Error(t, err)
}

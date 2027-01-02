package mutator

import (
	"slices"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/config/variable"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/require"
)

func TestNoWorkspacePrefixUsed(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath:     "/Workspace/Users/test",
				ArtifactPath: "/Workspace/Users/test/artifacts",
				FilePath:     "/Workspace/Users/test/files",
				StatePath:    "/Workspace/Users/test/state",
				ResourcePath: "/Workspace/Users/test/resources",
			},

			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": {
						JobSettings: jobs.JobSettings{
							Tasks: []jobs.Task{
								{
									SparkPythonTask: &jobs.SparkPythonTask{
										PythonFile: "/Workspace/${workspace.root_path}/file1.py",
									},
								},
								{
									NotebookTask: &jobs.NotebookTask{
										NotebookPath: "/Workspace${workspace.file_path}/notebook1",
									},
									Libraries: []compute.Library{
										{
											Jar: "/Workspace/${workspace.artifact_path}/jar1.jar",
										},
									},
								},
								{
									NotebookTask: &jobs.NotebookTask{
										NotebookPath: "${workspace.file_path}/notebook2",
									},
									Libraries: []compute.Library{
										{
											Jar: "${workspace.artifact_path}/jar2.jar",
										},
									},
								},
								{
									NotebookTask: &jobs.NotebookTask{
										NotebookPath: "/Workspace/${workspace.resource_path}/notebook3",
									},
									Libraries: []compute.Library{
										{
											Jar: "/Workspace${workspace.resource_path}/jar3.jar",
										},
									},
								},
								{
									SparkPythonTask: &jobs.SparkPythonTask{
										PythonFile: "${workspace.file_path}/file2.py",
										Parameters: []string{
											"--input=/Workspace/${workspace.file_path}/in.txt --output=/Workspace/${workspace.file_path}/out.txt",
											"--cp=/Workspace/${workspace.root_path}/lib.jar:/Workspace${workspace.artifact_path}/dep.jar",
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, RewriteWorkspacePrefix())
	require.Len(t, diags, 8)

	expectedErrors := map[string]bool{
		`substring "/Workspace/${workspace.root_path}" found in "/Workspace/${workspace.root_path}/file1.py". Please update this to "${workspace.root_path}/file1.py".`:                                                                                                        true,
		`substring "/Workspace${workspace.file_path}" found in "/Workspace${workspace.file_path}/notebook1". Please update this to "${workspace.file_path}/notebook1".`:                                                                                                        true,
		`substring "/Workspace/${workspace.artifact_path}" found in "/Workspace/${workspace.artifact_path}/jar1.jar". Please update this to "${workspace.artifact_path}/jar1.jar".`:                                                                                            true,
		`substring "/Workspace/${workspace.resource_path}" found in "/Workspace/${workspace.resource_path}/notebook3". Please update this to "${workspace.resource_path}/notebook3".`:                                                                                          true,
		`substring "/Workspace${workspace.resource_path}" found in "/Workspace${workspace.resource_path}/jar3.jar". Please update this to "${workspace.resource_path}/jar3.jar".`:                                                                                              true,
		`substring "/Workspace/${workspace.file_path}" found in "--input=/Workspace/${workspace.file_path}/in.txt --output=/Workspace/${workspace.file_path}/out.txt". Please update this to "--input=${workspace.file_path}/in.txt --output=${workspace.file_path}/out.txt".`: true,
		`substring "/Workspace/${workspace.root_path}" found in "--cp=/Workspace/${workspace.root_path}/lib.jar:/Workspace${workspace.artifact_path}/dep.jar". Please update this to "--cp=${workspace.root_path}/lib.jar:/Workspace${workspace.artifact_path}/dep.jar".`:      true,
		`substring "/Workspace${workspace.artifact_path}" found in "--cp=/Workspace/${workspace.root_path}/lib.jar:/Workspace${workspace.artifact_path}/dep.jar". Please update this to "--cp=${workspace.root_path}/lib.jar:${workspace.artifact_path}/dep.jar".`:             true,
	}

	for _, d := range diags {
		require.Equal(t, diag.Warning, d.Severity)
		require.Contains(t, expectedErrors, d.Summary)
		delete(expectedErrors, d.Summary)
	}

	require.Equal(t, "${workspace.root_path}/file1.py", b.Config.Resources.Jobs["test_job"].Tasks[0].SparkPythonTask.PythonFile)
	require.Equal(t, "${workspace.file_path}/notebook1", b.Config.Resources.Jobs["test_job"].Tasks[1].NotebookTask.NotebookPath)
	require.Equal(t, "${workspace.artifact_path}/jar1.jar", b.Config.Resources.Jobs["test_job"].JobSettings.Tasks[1].Libraries[0].Jar)
	require.Equal(t, "${workspace.file_path}/notebook2", b.Config.Resources.Jobs["test_job"].Tasks[2].NotebookTask.NotebookPath)
	require.Equal(t, "${workspace.artifact_path}/jar2.jar", b.Config.Resources.Jobs["test_job"].JobSettings.Tasks[2].Libraries[0].Jar)
	require.Equal(t, "${workspace.resource_path}/notebook3", b.Config.Resources.Jobs["test_job"].Tasks[3].NotebookTask.NotebookPath)
	require.Equal(t, "${workspace.resource_path}/jar3.jar", b.Config.Resources.Jobs["test_job"].JobSettings.Tasks[3].Libraries[0].Jar)
	require.Equal(t, "${workspace.file_path}/file2.py", b.Config.Resources.Jobs["test_job"].Tasks[4].SparkPythonTask.PythonFile)
	require.Equal(t, "--input=${workspace.file_path}/in.txt --output=${workspace.file_path}/out.txt", b.Config.Resources.Jobs["test_job"].Tasks[4].SparkPythonTask.Parameters[0])
	require.Equal(t, "--cp=${workspace.root_path}/lib.jar:${workspace.artifact_path}/dep.jar", b.Config.Resources.Jobs["test_job"].Tasks[4].SparkPythonTask.Parameters[1])
}

func warningSummaries(diags diag.Diagnostics) []string {
	var out []string
	for _, d := range diags {
		out = append(out, d.Summary)
	}
	return out
}

func TestWarnDoubledWorkspacePrefixInResources(t *testing.T) {
	params := []string{
		"--in=/Workspace/${var.in_workspace}/b",
		"/Workspace${var.cfg.dir}/c /Workspace${var.list[0]}/d",
		"/Workspace${variables.in_workspace.value}/e",
		// No warning: the value is outside /Workspace, or "/Workspace" doesn't start the path.
		"/Workspace${var.shared}/f",
		"/Workspace${var.suffix}",
		"/data/Workspace${var.in_workspace}",
		"/WorkspaceData${var.in_workspace}",
		"dbfs:/Workspace${var.in_workspace}",
		"${var.shared}/Workspace${var.in_workspace}",
		// Warned about once.
		"--a=/Workspace${var.in_workspace}/x --b=/Workspace${var.in_workspace}/y",
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{FilePath: "/Workspace/Users/test/files"},
			Variables: map[string]*variable.Variable{
				"in_workspace": {Value: "/Workspace/Users/test/x"},
				"shared":       {Value: "/Shared/example"},
				"suffix":       {Value: "-cache"},
				"cfg":          {Value: map[string]any{"dir": "/Workspace/Users/test/c"}},
				"list":         {Value: []any{"/Workspace/Users/test/l"}},
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": {
						JobSettings: jobs.JobSettings{
							Tasks: []jobs.Task{{
								SparkPythonTask: &jobs.SparkPythonTask{
									PythonFile: "/Workspace${workspace.file_path}/a.py",
									Parameters: slices.Clone(params),
								},
							}},
						},
					},
				},
				Secrets: map[string]*resources.Secret{
					"s": {Secret: catalog.Secret{Value: "/Workspace${var.in_workspace}?token=abc"}},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, WarnDoubledWorkspacePrefixInResources())
	const doubled = " resolves to a path that starts with /Workspace/Workspace. Please update it to use "
	require.ElementsMatch(t, []string{
		`substring "/Workspace${workspace.file_path}" found in "/Workspace${workspace.file_path}/a.py"` + doubled + `"${workspace.file_path}" instead.`,
		`substring "/Workspace/${var.in_workspace}" found in "--in=/Workspace/${var.in_workspace}/b"` + doubled + `"${var.in_workspace}" instead.`,
		`substring "/Workspace${var.cfg.dir}" found in "/Workspace${var.cfg.dir}/c /Workspace${var.list[0]}/d"` + doubled + `"${var.cfg.dir}" instead.`,
		`substring "/Workspace${var.list[0]}" found in "/Workspace${var.cfg.dir}/c /Workspace${var.list[0]}/d"` + doubled + `"${var.list[0]}" instead.`,
		`substring "/Workspace${variables.in_workspace.value}" found in "/Workspace${variables.in_workspace.value}/e"` + doubled + `"${variables.in_workspace.value}" instead.`,
		`substring "/Workspace${var.in_workspace}" found in "--a=/Workspace${var.in_workspace}/x --b=/Workspace${var.in_workspace}/y"` + doubled + `"${var.in_workspace}" instead.`,
		`substring "/Workspace${var.in_workspace}" found in a sensitive field` + doubled + `"${var.in_workspace}" instead.`,
	}, warningSummaries(diags))

	// Only a warning: nothing changes.
	task := b.Config.Resources.Jobs["test_job"].Tasks[0].SparkPythonTask
	require.Equal(t, "/Workspace${workspace.file_path}/a.py", task.PythonFile)
	require.Equal(t, params, task.Parameters)
	require.Equal(t, "/Workspace${var.in_workspace}?token=abc", b.Config.Resources.Secrets["s"].Value)
}

func TestWarnDoubledWorkspacePrefixInVariables(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				// As in the templates' prod target: references after the /Workspace/ prefix.
				RootPath:     "/Workspace/Users/test/.bundle/${bundle.name}/${bundle.target}",
				FilePath:     "${workspace.root_path}/files",
				ArtifactPath: "/Shared/artifacts",
			},
			Variables: map[string]*variable.Variable{
				"root_ref":     {Value: "${workspace.root_path}"},
				"through_var":  {Value: "/Workspace${var.root_ref}/v"},
				"on_dbfs":      {Value: "dbfs:/Workspace${workspace.file_path}/d"},
				"from_env":     {Value: "/Workspace${workspace.file_path}/e?token=abc"},
				"from_file":    {Value: "/Workspace/${workspace.file_path}/f"},
				"outside":      {Value: "/Workspace${workspace.artifact_path}/o"},
				"from_default": {Value: "/Workspace${workspace.file_path}/d"},
			},
		},
	}
	env := variable.Provenance{Winner: variable.Origin{Kind: variable.OriginEnvironment}}
	b.Config.RecordVariableProvenance("from_env", env)
	b.Config.RecordVariableProvenance("from_file", variable.Provenance{Winner: variable.Origin{Kind: variable.OriginOverridesFile}})
	b.Config.RecordVariableProvenance("outside", env)
	b.Config.RecordVariableProvenance("through_var", env)
	b.Config.RecordVariableProvenance("on_dbfs", env)

	diags := bundle.Apply(t.Context(), b, WarnDoubledWorkspacePrefixInVariables())
	const doubled = " resolves to a path that starts with /Workspace/Workspace. Please update it to use "
	// The values are not quoted; the artifact path is outside /Workspace; the default is
	// RewriteWorkspacePrefix's.
	require.ElementsMatch(t, []string{
		`substring "/Workspace${workspace.file_path}" found in variable "from_env"` + doubled + `"${workspace.file_path}" instead.`,
		`substring "/Workspace/${workspace.file_path}" found in variable "from_file"` + doubled + `"${workspace.file_path}" instead.`,
		`substring "/Workspace${var.root_ref}" found in variable "through_var"` + doubled + `"${var.root_ref}" instead.`,
	}, warningSummaries(diags))
	require.Equal(t, "/Workspace${workspace.file_path}/e?token=abc", b.Config.Variables["from_env"].Value)
	require.Equal(t, "/Workspace/${workspace.file_path}/f", b.Config.Variables["from_file"].Value)
}

func TestRewriteWorkspacePrefixSensitiveValues(t *testing.T) {
	sensitive := true
	b := &bundle.Bundle{
		Config: config.Root{
			Variables: map[string]*variable.Variable{
				"secret": {Value: "/Workspace${workspace.root_path}/s3cr3t", Sensitive: &sensitive},
			},
			Resources: config.Resources{
				Secrets: map[string]*resources.Secret{
					"s": {Secret: catalog.Secret{Value: "/Workspace${workspace.file_path}/s3cr3t"}},
				},
			},
		},
	}
	diags := bundle.Apply(t.Context(), b, RewriteWorkspacePrefix())
	require.ElementsMatch(t, []string{
		`substring "/Workspace${workspace.root_path}" found in a sensitive field. Please update it to use "${workspace.root_path}" instead.`,
		`substring "/Workspace${workspace.file_path}" found in a sensitive field. Please update it to use "${workspace.file_path}" instead.`,
	}, warningSummaries(diags))
	require.Equal(t, "${workspace.root_path}/s3cr3t", b.Config.Variables["secret"].Value)
	require.Equal(t, "${workspace.file_path}/s3cr3t", b.Config.Resources.Secrets["s"].Value)
}

// A workspace path written as "/Workspace${workspace.root_path}/..." resolves under
// /Workspace whatever the root path is, so a reference to it after "/Workspace" doubles.
func TestWarnDoubledWorkspacePrefixThroughPrefixedWorkspacePath(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Workspace: config.Workspace{
				RootPath: "/Shared/example",
				FilePath: "/Workspace${workspace.root_path}/files",
			},
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": {
						JobSettings: jobs.JobSettings{
							Tasks: []jobs.Task{{
								SparkPythonTask: &jobs.SparkPythonTask{PythonFile: "/Workspace${workspace.file_path}/a.py"},
							}},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, WarnDoubledWorkspacePrefixInResources())
	require.Equal(t, []string{
		`substring "/Workspace${workspace.file_path}" found in "/Workspace${workspace.file_path}/a.py" resolves to a path that starts with /Workspace/Workspace. Please update it to use "${workspace.file_path}" instead.`,
	}, warningSummaries(diags))
}

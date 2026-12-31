package validate

import (
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

func TestJobEnvironmentDependencySize(t *testing.T) {
	// A segment that makes each dependency longer than the limit.
	long := strings.Repeat("a", maxEnvironmentDependencyBytes)

	testCases := []struct {
		name       string
		dependency string
		wantError  bool
	}{
		{
			// Translated before validation, so the value is final.
			name:       "pip flag with a workspace path",
			dependency: "-r /Workspace/Users/user@example.test/.bundle/" + long + "/requirements.txt",
			wantError:  true,
		},
		{
			// The upload replaces it with the workspace path of the uploaded file.
			name:       "local wheel",
			dependency: "./dist/" + long + ".whl",
		},
		{
			name:       "resource reference",
			dependency: "${resources.volumes.wheels.volume_path}/" + long + ".whl",
		},
		{
			name:       "artifact reference",
			dependency: "${artifacts.my_wheel.files[0].remote_path}" + long,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b := &bundle.Bundle{
				Config: config.Root{
					Resources: config.Resources{
						Jobs: map[string]*resources.Job{
							"job1": {
								JobSettings: jobs.JobSettings{
									Environments: []jobs.JobEnvironment{
										{
											EnvironmentKey: "default",
											Spec: &compute.Environment{
												Dependencies: []string{tc.dependency},
											},
										},
									},
								},
							},
						},
					},
				},
			}

			diags := JobEnvironmentDependencySize().Apply(t.Context(), b)
			if tc.wantError {
				assert.Len(t, diags, 1)
				assert.Error(t, diags.Error())
			} else {
				assert.Empty(t, diags)
			}
		})
	}
}

func TestJobEnvironmentDependencySizeWithoutSpec(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"job1": {
						JobSettings: jobs.JobSettings{
							Environments: []jobs.JobEnvironment{
								{EnvironmentKey: "default"},
							},
						},
					},
				},
			},
		},
	}

	diags := JobEnvironmentDependencySize().Apply(t.Context(), b)
	assert.Empty(t, diags)
}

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
	"github.com/stretchr/testify/require"
)

func TestJobEnvironmentDependencySize(t *testing.T) {
	// A segment that makes each dependency longer than the limit.
	long := strings.Repeat("a", maxEnvironmentDependencyBytes)

	testCases := []struct {
		name       string
		dependency string
		wantError  bool
		wantDetail string
	}{
		{
			name:       "requirement with hashes",
			dependency: "pkg==1 --hash=sha256:" + long,
			wantError:  true,
			wantDetail: `The entry is in environment "default" of job "job1". To keep it, move it into a requirements file and list that file as "-r <path>".`,
		},
		{
			// Translated before validation, so the value is final. It already names a
			// requirements file, so the detail gives no hint.
			name:       "pip flag with a workspace path",
			dependency: "-r /Workspace/Users/user@example.test/.bundle/" + long + "/requirements.txt",
			wantError:  true,
			wantDetail: `The entry is in environment "default" of job "job1".`,
		},
		{
			// The upload replaces it with the workspace path of the uploaded file.
			name:       "local wheel",
			dependency: "./dist/" + long + ".whl",
		},
		{
			// The --hash option makes these entries non-local, so only the reference
			// skips them.
			name:       "resource reference",
			dependency: "${resources.volumes.wheels.volume_path}/pkg.whl --hash=sha256:" + long,
		},
		{
			name:       "artifact reference",
			dependency: "${artifacts.my_wheel.files[0].remote_path} --hash=sha256:" + long,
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
				require.Len(t, diags, 1)
				assert.Error(t, diags.Error())
				assert.Equal(t, tc.wantDetail, diags[0].Detail)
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

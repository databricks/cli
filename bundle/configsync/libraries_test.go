package configsync

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

func TestLocalLibraryFieldsEnvironmentDependencies(t *testing.T) {
	for _, tc := range []struct {
		dep      string
		expected []string
	}{
		{
			dep:      "./dist/test.whl",
			expected: []string{"resources.jobs.job.environments[0].spec.dependencies"},
		},
		{
			dep: " azure-communication-email==1.0.0b1",
		},
		{
			dep: "com.databricks:spark-xml_2.12:0.17.0",
		},
	} {
		job := &resources.Job{}
		job.Environments = []jobs.JobEnvironment{{
			EnvironmentKey: "env",
			Spec:           &compute.Environment{Dependencies: []string{"requests==2.32.0", tc.dep}},
		}}
		b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{Jobs: map[string]*resources.Job{"job": job}}}}

		var got []string
		for _, p := range LocalLibraryFields(b) {
			got = append(got, p.String())
		}
		assert.Equal(t, tc.expected, got, tc.dep)
	}
}

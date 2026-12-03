package utils

import (
	"context"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest/termtest"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptResourceSelectsEachOfSameNamedJobs(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Resources: config.Resources{Jobs: map[string]*resources.Job{
			"job_b": {JobSettings: jobs.JobSettings{Name: "same"}},
			"job_a": {JobSettings: jobs.JobSettings{Name: "same"}},
		}},
	}}
	extra := []cmdio.Tuple{{Name: "Script: my_script", Id: "my_script"}}

	// Items are sorted by title, then by key: job_a, job_b, my_script.
	for i, want := range []string{"job_a", "job_b", "my_script"} {
		tm := termtest.Run(t, func(ctx context.Context) (string, error) {
			return PromptResource(ctx, b, "Pick one", extra)
		})
		tm.WaitFor("Script: my_script")
		for range i {
			tm.Type(termtest.KeyDown)
		}
		tm.Type(termtest.KeyEnter)
		got, err := tm.Result()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

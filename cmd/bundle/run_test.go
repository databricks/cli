package bundle

import (
	"context"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio/cmdiotest/termtest"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Two jobs with the same name (or both without a name) get the same prompt title.
func TestPromptRunArgumentSameNameJobs(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Resources: config.Resources{Jobs: map[string]*resources.Job{
			"job_a": {JobSettings: jobs.JobSettings{Name: "same"}},
			"job_b": {JobSettings: jobs.JobSettings{Name: "same"}},
		}},
		Scripts: map[string]config.Script{"my_script": {Content: "true"}},
	}}

	tm := termtest.Run(t, func(ctx context.Context) (string, error) {
		return promptRunArgument(ctx, b)
	})
	tm.WaitFor("Script: my_script")
	screen := tm.Snapshot()
	tm.Type(termtest.KeyCtrlC)
	_, err := tm.Result()
	require.Error(t, err)

	// BUG: only one of job_a and job_b is listed, so the other can't be selected.
	// The prompt should list both.
	assert.Equal(t, 1, strings.Count(screen, "Job: same"), screen)
}

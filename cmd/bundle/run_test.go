package bundle

import (
	"context"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest/termtest"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

// Two jobs with the same name, or both without a name, get the same prompt title.
func TestPromptRunArgumentSameNameJobs(t *testing.T) {
	for _, name := range []string{"same", ""} {
		t.Run("name="+name, func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{
				Resources: config.Resources{Jobs: map[string]*resources.Job{
					"job_a": {JobSettings: jobs.JobSettings{Name: name}},
					"job_b": {JobSettings: jobs.JobSettings{Name: name}},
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
			assert.ErrorIs(t, err, cmdio.ErrCtrlC)

			// BUG: only one of job_a and job_b is listed, so the other can't be selected.
			// The prompt should list both. TrimSpace: the screen drops the trailing
			// space of an unnamed job's title.
			assert.Equal(t, 1, strings.Count(screen, strings.TrimSpace("Job: "+name)), screen)
		})
	}
}

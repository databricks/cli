package bundle

import (
	"context"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/cmdio/cmdiotest"
	"github.com/databricks/cli/libs/termemu"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

// Two jobs with the same name get the same prompt title. Unnamed jobs collide
// too: initialization names every one of them "Untitled".
func TestPromptRunArgumentSameNameJobs(t *testing.T) {
	for _, name := range []string{"same", "Untitled"} {
		t.Run("name="+name, func(t *testing.T) {
			b := &bundle.Bundle{Config: config.Root{
				Resources: config.Resources{Jobs: map[string]*resources.Job{
					"job_a": {JobSettings: jobs.JobSettings{Name: name}},
					"job_b": {JobSettings: jobs.JobSettings{Name: name}},
				}},
				Scripts: map[string]config.Script{"my_script": {Content: "true"}},
			}}

			tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
				return promptRunArgument(ctx, b)
			})
			tm.WaitForScreen("Script: my_script")
			screen := tm.Snapshot().Text()
			tm.Type(termemu.KeyCtrlC)
			_, err := tm.Result()
			assert.ErrorIs(t, err, cmdio.ErrCtrlC)

			assert.Contains(t, screen, "Job: "+name+" (job_a)", screen)
			assert.Contains(t, screen, "Job: "+name+" (job_b)", screen)
		})
	}
}

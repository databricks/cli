package utils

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
	"github.com/stretchr/testify/require"
)

func sameNamedJobsBundle() *bundle.Bundle {
	return &bundle.Bundle{Config: config.Root{
		Resources: config.Resources{Jobs: map[string]*resources.Job{
			"job_b":  {JobSettings: jobs.JobSettings{Name: "same"}},
			"job_a":  {JobSettings: jobs.JobSettings{Name: "same"}},
			"job_c":  {JobSettings: jobs.JobSettings{Name: "other"}},
			"unique": {JobSettings: jobs.JobSettings{Name: "zzz"}},
		}},
	}}
}

func TestPromptResourceSelectsEachOfSameNamedJobs(t *testing.T) {
	b := sameNamedJobsBundle()
	extra := []cmdio.Tuple{{Name: "Script: my_script", Id: "my_script"}}

	// Items are sorted by title: "Job: other", "Job: same (job_a)",
	// "Job: same (job_b)", "Job: zzz", "Script: my_script".
	for i, want := range []string{"job_c", "job_a", "job_b", "unique", "my_script"} {
		tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
			return PromptResource(ctx, b, "Pick one", extra)
		})
		tm.WaitForScreen("Script: my_script")
		for range i {
			tm.Type(termemu.KeyDown)
		}
		tm.Type(termemu.KeyEnter)
		got, err := tm.Result()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestPromptResourceDisambiguatesOnlyCollidingTitles(t *testing.T) {
	b := sameNamedJobsBundle()
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return PromptResource(ctx, b, "Pick one", nil)
	})
	tm.WaitForScreen("Job: zzz")
	screen := tm.Snapshot().Text()
	tm.Type(termemu.KeyCtrlC)
	_, err := tm.Result()
	assert.ErrorIs(t, err, cmdio.ErrCtrlC)

	// The first row is highlighted, which appends its key on its own.
	assert.Equal(t, `Search: █
? Pick one:
  Job: other (job_c)
  Job: same (job_a)
  Job: same (job_b)
  Job: zzz`, screen)
}

func TestPromptResourceSearchFindsSameNamedJobByKey(t *testing.T) {
	b := sameNamedJobsBundle()
	tm := cmdiotest.StartOnPipeterm(t, func(ctx context.Context) (string, error) {
		return PromptResource(ctx, b, "Pick one", nil)
	})
	tm.WaitForScreen("Job: zzz")
	tm.Type("job_b")
	tm.Type(termemu.KeyEnter)
	got, err := tm.Result()
	require.NoError(t, err)
	assert.Equal(t, "job_b", got)
}

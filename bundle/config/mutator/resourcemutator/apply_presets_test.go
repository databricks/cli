package resourcemutator

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/zeroops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyPresetsSkipsNilQualityMonitors(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Presets: config.Presets{
				TriggerPauseStatus: config.Paused,
			},
			Resources: config.Resources{
				QualityMonitors: map[string]*resources.QualityMonitor{
					// Python-generated configs can contain null resource entries that
					// bypass AllResourcesHaveValues, so ApplyPresets must skip them.
					"nil_monitor": nil,
					"monitor": {
						TableName: "monitor",
						CreateMonitor: catalog.CreateMonitor{
							OutputSchemaName: "catalog.schema",
							Schedule:         &catalog.MonitorCronSchedule{},
						},
					},
				},
			},
		},
	}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())
	assert.Nil(t, b.Config.Resources.QualityMonitors["monitor"].Schedule)
}

func TestApplyPresetsZeroOpsAgentsUnpaused(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Presets: config.Presets{TriggerPauseStatus: config.Unpaused},
		Resources: config.Resources{
			ZeroOpsAgents: map[string]*resources.ZeroOpsAgent{
				"nil_agent": nil,
				"agent":     {DisplayName: "agent"},
			},
		},
	}}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())
	assert.Equal(t, zeroops.ZeroOpsAgentPauseStatusUnpaused, b.Config.Resources.ZeroOpsAgents["agent"].PauseStatus)
}

func TestApplyPresetsJobsMaxConcurrentRunsKeepsWrittenZero(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Presets: config.Presets{JobsMaxConcurrentRuns: 5},
		Resources: config.Resources{
			Jobs: map[string]*resources.Job{
				"absent": {},
				// Decoding records a written zero in ForceSendFields.
				"zero":  {JobSettings: jobs.JobSettings{ForceSendFields: []string{"MaxConcurrentRuns"}}},
				"three": {JobSettings: jobs.JobSettings{MaxConcurrentRuns: 3}},
			},
		},
	}}

	diags := bundle.Apply(t.Context(), b, ApplyPresets())
	require.NoError(t, diags.Error())
	assert.Equal(t, 5, b.Config.Resources.Jobs["absent"].MaxConcurrentRuns)
	assert.Equal(t, 0, b.Config.Resources.Jobs["zero"].MaxConcurrentRuns)
	assert.Equal(t, 3, b.Config.Resources.Jobs["three"].MaxConcurrentRuns)
}

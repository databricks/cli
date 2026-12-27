package rules

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/tags"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Development mode disables the deployment lock unless the configuration enables it.
func TestDevelopmentLockEnabled(t *testing.T) {
	enabled := true
	tcases := []struct {
		name   string
		value  *bool
		expect *bool
	}{
		{name: "not set", value: nil, expect: new(false)},
		{name: "explicitly enabled", value: &enabled, expect: &enabled},
	}
	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			got := developmentLockEnabled(t.Context(), tcase.value, tcase.value != nil, config.Development)
			assert.Equal(t, tcase.expect, got)
		})
	}
}

// The dev tag is normalized the way the tags of the workspace are, which depends on the cloud.
func TestDevelopmentTagIsNormalizedPerCloud(t *testing.T) {
	user := &config.User{ShortName: "Héllö wörld?!"}
	tcases := []struct {
		name   string
		host   string
		expect string
	}{
		{name: "aws", host: "https://dbc-XXXXXXXX-YYYY.cloud.databricks.com/", expect: "Hello world__"},
		// Azure allows more characters than AWS.
		{name: "azure", host: "https://adb-xxx.y.azuredatabricks.net/", expect: "Héllö wörld?!"},
		{name: "gcp", host: "https://123.4.gcp.databricks.com/", expect: "Hello_world"},
	}
	for _, tcase := range tcases {
		t.Run(tcase.name, func(t *testing.T) {
			cloud := tags.ForCloud(&sdkconfig.Config{Host: tcase.host})
			out := developmentTags(nil, false, config.Development, user, cloud)
			assert.Equal(t, tcase.expect, out["dev"])
		})
	}
}

// A dev tag the configuration sets wins over the one development mode adds.
func TestDevelopmentTagKeepsTheConfiguredValue(t *testing.T) {
	user := &config.User{ShortName: "lennart"}
	cloud := tags.ForCloud(&sdkconfig.Config{Host: "https://dbc-XXXXXXXX-YYYY.cloud.databricks.com/"})
	out := developmentTags(map[string]string{"custom": "tag", "dev": "foo"}, true, config.Development, user, cloud)
	assert.Equal(t, map[string]string{"custom": "tag", "dev": "foo"}, out)
}

// A quality monitor drops a paused schedule, unless the schedule is explicitly unpaused.
func TestPausedQualityMonitorScheduleKeepsExplicitlyUnpaused(t *testing.T) {
	unpaused := &catalog.MonitorCronSchedule{PauseStatus: catalog.MonitorCronSchedulePauseStatusUnpaused}
	assert.Equal(t, unpaused, pausedQualityMonitorSchedule(unpaused, config.Paused))
	assert.Nil(t, pausedQualityMonitorSchedule(&catalog.MonitorCronSchedule{}, config.Paused))
}

// A data quality monitor drops a paused schedule, unless the schedule is explicitly unpaused.
func TestPausedDataQualityScheduleKeepsExplicitlyUnpaused(t *testing.T) {
	unpaused := &dataquality.CronSchedule{PauseStatus: dataquality.CronSchedulePauseStatusCronSchedulePauseStatusUnpaused}
	assert.Equal(t, unpaused, pausedDataQualitySchedule(unpaused, config.Paused))
	assert.Nil(t, pausedDataQualitySchedule(&dataquality.CronSchedule{}, config.Paused))
}

// An alert's schedule takes the trigger preset unless the schedule sets its own pause status.
func TestAlertScheduleKeepsItsOwnPauseStatus(t *testing.T) {
	cron := sql.CronSchedule{QuartzCronSchedule: "0 0 12 * * ?"}
	assert.Equal(t, sql.SchedulePauseStatusPaused, alertSchedule(cron, true, config.Paused).PauseStatus)
	cron.PauseStatus = sql.SchedulePauseStatusUnpaused
	assert.Equal(t, sql.SchedulePauseStatusUnpaused, alertSchedule(cron, true, config.Paused).PauseStatus)
	// An alert without a schedule has none to pause.
	assert.Empty(t, alertSchedule(sql.CronSchedule{}, true, config.Paused).PauseStatus)
}

// A model or experiment tag the resource sets itself wins over the preset tag with the same key.
func TestModelAndExperimentTagsKeepTheirOwnKey(t *testing.T) {
	preset := []presetTag{{key: "dev", value: "lennart"}}
	assert.Equal(t,
		[]ml.ModelTag{{Key: "dev", Value: "mine"}},
		modelTags([]ml.ModelTag{{Key: "dev", Value: "mine"}}, true, preset))
	assert.Equal(t, []ml.ModelTag{{Key: "dev", Value: "lennart"}}, modelTags(nil, false, preset))
	assert.Equal(t, []ml.ExperimentTag{{Key: "dev", Value: "lennart"}}, experimentTags(nil, false, preset))
}

// A paused pipeline is not continuous; an unpaused one keeps the value it sets.
func TestPausedPipelineIsNotContinuous(t *testing.T) {
	assert.False(t, pausedPipelineContinuous(true, true, config.Paused))
	assert.True(t, pausedPipelineContinuous(true, true, config.Unpaused))
}

// Dashboards and genie spaces take the name prefix in their titles, and a nil entry is skipped.
func TestPresetTitlesPrefixesDashboardsAndGenieSpaces(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Presets: config.Presets{NamePrefix: "[dev x] "},
		Resources: config.Resources{
			Dashboards: map[string]*resources.Dashboard{
				"d":   {DashboardConfig: resources.DashboardConfig{DisplayName: "dashboard"}},
				"nil": nil,
			},
			GenieSpaces: map[string]*resources.GenieSpace{
				"g": {GenieSpaceConfig: resources.GenieSpaceConfig{Title: "space"}},
			},
		},
	}}
	require.Empty(t, PresetTitles(t.Context(), b))
	assert.Equal(t, "[dev x] dashboard", b.Config.Resources.Dashboards["d"].DisplayName)
	assert.Equal(t, "[dev x] space", b.Config.Resources.GenieSpaces["g"].Title)
}

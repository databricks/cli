package rules

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/tags"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"github.com/databricks/databricks-sdk-go/service/dataquality"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
)

// Development mode disables the deployment lock unless the configuration enables it.
func TestDevelopmentLockEnabled(t *testing.T) {
	enabled, set := setDevelopmentLock(t.Context(), false, false, config.Development)
	assert.False(t, enabled)
	assert.True(t, set)
	enabled, set = setDevelopmentLock(t.Context(), true, true, config.Development)
	assert.True(t, enabled)
	assert.True(t, set)
	// Outside development an unset lock stays unset.
	_, set = setDevelopmentLock(t.Context(), false, false, config.Production)
	assert.False(t, set)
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
			out := setDevelopmentTags(nil, config.Development, user, cloud)
			assert.Equal(t, tcase.expect, out["dev"])
		})
	}
}

// A dev tag the configuration sets wins over the one development mode adds.
func TestDevelopmentTagKeepsTheConfiguredValue(t *testing.T) {
	user := &config.User{ShortName: "lennart"}
	cloud := tags.ForCloud(&sdkconfig.Config{Host: "https://dbc-XXXXXXXX-YYYY.cloud.databricks.com/"})
	out := setDevelopmentTags(map[string]string{"custom": "tag", "dev": "foo"}, config.Development, user, cloud)
	assert.Equal(t, map[string]string{"custom": "tag", "dev": "foo"}, out)
}

// A quality monitor drops a paused schedule, unless the schedule is explicitly unpaused.
func TestPausedQualityMonitorScheduleKeepsExplicitlyUnpaused(t *testing.T) {
	_, keep := rewriteQualityMonitorSchedule(catalog.MonitorCronSchedule{PauseStatus: catalog.MonitorCronSchedulePauseStatusUnpaused}, config.Paused)
	assert.True(t, keep)
	_, keep = rewriteQualityMonitorSchedule(catalog.MonitorCronSchedule{}, config.Paused)
	assert.False(t, keep)
}

// A data quality monitor drops a paused schedule, unless the schedule is explicitly unpaused.
func TestPausedDataQualityScheduleKeepsExplicitlyUnpaused(t *testing.T) {
	_, keep := rewriteDataQualitySchedule(dataquality.CronSchedule{PauseStatus: dataquality.CronSchedulePauseStatusCronSchedulePauseStatusUnpaused}, config.Paused)
	assert.True(t, keep)
	_, keep = rewriteDataQualitySchedule(dataquality.CronSchedule{}, config.Paused)
	assert.False(t, keep)
}

// An alert's schedule takes the trigger preset unless the schedule sets its own pause status.
func TestAlertScheduleKeepsItsOwnPauseStatus(t *testing.T) {
	cron := sql.CronSchedule{QuartzCronSchedule: "0 0 12 * * ?"}
	assert.Equal(t, sql.SchedulePauseStatusPaused, rewriteAlertSchedule(cron, config.Paused).PauseStatus)
	cron.PauseStatus = sql.SchedulePauseStatusUnpaused
	assert.Equal(t, sql.SchedulePauseStatusUnpaused, rewriteAlertSchedule(cron, config.Paused).PauseStatus)
	// An alert without a schedule has none to pause.
	assert.Empty(t, rewriteAlertSchedule(sql.CronSchedule{}, config.Paused).PauseStatus)
}

// A model or experiment tag the resource sets itself wins over the preset tag with the same key.
func TestModelAndExperimentTagsKeepTheirOwnKey(t *testing.T) {
	preset := []presetTag{{key: "dev", value: "lennart"}}
	assert.Equal(t,
		[]ml.ModelTag{{Key: "dev", Value: "mine"}},
		setModelTags([]ml.ModelTag{{Key: "dev", Value: "mine"}}, preset))
	assert.Equal(t, []ml.ModelTag{{Key: "dev", Value: "lennart"}}, setModelTags(nil, preset))
	assert.Equal(t, []ml.ExperimentTag{{Key: "dev", Value: "lennart"}}, setExperimentTags(nil, preset))
}

// A paused pipeline is not continuous; an unpaused one keeps the value it sets.
func TestPausedPipelineIsNotContinuous(t *testing.T) {
	assert.False(t, rewritePausedPipelineContinuous(true, config.Paused))
	assert.True(t, rewritePausedPipelineContinuous(true, config.Unpaused))
}

// A job without a name is named after the prefix, or "Untitled" when the prefix is empty too; an
// empty name the configuration writes stays empty.
func TestJobNameDefaultsAfterThePrefix(t *testing.T) {
	assert.Equal(t, "Untitled", setJobName("", "", false))
	assert.Equal(t, "[dev lennart] ", setJobName("", "[dev lennart] ", false))
	assert.Empty(t, setJobName("", "", true))
}

// The presets' max concurrent runs win over the default of one run; a written zero stays zero.
func TestJobMaxConcurrentRunsDefault(t *testing.T) {
	runs, present := defaultJobMaxConcurrentRuns(4, false)
	assert.Equal(t, 4, runs)
	assert.True(t, present)
	runs, present = defaultJobMaxConcurrentRuns(0, false)
	assert.Equal(t, 1, runs)
	assert.True(t, present)
	runs, present = defaultJobMaxConcurrentRuns(0, true)
	assert.Equal(t, 0, runs)
	assert.True(t, present)
}

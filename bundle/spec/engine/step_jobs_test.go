package engine

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator/resourcemutator"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermuteMovesBothLists(t *testing.T) {
	a := []string{"a", "b", "c", "d", "e"}
	b := []int{0, 1, 2, 3, 4}
	permute(a, b, []int{3, 0, 2, 4, 1})
	assert.Equal(t, []string{"d", "a", "c", "e", "b"}, a)
	assert.Equal(t, []int{3, 0, 2, 4, 1}, b)
}

func jobsState(j *resources.Job, m *JobMeta) *state {
	s := &state{cfg: &config.Root{}, root: &RootMeta{ResourcesMeta: &ResourcesMeta{JobsMeta: map[string]*JobMeta{"j": m}}}}
	s.cfg.Resources.Jobs = map[string]*resources.Job{"j": j}
	return s
}

func TestStepJobTasksSortsByKeyAndKeepsTheMetas(t *testing.T) {
	keys := []string{"c", "a", "", "b", "a"}
	j, m := &resources.Job{}, &JobMeta{}
	for i, k := range keys {
		j.Tasks = append(j.Tasks, jobs.Task{TaskKey: k, Description: string(rune('0' + i))})
		m.TasksMeta = append(m.TasksMeta, TaskMeta{Self: placed(nil, Pos{Line: int32(i + 1)}, Absent)})
	}
	jobsState(j, m).stepJobTasks()

	var got []string
	var lines []int32
	for i := range j.Tasks {
		got = append(got, j.Tasks[i].TaskKey+j.Tasks[i].Description)
		lines = append(lines, m.TasksMeta[i].Self.Pos(nil).Line)
	}
	// tasks with the same key keep their order; a task without a key comes first
	assert.Equal(t, []string{"2", "a1", "a4", "b3", "c0"}, got)
	assert.Equal(t, []int32{3, 2, 5, 4, 1}, lines)
}

func TestPoolClusterMatchesGo(t *testing.T) {
	cases := map[string]func() compute.ClusterSpec{
		"no pool": func() compute.ClusterSpec {
			return compute.ClusterSpec{NodeTypeId: "n", DriverNodeTypeId: "d", DriverInstancePoolId: "dp", EnableElasticDisk: true}
		},
		"pool": func() compute.ClusterSpec {
			return compute.ClusterSpec{
				InstancePoolId: "p", DriverInstancePoolId: "dp", NodeTypeId: "n", DriverNodeTypeId: "d", EnableElasticDisk: true,
				AwsAttributes:   &compute.AwsAttributes{InstanceProfileArn: "arn", ZoneId: "z", ForceSendFields: []string{"ZoneId"}},
				AzureAttributes: &compute.AzureAttributes{FirstOnDemand: 1},
				GcpAttributes:   &compute.GcpAttributes{GoogleServiceAccount: "sa", ZoneId: "z"},
			}
		},
		"pool, disk written as false": func() compute.ClusterSpec {
			return compute.ClusterSpec{InstancePoolId: "p", ForceSendFields: []string{"EnableElasticDisk"}}
		},
		"pool, nothing else": func() compute.ClusterSpec { return compute.ClusterSpec{InstancePoolId: "p"} },
	}
	for name, build := range cases {
		c, want, got := build(), build(), build()
		resourcemutator.ModifyRequestOnInstancePool(&want)
		m := &ClusterSpecMeta{}
		for i := range m.F {
			m.F[i].setPres(Set)
		}
		cm := specMeta(m)
		s := &state{}
		s.poolCluster(&got, &cm, "resources", "clusters", "c")
		assert.Equal(t, want, got, name)
		assert.Empty(t, s.diags, "%s: a value no file wrote gives no warning", name)
		if c.InstancePoolId != "" {
			assert.Equal(t, Absent, m.F[fClusterSpec_NodeTypeId].Pres(), name)
		} else {
			assert.Equal(t, Absent, m.F[fClusterSpec_DriverInstancePoolId].Pres(), name)
		}
	}
}

func TestPoolClusterGivesNoWarningForWrittenValues(t *testing.T) {
	c := compute.ClusterSpec{InstancePoolId: "p", NodeTypeId: "n", AwsAttributes: &compute.AwsAttributes{ZoneId: "z"}}
	m := &ClusterSpecMeta{}
	m.F[fClusterSpec_NodeTypeId] = placed(nil, Pos{File: 1, Line: 4, Col: 3}, Set)
	m.F[fClusterSpec_AwsAttributes] = placed(nil, Pos{File: 1, Line: 5, Col: 3}, Set)
	cm := specMeta(m)
	s := &state{meta: &Meta{Files: []string{"", "databricks.yml"}}}
	s.poolCluster(&c, &cm, "resources", "jobs", "j", "job_clusters", 0, "new_cluster")
	// Go drops these fields without a diagnostic (ModifyRequestOnInstancePool).
	assert.Empty(t, s.diags)
	assert.Empty(t, c.NodeTypeId)
}

func TestSendNumWorkers(t *testing.T) {
	var fm FieldMeta
	c := compute.ClusterSpec{}
	sendNumWorkers(&c, &fm)
	sendNumWorkers(&c, &fm)
	assert.Equal(t, []string{"NumWorkers"}, c.ForceSendFields, "listed once")
	assert.Equal(t, Set, fm.Pres())

	workers := compute.ClusterSpec{NumWorkers: 2}
	sendNumWorkers(&workers, &FieldMeta{})
	assert.Empty(t, workers.ForceSendFields)
	autoscale := compute.ClusterSpec{Autoscale: &compute.AutoScale{MaxWorkers: 2}}
	sendNumWorkers(&autoscale, &FieldMeta{})
	assert.Empty(t, autoscale.ForceSendFields)
	// a 0 a file wrote is sent; a reference that is not resolved is not a 0
	written := compute.ClusterSpec{}
	set := metaSet
	sendNumWorkers(&written, &set)
	assert.Equal(t, []string{"NumWorkers"}, written.ForceSendFields)
	pending := compute.ClusterSpec{}
	ref := metaSet
	ref.setRef(&Meta{}, 1)
	sendNumWorkers(&pending, &ref)
	assert.Empty(t, pending.ForceSendFields)
}

func TestStepTriggerPause(t *testing.T) {
	j := &resources.Job{Triggers: []jobs.TriggerConfiguration{{}, {PauseStatus: jobs.PauseStatusUnpaused}}}
	jm := &JobMeta{TriggersMeta: make([]TriggerConfigurationMeta, 2)}
	s := jobsState(j, jm)
	s.cfg.Presets.TriggerPauseStatus = config.Paused
	scheduled := &resources.Alert{Schedule: sql.CronSchedule{QuartzCronSchedule: "0 0 * * * ?"}}
	unscheduled := &resources.Alert{}
	s.cfg.Resources.Alerts = map[string]*resources.Alert{"a": scheduled, "b": unscheduled}
	s.root.ResourcesMeta.AlertsMeta = map[string]*AlertMeta{"a": {ScheduleMeta: &sql_CronScheduleMeta{}}, "b": {ScheduleMeta: &sql_CronScheduleMeta{}}}

	s.stepTriggerPause()
	assert.Equal(t, jobs.PauseStatusPaused, j.Triggers[0].PauseStatus)
	assert.Equal(t, Set, jm.TriggersMeta[0].F[fTriggerConfiguration_PauseStatus].Pres())
	assert.Equal(t, jobs.PauseStatusUnpaused, j.Triggers[1].PauseStatus, "a written status is kept")
	assert.Equal(t, sql.SchedulePauseStatusPaused, scheduled.Schedule.PauseStatus)
	assert.Empty(t, unscheduled.Schedule.PauseStatus, "an alert without a schedule gets no status")
}

// Go merges the resources of an app that have no name into one, without a diagnostic
// (libs/dyn/merge/elements_by_key.go).
func TestAppResourcesWithoutNameGiveNoDiagnostic(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`resources:
  apps:
    x:
      name: x
      source_code_path: .
      resources:
        - description: first
          secret: {scope: a, key: k, permission: READ}
        - description: second
          secret: {scope: b, key: k, permission: READ}
`)
	assert.Empty(t, ds)
	require.Len(t, cfg.Resources.Apps["x"].Resources, 1)
	assert.Equal(t, "second", cfg.Resources.Apps["x"].Resources[0].Description)
}

// A pause status of the presets that is neither PAUSED nor UNPAUSED is an error with a location and
// no path (apply_presets.go:371-380).
func TestInvalidPauseStatusOfThePresets(t *testing.T) {
	_, _, ds := loadText(t, refBundleHead+"presets:\n  trigger_pause_status: SOMETIMES\nresources:\n  jobs:\n    j:\n      name: j\n")
	require.Equal(t, []string{"Invalid value for trigger_pause_status, should be PAUSED or UNPAUSED"}, summaries(ds, diag.Error))
	for _, d := range ds {
		if d.Severity == diag.Error {
			assert.Empty(t, d.Paths)
			assert.Len(t, d.Locations, 1)
		}
	}
}

// Go replaces the deployment block a file wrote for a job or a pipeline, without a diagnostic
// (annotate_jobs.go:27-30, annotate_pipelines.go:23-26).
func TestWrittenDeploymentBlockIsReplacedWithoutDiagnostic(t *testing.T) {
	cfg, _, ds := loadText(t, refBundleHead+`resources:
  jobs:
    j:
      name: j
      deployment:
        kind: BUNDLE
        metadata_file_path: /tmp/metadata.json
  pipelines:
    p:
      name: p
      deployment:
        kind: BUNDLE
        metadata_file_path: /tmp/metadata.json
`)
	assert.Empty(t, ds)
	want := cfg.Workspace.StatePath + "/metadata.json"
	assert.Equal(t, want, cfg.Resources.Jobs["j"].Deployment.MetadataFilePath)
	assert.Equal(t, want, cfg.Resources.Pipelines["p"].Deployment.MetadataFilePath)
}

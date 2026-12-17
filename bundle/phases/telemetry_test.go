package phases

import (
	"context"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
)

func TestRecordIdentityMeOutcome(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
	}{
		{
			name: "success",
			key:  "identity_me.ok",
		},
		{
			name: "status",
			key:  "identity_me.status_404",
		},
		{
			name: "error",
			key:  "identity_me.error",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outcome := make(chan string, 1)
			outcome <- tc.key
			b := &bundle.Bundle{
				IdentityMeOutcome:  outcome,
				IdentityMeDeadline: time.Now().Add(time.Second),
			}

			recordIdentityMeOutcome(t.Context(), b)

			assert.Equal(t, []protos.BoolMapEntry{{Key: tc.key, Value: true}}, b.Metrics.BoolValues)
			assert.Nil(t, b.IdentityMeOutcome)
			assert.True(t, b.IdentityMeDeadline.IsZero())
		})
	}
}

func TestRecordIdentityMeOutcomeTimesOutAtDeadline(t *testing.T) {
	b := &bundle.Bundle{
		IdentityMeOutcome:  make(chan string),
		IdentityMeDeadline: time.Now().Add(-time.Second),
	}
	start := time.Now()

	recordIdentityMeOutcome(t.Context(), b)

	assert.Equal(t, []protos.BoolMapEntry{{Key: "identity_me.timeout", Value: true}}, b.Metrics.BoolValues)
	assert.Less(t, time.Since(start), 100*time.Millisecond)
	assert.Nil(t, b.IdentityMeOutcome)
}

func TestRecordIdentityMeOutcomePrefersResultAfterDeadline(t *testing.T) {
	// The result is ready and the deadline has passed, as after most deploys.
	// Repeat so that a random pick between the two would fail.
	for range 100 {
		outcome := make(chan string, 1)
		outcome <- "identity_me.ok"
		b := &bundle.Bundle{
			IdentityMeOutcome:  outcome,
			IdentityMeDeadline: time.Now().Add(-time.Second),
		}

		recordIdentityMeOutcome(t.Context(), b)

		if !assert.Equal(t, []protos.BoolMapEntry{{Key: "identity_me.ok", Value: true}}, b.Metrics.BoolValues) {
			break
		}
	}
}

func TestRecordIdentityMeOutcomeCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	outcome := make(chan string, 1)
	outcome <- "identity_me.ok"
	b := &bundle.Bundle{
		IdentityMeOutcome:  outcome,
		IdentityMeDeadline: time.Now().Add(time.Second),
	}

	recordIdentityMeOutcome(ctx, b)

	assert.Empty(t, b.Metrics.BoolValues)
}

func TestUploadFileSizeBucket(t *testing.T) {
	tests := []struct {
		size     int64
		expected int
	}{
		{size: 0, expected: 0},
		{size: 255, expected: 0},
		// A size equal to a bound belongs in the next bucket (bounds are exclusive).
		{size: 256, expected: 1},
		{size: 511, expected: 1},
		{size: 512, expected: 2},
		{size: 1023, expected: 2},
		{size: 1 << 10, expected: 3},
		{size: 1440, expected: 3},
		{size: 2<<10 - 1, expected: 3},
		{size: 2 << 10, expected: 4},
		{size: 256 << 10, expected: 11},
		{size: 512 << 10, expected: 12},
		{size: 1 << 20, expected: 13},
		{size: 8 << 20, expected: 16},
		{size: 64<<20 - 1, expected: 18},
		// The final bucket captures everything at least as large as the last bound.
		{size: 64 << 20, expected: 19},
		{size: 1 << 40, expected: 19},
	}

	for _, tc := range tests {
		assert.Equal(t, tc.expected, uploadFileSizeBucket(tc.size), "size=%d", tc.size)
	}
}

type fakeSizer int64

func (s fakeSizer) Size() (int64, bool) { return int64(s), true }

// unknownSizer models a file whose size cannot be determined (stat failure).
type unknownSizer struct{}

func (unknownSizer) Size() (int64, bool) { return 0, false }

func TestUploadFileSizeHistogram(t *testing.T) {
	files := []sizer{
		fakeSizer(0),        // bucket 0  (< 256 B)
		fakeSizer(255),      // bucket 0
		fakeSizer(256),      // bucket 1  (256 B is an exclusive bound -> next bucket)
		fakeSizer(1440),     // bucket 3  (1-2 KiB)
		fakeSizer(64 << 20), // bucket 19 (>= 64 MiB, final bucket)
		fakeSizer(1 << 40),  // bucket 19
	}

	expected := make([]int64, len(uploadFileSizeBucketBounds))
	expected[0] = 2
	expected[1] = 1
	expected[3] = 1
	expected[19] = 2

	assert.Equal(t, expected, uploadFileSizeHistogram(files))
}

// A single unmeasurable file omits the whole histogram, so we never emit a
// partial (and therefore misleading) distribution.
func TestUploadFileSizeHistogramUnknownSizeOmitsHistogram(t *testing.T) {
	files := []sizer{fakeSizer(100), unknownSizer{}, fakeSizer(2000)}
	assert.Nil(t, uploadFileSizeHistogram(files))
}

func TestUploadFileSizeHistogramEmpty(t *testing.T) {
	assert.Nil(t, uploadFileSizeHistogram(nil))
}

func TestCollectTaskTypes(t *testing.T) {
	jobs := map[string]*resources.Job{
		"nil": nil,
		"a": {JobSettings: jobs.JobSettings{Tasks: []jobs.Task{
			{TaskKey: "nb", NotebookTask: &jobs.NotebookTask{NotebookPath: "/nb"}},
			{TaskKey: "train", AiRuntimeTask: &jobs.AiRuntimeTask{Experiment: "exp"}},
		}}},
		"b": {JobSettings: jobs.JobSettings{Tasks: []jobs.Task{
			// for_each wrapping a spark_python_task: both the wrapper and the
			// nested task type should be recorded.
			{TaskKey: "fan", ForEachTask: &jobs.ForEachTask{Task: jobs.Task{
				SparkPythonTask: &jobs.SparkPythonTask{PythonFile: "main.py"},
			}}},
		}}},
	}
	assert.Equal(t, []string{
		"has_ai_runtime_task",
		"has_for_each_task",
		"has_notebook_task",
		"has_spark_python_task",
	}, collectTaskTypes(jobs))

	assert.Empty(t, collectTaskTypes(nil))
}

// aiRuntimeJob builds a job with a single ai_runtime_task, plus optionally an extra
// no-op task to make it multi-task.
func aiRuntimeJob(extraTask bool) *resources.Job {
	tasks := []jobs.Task{{
		TaskKey:       "train",
		AiRuntimeTask: &jobs.AiRuntimeTask{Experiment: "exp"},
	}}
	if extraTask {
		tasks = append(tasks, jobs.Task{TaskKey: "prep"})
	}
	return &resources.Job{Tasks: tasks}
}

func TestAiRuntimeTaskMetrics(t *testing.T) {
	scheduledJob := aiRuntimeJob(false)
	scheduledJob.Schedule = &jobs.CronSchedule{QuartzCronExpression: "0 0 * * * ?"}

	forEachJob := &resources.Job{Tasks: []jobs.Task{{
		TaskKey:     "fanout",
		ForEachTask: &jobs.ForEachTask{Task: jobs.Task{AiRuntimeTask: &jobs.AiRuntimeTask{Experiment: "exp"}}},
	}}}

	tests := []struct {
		name                 string
		jobs                 map[string]*resources.Job
		scheduled, multitask []bool
	}{
		{
			name: "no jobs",
			jobs: nil,
		},
		{
			name: "job without ai_runtime_task",
			jobs: map[string]*resources.Job{"j": {JobSettings: jobs.JobSettings{Tasks: []jobs.Task{{TaskKey: "notebook"}}}}},
		},
		{
			name:      "single task",
			jobs:      map[string]*resources.Job{"j": aiRuntimeJob(false)},
			scheduled: []bool{false}, multitask: []bool{false},
		},
		{
			name:      "multi-task",
			jobs:      map[string]*resources.Job{"j": aiRuntimeJob(true)},
			scheduled: []bool{false}, multitask: []bool{true},
		},
		{
			name:      "scheduled single task",
			jobs:      map[string]*resources.Job{"j": scheduledJob},
			scheduled: []bool{true}, multitask: []bool{false},
		},
		{
			name:      "for_each nested ai_runtime_task",
			jobs:      map[string]*resources.Job{"j": forEachJob},
			scheduled: []bool{false}, multitask: []bool{false},
		},
		{
			name:      "nil job is skipped",
			jobs:      map[string]*resources.Job{"j": nil, "k": aiRuntimeJob(false)},
			scheduled: []bool{false}, multitask: []bool{false},
		},
		{
			name:      "jobs that differ record both values",
			jobs:      map[string]*resources.Job{"j": scheduledJob, "k": aiRuntimeJob(true)},
			scheduled: []bool{true, false}, multitask: []bool{true, false},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var telemetry bundle.Telemetry
			aiRuntimeTaskMetrics(tc.jobs, &telemetry)
			assert.Equal(t, tc.scheduled, telemetry.AiRuntimeTaskScheduled.Values(), "scheduled")
			assert.Equal(t, tc.multitask, telemetry.AiRuntimeTaskMultitask.Values(), "multitask")
		})
	}
}

func TestPydabsMetrics(t *testing.T) {
	pythonConfig := config.Python{
		Resources: []string{"resources:load_resources"},
		Mutators:  []string{"mutators:m1", "mutators:m2"},
	}
	metrics := bundle.Metrics{
		PythonAddedResources:   map[string]int64{"jobs": 2, "pipelines": 1},
		PythonUpdatedResources: map[string]int64{"jobs": 3, "apps": 1},
		PythonConfigSection:    protos.PydabsConfigSectionPython,
	}
	expected := &protos.BundleDeployPydabs{
		ResourceLoadersCount:  1,
		ResourceMutatorsCount: 2,
		AddedResourcesCount:   3,
		UpdatedResourcesCount: 4,
		Resources: []protos.PydabsResourceTypeCount{
			{ResourceType: "apps", AddedCount: 0, UpdatedCount: 1},
			{ResourceType: "jobs", AddedCount: 2, UpdatedCount: 3},
			{ResourceType: "pipelines", AddedCount: 1, UpdatedCount: 0},
		},
		ConfigSection: protos.PydabsConfigSectionPython,
	}

	b := &bundle.Bundle{Config: config.Root{Experimental: &config.Experimental{Python: pythonConfig}}, Metrics: metrics}
	assert.Equal(t, expected, pydabsMetrics(b))
}

func TestTrackedFileCountBucket(t *testing.T) {
	tests := []struct {
		count int64
		want  protos.GitTrackedFileCountBucket
	}{
		{0, protos.GitTrackedFileCountUnder1K},
		{999, protos.GitTrackedFileCountUnder1K},
		{1_000, protos.GitTrackedFileCount1KTo5K},
		{4_999, protos.GitTrackedFileCount1KTo5K},
		{5_000, protos.GitTrackedFileCount5KTo10K},
		{10_000, protos.GitTrackedFileCount10KTo20K},
		{19_999, protos.GitTrackedFileCount10KTo20K},
		{20_000, protos.GitTrackedFileCount20KTo50K},
		{50_000, protos.GitTrackedFileCount50KTo100K},
		{99_999, protos.GitTrackedFileCount50KTo100K},
		{100_000, protos.GitTrackedFileCount100KTo500K},
		{499_999, protos.GitTrackedFileCount100KTo500K},
		{500_000, protos.GitTrackedFileCount500KTo1M},
		{1_000_000, protos.GitTrackedFileCountOver1M},
		{5_000_000, protos.GitTrackedFileCountOver1M},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, trackedFileCountBucket(tt.count), "count %d", tt.count)
	}
}

func TestPackSizeBucket(t *testing.T) {
	const mb = int64(1 << 20)
	tests := []struct {
		size int64
		want protos.GitPackSizeBucket
	}{
		{0, protos.GitPackSizeUnder10MB},
		{10*mb - 1, protos.GitPackSizeUnder10MB},
		{10 * mb, protos.GitPackSize10MBTo100MB},
		{100 * mb, protos.GitPackSize100MBTo500MB},
		{500*mb - 1, protos.GitPackSize100MBTo500MB},
		{500 * mb, protos.GitPackSize500MBTo1GB},
		{1024 * mb, protos.GitPackSize1GBTo2GB},
		{2048*mb - 1, protos.GitPackSize1GBTo2GB},
		{2048 * mb, protos.GitPackSize2GBTo5GB},
		{5*1024*mb - 1, protos.GitPackSize2GBTo5GB},
		{5 * 1024 * mb, protos.GitPackSize5GBTo20GB},
		{20 * 1024 * mb, protos.GitPackSizeOver20GB},
		{100 * 1024 * mb, protos.GitPackSizeOver20GB},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, packSizeBucket(tt.size), "size %d", tt.size)
	}
}

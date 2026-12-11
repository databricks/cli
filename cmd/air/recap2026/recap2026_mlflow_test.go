package recap2026

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hourMillis = int64(time.Hour / time.Millisecond)

// march2 and july1 are 2026-03-02T00:00Z and 2026-07-01T00:00Z in epoch ms.
var (
	march2 = time.Date(2026, time.March, 2, 0, 0, 0, 0, time.UTC).UnixMilli()
	july1  = time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
)

func recapYearStart() int64 {
	return time.Date(recapYear, time.January, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
}

func recapYearEnd() int64 {
	return time.Date(recapYear+1, time.January, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
}

// fakeRunConfig is a saved run config the CLI would have written when
// submitting: <cli_launch>/<experiment>/<runDir>/training_config.yaml.
type fakeRunConfig struct {
	experiment string
	runDir     string
	yaml       string
	createdAt  int64
	// modifiedAt is reported alongside createdAt; the recap must ignore it.
	modifiedAt int64
}

// fakeRecapMLflow serves MLflow experiments/search and runs/search, which the
// testserver does not model, from fixed pages, and serves the saved run
// configs under the test user's cli_launch directory. Page i's token is
// pageToken(i) unless a test overrides it.
type fakeRecapMLflow struct {
	experimentPages [][]ml.Experiment
	runPages        [][]ml.Run
	configs         []fakeRunConfig
	pageToken       func(i int) string

	mu                 sync.Mutex
	experimentRequests []map[string]any
	runRequests        []map[string]any
}

func (f *fakeRecapMLflow) token(i int) string {
	if f.pageToken != nil {
		return f.pageToken(i)
	}
	return "page-" + strconv.Itoa(i)
}

func (f *fakeRecapMLflow) pageIndex(body map[string]any, pages int) int {
	tok, _ := body["page_token"].(string)
	for i := 1; i < pages; i++ {
		if tok != "" && tok == f.token(i) {
			return i
		}
	}
	return 0
}

func (f *fakeRecapMLflow) register(s *testserver.Server) {
	s.Handle("POST", mlflowSearchExperimentsPath, func(req testserver.Request) any {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		_ = json.Unmarshal(req.Body, &body)
		f.experimentRequests = append(f.experimentRequests, body)
		resp := ml.SearchExperimentsResponse{}
		if len(f.experimentPages) > 0 {
			i := f.pageIndex(body, len(f.experimentPages))
			resp.Experiments = f.experimentPages[i]
			if i+1 < len(f.experimentPages) {
				resp.NextPageToken = f.token(i + 1)
			}
		}
		return resp
	})
	s.Handle("POST", mlflowSearchRunsPath, func(req testserver.Request) any {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body map[string]any
		_ = json.Unmarshal(req.Body, &body)
		f.runRequests = append(f.runRequests, body)
		resp := ml.SearchRunsResponse{}
		if len(f.runPages) > 0 {
			i := f.pageIndex(body, len(f.runPages))
			resp.Runs = f.runPages[i]
			if i+1 < len(f.runPages) {
				resp.NextPageToken = f.token(i + 1)
			}
		}
		return resp
	})
	// The saved configs live only in this fake: the testserver's workspace
	// tree has no creation times. Every other path falls through to it.
	s.Handle("GET", "/api/2.0/workspace/list", f.listWorkspace)
	s.Handle("GET", "/api/2.0/workspace/get-status", func(req testserver.Request) any {
		q := req.URL.Query()
		if c, ok := f.config(normalizeWorkspacePath(q.Get("path"))); ok {
			return c.objects()[2]
		}
		return req.Workspace.WorkspaceGetStatus(q.Get("path"), q.Get("return_git_info") == "true", q.Get("return_export_info") == "true")
	})
	s.Handle("GET", "/api/2.0/workspace/export", func(req testserver.Request) any {
		q := req.URL.Query()
		data := []byte(nil)
		if c, ok := f.config(normalizeWorkspacePath(q.Get("path"))); ok {
			data = []byte(c.yaml)
		} else {
			var errResp testserver.Response
			if data, errResp = req.Workspace.WorkspaceExport(q.Get("path"), workspace.ExportFormat(q.Get("format"))); errResp.StatusCode != 0 {
				return errResp
			}
		}
		if data == nil {
			return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{"message": "not found"}}
		}
		if q.Get("direct_download") == "true" {
			return data
		}
		return workspace.ExportResponse{Content: base64.StdEncoding.EncodeToString(data)}
	})
}

func (f *fakeRecapMLflow) listWorkspace(req testserver.Request) any {
	p := normalizeWorkspacePath(req.URL.Query().Get("path"))
	if !f.underRoot(p) {
		return req.Workspace.WorkspaceList(req.URL.Query().Get("path"))
	}
	children := map[string]workspace.ObjectInfo{}
	for _, c := range f.configs {
		for _, o := range c.objects() {
			if path.Dir(normalizeWorkspacePath(o.Path)) == p {
				children[o.Path] = o
			}
		}
	}
	if len(children) == 0 {
		return testserver.Response{StatusCode: http.StatusNotFound, Body: map[string]string{"error_code": "RESOURCE_DOES_NOT_EXIST", "message": "Path (" + p + ") doesn't exist."}}
	}
	return workspace.ListResponse{Objects: slices.SortedFunc(maps.Values(children), func(a, b workspace.ObjectInfo) int { return strings.Compare(a.Path, b.Path) })}
}

func (f *fakeRecapMLflow) underRoot(p string) bool {
	root := normalizeWorkspacePath(fakeCLILaunchRoot)
	return p == root || strings.HasPrefix(p, root+"/")
}

func (f *fakeRecapMLflow) config(p string) (fakeRunConfig, bool) {
	for _, c := range f.configs {
		if normalizeWorkspacePath(c.path()) == p {
			return c, true
		}
	}
	return fakeRunConfig{}, false
}

// objects are the config's experiment directory, run directory and file.
func (c fakeRunConfig) objects() []workspace.ObjectInfo {
	file := c.path()
	return []workspace.ObjectInfo{
		{Path: path.Dir(path.Dir(file)), ObjectType: workspace.ObjectTypeDirectory},
		{Path: path.Dir(file), ObjectType: workspace.ObjectTypeDirectory},
		{Path: file, ObjectType: workspace.ObjectTypeFile, CreatedAt: c.createdAt, ModifiedAt: c.modifiedAt, Size: int64(len(c.yaml))},
	}
}

func (c fakeRunConfig) path() string {
	return path.Join(fakeCLILaunchRoot, c.experiment, c.runDir, recapRunConfigName)
}

// fakeCLILaunchRoot is the test user's cli_launch directory.
var fakeCLILaunchRoot = path.Join("/Workspace/Users", testserver.TestUser.UserName, ".air", "cli_launch")

// airExperiment is an AI Runtime experiment the test user owns.
func airExperiment(id, name string) ml.Experiment {
	return ml.Experiment{
		ExperimentId: id,
		Name:         path.Join("/Users", testserver.TestUser.UserName, name),
		Tags: []ml.ExperimentTag{
			{Key: mlflowOwnerIDTag, Value: testserver.UserID},
			{Key: airShowLogsTag, Value: "true"},
		},
	}
}

// airMLflowRun is the test user's MLflow record of one AI Runtime task attempt.
func airMLflowRun(experimentID, runID, job, task string, start, end int64, status ml.RunInfoStatus) ml.Run {
	return ml.Run{
		Info: &ml.RunInfo{RunId: runID, RunName: "run-" + job, ExperimentId: experimentID, StartTime: start, EndTime: end, Status: status},
		Data: &ml.RunData{Tags: []ml.RunTag{
			{Key: mlflowUserTag, Value: testserver.TestUser.UserName},
			{Key: mlflowJobRunIDTag, Value: job},
			{Key: mlflowTaskRunIDTag, Value: task},
		}},
	}
}

// savedConfig is a saved config for experiment name with the given hardware.
func savedConfig(name, runDir, acceleratorType string, count int, createdAt int64) fakeRunConfig {
	return fakeRunConfig{
		experiment: name,
		runDir:     runDir,
		yaml:       "experiment_name: " + name + "\ncompute:\n  accelerator_type: " + acceleratorType + "\n  num_accelerators: " + strconv.Itoa(count) + "\ncommand: echo hi\n",
		createdAt:  createdAt,
	}
}

func recapWorkspaceWith(t *testing.T, f *fakeRecapMLflow, override func(*testserver.Server)) *databricks.WorkspaceClient {
	t.Helper()
	t.Setenv(airio.UserWorkspaceDirEnv, "")
	server := testserver.New(t)
	t.Cleanup(server.Close)
	if override != nil {
		override(server)
	}
	f.register(server)
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w
}

func getMLflowRecapStats(t *testing.T, f *fakeRecapMLflow) (*recapStats, error) {
	t.Helper()
	w := recapWorkspaceWith(t, f, nil)
	return mlflowRecapStatsClient{w: w}.GetRecapStats(t.Context(), recapYear)
}

// oneRun is a fake with one finished 1-hour run in experiment "train" and the
// given saved configs.
func oneRun(configs ...fakeRunConfig) *fakeRecapMLflow {
	return &fakeRecapMLflow{
		experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}},
		runPages:        [][]ml.Run{{airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished)}},
		configs:         configs,
	}
}

func TestMLflowRecapStatsSearchesTheUsersExperimentsForTheYear(t *testing.T) {
	f := oneRun()
	_, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)

	require.Len(t, f.experimentRequests, 1)
	assert.Equal(t, "tags.`mlflow.ownerId` = '"+testserver.UserID+"'", f.experimentRequests[0]["filter"])
	assert.Equal(t, "ALL", f.experimentRequests[0]["view_type"])
	require.Len(t, f.runRequests, 1)
	assert.Equal(t, []any{"1"}, f.runRequests[0]["experiment_ids"])
	assert.Equal(t, "attributes.start_time >= "+strconv.FormatInt(recapYearStart(), 10)+" AND attributes.start_time < "+strconv.FormatInt(recapYearEnd(), 10), f.runRequests[0]["filter"])
	assert.Equal(t, "ALL", f.runRequests[0]["run_view_type"])
}

func TestMLflowRecapStatsCallsNoJobsOrIndexAPI(t *testing.T) {
	var calls atomic.Int32
	count := func(testserver.Request) any {
		calls.Add(1)
		return testserver.Response{StatusCode: http.StatusInternalServerError}
	}
	w := recapWorkspaceWith(t, oneRun(), func(s *testserver.Server) {
		s.Handle("GET", "/api/2.0/ai-training/workflows", count)
		s.Handle("GET", "/api/2.2/jobs/runs/list", count)
		s.Handle("GET", "/api/2.2/jobs/runs/get", count)
	})
	_, err := mlflowRecapStatsClient{w: w}.GetRecapStats(t.Context(), recapYear)
	require.NoError(t, err)
	assert.Zero(t, calls.Load())
}

func TestMLflowRecapStatsKeepsOnlyTheUsersAirRunsFromTheYear(t *testing.T) {
	someoneElses := airExperiment("2", "shared")
	someoneElses.Tags[0].Value = "999"
	notAir := airExperiment("3", "notebook")
	notAir.Tags = notAir.Tags[:1]
	otherUser := airMLflowRun("1", "r2", "200", "2000", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	otherUser.Data.Tags[0].Value = "someone@example.com"
	nested := airMLflowRun("1", "r3", "300", "3000", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	nested.Data.Tags = append(nested.Data.Tags, ml.RunTag{Key: mlflowParentRunIDTag, Value: "r1"})
	noIDs := airMLflowRun("1", "r4", "", "", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	f := &fakeRecapMLflow{
		experimentPages: [][]ml.Experiment{{airExperiment("1", "train"), someoneElses, notAir}},
		runPages: [][]ml.Run{{
			airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished),
			otherUser, nested, noIDs,
			airMLflowRun("1", "r5", "500", "5000", recapYearEnd(), recapYearEnd()+hourMillis, ml.RunInfoStatusFinished),
			airMLflowRun("1", "r6", "600", "6000", recapYearStart()-1, recapYearStart(), ml.RunInfoStatusFinished),
		}},
	}
	stats, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)

	assert.Equal(t, []any{"1"}, f.runRequests[0]["experiment_ids"], "only the user's AI Runtime experiments are searched")
	assert.Equal(t, int64(1), stats.TotalRuns)
	assert.Equal(t, int64(2), stats.Coverage.RecordsWithoutRunIDs, "the nested run and the run without ids")
	assert.Equal(t, recapDataSourceMLflow, stats.Coverage.DataSource)
}

func TestMLflowRecapStatsReadsEveryPage(t *testing.T) {
	f := &fakeRecapMLflow{
		experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}, {airExperiment("2", "eval")}},
		runPages: [][]ml.Run{
			{airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished)},
			{airMLflowRun("2", "r2", "200", "2000", july1, july1+hourMillis, ml.RunInfoStatusFinished)},
		},
	}
	stats, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)
	assert.Len(t, f.experimentRequests, 2)
	assert.Len(t, f.runRequests, 2)
	assert.Equal(t, int64(2), stats.TotalRuns)
}

func TestMLflowRecapStatsFailsOnARepeatedPageToken(t *testing.T) {
	tests := []struct {
		name    string
		f       *fakeRecapMLflow
		wantErr string
	}{
		{
			name: "experiments/search",
			f: &fakeRecapMLflow{
				experimentPages: [][]ml.Experiment{{airExperiment("1", "a")}, {airExperiment("2", "b")}, {airExperiment("3", "c")}},
				pageToken:       func(int) string { return "loop" },
			},
			wantErr: "failed to list your MLflow experiments",
		},
		{
			name: "runs/search",
			f: &fakeRecapMLflow{
				experimentPages: [][]ml.Experiment{{airExperiment("1", "a")}},
				runPages: [][]ml.Run{
					{airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished)},
					{airMLflowRun("1", "r2", "200", "2000", march2, march2+hourMillis, ml.RunInfoStatusFinished)},
					{airMLflowRun("1", "r3", "300", "3000", march2, march2+hourMillis, ml.RunInfoStatusFinished)},
				},
				pageToken: func(int) string { return "loop" },
			},
			wantErr: "failed to list your 2026 MLflow runs",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := getMLflowRecapStats(t, tc.f)
			assert.ErrorContains(t, err, tc.wantErr)
			assert.ErrorContains(t, err, "returned a page token it already returned")
		})
	}
}

func TestMLflowRecapStatsReturnsSearchErrors(t *testing.T) {
	w := recapWorkspaceWith(t, oneRun(), func(s *testserver.Server) {
		s.Handle("POST", mlflowSearchRunsPath, func(testserver.Request) any {
			return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]string{"error_code": "PERMISSION_DENIED", "message": "no runs for you"}}
		})
	})
	_, err := mlflowRecapStatsClient{w: w}.GetRecapStats(t.Context(), recapYear)
	assert.ErrorContains(t, err, "failed to list your 2026 MLflow runs")
	assert.ErrorContains(t, err, "no runs for you")
}

func TestMLflowRecapStatsKeepsOneRecordPerTaskAttempt(t *testing.T) {
	orphan := airMLflowRun("1", "r0", "100", "1000", march2, 0, ml.RunInfoStatusRunning)
	finished := airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	retry := airMLflowRun("1", "r2", "100", "1001", march2+2*hourMillis, march2+3*hourMillis, ml.RunInfoStatusFailed)
	f := &fakeRecapMLflow{
		experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}},
		runPages:        [][]ml.Run{{orphan, finished, retry}},
		configs:         []fakeRunConfig{savedConfig("train", "a_1", "GPU_8xH100", 8, march2-1000)},
	}
	stats, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.TotalRuns, "a retry is the same run")
	assert.Equal(t, int64(2), stats.Coverage.TaskAttempts)
	assert.Equal(t, int64(1), stats.Coverage.DuplicateRecords)
	assert.Equal(t, int64(0), stats.Coverage.InProgressAttempts, "the finished record wins over the orphan")
	assert.InDelta(t, 16.0, *stats.TotalGPUHours, 1e-9, "both attempts held 8 GPUs for an hour")
}

func TestMLflowRecapStatsUsesTheDisplayName(t *testing.T) {
	w := recapWorkspaceWith(t, oneRun(), func(s *testserver.Server) {
		s.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
			return map[string]string{"id": testserver.UserID, "userName": testserver.TestUser.UserName, "displayName": "Grace Hopper"}
		})
	})
	stats, err := mlflowRecapStatsClient{w: w}.GetRecapStats(t.Context(), recapYear)
	require.NoError(t, err)
	assert.Equal(t, "Grace Hopper", stats.UserDisplayName)
}

func TestMLflowRecapStatsConfigMatchWindow(t *testing.T) {
	tests := []struct {
		name      string
		createdAt int64
		matched   bool
	}{
		{
			name:      "saved at the start",
			createdAt: march2,
			matched:   true,
		},
		{
			name:      "saved 59.999s before",
			createdAt: march2 - 59_999,
			matched:   true,
		},
		{
			name:      "saved exactly 60s before",
			createdAt: march2 - 60_000,
			matched:   true,
		},
		{
			name:      "saved 60.001s before",
			createdAt: march2 - 60_001,
		},
		{
			name:      "saved ten minutes before the tracking run starts",
			createdAt: march2 - 10*60_000,
		},
		{
			name:      "saved after the start",
			createdAt: march2 + 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stats, err := getMLflowRecapStats(t, oneRun(savedConfig("train", "a_1", "GPU_1xA10", 1, tc.createdAt)))
			require.NoError(t, err)
			if !tc.matched {
				assert.Nil(t, stats.TotalGPUHours)
				assert.Equal(t, int64(1), stats.Coverage.RunsWithoutHardware)
				return
			}
			assert.InDelta(t, 1.0, *stats.TotalGPUHours, 1e-9)
			assert.Equal(t, int64(1), stats.Coverage.RunsWithInferredHardware)
			assert.Equal(t, 60, stats.Coverage.ConfigMatchWindowSeconds)
		})
	}
}

func TestMLflowRecapStatsUsesTheCreationTimeNotTheModifiedTime(t *testing.T) {
	cfg := savedConfig("train", "a_1", "GPU_1xA10", 1, march2-10*60_000)
	cfg.modifiedAt = march2 - 1000
	stats, err := getMLflowRecapStats(t, oneRun(cfg))
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.Coverage.RunsWithoutHardware)
}

func TestMLflowRecapStatsDifferentPrecedingHardwareIsAmbiguous(t *testing.T) {
	stats, err := getMLflowRecapStats(t, oneRun(
		savedConfig("train", "a_1", "GPU_1xA10", 1, march2-50_000),
		savedConfig("train", "b_2", "GPU_8xH100", 16, march2-2000),
	))
	require.NoError(t, err)
	assert.Nil(t, stats.TotalGPUHours)
	assert.Nil(t, stats.FavoriteGPU)
	assert.Equal(t, int64(1), stats.Coverage.RunsWithAmbiguousHardware)
}

func TestMLflowRecapStatsOverlappingSubmissionsKeepHardwareAmbiguous(t *testing.T) {
	f := oneRun(
		savedConfig("train", "a_1", "GPU_1xA10", 1, march2),
		savedConfig("train", "b_2", "GPU_8xH100", 8, march2+5000),
	)
	f.runPages = [][]ml.Run{{
		airMLflowRun("1", "a", "100", "1000", march2+20_000, march2+hourMillis, ml.RunInfoStatusFinished),
		airMLflowRun("1", "b", "200", "2000", march2+10_000, march2+hourMillis, ml.RunInfoStatusFinished),
	}}
	stats, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)
	assert.Equal(t, int64(2), stats.TotalRuns)
	assert.Equal(t, int64(2), stats.Coverage.RunsWithAmbiguousHardware)
	assert.Zero(t, stats.Coverage.RunsWithInferredHardware)
	assert.Zero(t, stats.Coverage.MeasuredAttempts)
	assert.Nil(t, stats.TotalGPUHours)
	assert.Nil(t, stats.FavoriteGPU)
	assert.Nil(t, stats.PeakConcurrent)
	assert.False(t, stats.HasMultiNodeRun)
}

func TestMLflowRecapStatsPrecedingConfigsWithSameHardwareMatch(t *testing.T) {
	stats, err := getMLflowRecapStats(t, oneRun(
		savedConfig("train", "a_1", "GPU_1xA10", 1, march2-50_000),
		savedConfig("train", "b_2", "GPU_1xA10", 1, march2-2000),
	))
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.Coverage.RunsWithInferredHardware)
	require.NotNil(t, stats.TotalGPUHours)
	assert.InDelta(t, 1.0, *stats.TotalGPUHours, 1e-9)
}

func TestMLflowRecapStatsTiedConfigsWithDifferentHardwareAreAmbiguous(t *testing.T) {
	stats, err := getMLflowRecapStats(t, oneRun(
		savedConfig("train", "a_1", "GPU_1xA10", 1, march2-2000),
		savedConfig("train", "b_2", "GPU_8xH100", 8, march2-2000),
	))
	require.NoError(t, err)
	assert.Nil(t, stats.TotalGPUHours)
	assert.Equal(t, int64(1), stats.Coverage.RunsWithAmbiguousHardware)
}

func TestMLflowRecapStatsTiedConfigsWithTheSameHardwareMatch(t *testing.T) {
	stats, err := getMLflowRecapStats(t, oneRun(
		savedConfig("train", "a_1", "GPU_1xA10", 1, march2-2000),
		savedConfig("train", "b_2", "GPU_1xA10", 1, march2-2000),
	))
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.Coverage.RunsWithInferredHardware)
}

func TestMLflowRecapStatsMatchesTheExactExperiment(t *testing.T) {
	// A config of a same-named experiment in a custom MLflow directory is not
	// this run's config, even though it is newer.
	other := savedConfig("train", "b_2", "GPU_8xH100", 8, march2-1000)
	other.yaml = "experiment_name: train\nmlflow_experiment_directory: /Workspace/Shared/team\ncompute:\n  accelerator_type: GPU_8xH100\n  num_accelerators: 8\n"
	stats, err := getMLflowRecapStats(t, oneRun(savedConfig("train", "a_1", "GPU_1xA10", 1, march2-5000), other))
	require.NoError(t, err)
	assert.Equal(t, "A10", stats.FavoriteGPU.GPUType)
}

func TestMLflowRecapStatsMatchesACustomExperimentDirectory(t *testing.T) {
	exp := airExperiment("1", "train")
	exp.Name = "/Shared/team/train"
	cfg := savedConfig("train", "a_1", "GPU_8xB300", 8, march2-1000)
	cfg.yaml = "experiment_name: train\nmlflow_experiment_directory: /Workspace/Shared/team\ncompute:\n  accelerator_type: GPU_8xB300\n  num_accelerators: 8\n"
	f := oneRun(cfg)
	f.experimentPages = [][]ml.Experiment{{exp}}
	stats, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)
	assert.Equal(t, "B300", stats.FavoriteGPU.GPUType)
}

func TestMLflowRecapStatsInvalidHardware(t *testing.T) {
	tests := []struct {
		name string
		cfg  fakeRunConfig
	}{
		{
			name: "count is not a whole number of nodes",
			cfg:  savedConfig("train", "a_1", "GPU_8xH100", 12, march2-1000),
		},
		{
			name: "unrecognized accelerator type",
			cfg:  savedConfig("train", "a_1", "TPU_V5", 8, march2-1000),
		},
		{
			name: "missing count",
			cfg:  fakeRunConfig{experiment: "train", runDir: "a_1", yaml: "experiment_name: train\ncompute:\n  accelerator_type: GPU_1xA10\n", createdAt: march2 - 1000},
		},
		{
			name: "unparseable config",
			cfg:  fakeRunConfig{experiment: "train", runDir: "a_1", yaml: "compute: [", createdAt: march2 - 1000},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stats, err := getMLflowRecapStats(t, oneRun(tc.cfg))
			require.NoError(t, err)
			assert.Nil(t, stats.TotalGPUHours)
			assert.Equal(t, int64(1), stats.Coverage.RunsWithInvalidHardware)
		})
	}
}

func TestMLflowRecapStatsWithoutSavedConfigsStillCountsRuns(t *testing.T) {
	stats, err := getMLflowRecapStats(t, oneRun())
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.TotalRuns)
	assert.Nil(t, stats.TotalGPUHours)
	assert.Zero(t, stats.DistinctGPUTypes)
	assert.Equal(t, &longestRun{Name: "run-100", DurationSeconds: 3600}, stats.LongestRun, "the run's length is known without its hardware")
}

func TestMLflowRecapStatsReadsManyExperimentsConcurrently(t *testing.T) {
	// More experiments than recapConfigConcurrency, so their config listings run
	// in parallel while the remaining experiments are still being scheduled.
	n := 3 * recapConfigConcurrency
	f := &fakeRecapMLflow{experimentPages: [][]ml.Experiment{nil}, runPages: [][]ml.Run{nil}}
	for i := range n {
		id, name := strconv.Itoa(i+1), "exp"+strconv.Itoa(i)
		start := march2 + int64(i)*hourMillis
		f.experimentPages[0] = append(f.experimentPages[0], airExperiment(id, name))
		f.runPages[0] = append(f.runPages[0], airMLflowRun(id, "r"+id, "job"+id, "task"+id, start, start+hourMillis, ml.RunInfoStatusFinished))
		f.configs = append(f.configs, savedConfig(name, name+"_1", "GPU_1xA10", 1, start-1000))
	}
	var messages []string
	w := recapWorkspaceWith(t, f, nil)
	stats, err := (mlflowRecapStatsClient{w: w, progress: recapProgress{
		interactive: true,
		update:      func(message string) { messages = append(messages, message) },
	}}).GetRecapStats(t.Context(), recapYear)
	require.NoError(t, err)
	assert.Equal(t, int64(n), stats.TotalRuns)
	assert.Equal(t, int64(n), stats.Coverage.RunsWithInferredHardware)
	assert.InDelta(t, float64(n), *stats.TotalGPUHours, 1e-9)
	assertRecapProgressCounts(t, messages, recapConfigStage+": experiments checked", n)
	assertRecapProgressCounts(t, messages, recapConfigStage+": launch directories checked", n)
	assertRecapProgressCounts(t, messages, recapConfigStage+": configs read", n)
}

func TestRecapConfigProgressCountsUniqueReads(t *testing.T) {
	n := 3 * recapConfigConcurrency
	f := &fakeRecapMLflow{experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}}, runPages: [][]ml.Run{nil}}
	for i := range n {
		start := march2 + int64(i)*hourMillis
		f.configs = append(f.configs, savedConfig("train", strconv.Itoa(i), "GPU_1xA10", 1, start-1000))
		for j := range 2 {
			id := strconv.Itoa(2*i + j)
			f.runPages[0] = append(f.runPages[0], airMLflowRun("1", id, id, id, start, start+hourMillis, ml.RunInfoStatusFinished))
		}
	}
	var mu sync.Mutex
	reads := map[string]int{}
	var active, peak atomic.Int32
	w := recapWorkspaceWith(t, f, func(s *testserver.Server) {
		s.Handle("GET", "/api/2.0/workspace/export", func(req testserver.Request) any {
			current := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
			}
			p := normalizeWorkspacePath(req.URL.Query().Get("path"))
			mu.Lock()
			reads[p]++
			mu.Unlock()
			c, ok := f.config(p)
			require.True(t, ok)
			return []byte(c.yaml)
		})
	})
	var messages []string
	stats, err := (mlflowRecapStatsClient{w: w, progress: recapProgress{
		interactive: true,
		// Deliberately unsynchronized: callers must serialize concurrent updates.
		update: func(message string) { messages = append(messages, message) },
	}}).GetRecapStats(t.Context(), recapYear)
	require.NoError(t, err)
	assert.Equal(t, int64(2*n), stats.Coverage.RunsWithInferredHardware)
	assert.LessOrEqual(t, peak.Load(), int32(recapConfigConcurrency))
	require.Len(t, reads, n)
	for p, count := range reads {
		assert.Equal(t, 1, count, p)
	}
	assertRecapProgressCounts(t, messages, recapConfigStage+": configs read", n)
}

func TestMLflowRecapListsOneExperimentsLaunchesConcurrently(t *testing.T) {
	n := 3 * recapConfigConcurrency
	f := oneRun()
	for i := range n {
		start := march2 + int64(i)*hourMillis
		id := strconv.Itoa(i)
		f.configs = append(f.configs, savedConfig("train", id, "GPU_1xA10", 1, start-1000))
		f.runPages[0] = append(f.runPages[0], airMLflowRun("1", id, id, id, start, start+hourMillis, ml.RunInfoStatusFinished))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ready := make(chan struct{})
	var active, peak atomic.Int32
	release := sync.OnceFunc(func() { close(ready) })
	w := recapWorkspaceWith(t, f, func(s *testserver.Server) {
		s.Handle("GET", "/api/2.0/workspace/list", func(req testserver.Request) any {
			p := normalizeWorkspacePath(req.URL.Query().Get("path"))
			if path.Dir(p) == normalizeWorkspacePath(path.Join(fakeCLILaunchRoot, "train")) {
				current := active.Add(1)
				defer active.Add(-1)
				for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
				}
				if current == recapConfigConcurrency {
					release()
				}
				select {
				case <-ready:
				case <-req.Context.Done():
					return testserver.Response{StatusCode: http.StatusRequestTimeout}
				}
			}
			return f.listWorkspace(req)
		})
	})
	var messages []string
	stats, err := (mlflowRecapStatsClient{w: w, progress: recapProgress{
		interactive: true,
		update:      func(message string) { messages = append(messages, message) },
	}}).GetRecapStats(ctx, recapYear)
	require.NoError(t, err)
	assert.Equal(t, int32(recapConfigConcurrency), peak.Load())
	assert.Equal(t, int64(n+1), stats.TotalRuns)
	assertRecapProgressCounts(t, messages, recapConfigStage+": launch directories checked", n)
}

func assertRecapProgressCounts(t *testing.T, messages []string, stage string, total int) {
	t.Helper()
	var counts []string
	for _, message := range messages {
		if strings.HasPrefix(message, stage+" (") {
			counts = append(counts, message)
		}
	}
	require.Len(t, counts, total+1)
	for i, message := range counts {
		assert.Equal(t, fmt.Sprintf("%s (%d of %d)...", stage, i, total), message)
	}
}

func TestMLflowRecapMultiNodeUsesExactSavedShape(t *testing.T) {
	tests := []struct {
		name  string
		shape string
		count int
		want  bool
	}{
		{
			name:  "A10 one node",
			shape: "GPU_1xA10",
			count: 1,
		},
		{
			name:  "A10 two nodes",
			shape: "GPU_1xA10",
			count: 2,
			want:  true,
		},
		{
			name:  "H100 one GPU nodes",
			shape: "GPU_1xH100",
			count: 2,
			want:  true,
		},
		{
			name:  "H100 eight GPU one node",
			shape: "GPU_8xH100",
			count: 8,
		},
		{
			name:  "H100 eight GPU two nodes",
			shape: "GPU_8xH100",
			count: 16,
			want:  true,
		},
		{
			name:  "B300 one node",
			shape: "GPU_8xB300",
			count: 8,
		},
		{
			name:  "B300 two nodes",
			shape: "GPU_8xB300",
			count: 16,
			want:  true,
		},
		{
			name:  "other shape with an encoded node size",
			shape: "GPU_2xH100",
			count: 16,
			want:  true,
		},
		{
			name:  "RTX6000 one node",
			shape: "GPU_1xRTX6000",
			count: 1,
		},
		{
			name:  "RTX6000 three nodes",
			shape: "GPU_1xRTX6000",
			count: 3,
			want:  true,
		},
		{
			name:  "invalid count",
			shape: "GPU_8xH100",
			count: 9,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stats, err := getMLflowRecapStats(t, oneRun(savedConfig("train", "a_1", tc.shape, tc.count, march2-1000)))
			require.NoError(t, err)
			assert.Equal(t, tc.want, stats.HasMultiNodeRun)
		})
	}
}

func TestMLflowRecapTiedShapesKeepGPUHoursAndRequireAllMultiNode(t *testing.T) {
	for _, tc := range []struct {
		name      string
		count     int
		multiNode bool
	}{
		{
			name:  "one candidate is single node",
			count: 8,
		},
		{
			name:      "both candidates are multi node",
			count:     16,
			multiNode: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats, err := getMLflowRecapStats(t, oneRun(
				savedConfig("train", "a_1", "GPU_1xH100", tc.count, march2-1000),
				savedConfig("train", "b_2", "GPU_8xH100", tc.count, march2-1000),
			))
			require.NoError(t, err)
			assert.Equal(t, int64(1), stats.Coverage.RunsWithInferredHardware)
			assert.Equal(t, tc.multiNode, stats.HasMultiNodeRun)
			require.NotNil(t, stats.TotalGPUHours)
			assert.InDelta(t, float64(tc.count), *stats.TotalGPUHours, 1e-9)
		})
	}
}

func TestMLflowRecapShortRunsUseSuccessAndAllRetryDurations(t *testing.T) {
	f := oneRun()
	f.runPages = [][]ml.Run{{
		airMLflowRun("1", "r1", "job", "task1", march2, march2+10*60_000, ml.RunInfoStatusFailed),
		airMLflowRun("1", "r2", "job", "task2", march2+20*60_000, march2+25*60_000, ml.RunInfoStatusFinished),
		airMLflowRun("1", "r3", "failed", "task3", march2, march2+1000, ml.RunInfoStatusFailed),
	}}
	stats, err := getMLflowRecapStats(t, f)
	require.NoError(t, err)
	assert.Equal(t, int64(1), stats.ShortCompletedRuns)
}

func TestRecapConfigReadErrorEscapesControlCharactersInThePath(t *testing.T) {
	w := recapWorkspaceWith(t, oneRun(), nil)
	m := &recapConfigMatcher{w: w, configs: map[string]*recapRunConfig{}}
	err := m.readConfig(t.Context(), "/Workspace/Users/ada/.air/cli_launch/r\x1b[2J\nError: forged/training_config.yaml")
	// The filer's message after the colon repeats the path as is; the root error
	// printer escapes it, except for line breaks.
	require.ErrorContains(t, err, "failed to read /Workspace/Users/ada/.air/cli_launch/r\\u001b[2J\\nError: forged/training_config.yaml: ")
}

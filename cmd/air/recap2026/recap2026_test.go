package recap2026

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorkspaceID is the workspace ID the test server reports from scim/v2/Me.
const fakeWorkspaceID = "900800700600"

var generationIDPattern = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{8}$`)

// defaultRecapMLflow is the test user's MLflow history and saved run configs:
// a 13-hour run on two 8xH100 nodes, a 1-hour 1xA10 run overlapping it, a run
// still going, a finished run with no matching config, an orphan duplicate
// record, another user's run and a nested run, which don't count.
func defaultRecapMLflow() *fakeRecapMLflow {
	pretrain := airMLflowRun("1", "r1", "100", "1000", march2, march2+13*hourMillis, ml.RunInfoStatusFinished)
	pretrain.Info.RunName = "pretrain-7b"
	orphan := airMLflowRun("1", "r0", "100", "1000", march2, 0, ml.RunInfoStatusRunning)
	otherUser := airMLflowRun("1", "r9", "900", "9000", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	otherUser.Data.Tags[0].Value = "someone@example.com"
	nested := airMLflowRun("1", "r8", "800", "8000", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	nested.Data.Tags = append(nested.Data.Tags, ml.RunTag{Key: mlflowParentRunIDTag, Value: "r1"})
	return &fakeRecapMLflow{
		experimentPages: [][]ml.Experiment{{airExperiment("1", "pretrain"), airExperiment("2", "finetune")}},
		runPages: [][]ml.Run{
			{pretrain, orphan, airMLflowRun("2", "r2", "200", "2000", march2+hourMillis, march2+2*hourMillis, ml.RunInfoStatusFinished)},
			{
				airMLflowRun("1", "r3", "300", "3000", july1, 0, ml.RunInfoStatusRunning),
				airMLflowRun("1", "r4", "400", "4000", july1+hourMillis, july1+2*hourMillis, ml.RunInfoStatusFinished),
				otherUser, nested,
			},
		},
		configs: []fakeRunConfig{
			savedConfig("pretrain", "pretrain_1", "GPU_8xH100", 16, march2-2000),
			savedConfig("finetune", "finetune_1", "GPU_1xA10", 1, march2+hourMillis-1000),
			savedConfig("pretrain", "pretrain_2", "GPU_8xH100", 8, july1-1000),
			savedConfig("pretrain", "pretrain_3", "GPU_8xH100", 8, july1+hourMillis-2*60_000),
		},
	}
}

// recapWorkspace starts a fake workspace that serves defaultRecapMLflow.
// override registers handlers before the defaults, since the first handler
// registered for a route wins.
func recapWorkspace(t *testing.T, override func(*testserver.Server)) *databricks.WorkspaceClient {
	t.Helper()
	return recapWorkspaceWith(t, defaultRecapMLflow(), override)
}

// runRecapCmd runs `air recap2026` against w and returns stdout and
// stderr separately.
func runRecapCmd(t *testing.T, w *databricks.WorkspaceClient, out flags.Output, statsFile string, extraFlags ...string) (stdout, stderr string, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	cmd := withOutput(newRecapCommand(), out)
	require.NoError(t, cmd.Flags().Parse(extraFlags))
	if statsFile != "" {
		require.NoError(t, cmd.Flags().Set(recapStatsFileFlag, statsFile))
	}
	ctx := cmdio.InContext(logdiag.InitContext(t.Context()), cmdio.NewTestIOWith(nil, &outBuf, &errBuf, cmdio.TestOptions{}))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, w))
	cmd.SetOut(&outBuf)
	err = cmd.RunE(cmd, nil)
	return outBuf.String(), errBuf.String(), err
}

func runRecapJSON(t *testing.T, w *databricks.WorkspaceClient, statsFile string) recapResult {
	t.Helper()
	stdout, stderr, err := runRecapCmd(t, w, flags.OutputJSON, statsFile)
	require.NoError(t, err)
	assert.Empty(t, stderr, "JSON mode must not print prose")
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &env), "stdout must be a single JSON envelope")
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(env.Data, &fields))
	require.Len(t, fields, 6)
	for _, name := range []string{"stats", "persona", "workspace_folder", "cards", "share_text", "share_urls"} {
		assert.Contains(t, fields, name)
	}
	var result recapResult
	require.NoError(t, json.Unmarshal(env.Data, &result))
	return result
}

func recapHome(t *testing.T, w *databricks.WorkspaceClient) string {
	t.Helper()
	me, err := w.CurrentUser.Me(t.Context(), iam.MeRequest{})
	require.NoError(t, err)
	return path.Join("/Workspace/Users", me.UserName, recapWorkspaceDirName)
}

func readWorkspaceFile(t *testing.T, w *databricks.WorkspaceClient, p string) []byte {
	t.Helper()
	f, err := filer.NewWorkspaceFilesClient(w, path.Dir(p))
	require.NoError(t, err)
	r, err := f.Read(t.Context(), path.Base(p))
	require.NoError(t, err, p)
	defer r.Close()
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	return data
}

func listWorkspaceDir(t *testing.T, w *databricks.WorkspaceClient, dir string) []string {
	t.Helper()
	f, err := filer.NewWorkspaceFilesClient(w, dir)
	require.NoError(t, err)
	entries, err := f.ReadDir(t.Context(), ".")
	require.NoError(t, err, dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestShareText(t *testing.T) {
	s := defaultRecapStatsFixture()
	assert.Equal(t,
		"I'm a real Data + AI Sorcerer on Databricks AI Runtime: 1,284 runs in 2026 ✨ #DatabricksAIRuntime",
		shareText(&s, classifyPersona(&s)))
}

func TestShareURLs(t *testing.T) {
	const text = "I'm an AI Frontier Explorer: 2,875 runs & more ✨ #DatabricksAIRuntime"

	x := xShareURL(text)
	assert.Equal(t, "https://twitter.com/intent/tweet?text=I%27m%20an%20AI%20Frontier%20Explorer%3A%202%2C875%20runs%20%26%20more%20%E2%9C%A8%20%23DatabricksAIRuntime", x)

	li := linkedInShareLink(text)
	assert.Equal(t, "https://www.linkedin.com/feed/?shareActive=true&text=I%27m%20an%20AI%20Frontier%20Explorer%3A%202%2C875%20runs%20%26%20more%20%E2%9C%A8%20%23DatabricksAIRuntime", li)

	// Both round-trip to the original text, so no character is lost or split.
	for _, raw := range []string{x, li} {
		u, err := url.Parse(raw)
		require.NoError(t, err)
		assert.Empty(t, u.Fragment, "a raw # would truncate the text")
		assert.Equal(t, text, u.Query().Get("text"))
	}
}

func TestRecapSavesCardsToWorkspaceFolder(t *testing.T) {
	w := recapWorkspace(t, nil)
	got := runRecapJSON(t, w, filepath.Join("testdata", "recap2026", "marathon-trainer.json"))

	folder := got.WorkspaceFolder.Path
	assert.Equal(t, recapHome(t, w), path.Dir(folder))
	assert.Regexp(t, generationIDPattern, path.Base(folder))

	status, err := w.Workspace.GetStatusByPath(t.Context(), folder)
	require.NoError(t, err)
	assert.Equal(t, w.Config.Host+"/browse/folders/"+strconv.FormatInt(status.ObjectId, 10)+"?o="+fakeWorkspaceID, got.WorkspaceFolder.URL)

	stats, err := fileRecapStatsClient{path: filepath.Join("testdata", "recap2026", "marathon-trainer.json")}.GetRecapStats(t.Context(), recapYear)
	require.NoError(t, err)
	want, err := renderRecapCards(buildRecapCards(stats, classifyPersona(stats)), recapProgress{})
	require.NoError(t, err)

	require.Len(t, got.Cards, len(want))
	var expectedNames []string
	for i, card := range got.Cards {
		assert.Equal(t, want[i].name, card.Name)
		assert.Equal(t, path.Join(folder, card.Name), card.Path)
		expectedNames = append(expectedNames, card.Name)
		data := readWorkspaceFile(t, w, card.Path)
		assert.Equal(t, want[i].png, data, "%s content", card.Name)
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err)
		assert.Equal(t, cardSize, cfg.Width)
		assert.Equal(t, cardSize, cfg.Height)
	}
	assert.ElementsMatch(t, expectedNames, listWorkspaceDir(t, w, folder))

	assert.Equal(t, "marathon-trainer", got.Persona.ID)
	assert.Equal(t, "Grace Hopper", got.Stats.UserDisplayName)
	assert.Equal(t, "I'm a Marathon Trainer on Databricks AI Runtime: 87 runs in 2026 ✨ #DatabricksAIRuntime", got.ShareText)
	assert.Equal(t, xShareURL(got.ShareText), got.ShareURLs.X)
	assert.Equal(t, linkedInShareLink(got.ShareText), got.ShareURLs.LinkedIn)
}

func TestRecapTextOutput(t *testing.T) {
	w := recapWorkspace(t, nil)
	stdout, stderr, err := runRecapCmd(t, w, flags.OutputText, "")
	require.NoError(t, err)
	assert.Equal(t, []string{
		"Finding your AI Runtime experiments in MLflow...",
		"Reading your 2026 runs...",
		"Estimating GPU hours from saved workspace configs...",
		"Rendering your recap cards...",
		"Saving cards to your workspace...",
	}, strings.Split(strings.TrimSuffix(stderr, "\n"), "\n"))

	assert.Contains(t, stdout, "Your 2026 recap, "+testserver.TestUser.UserName)
	assert.Contains(t, stdout, "Workloads launched   4")
	assert.Contains(t, stdout, "GPU hours (est.)     209")
	assert.Contains(t, strings.Split(stdout, "\n"), "GPU hours are estimated from run duration × GPU count for 2 task attempts, not billed GPU hours."+
		" Durations are estimated from MLflow run start and end times.")
	assert.NotContains(t, stdout, "60 days")
	assert.Contains(t, stdout, "You are a Marathon Trainer")
	assert.Contains(t, stdout, "Saved 7 recap cards to your workspace")
	assert.NotContains(t, stdout, "07-persona.png")
	assert.NotContains(t, stdout, recapHome(t, w))
	assert.NotContains(t, stdout, "still in progress")
	assert.Regexp(t, regexp.QuoteMeta("Open the folder: "+w.Config.Host+"/browse/folders/")+`\d+\?o=`+fakeWorkspaceID+`\n$`, stdout)
	assert.NotContains(t, stdout, "Submitted workload", "recap mode must not submit")
}

func TestRecapSummaryColorProfile(t *testing.T) {
	for _, tc := range []struct {
		name  string
		opts  cmdio.TestOptions
		color bool
	}{
		{
			name: "redirected",
		},
		{
			name: "no color terminal",
			opts: cmdio.TestOptions{
				StdoutTTY: true,
				NoColor:   true,
			},
		},
		{
			name:  "color terminal",
			opts:  cmdio.TestOptions{StdoutTTY: true},
			color: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			var target io.Writer = &out
			if tc.opts.StdoutTTY {
				target = cmdio.FakeTTY(&out)
			}
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, target, io.Discard, tc.opts))
			s := defaultRecapStatsFixture()
			printRecapSummary(ctx, target, &recapResult{
				Stats:           &s,
				Persona:         classifyPersona(&s),
				WorkspaceFolder: recapWorkspaceFolder{URL: "https://workspace.test/browse/folders/42?o=7"},
			})
			assert.Contains(t, out.String(), "Open the folder:")
			assert.Contains(t, out.String(), "https://workspace.test/browse/folders/42?o=7")
			if tc.color {
				p, _, _ := airio.NewPalette(ctx, target)
				renderer, _ := cmdio.NewRenderer(ctx, target)
				title := "Your 2026 recap, " + s.UserDisplayName
				styledTitle := renderer.Render(p.Border.Bold(true).Render(title))
				require.NotEqual(t, title, styledTitle)
				assert.Contains(t, out.String(), styledTitle)
				url := "https://workspace.test/browse/folders/42?o=7"
				assert.Contains(t, out.String(), renderer.Render(airio.Link(true, p.Blue, url, url)))
			} else {
				assert.NotContains(t, out.String(), "\x1b", "the entire summary must pass through the profile writer")
			}
		})
	}
}

func TestRecapDefaultReadsTheMLflowHistory(t *testing.T) {
	f := defaultRecapMLflow()
	w := recapWorkspaceWith(t, f, nil)
	got := runRecapJSON(t, w, "")

	assert.Len(t, f.runRequests, 2)
	assert.Equal(t, &recapStats{
		Year:             recapYear,
		UserDisplayName:  testserver.TestUser.UserName,
		TotalRuns:        4,
		ActiveWeeks:      2,
		HasMultiNodeRun:  true,
		TotalGPUHours:    new(209.0),
		DistinctGPUTypes: 2,
		FavoriteGPU:      &favoriteGPU{GPUType: "H100", GPUHoursShare: 208.0 / 209.0},
		LongestRun:       &longestRun{Name: "pretrain-7b", DurationSeconds: 13 * 3600, GPUType: "H100", GPUCount: 16},
		PeakConcurrent:   new(int64(17)),
		BusiestMonth:     &busiestMonth{Month: 3, Runs: 2},
		Coverage: recapCoverage{
			DataSource:               recapDataSourceMLflow,
			TaskAttempts:             4,
			MeasuredAttempts:         2,
			InProgressAttempts:       1,
			DuplicateRecords:         1,
			RecordsWithoutRunIDs:     1,
			RunsWithInferredHardware: 3,
			RunsWithoutHardware:      1,
			ConfigMatchWindowSeconds: 60,
		},
	}, got.Stats)
	assert.Equal(t, "marathon-trainer", got.Persona.ID)
	assert.Len(t, got.Cards, 7)
}

func TestRecapAwardsNewPersonasFromRunHistory(t *testing.T) {
	tests := []struct {
		wantPersona string
		runDays     []int
	}{
		{
			wantPersona: "steady-builder",
			runDays:     []int{0, 1, 2, 14, 28},
		},
		{
			wantPersona: "rapid-prototyper",
			runDays:     []int{0, 1, 2, 3, 4},
		},
		{
			wantPersona: "multi-node-conductor",
			runDays:     []int{0},
		},
	}
	for _, tc := range tests {
		t.Run(tc.wantPersona, func(t *testing.T) {
			var runs []ml.Run
			for i, day := range tc.runDays {
				id := strconv.Itoa(i + 1)
				start := march2 + int64(day)*24*hourMillis
				runs = append(runs, airMLflowRun("1", id, id, id, start, start+hourMillis/4, ml.RunInfoStatusFinished))
			}
			history := &fakeRecapMLflow{
				experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}},
				runPages:        [][]ml.Run{runs},
				configs:         []fakeRunConfig{savedConfig("train", "first", "GPU_1xA10", 2, march2)},
			}
			got := runRecapJSON(t, recapWorkspaceWith(t, history, nil), "")
			assert.Equal(t, tc.wantPersona, got.Persona.ID)
			assert.Contains(t, got.ShareText, got.Persona.Title)
		})
	}
}

func TestRecapStatsFileSkipsTheMLflowHistory(t *testing.T) {
	f := defaultRecapMLflow()
	w := recapWorkspaceWith(t, f, nil)
	got := runRecapJSON(t, w, filepath.Join("testdata", "recap2026", "rising-trailblazer.json"))

	assert.Empty(t, f.experimentRequests)
	assert.Empty(t, f.runRequests)
	assert.Equal(t, "Alan Turing", got.Stats.UserDisplayName)
}

const noRunsMessage = "No AI Runtime runs found for 2026. Try it out with `databricks air run -f path/to/your/config.yaml` today!\nSee our cookbook for inspirations: https://github.com/databricks-solutions/ai-runtime-cookbook"

func TestRecapWithNoRunsSucceedsWithoutTouchingTheWorkspace(t *testing.T) {
	t.Setenv("BROWSER", "nonexistent-recap-browser")
	emptyStats := filepath.Join(t.TempDir(), "empty.json")
	require.NoError(t, os.WriteFile(emptyStats, []byte(`{"year": 2026, "user_display_name": "Ada", "total_runs": 0}`), 0o600))
	otherUser := airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished)
	otherUser.Data.Tags[0].Value = "someone@example.com"
	tests := []struct {
		name      string
		mlflow    *fakeRecapMLflow
		statsFile string
	}{
		{
			name:   "no AI Runtime experiments",
			mlflow: &fakeRecapMLflow{},
		},
		{
			name: "no run is the user's AI Runtime run from 2026",
			mlflow: &fakeRecapMLflow{
				experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}},
				runPages: [][]ml.Run{{
					otherUser,
					airMLflowRun("1", "r2", "200", "2000", recapYearEnd(), recapYearEnd()+hourMillis, ml.RunInfoStatusFinished),
					airMLflowRun("1", "r3", "", "", march2, march2+hourMillis, ml.RunInfoStatusFinished),
				}},
			},
		},
		{
			name:      "stats file with no runs",
			mlflow:    &fakeRecapMLflow{},
			statsFile: emptyStats,
		},
	}
	for _, tc := range tests {
		for _, out := range []flags.Output{flags.OutputText, flags.OutputJSON} {
			t.Run(tc.name+"/"+string(out), func(t *testing.T) {
				var mkdirs atomic.Int32
				w := recapWorkspaceWith(t, tc.mlflow, func(s *testserver.Server) {
					s.Handle("POST", "/api/2.0/workspace/mkdirs", func(testserver.Request) any {
						mkdirs.Add(1)
						return testserver.Response{}
					})
				})
				stdout, stderr, err := runRecapCmd(t, w, out, tc.statsFile, "--open")
				require.NoError(t, err)
				assert.Zero(t, mkdirs.Load())
				if out == flags.OutputText {
					assert.Equal(t, noRunsMessage+"\n", stdout)
					return
				}
				assert.Empty(t, stderr)
				var env map[string]json.RawMessage
				require.NoError(t, json.Unmarshal([]byte(stdout), &env))
				assert.NotContains(t, env, "error")
				var data map[string]string
				require.NoError(t, json.Unmarshal(env["data"], &data))
				assert.Equal(t, map[string]string{"message": noRunsMessage}, data)
			})
		}
	}
}

func TestRecapWithRunsButNoHardwareOmitsTheGPUCards(t *testing.T) {
	f := &fakeRecapMLflow{
		experimentPages: [][]ml.Experiment{{airExperiment("1", "train")}},
		runPages:        [][]ml.Run{{airMLflowRun("1", "r1", "100", "1000", march2, march2+hourMillis, ml.RunInfoStatusFinished)}},
	}
	w := recapWorkspaceWith(t, f, nil)
	got := runRecapJSON(t, w, "")

	var names []string
	for _, c := range got.Cards {
		names = append(names, c.Name)
	}
	assert.Equal(t, []string{"01-title.png", "02-runs.png", "03-longest-run.png", "04-persona.png"}, names)
	assert.Nil(t, got.Stats.TotalGPUHours)
	assert.Equal(t, int64(1), got.Stats.Coverage.RunsWithoutHardware)
	assert.Equal(t, "rising-trailblazer", got.Persona.ID)
	assert.Equal(t, "I'm a Rising Trailblazer on Databricks AI Runtime: 1 run in 2026 ✨ #DatabricksAIRuntime", got.ShareText)
}

func TestRecapMLflowErrorUploadsNothing(t *testing.T) {
	tests := []struct {
		name     string
		override func(s *testserver.Server)
		wantErr  string
	}{
		{
			name: "experiment search rejected",
			override: func(s *testserver.Server) {
				s.Handle("POST", mlflowSearchExperimentsPath, func(testserver.Request) any {
					return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]string{"error_code": "PERMISSION_DENIED", "message": "no experiments for you"}}
				})
			},
			wantErr: "failed to list your MLflow experiments",
		},
		{
			name: "repeated runs page token",
			override: (&fakeRecapMLflow{
				experimentPages: [][]ml.Experiment{{airExperiment("1", "pretrain")}},
				runPages:        [][]ml.Run{{}, {}, {}},
				pageToken:       func(int) string { return "loop" },
			}).register,
			wantErr: "returned a page token it already returned",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mkdirs atomic.Int32
			w := recapWorkspace(t, func(s *testserver.Server) {
				tc.override(s)
				s.Handle("POST", "/api/2.0/workspace/mkdirs", func(testserver.Request) any {
					mkdirs.Add(1)
					return testserver.Response{StatusCode: http.StatusInternalServerError}
				})
			})
			stdout, _, err := runRecapCmd(t, w, flags.OutputJSON, "")
			assert.ErrorContains(t, err, tc.wantErr)
			assert.Empty(t, stdout)
			assert.Zero(t, mkdirs.Load())
		})
	}
}

func TestRecapUsesANewFolderEveryRun(t *testing.T) {
	w := recapWorkspace(t, nil)
	first := runRecapJSON(t, w, "")
	second := runRecapJSON(t, w, "")

	assert.NotEqual(t, first.WorkspaceFolder.Path, second.WorkspaceFolder.Path)
	assert.NotEqual(t, first.WorkspaceFolder.URL, second.WorkspaceFolder.URL)
	for _, f := range []recapWorkspaceFolder{first.WorkspaceFolder, second.WorkspaceFolder} {
		assert.Len(t, listWorkspaceDir(t, w, f.Path), 7, f.Path)
	}
}

func TestRecapFailures(t *testing.T) {
	t.Setenv("BROWSER", "nonexistent-recap-browser")
	permissionDenied := testserver.Response{
		StatusCode: http.StatusForbidden,
		Body:       map[string]string{"error_code": "PERMISSION_DENIED", "message": "no access"},
	}
	tests := []struct {
		name     string
		override func(s *testserver.Server, uploads *atomic.Int32)
		errMsg   string
		sentinel error
		saved    int
	}{
		{
			name: "auth",
			override: func(s *testserver.Server, _ *atomic.Int32) {
				s.Handle("GET", "/api/2.0/preview/scim/v2/Me", func(testserver.Request) any {
					return testserver.Response{StatusCode: http.StatusUnauthorized, Body: map[string]string{"error_code": "UNAUTHENTICATED", "message": "bad token"}}
				})
			},
			errMsg:   "failed to resolve current user",
			sentinel: apierr.ErrUnauthenticated,
		},
		{
			name: "folder permission",
			override: func(s *testserver.Server, _ *atomic.Int32) {
				s.Handle("POST", "/api/2.0/workspace/mkdirs", func(testserver.Request) any { return permissionDenied })
			},
			errMsg:   "failed to create workspace folder /Workspace/Users/",
			sentinel: apierr.ErrPermissionDenied,
		},
		{
			name: "upload of the third card",
			override: func(s *testserver.Server, uploads *atomic.Int32) {
				s.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
					if uploads.Add(1) == 3 {
						return permissionDenied
					}
					return req.Workspace.WorkspaceFilesImportFile(req.Vars["path"], req.Body, req.URL.Query().Get("overwrite") == "true")
				})
			},
			errMsg: "saved 2 of 7 files to /Workspace/Users/",
			saved:  2,
		},
		{
			name: "upload of the last card",
			override: func(s *testserver.Server, uploads *atomic.Int32) {
				s.Handle("POST", "/api/2.0/workspace-files/import-file/{path...}", func(req testserver.Request) any {
					uploads.Add(1)
					if path.Base(req.Vars["path"]) == "07-persona.png" {
						return permissionDenied
					}
					return req.Workspace.WorkspaceFilesImportFile(req.Vars["path"], req.Body, req.URL.Query().Get("overwrite") == "true")
				})
			},
			errMsg: "saved 6 of 7 files to /Workspace/Users/",
			saved:  6,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var uploads atomic.Int32
			w := recapWorkspace(t, func(s *testserver.Server) { tc.override(s, &uploads) })
			stdout, stderr, err := runRecapCmd(t, w, flags.OutputJSON, "", "--open")
			require.Empty(t, stderr, "an incomplete upload must not attempt to launch a browser")
			require.ErrorContains(t, err, tc.errMsg)
			if tc.sentinel != nil {
				assert.ErrorIs(t, err, tc.sentinel)
			}
			assert.Empty(t, stdout, "a failed run must not report success")

			if tc.saved > 0 {
				switch tc.saved {
				case 2:
					assert.ErrorContains(t, err, "then failed to upload 03-gpu-hours.png")
				case 6:
					assert.ErrorContains(t, err, "then failed to upload 07-persona.png")
				}
				dir := regexp.MustCompile(`/Workspace/Users/\S+/air-recap-2026/\d{8}-\d{6}-[0-9a-f]{8}`).FindString(err.Error())
				require.NotEmpty(t, dir)
				// Cards uploaded before the failure stay; nothing is cleaned up.
				assert.Len(t, listWorkspaceDir(t, w, dir), tc.saved)
				if tc.saved == 2 {
					assert.ElementsMatch(t, []string{"01-title.png", "02-runs.png"}, listWorkspaceDir(t, w, dir))
				}
			}
		})
	}
}

func TestRecapRejectsInvalidStatsFileBeforeUploading(t *testing.T) {
	var mkdirs atomic.Int32
	w := recapWorkspace(t, func(s *testserver.Server) {
		s.Handle("POST", "/api/2.0/workspace/mkdirs", func(req testserver.Request) any {
			mkdirs.Add(1)
			return testserver.Response{StatusCode: http.StatusInternalServerError}
		})
	})
	statsFile := writeConfigFile(t, "stats.json", `{"year": 2025, "busiest_month": {"month": 1}}`)
	_, _, err := runRecapCmd(t, w, flags.OutputText, statsFile)
	assert.ErrorContains(t, err, "invalid recap stats: year: expected 2026, got 2025")
	assert.Zero(t, mkdirs.Load())
}

func TestRecapGenerationID(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 30, 5, 0, time.FixedZone("PST", -8*3600))
	a, b := recapGenerationID(now), recapGenerationID(now)
	assert.True(t, strings.HasPrefix(a, "20261224-173005-"), a)
	assert.Regexp(t, generationIDPattern, a)
	assert.NotEqual(t, a, b)
}

func TestWorkspaceFolderURL(t *testing.T) {
	assert.Equal(t, "https://adb-1.test/browse/folders/42?o=7", workspaceFolderURL("https://adb-1.test/", 42, 7))
}

func TestRecapSummaryEscapesControlCharactersInServerValues(t *testing.T) {
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &out, io.Discard, cmdio.TestOptions{}))
	s := defaultRecapStatsFixture()
	s.UserDisplayName = "Ada\x1b]0;title\x07\nEve"
	s.FavoriteGPU.GPUType = "H100\x1b[2J"
	s.LongestRun.Name = "sft\rfinal\tv2"
	printRecapSummary(ctx, &out, &recapResult{
		Stats:           &s,
		Persona:         classifyPersona(&s),
		WorkspaceFolder: recapWorkspaceFolder{URL: "https://workspace.test/browse/folders/42?o=7"},
	})
	assert.Contains(t, out.String(), "Your 2026 recap, Ada\\u001b]0;title\\u0007\\nEve\n")
	assert.Contains(t, out.String(), "H100\\u001b[2J (62% of GPU hours)")
	assert.Contains(t, out.String(), ", sft\\rfinal\\tv2 on 64 × H100\n")
	assert.NotContains(t, out.String(), "\x1b")
	assert.NotContains(t, out.String(), "\r")
	assert.NotContains(t, out.String(), "\t")
}

func TestRecapSaveErrorEscapesControlCharactersInTheFolder(t *testing.T) {
	w := recapWorkspace(t, func(s *testserver.Server) {
		s.Handle("POST", "/api/2.0/workspace/mkdirs", func(testserver.Request) any {
			return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]string{"error_code": "PERMISSION_DENIED", "message": "no access"}}
		})
	})
	t.Setenv(airio.UserWorkspaceDirEnv, "/Workspace/Users/ada\x1b[2J\nError: forged")
	statsFile := writeConfigFile(t, "stats.json", `{"year": 2026, "user_display_name": "Ada", "total_runs": 1}`)
	_, _, err := runRecapCmd(t, w, flags.OutputText, statsFile)
	require.ErrorContains(t, err, "failed to create workspace folder /Workspace/Users/ada\\u001b[2J\\nError: forged/air-recap-2026/")
	assert.NotContains(t, err.Error(), "\x1b")
	assert.NotContains(t, err.Error(), "\nError: forged")
}

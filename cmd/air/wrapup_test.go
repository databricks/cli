package aircmd

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorkspaceID is the workspace ID the test server reports from scim/v2/Me.
const fakeWorkspaceID = "900800700600"

var generationIDPattern = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{8}$`)

// wrapWorkspace starts a fake workspace. override registers handlers before the
// defaults, since the first handler registered for a route wins.
func wrapWorkspace(t *testing.T, override func(*testserver.Server)) *databricks.WorkspaceClient {
	t.Helper()
	t.Setenv(userWorkspaceDirEnv, "")
	server := testserver.New(t)
	t.Cleanup(server.Close)
	if override != nil {
		override(server)
	}
	testserver.AddDefaultHandlers(server)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	return w
}

// runWrapUpCmd runs `air run --wrap-up-2026` against w and returns stdout and
// stderr separately.
func runWrapUpCmd(t *testing.T, w *databricks.WorkspaceClient, out flags.Output, statsFile string) (stdout, stderr string, err error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	cmd := withOutput(newRunCommand(true), out)
	require.NoError(t, cmd.Flags().Set(wrapUpFlag, "true"))
	if statsFile != "" {
		require.NoError(t, cmd.Flags().Set(wrapStatsFileFlag, statsFile))
	}
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), out, nil, &outBuf, &errBuf, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, w))
	cmd.SetOut(&outBuf)
	err = cmd.RunE(cmd, nil)
	return outBuf.String(), errBuf.String(), err
}

func runWrapUpJSON(t *testing.T, w *databricks.WorkspaceClient, statsFile string) wrapResult {
	t.Helper()
	stdout, stderr, err := runWrapUpCmd(t, w, flags.OutputJSON, statsFile)
	require.NoError(t, err)
	assert.Empty(t, stderr, "JSON mode must not print prose")
	var env struct {
		Data wrapResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &env), "stdout must be a single JSON envelope")
	return env.Data
}

func wrapHome(t *testing.T, w *databricks.WorkspaceClient) string {
	t.Helper()
	me, err := w.CurrentUser.Me(t.Context(), iam.MeRequest{})
	require.NoError(t, err)
	return path.Join("/Workspace/Users", me.UserName, wrapWorkspaceDirName)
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
	s := defaultWrapStatsFixture
	assert.Equal(t,
		"I'm a real Big Data Sorcerer on Databricks AI Runtime: 18,433 GPU hours in 2026 ✨ #DatabricksAIRuntime",
		shareText(&s, classifyPersona(&s)))
}

func TestShareURLs(t *testing.T) {
	const text = "I'm an AI Frontier Explorer: 2,875 GPU hours & more ✨ #DatabricksAIRuntime"

	x := xShareURL(text)
	assert.Equal(t, "https://twitter.com/intent/tweet?text=I%27m%20an%20AI%20Frontier%20Explorer%3A%202%2C875%20GPU%20hours%20%26%20more%20%E2%9C%A8%20%23DatabricksAIRuntime", x)

	li := linkedInShareLink(text)
	assert.Equal(t, "https://www.linkedin.com/feed/?shareActive=true&text=I%27m%20an%20AI%20Frontier%20Explorer%3A%202%2C875%20GPU%20hours%20%26%20more%20%E2%9C%A8%20%23DatabricksAIRuntime", li)

	// Both round-trip to the original text, so no character is lost or split.
	for _, raw := range []string{x, li} {
		u, err := url.Parse(raw)
		require.NoError(t, err)
		assert.Empty(t, u.Fragment, "a raw # would truncate the text")
		assert.Equal(t, text, u.Query().Get("text"))
	}
}

func TestWrapUpSavesCardsToWorkspaceFolder(t *testing.T) {
	w := wrapWorkspace(t, nil)
	got := runWrapUpJSON(t, w, filepath.Join("testdata", "wrapup", "marathon-trainer.json"))

	folder := got.WorkspaceFolder.Path
	assert.Equal(t, wrapHome(t, w), path.Dir(folder))
	assert.Regexp(t, generationIDPattern, path.Base(folder))

	status, err := w.Workspace.GetStatusByPath(t.Context(), folder)
	require.NoError(t, err)
	assert.Equal(t, w.Config.Host+"/browse/folders/"+strconv.FormatInt(status.ObjectId, 10)+"?o="+fakeWorkspaceID, got.WorkspaceFolder.URL)

	stats, err := fileWrapStatsClient{path: filepath.Join("testdata", "wrapup", "marathon-trainer.json")}.GetWrapStats(t.Context(), wrapYear)
	require.NoError(t, err)
	want, err := renderWrapCards(buildWrapCards(stats, classifyPersona(stats)))
	require.NoError(t, err)

	require.Len(t, got.Cards, len(want))
	for i, card := range got.Cards {
		assert.Equal(t, want[i].name, card.Name)
		assert.Equal(t, path.Join(folder, card.Name), card.Path)
		data := readWorkspaceFile(t, w, card.Path)
		assert.Equal(t, want[i].png, data, "%s content", card.Name)
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err)
		assert.Equal(t, cardSize, cfg.Width)
	}

	assert.Equal(t, "marathon-trainer", got.Persona.ID)
	assert.Equal(t, "Grace Hopper", got.Stats.UserDisplayName)
	assert.Equal(t, "I'm a Marathon Trainer on Databricks AI Runtime: 6,240 GPU hours in 2026 ✨ #DatabricksAIRuntime", got.ShareText)
	assert.Equal(t, xShareURL(got.ShareText), got.ShareURLs.X)
	assert.Equal(t, linkedInShareLink(got.ShareText), got.ShareURLs.LinkedIn)
}

func TestWrapUpTextOutput(t *testing.T) {
	w := wrapWorkspace(t, nil)
	stdout, _, err := runWrapUpCmd(t, w, flags.OutputText, "")
	require.NoError(t, err)

	assert.Contains(t, stdout, "Your 2026 in a wrap, Ada Lovelace")
	assert.Contains(t, stdout, "Workloads launched   1,284")
	assert.Contains(t, stdout, "You are a real Big Data Sorcerer")
	assert.Contains(t, stdout, "Saved 7 cards to your workspace folder "+wrapHome(t, w)+"/")
	assert.Contains(t, stdout, "  07-persona.png")
	assert.Contains(t, stdout, "Open the folder: "+w.Config.Host+"/browse/folders/")
	assert.Contains(t, stdout, "https://twitter.com/intent/tweet?text=")
	assert.Contains(t, stdout, "https://www.linkedin.com/feed/?shareActive=true&text=")
	assert.Contains(t, stdout, "Download a card from the folder")
	assert.NotContains(t, stdout, "Submitted workload", "wrap-up mode must not submit")
}

func TestWrapUpUsesANewFolderEveryRun(t *testing.T) {
	w := wrapWorkspace(t, nil)
	first := runWrapUpJSON(t, w, "")
	second := runWrapUpJSON(t, w, "")

	assert.NotEqual(t, first.WorkspaceFolder.Path, second.WorkspaceFolder.Path)
	assert.NotEqual(t, first.WorkspaceFolder.URL, second.WorkspaceFolder.URL)
	for _, f := range []wrapWorkspaceFolder{first.WorkspaceFolder, second.WorkspaceFolder} {
		assert.Len(t, listWorkspaceDir(t, w, f.Path), 7, f.Path)
	}
}

func TestWrapUpFailures(t *testing.T) {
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
			errMsg: "saved 2 of 7 cards to /Workspace/Users/",
			saved:  2,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var uploads atomic.Int32
			w := wrapWorkspace(t, func(s *testserver.Server) { tc.override(s, &uploads) })
			stdout, _, err := runWrapUpCmd(t, w, flags.OutputJSON, "")
			require.ErrorContains(t, err, tc.errMsg)
			if tc.sentinel != nil {
				assert.ErrorIs(t, err, tc.sentinel)
			}
			assert.Empty(t, stdout, "a failed run must not report success")

			if tc.saved > 0 {
				assert.ErrorContains(t, err, "then failed to upload 03-gpu-hours.png")
				dir := regexp.MustCompile(`/Workspace/Users/\S+/air-wrap-2026/\d{8}-\d{6}-[0-9a-f]{8}`).FindString(err.Error())
				require.NotEmpty(t, dir)
				// Cards uploaded before the failure stay; nothing is cleaned up.
				assert.ElementsMatch(t, []string{"01-title.png", "02-runs.png"}, listWorkspaceDir(t, w, dir))
			}
		})
	}
}

func TestWrapUpRejectsInvalidStatsFileBeforeUploading(t *testing.T) {
	var mkdirs atomic.Int32
	w := wrapWorkspace(t, func(s *testserver.Server) {
		s.Handle("POST", "/api/2.0/workspace/mkdirs", func(req testserver.Request) any {
			mkdirs.Add(1)
			return testserver.Response{StatusCode: http.StatusInternalServerError}
		})
	})
	statsFile := writeConfigFile(t, "stats.json", `{"year": 2025, "busiest_month": {"month": 1}}`)
	_, _, err := runWrapUpCmd(t, w, flags.OutputText, statsFile)
	assert.ErrorContains(t, err, "invalid wrap stats: year: expected 2026, got 2025")
	assert.Zero(t, mkdirs.Load())
}

func TestRunWrapUpFlagValidation(t *testing.T) {
	tests := []struct {
		name   string
		flags  map[string]string
		errMsg string
	}{
		{"wrap with file", map[string]string{wrapUpFlag: "true", "file": "run.yaml"}, "--wrap-up-2026 generates your recap cards and submits no workload, so it can't be combined with --file"},
		{"wrap with watch and dry-run", map[string]string{wrapUpFlag: "true", "watch": "true", "dry-run": "true"}, "can't be combined with --watch, --dry-run"},
		{"wrap with override", map[string]string{wrapUpFlag: "true", "override": "compute.num_accelerators=8"}, "can't be combined with --override"},
		{"wrap with idempotency key", map[string]string{wrapUpFlag: "true", "idempotency-key": "k"}, "can't be combined with --idempotency-key"},
		{"stats file without wrap", map[string]string{wrapStatsFileFlag: "stats.json", "file": "run.yaml", "dry-run": "true"}, "--wrap-stats-file only applies with --wrap-up-2026"},
		{"normal run still requires file", map[string]string{"dry-run": "true"}, `required flag(s) "file" not set`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newRunCommand(true)
			for name, value := range tc.flags {
				require.NoError(t, cmd.Flags().Set(name, value))
			}
			cmd.SetContext(cmdio.MockDiscard(t.Context()))
			assert.ErrorContains(t, cmd.PreRunE(cmd, nil), tc.errMsg)
		})
	}
}

func TestRunDryRunWithFilePassesPreRun(t *testing.T) {
	cmd := newRunCommand(true)
	require.NoError(t, cmd.Flags().Set("file", "run.yaml"))
	require.NoError(t, cmd.Flags().Set("dry-run", "true"))
	assert.NoError(t, cmd.PreRunE(cmd, nil))
}

func TestWrapGenerationID(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 30, 5, 0, time.FixedZone("PST", -8*3600))
	a, b := wrapGenerationID(now), wrapGenerationID(now)
	assert.True(t, strings.HasPrefix(a, "20261224-173005-"), a)
	assert.Regexp(t, generationIDPattern, a)
	assert.NotEqual(t, a, b)
}

func TestWorkspaceFolderURL(t *testing.T) {
	assert.Equal(t, "https://adb-1.test/browse/folders/42?o=7", workspaceFolderURL("https://adb-1.test/", 42, 7))
}

func TestWrapIncompatibleFlagsExistOnRun(t *testing.T) {
	cmd := newRunCommand(true)
	for _, name := range wrapIncompatibleFlags {
		assert.NotNil(t, cmd.Flags().Lookup(name), name)
	}
}

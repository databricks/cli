package aircmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// runCancelAll runs `cancel --all` against w with the given output mode and
// stdin, capturing output into buf.
func runCancelAll(t *testing.T, w *databricks.WorkspaceClient, out flags.Output, in io.Reader, buf *bytes.Buffer) error {
	t.Helper()
	cmd := withOutput(newCancelCommand(), out)
	require.NoError(t, cmd.Flags().Set("all", "true"))
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), out, in, buf, buf, "", ""))
	cmd.SetContext(cmdctx.SetWorkspaceClient(ctx, w))
	return cmd.RunE(cmd, nil)
}

// cancelEnvelope decodes the air JSON envelope with the cancel payload.
type cancelEnvelope struct {
	V    int        `json:"v"`
	Data cancelData `json:"data"`
}

// runCancel runs the cancel command against w with the given output mode and
// stdin, capturing stdout/stderr into buf.
func runCancel(t *testing.T, w *databricks.WorkspaceClient, out flags.Output, in string, buf *bytes.Buffer, args ...string) (*cobra.Command, error) {
	t.Helper()
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), out, strings.NewReader(in), buf, buf, "", ""))
	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	cmd := withOutput(newCancelCommand(), out)
	cmd.SetContext(ctx)
	return cmd, cmd.RunE(cmd, args)
}

func TestCancelArgs(t *testing.T) {
	tests := []struct {
		name    string
		all     bool
		args    []string
		wantErr string
	}{
		{name: "one id", args: []string{"123"}},
		{name: "many ids", args: []string{"123", "456"}},
		{name: "all", all: true},
		{name: "no input", wantErr: "provide at least one JOB_RUN_ID, or use --all"},
		{name: "ids with all", all: true, args: []string{"123"}, wantErr: "cannot combine JOB_RUN_ID arguments with --all"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newCancelCommand()
			if tc.all {
				require.NoError(t, cmd.Flags().Set("all", "true"))
			}
			err := cmd.Args(cmd, tc.args)
			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestCancelRunInvalidID(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	for _, id := range []string{"abc", "0", "-1"} {
		err := cancelRun(t.Context(), m.WorkspaceClient, id, false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid run ID")
	}
}

// expectAirRun stubs runs/get to return an AIR run for id.
func expectAirRun(m *mocks.MockWorkspaceClient, id int64) {
	run := airRun(id, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp")
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: id}).Return(&run, nil)
}

func TestCancelByIDSuccess(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectAirRun(m, 123)
	expectAirRun(m, 456)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 123}).Return(nil, nil)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 456}).Return(nil, nil)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputText, "", &buf, "123", "456")
	require.NoError(t, err)

	out := buf.String()
	assert.Contains(t, out, "Successfully requested cancellation for run 123")
	assert.Contains(t, out, "Successfully requested cancellation for run 456")
	// More than one run canceled prints the count summary.
	assert.Contains(t, out, "Successfully requested cancellation for 2 run(s).")
}

func TestCancelByIDNotFound(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 5}).Return(nil, apierr.ErrResourceDoesNotExist)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputText, "", &buf, "5")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	out := buf.String()
	assert.Contains(t, out, "Run 5 not found")
	assert.Contains(t, out, "1 run(s) failed to cancel.")
}

func TestCancelByIDNotFoundInvalidParam(t *testing.T) {
	// The cancel endpoint reports an unknown run as 400 INVALID_PARAMETER_VALUE,
	// which the SDK does not remap to ErrResourceDoesNotExist for this path.
	m := mocks.NewMockWorkspaceClient(t)
	expectAirRun(m, 5)
	apiErr := &apierr.APIError{StatusCode: http.StatusBadRequest, ErrorCode: "INVALID_PARAMETER_VALUE", Message: "Run 5 does not exist."}
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 5}).Return(nil, apiErr)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputText, "", &buf, "5")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Contains(t, buf.String(), "Run 5 not found")
}

func TestCancelPartialFailureJSON(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectAirRun(m, 123)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 123}).Return(nil, nil)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 5}).Return(nil, apierr.ErrResourceDoesNotExist)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputJSON, "", &buf, "123", "5")
	// The envelope is printed, but a failure still exits non-zero.
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	var got cancelEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, []string{"123"}, got.Data.Canceled)
	require.Len(t, got.Data.Failed, 1)
	assert.Equal(t, "5", got.Data.Failed[0].RunID)
	assert.False(t, got.Data.All)
}

func TestCancelByIDSuccessJSON(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectAirRun(m, 123)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 123}).Return(nil, nil)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputJSON, "", &buf, "123")
	require.NoError(t, err)

	var got cancelEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, []string{"123"}, got.Data.Canceled)
	assert.Empty(t, got.Data.Failed)
}

func TestCancelByIDGenericFailure(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	expectAirRun(m, 7)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 7}).Return(nil, errors.New("boom"))

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputText, "", &buf, "7")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Contains(t, buf.String(), "Failed to cancel run 7: boom")
}

func TestCancelByIDRejectsNonAirRun(t *testing.T) {
	// A non-AIR run (e.g. a notebook job) is rejected without calling CancelRun;
	// the mock fails the test on any unexpected CancelRun call. Other IDs in
	// the same invocation are still canceled.
	m := mocks.NewMockWorkspaceClient(t)
	notebookRun := &jobs.Run{RunId: 9, Tasks: []jobs.RunTask{{NotebookTask: &jobs.NotebookTask{NotebookPath: "/x"}}}}
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 9}).Return(notebookRun, nil)
	expectAirRun(m, 123)
	m.GetMockJobsAPI().EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 123}).Return(nil, nil)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputText, "", &buf, "9", "123")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	out := buf.String()
	assert.Contains(t, out, "Failed to cancel run 9: run 9 is not an AI Runtime run")
	assert.Contains(t, out, "databricks jobs cancel-run 9")
	assert.Contains(t, out, "Successfully requested cancellation for run 123")
	assert.Contains(t, out, "1 run(s) failed to cancel.")
}

func TestCancelByIDRejectsNonAirRunJSON(t *testing.T) {
	m := mocks.NewMockWorkspaceClient(t)
	m.GetMockJobsAPI().EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 9}).Return(&jobs.Run{RunId: 9, Tasks: []jobs.RunTask{{}}}, nil)

	var buf bytes.Buffer
	_, err := runCancel(t, m.WorkspaceClient, flags.OutputJSON, "", &buf, "9")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)

	var got cancelEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Empty(t, got.Data.Canceled)
	require.Len(t, got.Data.Failed, 1)
	assert.Equal(t, "9", got.Data.Failed[0].RunID)
	assert.Contains(t, got.Data.Failed[0].Error, "not an AI Runtime run")
}

// --all matches runs by their creator, so it refuses to run when the credentials resolve
// to a principal without a user name, whichever API answered: an empty filter would match
// every active run the caller can see.
func TestCancelAllRefusesEmptyUserName(t *testing.T) {
	var cancelCalls, listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.0/identity/me":
			// identity/me answers a user without a username, so the read falls back to SCIM.
			_, _ = w.Write([]byte(`{"user": {"user_id": "1", "username": "  ", "account_user_status": "ACTIVE"}}`))
		case "/api/2.0/preview/scim/v2/Me":
			_, _ = w.Write([]byte(`{"userName": ""}`))
		case "/api/2.2/jobs/runs/cancel":
			cancelCalls.Add(1)
			_, _ = w.Write([]byte(`{}`))
		case "/api/2.2/jobs/runs/list":
			listCalls.Add(1)
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	err := runCancelAll(t, newTestWorkspaceClient(t, srv.URL), flags.OutputText, nil, &buf)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "without a user name")
	assert.Zero(t, cancelCalls.Load(), "nothing is canceled")
	assert.Zero(t, listCalls.Load(), "no runs are listed")
}

func TestCancelAllNoActiveRuns(t *testing.T) {
	w := newTestWorkspaceClient(t, runsServer(t, runsListBody(t, "")).URL)
	var buf bytes.Buffer
	require.NoError(t, runCancelAll(t, w, flags.OutputText, nil, &buf))
	assert.Contains(t, buf.String(), "No active runs found.")
}

func TestCancelAllNoActiveRunsJSON(t *testing.T) {
	srv := runsServer(t, runsListBody(t, ""))
	w := newTestWorkspaceClient(t, srv.URL)

	var buf bytes.Buffer
	require.NoError(t, runCancelAll(t, w, flags.OutputJSON, nil, &buf))

	var got cancelEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Empty(t, got.Data.Canceled)
	assert.True(t, got.Data.All)
	assert.Equal(t, srv.URL, got.Data.Workspace)
}

func TestCancelAllConfirmYes(t *testing.T) {
	srv := runsServer(t, runsListBody(t, "",
		airBaseRun(111, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-a"),
		airBaseRun(222, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-b"),
	))
	w := newTestWorkspaceClient(t, srv.URL)

	var buf bytes.Buffer
	require.NoError(t, runCancelAll(t, w, flags.OutputText, strings.NewReader("y\n"), &buf))
	out := buf.String()
	assert.Contains(t, out, "active run(s) to cancel")
	assert.Contains(t, out, "Successfully requested cancellation for run 111")
	assert.Contains(t, out, "Successfully requested cancellation for run 222")
}

// Under -o json the preview still precedes the prompt: it goes to stderr, so
// the JSON on stdout is unaffected.
func TestCancelAllJSONPromptListsRuns(t *testing.T) {
	srv := runsServer(t, runsListBody(t, "",
		airBaseRun(111, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-a"),
	))
	w := newTestWorkspaceClient(t, srv.URL)

	var buf bytes.Buffer
	require.NoError(t, runCancelAll(t, w, flags.OutputJSON, strings.NewReader("y\n"), &buf))
	out := buf.String()
	preview := strings.Index(out, "Found 1 active run(s) to cancel:")
	prompt := strings.Index(out, "Cancel 1 run(s)")
	require.GreaterOrEqual(t, preview, 0, out)
	require.Greater(t, prompt, preview, out)
}

func TestCancelAllAbort(t *testing.T) {
	srv := runsServer(t, runsListBody(t, "",
		airBaseRun(111, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-a"),
	))
	w := newTestWorkspaceClient(t, srv.URL)

	var buf bytes.Buffer
	err := runCancelAll(t, w, flags.OutputText, strings.NewReader("n\n"), &buf)
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	assert.Contains(t, buf.String(), "Cancellation aborted.")
}

func TestCancelAllConfirmReadError(t *testing.T) {
	srv := runsServer(t, runsListBody(t, "",
		airBaseRun(111, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-a"),
	))
	w := newTestWorkspaceClient(t, srv.URL)

	var buf bytes.Buffer
	err := runCancelAll(t, w, flags.OutputText, iotest.ErrReader(errors.New("read failed")), &buf)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read failed")
}

func TestCancelAllMeError(t *testing.T) {
	// identity/me fails with a non-retriable 403.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"PERMISSION_DENIED","message":"nope"}`))
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	err := runCancelAll(t, newTestWorkspaceClient(t, srv.URL), flags.OutputText, nil, &buf)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to resolve current user")
}

func TestCancelAllListError(t *testing.T) {
	// The current user resolves, but listing active runs fails.
	srv := httptest.NewServer(withAirIdentityMe(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.2/jobs/runs/list" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code":"INTERNAL","message":"boom"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	w := newTestWorkspaceClient(t, srv.URL)

	var buf bytes.Buffer
	err := runCancelAll(t, w, flags.OutputText, nil, &buf)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to list active runs")
}

func TestDisplayCancelPreview(t *testing.T) {
	var buf bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &buf, &buf, "", ""))

	started := "2026-06-05 17:32 UTC"
	rows := []listRow{
		{RunID: "111", Experiment: "exp-a", StartedAt: &started},
		{RunID: "222"}, // no experiment or start time -> N/A
	}
	taskKeys := map[string][]string{"111": {"train", "eval"}}
	displayCancelPreview(ctx, rows, taskKeys, "https://my-workspace.cloud.databricks.test")

	out := buf.String()
	assert.Contains(t, out, "Workspace: https://my-workspace.cloud.databricks.test")
	assert.Contains(t, out, "Found 2 active run(s) to cancel:")
	assert.Contains(t, out, "Run ID")
	assert.Contains(t, out, "111")
	assert.Contains(t, out, "exp-a")
	assert.Contains(t, out, "AI Runtime tasks")
	assert.Contains(t, out, "train, eval")
	assert.Contains(t, out, "222")
	assert.Contains(t, out, na)
}

func TestCancelAllCancelsAMultiTaskRunOnce(t *testing.T) {
	// Run 111 has two AI Runtime tasks after a notebook, so air list shows it as
	// two rows; cancel --all must cancel it once and name both tasks.
	multi := airBaseRun(111, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-a")
	multi.Tasks = []jobs.RunTask{
		notebookTask("prep", 1110),
		aiRuntimeTask("train", 1111, "/Users/me@example.com/exp-a", "GPU_1xA10", 1),
		aiRuntimeTask("eval", 1112, "/Users/me@example.com/exp-b", "GPU_1xA10", 1),
	}
	single := airBaseRun(222, "me@example.com", "GPU_1xA10", 1, "/Users/me@example.com/exp-c")
	list := runsListBody(t, "", multi, single)
	var canceled []int64
	srv := httptest.NewServer(withAirIdentityMe(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.2/jobs/runs/list":
			_, _ = w.Write([]byte(list))
		case "/api/2.2/jobs/runs/cancel":
			var req jobs.CancelRun
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			canceled = append(canceled, req.RunId)
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	require.NoError(t, runCancelAll(t, newTestWorkspaceClient(t, srv.URL), flags.OutputText, strings.NewReader("y\n"), &buf))
	out := buf.String()
	assert.Contains(t, out, "Found 2 active run(s) to cancel:")
	assert.Contains(t, out, "train, eval")
	assert.Contains(t, out, "Cancel 2 run(s)")
	assert.ElementsMatch(t, []int64{111, 222}, canceled, "each run is canceled exactly once")
}

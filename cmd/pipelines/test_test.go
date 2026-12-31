package pipelines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/cli/libs/testserver"
	databricks "github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/spf13/cobra"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidatePytestArgs(t *testing.T) {
	tests := []struct {
		args    []string
		wantErr string
	}{
		{args: nil},
		{args: []string{""}, wantErr: "--pytest-arg requires a non-empty value"},
		{args: []string{"-k", "orders and not slow", "-m", "smoke,fast"}},
		{args: []string{"-korders"}, wantErr: `pytest argument "-korders" must be split: pass --pytest-arg=-k --pytest-arg=orders`},
		{args: []string{"-k=orders and not slow"}, wantErr: `pytest argument "-k=orders and not slow" must be split: pass --pytest-arg=-k --pytest-arg='orders and not slow'`},
		{args: []string{"-k", " "}, wantErr: "pytest argument -k requires a non-empty value"},
		{args: []string{"-k", "-m"}, wantErr: `pytest argument -k requires a value, not "-m": pass it in the next --pytest-arg`},
		{args: []string{"-k"}, wantErr: "pytest argument -k requires a value: pass it in the next --pytest-arg"},
		{args: []string{"-x"}, wantErr: `unsupported pytest argument "-x": only -k and -m are supported`},
		{args: []string{"--collect-only"}, wantErr: `unsupported pytest argument "--collect-only": only -k and -m are supported`},
		{args: []string{"tests/test_orders.py"}, wantErr: `unsupported pytest argument "tests/test_orders.py": pass test paths and test IDs as TEST_SELECTION arguments`},
	}
	for _, tc := range tests {
		err := validatePytestArgs(tc.args)
		if tc.wantErr == "" {
			assert.NoError(t, err, tc.args)
		} else {
			assert.EqualError(t, err, tc.wantErr, tc.args)
		}
	}
}

func TestResolveTestSelections(t *testing.T) {
	toWorkspacePath := func(p string) (string, error) {
		if p == "missing" {
			return "", errors.New("not found")
		}
		return "/Workspace/root/" + p, nil
	}

	resolved, err := resolveTestSelections([]string{
		"tests",
		"tests/test_orders.py::TestOrders::test_backfill[a::b]",
		"/Workspace/Users/someone/../someone/tests/test_x.py::test_x",
	}, toWorkspacePath)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"/Workspace/root/tests",
		"/Workspace/root/tests/test_orders.py::TestOrders::test_backfill[a::b]",
		"/Workspace/Users/someone/../someone/tests/test_x.py::test_x",
	}, resolved)

	_, err = resolveTestSelections([]string{"::test_x"}, toWorkspacePath)
	assert.EqualError(t, err, `test selection "::test_x" has no path`)

	_, err = resolveTestSelections([]string{"missing::test_x"}, toWorkspacePath)
	assert.EqualError(t, err, `cannot resolve test selection "missing::test_x": not found`)
}

func TestNewStartTestUpdateRequest(t *testing.T) {
	all := newStartTestUpdateRequest(nil, nil)
	assert.Equal(t, pipelines.StartUpdate{TestOnly: true, TestOptions: &pipelines.PipelineTestOptions{}}, all)
	// An empty test_options must reach the service, where it is rejected if the testing API is off.
	body, err := json.Marshal(all)
	require.NoError(t, err)
	assert.JSONEq(t, `{"test_only": true, "test_options": {}}`, string(body))
	assert.Equal(t, pipelines.StartUpdate{
		TestOnly:    true,
		TestOptions: &pipelines.PipelineTestOptions{TestSelection: []string{"/Workspace/tests"}, PytestArgs: []string{"-k", "orders"}},
	}, newStartTestUpdateRequest([]string{"/Workspace/tests"}, []string{"-k", "orders"}))
}

func TestRootPathSelection(t *testing.T) {
	got, err := rootPathSelection("/Workspace/Users/someone/orders/", "../other/tests")
	require.NoError(t, err)
	// The path is not cleaned, so the service rejects ".." with its own error.
	assert.Equal(t, "/Workspace/Users/someone/orders/../other/tests", got)

	_, err = rootPathSelection("", "tests")
	assert.ErrorContains(t, err, "the pipeline has no root_path")
}

// Source-linked deployments run the source files, as TranslatePaths maps them.
func TestBundleFilesRootSourceLinked(t *testing.T) {
	b := &bundle.Bundle{SyncRootPath: "/Workspace/Users/someone/orders"}
	b.Config.Workspace.FilePath = "/Workspace/Users/someone/.bundle/orders/dev/files"
	b.Config.Workspace.SyncMode = config.SyncModeInPlace
	assert.Equal(t, "/Workspace/Users/someone/orders", bundleFilesRoot(b))
}

func TestBundleTestSelectionPath(t *testing.T) {
	syncRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(syncRoot, "pipeline", "tests"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(syncRoot, "conftest.py"), nil, 0o644))
	filesRoot := "/Workspace/Users/someone/.bundle/orders/dev/files"

	// A path may leave the working directory as long as it stays in the synchronized files.
	got, err := bundleTestSelectionPath(filepath.Join(syncRoot, "pipeline", "tests"), syncRoot, filesRoot, filepath.Join("..", "..", "conftest.py"))
	require.NoError(t, err)
	assert.Equal(t, filesRoot+"/conftest.py", got)

	// A path that does not exist locally is an error, so that a typo fails before compute starts.
	_, err = bundleTestSelectionPath(syncRoot, syncRoot, filesRoot, "tests/test_a.py")
	assert.EqualError(t, err, filepath.ToSlash(filepath.Join(syncRoot, "tests", "test_a.py"))+" does not exist; pass a local path or an absolute workspace path")

	// A path outside the synchronized files is an error. The error shows forward slashes.
	_, err = bundleTestSelectionPath(syncRoot, syncRoot, filesRoot, filepath.Join("..", "tests"))
	assert.ErrorContains(t, err, "is not in the files synced from "+filepath.ToSlash(syncRoot))
}

func TestNotPipelineKeyError(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	b := &bundle.Bundle{}
	b.Config.Resources.Pipelines = map[string]*resources.Pipeline{"orders": {}, "customers": {}}
	err := notPipelineKeyError(cmd, b, "tests/test_orders.py", []string{"tests/test_orders.py", "tests/test_x.py::test_a b"})
	assert.EqualError(t, err, `"tests/test_orders.py" is not a pipeline in this bundle (pipelines: customers, orders). Usage: test customers tests/test_orders.py 'tests/test_x.py::test_a b'`)

	err = notPipelineKeyError(cmd, &bundle.Bundle{}, "tests", []string{"tests"})
	assert.EqualError(t, err, `"tests" is not a pipeline in this bundle, and the bundle has no pipelines`)
}

func TestWithDeployHint(t *testing.T) {
	parent := &cobra.Command{Use: "pipelines"}
	cmd := &cobra.Command{Use: "test"}
	parent.AddCommand(cmd)
	withTesting := testTarget{key: "orders", bundleHasTesting: true}

	// Real service wire format: generic error_code + plain message + ErrorInfo.reason.
	server := testserver.New(t)
	server.Handle("POST", "/api/2.0/pipelines/p1/updates", func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]any{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "The pipeline has no test sources. Set `testing.sources` to the test files or folders to run.",
				"details": []map[string]any{{
					"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
					"reason": pipelineTestNoTestSources,
					"domain": "data-pipelines",
				}},
			},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	_, noSourcesFromDetails := startTestUpdate(t.Context(), w, "p1", newStartTestUpdateRequest(nil, nil))
	require.Error(t, noSourcesFromDetails)

	err = withDeployHint(cmd, withTesting, noSourcesFromDetails)
	assert.ErrorIs(t, err, noSourcesFromDetails)
	assert.EqualError(t, err, "The pipeline has no test sources. Set `testing.sources` to the test files or folders to run.\nThe bundle sets testing for orders, but the deployed pipeline has none. Run 'pipelines deploy' first")

	// Fallback: error class in message prefix.
	noSources := &apierr.APIError{ErrorCode: "INVALID_PARAMETER_VALUE", Message: "[PIPELINE_TEST_NO_TEST_SOURCES] The pipeline has no test sources."}
	err = withDeployHint(cmd, withTesting, noSources)
	assert.ErrorIs(t, err, noSources)
	assert.EqualError(t, err, "[PIPELINE_TEST_NO_TEST_SOURCES] The pipeline has no test sources.\nThe bundle sets testing for orders, but the deployed pipeline has none. Run 'pipelines deploy' first")

	// No hint without testing in the bundle, or for another ErrorInfo reason / error.
	assert.Same(t, noSourcesFromDetails, withDeployHint(cmd, testTarget{key: "orders"}, noSourcesFromDetails))
	server.Handle("POST", "/api/2.0/pipelines/p2/updates", func(req testserver.Request) any {
		return testserver.Response{
			StatusCode: http.StatusBadRequest,
			Body: map[string]any{
				"error_code": "INVALID_PARAMETER_VALUE",
				"message":    "Other error.",
				"details": []map[string]any{{
					"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
					"reason": "OTHER_ERROR_CLASS",
				}},
			},
		}
	})
	_, otherReason := startTestUpdate(t.Context(), w, "p2", newStartTestUpdateRequest(nil, nil))
	require.Error(t, otherReason)
	assert.Same(t, otherReason, withDeployHint(cmd, withTesting, otherReason))
	conflict := &apierr.APIError{ErrorCode: "RESOURCE_CONFLICT", Message: "An active update already exists."}
	assert.Same(t, error(conflict), withDeployHint(cmd, withTesting, conflict))
}

func TestTestRunError(t *testing.T) {
	ev := newTestEvents(t)
	tests := []struct {
		name    string
		events  func() []testPipelineEvent
		state   pipelines.UpdateInfoState
		wantErr string
	}{
		{
			name: "incomplete after completion",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{ev.testCase("t::a", "PASSED", "")}
			},
			state:   pipelines.UpdateInfoStateCompleted,
			wantErr: root.ErrAlreadyPrinted.Error(),
		},
		{
			name: "update failed with the service's verdict although no test failed",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{
					ev.testCase("t::a", "PASSED", ""),
					ev.summary(1, 1, 0, 0, 0),
					decodeTestEvent(t, `{"id": "fatal", "error": {"fatal": true, "exceptions": [{"message": "[PIPELINE_TEST_FAILED] 1 of the pipeline's tests failed."}]}}`),
				}
			},
			state:   pipelines.UpdateInfoStateFailed,
			wantErr: "update u1 is FAILED: [PIPELINE_TEST_FAILED] 1 of the pipeline's tests failed.",
		},
		{
			name: "tests failed although the update completed",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{ev.testCase("t::a", "FAILED", ""), ev.summary(1, 0, 1, 0, 0)}
			},
			state:   pipelines.UpdateInfoStateCompleted,
			wantErr: root.ErrAlreadyPrinted.Error(),
		},
		{
			name: "no tests collected although the update completed",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{ev.summary(0, 0, 0, 0, 0)}
			},
			state:   pipelines.UpdateInfoStateCompleted,
			wantErr: root.ErrAlreadyPrinted.Error(),
		},
		{
			name: "all tests passed but the completed update reported a fatal error",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{
					ev.testCase("t::a", "PASSED", ""),
					ev.summary(1, 1, 0, 0, 0),
					decodeTestEvent(t, `{"id": "fatal", "error": {"fatal": true, "exceptions": [{"message": "result delivery failed"}]}}`),
				}
			},
			state:   pipelines.UpdateInfoStateCompleted,
			wantErr: "update u1 is COMPLETED: result delivery failed",
		},
		{
			name: "all tests were skipped",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{ev.testCase("t::a", "SKIPPED", ""), ev.summary(1, 0, 0, 1, 0)}
			},
			state: pipelines.UpdateInfoStateCompleted,
		},
		{
			name: "canceled after tests failed",
			events: func() []testPipelineEvent {
				return []testPipelineEvent{ev.testCase("t::a", "FAILED", ""), ev.summary(1, 0, 1, 0, 0)}
			},
			state:   pipelines.UpdateInfoStateCanceled,
			wantErr: "update u1 is CANCELED",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			run := newTestRun()
			for _, e := range tc.events() {
				run.add(e)
			}
			err := testRunError("u1", tc.state, run, run.incompleteReason(tc.state))
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tc.wantErr)
			}
		})
	}
}

func TestRelativeTestID(t *testing.T) {
	id := "/Workspace/Users/someone/orders/tests/test_a.py::test_x"
	assert.Equal(t, "tests/test_a.py::test_x", relativeTestID("/Workspace/Users/someone/orders", id))
	// root_path may lack the /Workspace prefix that the service adds to test IDs.
	assert.Equal(t, "tests/test_a.py::test_x", relativeTestID("/Users/someone/orders/", id))
	assert.Equal(t, id, relativeTestID("/Workspace/Users/someone/other", id))
	assert.Equal(t, id, relativeTestID("", id))
}

func TestBundleJUnitFolder(t *testing.T) {
	// Immutable deployment keeps bundleFilesRoot empty (so terminal IDs stay copy-pasteable
	// /Workspace paths) while resolving the snapshot's full_path for stable JUnit classnames.
	b := &bundle.Bundle{}
	b.Config.Workspace.SyncMode = config.SyncModeImmutable
	b.Config.Workspace.FilePath = resources.SnapshotFullPathRef + "/files"
	b.DeploymentBundle.StateDB.OpenWithData("state", dstate.Database{
		State: map[string]dstate.ResourceEntry{
			resources.SnapshotKey: {
				ID:    "deployed-snapshot",
				State: []byte(`{"full_path":"/Workspace/Users/u/.snapshots/abc/snapshot"}`),
			},
		},
	})
	assert.Empty(t, bundleFilesRoot(b))
	folder := bundleJUnitFolder(t.Context(), b)
	assert.Equal(t, "/Workspace/Users/u/.snapshots/abc/snapshot/files", folder)
	target := testTarget{projectFolder: bundleFilesRoot(b), junitFolder: folder}
	id := "/Workspace/Users/u/.snapshots/abc/snapshot/files/tests/test_orders.py::test_backfill"
	assert.Equal(t, id, target.shortTestID(id))
	className, caseName := junitCaseName(relativeTestID(target.junitProjectFolder(), id))
	assert.Equal(t, "tests.test_orders", className)
	assert.Equal(t, "test_backfill", caseName)

	// Missing snapshot in state falls back to "" rather than leaking the unresolved "${...}" string.
	empty := &bundle.Bundle{}
	empty.Config.Workspace.SyncMode = config.SyncModeImmutable
	empty.Config.Workspace.FilePath = resources.SnapshotFullPathRef + "/files"
	empty.DeploymentBundle.StateDB.OpenWithData("state", dstate.Database{})
	assert.Empty(t, bundleJUnitFolder(t.Context(), empty))

	// Non-immutable deployment returns workspace.file_path directly.
	regular := &bundle.Bundle{}
	regular.Config.Workspace.FilePath = "/Workspace/Users/someone/.bundle/orders/dev/files"
	assert.Equal(t, "/Workspace/Users/someone/.bundle/orders/dev/files", bundleJUnitFolder(t.Context(), regular))
}

// The wait reads events from the last timestamp, where a later event can share that timestamp,
// and reads all events again after the update ends, where an event can appear late.
func TestWaitForTestUpdate(t *testing.T) {
	event := func(id, caseID, status, timestamp string) map[string]any {
		return map[string]any{
			"id": id, "event_type": "test_case_progress", "timestamp": timestamp,
			"origin": map[string]any{"test_case_id": caseID}, "details": map[string]any{"test_case_progress": map[string]any{"status": status}},
		}
	}
	a, b := "/Workspace/p/tests/test_a.py::test_a", "/Workspace/p/tests/test_a.py::test_b"
	first := []map[string]any{
		event("e1", a, "PENDING", "2026-01-01T00:00:01.000Z"),
		event("e2", b, "PENDING", "2026-01-01T00:00:01.000Z"),
		event("e3", a, "PASSED", "2026-01-01T00:00:02.000Z"),
	}
	// e4 has the timestamp of the cursor; e5 and the summary are readable only after the update ends.
	tie := append(first[2:], event("e4", b, "RUNNING", "2026-01-01T00:00:02.000Z"))
	late := []map[string]any{event("e5", b, "PASSED", "2026-01-01T00:00:03.000Z"), {
		"id": "e6", "event_type": "test_run_summary", "timestamp": "2026-01-01T00:00:04.000Z",
		"details": map[string]any{"test_run_summary": map[string]any{"total": 2, "passed": 2}},
	}}

	server := testserver.New(t)
	polls := 0
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req testserver.Request) any {
		polls++
		state := "RUNNING"
		if polls == 2 {
			state = "COMPLETED"
		}
		return map[string]any{"update": map[string]any{"update_id": "u1", "state": state}}
	})
	var filters []string
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req testserver.Request) any {
		filter := req.URL.Query().Get("filter")
		filters = append(filters, filter)
		switch {
		case !strings.Contains(filter, "timestamp") && polls == 1:
			return map[string]any{"events": first}
		case strings.Contains(filter, "timestamp"):
			return map[string]any{"events": tie}
		default:
			return map[string]any{"events": append(append(first, tie...), late...)}
		}
	})

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	var out bytes.Buffer
	run := newTestRun()
	printer := &testProgressPrinter{out: &out, shortID: func(id string) string { return relativeTestID("/Workspace/p", id) }}
	state, err := waitForTestUpdate(t.Context(), w, "p1", "u1", run, printer)
	require.NoError(t, err)

	assert.Equal(t, pipelines.UpdateInfoStateCompleted, state)
	assert.Equal(t, []string{
		"update_id = 'u1'",
		"update_id = 'u1' AND timestamp >= '2026-01-01T00:00:02.000Z'",
		"update_id = 'u1'",
	}, filters)
	assert.Empty(t, run.incompleteReason(state))
	assert.Equal(t, testRunSummary{Total: 2, Passed: 2}, run.counts())
	assert.Contains(t, out.String(), "2 of 2 PASSED tests/test_a.py::test_b")
}

// The timeout ends the wait between polls of an update that is still running.
func TestWaitForTestUpdateTimeout(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req testserver.Request) any {
		return map[string]any{"update": map[string]any{"update_id": "u1", "state": "RUNNING"}}
	})
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req testserver.Request) any {
		return map[string]any{"events": []any{}}
	})

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx, stop := WithWaitTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	printer := &testProgressPrinter{out: &bytes.Buffer{}, shortID: func(id string) string { return id }}
	_, err = waitForTestUpdate(ctx, w, "p1", "u1", newTestRun(), printer)
	assert.ErrorIs(t, err, ErrWaitTimeout)
}

// A timeout that passes between reads fails the next read in the SDK rate limiter, with a bare
// context error; the wait still reports the timeout.
func TestWaitForTestUpdateTimeoutBeforeRead(t *testing.T) {
	server := testserver.New(t)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(ErrWaitTimeout)
	printer := &testProgressPrinter{out: &bytes.Buffer{}, shortID: func(id string) string { return id }}
	_, err = waitForTestUpdate(ctx, w, "p1", "u1", newTestRun(), printer)
	assert.ErrorIs(t, err, ErrWaitTimeout)
}

func TestWaitReadError(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	readErr := errors.New("403 forbidden")
	// A real error is kept even if ctx is canceled by now.
	cancel(ErrWaitTimeout)
	assert.Equal(t, readErr, waitReadError(ctx, readErr))

	// A context error gets the cause, and keeps the read's own message.
	canceled := fmt.Errorf("failed to fetch pipeline events: failed in rate limiter: %w", context.Canceled)
	err := waitReadError(ctx, canceled)
	assert.ErrorIs(t, err, ErrWaitTimeout)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Contains(t, err.Error(), "failed to fetch pipeline events")
}

// The timeout also interrupts a read in flight, so an update that ends after it is not reported.
func TestWaitForTestUpdateTimeoutInterruptsRead(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req testserver.Request) any {
		time.Sleep(180 * time.Millisecond)
		return map[string]any{"update": map[string]any{"update_id": "u1", "state": "COMPLETED"}}
	})
	server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req testserver.Request) any {
		return map[string]any{"events": []any{}}
	})

	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
	require.NoError(t, err)
	ctx, stop := WithWaitTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	printer := &testProgressPrinter{out: &bytes.Buffer{}, shortID: func(id string) string { return id }}
	state, err := waitForTestUpdate(ctx, w, "p1", "u1", newTestRun(), printer)
	require.Error(t, err)
	assert.Empty(t, state)
	assert.ErrorIs(t, context.Cause(ctx), ErrWaitTimeout)
}

func TestTestTargetResumeCommand(t *testing.T) {
	tests := []struct {
		name   string
		target testTarget
		flags  map[string]string
		want   string
	}{
		{
			name:   "names that need quoting",
			target: testTarget{key: "my_pipeline", pipelineID: "p1"},
			flags:  map[string]string{"target": "dev west", "profile": "CI West"},
			want:   "databricks pipelines test my_pipeline --target 'dev west' --profile 'CI West' --resume u1",
		},
		{
			name:   "bundle variables, which --resume needs to load the bundle again",
			target: testTarget{key: "my_pipeline", pipelineID: "p1"},
			flags:  map[string]string{"target": "dev", "var": "catalog=orders,schema=dev team"},
			want:   "databricks pipelines test my_pipeline --target dev --var 'catalog=orders' --var 'schema=dev team' --resume u1",
		},
		{
			name:   "pipeline ID with profile",
			target: testTarget{pipelineID: "p1"},
			flags:  map[string]string{"profile": "staging"},
			want:   "databricks pipelines test --pipeline-id p1 --profile staging --resume u1",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rootCmd := &cobra.Command{Use: "databricks"}
			rootCmd.PersistentFlags().StringP("profile", "p", "", "")
			rootCmd.PersistentFlags().StringP("target", "t", "", "")
			rootCmd.PersistentFlags().StringSlice("var", nil, "")
			pipelinesCmd := &cobra.Command{Use: "pipelines"}
			cmd := &cobra.Command{Use: "test"}
			rootCmd.AddCommand(pipelinesCmd)
			pipelinesCmd.AddCommand(cmd)
			for name, value := range tc.flags {
				require.NoError(t, cmd.Flag(name).Value.Set(value))
			}
			assert.Equal(t, tc.want, tc.target.resumeCommand(cmd, "u1"))
		})
	}
}

// Where the service cannot report test_only, as before pipeline testing is enabled, the update
// may be a test update, so the command reads its results instead of rejecting it.
func TestCheckTestUpdateWithoutTestOnly(t *testing.T) {
	const updateID = "11111111-1111-1111-1111-111111111111"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/2.0/pipelines/p1/updates/"+updateID {
			_, _ = w.Write([]byte(`{"update": {"state": "COMPLETED"}}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "token"})
	require.NoError(t, err)

	assert.NoError(t, checkTestUpdate(t.Context(), w, "p1", updateID))
}

func TestWithActiveUpdateHint(t *testing.T) {
	parent := &cobra.Command{Use: "pipelines"}
	cmd := &cobra.Command{Use: "test"}
	parent.AddCommand(cmd)
	conflict := &apierr.APIError{StatusCode: http.StatusConflict, ErrorCode: "RESOURCE_CONFLICT", Message: "An active update already exists."}

	err := withActiveUpdateHint(cmd, testTarget{key: "my_pipeline"}, conflict)
	assert.ErrorIs(t, err, conflict)
	assert.EqualError(t, err, "An active update already exists.\nWait for it to finish, run 'pipelines stop my_pipeline' to cancel it, or pass its update ID to --resume to read its results")

	// Other errors are returned as they are.
	other := &apierr.APIError{StatusCode: http.StatusBadRequest, Message: "bad request"}
	assert.Same(t, other, withActiveUpdateHint(cmd, testTarget{key: "my_pipeline"}, other))
}

func TestTestRunProblem(t *testing.T) {
	ev := newTestEvents(t)
	passed := newTestRun()
	passed.add(ev.testCase("t::a", "PASSED", ""))
	passed.add(ev.summary(1, 1, 0, 0, 0))
	assert.Empty(t, testRunProblem(passed, "", nil))
	assert.Empty(t, testRunProblem(passed, "", root.ErrAlreadyPrinted))
	assert.Equal(t, "update u1 is COMPLETED: result delivery failed", testRunProblem(passed, "", errors.New("update u1 is COMPLETED: result delivery failed")))

	empty := newTestRun()
	empty.add(ev.summary(0, 0, 0, 0, 0))
	assert.Equal(t, "No tests were collected from the pipeline's test sources.", testRunProblem(empty, "", root.ErrAlreadyPrinted))

	assert.Equal(t, "RUN INCOMPLETE: the update was canceled.\nupdate u1 is CANCELED",
		testRunProblem(newTestRun(), "the update was canceled", errors.New("update u1 is CANCELED")))
}

// On the fake clock the timeout counts the 1s pauses between polls.
func TestWaitForTestUpdateTimeoutCountsFakePauses(t *testing.T) {
	for _, tc := range []struct {
		timeout time.Duration
		polls   int
	}{
		{timeout: 3 * time.Second, polls: 3},         // the third pause uses the timeout exactly
		{timeout: 2500 * time.Millisecond, polls: 3}, // the third pause crosses it
		{timeout: 3500 * time.Millisecond, polls: 4}, // three pauses fit
	} {
		t.Run(tc.timeout.String(), func(t *testing.T) {
			server := testserver.New(t)
			polls := 0
			server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/updates/{update_id}", func(req testserver.Request) any {
				polls++
				return map[string]any{"update": map[string]any{"update_id": "u1", "state": "RUNNING"}}
			})
			server.Handle("GET", "/api/2.0/pipelines/{pipeline_id}/events", func(req testserver.Request) any {
				return map[string]any{"events": []any{}}
			})

			w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "token"})
			require.NoError(t, err)
			ctx, stop := WithWaitTimeout(env.Set(t.Context(), retry.FakeClockVariable, "1"), tc.timeout)
			defer stop()
			printer := &testProgressPrinter{out: &bytes.Buffer{}, shortID: func(id string) string { return id }}
			_, err = waitForTestUpdate(ctx, w, "p1", "u1", newTestRun(), printer)
			assert.ErrorIs(t, err, ErrWaitTimeout)
			assert.Equal(t, tc.polls, polls)
		})
	}
}

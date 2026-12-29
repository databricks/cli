package aircmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifyLogError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error // errBricklensFeatureDisabled, the input error, or nil
	}{
		{
			name: "feature disabled falls back",
			err:  &apierr.APIError{ErrorCode: "FEATURE_DISABLED", StatusCode: http.StatusForbidden},
			want: errBricklensFeatureDisabled,
		},
		{
			name: "endpoint not found falls back",
			err:  &apierr.APIError{ErrorCode: "ENDPOINT_NOT_FOUND", StatusCode: http.StatusNotFound},
			want: errBricklensFeatureDisabled,
		},
		{
			name: "bare 404 falls back",
			err:  &apierr.APIError{ErrorCode: "SOMETHING", StatusCode: http.StatusNotFound},
			want: errBricklensFeatureDisabled,
		},
		{
			name: "genuine resource-does-not-exist surfaces",
			err:  apierr.ErrResourceDoesNotExist,
			want: apierr.ErrResourceDoesNotExist,
		},
		{
			name: "transient 500 is retried",
			err:  &apierr.APIError{ErrorCode: "INTERNAL", StatusCode: http.StatusInternalServerError},
			want: nil,
		},
		{
			name: "plain error is retried",
			err:  errors.New("connection reset"),
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyLogError(tt.err)
			switch {
			case errors.Is(tt.want, errBricklensFeatureDisabled):
				assert.ErrorIs(t, got, errBricklensFeatureDisabled)
			case tt.want == nil:
				assert.NoError(t, got)
			default:
				assert.ErrorIs(t, got, tt.want)
			}
		})
	}
}

func TestProjectRunStatus(t *testing.T) {
	run := &jobs.Run{
		StartTime: 1000,
		EndTime:   2000,
		State: &jobs.RunState{
			LifeCycleState: jobs.RunLifeCycleStateTerminated,
			ResultState:    jobs.RunResultStateSuccess,
			StateMessage:   "done",
		},
		Tasks: []jobs.RunTask{
			{AttemptNumber: 0, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateQueued}},
			{AttemptNumber: 2, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateWaitingForRetry}},
			{AttemptNumber: 1},
		},
	}

	s := projectRunStatus(run)
	assert.Equal(t, "TERMINATED", s.lifeCycleState)
	assert.Equal(t, "SUCCESS", s.resultState)
	assert.Equal(t, "done", s.stateMessage)
	assert.Equal(t, "WAITING_FOR_RETRY", s.latestTaskLifeCycleState)
	assert.Equal(t, int64(1000), s.startTimeMs)
	assert.Equal(t, int64(2000), s.endTimeMs)
	assert.Equal(t, 2, s.latestAttempt)
	assert.True(t, s.terminal())
	assert.True(t, s.succeeded())
	assert.Equal(t, "SUCCESS", s.displayState())
}

func TestRetryTrackerDeduplicatesWaitingAndAttemptIncrease(t *testing.T) {
	tracker := newRetryTracker(logRunStatus{latestAttempt: 0})

	retry, ok := tracker.observe(logRunStatus{
		latestAttempt:            0,
		latestTaskLifeCycleState: string(jobs.RunLifeCycleStateWaitingForRetry),
	})
	assert.True(t, ok)
	assert.Equal(t, 1, retry)

	_, ok = tracker.observe(logRunStatus{
		latestAttempt:            1,
		latestTaskLifeCycleState: string(jobs.RunLifeCycleStateWaitingForRetry),
	})
	assert.False(t, ok)
}

func TestRetryTrackerDetectsAttemptCreatedInWaitingState(t *testing.T) {
	tracker := newRetryTracker(logRunStatus{latestAttempt: 0})
	waiting := logRunStatus{
		latestAttempt:            1,
		latestTaskLifeCycleState: string(jobs.RunLifeCycleStateWaitingForRetry),
	}

	retry, ok := tracker.observe(waiting)
	assert.True(t, ok)
	assert.Equal(t, 1, retry)

	_, ok = tracker.observe(waiting)
	assert.False(t, ok)
}

func TestRetryTrackerDetectsMissedWaitingState(t *testing.T) {
	tracker := newRetryTracker(logRunStatus{latestAttempt: 0})

	retry, ok := tracker.observe(logRunStatus{latestAttempt: 1})
	assert.True(t, ok)
	assert.Equal(t, 1, retry)
}

func TestReportRetryText(t *testing.T) {
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &stdout, &stderr, "", ""))
	maxRetries := 3
	req := logRequest{retryTracker: newRetryTracker(logRunStatus{latestAttempt: 0}), maxRetries: &maxRetries}
	stopped := false

	req.reportRetry(ctx, &stdout, logRunStatus{
		latestAttempt:            0,
		latestTaskLifeCycleState: string(jobs.RunLifeCycleStateWaitingForRetry),
	}, func() { stopped = true })

	assert.True(t, stopped)
	assert.Empty(t, stdout.String())
	assert.Equal(t, "\nRetrying (1 of 3)...\n\n", stderr.String())
}

func TestLogRunStatusTerminal(t *testing.T) {
	tests := []struct {
		name         string
		lifeCycle    string
		resultState  string
		wantTerminal bool
	}{
		{"running", "RUNNING", "", false},
		{"pending", "PENDING", "", false},
		{"terminated lifecycle", "TERMINATED", "", true},
		{"internal error lifecycle", "INTERNAL_ERROR", "", true},
		{"failed result", "TERMINATING", "FAILED", true},
		{"timed out result", "RUNNING", "TIMEDOUT", true},
		{"canceled result", "RUNNING", "CANCELED", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := logRunStatus{lifeCycleState: tt.lifeCycle, resultState: tt.resultState}
			assert.Equal(t, tt.wantTerminal, s.terminal())
		})
	}
}

func TestLogRequestFromSeconds(t *testing.T) {
	now := time.Unix(10_000, 0)

	// --minutes narrows the window to now - N*60.
	req := logRequest{windowMinutes: 5}
	assert.Equal(t, int64(10_000-300), req.fromSeconds(logRunStatus{startTimeMs: 1_000_000}, now))

	// No window: from the run's start second.
	req = logRequest{}
	assert.Equal(t, int64(1000), req.fromSeconds(logRunStatus{startTimeMs: 1_000_000}, now))

	// No window, run not started: everything stored (0).
	assert.Equal(t, int64(0), req.fromSeconds(logRunStatus{}, now))
}

func TestLogRequestToSeconds(t *testing.T) {
	req := logRequest{}

	// Active run: 0 lets the endpoint default to now.
	assert.Equal(t, int64(0), req.toSeconds(logRunStatus{lifeCycleState: "RUNNING"}))

	// Terminal run: ceil of the end millisecond so the final partial second is kept.
	terminal := logRunStatus{lifeCycleState: "TERMINATED", resultState: "SUCCESS", endTimeMs: 2001}
	assert.Equal(t, int64(3), req.toSeconds(terminal))
}

func TestLogRequestTailTarget(t *testing.T) {
	// Negative (unset) uses the default cap; explicit values are literal.
	assert.Equal(t, defaultCompletedRunTailLines, logRequest{tailLines: -1}.tailTarget())
	assert.Equal(t, 42, logRequest{tailLines: 42}.tailTarget())
	assert.Equal(t, 0, logRequest{tailLines: 0}.tailTarget())
}

func TestDrainPagesDedupAndOrdering(t *testing.T) {
	// Two pages: page 1 has two ascending records; page 2 repeats the last record
	// of page 1 (boundary re-query — must dedup), a late record, and a newer one.
	var page int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_token") == "" {
			page = 1
			_, _ = w.Write([]byte(`{"log_records": [
				{"time_unix_nano": 1000, "body": "a", "node_index": 0},
				{"time_unix_nano": 2000, "body": "b", "node_index": 0}
			], "next_page_token": "p2"}`))
			return
		}
		page = 2
		_, _ = w.Write([]byte(`{"log_records": [
			{"time_unix_nano": 2000, "body": "b", "node_index": 0},
			{"time_unix_nano": 1500, "body": "stale", "node_index": 0},
			{"time_unix_nano": 3000, "body": "c", "node_index": 0}
		]}`))
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	w := newTestWorkspaceClient(t, srv.URL)
	apiClient, err := client.New(w.Config)
	require.NoError(t, err)
	st := &bricklensStreamer{
		ctx:       t.Context(),
		w:         w,
		apiClient: apiClient,
		out:       &buf,
		req:       logRequest{runID: 1, node: 0, attempt: -1},
		seen:      newSeenSet(seenRecordsCap),
	}
	_, err = st.drainPages(0, false)
	require.NoError(t, err)
	require.Equal(t, 2, page)

	// "b" prints once while the late record remains visible.
	assert.Equal(t, "a\nb\nstale\nc\n", buf.String())
	assert.Equal(t, int64(3000), st.lastNano)
}

func TestDrainPagesEmitsLateRecordsWithinLookback(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/logs") {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		requests++
		if requests == 1 {
			assert.Equal(t, "10", r.URL.Query().Get("from"))
			_, _ = w.Write([]byte(`{"log_records":[
				{"record_id":"first","time_unix_nano":50000000000,"body":"same"},
				{"record_id":"second","time_unix_nano":50000000000,"body":"same"},
				{"record_id":"untimed","body":"untimed"}
			]}`))
			return
		}
		assert.Equal(t, "20", r.URL.Query().Get("from"))
		_, _ = w.Write([]byte(`{"log_records":[
			{"record_id":"late","time_unix_nano":30000000000,"body":"late"},
			{"record_id":"first","time_unix_nano":51000000000,"body":"same"},
			{"record_id":"second","time_unix_nano":51000000000,"body":"same"},
			{"record_id":"untimed","body":"untimed"}
		]}`))
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	w := newTestWorkspaceClient(t, srv.URL)
	apiClient, err := client.New(w.Config)
	require.NoError(t, err)
	st := &bricklensStreamer{
		ctx:            t.Context(),
		w:              w,
		apiClient:      apiClient,
		out:            &buf,
		req:            logRequest{runID: 1, node: 0, attempt: -1},
		fromSec:        10,
		streamStartSec: 10,
		seen:           newSeenSet(seenRecordsCap),
	}

	_, err = st.drainPages(0, false)
	require.NoError(t, err)
	_, err = st.drainPages(0, false)
	require.NoError(t, err)
	assert.Equal(t, "same\nsame\nuntimed\nlate\n", buf.String()) //nolint:dupword
}

func TestStreamBricklensWaitsForLateTerminalRecords(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	var logRequests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			logRequests++
			switch logRequests {
			case 1:
				assert.Equal(t, "2", r.URL.Query().Get("page_size"))
				assert.Equal(t, "false", r.URL.Query().Get("ascending"))
				_, _ = w.Write([]byte(`{"log_records":[
					{"record_id":"third","time_unix_nano":50000000000,"body":"third"},
					{"record_id":"second","time_unix_nano":40000000000,"body":"second"}
				]}`))
			case 2:
				_, _ = w.Write([]byte(`{"log_records":[
					{"record_id":"first","time_unix_nano":30000000000,"body":"first"},
					{"record_id":"second","time_unix_nano":40000000000,"body":"second"},
					{"record_id":"third","time_unix_nano":50000000000,"body":"third"},
					{"record_id":"fourth","time_unix_nano":60000000000,"body":"fourth"}
				]}`))
			case 3:
				_, _ = w.Write([]byte(`{"log_records":[
					{"record_id":"late","time_unix_nano":30000000000,"body":"late"},
					{"record_id":"second","time_unix_nano":40000000000,"body":"second"},
					{"record_id":"third","time_unix_nano":50000000000,"body":"third"}
				]}`))
			default:
				_, _ = w.Write([]byte(`{"log_records":[]}`))
			}
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	ok, err := streamBricklensLogs(t.Context(), newTestWorkspaceClient(t, srv.URL), &buf,
		logRequest{runID: 1, node: 0, attempt: -1, tailLines: 2, boundInitialLogs: true, jsonOutput: true},
		logRunStatus{lifeCycleState: "RUNNING", startTimeMs: 10_000})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, bricklensTerminalEmptyPolls+3, logRequests)
	assert.Contains(t, buf.String(), `"line":"second"`)
	assert.Contains(t, buf.String(), `"line":"third"`)
	assert.Contains(t, buf.String(), `"line":"late"`)
	assert.Contains(t, buf.String(), `"line":"fourth"`)
	assert.NotContains(t, buf.String(), `"line":"first"`)
}

// summaryRecords is a log page whose last lines are the entry script's
// execution summary.
const summaryRecords = `{"log_records":[
	{"record_id":"user","time_unix_nano":20000000000,"body":"training done"},
	{"record_id":"time","time_unix_nano":21000000000,"body":"Time in container: 9.0s"},
	{"record_id":"result","time_unix_nano":21000000001,"body":"Completed at Thu Nov 19 06:43:15 UTC 2026"},
	{"record_id":"rule","time_unix_nano":21000000002,"body":"================================"}
]}`

// summaryStreamServer serves runs/get from runJSON(n) for the n-th call
// (1-based) and the n-th log request from logPages, repeating the last page;
// *logRequests counts log requests.
func summaryStreamServer(t *testing.T, runJSON func(call int) string, logPages []string, logRequests *int) *httptest.Server {
	t.Helper()
	runCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			*logRequests++
			_, _ = w.Write([]byte(logPages[min(*logRequests, len(logPages))-1]))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			runCalls++
			_, _ = w.Write([]byte(runJSON(runCalls)))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// terminalAfter returns runs/get bodies that stay RUNNING for the first
// runningCalls calls and are TERMINATED with SUCCESS afterwards.
func terminalAfter(runningCalls int) func(int) string {
	return func(call int) string {
		if call <= runningCalls {
			return `{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":2,"attempt_number":0}]}`
		}
		return `{"run_id":1,"start_time":10000,"end_time":30000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0}]}`
	}
}

func streamSummaryTest(t *testing.T, srv *httptest.Server) (bool, string) {
	t.Helper()
	return streamSummaryTestWithFloor(t, srv, 0)
}

// streamSummaryTestWithFloor runs the stream with a 1 ms poll interval and
// the given summary settle floor.
func streamSummaryTestWithFloor(t *testing.T, srv *httptest.Server, floor time.Duration) (bool, string) {
	t.Helper()
	ok, out, _ := streamSummaryTestWithDebugLog(t, srv, floor)
	return ok, out
}

// streamSummaryTestWithDebugLog also returns what the stream logged at debug
// level.
func streamSummaryTestWithDebugLog(t *testing.T, srv *httptest.Server, floor time.Duration) (bool, string, string) {
	t.Helper()
	originalInterval, originalFloor := bricklensPollInterval, bricklensSummarySettleFloor
	bricklensPollInterval, bricklensSummarySettleFloor = time.Millisecond, floor
	t.Cleanup(func() { bricklensPollInterval, bricklensSummarySettleFloor = originalInterval, originalFloor })

	var stdout, stderr, debugLog bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
	ctx = log.NewContext(ctx, slog.New(slog.NewTextHandler(&debugLog, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ok, err := streamBricklensLogs(ctx, newTestWorkspaceClient(t, srv.URL), &stdout,
		logRequest{runID: 1, node: 0, attempt: -1, tailLines: -1},
		logRunStatus{lifeCycleState: "RUNNING", startTimeMs: 10_000})
	require.NoError(t, err)
	return ok, stdout.String(), debugLog.String()
}

func TestStreamBricklensExitsOnFirstTerminalPollAfterSettledSummary(t *testing.T) {
	var logRequests int
	// The summary arrives on the first poll and bricklensTerminalEmptyPolls
	// RUNNING polls return nothing new before the run turns terminal.
	srv := summaryStreamServer(t, terminalAfter(bricklensTerminalEmptyPolls), []string{summaryRecords}, &logRequests)

	ok, out, debugLog := streamSummaryTestWithDebugLog(t, srv, 0)

	assert.True(t, ok)
	assert.Equal(t, "training done\nTime in container: 9.0s\nCompleted at Thu Nov 19 06:43:15 UTC 2026\n================================\n", out)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+1, logRequests)
	assert.Contains(t, debugLog, "stream for run 1 complete at terminal poll 1: settled execution summary")
}

func TestStreamBricklensTakesOutcomeFromJobsWhenSummarySaysCompleted(t *testing.T) {
	var logRequests int
	// Same timing as the settled-summary case, and the summary says
	// "Completed at", but Jobs reports the run FAILED: the early exit must
	// report the Jobs result, not the summary's.
	runJSON := func(call int) string {
		if call <= bricklensTerminalEmptyPolls {
			return `{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":2,"attempt_number":0}]}`
		}
		return `{"run_id":1,"start_time":10000,"end_time":30000,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"},"tasks":[{"run_id":2,"attempt_number":0}]}`
	}
	srv := summaryStreamServer(t, runJSON, []string{summaryRecords}, &logRequests)

	ok, out := streamSummaryTest(t, srv)

	assert.False(t, ok)
	assert.Contains(t, out, "Completed at Thu Nov 19 06:43:15 UTC 2026")
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+1, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenSummaryIsYoungerThanTheFloor(t *testing.T) {
	var logRequests int
	// Same stream as the settled-summary case, but the terminal poll comes
	// sooner after the summary than the floor allows.
	srv := summaryStreamServer(t, terminalAfter(bricklensTerminalEmptyPolls), []string{summaryRecords}, &logRequests)

	ok, _ := streamSummaryTestWithFloor(t, srv, time.Hour)

	assert.True(t, ok)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+bricklensTerminalEmptyPolls, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenFirstTerminalPollIsYoungerThanTheFloor(t *testing.T) {
	var logRequests int
	srv := summaryStreamServer(t, terminalAfter(bricklensTerminalEmptyPolls), []string{summaryRecords}, &logRequests)
	// Each log request advances the clock by 1.4 s: the summary is printed at
	// 1.4 s and the first terminal poll (the fifth) starts at 5.6 s, 4.2 s after
	// it. The next terminal poll is past the 5 s floor, but only the first one
	// may apply the rule, so the stream waits for the terminal empty polls.
	base := time.Now()
	originalNow := bricklensNow
	bricklensNow = func() time.Time { return base.Add(time.Duration(logRequests) * 1400 * time.Millisecond) }
	t.Cleanup(func() { bricklensNow = originalNow })

	ok, _ := streamSummaryTestWithFloor(t, srv, 5*time.Second)

	assert.True(t, ok)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+bricklensTerminalEmptyPolls, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenRunEndsRightAfterSummary(t *testing.T) {
	var logRequests int
	srv := summaryStreamServer(t, terminalAfter(0), []string{summaryRecords}, &logRequests)

	ok, _, debugLog := streamSummaryTestWithDebugLog(t, srv, 0)

	assert.True(t, ok)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls, logRequests)
	assert.Contains(t, debugLog, "stream for run 1 complete at terminal poll 3: 3 empty terminal polls")
}

func TestStreamBricklensKeepsTerminalPollsWhenQuietPollsPrecedeSummary(t *testing.T) {
	var logRequests int
	// Three empty polls come before the summary, and only one after it before
	// the run turns terminal. The polls before the summary must not count
	// toward the quiet polls after it.
	empty := `{"log_records":[]}`
	pages := []string{
		`{"log_records":[{"record_id":"start","time_unix_nano":15000000000,"body":"starting"}]}`,
		empty, empty, empty,
		summaryRecords,
	}
	srv := summaryStreamServer(t, terminalAfter(len(pages)-1), pages, &logRequests)

	ok, _ := streamSummaryTest(t, srv)

	assert.True(t, ok)
	assert.Equal(t, len(pages)+bricklensTerminalEmptyPolls, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenOutputFollowsSummary(t *testing.T) {
	var logRequests int
	afterSummary := `{"log_records":[{"record_id":"bg","time_unix_nano":22000000000,"body":"background process line"}]}`
	runningPolls := bricklensTerminalEmptyPolls + 1
	srv := summaryStreamServer(t, terminalAfter(runningPolls), []string{summaryRecords, afterSummary}, &logRequests)

	ok, out := streamSummaryTest(t, srv)

	assert.True(t, ok)
	assert.Contains(t, out, "background process line")
	assert.Equal(t, 1+runningPolls+bricklensTerminalEmptyPolls, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenSummaryIsFromEarlierAttempt(t *testing.T) {
	var logRequests int
	// Attempt 0 prints its summary; attempt 1 starts and the run turns terminal
	// without attempt 1 having printed anything.
	runJSON := func(call int) string {
		if call <= bricklensTerminalEmptyPolls {
			return `{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":2,"attempt_number":0},{"run_id":3,"attempt_number":1}]}`
		}
		return `{"run_id":1,"start_time":10000,"end_time":30000,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"},"tasks":[{"run_id":2,"attempt_number":0},{"run_id":3,"attempt_number":1}]}`
	}
	srv := summaryStreamServer(t, runJSON, []string{summaryRecords, `{"log_records":[]}`}, &logRequests)

	ok, _ := streamSummaryTest(t, srv)

	assert.False(t, ok)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+bricklensTerminalEmptyPolls, logRequests)
}

// requeuedRun returns runs/get bodies that list attempt 0 as attempt0 and a
// RUNNING attempt 1 from the first call, and turn TERMINATED with SUCCESS
// after runningCalls calls.
func requeuedRun(attempt0 string, runningCalls int) func(int) string {
	return func(call int) string {
		state := `{"life_cycle_state":"RUNNING"}`
		attempt1 := `{"life_cycle_state":"RUNNING"}`
		if call > runningCalls {
			state = `{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}`
			attempt1 = state
		}
		return `{"run_id":1,"start_time":10000,"state":` + state + `,"tasks":[` +
			`{"run_id":2,"attempt_number":0,"state":` + attempt0 + `},` +
			`{"run_id":3,"attempt_number":1,"state":` + attempt1 + `}]}`
	}
}

// requeuedStreamPages is a stream where attempt 0's summary first becomes
// readable on the poll that also first lists attempt 1, and attempt 1 prints
// nothing readable before the run ends.
var requeuedStreamPages = []string{
	`{"log_records":[{"record_id":"start","time_unix_nano":15000000000,"body":"starting"}]}`,
	summaryRecords,
}

func TestStreamBricklensKeepsTerminalPollsWhenEarlierAttemptSummaryArrivesWithRetry(t *testing.T) {
	var logRequests int
	srv := summaryStreamServer(t,
		requeuedRun(`{"life_cycle_state":"TERMINATED","result_state":"FAILED"}`, bricklensTerminalEmptyPolls),
		requeuedStreamPages, &logRequests)

	ok, out := streamSummaryTest(t, srv)

	assert.True(t, ok)
	assert.Contains(t, out, "Completed at")
	// Summary on poll 2, two quiet RUNNING polls, then three terminal polls.
	assert.Equal(t, 2+(bricklensTerminalEmptyPolls-1)+bricklensTerminalEmptyPolls, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenEarlierAttemptSummaryArrivesWithPreemption(t *testing.T) {
	var logRequests int
	// A preempted attempt is requeued as a new attempt and also prints its
	// summary on SIGTERM.
	srv := summaryStreamServer(t,
		requeuedRun(`{"life_cycle_state":"TERMINATED","result_state":"PREEMPTED"}`, bricklensTerminalEmptyPolls),
		requeuedStreamPages, &logRequests)

	ok, out := streamSummaryTest(t, srv)

	assert.True(t, ok)
	assert.Contains(t, out, "Completed at")
	assert.Equal(t, 2+(bricklensTerminalEmptyPolls-1)+bricklensTerminalEmptyPolls, logRequests)
}

func TestStreamBricklensKeepsTerminalPollsWhenEarlierAttemptSummaryArrivesAfterRetry(t *testing.T) {
	var logRequests int
	// Attempt 1 is first listed on poll 2, and attempt 0's summary is indexed
	// late and first emitted on poll 3. Three quiet RUNNING polls follow, so
	// the summary looks settled at the first terminal poll, but it is not
	// attempt 1's.
	pages := []string{
		`{"log_records":[{"record_id":"start","time_unix_nano":15000000000,"body":"starting"}]}`,
		`{"log_records":[]}`,
		summaryRecords,
	}
	runningPolls := len(pages) + bricklensTerminalEmptyPolls
	srv := summaryStreamServer(t,
		requeuedRun(`{"life_cycle_state":"TERMINATED","result_state":"FAILED"}`, runningPolls-1),
		pages, &logRequests)

	ok, out := streamSummaryTest(t, srv)

	assert.True(t, ok)
	assert.Contains(t, out, "Completed at")
	assert.Equal(t, runningPolls+bricklensTerminalEmptyPolls, logRequests)
}

// waitingLineStream is what one stream wrote: stdout, stderr, both in the
// order written, the debug log, and the log request count at each write of
// the waiting line (the poll that printed it).
type waitingLineStream struct {
	ok        bool
	stdout    string
	stderr    string
	combined  string
	debugLog  string
	linePolls []int
}

// pollRecorder notes the log request count each time the waiting line is
// written.
type pollRecorder struct {
	logRequests *int
	polls       []int
}

func (r *pollRecorder) Write(p []byte) (int, error) {
	if r.logRequests != nil && bytes.Contains(p, []byte(waitingForFinalStatus)) {
		r.polls = append(r.polls, *r.logRequests)
	}
	return len(p), nil
}

// streamWaitingLineTest follows run 1 with a 1 ms poll interval and no
// summary settle floor, writing stdout and stderr to separate buffers.
func streamWaitingLineTest(t *testing.T, srv *httptest.Server, jsonOutput bool) waitingLineStream {
	t.Helper()
	return streamWaitingLineTestWith(t, srv, logRequest{jsonOutput: jsonOutput}, nil)
}

// streamWaitingLineTestWith is streamWaitingLineTest with the caller's
// request fields (run, node, attempt and tail are set here) and, when
// logRequests is set, the poll of each waiting line.
func streamWaitingLineTestWith(t *testing.T, srv *httptest.Server, req logRequest, logRequests *int) waitingLineStream {
	t.Helper()
	originalInterval, originalFloor := bricklensPollInterval, bricklensSummarySettleFloor
	bricklensPollInterval, bricklensSummarySettleFloor = time.Millisecond, 0
	t.Cleanup(func() { bricklensPollInterval, bricklensSummarySettleFloor = originalInterval, originalFloor })

	var stdout, stderr, combined, debugLog bytes.Buffer
	polls := &pollRecorder{logRequests: logRequests}
	outW, errW := io.MultiWriter(&stdout, &combined), io.MultiWriter(&stderr, &combined, polls)
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, outW, errW, cmdio.TestOptions{}))
	ctx = log.NewContext(ctx, slog.New(slog.NewTextHandler(&debugLog, &slog.HandlerOptions{Level: slog.LevelDebug})))
	req.runID, req.node, req.attempt, req.tailLines = 1, 0, -1, -1
	ok, err := streamBricklensLogs(ctx, newTestWorkspaceClient(t, srv.URL), outW, req,
		logRunStatus{lifeCycleState: "RUNNING", startTimeMs: 10_000})
	require.NoError(t, err)
	return waitingLineStream{ok: ok, stdout: stdout.String(), stderr: stderr.String(), combined: combined.String(), debugLog: debugLog.String(), linePolls: polls.polls}
}

const emptyLogPage = `{"log_records":[]}`

// attempt1SummaryRecords is attempt 1's execution summary, written after
// attempt 0's task ended at 25 s.
const attempt1SummaryRecords = `{"log_records":[
	{"record_id":"a1-user","time_unix_nano":40000000000,"body":"training done again"},
	{"record_id":"a1-time","time_unix_nano":41000000000,"body":"Time in container: 9.0s"},
	{"record_id":"a1-result","time_unix_nano":41000000001,"body":"Completed at Thu Nov 19 06:45:15 UTC 2026"},
	{"record_id":"a1-rule","time_unix_nano":41000000002,"body":"================================"}
]}`

func TestStreamBricklensPrintsWaitingLineOnceAfterSummary(t *testing.T) {
	// The summary arrives on poll 1; poll n reads runs/get call n-1, so the
	// first quietRunningPolls quiet polls are RUNNING and the next is terminal.
	tests := []struct {
		name              string
		quietRunningPolls int
		wantLine          bool
	}{
		{
			name:              "one quiet poll",
			quietRunningPolls: 1,
		},
		{
			name:              "two quiet polls",
			quietRunningPolls: 2,
		},
		{
			name:              "three quiet polls",
			quietRunningPolls: bricklensTerminalEmptyPolls,
			wantLine:          true,
		},
		{
			name:              "more quiet polls add nothing",
			quietRunningPolls: 6,
			wantLine:          true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logRequests int
			srv := summaryStreamServer(t, terminalAfter(tt.quietRunningPolls), []string{summaryRecords, emptyLogPage}, &logRequests)

			got := streamWaitingLineTestWith(t, srv, logRequest{}, &logRequests)

			assert.True(t, got.ok)
			assert.Contains(t, got.stdout, "================================")
			if !tt.wantLine {
				assert.Empty(t, got.stderr)
				return
			}
			assert.Equal(t, waitingForFinalStatus+"\n", got.stderr)
			assert.Equal(t, []int{1 + bricklensTerminalEmptyPolls}, got.linePolls, "printed at the third quiet poll")
			assert.True(t, strings.HasSuffix(got.combined, "================================\n"+waitingForFinalStatus+"\n"),
				"the line follows the summary's closing rule: %q", got.combined)
			assert.NotContains(t, got.stderr, "succeeded")
		})
	}
}

func TestStreamBricklensPrintsWaitingLineOncePerAttemptAcrossRetry(t *testing.T) {
	var logRequests int
	// Poll n reads runs/get call n-1 (the first poll uses the status passed in)
	// and log page n.
	attempt0Running := `{"run_id":2,"attempt_number":0,"state":{"life_cycle_state":"RUNNING"}}`
	attempt0Waiting := `{"run_id":2,"attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"WAITING_FOR_RETRY"}}`
	attempt0Failed := `{"run_id":2,"attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"}}`
	attempt1 := `{"run_id":3,"attempt_number":1,"state":{"life_cycle_state":"RUNNING"}}`
	runJSON := func(call int) string {
		running := `{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[`
		switch {
		case call <= 3:
			return running + attempt0Running + `]}`
		case call == 4:
			return running + attempt0Waiting + `]}`
		case call <= 11:
			return running + attempt0Failed + `,` + attempt1 + `]}`
		default:
			return `{"run_id":1,"start_time":10000,"end_time":50000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[` +
				attempt0Failed + `,{"run_id":3,"attempt_number":1,"end_time":50000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}}]}`
		}
	}
	pages := []string{
		summaryRecords, // poll 1: attempt 0's summary
		emptyLogPage,   // polls 2-3: quiet, attempt 0 running
		emptyLogPage,
		emptyLogPage, // poll 4: third quiet poll, attempt 0 running: line for attempt 0
		emptyLogPage, // poll 5: attempt 0 waiting for retry
		emptyLogPage, // polls 6-7: attempt 1 listed, no records
		emptyLogPage,
		attempt1SummaryRecords, // poll 8: attempt 1's summary
		emptyLogPage,           // polls 9-11: quiet: line for attempt 1 at poll 11
	}
	srv := summaryStreamServer(t, runJSON, pages, &logRequests)

	got := streamWaitingLineTestWith(t, srv, logRequest{}, &logRequests)

	assert.True(t, got.ok)
	assert.Equal(t, 2, strings.Count(got.stderr, waitingForFinalStatus), got.stderr)
	assert.Equal(t, []int{4, 11}, got.linePolls)
	first := strings.Index(got.combined, waitingForFinalStatus)
	second := strings.LastIndex(got.combined, waitingForFinalStatus)
	attempt1Output := strings.Index(got.combined, "training done again")
	require.NotEqual(t, -1, attempt1Output)
	assert.Less(t, first, attempt1Output, "attempt 0's line comes before attempt 1's output")
	assert.Greater(t, second, strings.LastIndex(got.combined, "================================"), "attempt 1's line follows its summary")
}

// failureSummaryRecords is attempt 0's execution summary for a failed script.
const failureSummaryRecords = `{"log_records":[
	{"record_id":"user","time_unix_nano":20000000000,"body":"training failed"},
	{"record_id":"time","time_unix_nano":21000000000,"body":"Time in container: 9.0s"},
	{"record_id":"result","time_unix_nano":21000000001,"body":"ERROR: Script failed with exit code 3 after 9s"},
	{"record_id":"rule","time_unix_nano":21000000002,"body":"================================"}
]}`

func TestStreamBricklensWaitingLineAfterFailureSummary(t *testing.T) {
	// Attempt 0's failure summary arrives on poll 1, then its task still shows
	// RUNNING for four quiet polls before the run turns terminal. While Jobs may
	// retry the attempt, the next thing is a new attempt, not the final status.
	tests := []struct {
		name       string
		maxRetries *int
		wantLine   bool
	}{
		{
			name: "max_retries unknown",
		},
		{
			name:       "retries left",
			maxRetries: new(1),
		},
		{
			name:       "no retries left",
			maxRetries: new(0),
			wantLine:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logRequests int
			srv := summaryStreamServer(t, terminalAfter(4), []string{failureSummaryRecords, emptyLogPage}, &logRequests)

			got := streamWaitingLineTestWith(t, srv, logRequest{maxRetries: tt.maxRetries}, &logRequests)

			assert.Contains(t, got.stdout, "ERROR: Script failed with exit code 3")
			if !tt.wantLine {
				assert.Empty(t, got.stderr)
				return
			}
			assert.Equal(t, waitingForFinalStatus+"\n", got.stderr)
			assert.Equal(t, []int{1 + bricklensTerminalEmptyPolls}, got.linePolls)
		})
	}
}

// reversedLogPage returns page's records newest first, as the tail request
// returns them.
func reversedLogPage(t *testing.T, page string) string {
	t.Helper()
	var resp struct {
		LogRecords []json.RawMessage `json:"log_records"`
	}
	require.NoError(t, json.Unmarshal([]byte(page), &resp))
	slices.Reverse(resp.LogRecords)
	out, err := json.Marshal(resp)
	require.NoError(t, err)
	return string(out)
}

func TestStreamBricklensWaitingLineAfterSummaryInAttachTail(t *testing.T) {
	// Attaching to a running attempt (air logs --follow) prints the initial
	// tail first. When that tail ends in the attempt's summary, the summary
	// counts as if a poll had emitted it. Log request 1 is the tail and 2 the
	// baseline page; polls 2-4 are quiet and RUNNING, and the run turns
	// terminal after that. max_retries is unknown, as for air logs --follow.
	tests := []struct {
		name     string
		summary  string
		wantLine bool
	}{
		{
			name:     "success summary",
			summary:  summaryRecords,
			wantLine: true,
		},
		{
			name:    "failure summary that may be retried",
			summary: failureSummaryRecords,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logRequests int
			srv := summaryStreamServer(t, terminalAfter(4), []string{reversedLogPage(t, tt.summary), emptyLogPage}, &logRequests)

			got := streamWaitingLineTestWith(t, srv, logRequest{boundInitialLogs: true}, &logRequests)

			assert.True(t, got.ok)
			assert.True(t, strings.HasSuffix(got.stdout, "================================\n"), "the tail ends in the summary: %q", got.stdout)
			if !tt.wantLine {
				assert.Empty(t, got.stderr)
				return
			}
			assert.Equal(t, waitingForFinalStatus+"\n", got.stderr)
			assert.Equal(t, []int{2 + bricklensTerminalEmptyPolls}, got.linePolls, "printed at the third quiet poll after the tail")
		})
	}
}

func TestStreamBricklensPrintsNoWaitingLineWhileWaitingForRetry(t *testing.T) {
	var logRequests int
	// Poll n reads runs/get call n-1. Attempt 0's task is WAITING_FOR_RETRY
	// for four quiet polls after its summary, then attempt 1 runs.
	attempt0Waiting := `{"run_id":2,"attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"WAITING_FOR_RETRY"}}`
	attempt0Failed := `{"run_id":2,"attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"}}`
	attempt1 := `{"run_id":3,"attempt_number":1,"state":{"life_cycle_state":"RUNNING"}}`
	runJSON := func(call int) string {
		running := `{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[`
		switch {
		case call <= 4:
			return running + attempt0Waiting + `]}`
		case call <= 11:
			return running + attempt0Failed + `,` + attempt1 + `]}`
		default:
			return `{"run_id":1,"start_time":10000,"end_time":50000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[` +
				attempt0Failed + `,{"run_id":3,"attempt_number":1,"end_time":50000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}}]}`
		}
	}
	pages := []string{
		summaryRecords, // poll 1: attempt 0's summary
		emptyLogPage,   // polls 2-5: quiet, attempt 0 waiting for retry: no line
		emptyLogPage,
		emptyLogPage,
		emptyLogPage,
		emptyLogPage, // polls 6-7: attempt 1 listed, no records
		emptyLogPage,
		attempt1SummaryRecords, // poll 8: attempt 1's summary
		emptyLogPage,           // polls 9-11: quiet: line for attempt 1 at poll 11
	}
	srv := summaryStreamServer(t, runJSON, pages, &logRequests)

	got := streamWaitingLineTestWith(t, srv, logRequest{}, &logRequests)

	assert.True(t, got.ok)
	assert.Equal(t, waitingForFinalStatus+"\n", got.stderr)
	assert.Equal(t, []int{11}, got.linePolls)
	assert.Greater(t, strings.Index(got.combined, waitingForFinalStatus), strings.Index(got.combined, "training done again"),
		"the only line follows attempt 1's output")
}

func TestStreamBricklensPrintsNoWaitingLineWhilePreemptionRequeuePending(t *testing.T) {
	t.Run("requeue pending while following", func(t *testing.T) {
		var logRequests int
		// runs/get also serves the preemption check, so the status follows the
		// log request count: poll n reads it after n-1 log requests. Attempt 0
		// waits with an internal error and no preemption decision for four
		// quiet polls, then attempt 1 is listed.
		attempt0Waiting := `{"run_id":10,"task_key":"train","attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"WAITING_FOR_RETRY"},"status":{"termination_details":{"code":"INTERNAL_ERROR","message":"detail"}}}`
		attempt0Ended := `{"run_id":10,"task_key":"train","attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"INTERNAL_ERROR","result_state":"FAILED"},"status":{"termination_details":{"code":"INTERNAL_ERROR","message":"detail"}}}`
		attempt1 := `{"run_id":11,"task_key":"train","attempt_number":1,"state":{"life_cycle_state":"RUNNING"}}`
		runJSON := func() string {
			running := `{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[`
			switch {
			case logRequests <= 4:
				return running + attempt0Waiting + `]}`
			case logRequests <= 10:
				return running + attempt0Ended + `,` + attempt1 + `]}`
			default:
				return `{"run_id":1,"start_time":10000,"end_time":50000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[` +
					attempt0Ended + `,{"run_id":11,"task_key":"train","attempt_number":1,"end_time":50000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}}]}`
			}
		}
		pages := []string{
			summaryRecords, // poll 1: attempt 0's summary
			emptyLogPage,   // polls 2-5: quiet, requeue pending: no line
			emptyLogPage,
			emptyLogPage,
			emptyLogPage,
			emptyLogPage, // polls 6-7: attempt 1 listed, no records
			emptyLogPage,
			attempt1SummaryRecords, // poll 8: attempt 1's summary
			emptyLogPage,           // polls 9-11: quiet: line for attempt 1 at poll 11
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/logs"):
				logRequests++
				_, _ = w.Write([]byte(pages[min(logRequests, len(pages))-1]))
			case r.URL.Path == "/api/2.2/jobs/runs/get":
				_, _ = w.Write([]byte(runJSON()))
			default:
				_, _ = w.Write([]byte(`{}`))
			}
		}))
		t.Cleanup(srv.Close)

		req := logRequest{preemptionTracker: newLogPreemptionTracker(newTestWorkspaceClient(t, srv.URL))}
		got := streamWaitingLineTestWith(t, srv, req, &logRequests)

		assert.True(t, got.ok)
		assert.Equal(t, waitingForFinalStatus+"\n", got.stderr)
		assert.Equal(t, []int{11}, got.linePolls)
	})
	t.Run("pending requeue alone suppresses the line", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, &stdout, &stderr, cmdio.TestOptions{}))
		st := &bricklensStreamer{
			ctx:                    ctx,
			status:                 logRunStatus{lifeCycleState: "RUNNING", latestTaskLifeCycleState: "RUNNING", preemptionPending: true},
			quietPollsAfterSummary: bricklensTerminalEmptyPolls,
			waitingLineAttempt:     -1,
		}
		st.summary.ended = true

		st.maybeLogWaitingForFinalStatus()
		assert.Empty(t, stderr.String())

		st.status.preemptionPending = false
		st.maybeLogWaitingForFinalStatus()
		assert.Equal(t, waitingForFinalStatus+"\n", stderr.String())
		assert.Empty(t, stdout.String())
	})
}

func TestStreamBricklensPrintsNoWaitingLineForUnattributedSummary(t *testing.T) {
	tests := []struct {
		name     string
		attempt0 string
		summary  string
	}{
		{
			name:     "summary written before the earlier attempt ended, indexed late",
			attempt0: `{"run_id":2,"attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"}}`,
			summary:  summaryRecords,
		},
		{
			name:     "earlier attempt has no end time",
			attempt0: `{"run_id":2,"attempt_number":0,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"}}`,
			summary:  attempt1SummaryRecords,
		},
		{
			name:     "summary records have no timestamp",
			attempt0: `{"run_id":2,"attempt_number":0,"end_time":25000,"state":{"life_cycle_state":"TERMINATED","result_state":"FAILED"}}`,
			summary: `{"log_records":[
				{"record_id":"time","body":"Time in container: 9.0s"},
				{"record_id":"result","body":"Completed at Thu Nov 19 06:43:15 UTC 2026"},
				{"record_id":"rule","body":"================================"}
			]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logRequests int
			// Attempt 1 is listed from the first status refresh; the summary is
			// first emitted on poll 2 and four quiet RUNNING polls follow.
			runJSON := func(call int) string {
				state := `{"life_cycle_state":"RUNNING"}`
				if call > 5 {
					state = `{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"}`
				}
				return `{"run_id":1,"start_time":10000,"state":` + state + `,"tasks":[` + tt.attempt0 +
					`,{"run_id":3,"attempt_number":1,"state":` + state + `}]}`
			}
			pages := []string{
				`{"log_records":[{"record_id":"start","time_unix_nano":15000000000,"body":"starting"}]}`,
				tt.summary,
				emptyLogPage,
			}
			srv := summaryStreamServer(t, runJSON, pages, &logRequests)

			got := streamWaitingLineTest(t, srv, false)

			assert.True(t, got.ok)
			assert.Contains(t, got.stdout, "================================")
			assert.NotContains(t, got.stderr, waitingForFinalStatus)
		})
	}
}

const backgroundLinePage = `{"log_records":[{"record_id":"bg","time_unix_nano":22000000000,"body":"background process line"}]}`

func TestStreamBricklensPrintsNoWaitingLineWhenOutputDoesNotEndWithSummary(t *testing.T) {
	tests := []struct {
		name  string
		pages []string
	}{
		{
			name:  "no summary",
			pages: []string{`{"log_records":[{"record_id":"start","time_unix_nano":15000000000,"body":"starting"}]}`, emptyLogPage},
		},
		{
			name:  "output follows the summary",
			pages: []string{summaryRecords, backgroundLinePage, emptyLogPage},
		},
		{
			name:  "output on the second quiet poll",
			pages: []string{summaryRecords, emptyLogPage, backgroundLinePage, emptyLogPage},
		},
		{
			name:  "output on the third quiet poll",
			pages: []string{summaryRecords, emptyLogPage, emptyLogPage, backgroundLinePage, emptyLogPage},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logRequests int
			srv := summaryStreamServer(t, terminalAfter(8), tt.pages, &logRequests)

			got := streamWaitingLineTest(t, srv, false)

			assert.True(t, got.ok)
			assert.Empty(t, got.stderr)
		})
	}
}

func TestStreamBricklensPrintsNoWaitingLineWhenTerminalAtFirstQuietPoll(t *testing.T) {
	start := `{"log_records":[{"record_id":"start","time_unix_nano":15000000000,"body":"starting"}]}`
	tests := []struct {
		name         string
		runningCalls int
		pages        []string
	}{
		{
			name:  "summary on the first poll",
			pages: []string{summaryRecords, emptyLogPage},
		},
		{
			name:         "terminal at the second quiet poll",
			runningCalls: 1,
			pages:        []string{summaryRecords, emptyLogPage},
		},
		{
			name:         "terminal at the third quiet poll",
			runningCalls: 2,
			pages:        []string{summaryRecords, emptyLogPage},
		},
		{
			// The poll that emits the summary is not quiet itself, so the
			// count starts at the next one.
			name:         "summary on a later poll, terminal at the third quiet poll",
			runningCalls: 3,
			pages:        []string{start, summaryRecords, emptyLogPage},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logRequests int
			srv := summaryStreamServer(t, terminalAfter(tt.runningCalls), tt.pages, &logRequests)

			got := streamWaitingLineTest(t, srv, false)

			assert.True(t, got.ok)
			assert.Contains(t, got.stdout, "================================")
			assert.Empty(t, got.stderr)
		})
	}
}

func TestStreamBricklensPrintsNoWaitingLineWithJSONOutput(t *testing.T) {
	var logRequests int
	srv := summaryStreamServer(t, terminalAfter(4), []string{summaryRecords, emptyLogPage}, &logRequests)

	got := streamWaitingLineTest(t, srv, true)

	assert.True(t, got.ok)
	assert.Empty(t, got.stderr)
	assert.NotContains(t, got.stdout, waitingForFinalStatus)
}

// The waiting line goes to stderr only: stdout, the -o json events and the
// settled-summary exit are what they were before it.
func TestStreamBricklensWaitingLineLeavesStdoutAndStreamEndUnchanged(t *testing.T) {
	var logRequests int
	srv := summaryStreamServer(t, terminalAfter(bricklensTerminalEmptyPolls), []string{summaryRecords, emptyLogPage}, &logRequests)

	got := streamWaitingLineTest(t, srv, false)

	assert.Equal(t, "training done\nTime in container: 9.0s\nCompleted at Thu Nov 19 06:43:15 UTC 2026\n================================\n", got.stdout)
	assert.Equal(t, waitingForFinalStatus+"\n", got.stderr)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+1, logRequests)
	assert.Contains(t, got.debugLog, "stream for run 1 complete at terminal poll 1: settled execution summary")

	logRequests = 0
	srv = summaryStreamServer(t, terminalAfter(bricklensTerminalEmptyPolls), []string{summaryRecords, emptyLogPage}, &logRequests)

	got = streamWaitingLineTest(t, srv, true)

	ts := regexp.MustCompile(`"ts":"[^"]*"`)
	assert.Equal(t, `{"type":"LOG","ts":"TS","node":0,"line":"training done"}
{"type":"LOG","ts":"TS","node":0,"line":"Time in container: 9.0s"}
{"type":"LOG","ts":"TS","node":0,"line":"Completed at Thu Nov 19 06:43:15 UTC 2026"}
{"type":"LOG","ts":"TS","node":0,"line":"================================"}
`, ts.ReplaceAllString(got.stdout, `"ts":"TS"`))
	assert.Empty(t, got.stderr)
	assert.Equal(t, 1+bricklensTerminalEmptyPolls+1, logRequests)
}

func TestSummaryTrackerEndsOnSuccessSummary(t *testing.T) {
	var s summaryTracker
	for _, line := range []string{"Execution Summary", "Time in container: 1.2s", "Completed at Thu Nov 19 06:43:15 UTC 2026", "================================"} {
		s.observe(line)
	}
	assert.True(t, s.ended)
}

func TestSummaryTrackerEndsOnFailureSummary(t *testing.T) {
	var s summaryTracker
	for _, line := range []string{"Time in container: 1.2s", "ERROR: Script failed with exit code 3 after 1s", "================================"} {
		s.observe(line)
	}
	assert.True(t, s.ended)
}

func TestSummaryTrackerResetsWhenALineFollowsTheSummary(t *testing.T) {
	var s summaryTracker
	for _, line := range []string{"Time in container: 1.2s", "Completed at Thu Nov 19 06:43:15 UTC 2026", "================================", "more output"} {
		s.observe(line)
	}
	assert.False(t, s.ended)
}

func TestSummaryTrackerIgnoresRuleWithoutResultLine(t *testing.T) {
	var s summaryTracker
	for _, line := range []string{"Execution Summary", "================================", "Environment setup: 0.4s", "================================"} {
		s.observe(line)
	}
	assert.False(t, s.ended)
}

func TestDisplayState(t *testing.T) {
	assert.Equal(t, "SUCCESS", logRunStatus{lifeCycleState: "TERMINATED", resultState: "SUCCESS"}.displayState())
	assert.Equal(t, "RUNNING", logRunStatus{lifeCycleState: "RUNNING"}.displayState())
	assert.Equal(t, "UNKNOWN", logRunStatus{}.displayState())
}

func TestNormalizeStatusMessage(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{
			raw:  "STATUS: Waiting for GPU capacity.",
			want: "Waiting for GPU capacity...",
		},
		{
			raw:  "STATUS:Waiting for GPU capacity",
			want: "Waiting for GPU capacity...",
		},
		{
			raw:  "STATUS: Waiting for GPU compute capacity to become available",
			want: waitingForComputeStatus,
		},
		{
			// The type match is case-insensitive.
			raw:  "status: provisioning",
			want: "provisioning...",
		},
		{
			// Trailing dots collapse to one "...".
			raw:  "STATUS: done...",
			want: "done...",
		},
		{
			// Another type is ignored.
			raw: "INFO: not a status",
		},
		{
			raw: "no type prefix",
		},
		{
			// An empty payload.
			raw: "STATUS:",
		},
		{
			// A whitespace-only payload.
			raw: "STATUS:   ",
		},
		{},
		{
			// Surrounding whitespace is trimmed before escaping, so a trailing
			// newline is not shown as an escape.
			raw:  "STATUS: Waiting for GPU compute capacity to become available.\n",
			want: waitingForComputeStatus,
		},
		{
			raw: "STATUS:\n",
		},
		{
			// Control characters are escaped.
			raw:  "STATUS: \x1b[2JWaiting for GPU\x07 capacity",
			want: `\u001b[2JWaiting for GPU\u0007 capacity...`,
		},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, normalizeStatusMessage(tt.raw), "raw=%q", tt.raw)
	}
}

func TestNormalizeStatusMessageParts(t *testing.T) {
	for _, tt := range []struct {
		name     string
		raw      string
		headline string
		details  string
	}{
		{
			name:     "plain waiting sentence",
			raw:      "STATUS:Waiting for GPU compute capacity to become available.",
			headline: waitingForComputeStatus,
		},
		{
			name:     "plain waiting ellipsis",
			raw:      "STATUS:Waiting for GPU compute capacity to become available...",
			headline: waitingForComputeStatus,
		},
		{
			name:     "position and estimate",
			raw:      "STATUS:Waiting for GPU compute capacity to become available.\nQueue position: 3. Estimated total wait: 3h 14m.",
			headline: waitingForComputeStatus,
			details:  "Queue position: 3. Estimated total wait: 3h 14m.",
		},
		{
			name:     "position only",
			raw:      "STATUS:Waiting for GPU compute capacity to become available.\nQueue position: 3.",
			headline: waitingForComputeStatus,
			details:  "Queue position: 3.",
		},
		{
			name:     "estimate only",
			raw:      "STATUS:Waiting for GPU compute capacity to become available.\nEstimated total wait: 3h 14m.",
			headline: waitingForComputeStatus,
			details:  "Estimated total wait: 3h 14m.",
		},
		{
			name:     "changed position",
			raw:      "STATUS:Waiting for GPU compute capacity to become available.\nQueue position: 2. Estimated total wait: 3h 14m.",
			headline: waitingForComputeStatus,
			details:  "Queue position: 2. Estimated total wait: 3h 14m.",
		},
		{
			name:     "reworded headline",
			raw:      "STATUS:Finding accelerator workers.\nQueue position: 3.",
			headline: "Finding accelerator workers...",
			details:  "Queue position: 3.",
		},
		{
			name:     "case insensitive type and headline",
			raw:      "status:waiting for gpu compute capacity to become available.\nQueue position: 3.",
			headline: waitingForComputeStatus,
			details:  "Queue position: 3.",
		},
		{
			name:     "CRLF separator",
			raw:      "STATUS:Waiting for GPU compute capacity to become available.\r\nQueue position: 3.\r\n",
			headline: waitingForComputeStatus,
			details:  "Queue position: 3.",
		},
		{
			name:     "empty details",
			raw:      "STATUS:Starting GPU compute.\n",
			headline: "Starting GPU compute...",
		},
		{
			name:     "blank details",
			raw:      "STATUS:Starting GPU compute.\n \r\n\t",
			headline: "Starting GPU compute...",
		},
		{
			name:     "trailing blank lines",
			raw:      "STATUS:Finding compute.\nQueue position: 3.\n\n",
			headline: "Finding compute...",
			details:  "Queue position: 3.",
		},
		{
			name: "leading blank lines are not a headline",
			raw:  "STATUS:\n\nFinding compute.\nQueue position: 3.",
		},
		{
			name: "empty first line does not promote details",
			raw:  "STATUS:\nQueue position: 3.",
		},
		{
			name: "whitespace first line",
			raw:  "STATUS: \t\r\nQueue position: 3.",
		},
		{
			name:     "multiple detail lines stay opaque",
			raw:      "STATUS:Finding compute.\nQueue position: 3.\n\nEstimated total wait: 3h 14m.\n",
			headline: "Finding compute...",
			details:  "Queue position: 3.\n\nEstimated total wait: 3h 14m.",
		},
		{
			name:     "CRLF inside details keeps only the line break",
			raw:      "STATUS:Finding compute.\r\nQueue position: 3.\r\nEstimated total wait: 3h 14m.\r\n",
			headline: "Finding compute...",
			details:  "Queue position: 3.\nEstimated total wait: 3h 14m.",
		},
		{
			name:     "escape sequence in the headline keeps the split",
			raw:      "STATUS:\x1b[2JFinding compute.\x07\nQueue position: 3.",
			headline: `\u001b[2JFinding compute.\u0007...`,
			details:  "Queue position: 3.",
		},
		{
			name:     "escape sequences and control characters in details are escaped",
			raw:      "STATUS:Finding compute.\nQueue\x1b[2J position: 3.\x07\n\x1b]0;title\x07Estimated total wait: 3h 14m.",
			headline: "Finding compute...",
			details:  `Queue\u001b[2J position: 3.\u0007` + "\n" + `\u001b]0;title\u0007Estimated total wait: 3h 14m.`,
		},
		{
			name:     "outer whitespace and punctuation",
			raw:      "STATUS: Finding compute. \n\t queue: unranked; estimate: ?! \t",
			headline: "Finding compute...",
			details:  "queue: unranked; estimate: ?!",
		},
		{
			name:     "old single line details follow main normalization",
			raw:      "STATUS:Waiting for GPU compute capacity to become available. Queue position: 3.",
			headline: "Waiting for GPU compute capacity to become available. Queue position: 3...",
		},
		{
			name:     "single line ellipsis does not gain dots",
			raw:      "STATUS:Waiting for GPU compute capacity to become available... Queue position: 3.",
			headline: "Waiting for GPU compute capacity to become available... Queue position: 3...",
		},
		{
			name:     "ellipsis headline with details",
			raw:      "STATUS:Waiting for GPU compute capacity to become available...\nQueue position: 3.",
			headline: waitingForComputeStatus,
			details:  "Queue position: 3.",
		},
		{
			name:     "pool limit remains unchanged",
			raw:      "STATUS:Pool limit: 4 of 8 GPUs in use",
			headline: "Pool limit: 4 of 8 GPUs in use...",
		},
		{
			name: "unknown type",
			raw:  "INFO:Finding compute.\nQueue position: 3.",
		},
		{
			name: "bare message",
			raw:  "Finding compute.\nQueue position: 3.",
		},
		{
			name: "punctuation only headline",
			raw:  "STATUS:...\nQueue position: 3.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			headline, details := normalizeStatusMessageParts(tt.raw)
			assert.Equal(t, tt.headline, headline)
			assert.Equal(t, tt.details, details)
			flat := tt.headline
			if tt.details != "" {
				flat += " " + tt.details
			}
			assert.Equal(t, flat, normalizeStatusMessage(tt.raw))
		})
	}
}

func TestStatusMessageLayouts(t *testing.T) {
	for _, tt := range []struct {
		name     string
		headline string
		details  string
		spinner  string
		line     string
	}{
		{
			name:     "capacity details",
			headline: waitingForComputeStatus,
			details:  "Queue position: 3. Estimated total wait: 3h 14m.",
			spinner:  waitingForComputeStatus + "\nQueue position: 3. Estimated total wait: 3h 14m.",
			line:     waitingForComputeStatus + " Queue position: 3. Estimated total wait: 3h 14m.",
		},
		{
			name:     "any headline can have details",
			headline: "Finding compute...",
			details:  "Queue position: 3.",
			spinner:  "Finding compute...\nQueue position: 3.",
			line:     "Finding compute... Queue position: 3.",
		},
		{
			name:     "plain headline",
			headline: "Starting GPU compute...",
			spinner:  "Starting GPU compute...",
			line:     "Starting GPU compute...",
		},
		{
			name:     "old single line is not split",
			headline: "Waiting for GPU compute capacity to become available... Queue position: 3...",
			spinner:  "Waiting for GPU compute capacity to become available... Queue position: 3...",
			line:     "Waiting for GPU compute capacity to become available... Queue position: 3...",
		},
		{
			name:     "multiple detail lines stay opaque",
			headline: "Finding compute...",
			details:  "Queue position: 3.\nEstimated total wait: 3h 14m.",
			spinner:  "Finding compute...\nQueue position: 3.\nEstimated total wait: 3h 14m.",
			line:     "Finding compute... Queue position: 3.\nEstimated total wait: 3h 14m.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.spinner, layoutWaitingSpinnerText(tt.headline, tt.details))
			assert.Equal(t, tt.line, joinStatusMessage(tt.headline, tt.details, " "))
		})
	}
}

func TestWaitingSpinnerText(t *testing.T) {
	// A server that returns the run (with a task) and a STATUS-typed status_message.
	newStreamer := func(t *testing.T, statusMessage, lifeCycle, latestTaskLifeCycle string) *bricklensStreamer {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/2.2/jobs/runs/get":
				_, _ = w.Write([]byte(`{"run_id": 1, "tasks": [{"run_id": 2}]}`))
			case "/api/2.2/jobs/runs/get-output":
				_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"status_message": ` + strconv.Quote(statusMessage) + `}}`))
			default:
				_, _ = w.Write([]byte(`{}`))
			}
		}))
		t.Cleanup(srv.Close)
		return &bricklensStreamer{
			ctx:    t.Context(),
			w:      newTestWorkspaceClient(t, srv.URL),
			req:    logRequest{runID: 1, node: 0},
			status: logRunStatus{lifeCycleState: lifeCycle, latestTaskLifeCycleState: latestTaskLifeCycle},
		}
	}

	// Server STATUS message wins.
	assert.Equal(t, "Waiting for GPU capacity...",
		newStreamer(t, "STATUS: Waiting for GPU capacity", "PENDING", "").waitingSpinnerText())

	// No status message + PENDING -> neutral fallback.
	assert.Equal(t, waitingForWorkloadStatus,
		newStreamer(t, "", "PENDING", "").waitingSpinnerText())

	for _, state := range []string{"PENDING", "QUEUED", "WAITING_FOR_RETRY", "BLOCKED"} {
		assert.Equal(t, waitingForWorkloadStatus,
			newStreamer(t, "", "RUNNING", state).waitingSpinnerText(), state)
	}

	// No status message + non-PENDING -> default "waiting for run to start".
	assert.Equal(t, "Waiting for run to start (node 0)...",
		newStreamer(t, "", "RUNNING", "RUNNING").waitingSpinnerText())
	assert.Equal(t, "Waiting for run to start (node 0)...",
		newStreamer(t, "", "RUNNING", "").waitingSpinnerText())
	assert.Equal(t, "Waiting for run to start (node 0)...",
		newStreamer(t, "", "TERMINATED", "PENDING").waitingSpinnerText())
}

func TestStreamBricklensPrintsWaitingStatusWithoutTTY(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	var runGets int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			if runGets < 4 {
				_, _ = w.Write([]byte(`{"log_records":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"log_records":[{"record_id":"a","time_unix_nano":20000000000,"body":"training"}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			runGets++
			if runGets < 4 {
				_, _ = w.Write([]byte(`{"run_id":1,"state":{"life_cycle_state":"PENDING"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output":{"status_message":"STATUS: Waiting for GPU capacity"}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	// Buffers are not TTYs, so this is the agent/CI case where no spinner renders.
	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputText, nil, &stdout, &stderr, "", ""))
	ok, err := streamBricklensLogs(ctx, newTestWorkspaceClient(t, srv.URL), &stdout,
		logRequest{runID: 1, attempt: -1, tailLines: -1},
		logRunStatus{lifeCycleState: "PENDING", startTimeMs: 10_000})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "Waiting for GPU capacity...\n", stderr.String())
	assert.Contains(t, stdout.String(), "training")
}

func TestStreamBricklensJSONEmitsWaitingEvent(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	tests := []struct {
		name        string
		outputBody  string
		wantMessage string
	}{
		{"authoritative status message", `{"ai_runtime_task_output":{"status_message":"STATUS: Waiting for GPU capacity"}}`, "Waiting for GPU capacity..."},
		{"fallback message", `{"ai_runtime_task_output":{}}`, waitingForWorkloadStatus},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var runGets int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/logs"):
					if runGets < 4 {
						_, _ = w.Write([]byte(`{"log_records":[]}`))
						return
					}
					_, _ = w.Write([]byte(`{"log_records":[{"record_id":"a","time_unix_nano":20000000000,"body":"training"}]}`))
				case r.URL.Path == "/api/2.2/jobs/runs/get":
					runGets++
					if runGets < 4 {
						_, _ = w.Write([]byte(`{"run_id":1,"state":{"life_cycle_state":"PENDING"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
						return
					}
					_, _ = w.Write([]byte(`{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
				case r.URL.Path == "/api/2.2/jobs/runs/get-output":
					_, _ = w.Write([]byte(tt.outputBody))
				default:
					_, _ = w.Write([]byte(`{}`))
				}
			}))
			t.Cleanup(srv.Close)

			var stdout, stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
			ok, err := streamBricklensLogs(ctx, newTestWorkspaceClient(t, srv.URL), &stdout,
				logRequest{runID: 1, attempt: -1, tailLines: -1, jsonOutput: true},
				logRunStatus{lifeCycleState: "PENDING", startTimeMs: 10_000})
			require.NoError(t, err)
			assert.True(t, ok)

			lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
			require.GreaterOrEqual(t, len(lines), 2)
			var first waitingEvent
			require.NoError(t, json.Unmarshal([]byte(lines[0]), &first))
			assert.Equal(t, "WAITING", first.Type)
			assert.Equal(t, tt.wantMessage, first.Message)
			assert.Contains(t, lines[len(lines)-1], `"line":"training"`)
			assert.Equal(t, 1, strings.Count(stdout.String(), `"type":"WAITING"`), "one event per distinct status")
			assert.Empty(t, stderr.String())
		})
	}
}

func TestStreamBricklensJSONActiveRunWithLogsSkipsWaitingEvent(t *testing.T) {
	original := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = original })

	var runGets int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			_, _ = w.Write([]byte(`{"log_records":[{"record_id":"a","time_unix_nano":20000000000,"body":"training"}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			runGets++
			if runGets < 3 {
				_, _ = w.Write([]byte(`{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"run_id":1,"start_time":10000,"state":{"life_cycle_state":"TERMINATED","result_state":"SUCCESS"},"tasks":[{"run_id":2,"attempt_number":0}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output":{"status_message":"STATUS: Waiting for GPU capacity"}}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	var stdout, stderr bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewIO(t.Context(), flags.OutputJSON, nil, &stdout, &stderr, "", ""))
	ok, err := streamBricklensLogs(ctx, newTestWorkspaceClient(t, srv.URL), &stdout,
		logRequest{runID: 1, attempt: -1, tailLines: -1, jsonOutput: true, boundInitialLogs: true},
		logRunStatus{lifeCycleState: "RUNNING", startTimeMs: 10_000})
	require.NoError(t, err)
	assert.True(t, ok)

	assert.Contains(t, stdout.String(), `"line":"training"`)
	assert.NotContains(t, stdout.String(), `"type":"WAITING"`, "a run that already has logs is not waiting")
}

func TestEmitLogLineJSON(t *testing.T) {
	var buf bytes.Buffer
	emitLogLine(&buf, logRequest{node: 2, jsonOutput: true}, "hello")

	var ev logEvent
	require.NoError(t, json.Unmarshal(buf.Bytes(), &ev))
	assert.Equal(t, "LOG", ev.Type)
	assert.Equal(t, 2, ev.Node)
	assert.Equal(t, "hello", ev.Line)
	assert.NotEmpty(t, ev.TS)
}

func TestPrintRetryEvent(t *testing.T) {
	var buf bytes.Buffer
	maxRetries := 3
	printRetryEvent(&buf, 1, &maxRetries)

	var ev retryEvent
	require.NoError(t, json.Unmarshal(buf.Bytes(), &ev))
	assert.Equal(t, "RETRY", ev.Type)
	assert.Equal(t, 1, ev.Retry)
	require.NotNil(t, ev.MaxRetries)
	assert.Equal(t, 3, *ev.MaxRetries)
	assert.NotEmpty(t, ev.TS)
}

func TestEmitLogLineText(t *testing.T) {
	var buf bytes.Buffer
	emitLogLine(&buf, logRequest{node: 0}, "hello")
	assert.Equal(t, "hello\n", buf.String())
}

func TestEmitLogLineSuppressesMissingRequirementsNotice(t *testing.T) {
	body := "No co-located requirements.yaml at /Workspace/Users/user/.air/cli_launch/run/requirements.yaml; skipping requirements.yaml install."

	for _, req := range []logRequest{{node: 0}, {node: 0, jsonOutput: true}} {
		var buf bytes.Buffer
		emitLogLine(&buf, req, body)
		assert.Empty(t, buf.String())
	}
}

func TestSuppressLogLineKeepsRequirementsErrors(t *testing.T) {
	assert.False(t, suppressLogLine("ERROR: requirements.yaml not found"))
	assert.False(t, suppressLogLine("ERROR: Failed to process requirements.yaml"))
}

func TestEmitLogLineJSONFatalEmitsAlert(t *testing.T) {
	var buf bytes.Buffer
	emitLogLine(&buf, logRequest{node: 1, jsonOutput: true}, "CUDA out of memory")

	// A fatal line emits an ALERT event before its LOG event.
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 2)

	var alert, logEv logEvent
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &alert))
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &logEv))
	assert.Equal(t, "ALERT", alert.Type)
	assert.Equal(t, "LOG", logEv.Type)
	assert.Equal(t, "CUDA out of memory", alert.Line)

	// Text mode never emits ALERT events.
	var text bytes.Buffer
	emitLogLine(&text, logRequest{node: 1}, "CUDA out of memory")
	assert.Equal(t, "CUDA out of memory\n", text.String())
}

func TestMatchFatalPattern(t *testing.T) {
	fatal := []string{
		"CUDA out of memory",
		"cuda OUT OF memory",
		"Watchdog caught collective operation timeout",
		"Killed",
		"ERROR: Script failed with exit code 1 after 42s",
		"bash: foo: command not found",
	}
	for _, l := range fatal {
		assert.True(t, matchFatalPattern(l), l)
	}

	notFatal := []string{
		"epoch 3 loss 0.5",
		"ERROR: Script failed with exit code 0 after 42s",
		"just a normal line",
	}
	for _, l := range notFatal {
		assert.False(t, matchFatalPattern(l), l)
	}
}

func TestEmitNoLogs(t *testing.T) {
	tests := []struct {
		name   string
		req    logRequest
		status logRunStatus
		want   string
	}{
		{
			name:   "terminal",
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAILED", stateMessage: "boom"},
			want:   "No logs available for run 7. Run terminated in state FAILED: boom\n",
		},
		{
			name:   "running",
			status: logRunStatus{lifeCycleState: "RUNNING"},
			want:   "No logs available yet for run 7, which is still in state RUNNING\n",
		},
		{
			name:   "latest retry of a terminal run",
			req:    logRequest{attempt: -1},
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAILED", stateMessage: "Out of capacity.", latestAttempt: 2},
			want:   "No logs available for run 7. Run terminated in state FAILED: Out of capacity. Earlier retries may have logs; pass --retry N (0 through 1) to see them\n",
		},
		{
			name:   "latest retry of a terminal run with one earlier retry",
			req:    logRequest{attempt: -1},
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAILED", latestAttempt: 1},
			want:   "No logs available for run 7. Run terminated in state FAILED. Earlier retries may have logs; pass --retry 0 to see them\n",
		},
		{
			name:   "latest retry of a running run",
			req:    logRequest{attempt: -1},
			status: logRunStatus{lifeCycleState: "RUNNING", latestAttempt: 2},
			want:   "No logs available yet for run 7, which is still in state RUNNING\n",
		},
		{
			// The parent run is RUNNING but its task still waits for compute.
			name:   "waiting for compute",
			status: logRunStatus{lifeCycleState: "RUNNING", latestTaskLifeCycleState: "PENDING"},
			want:   "No logs available yet for run 7, which is still in state PENDING\n",
		},
		{
			name:   "active run without --follow",
			req:    logRequest{printOnce: true},
			status: logRunStatus{lifeCycleState: "PENDING"},
			want:   "No logs available yet for run 7, which is still in state PENDING. Run \"databricks air logs 7 --follow\" to stream logs until the run completes\n",
		},
		{
			// --download-to rejects --follow, so the hint is a whole command that
			// works from there too, with the profile in use but without --retry.
			name:   "active run under --download-to with a profile",
			req:    logRequest{printOnce: true, downloadTo: "out", profile: "dev", attempt: 1},
			status: logRunStatus{lifeCycleState: "RUNNING", latestAttempt: 1},
			want:   "No logs available yet for run 7, which is still in state RUNNING. Run \"databricks air logs 7 --follow -p dev\" to stream logs until the run completes\n",
		},
		{
			name:   "terminal run without --follow",
			req:    logRequest{printOnce: true},
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAILED"},
			want:   "No logs available for run 7. Run terminated in state FAILED\n",
		},
		{
			// A finished retry of a run that is still retrying reports its own result.
			name: "past retry of an active run",
			req:  logRequest{attempt: 0, printOnce: true},
			status: logRunStatus{lifeCycleState: "RUNNING", latestAttempt: 1, attemptOutcomes: map[int]attemptOutcome{
				0: {resultState: "FAILED", message: "Your compute failed because of a Databricks platform issue."},
			}},
			want: "No logs available for run 7, retry 0. That retry ended in state FAILED: Your compute failed because of a Databricks platform issue.\n",
		},
		{
			name:   "explicitly requested retry",
			req:    logRequest{attempt: 2},
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "FAILED", latestAttempt: 2},
			want:   "No logs available for run 7. Run terminated in state FAILED\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var text bytes.Buffer
			req := tc.req
			req.runID = 7
			emitNoLogs(&text, req, tc.status)
			assert.Equal(t, tc.want, text.String())

			wantNode := strings.Replace(tc.want, "for run 7", "for node 1 in run 7", 1)
			wantNode = strings.Replace(wantNode, `--follow"`, `--follow --node 1"`, 1)
			wantNode = strings.Replace(wantNode, `--follow -p dev"`, `--follow -p dev --node 1"`, 1)
			nodeReq := req
			nodeReq.node = 1
			nodeReq.nodeSet = true

			var nodeText bytes.Buffer
			emitNoLogs(&nodeText, nodeReq, tc.status)
			assert.Equal(t, wantNode, nodeText.String())

			var jsonBuf bytes.Buffer
			nodeReq.jsonOutput = true
			emitNoLogs(&jsonBuf, nodeReq, tc.status)
			var ev logEvent
			require.NoError(t, json.Unmarshal(jsonBuf.Bytes(), &ev))
			assert.Equal(t, "ERROR", ev.Type)
			assert.Equal(t, 1, ev.Node)
			assert.Equal(t, strings.TrimRight(wantNode, "\n"), ev.Line)
		})
	}
}

func TestRequestPageRetriesThenFallsBack(t *testing.T) {
	// Shrink the retry wait so the transient-failure loop runs fast.
	orig := retryCheckInterval
	retryCheckInterval = time.Millisecond
	t.Cleanup(func() { retryCheckInterval = orig })

	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/logs") {
			// Ignore SDK host/config probes so `calls` counts only log requests.
			_, _ = w.Write([]byte(`{}`))
			return
		}
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "transient"}`))
	}))
	t.Cleanup(srv.Close)

	// The root command installs RetryReads on every workspace client; build this
	// one the same way so a retry under requestPage's own would show in calls.
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	cfg := &config.Config{Host: srv.URL, Token: "token"}
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	require.NoError(t, err)
	apiClient, err := newBricklensClient(w)
	require.NoError(t, err)
	st := &bricklensStreamer{
		ctx:       ctx,
		w:         w,
		apiClient: apiClient,
		req:       logRequest{runID: 1, node: 0, attempt: -1},
		seen:      newSeenSet(seenRecordsCap),
	}
	_, err = st.requestPage("", 0, 0, true)
	// Persistent transient failures fall back to MLflow after the retry budget.
	require.ErrorIs(t, err, errBricklensFeatureDisabled)
	assert.Equal(t, maxTransientFailures, calls)
}

func TestRequestPageRetriesThenSucceeds(t *testing.T) {
	orig := retryCheckInterval
	retryCheckInterval = time.Millisecond
	t.Cleanup(func() { retryCheckInterval = orig })

	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/logs") {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		calls++
		if calls < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error_code": "INTERNAL_ERROR", "message": "transient"}`))
			return
		}
		_, _ = w.Write([]byte(`{"log_records": [{"time_unix_nano": 1, "body": "ok", "node_index": 0}]}`))
	}))
	t.Cleanup(srv.Close)

	wc := newTestWorkspaceClient(t, srv.URL)
	apiClient, err := client.New(wc.Config)
	require.NoError(t, err)
	st := &bricklensStreamer{
		ctx:       t.Context(),
		w:         wc,
		apiClient: apiClient,
		req:       logRequest{runID: 1, node: 0, attempt: -1},
		seen:      newSeenSet(seenRecordsCap),
	}
	resp, err := st.requestPage("", 0, 0, true)
	require.NoError(t, err)
	require.Len(t, resp.LogRecords, 1)
	assert.Equal(t, "ok", resp.LogRecords[0].Body)
	assert.Equal(t, 3, calls)
}

// emptyLogsServer serves an empty Bricklens log response for any /logs request
// and a stub for everything else (SDK config probes, etc.).
func emptyLogsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/logs") {
			_, _ = w.Write([]byte(`{"log_records": []}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestStreamBricklensEmptyFallsBackToMLflow(t *testing.T) {
	// Bricklens served every request but returned no record. That is not proof the
	// run has no logs (they may be in MLflow), so the streamer must hand off via
	// errBricklensFeatureDisabled and emit nothing itself, rather than reporting
	// "No logs available" (the reported bug: the print path did, --download-to did not).
	tests := []struct {
		name   string
		req    logRequest
		status logRunStatus
	}{
		{
			name:   "terminal run",
			req:    logRequest{runID: 123, node: 0, attempt: -1, tailLines: -1, jsonOutput: true},
			status: logRunStatus{lifeCycleState: "TERMINATED", resultState: "SUCCESS", endTimeMs: 1700000012000},
		},
		{
			name:   "static view of a past retry",
			req:    logRequest{runID: 123, node: 0, attempt: 0, tailLines: -1, staticView: true, jsonOutput: true},
			status: logRunStatus{lifeCycleState: "RUNNING"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := newTestWorkspaceClient(t, emptyLogsServer(t).URL)
			_, err := streamBricklensLogs(t.Context(), w, &buf, tt.req, tt.status)
			require.ErrorIs(t, err, errBricklensFeatureDisabled)
			assert.Empty(t, buf.String(), "nothing should be emitted before the hand-off")
		})
	}
}

func TestStreamBricklensTerminalWithRecordsDoesNotFallBack(t *testing.T) {
	// A terminal run whose Bricklens stream has records prints them and reports the
	// run's outcome, without triggering the empty-result fallback.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/logs") {
			_, _ = w.Write([]byte(`{"log_records": [{"time_unix_nano": 1700000001000000000, "body": "hello", "node_index": 0}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	w := newTestWorkspaceClient(t, srv.URL)
	status := logRunStatus{lifeCycleState: "TERMINATED", resultState: "SUCCESS", endTimeMs: 1700000012000}
	ok, err := streamBricklensLogs(t.Context(), w, &buf, logRequest{runID: 123, node: 0, attempt: -1, tailLines: -1, jsonOutput: true}, status)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Contains(t, buf.String(), `"line":"hello"`)
}

func TestStreamBricklensActiveEmptyProbesMLflow(t *testing.T) {
	oldInterval := bricklensPollInterval
	bricklensPollInterval = time.Millisecond
	t.Cleanup(func() { bricklensPollInterval = oldInterval })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			_, _ = w.Write([]byte(`{"log_records":[]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{"run_id":123,"state":{"life_cycle_state":"RUNNING"},"tasks":[{"run_id":456,"attempt_number":0}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output":{"mlflow_experiment_id":"E1","mlflow_run_id":"R1"}}`))
		case r.URL.Path == "/api/2.0/mlflow/runs/get":
			_, _ = w.Write([]byte(`{}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/list":
			if r.URL.Query().Get("path") == "logs" {
				_, _ = w.Write([]byte(`{"files":[{"path":"logs/node_0","is_dir":true}]}`))
			} else {
				_, _ = w.Write([]byte(`{"files":[{"path":"logs/node_0/logs-0.chunk.txt"}]}`))
			}
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)

	var out bytes.Buffer
	_, err := streamBricklensLogs(t.Context(), newTestWorkspaceClient(t, srv.URL), &out,
		logRequest{runID: 123, attempt: -1, tailLines: -1, jsonOutput: true},
		logRunStatus{lifeCycleState: "RUNNING"})
	require.ErrorIs(t, err, errBricklensFeatureDisabled)
	// Only the WAITING status event precedes the fallback; no log lines.
	assert.NotContains(t, out.String(), `"line"`)
	assert.Contains(t, out.String(), `"type":"WAITING"`)
}

func TestFetchLogsFallsBackToMLflowWhenBricklensEmpty(t *testing.T) {
	// End-to-end repro: a terminal SUCCESS run whose Bricklens stream is empty but
	// whose logs are in MLflow. The print path must fall back to MLflow and print
	// them, exactly as --download-to already does.
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/logs"):
			_, _ = w.Write([]byte(`{"log_records": []}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get":
			_, _ = w.Write([]byte(`{"run_id": 123, "state": {"life_cycle_state": "TERMINATED", "result_state": "SUCCESS"}, "tasks": [{"run_id": 456}]}`))
		case r.URL.Path == "/api/2.2/jobs/runs/get-output":
			_, _ = w.Write([]byte(`{"ai_runtime_task_output": {"mlflow_experiment_id": "E1", "mlflow_run_id": "R1"}}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/list":
			_, _ = w.Write([]byte(`{"files": [{"path": "logs/node_0"}, {"path": "logs/node_0/logs-0.chunk.txt"}]}`))
		case r.URL.Path == "/api/2.0/mlflow/artifacts/credentials-for-read":
			_, _ = w.Write([]byte(`{"credential_infos": [{"signed_uri": "` + base + `/presigned"}]}`))
		case r.URL.Path == "/presigned":
			_, _ = w.Write([]byte("line 1\nline 2\n"))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	base = srv.URL
	t.Cleanup(srv.Close)

	var buf bytes.Buffer
	w := newTestWorkspaceClient(t, srv.URL)
	status := logRunStatus{lifeCycleState: "TERMINATED", resultState: "SUCCESS", endTimeMs: 1700000012000}
	ok, err := fetchLogs(t.Context(), w, &buf, logRequest{runID: 123, node: 0, attempt: -1, tailLines: -1, jsonOutput: true}, status)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Contains(t, buf.String(), `"line":"line 1"`)
	assert.Contains(t, buf.String(), `"line":"line 2"`)
}

func TestSeenSetEviction(t *testing.T) {
	s := newSeenSet(2)
	a := logRecord{TimeUnixNano: "1", Body: "a"}
	b := logRecord{TimeUnixNano: "2", Body: "b"}
	c := logRecord{TimeUnixNano: "3", Body: "c"}
	s.add(a)
	s.add(b)
	assert.True(t, s.has(a))
	assert.True(t, s.has(b))

	// Adding a third evicts the oldest-inserted (1,"a").
	assert.Equal(t, int64(1), s.add(c))
	assert.False(t, s.has(a))
	assert.True(t, s.has(b))
	assert.True(t, s.has(c))

	// Same (nano, body) shares one entry; distinct body under the same nano does not.
	s.add(c)
	assert.True(t, s.has(c))
	assert.False(t, s.has(logRecord{TimeUnixNano: "3", Body: "d"}))
}

func TestSleepOrCancel(t *testing.T) {
	// Returns nil once the duration elapses.
	require.NoError(t, sleepOrCancel(t.Context(), time.Millisecond))

	// Returns the context error promptly when canceled.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, sleepOrCancel(ctx, time.Hour), context.Canceled)
}

func TestProjectRunStatusRecordsAttemptOutcomes(t *testing.T) {
	run := &jobs.Run{
		State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
		Tasks: []jobs.RunTask{
			{
				AttemptNumber: 0,
				State:         &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed, StateMessage: "state message"},
				Status:        &jobs.RunStatus{TerminationDetails: &jobs.TerminationDetails{Message: "platform issue"}},
			},
			{AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}},
		},
	}
	got := projectRunStatus(run)
	assert.Equal(t, map[int]attemptOutcome{0: {resultState: "FAILED", message: "platform issue"}}, got.attemptOutcomes)
	assert.Equal(t, 1, got.latestAttempt)
}

// resolveLogAttempt reads a retry's logs from the last task with that attempt
// number, so its outcome must come from the same task.
func TestProjectRunStatusOutcomeFromLastTaskOfAttempt(t *testing.T) {
	run := &jobs.Run{
		State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning},
		Tasks: []jobs.RunTask{
			{TaskKey: "prep", AttemptNumber: 0, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateSuccess}},
			{TaskKey: "train", AttemptNumber: 0, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated, ResultState: jobs.RunResultStateFailed, StateMessage: "train failed"}},
			{TaskKey: "train", AttemptNumber: 1, State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateRunning}},
		},
	}
	got := projectRunStatus(run)
	assert.Equal(t, attemptOutcome{resultState: "FAILED", message: "train failed"}, got.attemptOutcomes[0])
}

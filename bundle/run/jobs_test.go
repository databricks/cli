package run

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestConvertPythonParams(t *testing.T) {
	job := &resources.Job{
		Tasks: []jobs.Task{
			{PythonWheelTask: &jobs.PythonWheelTask{
				PackageName: "my_test_code",
				EntryPoint:  "run",
			}},
		},
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": job,
				},
			},
		},
	}
	runner := jobRunner{key: "test", bundle: b, job: job}

	opts := &Options{
		Job: JobOptions{},
	}
	err := runner.convertPythonParams(opts)
	require.NoError(t, err)
	require.NotContains(t, opts.Job.notebookParams, "__python_params")

	opts = &Options{
		Job: JobOptions{
			pythonParams: []string{"param1", "param2", "param3"},
		},
	}
	err = runner.convertPythonParams(opts)
	require.NoError(t, err)
	require.Contains(t, opts.Job.notebookParams, "__python_params")
	require.Equal(t, `["param1","param2","param3"]`, opts.Job.notebookParams["__python_params"])
}

func TestJobRunnerCancel(t *testing.T) {
	job := &resources.Job{
		ID: "123",
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": job,
				},
			},
		},
	}

	runner := jobRunner{key: "test", bundle: b, job: job}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().ListRunsAll(mock.Anything, jobs.ListRunsRequest{
		ActiveOnly: true,
		JobId:      123,
	}).Return([]jobs.BaseRun{
		{RunId: 1},
		{RunId: 2},
	}, nil)

	mockWait := &jobs.WaitGetRunJobTerminatedOrSkipped[struct{}]{
		Poll: func(time time.Duration, f func(j *jobs.Run)) (*jobs.Run, error) {
			return nil, nil
		},
	}
	jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{
		RunId: 1,
	}).Return(mockWait, nil)
	jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{
		RunId: 2,
	}).Return(mockWait, nil)

	err := runner.Cancel(t.Context(), CancelOptions{})
	require.NoError(t, err)
}

func TestJobRunnerCancelPollsInTheCLIOnTheFakeClock(t *testing.T) {
	job := &resources.Job{ID: "123"}
	b := &bundle.Bundle{Config: config.Root{Resources: config.Resources{Jobs: map[string]*resources.Job{"test_job": job}}}}
	runner := jobRunner{key: "test", bundle: b, job: job}
	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().ListRunsAll(mock.Anything, mock.Anything).Return([]jobs.BaseRun{{RunId: 1}}, nil)
	// The SDK waiter's timer is real, so the wait must not go through it.
	sdkWait := &jobs.WaitGetRunJobTerminatedOrSkipped[struct{}]{
		RunId: 1,
		Poll: func(time.Duration, func(*jobs.Run)) (*jobs.Run, error) {
			t.Fatal("SDK waiter used on the fake clock")
			return nil, nil
		},
	}
	jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 1}).Return(sdkWait, nil)
	jobApi.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 1}).Return(&jobs.Run{
		RunId: 1,
		State: &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateTerminated},
	}, nil)

	ctx := env.Set(t.Context(), retry.FakeClockVariable, "1")
	require.NoError(t, runner.Cancel(ctx, CancelOptions{}))
}

func TestJobRunnerCancelNoWait(t *testing.T) {
	job := &resources.Job{
		ID: "123",
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": job,
				},
			},
		},
	}

	runner := jobRunner{key: "test", bundle: b, job: job}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().ListRunsAll(mock.Anything, jobs.ListRunsRequest{
		ActiveOnly: true,
		JobId:      123,
	}).Return([]jobs.BaseRun{{RunId: 1}}, nil)

	mockWait := &jobs.WaitGetRunJobTerminatedOrSkipped[struct{}]{
		Poll: func(time.Duration, func(*jobs.Run)) (*jobs.Run, error) {
			t.Fatal("Cancel with NoWait must not wait for the run to end")
			return nil, nil
		},
	}
	jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{
		RunId: 1,
	}).Return(mockWait, nil)

	err := runner.Cancel(t.Context(), CancelOptions{NoWait: true})
	require.NoError(t, err)
}

func TestJobRunnerCancelTimeout(t *testing.T) {
	job := &resources.Job{ID: "123"}
	b := &bundle.Bundle{}
	runner := jobRunner{key: "test", bundle: b, job: job}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().ListRunsAll(mock.Anything, jobs.ListRunsRequest{
		ActiveOnly: true,
		JobId:      123,
	}).Return([]jobs.BaseRun{{RunId: 1}}, nil)

	var got time.Duration
	mockWait := &jobs.WaitGetRunJobTerminatedOrSkipped[struct{}]{
		Poll: func(timeout time.Duration, _ func(*jobs.Run)) (*jobs.Run, error) {
			got = timeout
			return nil, nil
		},
	}
	jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{RunId: 1}).Return(mockWait, nil)

	err := runner.Cancel(t.Context(), CancelOptions{Timeout: 48 * time.Hour})
	require.NoError(t, err)
	// The wait gets what is left of the timeout, which is more than the 24-hour runner limit.
	assert.Greater(t, got, 47*time.Hour)
	assert.LessOrEqual(t, got, 48*time.Hour)
}

func TestJobRunnerCancelWithNoActiveRuns(t *testing.T) {
	job := &resources.Job{
		ID: "123",
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": job,
				},
			},
		},
	}

	runner := jobRunner{key: "test", bundle: b, job: job}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().ListRunsAll(mock.Anything, jobs.ListRunsRequest{
		ActiveOnly: true,
		JobId:      123,
	}).Return([]jobs.BaseRun{}, nil)

	jobApi.AssertNotCalled(t, "CancelRun")

	err := runner.Cancel(t.Context(), CancelOptions{})
	require.NoError(t, err)
}

func TestJobRunnerRestart(t *testing.T) {
	for _, jobSettings := range []jobs.JobSettings{
		{},
		{
			Continuous: &jobs.Continuous{
				PauseStatus: jobs.PauseStatusPaused,
			},
		},
	} {
		job := &resources.Job{
			ID:          "123",
			JobSettings: jobSettings,
		}
		b := &bundle.Bundle{
			Config: config.Root{
				Resources: config.Resources{
					Jobs: map[string]*resources.Job{
						"test_job": job,
					},
				},
			},
		}

		runner := jobRunner{key: "test", bundle: b, job: job}

		m := mocks.NewMockWorkspaceClient(t)
		b.SetWorkpaceClient(m.WorkspaceClient)

		ctx := cmdio.MockDiscard(t.Context())

		jobApi := m.GetMockJobsAPI()
		jobApi.EXPECT().ListRunsAll(mock.Anything, jobs.ListRunsRequest{
			ActiveOnly: true,
			JobId:      123,
		}).Return([]jobs.BaseRun{
			{RunId: 1},
			{RunId: 2},
		}, nil)

		// Mock the runner canceling existing job runs.
		mockWait := &jobs.WaitGetRunJobTerminatedOrSkipped[struct{}]{
			Poll: func(time time.Duration, f func(j *jobs.Run)) (*jobs.Run, error) {
				return nil, nil
			},
		}
		jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{
			RunId: 1,
		}).Return(mockWait, nil)
		jobApi.EXPECT().CancelRun(mock.Anything, jobs.CancelRun{
			RunId: 2,
		}).Return(mockWait, nil)

		// Mock the runner triggering a job run
		mockWaitForRun := &jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse]{
			Poll: func(d time.Duration, f func(*jobs.Run)) (*jobs.Run, error) {
				return &jobs.Run{
					State: &jobs.RunState{
						ResultState: jobs.RunResultStateSuccess,
					},
				}, nil
			},
		}
		jobApi.EXPECT().RunNow(mock.Anything, mock.MatchedBy(isRunNowOfJob(123))).Return(mockWaitForRun, nil)

		// Mock the runner getting the job output
		jobApi.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{}).Return(&jobs.Run{}, nil)

		_, err := runner.Restart(ctx, &Options{})
		require.NoError(t, err)
	}
}

func TestJobRunnerRunNoWaitGetRunFails(t *testing.T) {
	job := &resources.Job{
		ID: "123",
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": job,
				},
			},
		},
	}

	runner := jobRunner{key: "test", bundle: b, job: job}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	ctx := cmdio.MockDiscard(t.Context())

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().RunNow(mock.Anything, mock.MatchedBy(isRunNowOfJob(123))).Return(&jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse]{RunId: 456}, nil)

	// Run must surface the error instead of dereferencing the nil run details.
	jobApi.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{
		RunId: 456,
	}).Return(nil, errors.New("transient error"))

	_, err := runner.Run(ctx, &Options{NoWait: true})
	require.ErrorContains(t, err, "transient error")
}

func TestJobRunnerRestartForContinuousUnpausedJobs(t *testing.T) {
	job := &resources.Job{
		ID: "123",
		Continuous: &jobs.Continuous{
			PauseStatus: jobs.PauseStatusUnpaused,
		},
	}
	b := &bundle.Bundle{
		Config: config.Root{
			Resources: config.Resources{
				Jobs: map[string]*resources.Job{
					"test_job": job,
				},
			},
		},
	}

	runner := jobRunner{key: "test", bundle: b, job: job}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	ctx := cmdio.MockDiscard(t.Context())

	jobApi := m.GetMockJobsAPI()

	// The runner should not try and cancel existing job runs for unpaused continuous jobs.
	jobApi.AssertNotCalled(t, "ListRunsAll")
	jobApi.AssertNotCalled(t, "CancelRun")

	// Mock the runner triggering a job run
	mockWaitForRun := &jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse]{
		Poll: func(d time.Duration, f func(*jobs.Run)) (*jobs.Run, error) {
			return &jobs.Run{
				State: &jobs.RunState{
					ResultState: jobs.RunResultStateSuccess,
				},
			}, nil
		},
	}
	jobApi.EXPECT().RunNow(mock.Anything, mock.MatchedBy(isRunNowOfJob(123))).Return(mockWaitForRun, nil)

	// Mock the runner getting the job output
	jobApi.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{}).Return(&jobs.Run{}, nil)

	_, err := runner.Restart(ctx, &Options{})
	require.NoError(t, err)
}

// fakeWaiter returns a waiter whose polls return errs in order, then a finished run. A poll
// listed in progressBeforeFailure reports progress before failing, as a wait does when its
// connection drops after earlier polls succeeded.
func fakeWaiter(errs []error, progressBeforeFailure map[int]bool, timeouts *[]time.Duration) *jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse] {
	return &jobs.WaitGetRunJobTerminatedOrSkipped[jobs.RunNowResponse]{
		RunId: 1,
		Poll: func(timeout time.Duration, onProgress func(*jobs.Run)) (*jobs.Run, error) {
			poll := len(*timeouts)
			*timeouts = append(*timeouts, timeout)
			run := &jobs.Run{RunId: 1}
			if poll < len(errs) {
				if progressBeforeFailure[poll] {
					onProgress(run)
				}
				return nil, errs[poll]
			}
			onProgress(run)
			return run, nil
		},
	}
}

func TestWaitForRunRetries(t *testing.T) {
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	runsGetURL := "https://example.test/api/2.2/jobs/runs/get?run_id=1"
	eof := &url.Error{Op: "Get", URL: runsGetURL, Err: io.ErrUnexpectedEOF}
	connLost := &url.Error{Op: "Get", URL: runsGetURL, Err: errors.New("http2: client connection lost")}
	// The SDK halts with a plain error on the INTERNAL_ERROR life cycle state.
	runFailed := errors.New("failed to reach TERMINATED or SKIPPED, got INTERNAL_ERROR")
	for _, tc := range []struct {
		name                  string
		errs                  []error
		progressBeforeFailure map[int]bool
		wantPolls             int
		wantErr               error
	}{
		{
			name:      "unexpected EOF",
			errs:      []error{eof},
			wantPolls: 2,
		},
		{
			name:      "http2 connection lost",
			errs:      []error{connLost},
			wantPolls: 2,
		},
		{
			name:      "not transient",
			errs:      []error{runFailed},
			wantPolls: 1,
			wantErr:   runFailed,
		},
		{
			name:      "consecutive failures exhaust the budget",
			errs:      []error{eof, eof, eof},
			wantPolls: 3,
			wantErr:   eof,
		},
		{
			name:                  "a successful poll starts the budget over",
			errs:                  []error{eof, eof, eof, eof},
			progressBeforeFailure: map[int]bool{2: true},
			wantPolls:             5,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var timeouts []time.Duration
			progress := 0
			run, err := waitForRun(ctx, fakeWaiter(tc.errs, tc.progressBeforeFailure, &timeouts), nil, func(*jobs.Run) { progress++ }, jobRunTimeout)
			require.Len(t, timeouts, tc.wantPolls)
			// Restarted waits get only what is left of the first one's timeout.
			for i := 1; i < len(timeouts); i++ {
				assert.Less(t, timeouts[i], timeouts[i-1])
			}
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(1), run.RunId)
			assert.Equal(t, 1+len(tc.progressBeforeFailure), progress)
		})
	}
}

func TestWaitForRunWithoutProgressCallback(t *testing.T) {
	// The cancel wait of --restart has no progress callback.
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "1")
	var timeouts []time.Duration
	eof := &url.Error{Op: "Get", URL: "https://example.test/api/2.2/jobs/runs/get?run_id=1", Err: io.ErrUnexpectedEOF}
	_, err := waitForRun(ctx, fakeWaiter([]error{eof}, map[int]bool{0: true}, &timeouts), nil, nil, jobRunTimeout)
	require.NoError(t, err)
	assert.Len(t, timeouts, 2)
}

func TestWaitForRunStopsAtDeadline(t *testing.T) {
	// The retry pause outlasts the whole timeout, so no time is left for a second wait.
	ctx := env.Set(t.Context(), retry.IntervalMsVariable, "20")

	var timeouts []time.Duration
	eof := &url.Error{Op: "Get", URL: "https://example.test/api/2.2/jobs/runs/get?run_id=1", Err: io.ErrUnexpectedEOF}
	_, err := waitForRun(ctx, fakeWaiter([]error{eof, eof}, nil, &timeouts), nil, nil, 10*time.Millisecond)
	assert.Len(t, timeouts, 1)
	assert.EqualError(t, err, "timed out after 10ms waiting for run 1")
}

// isRunNowOfJob matches a run-now request for jobID that carries an idempotency token, which
// bundle run mints for each run.
func isRunNowOfJob(jobID int64) func(jobs.RunNow) bool {
	return func(req jobs.RunNow) bool {
		return req.JobId == jobID && req.IdempotencyToken != ""
	}
}

func TestWaitForRunDeadlineCountsFakePauses(t *testing.T) {
	ctx := env.Set(env.Set(t.Context(), retry.FakeClockVariable, "1"), retry.IntervalMsVariable, "1000")
	// Each wait sees progress, polls for 4s and then loses the connection; with the 1s retry pause,
	// two of them fill the 10s.
	eof := &url.Error{Op: "Get", URL: "https://example.test/api/2.2/jobs/runs/get?run_id=1", Err: io.ErrUnexpectedEOF}
	waits := 0
	poll := func(ctx context.Context, _ time.Duration, onProgress func(*jobs.Run)) (*jobs.Run, error) {
		waits++
		onProgress(&jobs.Run{RunId: 1})
		require.NoError(t, retry.Sleep(ctx, 4*time.Second))
		return nil, eof
	}
	_, err := waitForRun(ctx, fakeWaiter(nil, nil, &[]time.Duration{}), poll, func(*jobs.Run) {}, 10*time.Second)
	assert.EqualError(t, err, "timed out after 10s waiting for run 1")
	assert.Equal(t, 2, waits)
}

func TestJobRunnerLogsFailedTaskTraceWithItsColorsOnlyOnAColorStderr(t *testing.T) {
	b := &bundle.Bundle{}
	runner := jobRunner{key: "test", bundle: b, job: &resources.Job{ID: "123"}}

	m := mocks.NewMockWorkspaceClient(t)
	b.SetWorkpaceClient(m.WorkspaceClient)

	jobApi := m.GetMockJobsAPI()
	jobApi.EXPECT().GetRun(mock.Anything, jobs.GetRunRequest{RunId: 456}).Return(&jobs.Run{
		State: &jobs.RunState{ResultState: jobs.RunResultStateFailed},
		Tasks: []jobs.RunTask{{
			TaskKey: "main\x1b[31m\ttask",
			RunId:   789,
			State:   &jobs.RunState{LifeCycleState: jobs.RunLifeCycleStateInternalError, ResultState: jobs.RunResultStateFailed},
		}},
	}, nil)
	// A notebook's trace is colored. The error can quote a path from the task.
	jobApi.EXPECT().GetRunOutput(mock.Anything, jobs.GetRunOutputRequest{RunId: 789}).Return(&jobs.RunOutput{
		Error:      "Unable to access the notebook \"/a\x1b[2J\x1b[31m\rb\"",
		ErrorTrace: "\x1b[0;31m----\x1b[0m\n\x1b[0;31mValueError\x1b[0m: boom\x1b[2J",
	}, nil)

	// The task key and the error are escaped; the trace keeps only its colors.
	const text = `Task main\u001b[31m\ttask FAILED:` + "\n" + `Unable to access the notebook "/a\u001b[2J\u001b[31m\rb"` + "\n" +
		"----\nValueError: boom" + `\u001b[2J` + "\n\n"
	for _, tc := range []struct {
		name    string
		opts    cmdio.TestOptions
		colored bool
	}{
		{
			name:    "color terminal",
			opts:    cmdio.TestOptions{StderrTTY: true},
			colored: true,
		},
		{
			name: "no color",
			opts: cmdio.TestOptions{StderrTTY: true, NoColor: true},
		},
		{
			name: "redirected",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(nil, io.Discard, &stderr, tc.opts))
			runner.logFailedTasks(ctx, 456)

			// The stderr writer re-encodes SGR for the stream's profile, so the
			// text and the trace's colors are checked separately.
			got := stderr.String()
			assert.Equal(t, text, ansi.Strip(got))
			assert.Equal(t, tc.colored, strings.Contains(got, "31m----"), "trace colors kept: %q", got)
			assert.Equal(t, tc.colored, strings.Contains(got, "\x1b["), "any SGR: %q", got)
		})
	}
}

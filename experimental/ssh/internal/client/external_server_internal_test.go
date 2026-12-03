package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const runComputeID = "1130-215626-abcd1234-cnx"

// fetchSequence returns each result in turn and repeats the last one.
func fetchSequence(results ...error) (func(context.Context) (serverMetadata, error), *int) {
	calls := 0
	return func(context.Context) (serverMetadata, error) {
		r := results[min(calls, len(results)-1)]
		calls++
		if r != nil {
			return serverMetadata{}, r
		}
		return serverMetadata{UserName: "root", Port: 7772, ClusterID: runComputeID}, nil
	}, &calls
}

func runAlive(context.Context) error { return nil }

var notRunningYet = errors.Join(errServerMetadata, errors.New("metadata.json not found"))

func TestWaitForExternalServerRetriesUntilReady(t *testing.T) {
	// A transient network error is retried like "not running yet": it says nothing about the server.
	fetch, calls := fetchSequence(notRunningYet, errors.New("connection reset by peer"), nil)

	got, err := waitForExternalServer(t.Context(), fetch, runAlive, time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Equal(t, runComputeID, got.ClusterID)
	assert.Equal(t, 3, *calls)
}

func TestWaitForExternalServerStopsWhenRunEnds(t *testing.T) {
	fetch, calls := fetchSequence(notRunningYet)
	runEnded := errors.New("run 123 ended: FAILED")

	_, err := waitForExternalServer(t.Context(), fetch, func(context.Context) error { return runEnded }, time.Second, time.Millisecond)

	require.ErrorIs(t, err, runEnded)
	assert.Equal(t, 0, *calls)
}

func TestWaitForExternalServerForbiddenIsFinal(t *testing.T) {
	fetch, calls := fetchSequence(errDriverProxyForbidden)

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, time.Second, time.Millisecond)

	require.ErrorIs(t, err, errDriverProxyForbidden)
	assert.Equal(t, 1, *calls)
}

func TestWaitForExternalServerTimesOut(t *testing.T) {
	fetch, _ := fetchSequence(notRunningYet)

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, 20*time.Millisecond, 5*time.Millisecond)

	require.ErrorIs(t, err, errServerMetadata)
	assert.Contains(t, err.Error(), "did not start within 20ms")
}

func TestWaitForExternalServerBoundsAHungFetch(t *testing.T) {
	// A fetch that only returns when its context ends still can't hold the wait past the timeout.
	hung := func(ctx context.Context) (serverMetadata, error) {
		<-ctx.Done()
		return serverMetadata{}, ctx.Err()
	}

	_, err := waitForExternalServer(t.Context(), hung, runAlive, 20*time.Millisecond, time.Hour)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "did not start within 20ms")
}

func TestWaitForExternalServerKeepsTheCauseWhenTheDeadlineCutsAFetch(t *testing.T) {
	// The first poll finds no metadata; the second hangs until the deadline. The error names
	// the first poll's cause, not the deadline that cut the second one off.
	calls := 0
	fetch := func(ctx context.Context) (serverMetadata, error) {
		calls++
		if calls == 1 {
			return serverMetadata{}, notRunningYet
		}
		<-ctx.Done()
		return serverMetadata{}, ctx.Err()
	}

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, 50*time.Millisecond, time.Millisecond)

	require.ErrorIs(t, err, errServerMetadata)
	assert.NotErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "metadata.json not found")
}

func TestWaitForExternalServerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	fetch, _ := fetchSequence(notRunningYet)
	check := func(context.Context) error { cancel(); return nil }

	_, err := waitForExternalServer(ctx, fetch, check, time.Hour, time.Minute)

	require.ErrorIs(t, err, context.Canceled)
}

func TestValidateExternalServer(t *testing.T) {
	// The server-job settings (max clients, server timeout, shutdown delay) are left unset: they
	// don't apply to an externally started server, so Validate doesn't check them.
	valid := func() ClientOptions {
		return ClientOptions{ConnectionName: "air-run-1", ExternalServerCheck: runAlive, ExternalServerTimeout: time.Hour}
	}
	opts := valid()
	require.NoError(t, opts.Validate())

	tests := []struct {
		name    string
		modify  func(*ClientOptions)
		wantErr string
	}{
		{
			name:    "cluster",
			modify:  func(o *ClientOptions) { o.ConnectionName = ""; o.ClusterID = "0123-456789-abcdefgh" },
			wantErr: "--cluster cannot be used with an externally started SSH server, use --name",
		},
		{
			name:    "no name",
			modify:  func(o *ClientOptions) { o.ConnectionName = "" },
			wantErr: "an externally started SSH server needs --name",
		},
		{
			name:    "no timeout",
			modify:  func(o *ClientOptions) { o.ExternalServerTimeout = 0 },
			wantErr: "needs a positive ExternalServerTimeout",
		},
		{
			name:    "accelerator",
			modify:  func(o *ClientOptions) { o.Accelerator = "GPU_1xA10" },
			wantErr: "--accelerator cannot be used",
		},
		{
			name:    "usage policy",
			modify:  func(o *ClientOptions) { o.UsagePolicyID = "pol-1" },
			wantErr: "--usage-policy-id cannot be used",
		},
		{
			name:    "keep detached",
			modify:  func(o *ClientOptions) { o.KeepDetachedProcesses = true },
			wantErr: "--keep-detached-processes cannot be used",
		},
		{
			name:    "environment version",
			modify:  func(o *ClientOptions) { o.EnvironmentVersion = 4 },
			wantErr: "--environment-version cannot be used",
		},
		{
			name:    "base environment",
			modify:  func(o *ClientOptions) { o.BaseEnvironment = "/env.yaml" },
			wantErr: "--base-environment cannot be used",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := valid()
			tt.modify(&opts)
			assert.ErrorContains(t, opts.Validate(), tt.wantErr)
		})
	}
}

func TestIsNotConnected(t *testing.T) {
	waitFailed := notConnectedError{errors.New("the SSH server did not start within 1h0m0s")}

	assert.True(t, IsNotConnected(waitFailed))
	assert.True(t, IsNotConnected(fmt.Errorf("air ssh: %w", waitFailed)))
	assert.False(t, IsNotConnected(errors.New("ssh exited with status 255")))
	// The original error stays reachable and its message unchanged.
	assert.EqualError(t, waitFailed, "the SSH server did not start within 1h0m0s")
}

func TestSpawnSSHClientDoesNotReportAStartWhenSSHNeverRuns(t *testing.T) {
	// An empty PATH has no ssh, so the process fails to start and no session began.
	t.Setenv("PATH", t.TempDir())
	opts := ClientOptions{ConnectionName: "air-ssh-0123456789abcdef", AdditionalArgs: []string{"true"}}
	started := false

	err := spawnSSHClient(t.Context(), nil, "user", "key", "known_hosts", 7772, runComputeID, opts, func() { started = true })

	require.Error(t, err)
	assert.False(t, started)
}

func TestSpawnSSHClientReportsAStartWhenSSHExitsNonZero(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake ssh")
	}
	// ssh also exits 255 when a session that ran drops. It started, so the session counts as
	// started and Run doesn't mark the error as not connected: the run may hold the user's work.
	// The fake reports a host key failure, whose hint needs no workspace call.
	ctx := cmdio.MockDiscard(t.Context())
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\necho 'Host key verification failed.' >&2\nexit 255\n"), 0o755))
	t.Setenv("PATH", dir)
	opts := ClientOptions{ConnectionName: "air-ssh-0123456789abcdef", AdditionalArgs: []string{"true"}}
	started := false

	err := spawnSSHClient(ctx, nil, "user", "key", "known_hosts", 7772, runComputeID, opts, func() { started = true })

	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	assert.Equal(t, 255, exitErr.ExitCode())
	assert.True(t, started)
}

func TestRunMarksAFailureBeforeASessionAsNotConnected(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	// The first workspace call after the local checks, which an external server skips.
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(nil, errors.New("unavailable"))
	opts := ClientOptions{ConnectionName: "air-run-1", ExternalServerCheck: runAlive, ExternalServerTimeout: time.Hour}

	err := Run(ctx, m.WorkspaceClient, opts)

	require.ErrorContains(t, err, "unavailable")
	assert.True(t, IsNotConnected(err))
}

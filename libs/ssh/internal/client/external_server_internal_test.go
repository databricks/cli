package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/ssh/keys"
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

func TestIsNotConnected(t *testing.T) {
	waitFailed := notConnectedError{errors.New("the SSH server did not start within 1h0m0s")}

	assert.True(t, IsNotConnected(waitFailed))
	assert.True(t, IsNotConnected(fmt.Errorf("air ssh: %w", waitFailed)))
	assert.False(t, IsNotConnected(errors.New("ssh exited with status 255")))
	// The original error stays reachable and its message unchanged.
	assert.EqualError(t, waitFailed, "the SSH server did not start within 1h0m0s")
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

func TestRunReuseKeysWithoutSavedPairFailsBeforeGeneratingKeys(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	m := mocks.NewMockWorkspaceClient(t)
	// The scope name is the only workspace call before the saved pair is read. Any call that
	// creates or reads secrets would fail the mock.
	m.GetMockCurrentUserAPI().EXPECT().Me(mock.Anything, iam.MeRequest{}).Return(&iam.User{UserName: "me@example.com"}, nil)
	keysDir := t.TempDir()
	opts := ClientOptions{
		ConnectionName:        "air-run-1",
		ExternalServerCheck:   runAlive,
		ExternalServerTimeout: time.Hour,
		ReuseKeys:             true,
		SSHKeysDir:            keysDir,
	}

	err := Run(ctx, m.WorkspaceClient, opts)

	require.ErrorContains(t, err, "no SSH key for air-run-1")
	require.ErrorContains(t, err, "reconnect from the machine that started the session")
	assert.True(t, IsNotConnected(err))
	entries, readErr := os.ReadDir(keysDir)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "no key pair is written")
}

func TestReadSavedKeyPair(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "air-run-1")

	_, _, err := readSavedKeyPair("air-run-1", keyPath)
	require.ErrorContains(t, err, "reconnect from the machine that started the session")

	require.NoError(t, keys.SaveSSHKeyPair(keyPath, []byte("saved-private"), []byte("saved-public")))
	privateKey, publicKey, err := readSavedKeyPair("air-run-1", keyPath)
	require.NoError(t, err)
	assert.Equal(t, "saved-private", string(privateKey))
	assert.Equal(t, "saved-public", string(publicKey))
}

func TestValidateReuseKeysNeedsExternalServer(t *testing.T) {
	opts := ClientOptions{ConnectionName: "air-run-1", ReuseKeys: true}

	require.ErrorContains(t, opts.Validate(), "ReuseKeys needs ExternalServerCheck")

	opts.ExternalServerCheck = runAlive
	opts.ExternalServerTimeout = time.Hour
	require.NoError(t, opts.Validate())
}

func TestValidateExternalServer(t *testing.T) {
	valid := func() ClientOptions {
		return ClientOptions{ConnectionName: "air-run-1", ExternalServerCheck: runAlive, ExternalServerTimeout: time.Hour}
	}
	opts := valid()
	// The server-job settings (max clients, server timeout) are unset: they don't apply.
	require.NoError(t, opts.Validate())

	tests := []struct {
		name    string
		modify  func(*ClientOptions)
		wantErr string
	}{
		{
			name:    "cluster",
			modify:  func(o *ClientOptions) { o.ConnectionName = ""; o.ClusterID = "0123-456789-abcdefgh" },
			wantErr: "needs a connection name and no cluster",
		},
		{
			name:    "no name",
			modify:  func(o *ClientOptions) { o.ConnectionName = "" },
			wantErr: "needs a connection name and no cluster",
		},
		{
			name:    "bad name",
			modify:  func(o *ClientOptions) { o.ConnectionName = "my conn" },
			wantErr: "must consist of letters",
		},
		{
			name:    "bad IDE",
			modify:  func(o *ClientOptions) { o.IDE = "vim" },
			wantErr: "invalid IDE value",
		},
		{
			name:    "no timeout",
			modify:  func(o *ClientOptions) { o.ExternalServerTimeout = 0 },
			wantErr: "needs a positive ExternalServerTimeout",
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

func TestSSHRan(t *testing.T) {
	// This test binary, rerun to exit 255 as ssh does when a session that ran drops.
	if os.Getenv("SSH_RAN_TEST_EXIT") != "" {
		os.Exit(255)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSSHRan$")
	cmd.Env = append(os.Environ(), "SSH_RAN_TEST_EXIT=1")
	exited := cmd.Run()
	require.Error(t, exited)

	assert.True(t, sshRan(nil))
	assert.True(t, sshRan(exited))
	// ssh never started (not on PATH), or the ProxyCommand couldn't be built: nobody connected.
	assert.False(t, sshRan(&exec.Error{Name: "ssh", Err: exec.ErrNotFound}))
	assert.False(t, sshRan(errors.New("failed to generate ProxyCommand")))
}

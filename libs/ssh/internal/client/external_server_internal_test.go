package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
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

func runAlive(context.Context) (string, error) { return "", nil }

func ignoreStatus(string) {}

var notRunningYet = errors.Join(errServerMetadata, errors.New("metadata.json not found"))

func TestWaitForExternalServerRetriesUntilReady(t *testing.T) {
	// A transient network error is retried like "not running yet": it says nothing about the server.
	fetch, calls := fetchSequence(notRunningYet, errors.New("connection reset by peer"), nil)

	got, err := waitForExternalServer(t.Context(), fetch, runAlive, ignoreStatus, time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Equal(t, runComputeID, got.ClusterID)
	assert.Equal(t, 3, *calls)
}

func TestWaitForExternalServerStopsWhenRunEnds(t *testing.T) {
	fetch, calls := fetchSequence(notRunningYet)
	runEnded := errors.New("run 123 ended: FAILED")

	_, err := waitForExternalServer(t.Context(), fetch, func(context.Context) (string, error) { return "", runEnded }, ignoreStatus, time.Second, time.Millisecond)

	require.ErrorIs(t, err, runEnded)
	assert.Equal(t, 0, *calls)
}

func TestWaitForExternalServerForbiddenIsFinal(t *testing.T) {
	fetch, calls := fetchSequence(errDriverProxyForbidden)

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, ignoreStatus, time.Second, time.Millisecond)

	require.ErrorIs(t, err, errDriverProxyForbidden)
	assert.Equal(t, 1, *calls)
}

func TestWaitForExternalServerTimesOut(t *testing.T) {
	fetch, _ := fetchSequence(notRunningYet)

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, ignoreStatus, 20*time.Millisecond, 5*time.Millisecond)

	require.ErrorIs(t, err, errServerMetadata)
	assert.Contains(t, err.Error(), "did not start within 20ms")
}

func TestWaitForExternalServerBoundsAHungFetch(t *testing.T) {
	// A fetch that only returns when its context ends still can't hold the wait past the timeout.
	hung := func(ctx context.Context) (serverMetadata, error) {
		<-ctx.Done()
		return serverMetadata{}, ctx.Err()
	}

	_, err := waitForExternalServer(t.Context(), hung, runAlive, ignoreStatus, 20*time.Millisecond, time.Hour)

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

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, ignoreStatus, 50*time.Millisecond, time.Millisecond)

	require.ErrorIs(t, err, errServerMetadata)
	assert.NotErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "metadata.json not found")
}

func TestWaitForExternalServerShowsTheCheckStatus(t *testing.T) {
	fetch, _ := fetchSequence(notRunningYet, notRunningYet, notRunningYet, nil)
	statuses := []string{"Waiting for compute...", "Waiting for compute...", "", ""}
	check := func(context.Context) (string, error) {
		status := statuses[0]
		statuses = statuses[1:]
		return status, nil
	}
	var shown []string
	update := func(s string) { shown = append(shown, s) }

	_, err := waitForExternalServer(t.Context(), fetch, check, update, time.Second, time.Millisecond)

	require.NoError(t, err)
	// Once the check has no status, the default text applies.
	assert.Equal(t, []string{"Waiting for compute...", "Waiting for compute...", "Waiting for the SSH server to start..."}, shown)
}

func TestWaitStatusUpdaterPrintsEachNewStatusWithoutATerminal(t *testing.T) {
	// With no terminal the spinner shows nothing, so each new status is its own line.
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &out, &out, cmdio.TestOptions{}))
	var spun []string
	update := waitStatusUpdater(ctx, func(s string) { spun = append(spun, s) })

	for _, s := range []string{"Waiting for compute...", "Waiting for compute...", "Waiting for the SSH server to start..."} {
		update(s)
	}

	assert.Empty(t, spun)
	assert.Equal(t, "Waiting for compute...\nWaiting for the SSH server to start...\n", out.String())
}

func TestWaitStatusUpdaterUpdatesTheSpinnerOnATerminal(t *testing.T) {
	var out bytes.Buffer
	ctx := cmdio.InContext(t.Context(), cmdio.NewTestIOWith(strings.NewReader(""), &out, &out, cmdio.TestOptions{PromptSupported: true}))
	var spun []string
	update := waitStatusUpdater(ctx, func(s string) { spun = append(spun, s) })

	update("Waiting for compute...")
	update("Waiting for compute...")

	// A repeated status updates the spinner once.
	assert.Equal(t, []string{"Waiting for compute..."}, spun)
	assert.Empty(t, out.String())
}

func TestWaitForExternalServerShowsNothingWhenTheServerIsUp(t *testing.T) {
	// A reconnect finds its server on the first fetch: there is no wait to describe.
	fetch, _ := fetchSequence(nil)
	var shown []string

	_, err := waitForExternalServer(t.Context(), fetch, runAlive, func(s string) { shown = append(shown, s) }, time.Second, time.Millisecond)

	require.NoError(t, err)
	assert.Empty(t, shown)
}

func TestWaitForExternalServerTimeoutNamesTheLastStatus(t *testing.T) {
	// A wait that times out while the run waits for compute says so, not only that SSH failed.
	fetch, _ := fetchSequence(notRunningYet)
	waiting := func(context.Context) (string, error) { return "Waiting for compute...", nil }

	_, err := waitForExternalServer(t.Context(), fetch, waiting, ignoreStatus, 20*time.Millisecond, 5*time.Millisecond)

	require.Error(t, err)
	// The status's on-screen "..." is dropped mid-sentence.
	assert.Contains(t, err.Error(), "did not start within 20ms (last status: Waiting for compute):")
}

func TestWaitForExternalServerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	fetch, _ := fetchSequence(notRunningYet)
	check := func(context.Context) (string, error) { cancel(); return "", nil }

	_, err := waitForExternalServer(ctx, fetch, check, ignoreStatus, time.Hour, time.Minute)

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
	// The first workspace calls after the local checks, which an external server skips: the
	// current-user read on identity/me and its SCIM /Me fallback, both denied.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, []string{"/api/2.0/identity/me", "/api/2.0/preview/scim/v2/Me"}, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error_code":"PERMISSION_DENIED","message":"unavailable"}`))
	}))
	t.Cleanup(srv.Close)
	m := newProxyModeTestClient(t, srv)
	opts := ClientOptions{ConnectionName: "air-run-1", ExternalServerCheck: runAlive, ExternalServerTimeout: time.Hour}

	err := Run(ctx, m.WorkspaceClient, opts)

	require.ErrorContains(t, err, "unavailable")
	assert.True(t, IsNotConnected(err))
}

// A reconnect's server authorized the pair its session stored, so the reconnect never creates
// the scope: a missing scope fails before any key is generated or written.
func TestRunExternalServerNeverCreatesTheKeysScope(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/2.0/identity/me", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"user":{"user_id":"1","username":"me@example.com","account_user_status":"ACTIVE"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m := newProxyModeTestClient(t, srv)
	m.GetMockSecretsAPI().EXPECT().ListScopesAll(mock.Anything).Return(nil, nil)
	keysDir := t.TempDir()
	opts := ClientOptions{
		ConnectionName:        "air-run-1",
		ExternalServerCheck:   runAlive,
		ExternalServerTimeout: time.Hour,
		SSHKeysDir:            keysDir,
		// A reconnect: its server already runs, with the keys its session stored.
		ServerVersion: "0.290.0",
		Reconnect:     true,
	}

	err := Run(ctx, m.WorkspaceClient, opts)

	require.ErrorContains(t, err, "is missing from the list of secret scopes")
	assert.True(t, IsNotConnected(err))
	entries, readErr := os.ReadDir(keysDir)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "no key pair is written")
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

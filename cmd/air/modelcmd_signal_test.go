//go:build unix

package aircmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/databricks-sdk-go/service/serving"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sigtermOn serves next, and sends the test process a SIGTERM on the first request
// that trigger matches. The trigger must be a request the command sends itself:
// those come after it started listening for the signal. One the workspace client
// sends while it is set up comes before, and the command would miss the signal.
func sigtermOn(t *testing.T, next http.Handler, trigger func(*http.Request) bool) *httptest.Server {
	// Caught here as well, the signal doesn't kill the test binary when the command
	// isn't listening for it: the command then runs into its --timeout, and the
	// test fails on the error code.
	guard := make(chan os.Signal, 1)
	signal.Notify(guard, syscall.SIGTERM)
	t.Cleanup(func() { signal.Stop(guard) })
	var sent atomic.Bool
	sigterm := sync.OnceFunc(func() {
		sent.Store(true)
		assert.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM))
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The signal cancels the command's context, which closes the connection of a
		// request in flight, this one included, and a body still on its way then
		// fails next's read with unexpected EOF. Reading the body here first keeps
		// next from seeing that; a read cut short after the signal is the command
		// stopping, not a failure.
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			if !sent.Load() {
				assert.NoError(t, err)
			}
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if trigger(r) {
			sigterm()
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRegisterEndsOnSIGTERMSayingToRegisterAgain(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	fake.statuses = []string{statusInProgress}
	// The signal comes with the first status check, once the version is registered: one
	// that came with the register request could beat its answer, and then the error
	// names no version.
	srv := sigtermOn(t, fake, func(r *http.Request) bool { return r.URL.Path == stagingStatusPath })

	// The copy never ends, so only the signal ends the command before --timeout.
	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "timeout", "10s")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INTERRUPTED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Equal(t, "air models register was interrupted while registering version 3 of main.models.qwen, which stays pending and can't be served. Run the command again to register a new version.", got.Error.Message)
}

func TestServeEndsOnSIGTERMWithTheCommandToContinue(t *testing.T) {
	endpoints := newFakeEndpoints(t, nil)
	endpoints.finalState = serving.EndpointState{Ready: serving.EndpointStateReadyNotReady, ConfigUpdate: serving.EndpointStateConfigUpdateInProgress}
	fake := &fakeServing{endpoints: endpoints, mlmodel: commandMLmodel}
	// The signal comes with the request that creates the endpoint: before it,
	// nothing has changed and there is nothing to continue.
	srv := sigtermOn(t, fake, func(r *http.Request) bool {
		return r.Method == http.MethodPost && r.URL.Path == "/api/2.0/serving-endpoints"
	})

	// The endpoint never becomes ready, so only the signal ends the command before --timeout.
	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true", "timeout", "10s")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INTERRUPTED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Contains(t, got.Error.Message, "air serve was interrupted while serving on endpoint qwen-chat. Any update it started keeps going; to continue, run:\n  databricks air serve -f ")
	assert.Contains(t, got.Error.Message, " --model-version 4 --watch --timeout 10s -o json")
}

// An interrupt after a poll names what the wait last saw of the version, and its logs.
func TestServeInterruptedAfterAPollSaysWhatItLastSaw(t *testing.T) {
	endpoints := newFakeEndpoints(t, ownUpdateEndpoint("qwen-4", creatingState, 0))
	fake := &fakeServing{endpoints: endpoints, mlmodel: commandMLmodel}
	// The first read is the one serve makes before waiting, the second is the first poll,
	// which the wait sees; the signal comes with the third, so the poll's state is known.
	var reads atomic.Int32
	srv := sigtermOn(t, fake, func(r *http.Request) bool {
		return r.Method == http.MethodGet && r.URL.Path == "/api/2.0/serving-endpoints/qwen-chat" && reads.Add(1) == 3
	})

	var buf bytes.Buffer
	err := runServeCmd(t, flags.OutputJSON, &buf, srv.URL, minimalServeConfig, "watch", "true", "timeout", "10s")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INTERRUPTED", got.Error.Code)
	assert.Contains(t, got.Error.Message, "air serve was interrupted while serving on endpoint qwen-chat. Any update it started keeps going. Last seen: endpoint NOT_READY, IN_PROGRESS. Version 4 of main.models.qwen: Deploying served entities.\nTo read the service logs, run:\n  databricks serving-endpoints logs qwen-chat qwen-4\nTo read the build logs, run:\n  databricks serving-endpoints build-logs qwen-chat qwen-4\nTo continue, run:\n  databricks air serve -f ")
}

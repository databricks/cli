//go:build unix

package aircmd

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"sync"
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
	sigterm := sync.OnceFunc(func() { assert.NoError(t, syscall.Kill(syscall.Getpid(), syscall.SIGTERM)) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if trigger(r) {
			sigterm()
		}
		next.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRegisterEndsOnSIGTERMWithTheCommandToContinue(t *testing.T) {
	fake := newFakeModelServing(t, stagingInProgress)
	fake.statuses = []string{statusInProgress}
	srv := sigtermOn(t, fake, func(r *http.Request) bool { return r.URL.Path == registerModelPackagePath })

	// The copy never ends, so only the signal ends the command before --timeout.
	var buf bytes.Buffer
	err := runRegisterCmd(t, flags.OutputJSON, &buf, srv.URL, commandRegisterConfig, "idempotency-key", "key-1", "timeout", "10s")
	require.ErrorIs(t, err, root.ErrAlreadyPrinted)
	var got errorEnvelope
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "INTERRUPTED", got.Error.Code)
	assert.True(t, got.Error.Retryable)
	assert.Contains(t, got.Error.Message, "air models register was interrupted while registering a version of main.models.qwen.")
	assert.Contains(t, got.Error.Message, " --idempotency-key key-1 --timeout 10s -o json")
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

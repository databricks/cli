package aircmd

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/filer"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testSubmitPath = "/api/2.2/jobs/runs/submit"
	testCancelPath = "/api/2.2/jobs/runs/cancel"
	testRunID      = 4242
	testCommandRun = "/Workspace/Users/user@example.com/.air/cli_launch/exp/run_0123456789abcdef"
)

// recordingWriter records every Write in call order. failName, if set, makes that write fail.
type recordingWriter struct {
	mu       sync.Mutex
	writes   []string
	failName string
}

func (r *recordingWriter) Mkdir(context.Context, string) error { return nil }

func (r *recordingWriter) Write(_ context.Context, name string, _ io.Reader, _ ...filer.WriteMode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == r.failName {
		return errors.New("injected upload failure for " + name)
	}
	r.writes = append(r.writes, name)
	return nil
}

// stagingWriter runs write for each upload, so a test decides which uploads fail, and when. Each
// mkdir and upload is logged to log, if set, in call order.
type stagingWriter struct {
	log   *eventLog
	write func(ctx context.Context, name string) error
}

func (s *stagingWriter) Mkdir(_ context.Context, name string) error {
	if s.log != nil {
		s.log.add("mkdir " + name)
	}
	return nil
}

func (s *stagingWriter) Write(ctx context.Context, name string, _ io.Reader, _ ...filer.WriteMode) error {
	if s.log != nil {
		s.log.add("upload " + name)
	}
	if s.write == nil {
		return nil
	}
	return s.write(ctx, name)
}

func launchItems() []uploadItem {
	return []uploadItem{
		{name: "training_config.yaml", data: []byte("a")},
		{name: "hyperparameters.yaml", data: []byte("b")},
		{name: "env_vars.json", data: []byte("c")},
		{name: "secret_env_vars.json", data: []byte("d")},
		{name: "command.sh", data: []byte("e")},
		{name: "worker/env_vars.json", data: []byte("f")},
		{name: "worker/command.sh", data: []byte("g")},
	}
}

// useTempSubmitFirstCache points the capability cache at a file in a test directory and the clock
// at now, for the duration of the test. The real user cache is never touched.
func useTempSubmitFirstCache(t *testing.T, now *time.Time) {
	t.Helper()
	cacheFile := filepath.Join(t.TempDir(), "submit-first.json")
	savedFile, savedNow := submitFirstCacheFile, submitFirstNow
	submitFirstCacheFile = func() string { return cacheFile }
	submitFirstNow = func() time.Time { return *now }
	t.Cleanup(func() {
		submitFirstCacheFile = savedFile
		submitFirstNow = savedNow
	})
}

func TestSubmitFirstCapabilityTTL(t *testing.T) {
	now := time.Now()
	useTempSubmitFirstCache(t, &now)
	host := "https://ttl-test.example.com"

	assert.False(t, submitFirstAdvertised(host), "an unknown host must not speculate")

	recordSubmitFirstCapability(host, true)
	now = now.Add(submitFirstCapabilityTTL - time.Second)
	assert.True(t, submitFirstAdvertised(host))
	now = now.Add(time.Second)
	assert.False(t, submitFirstAdvertised(host), "an entry at the TTL is stale")

	recordSubmitFirstCapability(host, false)
	assert.False(t, submitFirstAdvertised(host), "a response without the capability turns speculation off")

	other := "https://other-host.example.com"
	recordSubmitFirstCapability(other, true)
	assert.False(t, submitFirstAdvertised(host), "one host's capability never applies to another")
}

func TestSubmitFirstRejectsFutureDatedEntry(t *testing.T) {
	now := time.Now()
	useTempSubmitFirstCache(t, &now)
	host := "https://future-test.example.com"

	recordSubmitFirstCapability(host, true)
	// The clock moved back, so the entry looks written in the future.
	now = now.Add(-time.Minute)
	assert.False(t, submitFirstAdvertised(host), "a future-dated entry must not speculate")
}

func TestNoteSubmitFirstCapabilityWritesOnlyWithOptIn(t *testing.T) {
	now := time.Now()
	useTempSubmitFirstCache(t, &now)
	host := "https://opt-in-test.example.com"
	cacheFile := submitFirstCacheFile()

	noteSubmitFirstCapability(t.Context(), host, true)
	_, err := os.Stat(cacheFile)
	assert.ErrorIs(t, err, fs.ErrNotExist, "without the opt-in, validate must not write the cache")

	on := env.Set(t.Context(), speculativeSubmitEnv, "true")
	noteSubmitFirstCapability(on, host, true)
	assert.True(t, submitFirstAdvertised(host))
}

func TestSplitCommandScriptsKeepsEveryCommandSeparate(t *testing.T) {
	others, commands := splitCommandScripts(launchItems())

	var otherNames, commandNames []string
	for _, item := range others {
		otherNames = append(otherNames, item.name)
	}
	for _, item := range commands {
		commandNames = append(commandNames, item.name)
	}
	assert.Equal(t, []string{"training_config.yaml", "hyperparameters.yaml", "env_vars.json", "secret_env_vars.json", "worker/env_vars.json"}, otherNames)
	assert.Equal(t, []string{"command.sh", "worker/command.sh"}, commandNames)
}

func TestUploadCommandLastWritesEveryCommandScriptAfterAllOtherFiles(t *testing.T) {
	w := &recordingWriter{}
	require.NoError(t, uploadCommandLast(t.Context(), w, launchItems()))

	require.Len(t, w.writes, 7)
	// Every command.sh is written only after all other launch files succeeded.
	for i, name := range w.writes {
		if strings.HasSuffix(name, "command.sh") {
			assert.GreaterOrEqual(t, i, 5, "%s was written before another launch file", name)
		}
	}
}

func TestUploadCommandLastNeverWritesCommandScriptWhenAnotherFileFails(t *testing.T) {
	// A failed env-file upload must leave the dir without command.sh, so the server's
	// "command.sh exists" check cannot pass for a partial dir.
	w := &recordingWriter{failName: "env_vars.json"}
	err := uploadCommandLast(t.Context(), w, launchItems())
	require.Error(t, err)

	for _, name := range w.writes {
		assert.NotEqual(t, "command.sh", name)
		assert.NotEqual(t, "worker/command.sh", name)
	}
}

func TestUploadArtifactsStillWritesEverything(t *testing.T) {
	w := &recordingWriter{}
	require.NoError(t, uploadArtifacts(t.Context(), w, launchItems()))
	assert.Len(t, w.writes, 7)
}

func TestCanSpeculateNeedsTheServerWaitPath(t *testing.T) {
	now := time.Now()
	useTempSubmitFirstCache(t, &now)
	w := &databricks.WorkspaceClient{Config: &config.Config{Host: "https://can-speculate.example.com"}}
	recordSubmitFirstCapability(w.Config.Host, true)
	on := env.Set(t.Context(), speculativeSubmitEnv, "true")
	base := &runConfig{}

	// Default base: the server waits for this path.
	assert.True(t, canSpeculate(on, w, base, "", testCommandRun+"/command.sh"))
	assert.False(t, canSpeculate(t.Context(), w, base, "", testCommandRun+"/command.sh"), "opt-in is off by default")
	assert.False(t, canSpeculate(on, w, base, "caller-key", testCommandRun+"/command.sh"), "a caller idempotency key uses the normal order")
	assert.False(t, canSpeculate(on, w, &runConfig{IdempotencyToken: new("caller-key")}, "", testCommandRun+"/command.sh"), "a configured idempotency token uses the normal order")
	assert.False(t, canSpeculate(on, w, &runConfig{CodeSource: &codeSourceConfig{Snapshot: &snapshotSourceConfig{}}}, "", testCommandRun+"/command.sh"), "a code snapshot uses the normal order")

	recordSubmitFirstCapability(w.Config.Host, false)
	assert.False(t, canSpeculate(on, w, base, "", testCommandRun+"/command.sh"), "a server without the wait uses the normal order")
}

func TestCanSpeculateRejectsANonDefaultUserBase(t *testing.T) {
	now := time.Now()
	useTempSubmitFirstCache(t, &now)
	w := &databricks.WorkspaceClient{Config: &config.Config{Host: "https://non-default-base.example.com"}}
	recordSubmitFirstCapability(w.Config.Host, true)
	on := env.Set(t.Context(), speculativeSubmitEnv, "true")

	// The launch dir comes from the same resolution the submit uses, with the workspace dir
	// overridden. A base outside /Workspace/Users/ is one the server does not wait for.
	for _, tc := range []struct {
		base string
		want bool
	}{
		{base: "/Workspace/Users/user@example.com", want: true},
		{base: "/Workspace/Shared/team", want: false},
		{base: "/Workspace/Repos/user@example.com", want: false},
	} {
		ctx := env.Set(on, airio.UserWorkspaceDirEnv, tc.base)
		_, _, commandPath, err := prospectiveLaunchPaths(ctx, w, &runConfig{})
		require.NoError(t, err)
		assert.Equal(t, tc.want, canSpeculate(ctx, w, &runConfig{}, "", commandPath), "base %s", tc.base)
	}
}

// fakeAirServer answers the calls a submit makes: config:validate, jobs submit and jobs cancel. It
// records each call in the shared event log, in order.
type fakeAirServer struct {
	log           *eventLog
	validate      string
	submitted     chan struct{}
	markSubmitted func()

	mu      sync.Mutex
	cancels []string
}

// eventLog is the order of the calls a test cares about: launch dir, validation, submit, cancel,
// and each upload.
type eventLog struct {
	mu     sync.Mutex
	events []string
}

func (l *eventLog) add(event string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *eventLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (l *eventLog) index(event string) int {
	for i, e := range l.snapshot() {
		if e == event {
			return i
		}
	}
	return -1
}

func (l *eventLog) count(event string) int {
	n := 0
	for _, e := range l.snapshot() {
		if e == event {
			n++
		}
	}
	return n
}

func newFakeAirServer(t *testing.T, validateBody string) (*databricks.WorkspaceClient, *fakeAirServer) {
	t.Helper()
	fs := &fakeAirServer{validate: validateBody, submitted: make(chan struct{}), log: &eventLog{}}
	fs.markSubmitted = sync.OnceFunc(func() { close(fs.submitted) })
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		// The SDK fetches host metadata first; that is not one of the recorded calls.
		if strings.HasPrefix(r.URL.Path, "/.well-known/") {
			rw.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		rw.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case validateConfigPath:
			fs.log.add("validate")
			_, _ = rw.Write([]byte(fs.validate))
		case testSubmitPath:
			fs.log.add("submit")
			fs.markSubmitted()
			_, _ = rw.Write([]byte(`{"run_id":4242}`))
		case testCancelPath:
			fs.log.add("cancel")
			fs.mu.Lock()
			fs.cancels = append(fs.cancels, string(body))
			fs.mu.Unlock()
			_, _ = rw.Write([]byte("{}"))
		default:
			rw.WriteHeader(http.StatusNotFound)
			_, _ = rw.Write([]byte(`{"error_code":"NOT_FOUND","message":"no such endpoint in the fake"}`))
		}
	}))
	t.Cleanup(srv.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "dapi-test"})
	require.NoError(t, err)
	return w, fs
}

// awaitSubmitted waits for the fake server to see the submit, or fails the test.
func awaitSubmitted(t *testing.T, fs *fakeAirServer) {
	t.Helper()
	select {
	case <-fs.submitted:
	case <-time.After(10 * time.Second):
		t.Fatal("the run was never submitted")
	}
}

func (fs *fakeAirServer) cancelBodies() []string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return append([]string(nil), fs.cancels...)
}

// recordingStageWriter is a stagingWriter that logs each mkdir and upload to the event log.
func recordingStageWriter(log *eventLog, write func(ctx context.Context, name string) error) *stagingWriter {
	return &stagingWriter{log: log, write: write}
}

// testRunConfig is the smallest config the submit payload builds from: it needs a compute block.
func testRunConfig() *runConfig {
	return &runConfig{Compute: &computeConfig{AcceleratorType: "GPU_8xH100", NumAccelerators: 16}}
}

// submitCommandPath is the command.sh of a launch dir the server waits for.
const submitCommandPath = testCommandRun + "/command.sh"

func TestSpeculativeSubmitHappyPathCreatesDirFirstAndValidatesBeforeSubmit(t *testing.T) {
	w, fs := newFakeAirServer(t, `{}`)
	writer := recordingStageWriter(fs.log, nil)

	runID, runURL, err := submitWorkloadSpeculative(t.Context(), w, testRunConfig(), writer, launchItems(), submitCommandPath, nil, nil, false)
	require.NoError(t, err)
	assert.Equal(t, int64(testRunID), runID)
	assert.Contains(t, runURL, "4242")

	// The launch dir exists before the submit, the config validates before the submit, and the
	// uploads run alongside the submit rather than before it.
	assert.Equal(t, 1, fs.log.count("submit"))
	assert.Equal(t, 0, fs.log.count("cancel"))
	assert.Less(t, fs.log.index("mkdir ."), fs.log.index("submit"), "the launch dir must exist before submit")
	assert.Less(t, fs.log.index("validate"), fs.log.index("submit"), "validation must come before submit")
	assert.Empty(t, fs.cancelBodies())
}

func TestSpeculativeSubmitNeverSubmitsAnInvalidConfig(t *testing.T) {
	w, fs := newFakeAirServer(t, `{"errors":[{"path":"compute","message":"bad compute","code":"INVALID"}]}`)
	writer := recordingStageWriter(fs.log, nil)

	_, _, err := submitWorkloadSpeculative(t.Context(), w, testRunConfig(), writer, launchItems(), submitCommandPath, nil, nil, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad compute")
	assert.Equal(t, 0, fs.log.count("submit"), "an invalid config must never create a run")
	assert.Empty(t, fs.cancelBodies())
}

func TestSpeculativeSubmitCancelsTheRunWhenAnUploadFails(t *testing.T) {
	w, fs := newFakeAirServer(t, `{}`)
	writer := recordingStageWriter(fs.log, func(_ context.Context, name string) error {
		if name == "env_vars.json" {
			// Fail only after the run was submitted, so there is a run to cancel.
			awaitSubmitted(t, fs)
			return errors.New("injected upload failure")
		}
		return nil
	})

	_, _, err := submitWorkloadSpeculative(t.Context(), w, testRunConfig(), writer, launchItems(), submitCommandPath, nil, nil, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "injected upload failure")
	require.Len(t, fs.cancelBodies(), 1, "a failed upload after submit must cancel the run")
	assert.Contains(t, fs.cancelBodies()[0], "4242")
	assert.Equal(t, -1, fs.log.index("upload command.sh"), "command.sh must not be written after a failed upload")
}

func TestSpeculativeSubmitCancelsTheRunWhenTheCallerCancelsMidStage(t *testing.T) {
	w, fs := newFakeAirServer(t, `{}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writer := recordingStageWriter(fs.log, func(stageCtx context.Context, name string) error {
		if name == "env_vars.json" {
			// Ctrl-C arrives after the run was submitted, while the uploads are running.
			awaitSubmitted(t, fs)
			cancel()
			<-stageCtx.Done()
			return stageCtx.Err()
		}
		return nil
	})

	_, _, err := submitWorkloadSpeculative(ctx, w, testRunConfig(), writer, launchItems(), submitCommandPath, nil, nil, false)
	require.Error(t, err)
	// The caller's context is already canceled here, and the cancel must still reach Jobs.
	require.Len(t, fs.cancelBodies(), 1, "Ctrl-C mid-stage must cancel the submitted run")
	assert.Contains(t, fs.cancelBodies()[0], "4242")
}

func TestSpeculativeSubmitDoesNotSubmitWhenTheCallerIsCancelledBeforeSubmit(t *testing.T) {
	w, fs := newFakeAirServer(t, `{"errors":[{"path":"compute","message":"bad compute","code":"INVALID"}]}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancel()
	writer := recordingStageWriter(fs.log, nil)

	_, _, err := submitWorkloadSpeculative(ctx, w, testRunConfig(), writer, launchItems(), submitCommandPath, nil, nil, false)
	require.Error(t, err)
	assert.Equal(t, 0, fs.log.count("submit"))
	assert.Empty(t, fs.cancelBodies())
}

func TestCancelSpeculativeRunIgnoresCallerContext(t *testing.T) {
	w, seen := cancelServer(t, http.StatusOK)

	// The caller is already canceled, as on Ctrl-C. The cancel must still reach Jobs.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	cause := errors.New("upload failed")
	err := cancelSpeculativeRun(ctx, w, 4242, cause)
	assert.Equal(t, cause, err, "a successful cancel returns the cause unchanged")
	require.Len(t, *seen, 1)
	assert.Contains(t, (*seen)[0], "4242")
}

func TestCancelSpeculativeRunFailureNamesTheRun(t *testing.T) {
	w, seen := cancelServer(t, http.StatusBadRequest)

	err := cancelSpeculativeRun(t.Context(), w, 4242, errors.New("upload failed"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upload failed")
	assert.Contains(t, err.Error(), "run 4242 was submitted but could not be canceled")
	assert.Contains(t, err.Error(), "databricks jobs cancel-run 4242")
	assert.NotEmpty(t, *seen)
}

// cancelServer answers the Jobs cancel call with the given status and records the run id it saw.
func cancelServer(t *testing.T, status int) (*databricks.WorkspaceClient, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		// The SDK fetches host metadata first; that is not a cancel and is not recorded.
		if strings.HasPrefix(r.URL.Path, "/.well-known/") {
			rw.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, string(body))
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = rw.Write([]byte("{}"))
		} else {
			_, _ = rw.Write([]byte(`{"error_code":"INVALID_PARAMETER_VALUE","message":"nope"}`))
		}
	}))
	t.Cleanup(srv.Close)
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: srv.URL, Token: "dapi-test"})
	require.NoError(t, err)
	return w, &seen
}

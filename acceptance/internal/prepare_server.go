package internal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/testproxy"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// defaultServer is the testserver that StartDefaultServer started, shared by the tests that do not
// need one of their own.
var defaultServer *testserver.Server

// defaultServerHosts are the URLs of the default server's other hosts, by name.
var defaultServerHosts map[string]string

func StartDefaultServer(t *testing.T, logRequests bool) {
	s := testserver.New(t)
	defaultServer = s
	testserver.AddDefaultHandlers(s)
	configureDMSLitebox(t, s)
	defaultServerHosts = s.HostURLs()

	// Log API responses if the -logrequests flag is set.
	if logRequests {
		s.ResponseCallback = logResponseCallback(t)
	}

	t.Setenv("DATABRICKS_DEFAULT_HOST", s.URL)

	// Do not read user's ~/.databrickscfg.
	//
	// We use a custom temporary home directory and cleanup routine here to avoid
	// issues observed with t.TempDir() on Windows, where Go 1.25's test cleanup
	// can fail to remove certain directories (e.g., due to locked or system-managed files).
	// Instead of failing the test, we log any errors encountered during cleanup.
	// This approach ensures test reliability across platforms.
	//
	// See debugging journey in https://github.com/databricks/cli/pull/3575.
	homeDir, err := os.MkdirTemp("", "acceptance-home-dir") //nolint:usetesting // t.TempDir() fails on Windows; see PR #3575
	require.NoError(t, err)
	t.Cleanup(func() {
		err := os.RemoveAll(homeDir)
		if err != nil {
			t.Logf("Failed to remove temporary home directory: %v", err)
			_ = filepath.Walk(homeDir, func(path string, info os.FileInfo, err error) error {
				t.Logf("%s", path)
				return nil
			})
		}
	})
	t.Setenv(env.HomeEnvVar(), homeDir)
}

func isTruePtr(value *bool) bool {
	return value != nil && *value
}

// staleOnceEnabled reports whether the testserver should simulate eventual
// consistency (the first GET after a create returns 404). It is opt-in via
// INJECT_STALE_ON_DIRECT=1.
//
// testEnv carries the per-variant EnvMatrix values, which are not visible via
// os/env because matrix variants run in parallel and only reach the CLI subprocess.
func staleOnceEnabled(testEnv []string) bool {
	v, _ := lookupEnv(testEnv, "INJECT_STALE_ON_DIRECT")
	return v == "1"
}

// identityFederatedEnabled reports whether the testserver should simulate an
// identity-federated workspace, which accepts a service principal rename through
// the workspace SCIM endpoint without applying it. It is opt-in via
// INJECT_IDENTITY_FEDERATED=1.
func identityFederatedEnabled(testEnv []string) bool {
	v, _ := lookupEnv(testEnv, "INJECT_IDENTITY_FEDERATED")
	return v == "1"
}

func lookupEnv(testEnv []string, key string) (string, bool) {
	prefix := key + "="
	for _, kv := range testEnv {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			return v, true
		}
	}
	return "", false
}

// cloudWorkspaceState caches the cloud workspace client shared by all tests in
// the process. Resolving auth per test repeats the OIDC endpoint discovery GET
// for every test. The SDK retries the token exchange, but not a timed-out
// discovery request. When the workspace is briefly slow, discovery times out,
// the SDK's default auth chain hides the timeout behind a "cannot configure
// default credentials" error, and every test starting at that moment fails.
// A shared client resolves auth once and refreshes its token in the background.
var cloudWorkspaceState struct {
	mu          sync.Mutex
	client      *databricks.WorkspaceClient
	user        iam.User
	workspaceID string
}

// cloudWorkspace returns the shared workspace client, the current user and the
// workspace id. Only a successful result is cached, so a transient failure
// fails one test and the next test tries again.
func cloudWorkspace(t *testing.T) (*databricks.WorkspaceClient, iam.User, string) {
	s := &cloudWorkspaceState
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.client != nil {
		return s.client, s.user, s.workspaceID
	}

	w, err := databricks.NewWorkspaceClient()
	require.NoError(t, err)

	user, err := iamutil.GetCurrentUser(t.Context(), w)
	require.NoError(t, err, "Failed to get current user")

	workspaceID, err := auth.ResolveWorkspaceID(t.Context(), w)
	require.NoError(t, err, "Failed to get current workspace id")

	s.client, s.user, s.workspaceID = w, *user, workspaceID
	return w, *user, workspaceID
}

// PrepareServerAndClient starts or picks the testserver of a test, or the cloud workspace, and returns
// the config of the workspace a test runs against, its user and workspace ID and, for a local run,
// the URLs of the test server's other hosts, such as the storage host behind presigned URLs, by
// name. In fault mode, faultRun is not nil and gets the request faults of the test.
func PrepareServerAndClient(t *testing.T, config TestConfig, logRequests bool, outputDir string, testEnv []string, faultRun *FaultRun) (*sdkconfig.Config, iam.User, string, map[string]string) {
	cloudEnv := env.Get(t.Context(), "CLOUD_ENV")
	recordRequests := isTruePtr(config.RecordRequests)

	// Use a unique token for each test. This allows us to maintain
	// separate state for each test in fake workspaces.
	tokenSuffix := strings.ReplaceAll(uuid.New().String(), "-", "")

	var token string
	var testUser iam.User
	if isTruePtr(config.IsServicePrincipal) {
		token = testserver.ServicePrincipalTokenPrefix + tokenSuffix
		testUser = testserver.TestUserSP
	} else if staleOnceEnabled(testEnv) {
		// Use the eventual-consistency token so the testserver returns 404 on the
		// first GET after a create, matching real cloud propagation delays.
		token = testserver.EventualConsistencyTokenPrefix + tokenSuffix
		testUser = testserver.TestUser
	} else if identityFederatedEnabled(testEnv) {
		// Use the identity-federated token so the testserver accepts but does not
		// apply service principal renames, matching identity-federated workspaces.
		token = testserver.IdentityFederatedTokenPrefix + tokenSuffix
		testUser = testserver.TestUser
	} else {
		token = testserver.UserNameTokenPrefix + tokenSuffix
		testUser = testserver.TestUser
	}

	if cloudEnv != "" {
		w, user, workspaceID := cloudWorkspace(t)
		cfg := w.Config

		// If we are running in a cloud environment AND we need to intercept requests
		// (for recording or logging), start a proxy server.
		if recordRequests || logRequests {
			// An empty config resolves the real workspace from the environment.
			host := startProxyServer(t, &sdkconfig.Config{}, recordRequests, logRequests, config.IncludeRequestHeaders, outputDir, nil)
			cfg = &sdkconfig.Config{
				Host:  host,
				Token: token,
				// Preserve the resolved config-file path (e.g. deco sets it to /dev/null)
				// so the CLI subprocess stays isolated from the developer's ~/.databrickscfg,
				// matching the non-proxy path. Otherwise the subprocess re-reads the default
				// config and can fall back to a default_profile (e.g. via [__settings__]),
				// which breaks auth on cloud record-requests runs.
				ConfigFile: cfg.ConfigFile,
			}
		}

		return cfg, user, workspaceID, nil
	}

	// Same topology as cloud, with the testserver as the upstream. Both servers see
	// the same requests, so only the proxy records and logs.
	if isTruePtr(config.Proxy) {
		upstream, hosts := startLocalServer(t, config.Server, false, false, nil, outputDir, faultRun)
		host := startProxyServer(t, &sdkconfig.Config{
			Host:  upstream,
			Token: token,
		}, recordRequests, logRequests, config.IncludeRequestHeaders, outputDir, faultRun)

		cfg := &sdkconfig.Config{
			Host:  host,
			Token: token,
		}

		return cfg, testUser, strconv.Itoa(testserver.TestWorkspaceID), hosts
	}

	// If we are not recording requests, and no custom server stubs are configured,
	// use the default shared server.
	if len(config.Server) == 0 && !recordRequests {
		if faultRun != nil {
			faultRun.AttachShared(t, defaultServer, token)
		}
		cfg := &sdkconfig.Config{
			Host:  env.Get(t.Context(), "DATABRICKS_DEFAULT_HOST"),
			Token: token,
		}

		return cfg, testUser, strconv.Itoa(testserver.TestWorkspaceID), defaultServerHosts
	}

	// Default case. Start a dedicated local server for the test with the server stubs configured
	// as overrides.
	host, hosts := startLocalServer(t, config.Server, recordRequests, logRequests, config.IncludeRequestHeaders, outputDir, faultRun)
	cfg := &sdkconfig.Config{
		Host:  host,
		Token: token,
	}

	// For the purposes of replacements, use testUser for local runs.
	// Note, users might have overridden /api/2.0/preview/scim/v2/Me but that should not affect the replacement:
	return cfg, testUser, strconv.Itoa(testserver.TestWorkspaceID), hosts
}

// requestRecorder appends each request to out.requests.txt in outputDir as it arrives.
type requestRecorder struct {
	t              *testing.T
	includeHeaders []string
	outputDir      string
	// onlyInjected treats only requests failed by a planned request fault as failed attempts,
	// not every transient status: a testserver stub that answers with an error does so on
	// purpose, and its goldens show every attempt.
	onlyInjected bool

	mu sync.Mutex
	// entries holds what was written for requests still waiting for a response; nil unless
	// failed attempts are dropped.
	entries map[*testserver.Request]recordedEntry
	// failed holds, per attempt key (see attemptKey), the entries answered with a transient error,
	// or deletes rejected while the resource is busy (isBusyConflict), and not repeated yet.
	failed map[string][]string
	// createLookups maps the path of a resource that a create request answered with a transient
	// error names (the request path plus one of its query values, e.g. /api/2.0/postgres/projects
	// with project_id=p names /api/2.0/postgres/projects/p) to that request's attempt key.
	createLookups map[string]string
	// lookups holds, per attempt key of a failed create, the GETs of its resource answered with 404
	// since. The CLI makes them to check whether the failed request created the resource before it
	// repeats the request, so they go together with the failed attempt.
	lookups map[string][]recordedLookup
	// waits holds the branch paths whose reads stand in for the create operation of a resource a
	// failed create did create: the CLI reads a recovered branch, or a recovered project's default
	// branch, until it leaves INIT. The CLI can also stop early (timeout, failed reads), so a wait
	// also ends at the next request that is not a GET; the recovering deploy sends one once it
	// moves on, e.g. to save state.
	waits map[string]bool
	// operations maps the name of a long-running operation a request started to that request's
	// entry, and pollFailed the operations whose last poll was answered with a transient error.
	// After such a poll the CLI may repeat the whole request, so its entry counts as failed.
	operations map[string]recordedEntry
	pollFailed map[string]bool
}

// recordedEntry is what was written to out.requests.txt for a request, and its attempt key.
type recordedEntry struct {
	text string
	key  string
}

// attemptFields are top-level body fields that a client sets afresh on each attempt of the same
// request, such as the upload time of a telemetry upload (libs/telemetry), which retries 5xx
// answers itself. A repeat is paired with its failed attempt without them.
var attemptFields = []string{"uploadTime"}

// attemptKey returns entry, the JSON of a logged request, with attemptFields left out of its body,
// so that a repeat of a request has the same key as the attempt it repeats.
func attemptKey(req LoggedRequest, entry string) string {
	raw, ok := req.Body.(json.RawMessage)
	if !ok {
		return entry
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil {
		return entry
	}
	found := false
	for _, field := range attemptFields {
		if _, ok := body[field]; ok {
			delete(body, field)
			found = true
		}
	}
	if !found {
		return entry
	}
	stripped, err := json.Marshal(body)
	if err != nil {
		return entry
	}
	req.Body = json.RawMessage(stripped)
	keyJSON, err := json.Marshal(req)
	if err != nil {
		return entry
	}
	return string(keyJSON)
}

// recordedLookup is a GET answered with 404 that a repeated create makes redundant.
type recordedLookup struct {
	path  string
	entry string
}

func newRequestRecorder(t *testing.T, includeHeaders []string, outputDir string, dropRetried bool) *requestRecorder {
	r := &requestRecorder{
		t:              t,
		includeHeaders: includeHeaders,
		outputDir:      outputDir,
	}
	if dropRetried {
		r.entries = map[*testserver.Request]recordedEntry{}
		r.failed = map[string][]string{}
		r.createLookups = map[string]string{}
		r.lookups = map[string][]recordedLookup{}
		r.waits = map[string]bool{}
		r.operations = map[string]recordedEntry{}
		r.pollFailed = map[string]bool{}
	}
	return r
}

func (r *requestRecorder) path() string {
	return filepath.Join(r.outputDir, "out.requests.txt")
}

func (r *requestRecorder) record(request *testserver.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()

	req := getLoggedRequest(request, r.includeHeaders)
	reqJson, err := json.MarshalIndent(req, "", "  ")
	assert.NoErrorf(r.t, err, "Failed to json-encode: %#v", req)
	entry := string(reqJson) + "\n"
	key := entry
	if r.entries != nil {
		key = attemptKey(req, entry)
	}

	if request.Method != http.MethodGet {
		clear(r.waits)
	}

	if failed := r.failed[key]; len(failed) > 0 {
		// The repeat stands for the failed attempt, which may differ from it in attemptFields.
		failedEntry := failed[len(failed)-1]
		r.failed[key] = failed[:len(failed)-1]
		lookups := r.lookups[key]
		delete(r.lookups, key)
		r.forgetCreateLookups(key)
		r.forgetOperations(key)
		entries := []string{failedEntry}
		for _, lookup := range lookups {
			entries = append(entries, lookup.entry)
		}
		dropped := r.dropEntries(entries)
		if dropped[0] {
			r.t.Logf("Dropped from out.requests.txt, repeated after a transient error or a busy conflict: %s %s", request.Method, request.URL.Path)
		}
		for i, lookup := range lookups {
			if dropped[i+1] {
				r.t.Logf("Dropped from out.requests.txt, a lookup before a repeated create: GET %s", lookup.path)
			}
		}
	}

	f, err := os.OpenFile(r.path(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	assert.NoError(r.t, err)
	defer f.Close()

	_, err = f.WriteString(entry)
	assert.NoError(r.t, err)
	if r.entries != nil {
		r.entries[request] = recordedEntry{text: entry, key: key}
	}
}

// dropEntries removes the last copy of each entry from out.requests.txt and reports which ones it
// found.
func (r *requestRecorder) dropEntries(entries []string) []bool {
	dropped := make([]bool, len(entries))
	data, err := os.ReadFile(r.path())
	if errors.Is(err, os.ErrNotExist) {
		// The script consumed the file since the entries were written.
		return dropped
	}
	require.NoError(r.t, err)

	for n, entry := range entries {
		i := strings.LastIndex(string(data), entry)
		if i < 0 {
			continue
		}
		data = append(data[:i:i], data[i+len(entry):]...)
		dropped[n] = true
	}
	if slices.Contains(dropped, true) {
		require.NoError(r.t, os.WriteFile(r.path(), data, 0o644))
	}
	return dropped
}

// forgetCreateLookups stops treating reads as lookups for the failed create with attempt key
// create: the CLI repeated the create or found the resource, so its recovery is over.
func (r *requestRecorder) forgetCreateLookups(create string) {
	for path, entry := range r.createLookups {
		if entry == create {
			delete(r.createLookups, path)
		}
	}
}

// isTransientStatus reports whether a response status is one the CLI may repeat a request after
// (see libs/retry and the SDK's own retries).
func isTransientStatus(status int) bool {
	// 0: the proxy got no response from upstream and failed the client's connection.
	return status == 0 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

// noteResponse remembers a request answered with a transient error, or a delete rejected while
// the resource is busy (see isBusyConflict), so that if the CLI repeats it, the failed attempt is
// dropped from out.requests.txt. A real workspace answers with such errors now and
// then, so recording both attempts makes request goldens flaky. A request that is
// not repeated stays recorded. A request whose operation poll is answered with such an error
// counts as failed too, since the CLI may then repeat the request rather than the poll.
//
// Before it repeats a failed create, the CLI reads the resource to see whether the request created
// it anyway; a read answered with 404 is dropped with the failed attempt. When the read finds the
// resource, no repeat follows: the failed attempt stands for the create, and the read, plus the
// reads that wait for a recovered branch (or a project's default branch) to leave INIT, stand for
// the create operation's polls, so they are dropped too. Other reads the recovery makes, such as
// a recovered endpoint's reconcile reads, stay recorded. The proxy calls this after it sent the
// response, so state noted here is in place for the next request's response a round trip later,
// which is where it is used. The proxy uses this, and so does the testserver when a planned request
// fault (see request_fault.go) fails a request: otherwise the testserver answers with an error only
// when a test injects one, and its goldens show that.
func (r *requestRecorder) noteResponse(request *testserver.Request, response *testserver.EncodedResponse) {
	r.mu.Lock()
	defer r.mu.Unlock()

	recorded, ok := r.entries[request]
	delete(r.entries, request)
	if !ok {
		return
	}
	path := request.URL.Path
	entry, attempt := recorded.text, recorded.key
	failed := isTransientStatus(response.StatusCode) || isBusyConflict(request, response)
	if r.onlyInjected {
		failed = request.InjectedFault != ""
	}
	if failed {
		r.failed[attempt] = append(r.failed[attempt], entry)
		if request.Method == http.MethodGet {
			r.notePoll(path, false, false)
		}
		if request.Method == http.MethodPost {
			// The id of the resource a create names travels in a query parameter such as project_id.
			for key, values := range request.URL.Query() {
				if !strings.HasSuffix(key, "_id") {
					continue
				}
				for _, value := range values {
					if value != "" && !strings.Contains(value, "/") {
						r.createLookups[path+"/"+value] = attempt
					}
				}
			}
		}
		return
	}
	body := parseRecordedResource(response.Body)
	if request.Method != http.MethodGet {
		if response.StatusCode < 300 && strings.Contains(body.Name, "/operations/") {
			r.operations[body.Name] = recorded
		}
		return
	}
	r.notePoll(path, true, body.Done)
	if r.waits[path] {
		if response.StatusCode >= 300 {
			// The CLI stops waiting, and this read is not one the create operation stands for.
			delete(r.waits, path)
			return
		}
		if body.Status.CurrentState != "INIT" {
			delete(r.waits, path)
		}
		r.dropRead(entry, "a read waiting for a resource a failed create created", path)
		return
	}
	create, found := r.createLookups[path]
	if !found || len(r.failed[create]) == 0 {
		return
	}
	if response.StatusCode == http.StatusNotFound {
		r.lookups[create] = append(r.lookups[create], recordedLookup{path: path, entry: entry})
		return
	}
	// The failed create did create the resource, so the CLI uses it and does not repeat the create:
	// the failed attempt stands for the create, and later reads of the resource are not lookups.
	r.failed[create] = r.failed[create][:len(r.failed[create])-1]
	delete(r.lookups, create)
	r.forgetCreateLookups(create)
	if response.StatusCode >= 300 {
		return
	}
	r.dropRead(entry, "a lookup that found the resource of a failed create", path)
	if isBranchPath(path) && body.Status.CurrentState == "INIT" {
		r.waits[path] = true
	}
	// A project's resource name is the end of its path, e.g. projects/p in
	// /api/2.0/postgres/projects/p; its default branch is named the same way.
	if prefix, ok := strings.CutSuffix(path, body.Name); ok && body.Name != "" && body.Status.DefaultBranch != "" {
		r.waits[prefix+body.Status.DefaultBranch] = true
	}
}

// isBranchPath reports whether path names a branch, e.g. /api/2.0/postgres/projects/p/branches/b.
func isBranchPath(path string) bool {
	segments := strings.Split(path, "/")
	return len(segments) >= 2 && segments[len(segments)-2] == "branches"
}

// recordedResource holds the response fields the recorder looks at: a resource's name and status,
// or a long-running operation's name and whether it is done.
type recordedResource struct {
	Name   string `json:"name"`
	Done   bool   `json:"done"`
	Status struct {
		CurrentState  string `json:"current_state"`
		DefaultBranch string `json:"default_branch"`
	} `json:"status"`
}

// isBusyConflict reports a delete rejected with a 409 that the CLI answers by sending the same
// delete again: ABORTED, such as the Postgres API's "Another operation on this project is
// pending" right after a deploy, and an endpoint's "reconciliation still in progress"
// (ResourcePostgresProject.DoDelete and ResourcePostgresEndpoint.DoDelete). The request changed
// nothing. Other methods are not repeated after a 409, so their attempts stay recorded.
func isBusyConflict(request *testserver.Request, response *testserver.EncodedResponse) bool {
	if request.Method != http.MethodDelete || response.StatusCode != http.StatusConflict {
		return false
	}
	var body struct {
		ErrorCode string `json:"error_code"`
		Message   string `json:"message"`
	}
	_ = json.Unmarshal(response.Body, &body)
	return body.ErrorCode == "ABORTED" || strings.Contains(body.Message, "reconciliation")
}

// parseRecordedResource returns the zero value for a body that is not a JSON object.
func parseRecordedResource(body []byte) recordedResource {
	var resource recordedResource
	_ = json.Unmarshal(body, &resource)
	return resource
}

// dropRead removes a GET that was already recorded from out.requests.txt.
func (r *requestRecorder) dropRead(entry, reason, path string) {
	if r.dropEntries([]string{entry})[0] {
		r.t.Logf("Dropped from out.requests.txt, %s: GET %s", reason, path)
	}
}

// notePoll updates the operation a GET of path polls, if any: a failed poll makes the request that
// started the operation count as failed until a later poll succeeds, and a done one ends tracking.
func (r *requestRecorder) notePoll(path string, succeeded, done bool) {
	for name, started := range r.operations {
		if !strings.HasSuffix(path, "/"+name) {
			continue
		}
		switch {
		case !succeeded && !r.pollFailed[name]:
			r.failed[started.key] = append(r.failed[started.key], started.text)
			r.pollFailed[name] = true
		case succeeded && r.pollFailed[name]:
			r.failed[started.key] = removeLast(r.failed[started.key], started.text)
			delete(r.pollFailed, name)
		}
		if done {
			delete(r.operations, name)
		}
	}
}

// removeLast returns entries without the last occurrence of entry.
func removeLast(entries []string, entry string) []string {
	for i, e := range slices.Backward(entries) {
		if e == entry {
			return slices.Delete(entries, i, i+1)
		}
	}
	return entries
}

// forgetOperations stops tracking the operations a request started: the CLI repeated the request,
// which has attempt key key.
func (r *requestRecorder) forgetOperations(key string) {
	for name, started := range r.operations {
		if started.key == key {
			delete(r.operations, name)
			delete(r.pollFailed, name)
		}
	}
}

func logResponseCallback(t *testing.T) func(request *testserver.Request, response *testserver.EncodedResponse) {
	mu := sync.Mutex{}

	return func(request *testserver.Request, response *testserver.EncodedResponse) {
		mu.Lock()
		defer mu.Unlock()

		t.Logf("%d %s %s\n%s\n%s",
			response.StatusCode, request.Method, request.URL,
			formatHeadersAndBody("> ", request.Headers, request.Body),
			formatHeadersAndBody("# ", response.Headers, response.Body),
		)
	}
}

func startLocalServer(t *testing.T,
	stubs []ServerStub,
	recordRequests bool,
	logRequests bool,
	includeHeaders []string,
	outputDir string,
	faultRun *FaultRun,
) (string, map[string]string) {
	s := testserver.New(t)

	// Outside fault mode, the server keeps no request faults, so it doesn't name every request.
	planned := false
	if faultRun != nil {
		planned = faultRun.attach(t, s.RequestFaults(""))
	}

	var responseCallbacks []func(request *testserver.Request, response *testserver.EncodedResponse)

	// Record API requests in out.requests.txt if RecordRequests is true
	// in test.toml
	if recordRequests {
		// With a fault planned, the CLI repeats the failed request, and the failed attempt is
		// dropped from out.requests.txt as on cloud, so the test's goldens still apply.
		recorder := newRequestRecorder(t, includeHeaders, outputDir, planned)
		s.RequestCallback = recorder.record
		if planned {
			recorder.onlyInjected = true
			responseCallbacks = append(responseCallbacks, recorder.noteResponse)
		}
	}

	// Log API responses if the -logrequests flag is set.
	if logRequests {
		responseCallbacks = append(responseCallbacks, logResponseCallback(t))
	}

	if len(responseCallbacks) > 0 {
		s.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
			for _, callback := range responseCallbacks {
				callback(request, response)
			}
		}
	}

	registerServerStubs(t, s, stubs)

	// The first handler registered for a given pattern wins, so default
	// handlers registered last serve as fallbacks.
	testserver.AddDefaultHandlers(s)
	configureDMSLitebox(t, s)
	return s.URL, s.HostURLs()
}

// NewDefaultInMemoryServer creates an in-memory testserver configured with stubs,
// default handlers, and optional Litebox DMS routing.
func NewDefaultInMemoryServer(t *testing.T, stubs []ServerStub, logRequests bool) *testserver.Server {
	s := testserver.NewInMemory(t)
	if logRequests {
		s.ResponseCallback = logResponseCallback(t)
	}
	registerServerStubs(t, s, stubs)
	testserver.AddDefaultHandlers(s)
	configureDMSLitebox(t, s)
	return s
}

// NewDefaultLoopbackServer creates a loopback HTTP testserver configured with stubs,
// default handlers, and optional Litebox DMS routing.
func NewDefaultLoopbackServer(t *testing.T, stubs []ServerStub, logRequests bool) *testserver.Server {
	s := testserver.New(t)
	if logRequests {
		s.ResponseCallback = logResponseCallback(t)
	}
	registerServerStubs(t, s, stubs)
	testserver.AddDefaultHandlers(s)
	configureDMSLitebox(t, s)
	return s
}

func registerServerStubs(t *testing.T, s *testserver.Server, stubs []ServerStub) {
	for ind := range stubs {
		// Later stubs take precedence over earlier ones (leaf configs override parent configs).
		// The first handler registered for a given pattern wins, so we reverse the order.
		stub := stubs[len(stubs)-1-ind]
		require.NotEmpty(t, stub.Pattern)
		items := strings.Split(stub.Pattern, " ")
		require.Len(t, items, 2)

		s.Handle(items[0], items[1], func(req testserver.Request) any {
			if stub.Delay > 0 {
				ctx := req.Context

				timer := time.NewTimer(stub.Delay)
				defer timer.Stop()

				select {
				case <-timer.C:
					break
				case <-ctx.Done():
					// Client canceled/connection closed; just exit.
					// Optional: log the reason (context deadline, cancellation, etc.)
					t.Logf("request canceled: %v", ctx.Err())
					return nil
				}
			}

			return stub.Response
		})
	}
}

func startProxyServer(t *testing.T,
	upstream *sdkconfig.Config,
	recordRequests bool,
	logRequests bool,
	includeHeaders []string,
	outputDir string,
	faultRun *FaultRun,
) string {
	return newProxyServer(t, upstream, recordRequests, logRequests, includeHeaders, outputDir, faultRun).URL
}

// StartWorkspaceProxy starts a proxy in front of the workspace the environment names, which logs
// its requests if logRequests is set.
func StartWorkspaceProxy(t *testing.T, logRequests bool) *testproxy.ProxyServer {
	return newProxyServer(t, &sdkconfig.Config{}, false, logRequests, nil, "", nil)
}

func newProxyServer(t *testing.T,
	upstream *sdkconfig.Config,
	recordRequests bool,
	logRequests bool,
	includeHeaders []string,
	outputDir string,
	faultRun *FaultRun,
) *testproxy.ProxyServer {
	s := testproxy.New(t, upstream)

	var responseCallbacks []func(request *testserver.Request, response *testserver.EncodedResponse)

	// Record API requests in out.requests.txt if RecordRequests is true in test.toml.
	var requestCallbacks []func(request *testserver.Request)
	if recordRequests {
		recorder := newRequestRecorder(t, includeHeaders, outputDir, true)
		requestCallbacks = append(requestCallbacks, recorder.record)
		responseCallbacks = append(responseCallbacks, recorder.noteResponse)
	}
	// The proxy answers POST /__testserver/fault itself, so the testserver behind it doesn't see
	// that the test fails requests itself.
	if faultRun != nil {
		requestCallbacks = append(requestCallbacks, faultRun.NoteProxyRequest)
	}
	if len(requestCallbacks) > 0 {
		s.RequestCallback = func(request *testserver.Request) {
			for _, callback := range requestCallbacks {
				callback(request)
			}
		}
	}

	// Log API responses if the -logrequests flag is set.
	if logRequests {
		responseCallbacks = append(responseCallbacks, logResponseCallback(t))
	}

	if len(responseCallbacks) > 0 {
		s.ResponseCallback = func(request *testserver.Request, response *testserver.EncodedResponse) {
			for _, callback := range responseCallbacks {
				callback(request, response)
			}
		}
	}

	return s
}

type LoggedRequest struct {
	Headers http.Header    `json:"headers,omitempty"`
	Method  string         `json:"method"`
	Path    string         `json:"path"`
	Q       map[string]any `json:"q,omitempty"`
	Body    any            `json:"body,omitempty"`
	RawBody string         `json:"raw_body,omitempty"`
}

func getLoggedRequest(req *testserver.Request, includedHeaders []string) LoggedRequest {
	result := LoggedRequest{
		Method:  req.Method,
		Path:    req.URL.Path,
		Headers: filterHeaders(req.Headers, includedHeaders),
	}

	// Log query separately for readability (some values are paths which don't look great when % encoded)
	// and for easier parsing/filtering with jq.
	if req.URL.RawQuery != "" {
		queryParams := req.URL.Query()
		result.Q = make(map[string]any)
		for key, values := range queryParams {
			if len(values) == 1 {
				result.Q[key] = values[0]
			} else {
				result.Q[key] = values
			}
		}
	}

	if json.Valid(req.Body) {
		result.Body = json.RawMessage(req.Body)
	} else if normalized, ok := normalizeMultipartBody(req); ok {
		// Multipart bodies contain a randomly generated boundary string and binary
		// content; record a normalized form (sorted form-field names with sizes for
		// file parts) so recorded requests stay deterministic and reviewable.
		result.Body = normalized
	} else if !utf8.Valid(req.Body) {
		// Binary bodies, such as the parts of a multipart upload, aren't readable;
		// record their size, as formatHeadersAndBody logs them.
		result.RawBody = fmt.Sprintf("[Binary %d bytes]", len(req.Body))
	} else {
		result.RawBody = string(req.Body)
	}

	return result
}

// Multipart parts larger than this limit are summarized as a size placeholder
// to keep recorded fixtures small. Reviewers care about *what* was uploaded
// (path, format, overwrite flag), not the bytes themselves, for large blobs.
const multipartContentLimit = 4096

// normalizeMultipartBody returns a deterministic representation of a multipart
// form body if the request's Content-Type is multipart/*. The second return
// value is false if the body is not multipart or cannot be parsed.
//
// Text parts are recorded as their literal content so reviewers can read what
// was uploaded; existing global UNIX_TIME / UUID / USERNAME replacements
// normalize the timestamp / id / email fields embedded in deploy.lock and
// similar payloads. Non-UTF-8 (binary) parts and parts whose serialized
// content would bloat the recording past multipartContentLimit are
// summarized as "[binary content N bytes]".
func normalizeMultipartBody(req *testserver.Request) (any, bool) {
	contentType := req.Headers.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
		return nil, false
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, false
	}
	mr := multipart.NewReader(bytes.NewReader(req.Body), boundary)
	parts := map[string]any{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, false
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, false
		}
		name := part.FormName()
		if !utf8.Valid(data) || len(data) > multipartContentLimit {
			parts[name] = fmt.Sprintf("[binary content %d bytes]", len(data))
			continue
		}
		parts[name] = string(data)
	}
	return map[string]any{"multipart_form": parts}, true
}

func filterHeaders(h http.Header, includedHeaders []string) http.Header {
	headers := make(http.Header)
	for k, v := range h {
		if !slices.Contains(includedHeaders, k) {
			continue
		}
		headers[k] = v
	}
	return headers
}

func formatHeadersAndBody(prefix string, headers http.Header, body []byte) string {
	var result []string
	for key, values := range headers {
		if len(values) == 1 {
			result = append(result, fmt.Sprintf("%s%s: %s", prefix, key, values[0]))
		} else {
			result = append(result, fmt.Sprintf("%s%s: %s", prefix, key, values))
		}
	}
	if len(body) > 0 {
		var s string
		if utf8.Valid(body) {
			s = string(body)
		} else {
			s = fmt.Sprintf("[Binary %d bytes]", len(body))
		}
		s = strings.ReplaceAll(s, "\n", "\n"+prefix)
		result = append(result, prefix+s)
	}
	return strings.Join(result, "\n")
}

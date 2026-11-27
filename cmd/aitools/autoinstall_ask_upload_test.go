package aitools

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// telemetryUpload is one upload that a workspace stand-in received.
type telemetryUpload struct {
	authorization string
	workspaceID   string
	events        []protos.DatabricksCliLog
}

// workspaceStandIn is a workspace that serves host metadata and records the
// telemetry uploads it gets.
type workspaceStandIn struct {
	server *httptest.Server
	mu     sync.Mutex
	// uploads are the telemetry uploads, in the order they arrived.
	uploads []telemetryUpload
}

// newWorkspaceStandIn starts a workspace whose host metadata is metadata, with
// the OIDC endpoint that every host names, and whose telemetry endpoint
// answers with status.
func newWorkspaceStandIn(t *testing.T, metadata map[string]string, status int) *workspaceStandIn {
	w := &workspaceStandIn{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/databricks-config", func(rw http.ResponseWriter, r *http.Request) {
		body := map[string]string{"oidc_endpoint": "http://" + r.Host + "/oidc"}
		maps.Copy(body, metadata)
		_ = json.NewEncoder(rw).Encode(body)
	})
	mux.HandleFunc("POST /telemetry-ext", func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			ProtoLogs []string `json:"protoLogs"`
		}
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
			return
		}
		upload := telemetryUpload{
			authorization: r.Header.Get("Authorization"),
			workspaceID:   r.Header.Get(auth.WorkspaceIDHeader),
		}
		for _, l := range body.ProtoLogs {
			var log protos.FrontendLog
			if assert.NoError(t, json.Unmarshal([]byte(l), &log)) {
				upload.events = append(upload.events, log.Entry.DatabricksCliLog)
			}
		}
		w.mu.Lock()
		w.uploads = append(w.uploads, upload)
		w.mu.Unlock()
		rw.WriteHeader(status)
		_ = json.NewEncoder(rw).Encode(map[string]any{"errors": []string{}, "numProtoSuccess": len(body.ProtoLogs)})
	})
	w.server = httptest.NewServer(mux)
	t.Cleanup(w.server.Close)
	return w
}

// received returns the uploads so far.
func (w *workspaceStandIn) received() []telemetryUpload {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]telemetryUpload(nil), w.uploads...)
}

// saveLoginProfile writes the config file that DATABRICKS_CONFIG_FILE names,
// with the profile "test" that the login stand-in says it saved: profile is
// its body. The login saves an OAuth profile whose token the token cache
// holds; a token in the profile stands in for it here, as both reach the
// upload through the same credential chain.
func saveLoginProfile(t *testing.T, profile string) {
	path := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[test]\n"+profile), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "")
}

// loginRun is what a run of the login stand-in printed.
type loginRun struct {
	stdout, stderr string
	// log is what the CLI logged at the default level, warnings and errors,
	// which it prints on stderr unless --log-file names a file.
	log string
}

// runLoginStandIn runs the login stand-in through the root command, as main.go
// wires it, with input on a terminal, and returns what it printed and its
// error.
func runLoginStandIn(t *testing.T, input string, stdinPiped bool) (loginRun, error) {
	t.Cleanup(autoinstall.ResetDeclined)
	wireAutoInstall(t)
	cli := root.NewTree(t.Context())
	cli.Add(newLoginStandIn())
	var out, errOut bytes.Buffer
	in := strings.NewReader(input)
	if stdinPiped {
		cli.SetIn(in)
	} else {
		cli.SetIn(cmdio.FakeTTYReader(in))
	}
	cli.SetOut(cmdio.FakeTTY(&out))
	cli.SetErr(cmdio.FakeTTY(&errOut))
	logFile := filepath.Join(t.TempDir(), "cli.log")
	err := cli.Execute(t.Context(), []string{"auth", "login", "--log-file", logFile})
	log, readErr := os.ReadFile(logFile)
	require.NoError(t, readErr)
	return loginRun{stdout: out.String(), stderr: errOut.String(), log: string(log)}, err
}

// eventKinds names each event of uploads, with the fields that tell it apart.
func eventKinds(uploads []telemetryUpload) []string {
	var out []string
	for _, u := range uploads {
		for _, e := range u.events {
			switch {
			case e.AitoolsConsentEvent != nil:
				c := e.AitoolsConsentEvent
				out = append(out, "consent "+string(c.Occasion)+" "+string(c.Answer)+" "+string(c.Previous))
			case e.AitoolsInstallEvent != nil:
				out = append(out, "install "+string(e.AitoolsInstallEvent.Trigger))
			case e.AitoolsAutoInstallEvent != nil:
				out = append(out, "auto-install "+string(e.AitoolsAutoInstallEvent.Outcome))
			default:
				out = append(out, "other")
			}
		}
	}
	return out
}

// A login that showed the question uploads the events of its run with the
// profile it saved: the answer and the events of the run after the login, an
// install after a "yes" and the settled opt-out after a "no". The workspace
// and unified host profiles that a login saves reach their host, with the
// workspace routing header where the profile or the host metadata names a
// workspace.
func TestAskAtLoginUploadsWithTheSavedProfile(t *testing.T) {
	tests := []struct {
		name     string
		metadata map[string]string
		// profile is the body of the saved profile, after its host.
		profile       string
		wantWorkspace string
		// input is the answer; empty for a "yes".
		input      string
		wantEvents []string
	}{
		{
			name:          "workspace host",
			metadata:      map[string]string{"workspace_id": "1234"},
			wantWorkspace: "1234",
		},
		{
			name:     "workspace host whose metadata names no workspace",
			metadata: map[string]string{},
		},
		{
			name:          "unified host with a workspace",
			metadata:      map[string]string{"account_id": "acct-1"},
			profile:       "account_id = acct-1\nworkspace_id = 5678\n",
			wantWorkspace: "5678",
		},
		{
			// It sends no routing header.
			name:     "unified host without a workspace",
			metadata: map[string]string{"account_id": "acct-1"},
			profile:  "account_id = acct-1\n",
		},
		{
			// The run after the login settles the version with the opt-out.
			name:          "a no",
			metadata:      map[string]string{"workspace_id": "1234"},
			input:         "n\n",
			wantWorkspace: "1234",
			wantEvents:    []string{"consent AUTH_LOGIN_QUESTION OPTED_OUT UNKNOWN", "auto-install SKIPPED_OPTOUT"},
		},
		{
			// The run after the login stops before it reports anything.
			name:          "no answer",
			metadata:      map[string]string{"workspace_id": "1234"},
			input:         "maybe\n",
			wantWorkspace: "1234",
			wantEvents:    []string{"consent AUTH_LOGIN_QUESTION UNANSWERED UNKNOWN"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupAutoInstallHome(t, unaskedState)
			ws := newWorkspaceStandIn(t, tc.metadata, http.StatusOK)
			saveLoginProfile(t, "host = "+ws.server.URL+"\ntoken = dapi-login\n"+tc.profile)

			input, wantEvents := tc.input, tc.wantEvents
			if input == "" {
				input = "\n"
				wantEvents = []string{"consent AUTH_LOGIN_QUESTION CONSENTED UNKNOWN", "install AUTO_FIRST_RUN", "auto-install INSTALLED"}
			}

			run, err := runLoginStandIn(t, input, false)

			require.NoError(t, err)
			assert.Empty(t, run.stdout)
			assert.Empty(t, run.log)
			assert.Equal(t, tc.input == "", strings.Contains(run.stderr, "Installed Databricks AI tools for Cursor."))
			uploads := ws.received()
			require.Len(t, uploads, 1, "stderr: %s", run.stderr)
			assert.Equal(t, "Bearer dapi-login", uploads[0].authorization)
			assert.Equal(t, tc.wantWorkspace, uploads[0].workspaceID)
			assert.Equal(t, wantEvents, eventKinds(uploads))
			for _, e := range uploads[0].events {
				require.NotNil(t, e.ExecutionContext)
				assert.Equal(t, "auth_login", e.ExecutionContext.Command)
				assert.Equal(t, int64(0), e.ExecutionContext.ExitCode)
			}
		})
	}
}

// A login that asked nothing uploads nothing, as before: here stdin is not a
// terminal. So does one whose saved profile does not resolve, or a run with
// telemetry turned off, and neither tells the user.
func TestAskAtLoginUploadsNothingElse(t *testing.T) {
	tests := []struct {
		name       string
		stdinPiped bool
		// profile replaces the saved profile.
		profile   string
		disabled  bool
		wantAsked bool
	}{
		{name: "not asked", stdinPiped: true},
		{name: "a profile without a host", profile: "token = dapi-login\n", wantAsked: true},
		{name: "telemetry turned off", disabled: true, wantAsked: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setupAutoInstallHome(t, unaskedState)
			ws := newWorkspaceStandIn(t, map[string]string{}, http.StatusOK)
			profile := tc.profile
			if profile == "" {
				profile = "host = " + ws.server.URL + "\ntoken = dapi-login\n"
			}
			saveLoginProfile(t, profile)
			if tc.disabled {
				t.Setenv("DATABRICKS_CLI_DISABLE_TELEMETRY", "1")
			}

			run, err := runLoginStandIn(t, "n\n", tc.stdinPiped)

			require.NoError(t, err)
			assert.Empty(t, run.stdout)
			assert.Equal(t, tc.wantAsked, strings.Contains(run.stderr, cursorQuestion), "stderr: %s", run.stderr)
			assert.Empty(t, run.log)
			assert.Empty(t, ws.received())
		})
	}
}

// A workspace that rejects the upload changes nothing for the login: it
// succeeds, writes nothing to stdout and warns about nothing.
func TestAskAtLoginUploadFailureIsQuiet(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	ws := newWorkspaceStandIn(t, map[string]string{}, http.StatusInternalServerError)
	saveLoginProfile(t, "host = "+ws.server.URL+"\ntoken = dapi-login\n")

	run, err := runLoginStandIn(t, "n\n", false)

	require.NoError(t, err)
	assert.Empty(t, run.stdout)
	assert.Empty(t, run.log)
	assert.NotEmpty(t, ws.received(), "the upload was tried")
	_, after, _ := strings.Cut(run.stderr, cursorQuestion)
	assert.Equal(t, "Skipped. You won't be asked again; to install Databricks AI tools later, run: databricks aitools install\n", after)
}

// A workspace that never answers holds the login up at most for the host
// metadata lookup, bounded by telemetryAuthBudget, and the upload, bounded by
// the upload timeout: the limits of the other aitools uploads.
func TestAskAtLoginUploadToAStalledWorkspaceIsBounded(t *testing.T) {
	setupAutoInstallHome(t, unaskedState)
	release := make(chan struct{})
	stalled := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(stalled.Close)
	t.Cleanup(func() { close(release) })
	saveLoginProfile(t, "host = "+stalled.URL+"\ntoken = dapi-login\n")
	setTelemetryAuth(t, time.Second, resolveTelemetryAuthFn)
	t.Setenv("DATABRICKS_CLI_TELEMETRY_TIMEOUT", "1")

	start := time.Now()
	run, err := runLoginStandIn(t, "n\n", false)
	took := time.Since(start)

	require.NoError(t, err)
	assert.Empty(t, run.stdout)
	assert.Empty(t, run.log)
	// One second for the lookup and one for the upload, with room for a slow
	// machine; without the bounds the lookup alone waits a minute.
	assert.Less(t, took, 3500*time.Millisecond)
}

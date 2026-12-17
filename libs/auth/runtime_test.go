package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
)

const (
	runtimeTestWorkspace = "https://workspace.cloud.databricks.com"
	runtimeTestToken     = `{"status":"success","error_code":"","pat_token":"notebook-token"}`
)

// runtimeTestProxy stands for the serverless proxy that the workspace
// filesystem reports as the host. It serves wellKnown, if not empty, at
// /.well-known/databricks-config.
func runtimeTestProxy(t *testing.T, wellKnown string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/databricks-config" || wellKnown == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(wellKnown)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// writeRuntimeProcDir creates a stand-in for /Workspace/.proc/self holding
// the given files, keyed by name. "{proxy}" in a file stands for proxyURL.
func writeRuntimeProcDir(t *testing.T, proxyURL string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		content = strings.ReplaceAll(content, "{proxy}", proxyURL)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRuntimeCredentials(t *testing.T) {
	type result struct {
		Configured    bool
		Err           bool
		Host          string
		WorkspaceID   string
		Authorization string
	}
	testCases := []struct {
		name           string
		runtimeVersion string
		noProcDir      bool
		files          map[string]string
		configuredHost string
		// configuredToken is a PAT the caller configured.
		configuredToken string
		// configuredWorkspaceID is the workspace ID the caller configured.
		configuredWorkspaceID string
		// azureTenantID is what the Azure CLI strategy fills in from the host.
		azureTenantID string
		// wellKnown is what the proxy serves at /.well-known/databricks-config.
		wellKnown string
		want      result
	}{
		{
			name:  "outside the Databricks Runtime",
			files: map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			want:  result{},
		},
		{
			name:           "no workspace filesystem",
			runtimeVersion: "17.3",
			noProcDir:      true,
			want:           result{},
		},
		{
			name:           "token hidden on this compute",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace},
			want:           result{},
		},
		{
			name:           "host from the workspace filesystem",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": runtimeTestWorkspace + "\n", "token": runtimeTestToken},
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "host without a scheme",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": "workspace.cloud.databricks.com", "token": runtimeTestToken},
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "configured host is this workspace",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			configuredHost: "https://WORKSPACE.cloud.databricks.com",
			want: result{
				Configured:    true,
				Host:          "https://WORKSPACE.cloud.databricks.com",
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy names the workspace",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy, configured host is the workspace",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			configuredHost: runtimeTestWorkspace,
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:           "serverless proxy, configured host is another workspace",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			configuredHost: "https://other.cloud.databricks.com",
			want: result{
				Err:  true,
				Host: "https://other.cloud.databricks.com",
			},
		},
		{
			name:           "serverless proxy without host metadata",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			want:           result{},
		},
		{
			name:           "serverless proxy names a unified host and no workspace ID is configured",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"unified"}`,
			want:           result{},
		},
		{
			name:                  "serverless proxy names a unified host without its workspace ID",
			runtimeVersion:        "client.6.8",
			files:                 map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:             `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","host_type":"unified"}`,
			configuredWorkspaceID: "456",
			want:                  result{WorkspaceID: "456"},
		},
		{
			name:           "serverless proxy names a host outside Databricks domains",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"https://workspace.example.com/oidc","host_type":"workspace"}`,
			want:           result{},
		},
		{
			name:           "serverless proxy metadata without an https workspace URL",
			runtimeVersion: "client.6.8",
			files:          map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:      `{"oidc_endpoint":"http://workspace.cloud.databricks.com/oidc","host_type":"workspace"}`,
			want:           result{},
		},
		{
			name:           "configured host is another workspace",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			configuredHost: "https://other.cloud.databricks.com",
			want: result{
				Err:  true,
				Host: "https://other.cloud.databricks.com",
			},
		},
		{
			name:           "workspace filesystem has no credentials",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": `{"status":"fail","error_code":"CREDENTIALS_MISSING","pat_token":""}`},
			want:           result{Err: true},
		},
		{
			name:           "token file is not JSON",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": "notebook-token"},
			want:           result{Err: true},
		},
		{
			name:            "caller configured a token",
			runtimeVersion:  "17.3",
			files:           map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			configuredToken: "dapi-configured",
			want:            result{},
		},
		{
			name:           "tenant ID filled in by an earlier Azure strategy",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken},
			azureTenantID:  "tenant",
			want: result{
				Configured:    true,
				Host:          runtimeTestWorkspace,
				Authorization: "Bearer notebook-token",
			},
		},
		{
			name:                  "serverless proxy, configured workspace ID is another workspace",
			runtimeVersion:        "client.6.8",
			files:                 map[string]string{"host": "{proxy}", "token": runtimeTestToken},
			wellKnown:             `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`,
			configuredHost:        runtimeTestWorkspace,
			configuredWorkspaceID: "456",
			want:                  result{Err: true, Host: runtimeTestWorkspace, WorkspaceID: "456"},
		},
		{
			name:           "plain http host on a public address",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": "http://203.0.113.1:7073", "token": runtimeTestToken},
			want:           result{Err: true},
		},
		{
			name:           "host file is empty",
			runtimeVersion: "17.3",
			files:          map[string]string{"host": "", "token": runtimeTestToken},
			want:           result{Err: true},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABRICKS_RUNTIME_VERSION", tc.runtimeVersion)
			proxyURL := runtimeTestProxy(t, tc.wellKnown)
			dir := writeRuntimeProcDir(t, proxyURL, tc.files)
			if tc.noProcDir {
				dir = filepath.Join(dir, "missing")
			}
			cfg := &config.Config{
				Host:          tc.configuredHost,
				Token:         tc.configuredToken,
				WorkspaceID:   tc.configuredWorkspaceID,
				AzureTenantID: tc.azureTenantID,
			}
			tc.want.Host = strings.ReplaceAll(tc.want.Host, "{proxy}", proxyURL)

			cp, err := RuntimeCredentials{procDir: dir}.Configure(t.Context(), cfg)

			got := result{Configured: cp != nil, Err: err != nil, Host: cfg.Host, WorkspaceID: cfg.WorkspaceID}
			if cp != nil {
				req := &http.Request{Header: http.Header{}}
				if err := cp.SetHeaders(req); err != nil {
					t.Fatalf("SetHeaders() = %v, want nil", err)
				}
				got.Authorization = req.Header.Get("Authorization")
			}
			assert.Equal(t, tc.want, got, "Configure() error: %v", err)
		})
	}
}

// The workspace filesystem replaces the token when it refreshes it, so a
// long-running process must pick up the new one on its next request.
func TestRuntimeCredentials_ReadsTokenOnEveryRequest(t *testing.T) {
	t.Setenv("DATABRICKS_RUNTIME_VERSION", "17.3")
	dir := writeRuntimeProcDir(t, "", map[string]string{"host": runtimeTestWorkspace, "token": runtimeTestToken})
	cp, err := RuntimeCredentials{procDir: dir}.Configure(t.Context(), &config.Config{})
	if err != nil {
		t.Fatalf("Configure() = %v, want nil", err)
	}
	refreshed := `{"status":"success","error_code":"","pat_token":"refreshed-token"}`
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte(refreshed), 0o600); err != nil {
		t.Fatal(err)
	}

	req := &http.Request{Header: http.Header{}}
	if err := cp.SetHeaders(req); err != nil {
		t.Fatalf("SetHeaders() = %v, want nil", err)
	}

	if got, want := req.Header.Get("Authorization"), "Bearer refreshed-token"; got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
}

// A proxy that is not listening must not stall auth, as the client retries
// refused connections for minutes, and the token must not go to its free
// loopback port.
func TestRuntimeCredentials_ProxyNotListening(t *testing.T) {
	t.Setenv("DATABRICKS_RUNTIME_VERSION", "17.3")
	srv := httptest.NewServer(http.NotFoundHandler())
	proxyURL := srv.URL
	srv.Close()
	dir := writeRuntimeProcDir(t, proxyURL, map[string]string{"host": "{proxy}", "token": runtimeTestToken})
	cfg := &config.Config{}

	cp, err := RuntimeCredentials{procDir: dir, setupTimeout: 100 * time.Millisecond}.Configure(t.Context(), cfg)

	if err != nil || cp != nil {
		t.Errorf("Configure() = %v, %v; want it to decline", cp, err)
	}
	if cfg.Host != "" {
		t.Errorf("Host = %q, want it unset", cfg.Host)
	}
}

// Nothing authenticates the loopback proxy, so discovery must not follow a
// redirect it sends to another URL.
func TestRuntimeCredentials_ProxyRedirectNotFollowed(t *testing.T) {
	t.Setenv("DATABRICKS_RUNTIME_VERSION", "client.6.8")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("discovery followed the redirect to %s", r.URL)
	}))
	t.Cleanup(target.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/latest/meta-data/", http.StatusFound)
	}))
	t.Cleanup(proxy.Close)
	dir := writeRuntimeProcDir(t, proxy.URL, map[string]string{"host": "{proxy}", "token": runtimeTestToken})
	cfg := &config.Config{}

	cp, err := RuntimeCredentials{procDir: dir}.Configure(t.Context(), cfg)

	if err != nil || cp != nil {
		t.Errorf("Configure() = %v, %v; want it to decline", cp, err)
	}
}

func TestIsRuntimeProxy(t *testing.T) {
	testCases := []struct {
		host string
		want bool
	}{
		{"http://127.0.0.1:7073", true},
		{"http://localhost:7073", true},
		{"http://[::1]:7073", true},
		// The cluster-network proxy in standard access mode.
		{"http://10.52.255.147:7073", true},
		{"http://172.16.0.1:7073", true},
		{"http://192.168.0.1:7073", true},
		{"http://[fd00::1]:7073", true},
		// A private address over https is a workspace URL, not the proxy.
		{"https://10.0.0.1", false},
		{"http://203.0.113.1:7073", false},
		{"http://workspace.cloud.databricks.com", false},
		{"https://workspace.cloud.databricks.com", false},
	}
	for _, tc := range testCases {
		u, err := url.Parse(tc.host)
		if err != nil {
			t.Fatal(err)
		}
		if got := isRuntimeProxy(u); got != tc.want {
			t.Errorf("isRuntimeProxy(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

// The chain only logs a strategy's error, so the CLI's chain adds why runtime
// auth didn't apply to the error it returns when nothing applies.
func TestDefaultCredentials_ReportsRuntimeAuthReason(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv("DATABRICKS_RUNTIME_VERSION", "17.3")
	missing := filepath.Join(t.TempDir(), "missing")
	chain := &defaultCredentials{chain: config.NewCredentialsChain(RuntimeCredentials{procDir: missing})}

	_, err := chain.Configure(t.Context(), &config.Config{})

	assert.ErrorIs(t, err, config.ErrCannotConfigureDefault)
	// The OS words the missing file's error.
	assert.ErrorContains(t, err, ". Runtime auth: open "+filepath.Join(missing, "host")+": ")
}

// Off Databricks compute runtime auth has nothing to report.
func TestDefaultCredentials_NoRuntimeAuthReasonOutsideDatabricksRuntime(t *testing.T) {
	testutil.CleanupEnvironment(t)
	chain := &defaultCredentials{chain: config.NewCredentialsChain(RuntimeCredentials{procDir: t.TempDir()})}

	_, err := chain.Configure(t.Context(), &config.Config{})

	assert.Equal(t, config.ErrCannotConfigureDefault, err)
}

// A configured host that isn't this workspace's only gets the token as a SPOG
// host on a Databricks domain that the configured workspace ID routes to this
// workspace. Each case here is refused before anything is sent to it.
func TestRuntimeCredentials_RefusesUnifiedHostsItCannotTrust(t *testing.T) {
	t.Setenv("DATABRICKS_RUNTIME_VERSION", "client.6.8")
	proxyURL := runtimeTestProxy(t, `{"oidc_endpoint":"https://workspace.cloud.databricks.com/oidc","workspace_id":"123","host_type":"workspace"}`)
	dir := writeRuntimeProcDir(t, proxyURL, map[string]string{"host": "{proxy}", "token": runtimeTestToken})
	testCases := []struct {
		name        string
		host        string
		workspaceID string
		trusted     bool
	}{
		{name: "not on a Databricks domain", host: "https://spog.example.com", workspaceID: "123"},
		{name: "no workspace ID", host: "https://spog.cloud.databricks.com", trusted: true},
		{name: "plain http", host: "http://spog.cloud.databricks.com", workspaceID: "123", trusted: true},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{Host: tc.host, WorkspaceID: tc.workspaceID}
			creds := RuntimeCredentials{procDir: dir, isTrustedUnifiedHost: func(string) bool { return tc.trusted }}

			cp, err := creds.Configure(t.Context(), cfg)

			assert.Nil(t, cp)
			assert.ErrorContains(t, err, "is not the workspace of this Databricks Runtime")
		})
	}
}

func TestIsDatabricksControlledDomain(t *testing.T) {
	for hostname, want := range map[string]bool{
		"acme.databricks.com":            true,
		"dogfood.staging.databricks.com": true,
		"dbc-1.cloud.databricks.com":     true,
		"adb-1.2.azuredatabricks.net":    true,
		"databricks.com.example.com":     false,
		"notdatabricks.com":              false,
		"spog.example.com":               false,
		"acme.databricksapps.com":        false,
	} {
		assert.Equal(t, want, isDatabricksControlledDomain(hostname), hostname)
	}
}

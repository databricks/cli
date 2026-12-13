package fakeworkspace

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sentinel is what the test watches for anything resolving might start or send: a server
// standing in for the workspace, the metadata service and the identity providers, and
// stubs on PATH for every helper the SDK may run.
type sentinel struct {
	server  *httptest.Server
	hits    atomic.Int64
	execLog string
}

func newSentinel(t *testing.T) *sentinel {
	testutil.CleanupEnvironment(t)
	s := &sentinel{}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		http.Error(w, "the test does not expect a request", http.StatusTeapot)
	}))
	t.Cleanup(s.server.Close)

	if runtime.GOOS != "windows" {
		bin := t.TempDir()
		s.execLog = filepath.Join(t.TempDir(), "exec.log")
		for _, name := range []string{"az", "gcloud", "databricks"} {
			script := "#!/bin/sh\necho " + name + " >> " + s.execLog + "\nexit 1\n"
			require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755))
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return s
}

func (s *sentinel) assertUntouched(t *testing.T) {
	assert.Zero(t, s.hits.Load(), "requests sent while resolving")
	if s.execLog != "" {
		_, err := os.Stat(s.execLog)
		assert.ErrorIs(t, err, os.ErrNotExist, "helper processes started while resolving")
	}
}

func writeConfigFile(t *testing.T, content string) string {
	path := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", path)
	return path
}

func TestResolveIdentityProfilesTouchNothing(t *testing.T) {
	cases := []struct {
		name    string
		profile string
	}{
		{"pat", "token = dapi-secret"},
		{"databricks-cli", "auth_type = databricks-cli"},
		{"azure-cli", "auth_type = azure-cli\nazure_tenant_id = tenant"},
		{"azure-client-secret", "azure_client_id = id\nazure_client_secret = secret\nazure_tenant_id = tenant"},
		{"oauth-m2m", "client_id = id\nclient_secret = secret"},
		{"metadata-service", "auth_type = metadata-service\nmetadata_service_url = METADATA"},
		{"google-credentials", "google_credentials = {\"type\": \"service_account\"}"},
		{"google-id", "google_service_account = sa@project.test"},
		{"host-only", ""},
	}
	for _, tc := range cases {
		for _, loaders := range []struct {
			name    string
			loaders []config.Loader
		}{
			{"default", nil},
			{"profile", databrickscfg.ProfileAuthLoaders},
		} {
			t.Run(tc.name+"/"+loaders.name, func(t *testing.T) {
				s := newSentinel(t)
				body := strings.ReplaceAll(tc.profile, "METADATA", s.server.URL+"/metadata")
				writeConfigFile(t, "[p]\nhost = "+s.server.URL+"\n"+body+"\n")

				cfg := &config.Config{Profile: "p", Loaders: loaders.loaders}
				id, err := ResolveIdentity(t.Context(), cfg)
				require.NoError(t, err)
				// Which credentials name a service principal is checked in principal_test.go.
				id.ServicePrincipal = ""
				assert.Equal(t, Identity{Host: s.server.URL}, id)
				s.assertUntouched(t)

				for _, attr := range config.ConfigAttributes {
					if attr.Sensitive {
						assert.True(t, attr.IsZero(cfg), "%s kept after resolving", attr.Name)
					}
				}
			})
		}
	}
}

func TestResolveIdentityEnvironmentTouchesNothing(t *testing.T) {
	cases := map[string]map[string]string{
		"pat":            {"DATABRICKS_TOKEN": "dapi-secret"},
		"oauth-m2m":      {"DATABRICKS_CLIENT_ID": "id", "DATABRICKS_CLIENT_SECRET": "secret"},
		"databricks-cli": {"DATABRICKS_AUTH_TYPE": "databricks-cli"},
		"azure-cli":      {"DATABRICKS_AUTH_TYPE": "azure-cli"},
		"github-oidc":    {"DATABRICKS_AUTH_TYPE": "github-oidc", "ACTIONS_ID_TOKEN_REQUEST_URL": "URL", "ACTIONS_ID_TOKEN_REQUEST_TOKEN": "secret"},
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			s := newSentinel(t)
			t.Setenv("DATABRICKS_HOST", s.server.URL)
			t.Setenv("DATABRICKS_WORKSPACE_ID", "123")
			for k, v := range vars {
				t.Setenv(k, strings.ReplaceAll(v, "URL", s.server.URL))
			}

			id, err := ResolveIdentity(t.Context(), &config.Config{})
			require.NoError(t, err)
			// Which credentials name a service principal is checked in principal_test.go.
			id.ServicePrincipal = ""
			assert.Equal(t, Identity{Host: s.server.URL, WorkspaceID: "123"}, id)
			s.assertUntouched(t)
		})
	}
}

// The sentinel sees what resolving would do if it went as far as authenticating, so the
// tests above are not passing because the sentinel is blind.
func TestSentinelSeesAuthentication(t *testing.T) {
	s := newSentinel(t)
	writeConfigFile(t, "[p]\nhost = "+s.server.URL+"\nclient_id = id\nclient_secret = secret\n")
	cfg := &config.Config{Profile: "p", HTTPTimeoutSeconds: 5, RetryTimeoutSeconds: 1}
	require.NoError(t, cfg.EnsureResolved())
	// Resolving without the guards asks the host for its metadata; count only what
	// authenticating sends.
	s.hits.Store(0)
	_ = cfg.Authenticate(&http.Request{Header: http.Header{}})
	assert.NotZero(t, s.hits.Load())
}

func TestResolveIdentityNoHost(t *testing.T) {
	newSentinel(t)
	id, err := ResolveIdentity(t.Context(), &config.Config{})
	require.NoError(t, err)
	assert.Equal(t, Identity{}, id)
}

func TestResolveIdentityNormalizesHost(t *testing.T) {
	newSentinel(t)
	writeConfigFile(t, "[p]\nhost = https://my-workspace.test/\nworkspace_id = 42\naccount_id = acc\n")
	id, err := ResolveIdentity(t.Context(), &config.Config{Profile: "p"})
	require.NoError(t, err)
	assert.Equal(t, Identity{Host: "https://my-workspace.test", WorkspaceID: "42", AccountID: "acc"}, id)
}

func TestResolveIdentityMissingProfile(t *testing.T) {
	newSentinel(t)
	writeConfigFile(t, "[p]\nhost = https://my-workspace.test\n")
	_, err := ResolveIdentity(t.Context(), &config.Config{Profile: "missing"})
	assert.ErrorContains(t, err, "has no missing profile configured")
}

func TestResolveIdentityAzureResourceIDWithoutHost(t *testing.T) {
	newSentinel(t)
	cfg := &config.Config{
		AzureResourceID: "/subscriptions/s/resourceGroups/g/providers/Microsoft.Databricks/workspaces/w",
		AuthType:        "azure-cli",
	}
	_, err := ResolveIdentity(t.Context(), cfg)
	assert.ErrorContains(t, err, "set workspace.host")
}

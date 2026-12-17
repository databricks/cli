package internal

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

const dmsAPIPath = "/api/2.0/bundle/deployments"

// Deployment TreeNodes use the generic workspace-objects permissions API.
var liteboxPermissionTypes = []string{"directories", "files", "notebooks", "workspace-objects"}

// configureDMSLitebox routes DMS and workspace hierarchy/ACLs to Litebox while
// keeping ordinary file content in testserver.
func configureDMSLitebox(t *testing.T, server *testserver.Server) {
	t.Helper()
	settings := loadDMSLiteboxSettings(t)
	if settings == nil {
		return
	}
	dmsURL := liteboxURL(t, settings.URL)

	cert, err := tls.LoadX509KeyPair(settings.Cert, settings.Key)
	require.NoError(t, err, "load Litebox client certificate and key")
	pem, err := os.ReadFile(settings.CA)
	require.NoError(t, err, "read Litebox CA certificate")
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(pem), "invalid Litebox certificate")
	// The LITE gateway uses the service's test certificate.
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
			RootCAs:      roots,
			ServerName:   "deployment-metadata-service.svc.cluster.local",
		},
		ForceAttemptHTTP2: true,
	}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	handler := func(r testserver.Request) any {
		target := *dmsURL
		target.Path, target.RawPath, target.RawQuery = r.URL.Path, r.URL.RawPath, r.URL.RawQuery
		req, err := http.NewRequestWithContext(r.Context, r.Method, target.String(), bytes.NewReader(r.Body))
		if err != nil {
			return liteboxFailure(err)
		}
		req.Header = r.Headers.Clone()
		req.Header.Del("Authorization")
		req.Header.Del("Accept-Encoding")
		// Fixed test identity; this adapter only connects to a local LITE fixture.
		req.Header.Set("X-Databricks-Org-Id", "456")
		req.Header.Set("X-Databricks-Workspace-Id", "456")
		req.Header.Set("X-Databricks-User-Id", testserver.TestUser.Id)
		req.Header.Set("X-Databricks-User-Name", testserver.TestUser.UserName)
		resp, err := client.Do(req)
		if err != nil {
			return liteboxFailure(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return liteboxFailure(err)
		}
		return testserver.Response{StatusCode: resp.StatusCode, Headers: resp.Header, Body: body}
	}
	routeLitebox(server, handler)
}

func liteboxURL(t *testing.T, endpoint string) *url.URL {
	t.Helper()
	u, err := url.Parse(endpoint)
	require.NoError(t, err, "invalid DMS LITE gateway URL")
	ip := net.ParseIP(u.Hostname())
	require.True(t, u.Scheme == "https" && (u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())) &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Path == "" || u.Path == "/"),
		"DMS LITE gateway URL must be an HTTPS loopback origin")
	return u
}

func isDMSPath(path string) bool {
	return path == dmsAPIPath || strings.HasPrefix(path, dmsAPIPath+"/")
}

func isLiteboxPath(path string) bool {
	if isDMSPath(path) {
		return true
	}
	if strings.HasPrefix(path, "/api/2.0/workspace-files/") {
		return false
	}
	if strings.HasPrefix(path, "/api/2.0/workspace/") {
		switch path {
		case "/api/2.0/workspace/import", "/api/2.0/workspace/export", "/api/2.0/workspace/list":
			// File sync must list the same files that testserver stores.
			return false
		}
		return true
	}
	for _, objectType := range liteboxPermissionTypes {
		if strings.HasPrefix(path, "/api/2.0/permissions/"+objectType+"/") {
			return true
		}
	}
	return false
}

func routeLitebox(server *testserver.Server, handler testserver.HandlerFunc) {
	// Without a PATCH route, ServeMux returns 405 before Dispatch or NotFound.
	for _, objectType := range liteboxPermissionTypes {
		server.Handle(http.MethodPatch, "/api/2.0/permissions/"+objectType+"/{object_id}", handler)
	}
	dispatch := server.Dispatch
	server.Dispatch = func(w http.ResponseWriter, r *http.Request, h testserver.HandlerFunc, vars map[string]string) {
		switch r.URL.Path {
		case "/api/2.0/workspace/mkdirs":
			local := h
			h = func(req testserver.Request) any {
				response := handler(req).(testserver.Response)
				if response.StatusCode >= 200 && response.StatusCode < 300 {
					// DMS needs the hierarchy; testserver needs parents for file imports.
					local(req)
				}
				return response
			}
		case "/api/2.0/workspace/get-status":
			local := h
			h = func(req testserver.Request) any {
				// Lakeview and the repos API create dashboards and Git folders in testserver
				// only, so Litebox doesn't know them.
				statusPath := req.URL.Query().Get("path")
				if req.Workspace.FileExists(statusPath) || req.Workspace.DashboardExists(statusPath) ||
					req.Workspace.RepoExists(statusPath) {
					return local(req)
				}
				response := handler(req).(testserver.Response)
				if req.URL.Query().Get("return_git_info") != "true" || response.StatusCode < 200 || response.StatusCode >= 300 {
					return response
				}
				// A folder that mkdirs made inside a Git folder lives in Litebox, which never saw
				// the repo, so its Git info comes from testserver.
				// Ask the workspace itself, not the registered handler, which a test can stub.
				return withTestserverGitInfo(response, req.Workspace.WorkspaceGetStatus(statusPath, true, false))
			}
		case "/api/2.0/workspace/delete":
			local := h
			h = func(req testserver.Request) any {
				var input struct {
					Path      string `json:"path"`
					Recursive bool   `json:"recursive"`
				}
				parsed := json.Unmarshal(req.Body, &input) == nil
				if parsed && (req.Workspace.FileExists(input.Path) || req.Workspace.DashboardExists(input.Path)) {
					return local(req)
				}
				if parsed && req.Workspace.RepoExists(input.Path) {
					// testserver keeps a mkdirs at or under the Git folder, which seeds its root,
					// only once Litebox accepted it, so a root directory there means Litebox
					// holds folders that a recursive delete must clear first. testserver stores
					// the /Workspace spelling apart, so a mkdirs under either spelling counts;
					// Litebox answers 404 when it holds neither.
					if input.Recursive && (req.Workspace.DirectoryExists(input.Path) ||
						req.Workspace.DirectoryExists(otherWorkspaceSpelling(input.Path))) {
						response := handler(req).(testserver.Response)
						if (response.StatusCode < 200 || response.StatusCode >= 300) && response.StatusCode != http.StatusNotFound {
							return response
						}
					}
					return local(req)
				}
				// Litebox holds only the folders, so a folder whose files live in testserver
				// looks empty to it. testserver refuses that delete without changing anything.
				if !input.Recursive && req.Workspace.DirectoryHasChildren(input.Path) {
					return local(req)
				}
				response := handler(req).(testserver.Response)
				if response.StatusCode >= 200 && response.StatusCode < 300 {
					// Removing a LITE directory must clear its testserver file contents.
					local(req)
				}
				return response
			}
		default:
			if isLiteboxPath(r.URL.Path) {
				h = handler
			}
		}
		dispatch(w, r, h, vars)
	}
	notFound := server.NotFound
	server.NotFound = func(w http.ResponseWriter, r *http.Request) {
		if isLiteboxPath(r.URL.Path) {
			dispatch(w, r, handler, nil)
			return
		}
		notFound(w, r)
	}
}

// otherWorkspaceSpelling returns p with its /Workspace prefix removed, or added when it has none.
func otherWorkspaceSpelling(p string) string {
	if p == "/Workspace" || strings.HasPrefix(p, "/Workspace/") {
		return strings.TrimPrefix(p, "/Workspace")
	}
	return "/Workspace" + p
}

// gitInfoFields are the get-status fields testserver adds for an object inside a Git folder.
var gitInfoFields = []string{"git_info", "directory_info"}

// withTestserverGitInfo returns Litebox's get-status answer with the Git folder fields of
// testserver's answer for the same path, when testserver also holds the object, as it does for a
// folder that mkdirs made, and places it in a Git folder. If testserver places the object in a Git
// folder but Litebox's 2xx body is not a workspace object, the request fails rather than lose the
// Git info.
func withTestserverGitInfo(litebox, local testserver.Response) testserver.Response {
	if local.StatusCode != 0 && local.StatusCode != http.StatusOK {
		return litebox
	}
	localJSON, err := json.Marshal(local.Body)
	if err != nil {
		return liteboxFailure(err)
	}
	var localFields map[string]json.RawMessage
	if err := json.Unmarshal(localJSON, &localFields); err != nil {
		return liteboxFailure(err)
	}
	if _, ok := localFields["git_info"]; !ok {
		return litebox
	}

	// The Litebox handler returns the body it read, which on a 2xx is a workspace object. Any other
	// body would drop the Git info without a trace, so it fails the request instead.
	raw, ok := litebox.Body.([]byte)
	var fields map[string]json.RawMessage
	if !ok || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]string{
			"error_code": "LITEBOX_UNEXPECTED_RESPONSE",
			"message":    "get-status from Litebox returned no workspace object to add the Git info to",
		}}
	}
	for _, key := range gitInfoFields {
		if value, ok := localFields[key]; ok {
			fields[key] = value
		}
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return liteboxFailure(err)
	}
	headers := litebox.Headers.Clone()
	// The body changed length.
	headers.Del("Content-Length")
	return testserver.Response{StatusCode: litebox.StatusCode, Headers: headers, Body: body}
}

func liteboxFailure(err error) testserver.Response {
	return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]string{
		"error_code": "LITEBOX_CONNECTION_ERROR",
		"message":    err.Error(),
	}}
}

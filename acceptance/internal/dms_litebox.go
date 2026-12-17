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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go/service/workspace"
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
	// Git folders are nodes of Litebox's workspace hierarchy, which Dispatch creates in both
	// places. Litebox doesn't list Git folders or serve snapshots.
	if strings.HasPrefix(path, "/api/2.0/repos/") {
		return path != "/api/2.0/repos/snapshots" && !strings.HasPrefix(path, "/api/2.0/repos/snapshots/")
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
				if req.Workspace.FileExists(req.URL.Query().Get("path")) {
					return local(req)
				}
				return handler(req)
			}
		case "/api/2.0/workspace/delete":
			local := h
			h = func(req testserver.Request) any {
				var input struct {
					Path      string `json:"path"`
					Recursive bool   `json:"recursive"`
				}
				if json.Unmarshal(req.Body, &input) == nil && req.Workspace.FileExists(input.Path) {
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
		case "/api/2.0/repos":
			if r.Method == http.MethodPost {
				h = mirrorLiteboxRepo(handler, h)
			}
		default:
			if strings.HasPrefix(r.URL.Path, "/api/2.0/repos/") && isLiteboxPath(r.URL.Path) {
				h = mirrorLiteboxRepo(handler, h)
			} else if isLiteboxPath(r.URL.Path) {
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

// mirrorLiteboxRepo serves a Repos request from Litebox and keeps testserver's copy of the
// Git folder in step, under Litebox's ID: testserver holds the folder's files and answers
// get-status for them, Git metadata included.
func mirrorLiteboxRepo(litebox, local testserver.HandlerFunc) testserver.HandlerFunc {
	return func(req testserver.Request) any {
		response := litebox(req).(testserver.Response)
		ok := response.StatusCode >= 200 && response.StatusCode < 300
		switch req.Method {
		case http.MethodPost:
			repo, found := liteboxRepoInfo(response)
			if !ok || !found {
				return response
			}
			// testserver keys files by the path the caller used, which may carry /Workspace.
			var input struct {
				Path string `json:"path"`
			}
			_ = json.Unmarshal(req.Body, &input)
			if input.Path != "" {
				repo.Path = input.Path
			}
			req.Workspace.RegisterRepo(repo)
		case http.MethodPatch:
			// An update answers with an empty body, so read the Git folder back.
			if !ok {
				return response
			}
			get := req
			get.Method, get.Body = http.MethodGet, nil
			repo, found := liteboxRepoInfo(litebox(get).(testserver.Response))
			if !found {
				return response
			}
			unlock := req.Workspace.LockUnlock()
			existing, mirrored := req.Workspace.Repos[strconv.FormatInt(repo.Id, 10)]
			unlock()
			if mirrored {
				repo.Path = existing.Path
				req.Workspace.RegisterRepo(repo)
			}
		case http.MethodDelete:
			// Only a delete Litebox did clears the copy: after a lost response, a newer Git
			// folder may hold the same path, and testserver clears files by path.
			if ok {
				local(req)
			}
		}
		return response
	}
}

func liteboxRepoInfo(response testserver.Response) (workspace.RepoInfo, bool) {
	var repo workspace.RepoInfo
	body, _ := response.Body.([]byte)
	ok := response.StatusCode == http.StatusOK && json.Unmarshal(body, &repo) == nil && repo.Id != 0
	return repo, ok
}

func liteboxFailure(err error) testserver.Response {
	return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]string{
		"error_code": "LITEBOX_CONNECTION_ERROR",
		"message":    err.Error(),
	}}
}

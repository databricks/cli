package internal

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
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
		case "/api/2.0/snapshots":
			local := h
			h = func(req testserver.Request) any {
				response := handler(req).(testserver.Response)
				if response.StatusCode < 200 || response.StatusCode >= 300 {
					return response
				}
				// Litebox holds the snapshot's folder, which get-status reads; testserver
				// keeps the record that the inspect and break glass APIs read. Both must
				// name the same folder, or a later read finds the snapshot missing, so
				// check Litebox's folder before testserver records one.
				expected, err := expectedSnapshotPath(req)
				var liteboxPath string
				if err == nil {
					liteboxPath, err = snapshotPath(response.Body)
				}
				if err == nil && liteboxPath != expected {
					err = fmt.Errorf("snapshot paths differ: Litebox created %s, testserver expects %s", liteboxPath, expected)
				}
				if err != nil {
					return liteboxFailure(err)
				}
				result := local(req)
				body := result
				if r, ok := result.(testserver.Response); ok {
					if r.StatusCode < 200 || r.StatusCode >= 300 {
						return r
					}
					body = r.Body
				}
				localPath, err := snapshotPath(body)
				if err == nil && localPath != liteboxPath {
					err = fmt.Errorf("snapshot paths differ: Litebox created %s, testserver %s", liteboxPath, localPath)
				}
				if err != nil {
					return liteboxFailure(err)
				}
				return result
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

// snapshotRoot is the root that testserver's snapshot root path API returns.
const snapshotRoot = "/Workspace/Users/" + testserver.SnapshotRootUUID + "/.snapshots/"

// expectedSnapshotPath is the content folder that testserver's snapshot create handler
// records for the request's relative_path. It refuses a relative_path that path.Clean
// changes, since testserver's workspace cleans the path it creates.
func expectedSnapshotPath(req testserver.Request) (string, error) {
	_, params, err := mime.ParseMediaType(req.Headers.Get("Content-Type"))
	if err != nil {
		return "", fmt.Errorf("read snapshot create request: %w", err)
	}
	mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return "", fmt.Errorf("read relative_path of snapshot create request: %w", err)
		}
		if part.FormName() != "relative_path" {
			continue
		}
		relativePath, err := io.ReadAll(part)
		if err != nil {
			return "", fmt.Errorf("read relative_path of snapshot create request: %w", err)
		}
		expected := snapshotRoot + string(relativePath) + "/snapshot"
		if path.Clean(expected) != expected {
			return "", fmt.Errorf("snapshot relative_path %q is not a clean path", relativePath)
		}
		return expected, nil
	}
}

// snapshotPath reads snapshot.path from a snapshot create response: Litebox's raw body, or
// the value testserver's handler returns.
func snapshotPath(body any) (string, error) {
	raw, ok := body.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return "", err
		}
	}
	var created struct {
		Snapshot struct {
			Path string `json:"path"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		return "", fmt.Errorf("read snapshot create response: %w", err)
	}
	if created.Snapshot.Path == "" {
		return "", errors.New("snapshot create response has no snapshot path")
	}
	return created.Snapshot.Path, nil
}

func liteboxFailure(err error) testserver.Response {
	return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]string{
		"error_code": "LITEBOX_CONNECTION_ERROR",
		"message":    err.Error(),
	}}
}

package internal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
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
//
// caseToken is the token of the test that owns the server, so that requests the
// test sends with another token, such as a fixed one in its .databrickscfg, stay
// in its own case folder. On Litebox every test gets its own server.
func configureDMSLitebox(t *testing.T, server *testserver.Server, caseToken string) {
	t.Helper()
	settings := loadDMSLiteboxSettings(t)
	if settings == nil {
		return
	}
	dmsURL := liteboxURL(t, settings.URL)
	client := newLiteboxClient(t, settings)
	t.Cleanup(client.CloseIdleConnections)
	caseHome := liteboxCaseHome(caseToken)
	handler := func(r testserver.Request) any {
		if err := ensureLiteboxCase(r.Context, client, dmsURL, caseHome); err != nil {
			return liteboxFailure(err)
		}
		target := *dmsURL
		target.Path, target.RawPath, target.RawQuery = r.URL.Path, r.URL.RawPath, r.URL.RawQuery
		query, changed := r.URL.Query(), false
		for _, values := range query {
			for i, value := range values {
				values[i] = toLiteboxCase(value, caseHome)
				changed = changed || values[i] != value
			}
		}
		if changed {
			target.RawQuery = query.Encode()
		}
		body := []byte(toLiteboxCase(string(r.Body), caseHome))
		req, err := http.NewRequestWithContext(r.Context, r.Method, target.String(), bytes.NewReader(body))
		if err != nil {
			return liteboxFailure(err)
		}
		req.Header = r.Headers.Clone()
		req.Header.Del("Authorization")
		req.Header.Del("Accept-Encoding")
		req.Header.Del("Content-Length")
		setLiteboxIdentity(req)
		resp, err := client.Do(req)
		if err != nil {
			return liteboxFailure(err)
		}
		defer resp.Body.Close()
		body, err = io.ReadAll(resp.Body)
		if err != nil {
			return liteboxFailure(err)
		}
		resp.Header.Del("Content-Length")
		body = bytes.ReplaceAll(body, []byte(caseHome), []byte(liteboxHome))
		return testserver.Response{StatusCode: resp.StatusCode, Headers: resp.Header, Body: body}
	}
	routeLitebox(server, handler)
}

func newLiteboxClient(t *testing.T, settings *dmsLiteboxSettings) *http.Client {
	t.Helper()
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
	return &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Fixed test identity; this adapter only connects to a local LITE fixture.
func setLiteboxIdentity(req *http.Request) {
	req.Header.Set("X-Databricks-Org-Id", "456")
	req.Header.Set("X-Databricks-Workspace-Id", "456")
	req.Header.Set("X-Databricks-User-Id", testserver.TestUser.Id)
	req.Header.Set("X-Databricks-User-Name", testserver.TestUser.UserName)
}

// Litebox keeps one workspace tree for every test case, and all cases share one
// identity, so cases must never share mutable Litebox state: each case works
// inside its own folder under the user's home, keyed by its per-test token. The
// adapter maps the home to that folder on the way in and back on the way out, so
// outputs don't change. Paths outside the home, such as /Shared or a service
// principal's home, are not isolated, and neither are workspace-wide reads such
// as listing all deployments. A Litebox user per case would also isolate
// cases, but home folders can't be deleted, and the state they leave behind slows
// every later request.
var liteboxHome = "/Users/" + testserver.TestUser.UserName

// liteboxCaseHomes holds each case folder that Litebox may have, with true once
// its creation is confirmed. A folder whose mkdirs response was lost is still
// cleaned up.
var liteboxCaseHomes sync.Map

// liteboxCaseHome keys the folder by the test's token.
func liteboxCaseHome(token string) string {
	sum := sha256.Sum256([]byte(token))
	return liteboxHome + "/.cli-cases/" + hex.EncodeToString(sum[:])
}

// ensureLiteboxCase creates the case folder before the case's first request,
// since the case reads it as its existing home.
func ensureLiteboxCase(ctx context.Context, client *http.Client, base *url.URL, caseHome string) error {
	if created, _ := liteboxCaseHomes.Load(caseHome); created == true {
		return nil
	}
	liteboxCaseHomes.LoadOrStore(caseHome, false)
	status, body, err := postLitebox(ctx, client, base, "/api/2.0/workspace/mkdirs", map[string]any{"path": caseHome})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("create Litebox test case folder: %d: %s", status, body)
	}
	liteboxCaseHomes.Store(caseHome, true)
	return nil
}

func postLitebox(ctx context.Context, client *http.Client, base *url.URL, path string, input any) (int, []byte, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return 0, nil, err
	}
	target := *base
	target.Path = path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	setLiteboxIdentity(req)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

// toLiteboxCase replaces liteboxHome with caseHome in each path that starts with
// it, optionally after "/Workspace" and with doubled slashes, which the workspace
// API collapses, and is followed by "/", the end of the string, or JSON or
// query syntax. Paths such as
// "/Users/tester@databricks.com.other" or "/Shared/Users/tester@databricks.com"
// stay as they are.
func toLiteboxCase(s, caseHome string) string {
	var out strings.Builder
	done := 0
	for {
		i := strings.Index(s[done:], liteboxHome)
		if i < 0 {
			out.WriteString(s[done:])
			return out.String()
		}
		i += done
		end := i + len(liteboxHome)
		out.WriteString(s[done:i])
		// Look at the whole string before the match, so a home inside a path,
		// such as one after an earlier match, stays as it is.
		before := strings.TrimRight(s[:i], "/")
		before = strings.TrimRight(strings.TrimSuffix(before, "/Workspace"), "/")
		startsPath := before == "" || !isPathByte(before[len(before)-1])
		endsHome := end == len(s) || s[end] == '/' || !isPathByte(s[end])
		if startsPath && endsHome {
			out.WriteString(caseHome)
		} else {
			out.WriteString(liteboxHome)
		}
		done = end
	}
}

// isPathByte reports whether c can be part of a workspace path, as opposed to the
// JSON or query syntax around one.
func isPathByte(c byte) bool {
	return c >= ' ' && strings.IndexByte(`"'&,=`, c) < 0
}

// holdsLiteboxCases reports whether p is the user's home or one of its
// ancestors. A delete of one of them would remove every case's folder, and the
// adapter would map the home to the case folder, so it is refused before it
// reaches Litebox or testserver.
func holdsLiteboxCases(p string) bool {
	p = path.Clean("/" + p)
	if p == "/Workspace" || strings.HasPrefix(p, "/Workspace/") {
		p = path.Clean("/" + strings.TrimPrefix(p, "/Workspace"))
	}
	return p == liteboxHome || strings.HasPrefix(liteboxHome, strings.TrimSuffix(p, "/")+"/")
}

// cleanupLiteboxCase deletes the test case's Litebox folder, if the case made
// one, when the test ends, since every folder left behind slows later requests.
func cleanupLiteboxCase(t *testing.T, token string) {
	settings := loadDMSLiteboxSettings(t)
	if settings == nil {
		return
	}
	base := liteboxURL(t, settings.URL)
	caseHome := liteboxCaseHome(token)
	t.Cleanup(func() {
		if _, ok := liteboxCaseHomes.LoadAndDelete(caseHome); !ok {
			return
		}
		client := newLiteboxClient(t, settings)
		defer client.CloseIdleConnections()
		// t.Context() is canceled before cleanups run.
		ctx := context.WithoutCancel(t.Context())
		status, body, err := postLitebox(ctx, client, base, "/api/2.0/workspace/delete", map[string]any{"path": caseHome, "recursive": true})
		require.NoError(t, err, "delete Litebox test case folder")
		if status != http.StatusNotFound && (status < 200 || status >= 300) {
			t.Errorf("delete Litebox test case folder: %d: %s", status, body)
		}
	})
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
				parsed := json.Unmarshal(req.Body, &input) == nil
				if parsed && holdsLiteboxCases(input.Path) {
					return testserver.Response{StatusCode: http.StatusForbidden, Body: map[string]string{
						"error_code": "PERMISSION_DENIED",
						"message":    "Cannot delete " + input.Path + ": it holds the Litebox test case folders.",
					}}
				}
				if parsed && req.Workspace.FileExists(input.Path) {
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

func liteboxFailure(err error) testserver.Response {
	return testserver.Response{StatusCode: http.StatusBadGateway, Body: map[string]string{
		"error_code": "LITEBOX_CONNECTION_ERROR",
		"message":    err.Error(),
	}}
}

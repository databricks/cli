package testserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hostsTestToken = "dbapi-hosts-test"

func sendTo(t *testing.T, method, url string, body []byte) (int, string) {
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+hostsTestToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(data)
}

// hostNotFound answers a request no route of a test's host matches.
func hostNotFound(testserver.Request) any {
	return testserver.Response{StatusCode: http.StatusNotFound, Body: "no such route"}
}

func setFault(t *testing.T, server *testserver.Server, rule map[string]any) {
	body, err := json.Marshal(rule)
	require.NoError(t, err)
	status, _ := sendTo(t, "POST", server.URL+"/__testserver/fault", body)
	require.Equal(t, http.StatusOK, status)
}

// A named host serves its own routes against the same fake workspaces, and its
// requests go through serve like the workspace's.
func TestServerNamedHost(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	var mu sync.Mutex
	var requests []string
	server.RequestCallback = func(req *testserver.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, req.Method+" "+req.URL.Path)
	}

	other := server.AddHost("other", hostNotFound)
	require.NotEqual(t, server.URL, other)
	assert.Equal(t, other, server.AddHost("other", hostNotFound), "adding a host twice returns the first")

	server.HandleOn("other", "GET", "/dir-exists", func(req testserver.Request) any {
		return strconv.FormatBool(req.Workspace.DirectoryExists("/a"))
	})

	status, _ := sendTo(t, "PUT", server.URL+"/api/2.0/fs/directories/a", nil)
	require.Equal(t, http.StatusOK, status)

	status, body := sendTo(t, "GET", other+"/dir-exists", nil)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "true", body, "the host sees the workspace's state")

	status, body = sendTo(t, "GET", other+"/missing", nil)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Equal(t, "no such route", body)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{
		"PUT /api/2.0/fs/directories/a",
		"GET /dir-exists",
		"GET /missing",
	}, requests, "the request log sees every host's requests")
}

// Every host answers a port-classification probe with a 200 and leaves it out
// of the request log, as the workspace host does. See IsLocalhostProbe.
func TestServerHostsIgnoreLocalhostProbes(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	var mu sync.Mutex
	var requests []string
	server.RequestCallback = func(req *testserver.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, req.Method+" "+req.URL.Path)
	}
	other := server.AddHost("other", func(testserver.Request) any {
		return testserver.Response{StatusCode: http.StatusNotFound}
	})

	for _, url := range []string{server.URL, other} {
		req, err := http.NewRequest(http.MethodHead, url+"/", nil)
		require.NoError(t, err)
		req.Host = "localhost"
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode, url)
	}

	mu.Lock()
	defer mu.Unlock()
	assert.Empty(t, requests)
}

// A fault rule that names a host fires only on that host; one that names none
// fires on every host.
func TestServerFaultOnHost(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", hostNotFound)
	ok := func(testserver.Request) any { return "ok" }
	server.Handle("GET", "/x", ok)
	server.HandleOn("other", "GET", "/x", ok)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 503, "body": "other", "times": 1, "host": "other"})

	status, _ := sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusOK, status, "the rule names the other host")
	status, body := sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "other", body)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 504, "body": "any", "times": 2})

	status, _ = sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusGatewayTimeout, status)
	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusGatewayTimeout, status)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 502, "body": "workspace", "times": 1, "host": testserver.WorkspaceHost})

	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusOK, status)
	status, _ = sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusBadGateway, status)
}

// A fault rule for a host the server doesn't have is refused, so a mistyped
// host fails the test instead of a rule that never fires.
func TestServerFaultOnUnknownHost(t *testing.T) {
	server := testserver.New(t)
	server.AddHost("other", hostNotFound)
	body, err := json.Marshal(map[string]any{"pattern": "GET /x", "status_code": 503, "times": 1, "host": "Other"})
	require.NoError(t, err)
	status, out := sendTo(t, "POST", server.URL+"/__testserver/fault", body)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Contains(t, out, "unknown host Other")
}

// Rules for the same pattern on different hosts stand side by side, and each
// fires on its own host. A rule replaces only the one for the same host and
// pattern.
func TestServerFaultRulesForSamePatternOnTwoHosts(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", hostNotFound)
	ok := func(testserver.Request) any { return "ok" }
	server.Handle("GET", "/x", ok)
	server.HandleOn("other", "GET", "/x", ok)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 503, "body": "other", "times": 1, "host": "other"})
	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 502, "body": "workspace", "times": 1, "host": testserver.WorkspaceHost})

	status, body := sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "other", body)
	status, body = sendTo(t, "GET", server.URL+"/x", nil)
	assert.Equal(t, http.StatusBadGateway, status, "the other host's rule left the workspace's in place")
	assert.Equal(t, "workspace", body)

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 403, "body": "first", "times": 100, "host": "other"})
	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 504, "body": "second", "times": 1, "host": "other"})

	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusGatewayTimeout, status)
	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusOK, status, "the second rule replaced the first")
}

// A rule that names the host fires before one that names none for the same
// pattern, which fires once the named one is spent.
func TestServerFaultOnHostBeforeAnyHost(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", hostNotFound)
	server.HandleOn("other", "GET", "/x", func(testserver.Request) any { return "ok" })

	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 403, "body": "any", "times": 1})
	setFault(t, server, map[string]any{"pattern": "GET /x", "status_code": 503, "body": "other", "times": 1, "host": "other"})

	status, _ := sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusServiceUnavailable, status)
	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = sendTo(t, "GET", other+"/x", nil)
	assert.Equal(t, http.StatusOK, status)
}

// TestServerKillTarget is the process TestServerKillRuleSeesPresignedToken
// kills. It only runs as that test's child.
func TestServerKillTarget(t *testing.T) {
	if os.Getenv("TESTSERVER_KILL_TARGET") == "" {
		t.Skip("run by TestServerKillRuleSeesPresignedToken")
	}
	time.Sleep(time.Minute)
}

// A kill rule fires on a presigned request, which carries no Authorization
// header: the storage host finds the request's token by the key in its path,
// as serve does, and kill rules are the token's.
func TestServerKillRuleSeesPresignedToken(t *testing.T) {
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	status, out := sendTo(t, "POST", server.URL+"/api/2.0/fs/files/hello.txt?action=initiate-upload", nil)
	require.Equal(t, http.StatusOK, status, out)
	var initiated struct {
		MultipartUpload struct {
			SessionToken string `json:"session_token"`
		} `json:"multipart_upload"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &initiated))
	body, err := json.Marshal(map[string]any{"path": "/hello.txt", "session_token": initiated.MultipartUpload.SessionToken, "start_part_number": 1, "count": 1})
	require.NoError(t, err)
	status, out = sendTo(t, "POST", server.URL+"/api/2.0/fs/create-upload-part-urls", body)
	require.Equal(t, http.StatusOK, status, out)
	var urls struct {
		UploadPartURLs []struct {
			URL string `json:"url"`
		} `json:"upload_part_urls"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &urls))
	require.Len(t, urls.UploadPartURLs, 1)
	partURL, err := url.Parse(urls.UploadPartURLs[0].URL)
	require.NoError(t, err)

	body, err = json.Marshal(map[string]any{"pattern": "PUT " + partURL.Path, "times": 1})
	require.NoError(t, err)
	status, out = sendTo(t, "POST", server.URL+"/__testserver/kill", body)
	require.Equal(t, http.StatusOK, status, out)

	target := exec.Command(os.Args[0], "-test.run=^TestServerKillTarget$")
	target.Env = append(os.Environ(), "TESTSERVER_KILL_TARGET=1")
	require.NoError(t, target.Start())
	exited := make(chan error, 1)
	go func() { exited <- target.Wait() }()

	// As a presigned URL takes no credentials, the part is sent without them.
	req, err := http.NewRequest(http.MethodPut, partURL.String(), bytes.NewReader([]byte("hello")))
	require.NoError(t, err)
	req.Header.Set("User-Agent", "cli/0.0.0 test-pid/"+strconv.Itoa(target.Process.Pid))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()

	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		_ = target.Process.Kill()
		t.Fatal("the kill rule did not fire on the presigned request")
	}
}

// A rule can name a host and add response headers at once: the headers come
// with the fault on that host only.
func TestServerFaultOnHostWithHeaders(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", hostNotFound)
	ok := func(testserver.Request) any { return "ok" }
	server.Handle("PUT", "/x", ok)
	server.HandleOn("other", "PUT", "/x", ok)

	setFault(t, server, map[string]any{
		"pattern":     "PUT /x",
		"status_code": 503,
		"body":        "other",
		"times":       1,
		"host":        "other",
		"headers":     map[string]string{"Retry-After": "2"},
	})

	put := func(url string) (int, http.Header) {
		req, err := http.NewRequest(http.MethodPut, url, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+hostsTestToken)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode, resp.Header
	}

	status, header := put(server.URL + "/x")
	assert.Equal(t, http.StatusOK, status, "the rule names the other host")
	assert.Empty(t, header.Get("Retry-After"))

	status, header = put(other + "/x")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "2", header.Get("Retry-After"))
}

// Rules for one pattern, one naming a host and one naming none, each carry
// their own headers: a response gets the headers of the rule that fired.
func TestServerFaultHeadersComeFromTheRuleThatFired(t *testing.T) {
	server := testserver.New(t)
	other := server.AddHost("other", hostNotFound)
	ok := func(testserver.Request) any { return "ok" }
	server.Handle("PUT", "/x", ok)
	server.HandleOn("other", "PUT", "/x", ok)

	setFault(t, server, map[string]any{
		"pattern": "PUT /x", "status_code": 503, "body": "any", "times": 2,
		"headers": map[string]string{"Retry-After": "1"},
	})
	setFault(t, server, map[string]any{
		"pattern": "PUT /x", "status_code": 429, "body": "other", "times": 1, "host": "other",
		"headers": map[string]string{"Retry-After": "7"},
	})

	put := func(url string) (int, http.Header) {
		req, err := http.NewRequest(http.MethodPut, url, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+hostsTestToken)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode, resp.Header
	}

	status, header := put(other + "/x")
	assert.Equal(t, http.StatusTooManyRequests, status, "the rule that names the host fires first")
	assert.Equal(t, "7", header.Get("Retry-After"))

	status, header = put(other + "/x")
	assert.Equal(t, http.StatusServiceUnavailable, status, "then the rule that names none")
	assert.Equal(t, "1", header.Get("Retry-After"))

	status, header = put(server.URL + "/x")
	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Equal(t, "1", header.Get("Retry-After"))

	status, header = put(server.URL + "/x")
	assert.Equal(t, http.StatusOK, status, "both rules are spent")
	assert.Empty(t, header.Get("Retry-After"))
}

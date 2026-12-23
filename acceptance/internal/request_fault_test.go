package internal

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func get(t *testing.T, url string) int {
	resp, err := http.Get(url)
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func TestRequestFaultDropsRetriedAttempt(t *testing.T) {
	run := &FaultRun{Planned: &testserver.RequestFault{Request: "GET /api/2.0/ok", Occurrence: 2, Kind: testserver.FaultUnavailable}}
	outputDir := t.TempDir()
	stubs := []ServerStub{
		{Pattern: "GET /api/2.0/ok", Response: testserver.Response{Body: "{}"}},
		// A stub answering with an error keeps every attempt recorded, fault or not.
		{Pattern: "GET /api/2.0/stub-error", Response: testserver.Response{StatusCode: 503, Body: "{}"}},
	}
	url, _ := startLocalServer(t, stubs, true, false, nil, outputDir, run, false)

	assert.Equal(t, 200, get(t, url+"/api/2.0/ok"))
	assert.Equal(t, 503, get(t, url+"/api/2.0/ok"))
	assert.Equal(t, 200, get(t, url+"/api/2.0/ok"))
	assert.Equal(t, 503, get(t, url+"/api/2.0/stub-error"))
	assert.Equal(t, 503, get(t, url+"/api/2.0/stub-error"))

	data, err := os.ReadFile(filepath.Join(outputDir, "out.requests.txt"))
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(string(data), `"path": "/api/2.0/ok"`))
	assert.Equal(t, 2, strings.Count(string(data), `"path": "/api/2.0/stub-error"`))
	assert.Equal(t, "GET /api/2.0/ok", run.Fired().Key)
}

func post(t *testing.T, url, body string) int {
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func TestRequestFaultDropsRetriedAttemptWithFreshUploadTime(t *testing.T) {
	run := &FaultRun{Planned: &testserver.RequestFault{Request: "POST /telemetry-ext", Occurrence: 1, Kind: testserver.FaultInternalError}}
	outputDir := t.TempDir()
	stubs := []ServerStub{{Pattern: "POST /telemetry-ext", Response: testserver.Response{Body: "{}"}}}
	url, _ := startLocalServer(t, stubs, true, false, nil, outputDir, run, false)

	// libs/telemetry sets a fresh uploadTime on each attempt.
	assert.Equal(t, 500, post(t, url+"/telemetry-ext", `{"uploadTime": 1, "protoLogs": ["a"]}`))
	assert.Equal(t, 200, post(t, url+"/telemetry-ext", `{"uploadTime": 2, "protoLogs": ["a"]}`))
	// A request that differs in more than uploadTime is not a repeat.
	assert.Equal(t, 200, post(t, url+"/telemetry-ext", `{"uploadTime": 3, "protoLogs": ["b"]}`))

	data, err := os.ReadFile(filepath.Join(outputDir, "out.requests.txt"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), `"uploadTime": 1`)
	assert.Contains(t, string(data), `"uploadTime": 2`)
	assert.Contains(t, string(data), `"uploadTime": 3`)
}

func faultNames(faults []testserver.RequestFault) []string {
	var names []string
	for _, f := range faults {
		names = append(names, fmt.Sprintf("%s #%d %s", f.Request, f.Occurrence, f.Kind))
	}
	return names
}

func TestDrawFaults(t *testing.T) {
	requests := []string{"GET /a", "POST /b", "GET /a", "GET /c"}
	all := drawFaults("seed", "TestAccept/x", requests, nil, -1)
	names := faultNames(all)

	// Every pair of a request occurrence and a kind, once.
	assert.Len(t, names, 4*len(testserver.RequestFaultKinds))
	assert.Len(t, slices.Compact(slices.Sorted(slices.Values(names))), len(names))
	assert.Contains(t, names, "GET /a #2 "+testserver.FaultInternalError)

	// A smaller count takes a prefix, so fault_k is the same fault whatever the count.
	assert.Equal(t, names[:3], faultNames(drawFaults("seed", "TestAccept/x", requests, nil, 3)))

	// The order of the requests doesn't matter, as long as each key's occurrences stay the same.
	reordered := []string{"GET /c", "GET /a", "POST /b", "GET /a"}
	assert.Equal(t, names, faultNames(drawFaults("seed", "TestAccept/x", reordered, nil, -1)))

	// The seed and the test name change the draw.
	assert.NotEqual(t, names, faultNames(drawFaults("other", "TestAccept/x", requests, nil, -1)))
	assert.NotEqual(t, names, faultNames(drawFaults("seed", "TestAccept/y", requests, nil, -1)))

	// Skipped keys are never failed.
	for _, name := range faultNames(drawFaults("seed", "TestAccept/x", requests, []string{"GET /*"}, -1)) {
		assert.True(t, strings.HasPrefix(name, "POST /b #1 "), name)
	}

	// An entry with a kind skips only the faults of that kind, or of the kinds a pattern matches.
	afterKinds := 0
	for _, kind := range testserver.RequestFaultKinds {
		if strings.HasSuffix(kind, "-after") {
			afterKinds++
		}
	}
	names = faultNames(drawFaults("seed", "TestAccept/x", requests, []string{"POST /b *-after", "GET /c 504"}, -1))
	assert.Len(t, names, 4*len(testserver.RequestFaultKinds)-afterKinds-1)
	assert.Contains(t, names, "POST /b #1 "+testserver.FaultGatewayTimeout)
	assert.NotContains(t, names, "POST /b #1 "+testserver.FaultGatewayTimeoutLate)
	assert.NotContains(t, names, "POST /b #1 "+testserver.FaultTruncatedLate)
	assert.NotContains(t, names, "GET /c #1 "+testserver.FaultGatewayTimeout)
	assert.Contains(t, names, "GET /c #1 "+testserver.FaultGatewayTimeoutLate)

	assert.Empty(t, drawFaults("seed", "TestAccept/x", nil, nil, 1))
}

func TestSkipsFault(t *testing.T) {
	assert.True(t, skipsFault("POST /telemetry-ext", "POST /telemetry-ext", testserver.FaultInternalError))
	assert.True(t, skipsFault("POST /telemetry-ext *-after", "POST /telemetry-ext", testserver.FaultResetLate))
	assert.False(t, skipsFault("POST /telemetry-ext *-after", "POST /telemetry-ext", testserver.FaultReset))
	assert.True(t, skipsFault("POST /telemetry-ext 503", "POST /telemetry-ext", testserver.FaultUnavailable))
	assert.False(t, skipsFault("POST /telemetry-ext 503", "POST /other", testserver.FaultUnavailable))
	// A last word that is no kind is part of the path, which can contain spaces.
	assert.True(t, skipsFault("GET /api/2.0/workspace/get-status/My Files", "GET /api/2.0/workspace/get-status/My Files", testserver.FaultReset))
	// A pattern without a query covers the request with any query; one with a query only that one.
	statusKey := "GET /api/2.0/workspace/get-status?path=/Workspace/a"
	assert.True(t, skipsFault("GET /api/2.0/workspace/get-status", statusKey, testserver.FaultReset))
	assert.True(t, skipsFault("GET /api/2.0/workspace/get-status?path=/Workspace/*", statusKey, testserver.FaultReset))
	assert.False(t, skipsFault("GET /api/2.0/workspace/get-status?path=/Workspace/b", statusKey, testserver.FaultReset))
	// "**" is a path pattern here, not a kind pattern.
	assert.True(t, skipsFault("GET /**", statusKey, testserver.FaultReset))
}

func TestCheckFaultSkip(t *testing.T) {
	require.NoError(t, checkFaultSkip("GET /api/2.0/workspace/get-status"))
	require.NoError(t, checkFaultSkip("POST /api/2.2/jobs/runs/submit *-after"))
	require.NoError(t, checkFaultSkip("DELETE /**"))
	// Without a path, the last word would be read as a kind pattern and the entry would skip nothing.
	assert.ErrorContains(t, checkFaultSkip("GET **"), `must be "METHOD /path"`)
	assert.ErrorContains(t, checkFaultSkip("DELETE *"), `must be "METHOD /path"`)
	assert.ErrorContains(t, checkFaultSkip("/api/2.0/x"), `must be "METHOD /path"`)

	_, err := DrawFaults(t, TestConfig{FaultSkip: []string{"GET **"}}, nil, 1)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrNoFaults)
}

func TestDrawFaultsOptOut(t *testing.T) {
	off := false
	_, err := DrawFaults(t, TestConfig{FaultInjection: &off}, nil, 1)
	assert.ErrorIs(t, err, ErrNoFaults)
	assert.ErrorContains(t, err, "FaultInjection = false")

	_, err = DrawFaults(t, TestConfig{SuppressLines: map[string]string{"warn_retry": ""}}, nil, 1)
	assert.ErrorContains(t, err, "SuppressLines.warn_retry is off")

	_, err = DrawFaults(t, TestConfig{}, nil, 0)
	assert.ErrorContains(t, err, "no fault count")

	_, err = DrawFaults(t, TestConfig{}, nil, 1)
	assert.ErrorContains(t, err, "no requests to fail")
}

func TestDrawFaultsSkipsSelfFaultedTests(t *testing.T) {
	s := testserver.New(t)
	s.Handle("GET", "/api/2.0/ok", func(req testserver.Request) any { return map[string]string{} })
	s.Handle("POST", "/__testserver/setup", func(req testserver.Request) any { return map[string]string{} })
	run := &FaultRun{}
	run.attach(t, s.RequestFaults(""))
	get(t, s.URL+"/api/2.0/ok")
	faults, err := DrawFaults(t, TestConfig{}, run, 1)
	require.NoError(t, err)
	assert.Len(t, faults, 1)

	// Other /__testserver/ endpoints, such as the genie agent move, are test setup, not faults.
	resp, err := http.Post(s.URL+"/__testserver/setup", "application/json", strings.NewReader(`{}`))
	require.NoError(t, err)
	resp.Body.Close()
	_, err = DrawFaults(t, TestConfig{}, run, 1)
	require.NoError(t, err)

	resp, err = http.Post(s.URL+"/__testserver/kill", "application/json", strings.NewReader(`{"pattern": "GET /none", "times": 0}`))
	require.NoError(t, err)
	resp.Body.Close()
	_, err = DrawFaults(t, TestConfig{}, run, 1)
	assert.ErrorContains(t, err, "kills or fails requests itself")
}

// The proxy answers POST /__testserver/fault itself, so the testserver behind it never sees it.
func TestDrawFaultsSkipsTestsFaultingThroughTheProxy(t *testing.T) {
	run := &FaultRun{}
	upstream, _ := startLocalServer(t, nil, false, false, nil, t.TempDir(), run, false)
	proxy := startProxyServer(t, &sdkconfig.Config{Host: upstream, Token: "token"}, false, false, nil, t.TempDir(), run)
	get(t, proxy+"/api/2.0/preview/scim/v2/Me")
	_, err := DrawFaults(t, TestConfig{}, run, 1)
	require.NoError(t, err)

	resp, err := http.Post(proxy+"/__testserver/fault", "application/json", strings.NewReader(`{"pattern": "GET /none", "status": 503, "times": 0}`))
	require.NoError(t, err)
	resp.Body.Close()
	_, err = DrawFaults(t, TestConfig{}, run, 1)
	assert.ErrorContains(t, err, "kills or fails requests itself")
}

// setFaultFlags sets the fault flags for the running test and parses them.
func setFaultFlags(t *testing.T, count, countChanged, seed, fault string) error {
	old := []string{FaultCountFlag, FaultCountChangedFlag, FaultSeedFlag, FaultFlag}
	t.Cleanup(func() {
		FaultCountFlag, FaultCountChangedFlag, FaultSeedFlag, FaultFlag = old[0], old[1], old[2], old[3]
		_ = ParseFaultFlags()
	})
	FaultCountFlag, FaultCountChangedFlag, FaultSeedFlag, FaultFlag = count, countChanged, seed, fault
	return ParseFaultFlags()
}

func TestParseFaultFlags(t *testing.T) {
	require.NoError(t, setFaultFlags(t, "", "", "", ""))
	assert.False(t, FaultMode())

	assert.ErrorContains(t, setFaultFlags(t, "", "", "abc", ""), "-faultseed requires -faultcount")
	assert.ErrorContains(t, setFaultFlags(t, "x", "", "", ""), "-faultcount must be")
	assert.ErrorContains(t, setFaultFlags(t, "1", "", "", "GET /a #1 503"), "cannot be combined")
	assert.ErrorContains(t, setFaultFlags(t, "", "", "", "GET /a 503"), "-fault must be")

	require.NoError(t, setFaultFlags(t, "1", "10", "abc", ""))
	assert.True(t, FaultMode())
	assert.Equal(t, 1, FaultCount(false))
	assert.Equal(t, 10, FaultCount(true))

	require.NoError(t, setFaultFlags(t, "all", "10", "abc", ""))
	assert.Equal(t, -1, FaultCount(true))

	require.NoError(t, setFaultFlags(t, "", "", "", "POST /api/2.0/workspace-files/import-file/a b+c/e+f g#i.txt #1 504"))
	faults, err := DrawFaults(t, TestConfig{}, nil, 0)
	require.NoError(t, err)
	assert.Equal(t, []testserver.RequestFault{{Request: "POST /api/2.0/workspace-files/import-file/a b+c/e+f g#i.txt", Occurrence: 1, Kind: "504"}}, faults)

	require.NoError(t, setFaultFlags(t, "", "", "", "GET /api/2.0/x/[NUMID] #2 eof-after"))
	assert.True(t, FaultMode())
	faults, err = DrawFaults(t, TestConfig{}, nil, 0)
	require.NoError(t, err)
	assert.Equal(t, []testserver.RequestFault{{Request: "GET /api/2.0/x/[NUMID]", Occurrence: 2, Kind: "eof-after"}}, faults)
	assert.Equal(t, "GET /api/2.0/x/[NUMID] #2 eof-after", FormatFault(faults[0]))
}

func TestRequestKey(t *testing.T) {
	replace := strings.NewReplacer("tester@databricks.com", "[USERNAME]").Replace
	assert.Equal(t,
		"POST /api/2.0/workspace-files/import-file/Workspace/Users/[USERNAME]/.bundle/x/deploy.lock",
		RequestKey(replace, "POST", "/api/2.0/workspace-files/import-file/Workspace/Users/tester@databricks.com/.bundle/x/deploy.lock", nil))
	assert.Equal(t,
		"PATCH /api/2.0/bundle/deployments/[NUMID]/versions/2/operations/[HEXID]",
		RequestKey(replace, "PATCH", "/api/2.0/bundle/deployments/4000000000000061/versions/2/operations/0123456789abcdef0123", nil))
	assert.Equal(t,
		"GET /api/2.0/apps/myapp/deployments/deploy-[NUMID]",
		RequestKey(replace, "GET", "/api/2.0/apps/myapp/deployments/deploy-8795960485732011403", nil))
	assert.Equal(t,
		"POST /api/2.0/workspace-files/import-file/x/[HEXID].json",
		RequestKey(replace, "POST", "/api/2.0/workspace-files/import-file/x/c5d206a3eaedf7db77f1a914ee1234567890f0201fd34a7f.json", nil))

	// Query values that name the object are part of the key, sorted by name; others are not.
	assert.Equal(t,
		"GET /api/2.0/workspace/export?path=/Workspace/Users/[USERNAME]/.bundle/x/state/resources.json",
		RequestKey(replace, "GET", "/api/2.0/workspace/export", url.Values{
			"path":       {"/Workspace/Users/tester@databricks.com/.bundle/x/state/resources.json"},
			"page_token": {"abc"},
		}))
	assert.Equal(t,
		"GET /api/2.2/jobs/get?job_id=[NUMID]",
		RequestKey(replace, "GET", "/api/2.2/jobs/get", url.Values{"job_id": {"1234567890123"}}))
	assert.Equal(t,
		"GET /api/2.0/workspace/export?path=/Workspace/a&workspace_id=[NUMID]",
		RequestKey(replace, "GET", "/api/2.0/workspace/export", url.Values{
			"workspace_id": {"900800700600"},
			"path":         {"/Workspace/a"},
			"format":       {"SOURCE"},
		}))
}

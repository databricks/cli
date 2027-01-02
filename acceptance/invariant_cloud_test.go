package acceptance_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/databricks/cli/acceptance/bundle/invariant"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A by-hand cloud run of the invariant suites (INVARIANT_CLOUD_SUITES) runs in batches, one go test
// each, and a batch names everything it creates with its marker, inv<batch id>x, so that only its
// objects are swept. The batch id is the batch's start in Unix seconds: the janitor tells an
// abandoned batch's leftovers by their age, so a batch must end well within janitorAge (go test
// -timeout).
const (
	invariantCloudBatchIDEnv = "INVARIANT_CLOUD_BATCH_ID"
	// invariantCloudRecordEnv names a file the batch writes its preflight counts and sweep counts to.
	invariantCloudRecordEnv = "INVARIANT_CLOUD_RECORD"
	// invariantCloudTimeoutEnv, a duration such as 3h, raises the timeout of each cloud variant to
	// at least that, after the CI multiplier.
	invariantCloudTimeoutEnv = "INVARIANT_CLOUD_TIMEOUT"
)

var invariantCloudMarkerRe = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`inv([0-9]{10})x`) })

// invariantCloudMarker returns the batch's marker, or "" without a batch id.
func invariantCloudMarker(t *testing.T) string {
	id := os.Getenv(invariantCloudBatchIDEnv)
	if id == "" {
		return ""
	}
	require.Regexpf(t, `^[0-9]{10}$`, id, "%s must be the batch's start in Unix seconds", invariantCloudBatchIDEnv)
	started, err := strconv.ParseInt(id, 10, 64)
	require.NoError(t, err)
	// A start in the future would keep the batch from the janitor for as long.
	require.Greaterf(t, time.Since(time.Unix(started, 0)), -5*time.Minute, "%s is in the future", invariantCloudBatchIDEnv)
	require.Lessf(t, time.Since(time.Unix(started, 0)), time.Hour, "%s must be the batch's start: the janitor sweeps batches older than %s", invariantCloudBatchIDEnv, janitorAge)
	return "inv" + id + "x"
}

// sdkSweepAPI is invariant.SweepAPI through the SDK, for the sweeps of a whole batch.
type sdkSweepAPI struct {
	c *client.DatabricksClient
	// headers route a request on a unified host to the workspace.
	headers map[string]string
}

func newSDKSweepAPI() (sdkSweepAPI, error) {
	w, err := databricks.NewWorkspaceClient()
	if err != nil {
		return sdkSweepAPI{}, err
	}
	c, err := client.New(w.Config)
	if err != nil {
		return sdkSweepAPI{}, err
	}
	return sdkSweepAPI{c: c, headers: auth.WorkspaceIDHeaders(w.Config)}, nil
}

func (a sdkSweepAPI) Do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	// The query goes on the path, as in CLIAPI: the SDK sends its query parameters on a GET together
	// with the body "null", which clusters/list rejects.
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return a.c.Do(ctx, method, path, a.headers, nil, body, out)
}

// limitedTypes are the types whose objects a workspace caps, with the count at which a batch
// pauses: well under the cap, so a batch's own creations and what other users run fit. Apps are
// capped at 100 per workspace.
var limitedTypes = map[string]int{
	"apps":                    60,
	"model_serving_endpoints": 40,
	"clusters":                100,
	"sql_warehouses":          30,
}

// cloudBatchRecord is what a batch writes to INVARIANT_CLOUD_RECORD.
type cloudBatchRecord struct {
	Marker    string                 `json:"marker"`
	DryRun    bool                   `json:"dry_run"`
	Preflight map[string]int         `json:"preflight"`
	Sweep     *invariant.SweepCounts `json:"sweep,omitempty"`
	Error     string                 `json:"error,omitempty"`
}

// startCloudBatch checks that the limited types have room, and sweeps everything with the batch's
// marker when the batch ends. A leftover after that sweep fails the batch, which stops the run.
func startCloudBatch(t *testing.T, marker string) {
	ctx := t.Context()
	// Nothing of the batch is older.
	started := time.Now()
	// The record names this batch even when the batch stops before it starts, not the batch
	// before it.
	record := cloudBatchRecord{Marker: marker, Preflight: map[string]int{}}
	dryRun, err := invariant.CloudDryRun(ctx)
	if err != nil {
		failCloudBatch(t, &record, "PREFLIGHT: %s", err)
	}
	record.DryRun = dryRun
	api, err := newSDKSweepAPI()
	if err != nil {
		failCloudBatch(t, &record, "PREFLIGHT: workspace client: %s", err)
	}
	for _, typ := range slices.Sorted(maps.Keys(limitedTypes)) {
		n, err := invariant.CountLimited(ctx, api, typ, t.Logf, invariant.CloudPoll)
		if err != nil {
			failCloudBatch(t, &record, "PREFLIGHT: count %s: %s", typ, err)
		}
		record.Preflight[typ] = n
		if n >= limitedTypes[typ] {
			failCloudBatch(t, &record, "PREFLIGHT: %d %s in the workspace, the batch pauses at %d", n, typ, limitedTypes[typ])
		}
	}
	t.Logf("preflight: %v", record.Preflight)
	t.Cleanup(func() {
		// t.Context() is canceled before the cleanups run.
		counts, err := invariant.Sweep(context.WithoutCancel(t.Context()), api, invariant.SweepOptions{Substr: marker, Since: started, DryRun: dryRun, Wait: 40 * time.Minute, Poll: invariant.CloudPoll, Logf: t.Logf})
		record.Sweep = &counts
		if err != nil {
			record.Error = err.Error()
		} else if len(counts.Leftovers) > 0 && !dryRun {
			record.Error = fmt.Sprintf("SWEEP: left after the sweep: %v", counts.Leftovers)
		}
		writeCloudRecord(t, record)
		if record.Error != "" {
			t.Error(record.Error)
		}
	})
}

// failCloudBatch writes the record with the error before it stops the batch.
func failCloudBatch(t *testing.T, record *cloudBatchRecord, format string, args ...any) {
	record.Error = fmt.Sprintf(format, args...)
	writeCloudRecord(t, *record)
	t.Fatal(record.Error)
}

func writeCloudRecord(t *testing.T, record cloudBatchRecord) {
	path := os.Getenv(invariantCloudRecordEnv)
	if path == "" {
		return
	}
	raw, err := json.MarshalIndent(record, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, append(raw, '\n'), 0o644))
}

// janitorAge is how old a batch is when the janitor takes what it has left as abandoned.
const janitorAge = 6 * time.Hour

// TestInvariantCloudJanitor deletes what by-hand cloud batches left behind: objects whose marker
// says their batch started more than janitorAge ago. It runs only when asked, on cloud.
func TestInvariantCloudJanitor(t *testing.T) {
	janitor, err := strconv.ParseBool(cmp.Or(os.Getenv("INVARIANT_CLOUD_JANITOR"), "false"))
	require.NoError(t, err)
	if os.Getenv("CLOUD_ENV") == "" || !janitor {
		t.Skip("set CLOUD_ENV and INVARIANT_CLOUD_JANITOR=true to sweep old by-hand cloud batches")
	}
	api, err := newSDKSweepAPI()
	require.NoError(t, err)
	now := time.Now()
	old := func(name string) bool { return abandonedBatch(name, now) }
	dryRun, err := invariant.CloudDryRun(t.Context())
	require.NoError(t, err)
	counts, err := invariant.Sweep(t.Context(), api, invariant.SweepOptions{Substr: "inv", Match: old, DryRun: dryRun, Wait: 40 * time.Minute, Poll: invariant.CloudPoll, Logf: t.Logf})
	require.NoError(t, err)
	t.Logf("janitor: before %v, after %v", counts.Before, counts.After)
	if !dryRun {
		require.Empty(t, counts.Leftovers)
	}
}

// abandonedBatch reports whether name has the marker of a batch that started more than janitorAge
// before now.
func abandonedBatch(name string, now time.Time) bool {
	m := invariantCloudMarkerRe().FindStringSubmatch(name)
	if m == nil {
		return false
	}
	started, err := strconv.ParseInt(m[1], 10, 64)
	return err == nil && now.Sub(time.Unix(started, 0)) > janitorAge
}

func TestAbandonedBatch(t *testing.T) {
	now := time.Unix(1800000000, 0)
	old := fmt.Sprintf("test-job-inv%dxabcdefgh", now.Add(-janitorAge-time.Minute).Unix())
	recent := fmt.Sprintf("test-job-inv%dxabcdefgh", now.Add(-janitorAge+time.Minute).Unix())
	assert.True(t, abandonedBatch(old, now))
	assert.False(t, abandonedBatch(recent, now))
	assert.False(t, abandonedBatch("test-job-abcdefgh", now), "no marker")
	assert.False(t, abandonedBatch("test-job-inv17xabcdefgh", now), "not a marker")
}

func TestSDKSweepAPISendsTheQuery(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		// The SDK also reads the host's metadata.
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			_, _ = w.Write([]byte("{}"))
			return
		}
		got = append(got, r.Method+" "+r.URL.RawQuery+" "+string(body))
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	// Credentials of a cloud run would add a second auth method to the client. Cleared after the
	// server starts: on Windows binding needs SystemRoot.
	testutil.CleanupEnvironment(t)
	c, err := client.New(&config.Config{Host: srv.URL, Token: "token"})
	require.NoError(t, err)
	api := sdkSweepAPI{c: c}

	ctx := t.Context()
	require.NoError(t, api.Do(ctx, "GET", "/api/2.1/clusters/list", nil, nil, nil))
	require.NoError(t, api.Do(ctx, "GET", "/api/2.1/clusters/list", url.Values{"page_token": {"next"}}, nil, nil))
	require.NoError(t, api.Do(ctx, "DELETE", "/api/2.1/unity-catalog/catalogs/c", url.Values{"force": {"true"}}, nil, nil))
	require.NoError(t, api.Do(ctx, "GET", "/api/2.0/workspace/list", url.Values{"path": {"/a b"}, "k": {"1", "2"}}, nil, nil))
	require.NoError(t, api.Do(ctx, "POST", "/api/2.2/jobs/delete", nil, map[string]any{"job_id": 1}, nil))
	assert.Equal(t, []string{
		"GET  ",
		"GET page_token=next ",
		"DELETE force=true ",
		"GET k=1&k=2&path=%2Fa+b ",
		`POST  {"job_id":1}`,
	}, got)
}

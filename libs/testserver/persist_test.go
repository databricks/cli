package testserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const persistTestToken = "dbapi0-persist"

type persistClient struct {
	t   testing.TB
	url string
}

// do sends a request to the server and returns the response body. It fails the test
// unless the response is a success.
func (c persistClient) do(method, path, body string) []byte {
	c.t.Helper()
	req, err := http.NewRequest(method, c.url+path, strings.NewReader(body))
	require.NoError(c.t, err)
	req.Header.Set("Authorization", "Bearer "+persistTestToken)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(c.t, err)
	require.Less(c.t, resp.StatusCode, 300, "%s %s: %s", method, path, out)
	return out
}

// field returns a top-level string or number field of a JSON response.
func (c persistClient) field(body []byte, name string) string {
	c.t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var obj map[string]any
	require.NoError(c.t, dec.Decode(&obj))
	value, ok := obj[name]
	require.True(c.t, ok, "no %s in %s", name, body)
	return fmt.Sprint(value)
}

func newPersistServer(t testing.TB) (*Server, persistClient) {
	server := New(t)
	AddDefaultHandlers(server)
	return server, persistClient{t: t, url: server.URL}
}

const home = "/Users/tester@databricks.com"

// buildWorld creates resources of many types through the handlers and returns the GET
// requests whose answers must not change across a save and a load.
func buildWorld(c persistClient) []string {
	c.do("POST", "/api/2.0/workspace/mkdirs", `{"path": "`+home+`/project/src"}`)
	c.do("POST", "/api/2.0/workspace-files/import-file"+home+"/project/src/small.txt?overwrite=true", "hello")
	c.do("POST", "/api/2.0/workspace-files/import-file"+home+"/project/src/large.bin?overwrite=true", strings.Repeat("0123456789abcdef", 1024))
	c.do("POST", "/api/2.0/workspace-files/import-file"+home+"/project/src/nb.py?overwrite=true", "# Databricks notebook source\nprint(1)\n")

	job := c.do("POST", "/api/2.2/jobs/create", `{"name": "job", "max_concurrent_runs": 0, "tasks": [{"task_key": "t", "notebook_task": {"notebook_path": "`+home+`/project/src/nb"}}]}`)
	jobID := c.field(job, "job_id")
	c.do("PUT", "/api/2.0/permissions/jobs/"+jobID, `{"access_control_list": [{"user_name": "tester@databricks.com", "permission_level": "IS_OWNER"}, {"group_name": "users", "permission_level": "CAN_VIEW"}]}`)

	pipeline := c.do("POST", "/api/2.0/pipelines", `{"name": "pipeline", "development": false, "libraries": [{"notebook": {"path": "`+home+`/project/src/nb"}}]}`)
	pipelineID := c.field(pipeline, "pipeline_id")

	cluster := c.do("POST", "/api/2.1/clusters/create", `{"cluster_name": "cluster", "spark_version": "15.4.x-scala2.12", "node_type_id": "i3.xlarge", "num_workers": 0}`)
	clusterID := c.field(cluster, "cluster_id")

	c.do("POST", "/api/2.1/unity-catalog/schemas", `{"catalog_name": "main", "name": "schema1", "comment": ""}`)
	c.do("POST", "/api/2.1/unity-catalog/volumes", `{"catalog_name": "main", "schema_name": "schema1", "name": "volume1", "volume_type": "MANAGED"}`)
	c.do("PATCH", "/api/2.1/unity-catalog/permissions/schema/main.schema1", `{"changes": [{"principal": "users", "add": ["USE_SCHEMA", "SELECT"]}]}`)

	dashboard := c.do("POST", "/api/2.0/lakeview/dashboards", `{"display_name": "dashboard", "parent_path": "`+home+`/project", "serialized_dashboard": "{\"pages\": []}", "warehouse_id": "`+TestDefaultWarehouseId+`"}`)
	dashboardID := c.field(dashboard, "dashboard_id")
	c.do("POST", "/api/2.0/lakeview/dashboards/"+dashboardID+"/published", `{"embed_credentials": false}`)

	c.do("POST", "/api/2.0/apps", `{"name": "app1", "description": ""}`)

	c.do("POST", "/api/2.0/secrets/scopes/create", `{"scope": "scope1"}`)
	c.do("POST", "/api/2.0/secrets/put", `{"scope": "scope1", "key": "key1", "string_value": "secret"}`)
	c.do("POST", "/api/2.0/secrets/acls/put", `{"scope": "scope1", "principal": "users", "permission": "READ"}`)

	experiment := c.do("POST", "/api/2.0/mlflow/experiments/create", `{"name": "`+home+`/experiment"}`)
	experimentID := c.field(experiment, "experiment_id")

	c.do("POST", "/api/2.0/serving-endpoints", `{"name": "endpoint1", "config": {"served_entities": [{"entity_name": "main.schema1.model", "entity_version": "1", "workload_size": "Small", "scale_to_zero_enabled": false}]}}`)

	warehouse := c.do("POST", "/api/2.0/sql/warehouses", `{"name": "warehouse1", "cluster_size": "2X-Small", "max_num_clusters": 1, "auto_stop_mins": 0}`)
	warehouseID := c.field(warehouse, "id")

	alert := c.do("POST", "/api/2.0/alerts", `{"display_name": "alert1", "query_text": "select 1", "warehouse_id": "`+warehouseID+`", "evaluation": {"comparison_operator": "EQUAL", "source": {"name": "1"}, "threshold": {"value": {"double_value": 0}}}, "schedule": {"quartz_cron_schedule": "0 0 * * * ?", "timezone_id": "UTC"}}`)
	alertID := c.field(alert, "id")

	c.do("POST", "/api/2.0/postgres/projects?project_id=project1", `{"spec": {"display_name": "project1"}}`)

	c.do("POST", "/api/2.0/dbfs/mkdirs", `{"path": "/tmp/persist"}`)

	return []string{
		"/api/2.0/workspace/list?path=" + home + "/project/src",
		"/api/2.0/workspace/get-status?path=" + home + "/project/src/nb",
		"/api/2.0/workspace/get-status?path=" + home + "/project/src/large.bin",
		"/api/2.0/workspace/export?path=" + home + "/project/src/large.bin&direct_download=true",
		"/api/2.0/workspace/export?path=" + home + "/project/src/nb&format=SOURCE&direct_download=true",
		"/api/2.2/jobs/get?job_id=" + jobID,
		"/api/2.2/jobs/list",
		"/api/2.0/permissions/jobs/" + jobID,
		"/api/2.0/pipelines/" + pipelineID,
		"/api/2.1/clusters/get?cluster_id=" + clusterID,
		"/api/2.1/unity-catalog/schemas/main.schema1",
		"/api/2.1/unity-catalog/volumes/main.schema1.volume1",
		"/api/2.1/unity-catalog/permissions/schema/main.schema1",
		"/api/2.0/lakeview/dashboards/" + dashboardID,
		"/api/2.0/lakeview/dashboards/" + dashboardID + "/published",
		"/api/2.0/apps/app1",
		"/api/2.0/secrets/scopes/list",
		"/api/2.0/secrets/list?scope=scope1",
		"/api/2.0/secrets/acls/list?scope=scope1",
		"/api/2.0/mlflow/experiments/get?experiment_id=" + experimentID,
		"/api/2.0/serving-endpoints/endpoint1",
		"/api/2.0/sql/warehouses/" + warehouseID,
		"/api/2.0/sql/warehouses",
		"/api/2.0/alerts/" + alertID,
		"/api/2.0/postgres/projects/project1",
		"/api/2.0/postgres/projects/project1/branches",
		"/api/2.0/dbfs/get-status?path=/tmp/persist",
	}
}

// getAll returns the bodies of the GET requests, with the server's URL, which differs
// between servers, replaced, and lists sorted: list handlers iterate maps.
func getAll(c persistClient, paths []string) map[string]string {
	out := map[string]string{}
	for _, path := range paths {
		body := strings.ReplaceAll(string(c.do("GET", path, "")), c.url, "[URL]")
		dec := json.NewDecoder(strings.NewReader(body))
		dec.UseNumber()
		var tree any
		if dec.Decode(&tree) == nil && !dec.More() {
			data, err := json.Marshal(sortLists(tree))
			require.NoError(c.t, err)
			body = string(data)
		}
		out[path] = body
	}
	return out
}

func sortLists(tree any) any {
	switch v := tree.(type) {
	case map[string]any:
		for k, item := range v {
			v[k] = sortLists(item)
		}
	case []any:
		for i := range v {
			v[i] = sortLists(v[i])
		}
		slices.SortFunc(v, func(a, b any) int {
			ja, _ := json.Marshal(a)
			jb, _ := json.Marshal(b)
			return bytes.Compare(ja, jb)
		})
	}
	return tree
}

// simulateNewProcess resets the package-level counters as a new process would have
// them, and restores them when the test ends.
func simulateNewProcess(t *testing.T) {
	saved := readCounters()
	t.Cleanup(func() { raiseCounters(saved) })
	workspaceID.Store(0)
	idMutex.Lock()
	lastNowNano = 0
	lastNowMilli = 0
	idMutex.Unlock()
}

func TestWorldRoundTrip(t *testing.T) {
	server, client := newPersistServer(t)
	gets := buildWorld(client)
	original := server.getWorkspaceForToken(persistTestToken)
	before := getAll(client, gets)

	dir := t.TempDir()
	require.NoError(t, SaveWorld(original, dir))
	highWater := nextTreenodeID()

	simulateNewProcess(t)
	server2, client2 := newPersistServer(t)
	loaded := server2.getWorkspaceForToken(persistTestToken)
	ok, err := LoadWorld(loaded, dir)
	require.NoError(t, err)
	require.True(t, ok)

	assert.Empty(t, worldDiff(original, loaded))
	assert.Equal(t, before, getAll(client2, gets))

	// A second save of the loaded world writes the same bytes.
	dir2 := t.TempDir()
	require.NoError(t, SaveWorld(loaded, dir2))
	assert.Equal(t, readDir(t, dir), readDir(t, dir2))

	// IDs handed out after the load are past every ID handed out before the save, also
	// those of objects deleted since.
	client2.do("POST", "/api/2.0/workspace/mkdirs", `{"path": "`+home+`/after"}`)
	client2.do("POST", "/api/2.0/workspace-files/import-file"+home+"/after/f.txt", "x")
	assert.GreaterOrEqual(t, loaded.directories[home+"/after"].ObjectId, highWater)
	assert.Greater(t, loaded.files[home+"/after/f.txt"].Info.ObjectId, highWater)
}

func TestLoadWorldRestoresClockCounters(t *testing.T) {
	w := NewFakeWorkspace("http://test.test", persistTestToken)
	dir := t.TempDir()
	simulateNewProcess(t)
	idMutex.Lock()
	lastNowNano = time.Now().Add(time.Hour).UnixNano()
	lastNowMilli = time.Now().Add(time.Hour).UnixMilli()
	idMutex.Unlock()
	saved := readCounters()
	require.NoError(t, SaveWorld(w, dir))

	simulateNewProcess(t)
	_, err := LoadWorld(NewFakeWorkspace("http://test.test", persistTestToken), dir)
	require.NoError(t, err)
	assert.Greater(t, nowNano(), saved.LastNowNano)
	assert.Greater(t, nowMilli(), saved.LastNowMilli)
	assert.Greater(t, nextTreenodeID()-4_000_000_000_000_000, saved.TreenodeID)
}

// setEndpoints and endpoints reach the Files API's endpoint list, which is unexported in
// another package.
func setEndpoints(w *FakeWorkspace, names ...string) {
	field, _ := fieldAt(reflect.ValueOf(w).Elem(), []string{"filesAPI", "endpoints"})
	field.Set(reflect.ValueOf(names))
}

func endpoints(w *FakeWorkspace) []string {
	field, _ := fieldAt(reflect.ValueOf(w).Elem(), []string{"filesAPI", "endpoints"})
	return field.Interface().([]string)
}

func TestLoadWorldKeepsProcessSettings(t *testing.T) {
	server, client := newPersistServer(t)
	buildWorld(client)
	client.do("PUT", "/api/2.0/fs/files/Volumes/main/schema1/volume1/uploaded.txt", "volume content")
	w := server.getWorkspaceForToken(persistTestToken)
	setEndpoints(w, "saved")
	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))

	loaded := NewFakeWorkspace("http://loader.test", "dbapi3-loader")
	loaded.noTaskExecution = true
	setEndpoints(loaded, "loader")
	_, err := LoadWorld(loaded, dir)
	require.NoError(t, err)

	assert.Equal(t, "http://loader.test", loaded.url)
	assert.True(t, loaded.noTaskExecution)
	assert.True(t, loaded.eventualConsistency)
	assert.True(t, loaded.Dashboards.eventualConsistency)
	assert.Equal(t, []string{"loader"}, endpoints(loaded))
	assert.Equal(t, "volume content", string(loaded.files["/Volumes/main/schema1/volume1/uploaded.txt"].Data))
}

// LoadWorld replaces everything that is saved: what the workspace held before is gone.
func TestLoadWorldReplacesContent(t *testing.T) {
	server, client := newPersistServer(t)
	client.do("POST", "/api/2.2/jobs/create", `{"name": "saved"}`)
	w := server.getWorkspaceForToken(persistTestToken)
	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))

	other, otherClient := newPersistServer(t)
	otherClient.do("POST", "/api/2.2/jobs/create", `{"name": "before load"}`)
	otherClient.do("POST", "/api/2.0/workspace/mkdirs", `{"path": "`+home+`/before-load"}`)
	target := other.getWorkspaceForToken(persistTestToken)
	_, err := LoadWorld(target, dir)
	require.NoError(t, err)

	require.Len(t, target.Jobs, 1)
	for _, job := range target.Jobs {
		assert.Equal(t, "saved", job.Settings.Name)
	}
	assert.NotContains(t, target.directories, home+"/before-load")
	assert.Empty(t, worldDiff(w, target))
}

// A project's create and update time are one pointer; a handler that changes one in
// place would change both, so the loaded world must share it too.
func TestWorldKeepsSharedPointers(t *testing.T) {
	server, client := newPersistServer(t)
	client.do("POST", "/api/2.0/postgres/projects?project_id=shared", `{"spec": {"display_name": "shared"}}`)
	w := server.getWorkspaceForToken(persistTestToken)
	project := w.PostgresProjects["projects/shared"]
	require.Same(t, project.CreateTime, project.UpdateTime)

	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))
	loaded := NewFakeWorkspace("http://test.test", persistTestToken)
	_, err := LoadWorld(loaded, dir)
	require.NoError(t, err)
	got := loaded.PostgresProjects["projects/shared"]
	assert.Same(t, got.CreateTime, got.UpdateTime)
	assert.Equal(t, project.CreateTime.AsTime(), got.CreateTime.AsTime())
}

// A deployment with Git metadata shares its GitInfo with the version that carried it.
func TestWorldDeploymentHistory(t *testing.T) {
	server, client := newPersistServer(t)
	client.do("POST", "/api/2.0/workspace/mkdirs", `{"path": "`+home+`/bundle"}`)
	deployment := client.do("POST", "/api/2.0/bundle/deployments", `{"initial_parent_path": "`+home+`/bundle", "display_name": "bundle", "target_name": "dev"}`)
	deploymentID := strings.TrimPrefix(client.field(deployment, "name"), "deployments/")
	client.do("POST", "/api/2.0/bundle/deployments/"+deploymentID+"/versions?version_id=1", `{"cli_version": "0.0.0", "git_info": {"branch": "main", "commit": "abc123", "origin_url": "https://git.test/repo.git"}, "operations": [{"resource_key": "jobs.a", "action_type": "OPERATION_ACTION_TYPE_CREATE"}]}`)
	gets := []string{
		"/api/2.0/bundle/deployments/" + deploymentID,
		"/api/2.0/bundle/deployments/" + deploymentID + "/versions/1",
	}
	w := server.getWorkspaceForToken(persistTestToken)
	before := getAll(client, gets)
	dms := w.DmsDeployments[deploymentID]
	require.NotNil(t, dms.Deployment.GitInfo)
	require.Same(t, dms.Deployment.GitInfo, dms.Versions["1"].GitInfo)

	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))
	server2, client2 := newPersistServer(t)
	loaded := server2.getWorkspaceForToken(persistTestToken)
	_, err := LoadWorld(loaded, dir)
	require.NoError(t, err)

	assert.Empty(t, worldDiff(w, loaded))
	assert.Equal(t, before, getAll(client2, gets))
	got := loaded.DmsDeployments[deploymentID]
	assert.Same(t, got.Deployment.GitInfo, got.Versions["1"].GitInfo)
}

// benchmarkWorld builds a world with n jobs, n workspace files and n/10 notebooks of
// 8 KiB, which go to blobs.
func benchmarkWorld(b *testing.B, n int) *FakeWorkspace {
	server, client := newPersistServer(b)
	client.do("POST", "/api/2.0/workspace/mkdirs", `{"path": "`+home+`/bench"}`)
	notebook := "# Databricks notebook source\n" + strings.Repeat("print(1)\n", 900)
	for i := range n {
		client.do("POST", "/api/2.2/jobs/create", fmt.Sprintf(`{"name": "job%d", "tasks": [{"task_key": "t", "notebook_task": {"notebook_path": "/x"}}]}`, i))
		client.do("POST", fmt.Sprintf("/api/2.0/workspace-files/import-file%s/bench/f%d.txt", home, i), "content")
		if i%10 == 0 {
			client.do("POST", fmt.Sprintf("/api/2.0/workspace-files/import-file%s/bench/nb%d.py", home, i), notebook+strconv.Itoa(i))
		}
	}
	return server.getWorkspaceForToken(persistTestToken)
}

func benchmarkSaveLoad(b *testing.B, n int) {
	w := benchmarkWorld(b, n)
	dir := b.TempDir()
	require.NoError(b, SaveWorld(w, dir))
	info, err := os.Stat(filepath.Join(dir, worldFileName))
	require.NoError(b, err)
	b.ReportMetric(float64(info.Size()), "world-bytes")

	b.Run("save", func(b *testing.B) {
		for b.Loop() {
			require.NoError(b, SaveWorld(w, dir))
		}
	})
	b.Run("load", func(b *testing.B) {
		for b.Loop() {
			_, err := LoadWorld(NewFakeWorkspace("http://test.test", persistTestToken), dir)
			require.NoError(b, err)
		}
	})
}

func BenchmarkWorldEmpty(b *testing.B)  { benchmarkSaveLoad(b, 0) }
func BenchmarkWorldSmall(b *testing.B)  { benchmarkSaveLoad(b, 10) }
func BenchmarkWorldMedium(b *testing.B) { benchmarkSaveLoad(b, 300) }

func TestSaveWorldDeterministic(t *testing.T) {
	server, client := newPersistServer(t)
	buildWorld(client)
	w := server.getWorkspaceForToken(persistTestToken)

	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))
	first := readDir(t, dir)
	require.NoError(t, SaveWorld(w, dir))
	assert.Equal(t, first, readDir(t, dir))
	assert.Len(t, first, 2, "world.json and one blob, the large file")
}

func TestSaveWorldRemovesUnusedBlobs(t *testing.T) {
	server, client := newPersistServer(t)
	buildWorld(client)
	w := server.getWorkspaceForToken(persistTestToken)

	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))
	client.do("POST", "/api/2.0/workspace/delete", `{"path": "`+home+`/project/src/large.bin"}`)
	require.NoError(t, SaveWorld(w, dir))
	entries, err := os.ReadDir(filepath.Join(dir, blobDirName))
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestLoadWorldEmptyDir(t *testing.T) {
	w := NewFakeWorkspace("http://test.test", persistTestToken)
	ok, err := LoadWorld(w, filepath.Join(t.TempDir(), "missing"))
	require.NoError(t, err)
	assert.False(t, ok)
}

// reseal returns a saved file with its checksum recomputed, to test what LoadWorld does
// with content that the checksum does not rule out.
func reseal(t *testing.T, file string) string {
	tree, err := parseTree([]byte(file))
	require.NoError(t, err)
	obj := tree.(map[string]any)
	compact, err := json.Marshal(obj["world"])
	require.NoError(t, err)
	sum := sha256.Sum256(compact)
	obj["sha256"] = hex.EncodeToString(sum[:])
	data, err := json.Marshal(obj)
	require.NoError(t, err)
	return string(data)
}

func TestLoadWorldRejectsBadInput(t *testing.T) {
	server, client := newPersistServer(t)
	buildWorld(client)
	w := server.getWorkspaceForToken(persistTestToken)
	dir := t.TempDir()
	require.NoError(t, SaveWorld(w, dir))
	world, err := os.ReadFile(filepath.Join(dir, worldFileName))
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		world string
		want  string
	}{
		{
			name:  "truncated",
			world: string(world[:len(world)/2]),
			want:  "unexpected EOF",
		},
		{
			name:  "empty",
			world: "",
			want:  "EOF",
		},
		{
			name:  "not an object",
			world: "[]",
			want:  "does not hold a saved workspace",
		},
		{
			name:  "unknown version",
			world: strings.Replace(string(world), `"version": 1`, `"version": 2`, 1),
			want:  "has version 2 and this CLI reads only version 1",
		},
		{
			name:  "changed value",
			world: strings.Replace(string(world), `"secret"`, `"secreT"`, 1),
			want:  "checksum does not match",
		},
		{
			name:  "no checksum",
			world: strings.Replace(string(world), `"sha256"`, `"sha"`, 1),
			want:  "does not hold a saved workspace",
		},
		{
			name:  "unknown field",
			world: reseal(t, strings.Replace(string(world), `"Jobs":`, `"NoSuchField": {}, "Jobs":`, 1)),
			want:  "has no field NoSuchField",
		},
		{
			name:  "skipped field",
			world: reseal(t, strings.Replace(string(world), `"Jobs":`, `"url": "http://other.test", "Jobs":`, 1)),
			want:  "url is not saved",
		},
		{
			name:  "no workspace",
			world: reseal(t, strings.Replace(string(world), `"workspace":`, `"other":`, 1)),
			want:  "does not hold a saved workspace",
		},
		{
			name:  "wrong type",
			world: reseal(t, strings.Replace(string(world), `"filesWritten": 3`, `"filesWritten": "3"`, 1)),
			want:  "workspace.filesWritten: expected an integer",
		},
		{
			name:  "trailing data",
			world: string(world) + "{}",
			want:  "unexpected data after the end",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := t.TempDir()
			require.NoError(t, os.CopyFS(filepath.Join(bad, blobDirName), os.DirFS(filepath.Join(dir, blobDirName))))
			require.NoError(t, os.WriteFile(filepath.Join(bad, worldFileName), []byte(tc.world), 0o600))
			ok, err := LoadWorld(NewFakeWorkspace("http://test.test", persistTestToken), bad)
			assert.False(t, ok)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.Contains(t, err.Error(), "delete "+filepath.ToSlash(bad)+" to start over")
		})
	}

	t.Run("missing blob", func(t *testing.T) {
		require.NoError(t, os.RemoveAll(filepath.Join(dir, blobDirName)))
		ok, err := LoadWorld(NewFakeWorkspace("http://test.test", persistTestToken), dir)
		assert.False(t, ok)
		assert.ErrorContains(t, err, "large.bin")
	})
}

func TestLoadWorldLeavesWorkspaceOnError(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, worldFileName), []byte(`{"version": 1, "workspace": {"Jobs": 5}}`), 0o600))
	w := NewFakeWorkspace("http://test.test", persistTestToken)
	_, err := LoadWorld(w, dir)
	require.Error(t, err)
	assert.NotNil(t, w.Jobs)
	assert.Contains(t, w.SqlWarehouses, TestDefaultWarehouseId)
}

func TestCodecValues(t *testing.T) {
	type key struct{ A, B int }
	type inner struct {
		unexported string
		Time       time.Time
	}
	type value struct {
		Invalid    string
		Float      float64
		NaN        float64
		Big        int64
		Unsigned   uint64
		Empty      []string
		Nil        []string
		EmptyMap   map[string]int
		StructKeys map[key]string
		IntKeys    map[int64]bool
		Pointer    *inner
		Any        any
		Bytes      []byte
		EmptyBytes []byte
		Array      [2]int
		NegZero    float64
		LongString string
	}
	in := value{
		Invalid:    "\xff\xfe",
		Float:      0.1,
		NaN:        math.Inf(-1),
		Big:        1<<62 + 1,
		Unsigned:   1<<64 - 1,
		Empty:      []string{},
		EmptyMap:   map[string]int{},
		StructKeys: map[key]string{{1, 2}: "a", {0, 1}: "b"},
		IntKeys:    map[int64]bool{-1: true, 1 << 60: false},
		Pointer:    &inner{unexported: "x", Time: time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)},
		Any:        map[string]any{"n": 1.5, "l": []any{"a", nil, true}},
		Bytes:      bytes.Repeat([]byte{1}, blobThreshold+1),
		EmptyBytes: []byte{},
		Array:      [2]int{0, 7},
		NegZero:    math.Copysign(0, -1),
		LongString: strings.Repeat("x", blobThreshold+1),
	}

	e := newEncoder()
	tree, err := e.encode(reflect.ValueOf(in), "value")
	require.NoError(t, err)
	data, err := json.Marshal(tree)
	require.NoError(t, err)
	parsed, err := parseTree(data)
	require.NoError(t, err)

	var out value
	d := newDecoder(func(name string) ([]byte, error) { return e.blobs[name], nil })
	require.NoError(t, d.decode(parsed, reflect.ValueOf(&out).Elem(), "value"))
	assert.Equal(t, in, out)
	assert.NotNil(t, out.Empty)
	assert.Nil(t, out.Nil)
	assert.NotNil(t, out.EmptyBytes)
	assert.Len(t, e.blobs, 2)
	assert.True(t, math.Signbit(out.NegZero))
}

func TestCodecSharedPointers(t *testing.T) {
	type holder struct {
		Records map[string]*snapshotRecord
		Other   *snapshotRecord
	}
	shared := &snapshotRecord{RelPath: "x"}
	in := holder{Records: map[string]*snapshotRecord{"a": shared, "b": shared, "c": {RelPath: "y"}}, Other: shared}

	e := newEncoder()
	tree, err := e.encode(reflect.ValueOf(in), "holder")
	require.NoError(t, err)
	data, err := json.Marshal(tree)
	require.NoError(t, err)
	assert.Equal(t, `{"Other":{"$ptr":1},"Records":{"a":{"$ptr":1,"$value":{"RelPath":"x"}},"b":{"$ptr":1},"c":{"RelPath":"y"}}}`, string(data))

	parsed, err := parseTree(data)
	require.NoError(t, err)
	var out holder
	d := newDecoder(nil)
	require.NoError(t, d.decode(parsed, reflect.ValueOf(&out).Elem(), "holder"))
	require.NoError(t, d.checkPointers())
	assert.Same(t, out.Records["a"], out.Records["b"])
	assert.Same(t, out.Records["a"], out.Other)
	assert.NotSame(t, out.Records["a"], out.Records["c"])

	dangling, err := parseTree([]byte(`{"Other": {"$ptr": 7}}`))
	require.NoError(t, err)
	d = newDecoder(nil)
	require.NoError(t, d.decode(dangling, reflect.ValueOf(&out).Elem(), "holder"))
	assert.ErrorContains(t, d.checkPointers(), "pointer 7 is referred to but has no value")
}

func TestCodecRejectsUnknownInterfaceType(t *testing.T) {
	type holder struct{ Value any }
	_, err := newEncoder().encode(reflect.ValueOf(holder{Value: struct{}{}}), "holder")
	assert.ErrorContains(t, err, "cannot save a value of type struct {} held in an interface")
}

func readDir(t *testing.T, dir string) map[string]string {
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	require.NoError(t, err)
	return out
}

// worldDiff compares the saved fields of two workspaces, unexported fields included,
// and returns where they differ. Times are compared as instants.
func worldDiff(a, b *FakeWorkspace) []string {
	var diffs []string
	va := reflect.ValueOf(a).Elem()
	vb := reflect.ValueOf(b).Elem()
	for i := range va.NumField() {
		field := va.Type().Field(i)
		if _, skipped := worldSkippedFields[field.Name]; skipped || transientTypes()[field.Type] {
			continue
		}
		diffValues(writable(va.Field(i)), writable(vb.Field(i)), field.Name, &diffs)
	}
	return diffs
}

func addressable(v reflect.Value) reflect.Value {
	if v.CanAddr() {
		return v
	}
	c := reflect.New(v.Type()).Elem()
	c.Set(v)
	return c
}

func diffValues(a, b reflect.Value, at string, diffs *[]string) {
	if a.Type() == timeType() {
		if !a.Interface().(time.Time).Equal(b.Interface().(time.Time)) {
			*diffs = append(*diffs, at)
		}
		return
	}
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			if a.IsNil() != b.IsNil() {
				*diffs = append(*diffs, at+": nil on one side")
			}
			return
		}
		if a.Kind() == reflect.Interface && a.Elem().Type() != b.Elem().Type() {
			*diffs = append(*diffs, at+": types differ")
			return
		}
		diffValues(addressable(a.Elem()), addressable(b.Elem()), at, diffs)
	case reflect.Slice, reflect.Array:
		if a.Kind() == reflect.Slice && a.IsNil() != b.IsNil() {
			*diffs = append(*diffs, at+": nil on one side")
			return
		}
		if a.Len() != b.Len() {
			*diffs = append(*diffs, fmt.Sprintf("%s: length %d != %d", at, a.Len(), b.Len()))
			return
		}
		for i := range a.Len() {
			diffValues(a.Index(i), b.Index(i), fmt.Sprintf("%s[%d]", at, i), diffs)
		}
	case reflect.Map:
		if a.IsNil() != b.IsNil() {
			*diffs = append(*diffs, at+": nil on one side")
			return
		}
		if a.Len() != b.Len() {
			*diffs = append(*diffs, fmt.Sprintf("%s: length %d != %d", at, a.Len(), b.Len()))
		}
		for _, k := range a.MapKeys() {
			bv := b.MapIndex(k)
			if !bv.IsValid() {
				*diffs = append(*diffs, fmt.Sprintf("%s[%v]: missing", at, k))
				continue
			}
			diffValues(addressable(a.MapIndex(k)), addressable(bv), fmt.Sprintf("%s[%v]", at, k), diffs)
		}
	case reflect.Struct:
		if jsonTypes()[a.Type()] {
			ja, _ := json.Marshal(a.Interface())
			jb, _ := json.Marshal(b.Interface())
			if !bytes.Equal(ja, jb) {
				*diffs = append(*diffs, at)
			}
			return
		}
		for i := range a.NumField() {
			if transientTypes()[a.Type().Field(i).Type] {
				continue
			}
			diffValues(writable(a.Field(i)), writable(b.Field(i)), at+"."+a.Type().Field(i).Name, diffs)
		}
	case reflect.Float32, reflect.Float64:
		if a.Float() != b.Float() && !(a.Float() != a.Float() && b.Float() != b.Float()) {
			*diffs = append(*diffs, at)
		}
	default:
		if a.Interface() != b.Interface() {
			*diffs = append(*diffs, fmt.Sprintf("%s: %v != %v", at, a.Interface(), b.Interface()))
		}
	}
}

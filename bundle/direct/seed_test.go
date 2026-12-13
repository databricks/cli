package direct

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/databricks/cli/bundle/deployplan"
	"github.com/databricks/cli/bundle/direct/dstate"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/ml"
	"github.com/databricks/databricks-sdk-go/service/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSeedTestClient(t *testing.T, server *testserver.Server, token string) *databricks.WorkspaceClient {
	client, err := databricks.NewWorkspaceClient(&databricks.Config{
		Host:               server.URL,
		Token:              token,
		RateLimitPerSecond: math.MaxInt,
	})
	require.NoError(t, err)
	return client
}

func readSeedTestState(t *testing.T, path string) dstate.Database {
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var db dstate.Database
	require.NoError(t, json.Unmarshal(data, &db))
	return db
}

// sourceState is a deployment of a job with permissions and a run, as it would be recorded
// in resources.json, with an ID the workspaces in the test do not know.
func sourceState() dstate.Database {
	db := dstate.NewDatabase("source-lineage", 3)
	dep := []deployplan.DependsOnEntry{{Node: "resources.jobs.foo", Label: "${resources.jobs.foo.id}"}}
	db.State["resources.jobs.foo"] = dstate.ResourceEntry{
		ID:    "1234567890123",
		State: json.RawMessage(`{"name":"seed-job","max_concurrent_runs":1,"format":"MULTI_TASK"}`),
	}
	db.State["resources.jobs.foo.permissions"] = dstate.ResourceEntry{
		ID:        "/jobs/1234567890123",
		State:     json.RawMessage(`{"object_id":"/jobs/1234567890123","__embed__":[{"level":"CAN_VIEW","user_name":"viewer@example.com"},{"level":"IS_OWNER","user_name":"owner@example.com"}]}`),
		DependsOn: dep,
	}
	db.State["resources.job_runs.run"] = dstate.ResourceEntry{
		ID:        "2",
		State:     json.RawMessage(`{"job_id":1234567890123}`),
		DependsOn: dep,
	}
	return db
}

func TestSeedTranslatesIDs(t *testing.T) {
	ctx := t.Context()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)

	// Token A plays the real workspace, token B the new fake: two empty workspaces.
	realClient := newSeedTestClient(t, server, "seed-real")
	fakeClient := newSeedTestClient(t, server, "seed-fake")
	dir := t.TempDir()

	realPath := filepath.Join(dir, "real", "resources.json")
	realReport, err := Seed(ctx, realClient, sourceState(), realPath)
	require.NoError(t, err)
	require.Empty(t, realReport.Failed)
	real := readSeedTestState(t, realPath)
	realBytes, err := os.ReadFile(realPath)
	require.NoError(t, err)

	fakePath := filepath.Join(dir, "fake", "resources.json")
	report, err := Seed(ctx, fakeClient, real, fakePath)
	require.NoError(t, err)
	require.Empty(t, report.Failed)
	assert.Equal(t, []string{"resources.jobs.foo", "resources.job_runs.run", "resources.jobs.foo.permissions"}, report.Seeded)

	fake := readSeedTestState(t, fakePath)
	assert.Equal(t, real.Lineage, fake.Lineage)
	assert.Equal(t, real.Serial, fake.Serial)
	require.Len(t, fake.State, len(real.State))

	realJobID := real.State["resources.jobs.foo"].ID
	fakeJobID := fake.State["resources.jobs.foo"].ID
	assert.NotEqual(t, realJobID, fakeJobID)
	assert.Equal(t, fakeJobID, report.IDs[realJobID])
	assert.Equal(t, "/jobs/"+fakeJobID, fake.State["resources.jobs.foo.permissions"].ID)
	assert.JSONEq(t, `{"object_id":"/jobs/`+fakeJobID+`","__embed__":[{"level":"CAN_VIEW","user_name":"viewer@example.com"},{"level":"IS_OWNER","user_name":"owner@example.com"}]}`,
		string(fake.State["resources.jobs.foo.permissions"].State))

	// The fake holds the job under its own ID, and the run belongs to it.
	jobID, err := strconv.ParseInt(fakeJobID, 10, 64)
	require.NoError(t, err)
	job, err := fakeClient.Jobs.GetByJobId(ctx, jobID)
	require.NoError(t, err)
	assert.Equal(t, "seed-job", job.Settings.Name)
	runID, err := strconv.ParseInt(fake.State["resources.job_runs.run"].ID, 10, 64)
	require.NoError(t, err)
	run, err := fakeClient.Jobs.GetRun(ctx, jobs.GetRunRequest{RunId: runID})
	require.NoError(t, err)
	assert.Equal(t, jobID, run.JobId)

	// Seeding reads the source only.
	after, err := os.ReadFile(realPath)
	require.NoError(t, err)
	assert.Equal(t, realBytes, after)
}

func TestSeedReportsFailures(t *testing.T) {
	ctx := t.Context()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client := newSeedTestClient(t, server, "seed-failures")

	source := sourceState()
	source.State["resources.unknown_type.x"] = dstate.ResourceEntry{ID: "x", State: json.RawMessage(`{}`)}
	// A run of a job the state does not hold: the target has no such job, so the create fails.
	source.State["resources.job_runs.orphan"] = dstate.ResourceEntry{ID: "9876543210987", State: json.RawMessage(`{"job_id":5555555555555}`)}

	path := filepath.Join(t.TempDir(), "resources.json")
	report, err := Seed(ctx, client, source, path)
	require.NoError(t, err)

	var failed []string
	for _, f := range report.Failed {
		failed = append(failed, f.Key)
	}
	assert.ElementsMatch(t, []string{"resources.unknown_type.x", "resources.job_runs.orphan"}, failed)
	assert.Len(t, report.Seeded, 3)

	// What could not be created stays in the state under its source ID, so that a plan
	// deletes it when the config no longer has it. An entry of a type this CLI does not know
	// cannot be redacted, and is left out.
	state := readSeedTestState(t, path).State
	assert.Len(t, state, 4)
	assert.NotContains(t, state, "resources.unknown_type.x")
	assert.Equal(t, "9876543210987", state["resources.job_runs.orphan"].ID)
}

func TestSeedDerivesPermissionsOfModel(t *testing.T) {
	ctx := t.Context()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client := newSeedTestClient(t, server, "seed-model")

	// A model's ID is its name, while its permissions use the numeric model_id, which the
	// state of the model does not hold.
	source := dstate.NewDatabase("lineage", 1)
	source.State["resources.models.m"] = dstate.ResourceEntry{ID: "seed-model", State: json.RawMessage(`{"name":"seed-model"}`)}
	source.State["resources.models.m.permissions"] = dstate.ResourceEntry{
		ID:        "/registered-models/4444444444444",
		State:     json.RawMessage(`{"object_id":"/registered-models/4444444444444","__embed__":[{"level":"CAN_READ","user_name":"viewer@example.com"}]}`),
		DependsOn: []deployplan.DependsOnEntry{{Node: "resources.models.m", Label: "${resources.models.m.model_id}"}},
	}

	path := filepath.Join(t.TempDir(), "resources.json")
	report, err := Seed(ctx, client, source, path)
	require.NoError(t, err)
	require.Empty(t, report.Failed)

	model, err := client.ModelRegistry.GetModel(ctx, ml.GetModelRequest{Name: "seed-model"})
	require.NoError(t, err)
	modelID := model.RegisteredModelDatabricks.Id
	require.NotEqual(t, "4444444444444", modelID)
	assert.Equal(t, "/registered-models/"+modelID, readSeedTestState(t, path).State["resources.models.m.permissions"].ID)
}

func TestSeedRefusesExistingPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resources.json")
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	_, err := Seed(t.Context(), nil, sourceState(), path)
	require.ErrorContains(t, err, "exists")
}

func TestReplaceIDs(t *testing.T) {
	ids := map[string]string{"12": "99", "123": "777"}
	got := replaceIDs(json.RawMessage(`{"a":"/jobs/123","b":12,"c":"x12","d":"12.5","e":1234,"f":[12]}`), ids)
	assert.Equal(t, `{"a":"/jobs/777","b":99,"c":"x12","d":"12.5","e":1234,"f":[99]}`, string(got))
}

func TestSeedOrder(t *testing.T) {
	state := map[string]dstate.ResourceEntry{
		"resources.b": {DependsOn: []deployplan.DependsOnEntry{{Node: "resources.c"}}},
		"resources.a": {DependsOn: []deployplan.DependsOnEntry{{Node: "resources.b"}, {Node: "resources.missing"}}},
		"resources.c": {},
	}
	order, err := seedOrder(state)
	require.NoError(t, err)
	assert.Equal(t, []string{"resources.c", "resources.b", "resources.a"}, order)

	state["resources.c"] = dstate.ResourceEntry{DependsOn: []deployplan.DependsOnEntry{{Node: "resources.a"}}}
	_, err = seedOrder(state)
	require.ErrorContains(t, err, "cycle")
}

func TestSeedLeavesOutFailedDashboard(t *testing.T) {
	ctx := t.Context()
	server := testserver.New(t)
	testserver.AddDefaultHandlers(server)
	client := newSeedTestClient(t, server, "seed-dashboard")

	// A file holds the dashboard's path, so the create fails. A check before planning reads
	// every dashboard in the state and fails on a missing one, so the entry is left out and the
	// plan creates the dashboard instead.
	require.NoError(t, client.Workspace.MkdirsByPath(ctx, "/Workspace/Shared"))
	require.NoError(t, client.Workspace.Import(ctx, workspace.Import{
		Path:      "/Workspace/Shared/d.lvdash.json",
		Content:   base64.StdEncoding.EncodeToString([]byte("{}")),
		Format:    workspace.ImportFormatAuto,
		Overwrite: true,
	}))
	source := dstate.NewDatabase("lineage", 1)
	source.State["resources.dashboards.d"] = dstate.ResourceEntry{
		ID:    "0123456789abcdef0123456789abcdef",
		State: json.RawMessage(`{"display_name":"d","parent_path":"/Workspace/Shared","serialized_dashboard":"{}"}`),
	}

	path := filepath.Join(t.TempDir(), "resources.json")
	report, err := Seed(ctx, client, source, path)
	require.NoError(t, err)
	require.Len(t, report.Failed, 1)
	assert.Equal(t, "resources.dashboards.d", report.Failed[0].Key)
	state := readSeedTestState(t, path)
	assert.Empty(t, state.State)
	assert.Equal(t, "lineage", state.Lineage)
	assert.Equal(t, 1, state.Serial)
}

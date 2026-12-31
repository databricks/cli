package dstate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/build"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/bundledeployments"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustFinalize(t *testing.T, db *DeploymentState) {
	t.Helper()
	_, err := db.Finalize(t.Context())
	require.NoError(t, err)
}

func TestOpenSaveFinalizeRoundTrip(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, ctx context.Context, _ WALStore) {
		path := filepath.Join(t.TempDir(), "state.json")

		var db DeploymentState
		require.NoError(t, db.Open(ctx, path, WritingFile, WithRecovery(true), OpenDmsArgs{}))

		require.NoError(t, db.SaveState(ctx, "jobs.my_job", "123", map[string]string{"key": "val"}, nil))
		mustFinalize(t, &db)

		// Re-open and verify persisted data.
		var db2 DeploymentState
		require.NoError(t, db2.Open(ctx, path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		assert.Equal(t, 1, db2.Data.Serial)
		assert.Equal(t, "123", db2.GetResourceID("jobs.my_job"))
		mustFinalize(t, &db2)
	})
}

func TestFinalizeWithoutResourceWrites(t *testing.T) {
	for _, mode := range []Mode{WritingFile, WritingDeploymentHistoryShadow} {
		path := filepath.Join(t.TempDir(), "state.json")
		var db DeploymentState
		require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(true), OpenDmsArgs{}))
		if mode == WritingDeploymentHistoryShadow {
			// A first plan already knows history is enabled, before a state file exists.
			db.Data.Features = map[string]struct{}{FeatureDeploymentHistoryShadow: {}}
		}
		require.NoError(t, db.UpgradeToWrite(t.Context()))
		require.EqualError(t, db.UpgradeToWrite(t.Context()), "internal error: DeploymentState is already open for write")
		mustFinalize(t, &db)

		if mode == WritingFile {
			assert.NoFileExists(t, path)
			continue
		}
		// Even an empty deployment must persist its history marker and stable lineage.
		require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		assert.Equal(t, 1, db.Data.Serial)
		assert.NotEmpty(t, db.Data.Lineage)
		assert.Contains(t, db.StateFeatures(), FeatureDeploymentHistoryShadow)
		mustFinalize(t, &db)

		// Keeping history enabled without changes must not advance the file serial.
		require.NoError(t, db.Open(t.Context(), path, WritingDeploymentHistoryShadow, WithRecovery(false), OpenDmsArgs{}))
		mustFinalize(t, &db)
		require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		assert.Equal(t, 1, db.Data.Serial)
		mustFinalize(t, &db)

		// Turning history off also persists its marker change without resource operations.
		require.NoError(t, db.Open(t.Context(), path, WritingFile, WithRecovery(false), OpenDmsArgs{}))
		mustFinalize(t, &db)
		require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		assert.Equal(t, 2, db.Data.Serial)
		assert.NotContains(t, db.StateFeatures(), FeatureDeploymentHistoryShadow)
		mustFinalize(t, &db)

		// Enabling history on existing state persists the marker, even without resource writes.
		require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		db.Data.Features = map[string]struct{}{FeatureDeploymentHistoryShadow: {}}
		require.NoError(t, db.UpgradeToWrite(t.Context()))
		mustFinalize(t, &db)
		require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
		assert.Equal(t, 3, db.Data.Serial)
		assert.Contains(t, db.StateFeatures(), FeatureDeploymentHistoryShadow)
		mustFinalize(t, &db)
	}
}

func TestAdoptionProvenanceFeature(test *testing.T) {
	for _, testCase := range []struct {
		name    string
		mode    Mode
		history bool
		pending bool
		// noFence skips EnableAdoptionProvenance, as for a matching adoption that needs no fence
		// up front.
		noFence bool
	}{
		{
			name: "file-only adoption adds no feature",
			mode: ReadingFile,
		},
		{
			name:    "shadow WAL drops the fence when nothing is pending",
			mode:    ReadingFile,
			history: true,
		},
		{
			name:    "service-only tombstone drops the fence when nothing is pending",
			mode:    WritingDeploymentHistoryOnly,
			history: true,
		},
		{
			name:    "service-only tombstone keeps the fence for a pending observation",
			mode:    WritingDeploymentHistoryOnly,
			history: true,
			pending: true,
		},
		{
			name:    "service-only tombstone adds a missing fence for a pending observation",
			mode:    WritingDeploymentHistoryOnly,
			history: true,
			pending: true,
			noFence: true,
		},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			path := filepath.Join(test.TempDir(), "resources.json")
			var db DeploymentState
			require.NoError(test, db.Open(test.Context(), path, testCase.mode, WithRecovery(false), OpenDmsArgs{}))
			if testCase.history && testCase.mode == ReadingFile {
				db.Data.Features = map[string]struct{}{FeatureDeploymentHistoryShadow: {}}
			}
			if testCase.pending {
				db.Data.State["resources.schemas.foo.grants"] = ResourceEntry{ID: "schema/main.foo", State: json.RawMessage(`{}`), AdoptionPending: true}
			}
			if !testCase.noFence {
				db.EnableAdoptionProvenance()
			}
			_, hasFeature := db.StateFeatures()[FeatureAdoptionProvenance]
			assert.Equal(test, testCase.history && !testCase.noFence, hasFeature)
			require.NoError(test, assertNoUnsupportedFeatures(db.StateFeatures()))
			require.NoError(test, db.UpgradeToWrite(test.Context()))
			if !testCase.history {
				require.NoError(test, db.SaveState(test.Context(), "resources.schemas.foo", "main.foo", map[string]string{"name": "foo"}, nil))
			}
			mustFinalize(test, &db)
			raw, err := os.ReadFile(path)
			require.NoError(test, err)
			var persisted Database
			require.NoError(test, json.Unmarshal(raw, &persisted))
			_, hasFeature = persisted.Features[FeatureAdoptionProvenance]
			assert.Equal(test, testCase.pending, hasFeature)
			if testCase.mode == WritingDeploymentHistoryOnly {
				assert.Empty(test, persisted.State)
			}
		})
	}
}

func TestDataForFileSerial(t *testing.T) {
	tests := []struct {
		name       string
		recording  bool
		versionID  int
		wantSerial int
	}{
		{name: "direct state keeps its serial", versionID: 7, wantSerial: 3},
		{name: "recorded state caches the current version", recording: true, versionID: 7, wantSerial: 7},
		{name: "no recorded version omits the serial", recording: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := DeploymentState{
				Data:      NewDatabase("test-lineage", 3),
				mode:      ReadingFile,
				VersionID: tt.versionID,
			}
			if tt.recording {
				db.mode = WritingDeploymentHistoryOnly
			}
			db.Data.State["resources.jobs.foo"] = ResourceEntry{ID: "123", State: json.RawMessage(`{"name":"foo"}`)}

			snapshot := db.dataForFile()
			assert.Equal(t, tt.wantSerial, snapshot.Serial)
			assert.Equal(t, 3, db.Data.Serial)
			assert.Len(t, db.Data.State, 1)
			if tt.recording {
				assert.Empty(t, snapshot.State)
				assert.Contains(t, snapshot.Features, FeatureDeploymentHistory)
			} else {
				assert.Equal(t, db.Data.State, snapshot.State)
			}
			data, err := json.Marshal(snapshot)
			require.NoError(t, err)
			if tt.wantSerial == 0 {
				assert.NotContains(t, string(data), `"serial"`)
			}
		})
	}
}

func TestOpenUsesDMSVersionForSerial(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/bundle/deployments/123/resources", func(req testserver.Request) any {
		return bundledeployments.ListResourcesResponse{}
	})
	testserver.AddDefaultHandlers(server)
	client, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "testtoken"})
	require.NoError(t, err)

	tests := []struct {
		name          string
		omitSerial    bool
		fileSerial    int
		unmarked      bool
		deploymentID  string
		lastVersionID int
		wantErr       string
	}{
		{
			name:          "legacy missing serial",
			omitSerial:    true,
			deploymentID:  "123",
			lastVersionID: 7,
		},
		{
			name:          "legacy zero serial",
			deploymentID:  "123",
			lastVersionID: 7,
		},
		{
			name:          "serial copy behind service",
			fileSerial:    2,
			deploymentID:  "123",
			lastVersionID: 7,
		},
		{
			name:          "serial copy equal to service",
			fileSerial:    7,
			deploymentID:  "123",
			lastVersionID: 7,
		},
		{
			name:          "serial copy ahead of service",
			fileSerial:    99,
			deploymentID:  "123",
			lastVersionID: 7,
			wantErr:       "resource state serial (99) is ahead of deployment history version (7)",
		},
		{
			name: "no deployment has version zero",
		},
		{
			name:       "positive serial copy without deployment",
			fileSerial: 99,
			wantErr:    "resource state serial (99) is ahead of deployment history version (0)",
		},
		{
			name:         "positive serial copy without recorded version",
			fileSerial:   1,
			deploymentID: "123",
			wantErr:      "resource state serial (1) is ahead of deployment history version (0)",
		},
		{
			name:          "unmarked serial can be ahead of service",
			fileSerial:    99,
			unmarked:      true,
			deploymentID:  "123",
			lastVersionID: 7,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "resources.json")
			seed := map[string]any{
				"state_version": currentStateVersion,
				"cli_version":   "99.0.0",
				"lineage":       "test-lineage",
				"features":      map[string]struct{}{FeatureDeploymentHistory: {}},
				"state":         map[string]ResourceEntry{},
			}
			if !tt.omitSerial {
				seed["serial"] = tt.fileSerial
			}
			if tt.unmarked {
				delete(seed, "features")
			}
			data, err := json.Marshal(seed)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, data, 0o600))

			ctx := cmdctx.SetWorkspaceClient(t.Context(), client)
			var db DeploymentState
			err = db.Open(ctx, path, WritingDeploymentHistoryOnly, WithRecovery(false), OpenDmsArgs{
				DeploymentID: tt.deploymentID, LastVersionID: tt.lastVersionID,
			})
			if tt.wantErr != "" {
				require.EqualError(t, err, "inconsistent deployment state: "+tt.wantErr)
				assert.False(t, db.IsOpen())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.lastVersionID, db.GetSerial())
			assert.Equal(t, "99.0.0", db.StateCLIVersion(), "preserve the last writer for downgrade warnings")
			mustFinalize(t, &db)
		})
	}
}

func TestExportStateFromDataJobRunJobID(t *testing.T) {
	data := Database{
		State: map[string]ResourceEntry{
			"resources.job_runs.my_run": {
				ID:    "456",
				State: json.RawMessage(`{"job_id": 123}`),
			},
			// A permissions sub-resource entry shares the ".job_runs." infix but
			// is not a run. Its state even carries a job_id to prove we match on
			// the exact resource type, not a substring of the key.
			"resources.job_runs.my_run.permissions": {
				ID:    "456",
				State: json.RawMessage(`{"job_id": 999}`),
			},
		},
	}

	result := ExportStateFromData(data)

	assert.Equal(t, int64(123), result["resources.job_runs.my_run"].JobID)
	assert.Equal(t, int64(0), result["resources.job_runs.my_run.permissions"].JobID)
}

func TestExportStateFromDataPostgresProjectUid(t *testing.T) {
	data := NewDatabase("lineage", 1)
	data.State["resources.postgres_projects.my_project"] = ResourceEntry{ID: "projects/my-project", State: json.RawMessage(`{"project_id": "my-project", "uid": "uid-1"}`)}
	data.State["resources.postgres_projects.my_project.permissions"] = ResourceEntry{ID: "projects/my-project", State: json.RawMessage(`{"uid": "uid-2"}`)}
	result := ExportStateFromData(data)
	assert.Equal(t, "uid-1", result["resources.postgres_projects.my_project"].Uid)
	assert.Empty(t, result["resources.postgres_projects.my_project.permissions"].Uid)
}

func TestExportStateFromDataDashboardEtag(t *testing.T) {
	data := Database{
		State: map[string]ResourceEntry{
			"resources.dashboards.my_dash": {
				ID:    "abc",
				State: json.RawMessage(`{"etag": "v1"}`),
			},
			// A permissions sub-resource entry shares the ".dashboards." infix but
			// is not a dashboard; its etag must not be lifted onto it.
			"resources.dashboards.my_dash.permissions": {
				ID:    "abc",
				State: json.RawMessage(`{"etag": "v2"}`),
			},
		},
	}

	result := ExportStateFromData(data)

	assert.Equal(t, "v1", result["resources.dashboards.my_dash"].ETag)
	assert.Empty(t, result["resources.dashboards.my_dash.permissions"].ETag)
}

func TestExportStateFromDataGenieAgentEtag(t *testing.T) {
	data := NewDatabase("lineage", 1)
	data.State["resources.genie_agents.agent"] = ResourceEntry{ID: "agent-id", State: json.RawMessage(`{"etag": "v1"}`)}
	data.State["resources.genie_agents.agent.permissions"] = ResourceEntry{ID: "agent-id", State: json.RawMessage(`{"etag": "v2"}`)}
	result := ExportStateFromData(data)
	assert.Equal(t, "v1", result["resources.genie_agents.agent"].ETag)
	assert.Empty(t, result["resources.genie_agents.agent.permissions"].ETag)
}

func TestExportStateFromDataEtag(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		resourceType string
		state        json.RawMessage
		etag         string
	}{
		{
			name:         "opted-in resource type",
			resourceType: "dashboards",
			state:        json.RawMessage(`{"etag":"v1"}`),
			etag:         "v1",
		},
		{
			name:         "opted-out resource type",
			resourceType: "genie_spaces",
			state:        json.RawMessage(`{"etag":"v1"}`),
		},
		{
			name:         "unknown resource type",
			resourceType: "future_resource",
			state:        json.RawMessage(`{"etag":"v1"}`),
		},
		{
			name:         "nested field is not a resource token",
			resourceType: "dashboards",
			state:        json.RawMessage(`{"settings":{"etag":"nested"}}`),
		},
		{
			name:         "invalid token type",
			resourceType: "dashboards",
			state:        json.RawMessage(`{"etag":42}`),
		},
		{
			name:         "empty state",
			resourceType: "dashboards",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			data := NewDatabase("lineage", 1)
			key := "resources." + testCase.resourceType + ".resource"
			data.State[key] = ResourceEntry{ID: "id", State: testCase.state}
			assert.Equal(t, testCase.etag, ExportStateFromData(data)[key].ETag)
		})
	}
}

func TestPanicOnDoubleOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	var db DeploymentState
	require.NoError(t, db.Open(t.Context(), path, WritingFile, WithRecovery(true), OpenDmsArgs{}))

	assert.Panics(t, func() {
		_ = db.Open(t.Context(), path, WritingFile, WithRecovery(true), OpenDmsArgs{})
	})
	mustFinalize(t, &db)
}

// TestCLIVersionRecordsLastWriter pins that cli_version tracks the CLI that last
// wrote the state, not the one that created it. Previously the field was only set
// when the state was first created: the WAL header carried the deploying CLI's
// version but replay dropped it, so a state stayed pinned to its original writer
// no matter how many times a newer CLI deployed over it.
func TestCLIVersionRecordsLastWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	// A state written by some older CLI.
	seed := `{"state_version":2,"cli_version":"0.1.2","lineage":"test-lineage","serial":1,"state":{}}`
	require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))

	var db DeploymentState
	require.NoError(t, db.Open(t.Context(), path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	require.NoError(t, db.SaveState(t.Context(), "resources.jobs.my_job", "123", map[string]string{"k": "v"}, nil))
	mustFinalize(t, &db)

	var reopened DeploymentState
	require.NoError(t, reopened.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
	assert.Equal(t, build.GetInfo().Version, reopened.Data.CLIVersion)
	assert.Equal(t, 2, reopened.Data.Serial)
	mustFinalize(t, &reopened)
}

// TestHeaderOnlyWALDoesNotUpdateCLIVersion is the counterpart to the serial
// invariant below: a deploy that commits nothing does not persist a state file,
// so it must not claim to have written one.
func TestHeaderOnlyWALDoesNotUpdateCLIVersion(t *testing.T) {
	forEachWALStore(t, func(t *testing.T, ctx context.Context, store WALStore) {
		path := filepath.Join(t.TempDir(), "state.json")
		walPath := path + walSuffix

		seed := `{"state_version":2,"cli_version":"0.1.2","lineage":"test-lineage","serial":1,"state":{}}`
		require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))

		header := Header{Lineage: "test-lineage", Serial: 2, StateVersion: currentStateVersion, CLIVersion: build.GetInfo().Version}
		headerLine, err := json.Marshal(header)
		require.NoError(t, err)
		writeStoreFile(t, store, walPath, string(headerLine)+"\n")

		var recovered DeploymentState
		require.NoError(t, recovered.Open(ctx, path, ReadingFile, WithRecovery(true), OpenDmsArgs{}))
		assert.Equal(t, "0.1.2", recovered.Data.CLIVersion, "a header-only WAL wrote no state, so the version must not move")
		assert.Equal(t, 1, recovered.Data.Serial)
		mustFinalize(t, &recovered)
	})
}

func TestHeaderOnlyWALRecoveryDoesNotAdvanceSerial(t *testing.T) {
	forEachWALStore(t, testHeaderOnlyWALRecoveryDoesNotAdvanceSerial)
}

func testHeaderOnlyWALRecoveryDoesNotAdvanceSerial(t *testing.T, ctx context.Context, store WALStore) {
	path := filepath.Join(t.TempDir(), "state.json")
	walPath := path + walSuffix

	// Commit serial 1 with one resource.
	var db DeploymentState
	require.NoError(t, db.Open(ctx, path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	require.NoError(t, db.SaveState(ctx, "jobs.my_job", "123", map[string]string{}, nil))
	mustFinalize(t, &db)

	var committed DeploymentState
	require.NoError(t, committed.Open(ctx, path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
	lineage := committed.Data.Lineage
	require.Equal(t, 1, committed.Data.Serial)
	mustFinalize(t, &committed)

	// A deploy that opens the WAL for write but commits nothing (e.g. planning
	// fails after UpgradeToWrite) leaves a header-only WAL behind, here at the
	// expected serial 2. Recovering it must not advance the serial past the
	// committed 1, otherwise a second such failed deploy would write its header
	// at serial 3 and be rejected as ahead of the committed state.
	header := Header{Lineage: lineage, Serial: 2, StateVersion: currentStateVersion}
	headerLine, err := json.Marshal(header)
	require.NoError(t, err)
	writeStoreFile(t, store, walPath, string(headerLine)+"\n")

	var recovered DeploymentState
	require.NoError(t, recovered.Open(ctx, path, ReadingFile, WithRecovery(true), OpenDmsArgs{}))
	assert.Equal(t, 1, recovered.Data.Serial)
	assert.Equal(t, "123", recovered.GetResourceID("jobs.my_job"))
	assert.False(t, storeHas(t, store, walPath))
	mustFinalize(t, &recovered)
}

func TestEmptyFeatureStateAcceptedWithoutFlippingVersion(t *testing.T) {
	empty := &Database{StateVersion: 3}
	require.NoError(t, migrateState(empty))
	assert.Equal(t, 3, empty.StateVersion, "v3 + no features keeps its on-disk version, not flipped to v2")

	// Version 3 states with unknown features must still be refused.
	withFeature := &Database{
		StateVersion: 3,
		Features:     map[string]struct{}{"future_feature": {}},
	}
	err := migrateState(withFeature)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "requires features this CLI does not support")
	assert.Contains(t, err.Error(), "future_feature")
	assert.Contains(t, err.Error(), "upgrade to the latest CLI version")
	assert.Contains(t, err.Error(), featuresDocURL)
}

func TestDeleteState(t *testing.T) {
	forEachWALStore(t, testDeleteState)
}

func testDeleteState(t *testing.T, ctx context.Context, _ WALStore) {
	path := filepath.Join(t.TempDir(), "state.json")

	var db DeploymentState
	require.NoError(t, db.Open(ctx, path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	require.NoError(t, db.SaveState(ctx, "jobs.my_job", "123", map[string]string{}, nil))
	mustFinalize(t, &db)

	var db2 DeploymentState
	require.NoError(t, db2.Open(ctx, path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	require.NoError(t, db2.DeleteState(ctx, "jobs.my_job", false))
	mustFinalize(t, &db2)

	var db3 DeploymentState
	require.NoError(t, db3.Open(ctx, path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
	assert.Equal(t, 2, db3.Data.Serial)
	assert.Empty(t, db3.GetResourceID("jobs.my_job"))
	mustFinalize(t, &db3)
}

func TestGetOrInitLineageReadableBeforeWriteAndPersisted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	// Fresh state opened read-only, as the deploy does before planning: no
	// lineage yet.
	var db DeploymentState
	require.NoError(t, db.Open(t.Context(), path, ReadingFile, WithRecovery(true), OpenDmsArgs{}))
	require.Empty(t, db.Data.Lineage)

	// GetOrInitLineage initializes the lineage and makes it readable before any
	// write (i.e. before planning), and is stable across calls.
	lineage := db.GetOrInitLineage()
	require.NotEmpty(t, lineage)
	require.Equal(t, lineage, db.GetOrInitLineage())

	// Upgrading to write reuses the same lineage (it goes into the WAL header),
	// and a write makes it durable.
	require.NoError(t, db.UpgradeToWrite(t.Context()))
	require.NoError(t, db.SaveState(t.Context(), "jobs.my_job", "123", map[string]string{}, nil))
	mustFinalize(t, &db)

	// Re-open: the persisted lineage matches the one read before the write.
	var reopened DeploymentState
	require.NoError(t, reopened.Open(t.Context(), path, ReadingFile, WithRecovery(false), OpenDmsArgs{}))
	assert.Equal(t, lineage, reopened.Data.Lineage)
	mustFinalize(t, &reopened)
}

// TestOpenFailureLeavesStateClosed pins that a failed Open leaves the receiver
// closed. Open assigns db.Path before the steps that can fail, so an unreadable
// state file used to leave Path set: the next Open on the same value panicked
// with "state already opened" instead of reporting the real error.
func TestOpenFailureLeavesStateClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))

	var db DeploymentState
	require.Error(t, db.Open(t.Context(), path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	assert.Empty(t, db.Path)

	// Once the state file is readable, the same receiver opens without panicking.
	seed := `{"state_version":2,"cli_version":"0.1.2","lineage":"test-lineage","serial":1,"state":{}}`
	require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
	require.NoError(t, db.Open(t.Context(), path, WritingFile, WithRecovery(true), OpenDmsArgs{}))
	assert.Equal(t, "test-lineage", db.Data.Lineage)
	mustFinalize(t, &db)
}

func TestGetSerialWithHistoryUsesLatestCounter(t *testing.T) {
	for _, mode := range []Mode{ReadingFile, WritingDeploymentHistoryShadow} {
		db := DeploymentState{mode: mode, Data: NewDatabase("", 4), VersionID: 7}
		assert.Equal(t, 7, db.GetSerial(), "mode=%d: service version is ahead", mode)
		db.Data.Serial = 9
		assert.Equal(t, 9, db.GetSerial(), "mode=%d: file serial is ahead", mode)
	}
}

package pipelines

import (
	"net/url"
	"testing"
	"time"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchAndDisplayPipelineUpdateFiltersProgressAcrossPages(t *testing.T) {
	server := testserver.New(t)
	server.Handle("GET", "/api/2.0/pipelines/pipeline-1/updates/update-1", func(req testserver.Request) any {
		return pipelines.GetUpdateResponse{Update: &pipelines.UpdateInfo{UpdateId: "update-1"}}
	})
	var queries []url.Values
	server.Handle("GET", "/api/2.0/pipelines/pipeline-1/events", func(req testserver.Request) any {
		queries = append(queries, req.URL.Query())
		if req.URL.Query().Get("page_token") == "" {
			return pipelines.ListPipelineEventsResponse{
				NextPageToken: "next-page",
				Events: []pipelines.PipelineEvent{
					{EventType: "update_progress", Timestamp: "2026-01-01T00:00:00Z", Message: "Update is WAITING_FOR_RESOURCES."},
					{EventType: "flow_progress", Timestamp: "2026-01-01T00:00:05Z", Message: "Flow is PLANNING."},
				},
			}
		}
		return pipelines.ListPipelineEventsResponse{
			Events: []pipelines.PipelineEvent{
				{EventType: "update_progress", Timestamp: "2026-01-01T00:00:10Z", Message: "Update is COMPLETED."},
			},
		}
	})
	w, err := databricks.NewWorkspaceClient(&databricks.Config{Host: server.URL, Token: "test-token"})
	require.NoError(t, err)
	ctx, stdout := cmdio.NewTestContextWithStdout(t.Context())

	err = fetchAndDisplayPipelineUpdate(ctx, w, "pipeline-1", "update-1")
	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "WAITING_FOR_RESOURCES")
	assert.Contains(t, stdout.String(), "10.0s")
	// The API rejects a page_token beside filter or order_by, which the token carries.
	assert.Equal(t, []url.Values{
		{"filter": {"update_id='update-1'"}, "order_by": {"timestamp asc"}},
		{"page_token": {"next-page"}},
	}, queries)
}

func TestDisplayPipelineUpdate(t *testing.T) {
	tests := []struct {
		name       string
		update     pipelines.UpdateInfo
		pipelineID string
		events     []pipelines.PipelineEvent
		expected   string
	}{
		{
			name: "comprehensive pipeline update with all fields",
			update: pipelines.UpdateInfo{
				UpdateId:     "update-123",
				FullRefresh:  true,
				Cause:        "Manual trigger",
				CreationTime: 1640995200000, // 2022-01-01T00:00:00Z
				ClusterId:    "cluster-456",
				Config: &pipelines.PipelineSpec{
					Name:        "test-pipeline",
					Id:          "pipeline-789",
					Serverless:  true,
					Channel:     "CURRENT",
					Continuous:  true, //nolint:staticcheck // SA1019: pipeline continuous is deprecated in the SDK but remains a supported bundle config field
					Development: true, //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
					Catalog:     "test_catalog",
					Schema:      "test_schema",
				},
			},
			pipelineID: "pipeline-456",
			events: []pipelines.PipelineEvent{
				{
					Timestamp: "2022-01-01T00:00:00Z",
					EventType: "update_progress",
				},
				{
					Timestamp: "2022-01-01T01:00:00Z",
					EventType: "update_progress",
				},
			},
			expected: `
Update for pipeline test-pipeline completed successfully.

Pipeline ID: pipeline-789
Update start time: 2022-01-01T00:00:00Z
Update end time: 2022-01-01T01:00:00Z

Pipeline configurations for this update:
• All tables are fully refreshed
• Update cause: Manual trigger
• Serverless compute
• Channel: CURRENT
• Continuous pipeline
• Development mode
• Catalog: test_catalog
• Schema: test_schema
`,
		},
		{
			name: "minimal pipeline update with default refresh",
			update: pipelines.UpdateInfo{
				UpdateId: "update-456",
			},
			pipelineID: "pipeline-789",
			events:     []pipelines.PipelineEvent{},
			expected: `
Update for pipeline completed successfully.

Pipeline configurations for this update:
• All tables are refreshed
`,
		},
		{
			name: "pipeline update with mixed refresh selections",
			update: pipelines.UpdateInfo{
				UpdateId:             "update-789",
				RefreshSelection:     []string{"table1", "table2"},
				FullRefreshSelection: []string{"table3"},
			},
			pipelineID: "pipeline-101",
			events: []pipelines.PipelineEvent{
				{
					Timestamp: "2022-01-01T02:00:00Z",
					EventType: "update_progress",
				},
			},
			expected: `
Update for pipeline completed successfully.

Pipeline configurations for this update:
• Refreshed [table1, table2]
• Full refreshed [table3]
`,
		},
		{
			name: "pipeline update with file refresh selections",
			update: pipelines.UpdateInfo{
				RefreshSelectionByPath:     []string{"/Workspace/Shared/source.sql"},
				FullRefreshSelectionByPath: []string{"/Workspace/Shared/notebook"},
			},
			expected: `
Update for pipeline completed successfully.

Pipeline configurations for this update:
• Refreshed tables defined in [/Workspace/Shared/source.sql]
• Full refreshed tables defined in [/Workspace/Shared/notebook]
`,
		},
		{
			name: "pipeline update with table refresh and file full refresh",
			update: pipelines.UpdateInfo{
				RefreshSelection:           []string{"table1"},
				FullRefreshSelectionByPath: []string{"/Workspace/Shared/source.sql"},
			},
			expected: `
Update for pipeline completed successfully.

Pipeline configurations for this update:
• Refreshed [table1]
• Full refreshed tables defined in [/Workspace/Shared/source.sql]
`,
		},
		{
			name: "pipeline update with storage instead of catalog/schema",
			update: pipelines.UpdateInfo{
				UpdateId: "update-storage",
				Config: &pipelines.PipelineSpec{
					Name:    "test-pipeline",
					Id:      "pipeline-789",
					Storage: "test_storage",
				},
			},
			pipelineID: "pipeline-456",
			events:     []pipelines.PipelineEvent{},
			expected: `
Update for pipeline test-pipeline completed successfully.

Pipeline ID: pipeline-789

Pipeline configurations for this update:
• All tables are refreshed
• Storage: test_storage
`,
		},
		{
			name: "pipeline update with classic compute and no config",
			update: pipelines.UpdateInfo{
				UpdateId:  "update-classic",
				ClusterId: "cluster-123",
			},
			pipelineID: "pipeline-456",
			events:     []pipelines.PipelineEvent{},
			expected: `
Update for pipeline completed successfully.

Pipeline configurations for this update:
• All tables are refreshed
• Classic compute: cluster-123
`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, stdout := cmdio.NewTestContextWithStdout(t.Context())

			err := displayPipelineUpdate(ctx, tt.update, tt.pipelineID, tt.events)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected, stdout.String())
		})
	}
}

func TestEventTimeDifference(t *testing.T) {
	tests := []struct {
		name           string
		earlierEvent   pipelines.PipelineEvent
		laterEvent     pipelines.PipelineEvent
		expectedResult time.Duration
		expectedError  string
	}{
		{
			name: "normal time difference - seconds",
			earlierEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			laterEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:05.000Z",
			},
			expectedResult: 5 * time.Second,
			expectedError:  "",
		},
		{
			name: "normal time difference - minutes and seconds",
			earlierEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			laterEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:01:30.000Z",
			},
			expectedResult: 90 * time.Second,
			expectedError:  "",
		},
		{
			name: "millisecond precision",
			earlierEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			laterEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.500Z",
			},
			expectedResult: 500 * time.Millisecond,
			expectedError:  "",
		},
		{
			name: "edge case - same timestamp",
			earlierEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			laterEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			expectedResult: 0,
			expectedError:  "",
		},
		{
			name: "edge case - invalid timestamp format",
			earlierEvent: pipelines.PipelineEvent{
				Timestamp: "invalid-timestamp",
			},
			laterEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			expectedResult: 0,
			expectedError:  "parsing time \"invalid-timestamp\" as \"2006-01-02T15:04:05.999999999Z07:00\": cannot parse \"invalid-timestamp\" as \"2006\"",
		},
		{
			name: "edge case - later event before earlier event",
			earlierEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:05.000Z",
			},
			laterEvent: pipelines.PipelineEvent{
				Timestamp: "2022-01-01T00:00:00.000Z",
			},
			expectedResult: 0,
			expectedError:  "second event timestamp must be after first event timestamp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := eventTimeDifference(tt.earlierEvent, tt.laterEvent)

			if tt.expectedError != "" {
				assert.Error(t, err)
				assert.Equal(t, tt.expectedError, err.Error())
				t.Skip()
			}

			assert.NoError(t, err)
			assert.Equal(t, tt.expectedResult, result)
		})
	}
}

func TestReadableDuration(t *testing.T) {
	tests := []struct {
		name        string
		duration    time.Duration
		expected    string
		expectError bool
	}{
		{"milliseconds", 500 * time.Millisecond, "500ms", false},
		{"seconds", 2*time.Second + 500*time.Millisecond, "2.5s", false},
		{"minutes", 2*time.Minute + 30*time.Second, "2m 30s", false},
		{"hours", 2*time.Hour + 30*time.Minute, "2h 30m", false},
		{"negative duration", -1 * time.Second, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := readableDuration(tt.duration)
			if tt.expectError {
				assert.Error(t, err)
				assert.Empty(t, result)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}

func TestDisplayProgressEventsDurations(t *testing.T) {
	tests := []struct {
		name     string
		events   []pipelines.PipelineEvent
		expected string
	}{
		{
			name: "pipeline completed with all phases",
			events: []pipelines.PipelineEvent{
				{
					Timestamp: "2022-01-01T00:00:01.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-123 is CREATED.",
				},
				{
					Timestamp: "2022-01-01T00:00:02.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-123 is WAITING_FOR_RESOURCES.",
				},
				{
					Timestamp: "2022-01-01T00:00:03.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-123 is INITIALIZING.",
				},
				{
					Timestamp: "2022-01-01T00:00:04.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-123 is SETTING_UP_TABLES.",
				},
				{
					Timestamp: "2022-01-01T00:00:05.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-123 is RUNNING.",
				},
				{
					Timestamp: "2022-01-01T00:01:30.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-123 is COMPLETED.",
				},
			},
			expected: `
Run Phase                 Duration
---------                 --------
CREATED                   1.0s
WAITING_FOR_RESOURCES     1.0s
INITIALIZING              1.0s
SETTING_UP_TABLES         1.0s
RUNNING                   1m 25s
`,
		},
		{
			name: "pipeline with millisecond and decimal second durations",
			events: []pipelines.PipelineEvent{
				{
					Timestamp: "2022-01-01T00:00:00.000Z",
					EventType: "update_progress",
					Message:   "Update test-update-ms is WAITING_FOR_RESOURCES.",
				},
				{
					Timestamp: "2022-01-01T00:00:00.500Z",
					EventType: "update_progress",
					Message:   "Update test-update-ms is RUNNING.",
				},
				{
					Timestamp: "2022-01-01T00:00:01.250Z",
					EventType: "update_progress",
					Message:   "Update test-update-ms is COMPLETED.",
				},
			},
			expected: `
Run Phase                 Duration
---------                 --------
WAITING_FOR_RESOURCES     500ms
RUNNING                   750ms
`,
		},

		{
			name:     "edge cases - empty event",
			events:   []pipelines.PipelineEvent{},
			expected: "",
		},
		{
			name: "edge cases - single event",
			events: []pipelines.PipelineEvent{
				{
					Timestamp: "2022-01-01T00:00:00Z",
					EventType: "update_progress",
					Message:   "Update test-update-single is RUNNING.",
				},
			},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, stdout := cmdio.NewTestContextWithStdout(t.Context())

			err := displayProgressEventsDurations(ctx, tt.events)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected, stdout.String())
		})
	}
}

package progress

import (
	"net/url"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateTrackerEventsReadsEveryPage(t *testing.T) {
	server := testserver.New(t)
	var queries []url.Values
	server.Handle("GET", "/api/2.0/pipelines/p1/events", func(req testserver.Request) any {
		queries = append(queries, req.URL.Query())
		if req.URL.Query().Get("page_token") == "" {
			return pipelines.ListPipelineEventsResponse{
				Events: []pipelines.PipelineEvent{
					{
						EventType: "update_progress",
						Timestamp: "2026-01-01T00:00:03.000Z",
						Message:   "Update is COMPLETED.",
					},
					{
						EventType: "create_update",
						Timestamp: "2026-01-01T00:00:02.000Z",
						Message:   "Update u1 started.",
					},
				},
				NextPageToken: "page-2",
			}
		}
		return pipelines.ListPipelineEventsResponse{
			Events: []pipelines.PipelineEvent{
				{
					EventType: "flow_progress",
					Timestamp: "2026-01-01T00:00:01.000Z",
					Message:   "Flow is RUNNING.",
				},
			},
		}
	})
	cfg := &databricks.Config{Host: server.URL, Token: "token"}
	w, err := databricks.NewWorkspaceClient(cfg)
	require.NoError(t, err)
	tracker := NewUpdateTracker("p1", "u1", w)

	events, err := tracker.Events(t.Context())
	require.NoError(t, err)

	var messages []string
	for _, event := range events {
		messages = append(messages, event.Message)
	}
	assert.Equal(t, []string{"Flow is RUNNING.", "Update is COMPLETED."}, messages)
	assert.Equal(t, "2026-01-01T00:00:03.000Z", tracker.LatestEventTimestamp)
	// The API rejects a page_token beside a filter, which the token carries.
	assert.Equal(t, []url.Values{
		{"filter": {"update_id = 'u1'"}, "max_results": {"100"}},
		{"page_token": {"page-2"}, "max_results": {"100"}},
	}, queries)
}

func TestFlowProgressEventToString(t *testing.T) {
	event := ProgressEvent{
		EventType: "flow_progress",
		Message:   "my_message",
		Level:     pipelines.EventLevelInfo,
		Origin: &pipelines.Origin{
			FlowName:     "my_flow",
			PipelineName: "my_pipeline",
		},
		Timestamp: "2023-03-27T23:30:36.122Z",
	}
	assert.Equal(t, `2023-03-27T23:30:36.122Z flow_progress   INFO "my_message"`, event.String())
}

func TestUpdateProgressEventToString(t *testing.T) {
	event := ProgressEvent{
		EventType: "update_progress",
		Message:   "my_message",
		Level:     pipelines.EventLevelError,
		Origin: &pipelines.Origin{
			FlowName:     "my_flow",
			PipelineName: "my_pipeline",
		},
		Timestamp: "2023-03-27T23:30:36.122Z",
	}
	assert.Equal(t, `2023-03-27T23:30:36.122Z update_progress ERROR "my_message"`, event.String())
}

func TestUpdateErrorEventToString(t *testing.T) {
	event := ProgressEvent{
		EventType: "update_progress",
		Message:   "failed to update pipeline",
		Level:     pipelines.EventLevelError,
		Origin: &pipelines.Origin{
			FlowName:     "my_flow",
			PipelineName: "my_pipeline",
		},
		Timestamp: "2023-03-27T23:30:36.122Z",
		Error: &pipelines.ErrorDetail{
			Exceptions: []pipelines.SerializedException{
				{
					Message: "parsing error",
				},
			},
		},
	}
	assert.Equal(t, "2023-03-27T23:30:36.122Z update_progress ERROR \"failed to update pipeline\"\nparsing error", event.String())
}

func TestUpdateErrorIgnoredForWarnEvents(t *testing.T) {
	event := ProgressEvent{
		EventType: "update_progress",
		Message:   "failed to update pipeline",
		Level:     pipelines.EventLevelWarn,
		Origin: &pipelines.Origin{
			FlowName:     "my_flow",
			PipelineName: "my_pipeline",
		},
		Timestamp: "2023-03-27T23:30:36.122Z",
		Error: &pipelines.ErrorDetail{
			Exceptions: []pipelines.SerializedException{
				{
					Message: "THIS IS IGNORED",
				},
			},
		},
	}
	assert.Equal(t, "2023-03-27T23:30:36.122Z update_progress WARN \"failed to update pipeline\"", event.String())
}

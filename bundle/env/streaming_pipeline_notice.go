package env

import (
	"context"

	envlib "github.com/databricks/cli/libs/env"
)

// StreamingPipelineNoticeVariable names the environment variable that turns on the
// recommendation shown for a continuous job that runs a task on classic compute.
const StreamingPipelineNoticeVariable = "DATABRICKS_BUNDLE_STREAMING_PIPELINE_NOTICE"

// StreamingPipelineNotice reports whether the recommendation is turned on. The value
// is read as a boolean, so "0" or "false" leave it off.
func StreamingPipelineNotice(ctx context.Context) bool {
	enabled, _ := envlib.GetBool(ctx, StreamingPipelineNoticeVariable)
	return enabled
}

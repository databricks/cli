package statemgmt

import (
	"context"
	"encoding/json"
	"os"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry"
)

// ReportSavedLineage tags the telemetry of a command that started without a state with the
// lineage of the local state file it saved, if any. It reads the file rather than the
// in-memory state because a deploy that records nothing assigns a lineage but never saves it.
// Only telemetry is tagged: requests still running in the background, such as the version
// heartbeat, may set the user agent of this context concurrently.
func ReportSavedLineage(ctx context.Context, b *bundle.Bundle) {
	if telemetry.StateLineageHash(ctx) != "" {
		return
	}
	_, localPath := b.StateFilenameDirect(ctx)
	content, err := os.ReadFile(localPath)
	if err != nil {
		return
	}
	var state StateDesc
	if err := json.Unmarshal(content, &state); err != nil {
		log.Debugf(ctx, "Reading the lineage of %s: %s", localPath, err)
		return
	}
	if lineage := state.LineageHash(); lineage != "" {
		telemetry.SetStateLineageHash(ctx, lineage)
	}
}

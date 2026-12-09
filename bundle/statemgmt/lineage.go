package statemgmt

import (
	"context"
	"encoding/json"
	"os"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// WithLineage tags the user agent and the command's telemetry with the hashed state
// lineage, so requests and events from different CLI invocations against the same
// deployment can be correlated. A state that was never saved has no lineage and nothing
// is added; WithSavedLineage covers the deploy that saves it first.
func WithLineage(ctx context.Context, stateDesc *StateDesc) context.Context {
	lineage := stateDesc.LineageHash()
	if lineage == "" {
		return ctx
	}
	telemetry.SetStateLineageHash(ctx, lineage)
	return useragent.InContext(ctx, "lineage", lineage)
}

// WithSavedLineage tags a command that started without a state with the lineage of the
// local state file it saved, if any. It reads the file rather than the in-memory state
// because a deploy that records nothing assigns a lineage but never saves it.
func WithSavedLineage(ctx context.Context, b *bundle.Bundle) context.Context {
	if telemetry.StateLineageHash(ctx) != "" {
		return ctx
	}
	_, localPath := b.StateFilenameDirect(ctx)
	content, err := os.ReadFile(localPath)
	if err != nil {
		return ctx
	}
	var state StateDesc
	if err := json.Unmarshal(content, &state); err != nil {
		log.Debugf(ctx, "Reading the lineage of %s: %s", localPath, err)
		return ctx
	}
	return WithLineage(ctx, &state)
}

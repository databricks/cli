package aircmd

import (
	"context"

	"github.com/databricks/cli/cmd/air/internal/airio"
	"github.com/spf13/cobra"
)

const envelopeVersion = airio.EnvelopeVersion

type (
	envelope      = airio.Envelope
	jsonError     = airio.JSONError
	errorEnvelope = airio.ErrorEnvelope
	errorDetails  = airio.Details
	errorEvent    = airio.Event
)

func renderEnvelope(ctx context.Context, data any) error {
	return airio.RenderEnvelope(ctx, data)
}

func renderError(ctx context.Context, cmd *cobra.Command, code, kind string, retryable bool, err error) error {
	return airio.RenderError(ctx, cmd, code, kind, retryable, err, errorDetails{})
}

// renderErrorWithDetails is renderError for an error that names more than its message:
// the JSON error carries them in its own fields.
func renderErrorWithDetails(ctx context.Context, cmd *cobra.Command, code, kind string, retryable bool, err error, details errorDetails) error {
	return airio.RenderError(ctx, cmd, code, kind, retryable, err, details)
}

func renderErrorJSON(ctx context.Context, code, kind string, retryable bool, err error) error {
	return airio.RenderErrorJSON(ctx, code, kind, retryable, err, errorDetails{})
}

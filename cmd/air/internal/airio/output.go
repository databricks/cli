package airio

import (
	"context"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/flags"
	"github.com/spf13/cobra"
)

// EnvelopeVersion is the envelope's format-version marker. The Python `air` CLI
// hardcodes it to 1; it lets consumers detect a future incompatible change to
// the envelope shape.
const EnvelopeVersion = 1

// Envelope is the JSON shape that the AI runtime CLI prints:
//
//	{ "v": 1, "ts": "2024-01-15T14:30:45Z", "data": { ... } }
//
// It mirrors the envelope used by the original Python `air` CLI so existing
// consumers keep working after the port to Go.
type Envelope struct {
	// V is the envelope format-version marker (always 1).
	V int `json:"v"`
	// TS is the wall-clock time the response was produced, in RFC 3339 UTC.
	// It is an absolute timestamp, not an elapsed duration.
	TS string `json:"ts"`
	// Data is the command-specific payload.
	Data any `json:"data"`
}

// RenderEnvelope wraps data in the JSON envelope and prints it.
// Fields that should appear only in text output are tagged `json:"-"` on the payload struct.
func RenderEnvelope(ctx context.Context, data any) error {
	return cmdio.Render(ctx, Envelope{
		V:    EnvelopeVersion,
		TS:   time.Now().UTC().Format(time.RFC3339),
		Data: data,
	})
}

// JSONError is the error payload, matching the Python `air` CLI's shape (cli/json_output.py).
type JSONError struct {
	Code      string `json:"code"`
	Kind      string `json:"kind"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// ErrorEnvelope is what a failed command prints in JSON mode:
//
//	{ "v": 1, "ts": "...", "error": { "code": ..., "kind": ..., "message": ..., "retryable": ... } }
type ErrorEnvelope struct {
	V     int       `json:"v"`
	TS    string    `json:"ts"`
	Error JSONError `json:"error"`
}

// RenderError prints err as a JSON error envelope when output is JSON, returning
// root.ErrAlreadyPrinted so the command exits non-zero without Cobra reprinting
// it; in text mode it returns err unchanged. code/kind/retryable match the
// Python CLI's call site.
func RenderError(ctx context.Context, cmd *cobra.Command, code, kind string, retryable bool, err error) error {
	if root.OutputType(cmd) != flags.OutputJSON {
		return err
	}
	return RenderErrorJSON(ctx, code, kind, retryable, err)
}

// RenderErrorJSON prints err as a JSON error envelope and returns root.ErrAlreadyPrinted,
// for a caller that has already decided the output is JSON. The envelope is rendered in the
// format of ctx's IO, so ctx must carry an IO whose format is JSON.
func RenderErrorJSON(ctx context.Context, code, kind string, retryable bool, err error) error {
	if rerr := cmdio.Render(ctx, ErrorEnvelope{
		V:  EnvelopeVersion,
		TS: time.Now().UTC().Format(time.RFC3339),
		Error: JSONError{
			Code:      code,
			Kind:      kind,
			Message:   err.Error(),
			Retryable: retryable,
		},
	}); rerr != nil {
		return rerr
	}
	return root.ErrAlreadyPrinted
}

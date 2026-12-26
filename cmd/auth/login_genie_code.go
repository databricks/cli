package auth

import (
	"context"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/aitools/mcp"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/cli/libs/telemetry/protos"
)

// genieCodeSuggestion tracks the Genie Code CLI install card on the page the
// browser shows after a login, so that the login logs it as a hint and uploads
// the event with the profile it saved.
type genieCodeSuggestion struct {
	// shown is set on the callback server's goroutine before Challenge
	// returns, and read after it returned.
	shown bool
}

// option makes the callback server log a hint event each time the page shows the install card.
func (s *genieCodeSuggestion) option(ctx context.Context) u2m.PersistentAuthOption {
	return u2m.WithGenieCodeInstallCardShown(func() {
		s.shown = true
		telemetry.Log(ctx, protos.DatabricksCliLog{
			AitoolsHintEvent: &protos.AitoolsHintEvent{HintKind: protos.AitoolsHintKindGenieCodeCliAuthPage},
		})
	})
}

// upload makes a login that showed the install card upload its telemetry with
// profile, the profile it saved: `auth login` resolves no auth of its own, so
// the event would not upload otherwise. An upload that the AI tools question
// already set up is kept. Resolving the profile waits at most
// root.TelemetryAuthBudget. It never fails.
func (s *genieCodeSuggestion) upload(ctx context.Context, profile string) {
	if !s.shown || profile == "" || telemetry.Disabled(ctx) {
		return
	}
	if _, ok := telemetry.UploadConfig(ctx); ok {
		return
	}
	cfg, err := mcp.BoundUploadConfig(ctx, profile, env.Get(ctx, "DATABRICKS_CONFIG_FILE"), root.TelemetryAuthBudget)
	if err != nil {
		log.Debugf(ctx, "telemetry: cannot resolve profile %s to upload with: %s", profile, err)
		return
	}
	telemetry.SetUploadConfig(ctx, cfg)
}

package agents

import (
	"context"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// FeedbackNoticeText points a coding agent at the feedback command after a CLI
// failure. It is only a pointer: nothing is sent unless the agent runs the
// command, and it asks the user first. A report is sent even with telemetry off.
const FeedbackNoticeText = "To report this failure to Databricks, ask the user first, then see `databricks feedback --help`. A report includes your message and workspace, user and CLI metadata, even when telemetry is disabled."

// feedbackCommandName names `databricks feedback`, which never suggests itself.
const feedbackCommandName = "feedback"

// feedbackNoticeThrottle is the cooldown of the notice, per detected provider.
// It has its own bucket: a cache expires every file in its bucket by one ttl.
var feedbackNoticeThrottle = hintThrottle{component: "aitools-feedback-notice", ttl: 24 * time.Hour}

// ClaimFeedbackNotice reports whether the caller should print FeedbackNoticeText
// to stderr, and starts the cooldown when it does. The caller has established
// that the CLI itself failed. cmd is the active command, or nil when unknown.
// It reads no auth and makes no network call; a cache that cannot keep the
// cooldown marker skips the notice.
func ClaimFeedbackNotice(ctx context.Context, cmd *cobra.Command) bool {
	if !MayHint(ctx) || IsSelfExec(ctx) {
		return false
	}
	if cmd != nil && (isUnder(cmd, feedbackCommandName) || IsCredentialHelperCommand(cmd)) {
		return false
	}
	key := useragent.AgentProvider()

	if feedbackNoticeThrottle.seen(ctx, key) {
		return false
	}
	if !claimHintMarker(ctx, feedbackNoticeThrottle, key) {
		log.Debugf(ctx, "Could not record the feedback notice cooldown; skipping the notice")
		return false
	}
	return true
}

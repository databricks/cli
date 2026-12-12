package agents

import (
	"context"
	"sync"
	"time"

	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

// FeedbackNoticeText points a coding agent at the feedback command after a CLI
// defect. It is only a pointer: nothing is sent unless the agent runs the command.
const FeedbackNoticeText = "To report this CLI failure to Databricks, see `databricks feedback --help`. A report includes your message and workspace, user and CLI metadata."

// feedbackCommandName names `databricks feedback`, which never suggests itself.
const feedbackCommandName = "feedback"

// feedbackNoticeThrottle is the cooldown of the notice, per detected provider.
// It has its own bucket: a cache expires every file in its bucket by one ttl.
var feedbackNoticeThrottle = hintThrottle{component: "aitools-feedback-notice", ttl: 24 * time.Hour}

// feedbackNoticeMu makes the check and the claim of the cooldown one step for
// callers in this process.
var feedbackNoticeMu sync.Mutex

// ClaimFeedbackNotice reports whether the caller should print FeedbackNoticeText
// to stderr, and starts the cooldown when it does. The caller has established that the CLI itself failed (a panic or an error
// marked as a CLI invariant failure); this decides only whether the caller
// gets the notice: a supported coding agent, neither opt-out set, not a
// self-invocation, not `databricks feedback` or a credential helper (cmd is nil
// when the active command is unknown), and no notice to this provider within
// 24 hours. It needs no installed skills. It reads no auth and makes no network
// call. A cache that cannot keep the cooldown marker skips the notice.
func ClaimFeedbackNotice(ctx context.Context, cmd *cobra.Command) bool {
	if !MayHint(ctx) || IsSelfExec(ctx) {
		return false
	}
	if cmd != nil && (isUnder(cmd, feedbackCommandName) || IsCredentialHelperCommand(cmd)) {
		return false
	}
	key := useragent.AgentProvider()

	feedbackNoticeMu.Lock()
	defer feedbackNoticeMu.Unlock()
	if feedbackNoticeThrottle.seen(ctx, key) {
		return false
	}
	if !claimHintMarker(ctx, feedbackNoticeThrottle, key) {
		log.Debugf(ctx, "Could not record the feedback notice cooldown; skipping the notice")
		return false
	}
	return true
}

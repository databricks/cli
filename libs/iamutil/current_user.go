package iamutil

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// GetCurrentUser returns the current user, retrying a 500 the SDK does not retry and the
// connection errors [retry.IsTransientRead] covers, such as the server closing the connection
// during the TLS handshake ("EOF").
//
// This call runs at the start of every bundle command, so an unretried error fails the whole
// command. CurrentUser.Me is a read, so any attempt can be repeated. The Databricks SCIM API
// intermittently returns "500 TEMPORARILY_UNAVAILABLE" (a condition it otherwise serves as 503),
// and the SDK retries 503 but not 500.
func GetCurrentUser(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	start := time.Now()
	check := func(ctx context.Context, err error) bool {
		budget := meRetryBudget
		if retry.IsConnectionLost(err) {
			// The HTTP/2 health check reports a dead connection only this long after it went silent.
			budget += lostConnectionGrace
		}
		return time.Since(start) < budget && isRetriableMeError(ctx, err)
	}
	// The call uses ctx, not the context retry.With passes in, so that
	// libs/httptransport.RetryReads keeps retrying a 500 on its short schedule, including a 500
	// whose body was cut short: a one-off 500 recovers in about 1s, and a longer one gets
	// MaxRetries more rounds of those retries here, 15s apart.
	return retry.With(ctx, check, func(context.Context) (*iam.User, error) {
		return w.CurrentUser.Me(ctx, iam.MeRequest{})
	})
}

// meRetryBudget bounds how long after the first attempt started a failure is still retried, so that
// an attempt that itself took long is not repeated: the SDK retrying SCIM's "500
// REQUEST_LIMIT_EXCEEDED" for its whole RetryTimeout, or an inactivity timeout. It is checked before
// retry.With's 15s pause, so a retry can start up to 45s after the first attempt. A lost connection
// gets lostConnectionGrace more (a retry up to 90s in), because the HTTP/2 health check reports it
// only after about 45s; one found dead on that retry is not retried.
var (
	meRetryBudget       = 30 * time.Second
	lostConnectionGrace = httptransport.DeadConnectionDetection
)

func isRetriableMeError(ctx context.Context, err error) bool {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode == http.StatusInternalServerError && !apiErr.IsRetriable(ctx)
	}
	return retry.IsTransientRead(ctx, err)
}

package iamutil

import (
	"context"
	"errors"
	"net/http"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/retries"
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
	// The call uses ctx, not the context retry.With passes in, so that
	// libs/httptransport.RetryReads keeps retrying a 500 on its short schedule, including a 500
	// whose body was cut short: a one-off 500 recovers in about 1s, and a longer one gets
	// MaxRetries more rounds of those retries here, 15s apart.
	return retry.With(ctx, isRetriableMeError, func(context.Context) (*iam.User, error) {
		return w.CurrentUser.Me(ctx, iam.MeRequest{})
	})
}

func isRetriableMeError(ctx context.Context, err error) bool {
	// The SDK gives up with ErrTimedOut after retrying for its whole RetryTimeout, as it does for
	// SCIM's "500 REQUEST_LIMIT_EXCEEDED"; starting that loop again would multiply it.
	if _, ok := errors.AsType[*retries.ErrTimedOut](err); ok {
		return false
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode == http.StatusInternalServerError && !apiErr.IsRetriable(ctx)
	}
	return retry.IsTransientRead(ctx, err)
}

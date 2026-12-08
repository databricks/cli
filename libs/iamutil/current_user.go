package iamutil

import (
	"context"
	"errors"

	"github.com/databricks/cli/libs/retry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// GetCurrentUser returns the current user, retrying when the connection fails in a way neither the
// SDK nor the transport retries, such as the server closing it during the TLS handshake ("EOF").
//
// This call runs at the start of every bundle command, so an unretried error fails the whole
// command. CurrentUser.Me is a read, so any attempt can be repeated. A 500 is retried only by
// clients with libs/httptransport.RetryReads, as bundle clients have.
func GetCurrentUser(ctx context.Context, w *databricks.WorkspaceClient) (*iam.User, error) {
	// The call uses ctx, not the context retry.With passes in, so that
	// libs/httptransport.RetryReads keeps retrying a 500 on its short schedule, including a 500
	// whose body was cut short. Responses are left to it and to the SDK; retrying them here too
	// would wait 15s for a one-off 500 and repeat the SDK's whole loop for the 500s it retries itself.
	return retry.With(ctx, isTransientConnectionError, func(context.Context) (*iam.User, error) {
		return w.CurrentUser.Me(ctx, iam.MeRequest{})
	})
}

// isTransientConnectionError reports the errors [retry.IsTransientRead] covers that are not
// responses from the server.
func isTransientConnectionError(ctx context.Context, err error) bool {
	if _, ok := errors.AsType[*apierr.APIError](err); ok {
		return false
	}
	return retry.IsTransientRead(ctx, err)
}

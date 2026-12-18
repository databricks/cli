package phases

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
)

// StartIdentityMeShadow starts GET /api/2.0/identity/me in the background and
// returns a channel carrying its outcome key. The caller runs it on the
// command's context after the state lineage is attached, like every other
// background request of a deploy. The call runs under its own five-second
// context and the goroutine sends exactly one key, whatever the answer, so a
// plain receive cannot block past that context.
func StartIdentityMeShadow(ctx context.Context, w *databricks.WorkspaceClient) <-chan string {
	if telemetry.Disabled(ctx) || ctx.Err() != nil {
		return nil
	}

	callCtx, cancel := context.WithDeadline(ctx, time.Now().Add(identityMeTimeout))
	outcome := make(chan string, 1)
	go func() {
		defer cancel()
		outcome <- identityMeOutcome(callCtx, w)
	}()
	return outcome
}

// identityMeTimeout bounds the shadow call from when it starts. It is a
// variable so tests can shorten it.
var identityMeTimeout = 5 * time.Second

// identityMeOutcome returns one key for the first response:
//   - identity_me.ok
//   - identity_me.status_<code>
//   - identity_me.timeout
//   - identity_me.error
func identityMeOutcome(callCtx context.Context, w *databricks.WorkspaceClient) string {
	client, err := newIdentityMeClient(w)
	if err == nil {
		err = client.Do(callCtx, http.MethodGet, "/api/2.0/identity/me", auth.WorkspaceIDHeaders(w.Config), nil, nil, nil)
	}
	// A canceled command never reads the outcome.
	if errors.Is(callCtx.Err(), context.Canceled) {
		return ""
	}
	// A response counts even when it arrived just before the deadline.
	if err == nil {
		return "identity_me.ok"
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return fmt.Sprintf("identity_me.status_%d", apiErr.StatusCode)
	}
	if errors.Is(callCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return "identity_me.timeout"
	}
	return "identity_me.error"
}

// newIdentityMeClient builds a client for the shadow call that sends one
// request, so the first response is the one measured.
func newIdentityMeClient(w *databricks.WorkspaceClient) (*databricksclient.DatabricksClient, error) {
	clientCfg, err := sdkconfig.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		return nil, err
	}
	httptransport.DisableRetries(&clientCfg)
	return databricksclient.NewWithClient(w.Config, httpclient.NewApiClient(clientCfg))
}

package mutator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cache"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/cli/libs/tags"
	"github.com/databricks/cli/libs/telemetry"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	databricksclient "github.com/databricks/databricks-sdk-go/client"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

type populateCurrentUser struct{}

// PopulateCurrentUser sets the `current_user` property on the workspace.
func PopulateCurrentUser() bundle.Mutator {
	return &populateCurrentUser{}
}

func (m *populateCurrentUser) Name() string {
	return "PopulateCurrentUser"
}

func (m *populateCurrentUser) Apply(ctx context.Context, b *bundle.Bundle) diag.Diagnostics {
	if b.Config.Workspace.CurrentUser != nil {
		return nil
	}
	w := b.WorkspaceClient(ctx)

	fingerprint := b.GetUserFingerprint(ctx)
	// The compute function runs only on a cache miss, so shadow stays nil on a hit.
	var shadow <-chan string
	me, err := cache.GetOrCompute(ctx, b.Cache, fingerprint, func(ctx context.Context) (*iam.User, error) {
		shadow = startIdentityMeShadow(ctx, w)
		return iamutil.GetCurrentUser(ctx, w)
	})
	if shadow != nil {
		if key := <-shadow; key != "" {
			b.Metrics.SetBoolValue(key, true)
		}
	}
	if err != nil {
		return diag.FromErr(err)
	}

	b.Config.Workspace.CurrentUser = &config.User{
		ShortName:          iamutil.GetShortUserName(me),
		DomainFriendlyName: iamutil.GetShortUserDomainFriendlyName(me),
		User:               me,
	}

	// Configure tagging object now that we know we have a valid client.
	b.Tagging = tags.ForCloud(w.Config)

	return nil
}

// startIdentityMeShadow starts GET /api/2.0/identity/me in parallel with the
// current-user read and returns a channel carrying the telemetry key for how
// it went, without using the response.
func startIdentityMeShadow(ctx context.Context, w *databricks.WorkspaceClient) <-chan string {
	outcome := make(chan string, 1)
	go func() {
		outcome <- identityMeOutcome(ctx, w)
	}()
	return outcome
}

// identityMeTimeout caps how long the shadow call may delay a command. It is
// a variable so tests can shorten it.
var identityMeTimeout = 5 * time.Second

// identityMeOutcome calls GET /api/2.0/identity/me once, on a client that
// records the first answer rather than a retried one, and returns the
// telemetry key for how the call went:
//   - "identity_me.ok": HTTP 200.
//   - "identity_me.status_<code>": any other HTTP status, e.g. "identity_me.status_404".
//   - "identity_me.timeout": nothing came back within identityMeTimeout.
//   - "identity_me.error": a transport or other non-HTTP failure.
//
// It returns "" when there is nothing to record: telemetry is disabled, or the
// caller's context was canceled.
func identityMeOutcome(ctx context.Context, w *databricks.WorkspaceClient) string {
	// With telemetry off the outcome would never be sent, so skip the call.
	if telemetry.Disabled(ctx) || ctx.Err() != nil {
		return ""
	}

	callCtx, cancel := context.WithTimeout(ctx, identityMeTimeout)
	defer cancel()

	client, err := newIdentityMeClient(w)
	if err == nil {
		err = client.Do(callCtx, http.MethodGet, "/api/2.0/identity/me", auth.WorkspaceIDHeaders(w.Config), nil, nil, nil)
	}
	if ctx.Err() != nil {
		// The command itself was canceled; there is nothing to report.
		return ""
	}
	if err == nil {
		return "identity_me.ok"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "identity_me.timeout"
	}
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return fmt.Sprintf("identity_me.status_%d", apiErr.StatusCode)
	}
	return "identity_me.error"
}

// newIdentityMeClient builds a client for the shadow call that sends one
// request: the bundle's transport repeats a 500, 502 or 504 read, and the SDK
// repeats connection errors, so both are switched off on the copied config.
func newIdentityMeClient(w *databricks.WorkspaceClient) (*databricksclient.DatabricksClient, error) {
	clientCfg, err := sdkconfig.HTTPClientConfigFromConfig(w.Config)
	if err != nil {
		return nil, err
	}
	clientCfg.ErrorRetriable = func(context.Context, error) bool { return false }
	clientCfg.TransientErrors = nil
	clientCfg.RetryTimeout = time.Nanosecond
	clientCfg.Transport = httptransport.WithoutReadRetries(clientCfg.Transport)
	return databricksclient.NewWithClient(w.Config, httpclient.NewApiClient(clientCfg))
}

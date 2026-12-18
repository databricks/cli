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
	// Only deploy measures the call, and only when it reads the current user
	// itself: a cache hit never runs compute, and measurement-only cache mode
	// always does.
	var shadow <-chan string
	var deadline time.Time
	var cancelShadow context.CancelFunc
	me, err := cache.GetOrCompute(ctx, b.Cache, fingerprint, func(ctx context.Context) (*iam.User, error) {
		if b.MeasureIdentityMe {
			shadow, deadline, cancelShadow = startIdentityMeShadow(ctx, w)
		}
		return iamutil.GetCurrentUser(ctx, w)
	})
	if err != nil {
		if cancelShadow != nil {
			cancelShadow()
		}
		return diag.FromErr(err)
	}
	if shadow != nil {
		b.IdentityMeOutcome = shadow
		b.IdentityMeDeadline = deadline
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
// current-user read and returns its result without waiting for it.
func startIdentityMeShadow(ctx context.Context, w *databricks.WorkspaceClient) (<-chan string, time.Time, context.CancelFunc) {
	if telemetry.Disabled(ctx) || ctx.Err() != nil {
		return nil, time.Time{}, nil
	}

	deadline := time.Now().Add(identityMeTimeout)
	callCtx, cancel := context.WithDeadline(ctx, deadline)
	outcome := make(chan string, 1)
	go func() {
		defer cancel()
		outcome <- identityMeOutcome(ctx, callCtx, w)
	}()
	return outcome, deadline, cancel
}

// identityMeTimeout bounds the shadow call from when it starts. It is a
// variable so tests can shorten it.
var identityMeTimeout = 5 * time.Second

// identityMeOutcome returns one key for the first response:
//   - identity_me.ok
//   - identity_me.status_<code>
//   - identity_me.timeout
//   - identity_me.error
func identityMeOutcome(ctx, callCtx context.Context, w *databricks.WorkspaceClient) string {
	if telemetry.Disabled(ctx) || ctx.Err() != nil {
		return ""
	}

	client, err := newIdentityMeClient(w)
	if err == nil {
		err = client.Do(callCtx, http.MethodGet, "/api/2.0/identity/me", auth.WorkspaceIDHeaders(w.Config), nil, nil, nil)
	}
	if ctx.Err() != nil {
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

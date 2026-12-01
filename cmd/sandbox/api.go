package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/databricks/cli/libs/databrickscfg/profile"
	lifecycle "github.com/databricks/cli/libs/sandbox"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/client"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/httpclient"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
)

func sandboxName(id string) (string, error) {
	if err := validateSandboxID(id); err != nil {
		return "", err
	}
	return "sandboxes/" + url.PathEscape(id), nil
}

// max503Attempts caps attempts when the server keeps answering 503; the
// SDK's default budget would otherwise retry for up to 5 minutes.
const max503Attempts = 3

type (
	attempt503CounterKey struct{}
	createRetriedKey     struct{}
)

// arm503Budget attaches the request's 503 attempt counter; retries of one
// request run sequentially, so a plain *int suffices.
func arm503Budget(ctx context.Context) context.Context {
	return context.WithValue(ctx, attempt503CounterKey{}, new(int))
}

// allow503Retry consumes one unit of the request's 503 budget. Unarmed
// contexts get no retries.
func allow503Retry(ctx context.Context) bool {
	n, ok := ctx.Value(attempt503CounterKey{}).(*int)
	if !ok {
		return false
	}
	*n++
	return *n < max503Attempts
}

// sandboxDocsURL points users at the Sandbox documentation, including its
// region availability. The cloud-neutral path redirects to the reader's
// cloud-specific docs page.
const sandboxDocsURL = "https://docs.databricks.com/compute/serverless/sandbox"

// translateError replaces a 503 with a user-facing message; the gateway
// body adds nothing, so it is dropped rather than wrapped.
func translateError(err error) error {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.StatusCode == http.StatusServiceUnavailable {
		return fmt.Errorf("the Databricks Sandbox feature is not available in your region. See %s", sandboxDocsURL)
	}
	return err
}

// orgIDHeader scopes the credential to a workspace on multi-workspace
// gateways. Without it, requests fail with "Credential was not sent or was
// of an unsupported type for this API."
const orgIDHeader = "X-Databricks-Org-Id"

// Keep the CLI's established byte limit for display labels so name
// validation and its error messages remain stable across API versions.
const maxNameBytes = 256

// validateName rejects names that exceed the wire limit (counted in bytes).
func validateName(name string) error {
	if n := len(name); n > maxNameBytes {
		return fmt.Errorf("--name is %d bytes; limit is %d (emoji and most non-ASCII characters count as 2-4 bytes each)", n, maxNameBytes)
	}
	return nil
}

// sandboxAPI wraps the SDK ApiClient with workspace-id-aware request headers.
type sandboxAPI struct {
	c         *client.DatabricksClient
	sandboxes sdk.SandboxInterface
}

// formatDurationSecs prints `secs` as a compact duration (e.g. `90s`,
// `15m`, `2h`, `1h30m`). Falls back to seconds if it's not a clean
// minute/hour multiple.
func formatDurationSecs(secs int64) string {
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	if secs%3600 == 0 {
		return fmt.Sprintf("%dh", secs/3600)
	}
	if secs >= 3600 {
		return fmt.Sprintf("%dh%dm", secs/3600, (secs%3600)/60)
	}
	if secs%60 == 0 {
		return fmt.Sprintf("%dm", secs/60)
	}
	return fmt.Sprintf("%ds", secs)
}

const listPageSize = 100

// Keep the established CLI inactivity policy; the public API otherwise
// defaults to no auto-stop. Persistence stays omitted for server defaults.
const defaultAutoStopSecs = 600

// newSandboxAPI returns a sandboxAPI bound to the workspace client's config.
func newSandboxAPI(w *databricks.WorkspaceClient) (*sandboxAPI, error) {
	cfg := w.Config
	if cfg.WorkspaceID == profile.WorkspaceIDNone {
		return nil, errors.New("sandbox commands require a workspace; select a workspace-scoped profile with --profile")
	}
	clientCfg, err := config.HTTPClientConfigFromConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox API client: %w", err)
	}
	defaultRetriable := clientCfg.ErrorRetriable
	clientCfg.ErrorRetriable = func(ctx context.Context, err error) bool {
		retry := false
		if apiErr, ok := errors.AsType[*apierr.APIError](err); ok && apiErr.StatusCode == http.StatusServiceUnavailable {
			retry = allow503Retry(ctx)
		} else {
			retry = defaultRetriable(ctx, err)
		}
		if retried, ok := ctx.Value(createRetriedKey{}).(*bool); ok && retry {
			*retried = true
		}
		return retry
	}

	c, err := client.NewWithClient(cfg, httpclient.NewApiClient(clientCfg))
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox API client: %w", err)
	}
	return &sandboxAPI{c: c, sandboxes: sdk.NewSandbox(c)}, nil
}

// headers attaches the workspace routing identifier so multi-workspace
// gateways (e.g. SPOG hosts) can scope the credential. The
// profile.WorkspaceIDNone sentinel ("none") is treated as unset so the
// literal string never goes on the wire.
func (a *sandboxAPI) headers() map[string]string {
	wsID := a.c.Config.WorkspaceID
	if wsID == "" || wsID == profile.WorkspaceIDNone {
		return nil
	}
	return map[string]string{orgIDHeader: wsID}
}

func (a *sandboxAPI) create(ctx context.Context, name string) (*sdk.Sandbox, error) {
	id := generateSandboxID()
	retried := false
	ctx = context.WithValue(ctx, createRetriedKey{}, &retried)
	sb, err := a.sandboxes.CreateSandbox(arm503Budget(ctx), sdk.CreateSandboxRequest{
		SandboxId: id,
		Sandbox: sdk.Sandbox{
			DisplayName: name,
			Spec:        &sdk.SandboxSpec{Compute: &sdk.ComputeSpec{InactivityTimeout: duration.New(defaultAutoStopSecs * time.Second)}},
		},
	})
	if err != nil {
		if retried {
			return &sdk.Sandbox{Name: "sandboxes/" + id}, fmt.Errorf("creation of sandbox %s may have succeeded; inspect it with `databricks sandbox status %s` before creating another: %w", id, id, translateError(err))
		}
		return nil, fmt.Errorf("sandbox %s: %w", id, translateError(err))
	}

	return sb, nil
}

func (a *sandboxAPI) list(ctx context.Context) ([]sdk.Sandbox, error) {
	// Keep an empty JSON listing as [] instead of null.
	all := make([]sdk.Sandbox, 0, listPageSize)
	iterator := a.sandboxes.ListSandboxes(ctx, sdk.ListSandboxesRequest{PageSize: listPageSize})
	for iterator.HasNext(arm503Budget(ctx)) {
		sb, err := iterator.Next(ctx)
		if err != nil {
			return nil, translateError(err)
		}
		all = append(all, sb)
	}
	return all, nil
}

func (a *sandboxAPI) get(ctx context.Context, id string) (*sdk.Sandbox, error) {
	name, err := sandboxName(id)
	if err != nil {
		return nil, err
	}
	sb, err := a.sandboxes.GetSandbox(arm503Budget(ctx), sdk.GetSandboxRequest{Name: name})
	if err != nil {
		return nil, translateError(err)
	}
	return sb, nil
}

func (a *sandboxAPI) update(ctx context.Context, id string, name *string, idleTimeoutSecs *int64, noAutostop *bool) (*sdk.Sandbox, error) {
	resourceName, err := sandboxName(id)
	if err != nil {
		return nil, err
	}
	req := sdk.UpdateSandboxRequest{Name: resourceName}
	if name != nil {
		req.Sandbox.DisplayName = *name
		req.Sandbox.ForceSendFields = []string{"DisplayName"}
		req.UpdateMask.Paths = append(req.UpdateMask.Paths, "display_name")
	}
	if idleTimeoutSecs != nil || noAutostop != nil {
		// Preserve the existing reset to 10m when only --no-autostop=false is set.
		secs := int64(defaultAutoStopSecs)
		if idleTimeoutSecs != nil {
			secs = *idleTimeoutSecs
		}
		if noAutostop != nil && *noAutostop {
			secs = 0
		}
		req.Sandbox.Spec = &sdk.SandboxSpec{Compute: &sdk.ComputeSpec{InactivityTimeout: duration.New(time.Duration(secs) * time.Second)}}
		req.UpdateMask.Paths = append(req.UpdateMask.Paths, "spec.compute.inactivity_timeout")
	}
	sb, err := a.sandboxes.UpdateSandbox(arm503Budget(ctx), req)
	if err != nil {
		return nil, translateError(err)
	}
	return sb, nil
}

func (a *sandboxAPI) delete(ctx context.Context, id string) error {
	name, err := sandboxName(id)
	if err != nil {
		return err
	}
	return translateError(a.sandboxes.DeleteSandbox(arm503Budget(ctx), sdk.DeleteSandboxRequest{Name: name}))
}

func (a *sandboxAPI) stop(ctx context.Context, id string) (*sdk.Sandbox, error) {
	name, err := sandboxName(id)
	if err != nil {
		return nil, err
	}
	sb, err := a.sandboxes.StopSandbox(arm503Budget(ctx), sdk.StopSandboxRequest{Name: name})
	if err != nil {
		return nil, translateError(err)
	}
	return sb, nil
}

func (a *sandboxAPI) GetSandbox(ctx context.Context, req sdk.GetSandboxRequest) (*sdk.Sandbox, error) {
	sb, err := a.sandboxes.GetSandbox(arm503Budget(ctx), req)
	return sb, translateError(err)
}

func (a *sandboxAPI) StartSandbox(ctx context.Context, req sdk.StartSandboxRequest) (*sdk.Sandbox, error) {
	sb, err := a.sandboxes.StartSandbox(arm503Budget(ctx), req)
	return sb, translateError(err)
}

func (a *sandboxAPI) waitForRunning(ctx context.Context, id string, initial *sdk.Sandbox, start bool, progress func(*sdk.Sandbox)) (*sdk.Sandbox, error) {
	name, err := sandboxName(id)
	if err != nil {
		return nil, err
	}
	return lifecycle.WaitForRunning(ctx, a, name, lifecycle.WaitOptions{Initial: initial, StartIfStopped: start, OnProgress: progress})
}

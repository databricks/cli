package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/sandboxlifecycle"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/common/types/duration"
	sdk "github.com/databricks/databricks-sdk-go/service/sandbox"
)

func sandboxName(id string) (string, error) {
	if err := validateSandboxID(id); err != nil {
		return "", err
	}
	return "sandboxes/" + url.PathEscape(id), nil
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

// sandboxAPI keeps CLI policy on the caller's SDK client.
type sandboxAPI struct{ w *databricks.WorkspaceClient }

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
// defaults to no auto-stop.
const defaultAutoStopSecs = 600

// newSandboxAPI returns a sandboxAPI bound to the workspace client's config.
func newSandboxAPI(ctx context.Context, w *databricks.WorkspaceClient) (*sandboxAPI, error) {
	// MustWorkspaceClient strips profile.WorkspaceIDNone before returning w so
	// classic SDK calls never send it on the wire, and records it via
	// cmdctx.SetWorkspaceIDNone; check both so direct SDK clients and CLI
	// commands reject the explicit no-workspace sentinel alike.
	if w.Config.WorkspaceID == profile.WorkspaceIDNone || cmdctx.IsWorkspaceIDNone(ctx) {
		return nil, errors.New("sandbox commands require a workspace; select a workspace-scoped profile with --profile")
	}
	return &sandboxAPI{w: w}, nil
}

// headers attaches the workspace routing identifier so multi-workspace
// gateways (e.g. SPOG hosts) can scope the credential. The
// profile.WorkspaceIDNone sentinel ("none") is treated as unset so the
// literal string never goes on the wire.
func (a *sandboxAPI) headers() map[string]string {
	wsID := a.w.Config.WorkspaceID
	if wsID == "" || wsID == profile.WorkspaceIDNone {
		return nil
	}
	return map[string]string{orgIDHeader: wsID}
}

// Only send persistence when the flag is provided.
func (a *sandboxAPI) create(ctx context.Context, name string, compute sdk.ComputeSpec, persistenceEnabled *bool) (*sdk.Sandbox, error) {
	compute.InactivityTimeout = duration.New(defaultAutoStopSecs * time.Second)
	spec := &sdk.SandboxSpec{Compute: &compute}
	if persistenceEnabled != nil {
		spec.Storage = &sdk.StorageSpec{
			PersistenceEnabled: *persistenceEnabled,
			ForceSendFields:    []string{"PersistenceEnabled"},
		}
	}
	id := generateSandboxID()
	sb, err := a.w.Sandbox.CreateSandbox(ctx, sdk.CreateSandboxRequest{
		SandboxId: id,
		Sandbox: sdk.Sandbox{
			DisplayName: name,
			Spec:        spec,
		},
	})
	if err != nil {
		if apiErr, ok := errors.AsType[*apierr.APIError](err); !ok || apiErr.StatusCode >= 500 || apiErr.StatusCode == http.StatusConflict {
			return &sdk.Sandbox{Name: "sandboxes/" + id}, fmt.Errorf("creation of sandbox %s may have succeeded; inspect it with `databricks sandbox status %s` before creating another: %w", id, id, translateError(err))
		}
		return nil, fmt.Errorf("sandbox %s: %w", id, translateError(err))
	}

	return sb, nil
}

func (a *sandboxAPI) list(ctx context.Context) ([]sdk.Sandbox, error) {
	// Keep an empty JSON listing as [] instead of null.
	all := make([]sdk.Sandbox, 0, listPageSize)
	iterator := a.w.Sandbox.ListSandboxes(ctx, sdk.ListSandboxesRequest{PageSize: listPageSize})
	for iterator.HasNext(ctx) {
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
	sb, err := a.w.Sandbox.GetSandbox(ctx, sdk.GetSandboxRequest{Name: name})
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
	sb, err := a.w.Sandbox.UpdateSandbox(ctx, req)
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
	return translateError(a.w.Sandbox.DeleteSandbox(ctx, sdk.DeleteSandboxRequest{Name: name}))
}

func (a *sandboxAPI) stop(ctx context.Context, id string) (*sdk.Sandbox, error) {
	name, err := sandboxName(id)
	if err != nil {
		return nil, err
	}
	sb, err := a.w.Sandbox.StopSandbox(ctx, sdk.StopSandboxRequest{Name: name})
	if err != nil {
		return nil, translateError(err)
	}
	return sb, nil
}

func (a *sandboxAPI) waitForRunning(ctx context.Context, id string, initial *sdk.Sandbox, start bool, progress func(*sdk.Sandbox)) (*sdk.Sandbox, error) {
	name, err := sandboxName(id)
	if err != nil {
		return nil, err
	}
	sb, err := sandboxlifecycle.WaitForRunning(ctx, a.w.Sandbox, name, sandboxlifecycle.WaitOptions{Initial: initial, StartIfStopped: start, OnProgress: progress})
	return sb, translateError(err)
}

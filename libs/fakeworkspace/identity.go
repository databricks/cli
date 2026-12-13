package fakeworkspace

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/config"
)

// ResolveIdentity works out which workspace cfg targets, the way a command does outside
// fake workspace mode, without using the network. cfg carries what the command line, the
// bundle and the environment say, and its loaders decide how a profile is found. Only the
// identity leaves this function: a credential the resolution reads is dropped.
//
// Resolving runs only the loaders (environment, .databrickscfg) and the SDK's attribute
// checks. Credentials are obtained when a request is authenticated, which never happens
// here, so no token is refreshed and no helper such as the Azure CLI is started. The two
// settings below cover what resolving would otherwise send: the host metadata lookup, and
// any request on the client the SDK prepares for token refresh.
func ResolveIdentity(ctx context.Context, cfg *config.Config) (Identity, error) {
	// A CLI started by a command in fake workspace mode uses the fake that command uses.
	if host := InheritedHost(ctx); host != "" {
		normalized, err := NormalizeHost(host)
		if err != nil {
			return Identity{}, fmt.Errorf("%s: %w", HostEnvVar, err)
		}
		return Identity{
			Host:             normalized,
			WorkspaceID:      env.Get(ctx, "DATABRICKS_WORKSPACE_ID"),
			ServicePrincipal: env.Get(ctx, PrincipalEnvVar),
		}, nil
	}

	cfg.HostMetadataResolver = func(context.Context, string) (*config.HostMetadata, error) {
		return nil, nil
	}
	cfg.HTTPTransport = refusingTransport{}

	err := cfg.EnsureResolved()
	servicePrincipal := servicePrincipalOf(cfg)
	// The caller may keep cfg to check the profile it selected; it must not keep a secret.
	dropSecrets(cfg)
	if err != nil {
		return Identity{}, err
	}

	// Outside fake workspace mode the host comes from the Azure Resource Manager, which
	// cannot be asked here. Standing in for the default host instead would be a guess.
	if cfg.Host == "" && cfg.AzureResourceID != "" {
		return Identity{}, errors.New("fake workspace mode cannot find the host of an Azure workspace from azure_workspace_resource_id: set workspace.host")
	}

	return Identity{
		Host:             cfg.Host,
		WorkspaceID:      cfg.WorkspaceID,
		AccountID:        cfg.AccountID,
		ServicePrincipal: servicePrincipal,
	}, nil
}

// InheritedHost returns the host that a command in fake workspace mode passed to this process
// through HostEnvVar, or "" if there is none or the mode is off. ResolveIdentity then uses it
// without resolving anything, so there is no selected profile to check either.
func InheritedHost(ctx context.Context) string {
	if !GetMode(ctx).Enabled {
		return ""
	}
	return env.Get(ctx, HostEnvVar)
}

// dropSecrets clears every attribute the SDK marks as sensitive.
func dropSecrets(cfg *config.Config) {
	for i := range config.ConfigAttributes {
		attr := &config.ConfigAttributes[i]
		if attr.Sensitive && attr.Kind == reflect.String {
			_ = attr.Set(cfg, "")
		}
	}
}

// refusingTransport fails every request, so that resolving a configuration cannot reach the
// network.
type refusingTransport struct{}

func (refusingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("fake workspace mode: refusing %s %s while resolving the workspace", req.Method, req.URL.Host)
}

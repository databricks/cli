// Package sdkgo builds clients of the modular Go SDK (github.com/databricks/sdk-go) from the
// CLI's resolved classic SDK config, and selects which of the two SDKs serves a command.
package sdkgo

import (
	"context"
	"log/slog"

	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/sdk-go/options/client"
)

// ConfigOptions returns the options that point an sdk-go client at the host, workspace and
// account of cfg and authenticate it with cfg's resolved credentials. sdk-go reads neither a
// profile nor the environment, which the CLI already resolved into cfg. cfg is passed by
// pointer because config.Config embeds a sync.Mutex and must not be copied.
func ConfigOptions(cfg *config.Config) []client.Option {
	opts := []client.Option{
		client.WithHost(cfg.Host),
		client.WithCredentials(configCredentials{cfg: cfg}),
		client.WithoutConfigFile(),
		client.WithoutEnv(),
	}
	// The workspace routing header is needed on unified ("SPOG") hosts; the CLI's
	// "none" sentinel means "no workspace ID", so it is not forwarded.
	if id := cfg.WorkspaceID; id != "" && id != profile.WorkspaceIDNone {
		opts = append(opts, client.WithWorkspaceID(id))
	}
	if cfg.AccountID != "" {
		opts = append(opts, client.WithAccountID(cfg.AccountID))
	}
	return opts
}

// Options returns ConfigOptions plus an HTTP client that sends every request through a classic
// SDK API client built from cfg, so that each request gets the classic path's retries,
// per-request timeout, rate limit, User-Agent and --debug logs. Clients built from the same
// options share one rate limit, as the services of one classic WorkspaceClient do.
func Options(cfg *config.Config) ([]client.Option, error) {
	httpClient, err := newHTTPClient(cfg)
	if err != nil {
		return nil, err
	}
	return append(ConfigOptions(cfg),
		client.WithHTTPClient(httpClient),
		// The classic client bounds each attempt and the retry window but not a whole call, so
		// sdk-go's call timeout, which would cut a retry window longer than it, is turned off.
		client.WithTimeout(0),
		// The classic client logs every request, so sdk-go must not log them again.
		client.WithLogger(slog.New(slog.DiscardHandler)),
	), nil
}

// NewClient returns the client that newClient, the constructor of an sdk-go module
// such as clusterpolicies.NewClient, builds with Options(cfg).
func NewClient[C any](
	ctx context.Context,
	cfg *config.Config,
	newClient func(context.Context, ...client.Option) (C, error),
) (C, error) {
	opts, err := Options(cfg)
	if err != nil {
		var zero C
		return zero, err
	}
	return newClient(ctx, opts...)
}

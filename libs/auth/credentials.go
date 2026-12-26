package auth

import (
	"context"
	"errors"
	"slices"

	"github.com/databricks/cli/libs/log"
	"golang.org/x/oauth2"

	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/credentials"
	"github.com/databricks/databricks-sdk-go/config/experimental/auth"
	"github.com/databricks/databricks-sdk-go/config/experimental/auth/authconv"
)

// The credentials chain used by the CLI. It is a custom implementation
// that differs from the SDK's default credentials chain. This guarantees
// that the CLI remain stable despite the evolution of the SDK while
// allowing the customization of some strategies such as "databricks-cli"
// which has a different behavior than the SDK.
//
// Modifying this order could break authentication for users whose
// environments are compatible with multiple strategies and who rely
// on the current priority for tie-breaking.
var credentialChain = []config.CredentialsStrategy{
	config.PatCredentials{},
	config.BasicCredentials{},
	config.M2mCredentials{},
	CLICredentials{}, // custom
	config.MetadataServiceCredentials{},
	// OIDC Strategies.
	config.GitHubOIDCCredentials{},
	config.AzureDevOpsOIDCCredentials{},
	config.EnvOIDCCredentials{},
	config.FileOIDCCredentials{},
	// Azure strategies.
	config.AzureGithubOIDCCredentials{},
	config.AzureMsiCredentials{},
	config.AzureClientSecretCredentials{},
	config.AzureCliCredentials{},
	// Google strategies.
	config.GoogleCredentials{},
	config.GoogleDefaultCredentials{},
}

func init() {
	// Sets the credentials chain for the CLI.
	config.DefaultCredentialStrategyProvider = func() config.CredentialsStrategy {
		return &defaultCredentials{chain: config.NewCredentialsChain(credentialChain...)}
	}
}

// CredentialsWithoutRefresh returns the CLI credentials chain with a
// databricks-cli strategy that uses the cached OAuth token only while it is
// valid and never refreshes it (see [u2m.WithoutRefresh]). For best-effort
// auth that the command may abandon at exit, such as telemetry's.
//
// With auth_type set to databricks-cli, an expired token fails auth. Without
// an auth_type, the chain skips a strategy whose dry run fails, so an expired
// token moves on to the strategies after databricks-cli (metadata service,
// OIDC, Azure, Google), and the first one that succeeds is used; e.g. `az`
// logged in on an Azure host. The default chain would have refreshed the
// token and stopped at databricks-cli.
func CredentialsWithoutRefresh() config.CredentialsStrategy {
	return &defaultCredentials{chain: config.NewCredentialsChain(credentialChainWithoutRefresh()...)}
}

// credentialChainWithoutRefresh is credentialChain with its databricks-cli
// strategy set to never refresh.
func credentialChainWithoutRefresh() []config.CredentialsStrategy {
	chain := slices.Clone(credentialChain)
	for i, s := range chain {
		if _, ok := s.(CLICredentials); ok {
			chain[i] = CLICredentials{noRefresh: true}
		}
	}
	return chain
}

// defaultCredentials wraps the CLI credential chain and provides "default"
// as the fallback name, matching the SDK's DefaultCredentials behavior.
type defaultCredentials struct {
	chain config.CredentialsStrategy
}

func (d *defaultCredentials) Name() string {
	if name := d.chain.Name(); name != "" {
		return name
	}
	return "default"
}

func (d *defaultCredentials) Configure(ctx context.Context, cfg *config.Config) (credentials.CredentialsProvider, error) {
	return d.chain.Configure(ctx, cfg)
}

// CLICredentials is a credentials strategy that reads OAuth tokens directly
// from the local token store. It replaces the SDK's default "databricks-cli"
// strategy, which shells out to `databricks auth token` as a subprocess.
type CLICredentials struct {
	// persistentAuth is a function to override the default implementation
	// of the persistent auth client. It exists for testing purposes only.
	persistentAuthFn func(ctx context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error)

	// noRefresh uses the cached token only while it is valid; see
	// [CredentialsWithoutRefresh].
	noRefresh bool
}

// Name implements [config.CredentialsStrategy].
func (c CLICredentials) Name() string {
	return "databricks-cli"
}

var errNoHost = errors.New("no host provided")

// Configure implements [config.CredentialsStrategy].
//
// IMPORTANT: This credentials strategy ignores the scopes specified in the
// config and purely relies on the scopes from the loaded CLI token. This can
// lead to mismatches if the token was obtained with different scopes than the
// ones configured in the current profile. This is a temporary limitation that
// will be addressed in a future release by adding support for dynamic token
// downscoping.
func (c CLICredentials) Configure(ctx context.Context, cfg *config.Config) (credentials.CredentialsProvider, error) {
	if cfg.Host == "" {
		return nil, errNoHost
	}
	oauthArg, err := authArgumentsFromConfig(cfg).ToOAuthArgument()
	if err != nil {
		return nil, err
	}
	// Without WithTokenStore, u2m.NewPersistentAuth falls back to an in-memory
	// store. Every workspace client built through this strategy would then miss
	// the token persisted by login and fail with "cache: token not found".
	//
	// The storage mode is read from [__settings__] in the file the profile was
	// loaded from. ResolveStore would otherwise read DATABRICKS_CONFIG_FILE,
	// which can name a different file. An empty cfg.ConfigFile keeps that
	// lookup unchanged.
	storeCtx := ctx
	if cfg.ConfigFile != "" {
		storeCtx = env.Set(ctx, "DATABRICKS_CONFIG_FILE", cfg.ConfigFile)
	}
	tokenStore, mode, err := storage.ResolveStore(storeCtx, "")
	if err != nil {
		return nil, err
	}
	opts := []u2m.PersistentAuthOption{
		u2m.WithOAuthArgument(oauthArg),
		u2m.WithTokenStore(storage.OAuthTokenStore(ctx, tokenStore, mode)),
	}
	// The endpoint discovery and the token refresh use HTTP clients of their
	// own. Send them with the transport the config's owner set, as the
	// workspace's requests are, so that a transport that reports more about a
	// failure (e.g. a proxy's CONNECT status) does so for these too. Without
	// one, they keep the SDK's default transport. They skip the CLI's read
	// retries and DELETE rewrite, which are for the workspace's API requests.
	if t := httptransport.Unwrap(httptransport.ConfiguredTransport(cfg.HTTPTransport)); t != nil {
		opts = append(opts, u2m.WithHTTPTransport(t))
	}
	if cfg.AuthType == c.Name() && cfg.ClientID != "" {
		opts = append(opts, u2m.WithClientID(cfg.ClientID))
	}
	if c.noRefresh {
		opts = append(opts, u2m.WithoutRefresh())
	}
	ts, err := c.persistentAuth(ctx, opts...)
	if err != nil {
		return nil, err
	}
	// Without an auth_type the default chain reports this strategy's error at
	// debug level only; with one, the error itself reaches the user.
	if cfg.AuthType == "" {
		ts = hostMismatchWarning{ts}
	}
	cp := credentials.NewOAuthCredentialsProviderFromTokenSource(
		auth.NewCachedTokenSource(ts, auth.WithAsyncRefresh(!cfg.DisableOAuthRefreshToken)),
	)
	return cp, nil
}

// hostMismatchWarning warns when the store holds a token for another host, for
// a profile without an auth_type: the default chain reports a strategy's error
// at debug level only, and a token that must not be sent to this host is a
// reason the user has to see.
type hostMismatchWarning struct {
	auth.TokenSource
}

func (w hostMismatchWarning) Token(ctx context.Context) (*oauth2.Token, error) {
	t, err := w.TokenSource.Token(ctx)
	if mismatch, ok := errors.AsType[*u2m.TokenHostMismatchError](err); ok {
		log.Warnf(ctx, "%s", mismatch.Error())
	}
	return t, err
}

// persistentAuth returns a token source. It is a convenience function that
// overrides the default implementation of the persistent auth client if
// an alternative implementation is provided for testing. The caller is
// responsible for supplying the token store via u2m.WithTokenStore; Configure
// does this via storage.ResolveStore so login, refresh, and all workspace
// clients share the same backend.
func (c CLICredentials) persistentAuth(ctx context.Context, opts ...u2m.PersistentAuthOption) (auth.TokenSource, error) {
	if c.persistentAuthFn != nil {
		return c.persistentAuthFn(ctx, opts...)
	}
	ts, err := u2m.NewPersistentAuth(ctx, opts...)
	if err != nil {
		return nil, err
	}
	return authconv.AuthTokenSource(ts), nil
}

// authArgumentsFromConfig converts an SDK config to AuthArguments.
// DiscoveryURL is the primary (and only) unified-host signal; it is populated
// by EnsureResolved() from .well-known/databricks-config before this runs.
func authArgumentsFromConfig(cfg *config.Config) AuthArguments {
	return AuthArguments{
		Host:         cfg.Host,
		AccountID:    cfg.AccountID,
		WorkspaceID:  cfg.WorkspaceID,
		Profile:      cfg.Profile,
		DiscoveryURL: cfg.DiscoveryURL,
	}
}

package root

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	envlib "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/liteswap"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
)

// errNotWorkspaceClient is a CLI-internal sentinel error. It signals that the
// configured host is an account host, not a workspace host.
//
// workspaceClientOrPrompt synthesizes this error (line ~214) when it detects a
// wrong host type via cfg.HostType(). MustAnyClient checks for it to decide
// whether to fall through and try an account client instead.
//
// The SDK exported this as databricks.ErrNotWorkspaceClient until v0.126.0. The
// SDK stopped *returning* it in v0.125.0 (host-type validation moved to host
// metadata resolution), but the CLI was already synthesizing it locally. The
// SDK removed the variable entirely in v0.127.0, so we now own it here.
var errNotWorkspaceClient = errors.New("invalid Databricks Workspace configuration - host is not a workspace host")

type ErrNoWorkspaceProfiles struct {
	path string
}

func (e ErrNoWorkspaceProfiles) Error() string {
	return e.path + " does not contain workspace profiles; please create one by running 'databricks auth login'"
}

type ErrNoAccountProfiles struct {
	path string
}

func (e ErrNoAccountProfiles) Error() string {
	return e.path + " does not contain account profiles"
}

func initProfileFlag(cmd *cobra.Command) {
	cmd.PersistentFlags().StringP("profile", "p", "", "~/.databrickscfg profile")
	cmd.RegisterFlagCompletionFunc("profile", profile.ProfileCompletion)
}

// isPATOnSPOGWithoutWorkspaceID reports whether the resolved config is a PAT
// profile pointing at a SPOG host with no workspace_id set. The SDK strips the
// routing identifier from the request, which lands on the account-plane where
// PATs aren't accepted. The legacy "none" sentinel (profile.WorkspaceIDNone) is
// treated as empty here, matching the convention used elsewhere in the repo
// (e.g. libs/databrickscfg/profile/profiler.go).
func isPATOnSPOGWithoutWorkspaceID(cfg *config.Config) bool {
	return cfg.AuthType == auth.AuthTypePat &&
		(cfg.WorkspaceID == "" || cfg.WorkspaceID == profile.WorkspaceIDNone) &&
		auth.HasUnifiedHostSignal(cfg.DiscoveryURL)
}

// patSPOGNoWorkspaceIDError describes the configuration gap and how to fix it.
func patSPOGNoWorkspaceIDError(profileName string) error {
	if profileName == "" {
		return errors.New("personal access token (PAT) auth on this host requires a workspace_id; PATs are workspace-scoped, but no workspace_id is set. Add workspace_id = <id> (or set DATABRICKS_WORKSPACE_ID) to the profile associated with this PAT token")
	}
	return fmt.Errorf("profile %q uses PAT auth on a SPOG host but is missing workspace_id; PATs are workspace-scoped, so the request can't be routed. Edit the profile to add workspace_id = <id> matching the workspace the token was minted in", profileName)
}

// ErrAccountOnlyProfile signals that the resolved profile has an account_id
// but no workspace_id, so workspace APIs can't be reached. Workspace-only
// commands surface this as an actionable error; MustAnyClient (used by `auth
// describe` and similar) recognizes the type and falls through to the account
// client so account-only profiles still describe cleanly.
type ErrAccountOnlyProfile struct {
	profileName string
	// host is the profile's canonical host name (config.CanonicalHostName);
	// IsClassicAccountHost only matches the canonical form.
	host string
}

func (e ErrAccountOnlyProfile) Error() string {
	// A classic account console host serves no workspace APIs at all, so the
	// generic "set workspace_id" advice below can never make workspace
	// commands work there; following it is how broken profiles get created
	// (https://github.com/databricks/cli/issues/5479).
	if auth.IsClassicAccountHost(e.host) {
		return fmt.Sprintf("profile %q points to a Databricks account console host (%s), which serves only account-level APIs; this command requires a workspace. Run `databricks auth login --host https://<workspace-url>` to create a workspace profile, or use `databricks account ...` commands with this profile", e.profileName, e.host)
	}
	return fmt.Sprintf("profile %q has no workspace_id set (account-only); this command requires a workspace. Edit the profile to set workspace_id to a real ID, or pass --profile with a workspace-scoped profile", e.profileName)
}

// accountOnlyProfileError describes why a workspace command can't run against
// a profile that has an account_id but no workspace_id.
func accountOnlyProfileError(cfg *config.Config) error {
	return ErrAccountOnlyProfile{profileName: cfg.Profile, host: cfg.CanonicalHostName()}
}

func profileFlagValue(cmd *cobra.Command) (string, bool) {
	profileFlag := cmd.Flag("profile")
	if profileFlag == nil {
		return "", false
	}
	value := profileFlag.Value.String()
	return value, value != ""
}

// applyProfileAuthPrecedence makes an explicit --profile win over auth env vars
// via ProfileAuthLoaders (#5096), skipping env host normalization since the host
// comes from the profile. Without a profile flag, env-first behavior is kept.
func applyProfileAuthPrecedence(ctx context.Context, cfg *config.Config, hasProfileFlag bool) {
	if hasProfileFlag {
		cfg.Loaders = databrickscfg.ProfileAuthLoaders
		return
	}
	auth.NormalizeDatabricksConfigFromEnv(ctx, cfg)
}

// Helper function to create an account client or prompt once if the given configuration is not valid.
func accountClientOrPrompt(ctx context.Context, cfg *config.Config, allowPrompt bool) (*databricks.AccountClient, error) {
	httptransport.RetryReads(cfg)
	a, err := databricks.NewAccountClient((*databricks.Config)(cfg))
	if err == nil {
		err = a.Config.Authenticate(emptyHttpRequest(ctx))
	}

	// If auth succeeded and we have an account ID, trust the SDK's resolution.
	// The SDK resolves host metadata (including .well-known/databricks-config)
	// during config initialization, so a successful auth means the config is valid
	// regardless of what HostType() returns from URL pattern matching.
	if err == nil && cfg.AccountID != "" {
		return a, nil
	}

	// Determine if we should prompt for a profile based on host type.
	// The SDK no longer returns ErrNotAccountClient from NewAccountClient
	// (as of v0.125.0, host-type validation was removed in favor of host
	// metadata resolution). Use HostType() to detect the wrong host type.
	var needsPrompt bool
	switch cfg.HostType() { //nolint:staticcheck // HostType() deprecated in SDK v0.127.0; SDK moving to host-agnostic behavior.
	case config.AccountHost, config.UnifiedHost:
		// Valid host type for account client, but still need account ID.
		needsPrompt = cfg.AccountID == ""
	default:
		// WorkspaceHost or unknown: wrong type for account client.
		needsPrompt = true
	}
	if !needsPrompt && err != nil && errors.Is(err, config.ErrCannotConfigureDefault) {
		needsPrompt = true
	}

	if !needsPrompt {
		return a, err
	}

	if !allowPrompt || !cmdio.IsPromptSupported(ctx) {
		if err == nil {
			err = databricks.ErrNotAccountClient
		}
		return a, err
	}

	// Try picking a profile dynamically if the current configuration is not valid.
	profile, err := AskForAccountProfile(ctx)
	if err != nil {
		return nil, err
	}
	// The picked profile resolves into its own config, not the caller's cfg.
	// Return the client (even on failure) so the caller renders errors against
	// that config rather than the original, otherwise-empty one.
	pickedCfg := &config.Config{Profile: profile}
	setRetriedDeleteTransport(pickedCfg)
	httptransport.RetryReads(pickedCfg)
	a, err = databricks.NewAccountClient((*databricks.Config)(pickedCfg))
	if err == nil {
		err = a.Config.Authenticate(emptyHttpRequest(ctx))
	}
	return a, err
}

func MustAnyClient(cmd *cobra.Command, args []string) (bool, error) {
	// Try to create a workspace client
	werr := MustWorkspaceClient(cmd, args)
	if werr == nil {
		return false, nil
	}

	// If the error indicates a wrong config type (workspace host used for account client,
	// or config type mismatch detected by workspaceClientOrPrompt), or an account-only
	// profile (no workspace_id), fall through to try the account client.
	_, noWorkspaceProfiles := errors.AsType[ErrNoWorkspaceProfiles](werr)
	_, accountOnly := errors.AsType[ErrAccountOnlyProfile](werr)
	if !errors.Is(werr, errNotWorkspaceClient) && !noWorkspaceProfiles && !accountOnly {
		return false, werr
	}

	// Otherwise, the config used is account client one, so try to create an account client
	aerr := MustAccountClient(cmd, args)
	if _, ok := errors.AsType[ErrNoAccountProfiles](aerr); ok {
		return false, aerr
	}

	return true, aerr
}

// bindHostMetadataLogger makes cfg's host-metadata resolution log through
// ctx's logger. The SDK's EnsureResolved hands the resolver
// context.Background(), so without this its log lines bypass the command's
// logger, including the one a background resolution (aitools telemetry auth)
// sets to keep its warnings out of the command's output. Only the logger is
// carried over: the request keeps the SDK's context (user agent, no
// cancellation), as before. The resolver is built when the SDK asks for it,
// as the SDK itself does, so configs that never resolve a host build none.
func bindHostMetadataLogger(ctx context.Context, cfg *config.Config) {
	// Only main.go registers the factory (blank import of libs/hostmetadata),
	// so it is nil in test binaries and other programs that use this package.
	factory := config.DefaultHostMetadataResolverFactory
	if factory == nil {
		return
	}
	logger := log.GetLogger(ctx)
	cfg.HostMetadataResolver = func(sdkCtx context.Context, host string) (*config.HostMetadata, error) {
		resolve := factory(cfg)
		if resolve == nil {
			// The factory contract allows nil to fall through to the SDK's fetch.
			resolve = cfg.DefaultHostMetadataResolver()
		}
		return resolve(log.NewContext(sdkCtx, logger), host)
	}
}

// setRetriedDeleteTransport makes the client built from cfg treat a 404 on a retried DELETE as
// success. See [httptransport.RetriedDelete].
func setRetriedDeleteTransport(cfg *config.Config) {
	cfg.HTTPTransport = httptransport.RetriedDelete(cfg.HTTPTransport, func() bool { return cfg.InsecureSkipVerify })
}

func MustAccountClient(cmd *cobra.Command, args []string) error {
	cfg := &config.Config{}
	ctx := cmd.Context()
	if shouldSkipTokenRefresh(ctx) {
		cfg.Credentials = auth.CredentialsWithoutRefresh()
	}
	if rt := httptransport.FromContext(ctx); rt != nil {
		cfg.HTTPTransport = rt
	}
	liteswap.Apply(ctx, cfg)
	bindHostMetadataLogger(ctx, cfg)

	// The command-line profile flag takes precedence over DATABRICKS_CONFIG_PROFILE.
	pr, hasProfileFlag := profileFlagValue(cmd)
	if hasProfileFlag {
		cfg.Profile = pr
	}
	applyProfileAuthPrecedence(ctx, cfg, hasProfileFlag)
	ApplyEnvLoaders(ctx, cfg)

	ctx = cmdctx.SetConfigUsed(ctx, cfg)
	cmd.SetContext(ctx)

	profiler := profile.GetProfiler(ctx)

	ResolveDefaultProfile(ctx, cfg)

	if cfg.Profile == "" {
		// account-level CLI was not really done before, so here are the assumptions:
		// 1. only admins will have account configured
		// 2. 99% of admins will have access to just one account
		// hence, we don't need to create a special "DEFAULT_ACCOUNT" profile yet
		profiles, err := profiler.LoadProfiles(cmd.Context(), profile.MatchAccountProfiles)
		if err == nil && len(profiles) == 1 {
			cfg.Profile = profiles[0].Name
		}

		// if there is no config file, we don't want to fail and instead just skip it
		if err != nil && !errors.Is(err, profile.ErrNoConfiguration) {
			return err
		}
	}

	setRetriedDeleteTransport(cfg)
	allowPrompt := !hasProfileFlag && !shouldSkipPrompt(cmd.Context())
	a, err := accountClientOrPrompt(cmd.Context(), cfg, allowPrompt)
	if err != nil {
		// A profile picked interactively resolves into the client's own config,
		// not cfg; render against it so the error names the right profile.
		if a != nil {
			cfg = a.Config
		}
		return renderError(ctx, cfg, err)
	}

	ctx = cmdctx.SetAccountClient(ctx, a)
	cmd.SetContext(ctx)
	return nil
}

// stripWorkspaceIDNone clears the CLI-only "none" sentinel, which means no workspace, so the
// classic SDK's generated methods, which send any non-empty WorkspaceID, omit
// X-Databricks-Workspace-Id. It must run after NewWorkspaceClient: host metadata resolution
// there back-fills an empty workspace_id, and "none" is what prevents that. Authenticate reads
// WorkspaceID only through CLICredentials, whose ToOAuthArgument already drops "none".
func stripWorkspaceIDNone(cfg *config.Config) {
	if cfg.WorkspaceID == profile.WorkspaceIDNone {
		cfg.WorkspaceID = ""
	}
}

// Helper function to create a workspace client or prompt once if the given configuration is not valid.
func workspaceClientOrPrompt(ctx context.Context, cfg *config.Config, allowPrompt bool) (*databricks.WorkspaceClient, error) {
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	if err == nil && cfg.Profile != "" && cfg.AccountID != "" &&
		(cfg.WorkspaceID == "" || cfg.WorkspaceID == profile.WorkspaceIDNone) {
		// Account-only profile (created with --skip-workspace): account_id is
		// set but workspace_id is absent (new shape) or the legacy "none"
		// sentinel. Without a workspace_id the SDK would either send "none" as
		// a routing identifier or fail later with an opaque auth error.
		// Reject up front with a message the user can act on.
		//
		// We require cfg.Profile to be set so we don't reject env-var-only
		// configs targeting a unified host where workspace APIs are also
		// served from the account host. This branch runs first so MustAnyClient
		// can recognize ErrAccountOnlyProfile and fall through to the account
		// client; the PAT-on-SPOG check below handles the remaining cases
		// (env-var-only configs and profiles without account_id resolved).
		return nil, accountOnlyProfileError(cfg)
	}
	if err == nil && isPATOnSPOGWithoutWorkspaceID(cfg) {
		// PATs are workspace-scoped. On a SPOG host without workspace_id the
		// SDK can't add the routing identifier, the backend treats the call as
		// account-plane, and PATs aren't accepted there. The result is an
		// opaque "Credential was not sent" error from the auth endpoint;
		// rewrite up front so the user sees what's actually wrong.
		return nil, patSPOGNoWorkspaceIDError(cfg.Profile)
	}
	if err == nil {
		stripWorkspaceIDNone(w.Config)
		err = w.Config.Authenticate(emptyHttpRequest(ctx))
	}

	// If auth succeeded, trust the SDK's resolution. The SDK resolves host
	// metadata (including .well-known/databricks-config) during config
	// initialization, so a successful auth means the config is valid
	// regardless of what HostType() returns from URL pattern matching.
	if err == nil {
		return w, nil
	}

	// Determine if we should prompt for a profile. The SDK no longer returns
	// ErrNotWorkspaceClient from NewWorkspaceClient (as of v0.125.0, host-type
	// validation was removed in favor of host metadata resolution). Use
	// HostType() to detect wrong host type, and check for ErrCannotConfigureDefault.
	wrongHostType := cfg.HostType() == config.AccountHost //nolint:staticcheck // HostType() deprecated in SDK v0.127.0; SDK moving to host-agnostic behavior.
	needsPrompt := wrongHostType || errors.Is(err, config.ErrCannotConfigureDefault)

	if !needsPrompt {
		return w, err
	}

	if !allowPrompt || !cmdio.IsPromptSupported(ctx) {
		// Only synthesize ErrNotWorkspaceClient for wrong host type so that
		// callers like MustAnyClient can fall through to account client.
		// For other errors (e.g. ErrCannotConfigureDefault), return the
		// original error to preserve actionable error messages.
		if wrongHostType {
			return w, errNotWorkspaceClient
		}
		return w, err
	}

	// Try picking a profile dynamically if the current configuration is not valid.
	profile, err := AskForWorkspaceProfile(ctx)
	if err != nil {
		return nil, err
	}
	// The picked profile resolves into its own config, not the caller's cfg.
	// Return the client (even on failure) so the caller renders errors against
	// that config rather than the original, otherwise-empty one.
	pickedCfg := &config.Config{Profile: profile}
	setRetriedDeleteTransport(pickedCfg)
	httptransport.RetryReads(pickedCfg)
	w, err = databricks.NewWorkspaceClient((*databricks.Config)(pickedCfg))
	if err == nil {
		stripWorkspaceIDNone(w.Config)
		err = w.Config.Authenticate(emptyHttpRequest(ctx))
	}
	return w, err
}

func MustWorkspaceClient(cmd *cobra.Command, args []string) error {
	ctx := logdiag.InitContext(cmd.Context())
	cmd.SetContext(ctx)

	cfg := &config.Config{}
	if shouldSkipTokenRefresh(ctx) {
		cfg.Credentials = auth.CredentialsWithoutRefresh()
	}
	if newTransport := httpTransport(ctx); newTransport != nil {
		cfg.HTTPTransport = newTransport(cfg)
	} else if rt := httptransport.FromContext(ctx); rt != nil {
		cfg.HTTPTransport = rt
	}
	liteswap.Apply(ctx, cfg)
	bindHostMetadataLogger(ctx, cfg)

	// The command-line profile flag takes precedence over DATABRICKS_CONFIG_PROFILE.
	profile, hasProfileFlag := profileFlagValue(cmd)
	if hasProfileFlag {
		cfg.Profile = profile
	}
	applyProfileAuthPrecedence(ctx, cfg, hasProfileFlag)
	ApplyEnvLoaders(ctx, cfg)
	ResolveDefaultProfile(ctx, cfg)

	_, isTargetFlagSet := targetFlagValue(cmd)
	// If the profile flag is set but the target flag is not, we should skip loading the bundle configuration.
	if !isTargetFlagSet && hasProfileFlag {
		cmd.SetContext(SkipLoadBundle(cmd.Context()))
	}

	ctx = cmdctx.SetConfigUsed(cmd.Context(), cfg)
	cmd.SetContext(ctx)

	// Try to load a bundle configuration if we're allowed to by the caller (see `./auth_options.go`).
	if !shouldSkipLoadBundle(cmd.Context()) {
		b := TryConfigureBundle(cmd)
		// Use the updated context from the command after TryConfigureBundle
		ctx = cmd.Context()
		if logdiag.HasError(ctx) {
			return ErrAlreadyPrinted
		}

		if b != nil {
			ctx = cmdctx.SetConfigUsed(ctx, b.Config.Workspace.Config(ctx))
			cmd.SetContext(ctx)
			client, err := b.WorkspaceClientE(ctx)
			if err != nil {
				return err
			}
			cfg = client.Config
		}
	}

	setRetriedDeleteTransport(cfg)
	allowPrompt := !hasProfileFlag && !shouldSkipPrompt(cmd.Context())
	w, err := workspaceClientOrPrompt(cmd.Context(), cfg, allowPrompt)
	if err != nil {
		// A profile picked interactively resolves into the client's own config,
		// not cfg; render against it so the error names the right profile.
		if w != nil {
			cfg = w.Config
		}
		return renderError(ctx, cfg, err)
	}

	ctx = cmdctx.SetWorkspaceClient(ctx, w)
	cmd.SetContext(ctx)
	return nil
}

// ResolveDefaultProfile applies [__settings__].default_profile when no profile
// is set via --profile or DATABRICKS_CONFIG_PROFILE.
//
// It skips when DATABRICKS_HOST is set: the SDK ignores .databrickscfg while
// cfg.Profile is empty, so pinning a default profile would merge it with the env
// config and fail with "more than one authorization method configured" (#5616).
func ResolveDefaultProfile(ctx context.Context, cfg *config.Config) {
	if cfg.Profile != "" || envlib.Get(ctx, "DATABRICKS_CONFIG_PROFILE") != "" {
		return
	}
	if envlib.Get(ctx, "DATABRICKS_HOST") != "" {
		return
	}
	if resolved := databrickscfg.ResolveDefaultProfile(ctx); resolved != "" {
		cfg.Profile = resolved
	}
}

func AskForWorkspaceProfile(ctx context.Context) (string, error) {
	profiler := profile.GetProfiler(ctx)
	path, err := profiler.GetPath(ctx)
	if err != nil {
		return "", fmt.Errorf("cannot determine Databricks config file path: %w", err)
	}
	profiles, err := profiler.LoadProfiles(ctx, profile.MatchWorkspaceProfiles)
	if err != nil {
		return "", err
	}
	switch len(profiles) {
	case 0:
		return "", ErrNoWorkspaceProfiles{path: path}
	case 1:
		return profiles[0].Name, nil
	}
	return profile.SelectProfile(ctx, profile.SelectConfig{
		Label:             "Workspace profiles defined in " + path,
		Profiles:          profiles,
		StartInSearchMode: true,
		ActiveTemplate:    `{{.Name | bold}} ({{.Host|faint}})`,
		InactiveTemplate:  `{{.Name}}`,
		SelectedTemplate:  `{{ "Using workspace profile" | faint }}: {{ .Name | bold }}`,
	})
}

func AskForAccountProfile(ctx context.Context) (string, error) {
	profiler := profile.GetProfiler(ctx)
	path, err := profiler.GetPath(ctx)
	if err != nil {
		return "", fmt.Errorf("cannot determine Databricks config file path: %w", err)
	}
	profiles, err := profiler.LoadProfiles(ctx, profile.MatchAccountProfiles)
	if err != nil {
		return "", err
	}
	switch len(profiles) {
	case 0:
		return "", ErrNoAccountProfiles{path}
	case 1:
		return profiles[0].Name, nil
	}
	return profile.SelectProfile(ctx, profile.SelectConfig{
		Label:             "Account profiles defined in " + path,
		Profiles:          profiles,
		StartInSearchMode: true,
		ActiveTemplate:    `{{.Name | bold}} ({{.AccountID|faint}} {{.Cloud|faint}})`,
		InactiveTemplate:  `{{.Name}}`,
		SelectedTemplate:  `{{ "Using account profile" | faint }}: {{ .Name | bold }}`,
	})
}

// To verify that a client is configured correctly, we pass an empty HTTP request
// to a client's `config.Authenticate` function. Note: this functionality
// should be supported by the SDK itself.
func emptyHttpRequest(ctx context.Context) *http.Request {
	req, err := http.NewRequestWithContext(ctx, "", "", nil)
	if err != nil {
		panic(err)
	}
	return req
}

func renderError(ctx context.Context, cfg *config.Config, err error) error {
	if rewritten, newErr := auth.RewriteAuthError(ctx, cfg.Host, cfg.AccountID, cfg.Profile, err); rewritten {
		return newErr
	}
	return err
}

// ApplyEnvLoaders makes cfg read env vars from ctx when ctx carries libs/env
// overrides or an isolated env, instead of falling back to os.Getenv via the
// SDK's default ConfigAttributes loader.
func ApplyEnvLoaders(ctx context.Context, cfg *config.Config) {
	if cfg.Loaders != nil {
		return
	}
	if cfg.ConfigFile == "" && envlib.IsIsolated(ctx) {
		if cf := envlib.Get(ctx, "DATABRICKS_CONFIG_FILE"); cf != "" {
			cfg.ConfigFile = cf
		} else if home, err := envlib.UserHomeDir(ctx); err == nil {
			cfg.ConfigFile = filepath.Join(home, ".databrickscfg")
		}
	}
	switch {
	case envlib.IsIsolated(ctx):
		cfg.Loaders = []config.Loader{
			envlib.NewConfigLoader(ctx),
			config.ConfigFile,
		}
	case envlib.HasOverrides(ctx):
		cfg.Loaders = []config.Loader{
			envlib.NewConfigLoader(ctx),
			config.ConfigAttributes,
			config.ConfigFile,
		}
	}
}

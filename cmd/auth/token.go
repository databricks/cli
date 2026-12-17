package auth

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
)

const unauthenticatedErrorCode = "UNAUTHENTICATED"

// allAuthTypesFlag makes `auth token` return a token for the auth types that
// don't use `databricks auth login`, such as OAuth M2M and workload identity
// federation. It is hidden until it becomes the default.
const allAuthTypesFlag = "experimental-all-auth-types"

// oauthNotConfiguredCompatSubstring is the text older SDKs look for in an
// `auth token` error to try their next auth method instead of failing (see
// loadToken).
const oauthNotConfiguredCompatSubstring = "databricks OAuth is not configured for this host"

type tokenErrorOutput struct {
	ErrorCode string `json:"error_code"`
	Message   string `json:"message"`
}

func helpfulError(ctx context.Context, profile string, persistentAuth u2m.OAuthArgument) string {
	loginMsg := auth.BuildLoginCommand(ctx, profile, persistentAuth)
	return fmt.Sprintf("Try logging in again with `%s` before retrying. If this fails, please report this issue to the Databricks CLI maintainers at https://github.com/databricks/cli/issues/new", loginMsg)
}

func newTokenCommand(authArguments *auth.AuthArguments) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "token [PROFILE]",
		Short: "Get authentication token",
		Long: `Get authentication token from the local cache in ~/.databricks/token-cache.json.
Refresh the access token if it is expired or close to expiry. Use --force-refresh
to bypass expiry checks. Note: This command only works with U2M authentication
(using the 'databricks auth login' command). M2M authentication using a client ID
and secret is not supported.`,
	}

	var tokenTimeout time.Duration
	cmd.Flags().DurationVar(&tokenTimeout, "timeout", defaultTimeout,
		"Timeout for acquiring a token, including any browser login.")

	var forceRefresh bool
	cmd.Flags().BoolVar(&forceRefresh, "force-refresh", false,
		"Force a token refresh even if the cached token is still valid.")

	var allAuthTypes bool
	cmd.Flags().BoolVar(&allAuthTypes, allAuthTypesFlag, false,
		"Also return tokens for auth types other than databricks-cli, such as OAuth M2M and workload identity federation.")
	cmd.Flags().MarkHidden(allAuthTypesFlag)

	cmd.PreRunE = profileHostConflictCheck

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		profileName := cmd.Flag("profile").Value.String()

		// With allAuthTypes, the store opens only when a U2M step needs it, as
		// in other commands: a CI runner can have no keyring and no writable
		// home directory for the file store. Without it, the store opens first,
		// so that store errors come first, as before.
		var tokenStore storage.Store
		var mode storage.StorageMode
		if !allAuthTypes {
			var err error
			tokenStore, mode, err = openTokenStore(ctx)
			if err != nil {
				return err
			}
		}

		t, err := loadToken(ctx, loadTokenArgs{
			authArguments:      authArguments,
			profileName:        profileName,
			args:               args,
			tokenTimeout:       tokenTimeout,
			forceRefresh:       forceRefresh,
			allAuthTypes:       allAuthTypes,
			profiler:           profile.DefaultProfiler,
			tokenStore:         tokenStore,
			mode:               mode,
			openStore:          openTokenStore,
			persistentAuthOpts: nil,
		})
		if err != nil {
			if cmd.Flag("output").Changed && root.OutputType(cmd) == flags.OutputJSON {
				if u2m.NeedsLogin(err) {
					if outputErr := writeTokenErrorOutput(cmd.OutOrStdout(), err); outputErr != nil {
						return outputErr
					}
					return root.ErrAlreadyPrinted
				}
			}
			return err
		}
		// Only honor the explicit --output text flag, not implicit text mode
		// (e.g. from DATABRICKS_OUTPUT_FORMAT). auth token defaults to JSON,
		// and changing that implicitly would break scripts that parse JSON output.
		textMode := cmd.Flag("output").Changed && root.OutputType(cmd) == flags.OutputText
		return writeTokenOutput(cmd.OutOrStdout(), t, textMode)
	}

	return cmd
}

func writeTokenOutput(w io.Writer, t *oauth2.Token, textMode bool) error {
	if textMode {
		_, err := fmt.Fprintln(w, t.AccessToken)
		return err
	}

	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

func writeTokenErrorOutput(w io.Writer, err error) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(tokenErrorOutput{
		ErrorCode: unauthenticatedErrorCode,
		Message:   err.Error(),
	})
}

type loadTokenArgs struct {
	// authArguments is the parsed auth arguments, including the host and optionally the account ID.
	authArguments *auth.AuthArguments

	// profileName is the name of the specified profile. If no profile is specified, this is an empty string.
	profileName string

	// args is the list of arguments passed to the command.
	args []string

	// tokenTimeout is the timeout for retrieving (and potentially refreshing) an OAuth token.
	tokenTimeout time.Duration

	// forceRefresh forces a token refresh even if the cached token is still valid.
	forceRefresh bool

	// allAuthTypes also returns tokens for auth types other than databricks-cli,
	// such as OAuth M2M. They come from the credentials chain that other
	// commands use.
	allAuthTypes bool

	// profiler is the profiler to use for reading the host and account ID from the .databrickscfg file.
	profiler profile.Profiler

	// tokenStore is the underlying CLI store used for OAuth tokens. The caller is
	// responsible for construction so that tests can substitute an in-memory store.
	tokenStore storage.Store

	// mode is the resolved storage mode. When set to StorageModePlaintext,
	// login paths mirror freshly minted tokens under the legacy host-based
	// key so older SDKs that still look up by host continue to find them.
	mode storage.StorageMode

	// openStore opens tokenStore and sets mode on first use when tokenStore is nil.
	openStore func(context.Context) (storage.Store, storage.StorageMode, error)

	// persistentAuthOpts are the options to pass to the persistent auth client.
	persistentAuthOpts []u2m.PersistentAuthOption
}

// openTokenStore opens the token store that the user configured. loadToken
// calls it through openStore, so that it can open the store late.
func openTokenStore(ctx context.Context) (storage.Store, storage.StorageMode, error) {
	return storage.ResolveStore(ctx, "")
}

// store returns the token store and its mode, and opens the store if the
// caller left that to openStore.
func (a *loadTokenArgs) store(ctx context.Context) (storage.Store, storage.StorageMode, error) {
	if a.tokenStore == nil {
		s, mode, err := a.openStore(ctx)
		if err != nil {
			return nil, "", err
		}
		a.tokenStore, a.mode = s, mode
	}
	return a.tokenStore, a.mode, nil
}

// loadToken loads an OAuth token from the persistent auth store. The host and account ID are read from
// the provided profiler if not explicitly provided. If the token cannot be refreshed, a helpful error message
// is printed to the user with steps to reauthenticate.
func loadToken(ctx context.Context, args loadTokenArgs) (*oauth2.Token, error) {
	// The positional argument is a shorthand that resolves to either a
	// profile or a host. It cannot be combined with explicit flags.
	if len(args.args) > 0 && (args.authArguments.Host != "" || args.profileName != "") {
		return nil, fmt.Errorf("argument %q cannot be combined with --host or --profile. Use the --host and --profile flags instead", args.args[0])
	}

	// Resolve the positional arg as a profile name first, then as a host.
	// Error if it matches neither. This runs before the DATABRICKS_CONFIG_PROFILE
	// env var check so that an explicit positional argument always goes through
	// profile-first resolution.
	if len(args.args) == 1 {
		resolvedProfile, resolvedHost, err := resolvePositionalArg(ctx, args.args[0], args.profiler)
		// As --profile does, the argument can name a profile without a host,
		// which then uses DATABRICKS_HOST. The profiler skips such a profile,
		// so its name can also look like a host.
		if args.allAuthTypes && resolvedProfile == "" && (err == nil || errors.Is(err, errNoProfileFound)) {
			names, namesErr := databrickscfg.GetSectionNames(ctx, env.Get(ctx, "DATABRICKS_CONFIG_FILE"))
			if namesErr != nil {
				return nil, namesErr
			}
			if slices.Contains(names, args.args[0]) {
				resolvedProfile, resolvedHost, err = args.args[0], "", nil
			}
		}
		if err != nil {
			return nil, err
		}
		if resolvedProfile != "" {
			args.profileName = resolvedProfile
			args.args = nil
		} else {
			args.authArguments.Host = resolvedHost
			args.args = nil
		}
	}

	// A profile named by --profile or the positional argument is explicit: as
	// with --profile in other commands, its auth wins over auth env vars.
	explicitProfile := args.profileName != ""

	// When no explicit --profile flag or positional arg is provided, check the
	// env var. This handles the case where downstream tools (like the Terraform
	// provider) pass --host but not --profile, while DATABRICKS_CONFIG_PROFILE
	// is set.
	profileFromEnv := false
	if args.profileName == "" {
		args.profileName = env.Get(ctx, "DATABRICKS_CONFIG_PROFILE")
		profileFromEnv = args.profileName != ""
	}

	existingProfile, err := loadProfileByName(ctx, args.profileName, args.profiler)
	if err != nil {
		return nil, err
	}

	if profileFromEnv {
		if err := envProfileTargetConflict(args.profileName, existingProfile, args.authArguments); err != nil {
			return nil, err
		}
	}

	// When no explicit profile, host, or positional args are provided, attempt to
	// resolve the target through environment variables or interactive profile selection.
	if args.profileName == "" && args.authArguments.Host == "" && len(args.args) == 0 {
		var resolvedProfile string
		resolvedProfile, existingProfile, err = resolveNoArgsToken(ctx, args.profiler, args.authArguments, args.store, args.tokenTimeout)
		if err != nil {
			return nil, err
		}
		args.profileName = resolvedProfile
	}

	// The profiler skips a profile without a host. As with --profile in other
	// commands, such a profile uses the host from DATABRICKS_HOST (see
	// [databrickscfg.ProfileAuthLoaders]).
	if args.allAuthTypes && args.profileName != "" && existingProfile == nil && args.authArguments.Host == "" && len(args.args) == 0 {
		args.authArguments.Host = env.Get(ctx, "DATABRICKS_HOST")
	}

	err = setHostAndAccountId(ctx, existingProfile, args.authArguments, args.args)
	if err != nil {
		return nil, err
	}

	// With allAuthTypes, the credentials chain can run before and after the
	// host is matched to a profile. Both runs share one --timeout. The time in
	// between, such as a profile prompt, doesn't count.
	chainTimeout := args.tokenTimeout

	// For a host without a profile, this runs before the host is matched to a
	// profile. As for a bundle's host (see [databrickscfg.ResolveProfileFromHost]),
	// auth that the environment configures wins over that profile, and then
	// the chain doesn't run again for it.
	authConfigured := false
	if args.allAuthTypes {
		start := time.Now()
		cfg := targetConfig(args.profileName, explicitProfile, args.authArguments)
		if t, ok, err := nonInteractiveToken(ctx, cfg, chainTimeout, args.forceRefresh); ok {
			return t, err
		}
		chainTimeout -= time.Since(start)
		authConfigured = databrickscfg.IsAnyAuthConfigured(cfg)
	}
	profileFromHost := false

	// When no profile was specified, resolve the host to a profile in
	// .databrickscfg. This ensures the token cache lookup uses the profile
	// key (e.g. "logfood") rather than the host URL, which is important
	// because the store's dual-write wrapper is a transitional mechanism: it
	// writes tokens under both keys for backward compatibility with older SDKs
	// that only know host keys, but the profile key is the intended
	// primary key. Once older SDKs have migrated to profile-based keys,
	// dual-writing and the host key can be removed entirely.
	if args.profileName == "" && args.authArguments.Host != "" {
		// Match profiles by host and available identifiers. For SPOG workspace
		// profiles (host + account_id + workspace_id), use all three to
		// disambiguate between workspaces sharing the same host and account.
		var matchFn profile.ProfileMatchFunction
		if args.authArguments.AccountID != "" && args.authArguments.WorkspaceID != "" {
			matchFn = profile.WithHostAccountIDAndWorkspaceID(args.authArguments.Host, args.authArguments.AccountID, args.authArguments.WorkspaceID)
		} else if args.authArguments.AccountID != "" {
			matchFn = profile.WithHostAndAccountID(args.authArguments.Host, args.authArguments.AccountID)
		} else {
			matchFn = profile.WithHost(args.authArguments.Host)
		}

		matchingProfiles, err := args.profiler.LoadProfiles(ctx, matchFn)
		if err != nil && !errors.Is(err, profile.ErrNoConfiguration) {
			return nil, err
		}
		// Host discovery fills in the account and workspace IDs that the host
		// reports, but profiles saved when login could not discover them, or
		// by hand, record fewer IDs. Such a profile stands for the host's own
		// workspace, so when the request is for that workspace and no token is
		// cached under the host key (secure storage never writes one), use the
		// one U2M workspace profile for the host whose IDs don't conflict, as
		// for a host URL with ?o=. Otherwise keep the host-key lookup: in
		// plaintext storage it holds the login token and this lookup refreshes
		// it there, and older SDKs treat its "not configured" error as "try
		// the next auth method".
		if len(matchingProfiles) == 0 && args.authArguments.AccountID != "" && args.authArguments.WorkspaceID != "" {
			fallback, err := hostProfilesWithoutConflictingIDs(ctx, args.profiler, args.authArguments, isU2MProfile)
			if err != nil {
				return nil, err
			}
			if len(fallback) == 1 {
				tokenStore, _, err := args.store(ctx)
				if err != nil {
					return nil, err
				}
				// The metadata check goes last: without the cache it is a request.
				if !hasHostKeyToken(tokenStore, *args.authArguments) && isHostsOwnWorkspace(args.authArguments) {
					matchingProfiles = fallback
				}
			}
		}
		// A profile for another auth type, such as one written by hand with
		// client credentials, often records no IDs either. With allAuthTypes,
		// use such profiles of the host's own workspace, so that --host finds
		// the profile that --profile names. A U2M profile for the host keeps
		// the lookup above, as without the flag.
		if len(matchingProfiles) == 0 && args.allAuthTypes && args.authArguments.AccountID != "" && args.authArguments.WorkspaceID != "" {
			candidates, err := hostProfilesWithoutConflictingIDs(ctx, args.profiler, args.authArguments, profile.MatchAllProfiles)
			if err != nil {
				return nil, err
			}
			allOther := !slices.ContainsFunc(candidates, func(p profile.Profile) bool { return !usesOtherAuthType(p) })
			if len(candidates) > 0 && allOther && isHostsOwnWorkspace(args.authArguments) {
				matchingProfiles = candidates
			}
		}
		matchingProfiles = profile.PreferSameHostSpelling(matchingProfiles, args.authArguments.Host)
		if len(matchingProfiles) > 1 {
			configPath, _ := args.profiler.GetPath(ctx)
			if configPath == "" {
				panic("configPath is empty but LoadProfiles returned multiple profiles")
			}
			if !cmdio.IsPromptSupported(ctx) {
				names := strings.Join(matchingProfiles.Names(), " and ")
				return nil, fmt.Errorf("%s match %s in %s. Use --profile to specify which profile to use",
					names, args.authArguments.Host, configPath)
			}
			selected, err := profile.SelectProfile(ctx, profile.SelectConfig{
				Label:             "Multiple profiles match " + args.authArguments.Host,
				StartInSearchMode: true,
				Profiles:          matchingProfiles,
				ActiveTemplate:    `{{.Name | bold}} ({{.Host|faint}})`,
				InactiveTemplate:  `{{.Name}}`,
				SelectedTemplate:  `{{ "Using profile" | faint }}: {{ .Name | bold }}`,
			})
			if err != nil {
				return nil, err
			}
			args.profileName = selected
			existingProfile, err = loadProfileByName(ctx, selected, args.profiler)
			if err != nil {
				return nil, err
			}
			profileFromHost = true
		} else if len(matchingProfiles) == 1 {
			args.profileName = matchingProfiles[0].Name
			existingProfile = &matchingProfiles[0]
			profileFromHost = true
		}
	}

	// The profile that the host matches is the target, as it is for the U2M
	// path and for `auth describe --host`.
	if args.allAuthTypes && profileFromHost && !authConfigured {
		cfg := targetConfig(args.profileName, true, args.authArguments)
		if t, ok, err := nonInteractiveToken(ctx, cfg, chainTimeout, args.forceRefresh); ok {
			return t, err
		}
	}

	// Check if the resolved profile uses M2M authentication (client credentials).
	// The auth token command only supports U2M OAuth tokens. With allAuthTypes,
	// the chain has already returned for such a profile, unless the profile
	// sets auth_type = databricks-cli.
	if existingProfile != nil && existingProfile.HasClientCredentials {
		return nil, fmt.Errorf(
			"profile %q uses M2M authentication (client_id/client_secret). "+
				"`databricks auth token` only supports U2M (user-to-machine) authentication tokens. "+
				"To authenticate as a service principal, use the Databricks SDK directly",
			args.profileName,
		)
	}

	args.authArguments.Profile = args.profileName

	ctx, cancel := context.WithTimeout(ctx, args.tokenTimeout)
	defer cancel()
	oauthArgument, err := args.authArguments.ToOAuthArgument()
	if err != nil {
		return nil, err
	}
	tokenStore, mode, err := args.store(ctx)
	if err != nil {
		return nil, err
	}
	allArgs := append([]u2m.PersistentAuthOption{u2m.WithTokenStore(storage.OAuthTokenStore(ctx, tokenStore, mode))}, args.persistentAuthOpts...)
	if clientID := u2mClientIDFromProfile(existingProfile); clientID != "" {
		allArgs = append(allArgs, u2m.WithClientID(clientID))
	}
	if resources := u2mResourcesFromProfile(existingProfile); len(resources) > 0 {
		allArgs = append(allArgs, u2m.WithResources(resources))
	}
	allArgs = append(allArgs, u2m.WithOAuthArgument(oauthArgument))
	persistentAuth, err := u2m.NewPersistentAuth(ctx, allArgs...)
	if err != nil {
		helpMsg := helpfulError(ctx, args.profileName, oauthArgument)
		return nil, fmt.Errorf("%w. %s", err, helpMsg)
	}
	var t *oauth2.Token
	if args.forceRefresh {
		t, err = persistentAuth.ForceRefreshToken()
	} else {
		t, err = persistentAuth.Token()
	}
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			// The error returned by the SDK when the token cache doesn't exist or doesn't contain a token
			// for the given host changed in SDK v0.77.0: https://github.com/databricks/databricks-sdk-go/pull/1250.
			// This was released as part of CLI v0.264.0.
			//
			// Older SDK versions check for a particular substring to determine if
			// the OAuth authentication type can fall through or if it is a real error.
			// This means we need to keep "databricks OAuth is not configured for
			// this host" present in the error for backwards compatibility.
			//
			// This is captured in an acceptance test under "cmd/auth/token".
			// When storage's notFoundHintCache wrapped the ErrNotFound with
			// an actionable hint (e.g. the post-upgrade "stored credentials
			// from older CLI versions are no longer used; run `databricks
			// auth login`..." copy), surface it instead of the generic
			// "Try logging in again with ... If this fails, please report
			// this issue" trailer. The hint is more specific and avoids
			// users reporting expected post-upgrade behavior as a bug.
			if hint := storage.HintForNotFound(err); hint != "" {
				return nil, auth.WithMessage(err, fmt.Sprintf("cache: %s. %s", oauthNotConfiguredCompatSubstring, hint))
			}
			err = auth.WithMessage(err, "cache: "+oauthNotConfiguredCompatSubstring)
		}
		if rewritten, rewrittenErr := auth.RewriteAuthError(ctx, args.authArguments.Host, args.authArguments.AccountID, args.profileName, err); rewritten {
			return nil, rewrittenErr
		}
		helpMsg := helpfulError(ctx, args.profileName, oauthArgument)
		return nil, fmt.Errorf("%w. %s", err, helpMsg)
	}
	return t, nil
}

// targetConfig returns the SDK config for the target that loadToken resolved.
// The host and IDs come from it, so that both paths return a token for the same
// target. As with --profile in other commands, an explicit profile's auth wins
// over auth env vars (see [databrickscfg.ProfileAuthLoaders]). Otherwise the
// environment comes first, as in the SDK.
func targetConfig(profileName string, explicitProfile bool, authArgs *auth.AuthArguments) *config.Config {
	cfg := &config.Config{
		Profile:     profileName,
		Host:        authArgs.Host,
		AccountID:   authArgs.AccountID,
		WorkspaceID: authArgs.WorkspaceID,
	}
	if explicitProfile {
		cfg.Loaders = databrickscfg.ProfileAuthLoaders
	}
	return cfg
}

// nonInteractiveToken gets a token from the CLI's credentials chain, which
// other commands use to authenticate, for a target that uses an auth type other
// than databricks-cli. It reports false, so that the caller keeps the U2M path
// and its errors, when the target uses databricks-cli, sets no auth attribute,
// or sets no auth type and the chain finds no credentials for it. Older SDKs
// depend on those errors to try their next auth method.
//
// Like the U2M path, the timeout starts after the config is resolved.
func nonInteractiveToken(ctx context.Context, cfg *config.Config, timeout time.Duration, forceRefresh bool) (*oauth2.Token, bool, error) {
	if err := cfg.EnsureResolved(); err != nil {
		return nil, true, err
	}
	if cfg.AuthType == authTypeDatabricksCLI {
		return nil, false, nil
	}
	// Without auth attributes, the chain can only find the U2M token or ambient
	// credentials, such as those of `az login`. The U2M path loads the U2M
	// token once, and ambient credentials don't replace the user's login.
	if !databrickscfg.IsAnyAuthConfigured(cfg) {
		return nil, false, nil
	}

	r, err := chainToken(ctx, cfg, timeout)
	switch {
	case err != nil:
		return nil, true, err
	case r.authType == authTypeDatabricksCLI && cfg.ClientSecret != "":
		// The chain skipped the client credentials and found a U2M login. Its
		// token is for another identity than the one the credentials name. The
		// chain tries an Azure client secret after databricks-cli, as other
		// commands do, so only the OAuth M2M secret counts here.
		return nil, true, errors.New("the client credentials did not work. Run the command with --debug to see why")
	case r.authType == authTypeDatabricksCLI:
		// The chain already loaded the U2M token. The U2M path loads it again,
		// with --force-refresh.
		return nil, false, nil
	case r.authType == config.PatCredentials{}.Name() || r.authType == config.BasicCredentials{}.Name():
		return nil, true, fmt.Errorf("the %s auth type has no OAuth token to return. Use an OAuth auth type, such as databricks-cli or oauth-m2m", r.authType)
	case r.err == nil && forceRefresh && !authTypesWithNewTokenPerRun[r.authType]:
		return nil, true, fmt.Errorf("--force-refresh is not supported for the %s auth type, which can return a token from a cache that the CLI does not control. Run the command without --force-refresh", r.authType)
	case r.err == nil:
		// Like the U2M path, print the access token only. Some token sources,
		// such as Azure MSI, can also return a refresh token.
		t := *r.token
		t.RefreshToken = ""
		return &t, true, nil
	case r.authType != "":
		return nil, true, r.err
	case cfg.ClientID != "" || cfg.ClientSecret != "" || cfg.AzureClientSecret != "":
		// The chain skips a strategy that fails without an auth type set, so its
		// error doesn't say why the client credentials, or the ID token for the
		// client ID, didn't work. The U2M path uses a client ID only with
		// auth_type = databricks-cli, so report the failure here.
		return nil, true, fmt.Errorf("%w. Run the command with --debug to see why the client credentials did not work", r.err)
	default:
		log.Debugf(ctx, "The credentials chain found no credentials: %v", r.err)
		return nil, false, nil
	}
}

// authTypesWithNewTokenPerRun get a new token on every run, because the CLI
// caches no M2M, OIDC or Azure client secret token across runs. --force-refresh
// has nothing to bypass for them. Add an SDK auth type here only if it also
// gets a new token on every run.
var authTypesWithNewTokenPerRun = map[string]bool{
	config.M2mCredentials{}.Name():               true,
	config.GitHubOIDCCredentials{}.Name():        true,
	config.AzureDevOpsOIDCCredentials{}.Name():   true,
	config.EnvOIDCCredentials{}.Name():           true,
	config.FileOIDCCredentials{}.Name():          true,
	config.AzureGithubOIDCCredentials{}.Name():   true,
	config.AzureClientSecretCredentials{}.Name(): true,
}

type chainResult struct {
	token *oauth2.Token
	// authType is the auth type that the chain selected, or the configured
	// one if the chain failed.
	authType string
	err      error
}

// chainToken runs the credentials chain and gets a token from it. The SDK runs
// the chain with a context of its own (Config.authenticateIfNeeded uses its
// refreshCtx), so the timeout is applied around the whole call. On timeout the
// call keeps running until the process exits.
func chainToken(ctx context.Context, cfg *config.Config, timeout time.Duration) (chainResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	done := make(chan chainResult, 1)
	go func() {
		t, err := cfg.GetTokenSource().Token(ctx)
		done <- chainResult{token: t, authType: cfg.AuthType, err: err}
	}()
	select {
	case r := <-done:
		return r, nil
	case <-ctx.Done():
		return chainResult{}, fmt.Errorf("waiting for a token (--timeout %s): %w", timeout, ctx.Err())
	}
}

// envProfileTargetConflict reports an error when the profile named by
// DATABRICKS_CONFIG_PROFILE is for another host or account than the one the
// command names. Without it, the env profile's token would be returned for a
// target it was not minted for. The --profile flag gets a stricter host check
// in PreRunE (validateProfileHostConflict) and no account ID check. The error
// starts with the "not configured" text, so older SDKs that inherited the env
// var go on to their next auth method, as they did when the env profile had no
// token.
func envProfileTargetConflict(profileName string, p *profile.Profile, authArgs *auth.AuthArguments) error {
	if authArgs.Host != "" && profileHostConflicts(p, authArgs.Host) {
		return fmt.Errorf("%s: DATABRICKS_CONFIG_PROFILE %q has host %q, which conflicts with host %q. Unset DATABRICKS_CONFIG_PROFILE or use --profile to select a profile",
			oauthNotConfiguredCompatSubstring, profileName, p.Host, authArgs.Host)
	}
	// The account ID can also come from ?a= in the host, as normalizeLoginHost
	// reads it later; --account-id takes precedence there too.
	accountID := authArgs.AccountID
	if accountID == "" {
		if params, err := parseLoginHost(authArgs.Host); err == nil {
			accountID = params.AccountID
		}
	}
	if p != nil && p.AccountID != "" && accountID != "" && p.AccountID != accountID {
		return fmt.Errorf("%s: DATABRICKS_CONFIG_PROFILE %q has account_id %q, which conflicts with account ID %q. Unset DATABRICKS_CONFIG_PROFILE or use --profile to select a profile",
			oauthNotConfiguredCompatSubstring, profileName, p.AccountID, accountID)
	}
	return nil
}

// profileHostConflicts reports whether p is a profile for a host other than
// host. Hosts compare as the profile matchers compare them
// (profile.CanonicalHost), and surrounding spaces (login trims them) and letter
// case (host names are case-insensitive) are ignored. The --profile check is
// stricter because login shares it and must not save another spelling of the
// profile's host; auth token saves nothing, so an equivalent spelling is not a
// conflict. A missing profile or one without a host does not conflict.
func profileHostConflicts(p *profile.Profile, host string) bool {
	if p == nil || p.Host == "" {
		return false
	}
	profileHost := profile.CanonicalHost(strings.TrimSpace(p.Host))
	return !strings.EqualFold(profileHost, profile.CanonicalHost(strings.TrimSpace(host)))
}

// isHostsOwnWorkspace reports whether the request's account and workspace IDs
// are the ones the host's metadata reports, wherever they came from (flags,
// the host URL, the environment, the host prompt or discovery). The metadata
// is usually cached from the discovery that already ran for this host.
func isHostsOwnWorkspace(a *auth.AuthArguments) bool {
	cfg := &config.Config{
		Host:               a.Host,
		DiscoveryURL:       a.DiscoveryURL,
		HTTPTimeoutSeconds: 5,
		// Leave out the environment: only the metadata may fill in the IDs.
		Loaders: []config.Loader{noConfigLoader{}},
	}
	if err := cfg.EnsureResolved(); err != nil {
		return false
	}
	return cfg.AccountID == a.AccountID && cfg.WorkspaceID == a.WorkspaceID
}

// noConfigLoader sets no config attributes. EnsureResolved replaces an empty
// Loaders with the environment and config file loaders, so a nil Loaders
// would let DATABRICKS_ACCOUNT_ID or a profile fill in the IDs.
type noConfigLoader struct{}

func (noConfigLoader) Name() string { return "none" }

func (noConfigLoader) Configure(*config.Config) error { return nil }

// hostProfilesWithoutConflictingIDs returns the workspace profiles for the
// host that include selects and whose IDs, from their fields or their host
// URL, are unset or equal to the request's. As in resolveHostToProfile, the
// ones spelled like the host win, then the ones that record the request's IDs
// win over the ones that don't.
func hostProfilesWithoutConflictingIDs(ctx context.Context, profiler profile.Profiler, a *auth.AuthArguments, include profile.ProfileMatchFunction) (profile.Profiles, error) {
	matchHost := profile.WithHost(a.Host)
	profiles, err := profiler.LoadProfiles(ctx, func(p profile.Profile) bool {
		return include(p) && matchHost(p) && isWorkspaceProfileFor(p, a)
	})
	if err != nil && !errors.Is(err, profile.ErrNoConfiguration) {
		return nil, err
	}
	profiles = profile.PreferSameHostSpelling(profiles, a.Host)
	return filterByHostParams(profiles, auth.HostParams{AccountID: a.AccountID, WorkspaceID: a.WorkspaceID}), nil
}

// isU2MProfile reports whether p is a profile of `databricks auth login`.
func isU2MProfile(p profile.Profile) bool {
	return p.AuthType == authTypeDatabricksCLI && !p.HasClientCredentials
}

// usesOtherAuthType reports whether p sets client credentials, an auth type
// other than databricks-cli, or a client ID without an auth type, as an OIDC
// profile does when the chain detects its ID token.
func usesOtherAuthType(p profile.Profile) bool {
	if p.HasClientCredentials {
		return true
	}
	if p.AuthType == "" {
		return p.ClientID != ""
	}
	return p.AuthType != authTypeDatabricksCLI
}

// isWorkspaceProfileFor reports whether p can be the profile of the request's
// workspace. An account profile (workspace_id = none, or an account_id
// without a workspace ID) is not, nor is one that records another workspace
// or account in its fields or its host URL; a workspace ID of the other kind
// (connection-style or numeric) counts as another workspace. The IDs in the
// host URL are read by hostQueryParams, and an ID in it that can't be read
// (hasUnparsedWorkspaceID, hasUnparsedAccountID) counts as another one too.
func isWorkspaceProfileFor(p profile.Profile, a *auth.AuthArguments) bool {
	if _, err := parseLoginHost(p.Host); err != nil || hasUnparsedWorkspaceID(p.Host) || hasUnparsedAccountID(p.Host) {
		return false
	}
	fromHost := hostQueryParams(p.Host)
	for _, id := range []string{p.WorkspaceID, fromHost.WorkspaceID} {
		if id != "" && id != a.WorkspaceID {
			return false
		}
	}
	for _, id := range []string{p.AccountID, fromHost.AccountID} {
		if id != "" && id != a.AccountID {
			return false
		}
	}
	return cmp.Or(p.WorkspaceID, fromHost.WorkspaceID) != "" || cmp.Or(p.AccountID, fromHost.AccountID) == ""
}

// hasHostKeyToken reports whether the store may have a token under the key
// that the lookup without a profile uses. Only a not-found answer counts as
// none: on another error the host-key lookup runs and reports it.
func hasHostKeyToken(store storage.Store, a auth.AuthArguments) bool {
	oauthArgument, err := a.ToOAuthArgument()
	if err != nil {
		return false
	}
	_, err = store.Lookup(oauthArgument.GetCacheKey())
	return !errors.Is(err, storage.ErrNotFound)
}

// resolveNoArgsToken resolves a profile or host when `auth token` is invoked
// with no explicit profile, host, or positional arguments. It checks environment
// variables first, then falls back to interactive profile selection or a clear
// non-interactive error.
//
// Returns the resolved profile name and profile (if any). The host and related
// fields on authArgs are updated in place when resolved via environment variables.
func resolveNoArgsToken(ctx context.Context, profiler profile.Profiler, authArgs *auth.AuthArguments, openStore func(context.Context) (storage.Store, storage.StorageMode, error), timeout time.Duration) (string, *profile.Profile, error) {
	// Step 1: Try DATABRICKS_HOST env var (highest priority).
	if envHost := env.Get(ctx, "DATABRICKS_HOST"); envHost != "" {
		authArgs.Host = envHost
		if v := env.Get(ctx, "DATABRICKS_ACCOUNT_ID"); v != "" {
			authArgs.AccountID = v
		}
		if v := env.Get(ctx, "DATABRICKS_WORKSPACE_ID"); v != "" {
			authArgs.WorkspaceID = v
		}
		return "", nil, nil
	}

	// Step 2: Try DATABRICKS_CONFIG_PROFILE env var.
	if envProfile := env.Get(ctx, "DATABRICKS_CONFIG_PROFILE"); envProfile != "" {
		p, err := loadProfileByName(ctx, envProfile, profiler)
		if err != nil {
			return "", nil, err
		}
		return envProfile, p, nil
	}

	// Step 2.5: Try [__settings__].default_profile from the config file.
	// default_profile is advisory: if it points at a profile that no longer
	// exists, fall through to the interactive picker rather than erroring.
	if defaultProfile := databrickscfg.ResolveDefaultProfile(ctx); defaultProfile != "" {
		p, err := loadProfileByName(ctx, defaultProfile, profiler)
		if err != nil {
			log.Warnf(ctx, "default_profile %q not loadable: %v", defaultProfile, err)
		} else if p != nil {
			return defaultProfile, p, nil
		}
	}

	// Step 3: No env vars resolved. Load all profiles for interactive selection
	// or non-interactive error.
	allProfiles, err := profiler.LoadProfiles(ctx, profile.MatchAllProfiles)
	if err != nil && !errors.Is(err, profile.ErrNoConfiguration) {
		return "", nil, err
	}

	if !cmdio.IsPromptSupported(ctx) {
		if len(allProfiles) > 0 {
			return "", nil, errors.New("no profile specified. Use --profile <name> to specify which profile to use")
		}
		return "", nil, errors.New("no profiles configured. Run 'databricks auth login' to create a profile")
	}

	// Interactive: show profile picker.
	currentDefault, _ := databrickscfg.GetDefaultProfile(ctx, env.Get(ctx, "DATABRICKS_CONFIG_FILE"))
	result, selectedName, err := pickAuthProfile(ctx, allProfiles, profilePickerOptions{
		Label:         "Select a profile",
		Default:       currentDefault,
		IncludeExtras: true,
	})
	if err != nil {
		return "", nil, err
	}
	switch result {
	case profilePickerEnterHost:
		// Fall through — setHostAndAccountId will prompt for the host.
		return "", nil, nil
	case profilePickerCreateNew:
		tokenStore, mode, err := openStore(ctx)
		if err != nil {
			return "", nil, err
		}
		return runInlineLogin(ctx, profiler, tokenStore, mode, timeout)
	default:
		p, err := loadProfileByName(ctx, selectedName, profiler)
		if err != nil {
			return "", nil, err
		}
		return selectedName, p, nil
	}
}

// runInlineLogin runs a minimal interactive login flow: prompts for a profile
// name and host, performs the OAuth challenge, saves the profile to
// .databrickscfg, and returns the new profile name and profile. It rejects
// the names of existing sections so that it cannot log in to an existing
// profile.
func runInlineLogin(ctx context.Context, profiler profile.Profiler, tokenStore storage.Store, mode storage.StorageMode, timeout time.Duration) (string, *profile.Profile, error) {
	takenNames, err := databrickscfg.GetSectionNames(ctx, env.Get(ctx, "DATABRICKS_CONFIG_FILE"))
	if err != nil {
		return "", nil, err
	}
	profileName, err := promptForProfile(ctx, "DEFAULT", takenNames)
	if err != nil {
		return "", nil, err
	}

	loginArgs := &auth.AuthArguments{}

	err = setHostAndAccountId(ctx, nil, loginArgs, nil)
	if err != nil {
		return "", nil, err
	}

	loginArgs.Profile = profileName

	oauthArgument, err := loginArgs.ToOAuthArgument()
	if err != nil {
		return "", nil, err
	}
	persistentAuthOpts := []u2m.PersistentAuthOption{
		u2m.WithOAuthArgument(oauthArgument),
		u2m.WithBrowser(func(url string) error { return browser.Open(ctx, url) }),
	}

	// Challenge uses the context passed to NewPersistentAuth, so the timeout
	// must be set before it.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	persistentAuth, err := u2m.NewPersistentAuth(ctx, persistentAuthOpts...)
	if err != nil {
		return "", nil, err
	}
	defer persistentAuth.Close()

	token, err := persistentAuth.Challenge()
	if err != nil {
		return "", nil, err
	}

	// The section may have been created during the OAuth wait, after the
	// taken names were read.
	clearKeys := oauthLoginClearKeys()
	clearKeys = append(clearKeys, databrickscfg.ExperimentalIsUnifiedHostKey)

	err = databrickscfg.SaveToProfile(ctx, &config.Config{
		Profile:     profileName,
		Host:        loginArgs.Host,
		AuthType:    authTypeDatabricksCLI,
		AccountID:   loginArgs.AccountID,
		WorkspaceID: loginArgs.WorkspaceID,
		ConfigFile:  env.Get(ctx, "DATABRICKS_CONFIG_FILE"),
	}, clearKeys...)
	if err != nil {
		return "", nil, err
	}
	if err := storeLoginToken(ctx, tokenStore, mode, oauthArgument, token); err != nil {
		return "", nil, err
	}

	cmdio.LogString(ctx, fmt.Sprintf("Profile %s was successfully saved", profileName))

	p, err := loadProfileByName(ctx, profileName, profiler)
	if err != nil {
		return "", nil, err
	}
	return profileName, p, nil
}

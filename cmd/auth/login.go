package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/databricks/cli/libs/aitools/autoinstall"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/landing/cards"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/browser"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/cfgpickers"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/config/experimental/auth/authconv"
	"github.com/spf13/cobra"
	"golang.org/x/oauth2"
)

// promptForProfile prompts for a profile name, rejecting the names in
// takenNames. A taken defaultValue is not suggested.
func promptForProfile(ctx context.Context, defaultValue string, takenNames []string) (string, error) {
	if !cmdio.IsPromptSupported(ctx) {
		return "", nil
	}

	label := "Databricks profile name"
	if slices.Contains(takenNames, defaultValue) {
		defaultValue = ""
	} else {
		label += " [" + defaultValue + "]"
	}
	result, err := cmdio.RunPrompt(ctx, cmdio.PromptOptions{
		Label: label,
		Validate: func(input string) error {
			input = strings.TrimSpace(input)
			if input == "" {
				input = defaultValue
			}
			if input == "" {
				return errors.New("profile name is required")
			}
			// Fail here rather than after the OAuth flow, in SaveToProfile.
			if err := databrickscfg.ValidateProfileName(input); err != nil {
				return err
			}
			if err := validateLoginProfileName(input); err != nil {
				return err
			}
			if slices.Contains(takenNames, input) {
				return fmt.Errorf("profile %s already exists. Choose a different name, or rerun with --profile %s to use it", input, input)
			}
			return nil
		},
	})
	result = strings.TrimSpace(result)
	if result == "" {
		return defaultValue, err
	}
	return result, err
}

const (
	minimalDbConnectVersion = "13.1"
	defaultTimeout          = 1 * time.Hour
	authTypeDatabricksCLI   = "databricks-cli"
	discoveryFallbackTip    = "\n\nTip: you can specify a workspace directly with: databricks auth login --host <url>"
	// discoveryHostEnvVar overrides the default https://login.databricks.com
	// host used by the discovery login flow. Intended for testing and
	// development against non-production environments.
	discoveryHostEnvVar = "DATABRICKS_DISCOVERY_HOST"
)

// discoveryErr wraps an error (or creates a new one) and appends the
// discovery fallback tip so users know they can bypass login.databricks.com.
func discoveryErr(msg string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w%s", msg, err, discoveryFallbackTip)
	}
	return fmt.Errorf("%s%s", msg, discoveryFallbackTip)
}

type discoveryPersistentAuth interface {
	Challenge() (*oauth2.Token, error)
	Close() error
}

// discoveryClient abstracts the external dependencies of discoveryLogin so
// they can be replaced in tests without package-level variable mutation.
type discoveryClient interface {
	NewOAuthArgument(profileName string) (*u2m.BasicDiscoveryOAuthArgument, error)
	NewPersistentAuth(ctx context.Context, opts ...u2m.PersistentAuthOption) (discoveryPersistentAuth, error)
	HostAccountID(ctx context.Context, host string) (accountID, discoveryURL string, err error)
	IntrospectToken(ctx context.Context, host, accessToken string) (*auth.IntrospectionResult, error)
}

type defaultDiscoveryClient struct{}

func (d *defaultDiscoveryClient) NewOAuthArgument(profileName string) (*u2m.BasicDiscoveryOAuthArgument, error) {
	return u2m.NewBasicDiscoveryOAuthArgument(profileName)
}

func (d *defaultDiscoveryClient) NewPersistentAuth(ctx context.Context, opts ...u2m.PersistentAuthOption) (discoveryPersistentAuth, error) {
	return u2m.NewPersistentAuth(ctx, opts...)
}

// spogMetadataFetchTimeout bounds the SPOG host metadata fetch, retries included.
var spogMetadataFetchTimeout = 15 * time.Second

// HostAccountID returns the account ID and discovery URL from the host's own
// metadata. No account ID is passed in: the SDK would fill it into templated
// discovery URLs, so they would match any account.
//
// A failed fetch is an error rather than empty metadata: a timeout or 5xx isn't
// evidence that the host isn't a SPOG host. It uses the SDK's fetch rather
// than the CLI's caching resolver, which hides the cause of a failure (a 404
// and a 503 look the same) and skips a host that failed in the last minute,
// so the login would fail after the browser step without trying again.
func (d *defaultDiscoveryClient) HostAccountID(ctx context.Context, host string) (accountID, discoveryURL string, err error) {
	cfg := &config.Config{
		Host:               host,
		HTTPTimeoutSeconds: 5,
		Loaders:            discoveryLoginHostLoaders,
	}
	fetchCtx, cancel := context.WithTimeout(ctx, spogMetadataFetchTimeout)
	defer cancel()
	var metadataErr error
	cfg.HostMetadataResolver = func(_ context.Context, host string) (*config.HostMetadata, error) {
		meta, err := cfg.DefaultHostMetadataResolver()(fetchCtx, host)
		switch {
		case err != nil && ctx.Err() == nil && errors.Is(fetchCtx.Err(), context.DeadlineExceeded):
			metadataErr = fmt.Errorf("fetching the host's metadata timed out after %s", spogMetadataFetchTimeout)
		case err != nil:
			metadataErr = err
		}
		if metadataErr != nil {
			return nil, nil //nolint:nilerr // the login fails on metadataErr, so the SDK mustn't log that it falls back to the user config
		}
		return meta, nil
	}
	if err := cfg.EnsureResolved(); err != nil {
		return "", "", err
	}
	if metadataErr != nil {
		return "", "", metadataErr
	}
	return cfg.AccountID, cfg.DiscoveryURL, nil
}

func (d *defaultDiscoveryClient) IntrospectToken(ctx context.Context, host, accessToken string) (*auth.IntrospectionResult, error) {
	return auth.IntrospectToken(ctx, host, accessToken, nil)
}

// storeLoginToken persists a token after login has finished any optional
// profile update.
func storeLoginToken(ctx context.Context, tokenStore storage.Store, mode storage.StorageMode, arg u2m.OAuthArgument, token *oauth2.Token) error {
	tokenStore = storage.WrapForOAuthArgument(ctx, tokenStore, mode, arg)
	key := arg.GetCacheKey()
	if err := tokenStore.Put(key, storage.Entry{Token: token}); err != nil {
		// This includes storage.ErrAccessTokenNotStored, which a refresh treats
		// as stored: a failed login can be run again, while a refresh has to
		// keep the refresh token that the server just replaced.
		storeErr := fmt.Errorf("store token: %w", err)
		// The profile is already saved, but the old token may still be present.
		// Delete it so later commands cannot use it with the updated profile.
		if deleteErr := tokenStore.Delete(key); deleteErr != nil {
			return errors.Join(storeErr, fmt.Errorf("delete stale token: %w", deleteErr))
		}
		return storeErr
	}
	storage.PinSecureMode(ctx, mode, storage.StorageModeUnknown)
	return nil
}

func newLoginCommand(authArguments *auth.AuthArguments) *cobra.Command {
	defaultConfigPath := "~/.databrickscfg"
	if runtime.GOOS == "windows" {
		defaultConfigPath = "%USERPROFILE%\\.databrickscfg"
	}
	cmd := &cobra.Command{
		Use:   "login [PROFILE]",
		Short: "Log into a Databricks workspace or account",
		Long: fmt.Sprintf(`Log into a Databricks workspace or account.

This command authenticates via OAuth in the browser and saves the result
to a configuration profile (in %s by default). Other Databricks CLI
commands and SDKs can use this profile via the --profile flag. For more
information, see:
  AWS: https://docs.databricks.com/dev-tools/auth/index.html
  Azure: https://learn.microsoft.com/azure/databricks/dev-tools/auth
  GCP: https://docs.gcp.databricks.com/dev-tools/auth/index.html

If no host is provided, the CLI opens login.databricks.com where you can
authenticate and select a workspace.

On a machine that cannot open a browser, use --use-device-code to approve
the login in a browser on another device. Device code login is in Beta and
may change without notice.

The positional argument is resolved as a profile name first. If no profile
with that name exists and the argument looks like a URL, it is used as a
host. The positional argument cannot be combined with --host or --profile;
use the flags directly to specify both.

The host URL may include query parameters to set the workspace and account ID:

  databricks auth login --host "https://<host>?w=<workspace_id>&account_id=<id>"

The workspace ID may be passed as ?w= (preferred), ?o= (legacy), or
?workspace_id=. Note: URLs containing "?" must be quoted to prevent shell
interpretation.

If a profile with the given name already exists, it is updated. Otherwise
a new profile is created.
`, defaultConfigPath),
	}

	var loginTimeout time.Duration
	var configureCluster bool
	var configureServerless bool
	var skipWorkspace bool
	var scopes string
	var groupID string
	var clearGroupID bool
	var clientID string
	var resources []string
	var useDeviceCode bool
	var userCode string
	var confirmationCode string
	cmd.Flags().DurationVar(&loginTimeout, "timeout", defaultTimeout,
		"Timeout for completing login challenge in the browser")
	cmd.Flags().BoolVar(&configureCluster, "configure-cluster", false,
		"Prompts to configure cluster")
	cmd.Flags().BoolVar(&configureServerless, "configure-serverless", false,
		"Prompts to configure serverless")
	cmd.Flags().BoolVar(&skipWorkspace, "skip-workspace", false,
		"Skip workspace selection for account-level access")
	cmd.Flags().StringVar(&scopes, "scopes", "",
		"Comma-separated list of OAuth scopes to request (defaults to 'all-apis')")
	cmd.Flags().StringVar(&groupID, "group-id", "",
		"ID of the Databricks group whose role to assume")
	cmd.Flags().BoolVar(&clearGroupID, "clear-group-id", false,
		"Clear the saved group ID and log in with normal user permissions")
	// Group login stays hidden until identity reporting supports group principals.
	_ = cmd.Flags().MarkHidden("group-id")
	_ = cmd.Flags().MarkHidden("clear-group-id")
	cmd.Flags().StringVar(&clientID, "client-id", "",
		"OAuth client ID to use for U2M authentication")
	cmd.Flags().StringArrayVar(&resources, "resource", nil,
		"RFC 8707 resource indicator to scope the login to (repeatable). Requires --host.")
	cmd.Flags().BoolVar(&useDeviceCode, "use-device-code", false,
		"*Beta* Log in with a device code, using a browser on another device")
	// The non-interactive device code login tells the user to rerun the
	// command with these flags, which completes the login. Hidden because only
	// that rerun uses them.
	cmd.Flags().StringVar(&userCode, "user-code", "",
		"User code of the device code login to complete")
	cmd.Flags().StringVar(&confirmationCode, "confirmation-code", "",
		"Confirmation code that completes a device code login")
	cmd.Flags().MarkHidden("user-code")
	cmd.Flags().MarkHidden("confirmation-code")

	cmd.PreRunE = profileHostConflictCheck

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		profileName := cmd.Flag("profile").Value.String()
		groupIDChanged := cmd.Flags().Changed("group-id")
		if groupIDChanged && clearGroupID {
			return errors.New("--group-id and --clear-group-id cannot be used together")
		}
		groupID = strings.TrimSpace(groupID)
		if groupIDChanged && groupID == "" {
			return errors.New("--group-id cannot be empty")
		}

		// Cluster and Serverless are mutually exclusive.
		if configureCluster && configureServerless {
			return errors.New("please either configure serverless or cluster, not both")
		}

		// The positional argument is a shorthand that resolves to either a
		// profile or a host. It cannot be combined with explicit flags.
		// Use "databricks auth login --host X --profile Y" instead.
		if len(args) > 0 && (authArguments.Host != "" || profileName != "") {
			return fmt.Errorf("argument %q cannot be combined with --host or --profile. Use the --host and --profile flags instead", args[0])
		}
		if len(args) == 1 {
			resolvedProfile, resolvedHost, err := resolvePositionalArg(ctx, args[0], profile.DefaultProfiler)
			if err != nil {
				return err
			}
			if resolvedProfile != "" {
				profileName = resolvedProfile
				args = nil
			} else {
				authArguments.Host = resolvedHost
				args = nil
			}
		}

		// setHostAndAccountId normalizes the host only after the keyring probe and the
		// profile name prompt, so reject an invalid host before them. Only trim
		// it here: an account ID from the query params would make the prompt
		// suggest ACCOUNT-<id> for a workspace login.
		if authArguments.Host != "" {
			if err := normalizeLoginHost(&auth.AuthArguments{Host: authArguments.Host}); err != nil {
				return err
			}
			authArguments.Host = strings.TrimSpace(authArguments.Host)
		}

		if err := validateDeviceCodeCompletionFlags(cmd); err != nil {
			return err
		}
		completeLogin := cmd.Flags().Changed("confirmation-code")
		// Device code login reads the confirmation code from stdin. When stdin
		// is not a terminal, e.g. when an AI agent runs the login as a one-off
		// command, nobody can type the code in. The non-interactive login then
		// stores the device code, and a rerun of the command with --user-code
		// and --confirmation-code completes the login. Neither step prompts
		// for the profile or the host.
		var nonInteractive bool
		if useDeviceCode {
			if err := validateDeviceCodeLogin(cmd); err != nil {
				return err
			}
			nonInteractive = completeLogin || !cmdio.IsInputTTY(ctx)
			if nonInteractive && configureCluster {
				return errDeviceCodeNonInteractiveCluster
			}
		}
		// Before the profile picker and the profile name prompt set the name.
		asksAboutAITools := loginAsksAboutAITools(profileName, nonInteractive)

		// Resolve the cache before the browser step so an unavailable
		// keyring surfaces here rather than after OAuth. The probe also
		// triggers the OS unlock prompt, which the user can answer during
		// OAuth. Run after input validation so trivially-invalid commands
		// fail without probing.
		tokenStore, mode, err := storage.ResolveStoreForLogin(ctx, "")
		if err != nil {
			return err
		}

		// When interactive and nothing was specified, show a picker that lets
		// the user re-login to an existing profile, create a new one, or enter
		// a host URL. With no profiles configured the picker still shows the
		// two action entries so the user can choose between web-based discovery
		// (Create a new profile) and a manual host URL. Device code login skips
		// discovery, so its "Create a new profile" asks for the host after the
		// profile name.
		var takenProfileNames []string
		if profileName == "" && authArguments.Host == "" && len(args) == 0 && cmdio.IsPromptSupported(ctx) && !nonInteractive {
			matchProfiles := profile.MatchAllProfiles
			if useDeviceCode {
				matchProfiles = matchDeviceCodeProfiles(clearGroupID)
			}
			allProfiles, err := profile.DefaultProfiler.LoadProfiles(ctx, matchProfiles)
			if err != nil && !errors.Is(err, profile.ErrNoConfiguration) {
				return err
			}
			label := "Select a profile"
			if len(allProfiles) == 0 {
				label = "How would you like to log in?"
			}
			currentDefault, _ := databrickscfg.GetDefaultProfile(ctx, env.Get(ctx, "DATABRICKS_CONFIG_FILE"))
			result, selected, err := pickAuthProfile(ctx, allProfiles, profilePickerOptions{
				Label:         label,
				Default:       currentDefault,
				IncludeExtras: true,
			})
			if err != nil {
				return err
			}
			switch result {
			case profilePickerProfile:
				profileName = selected
			case profilePickerEnterHost:
				host, err := promptForHost(ctx)
				if err != nil {
					return err
				}
				authArguments.Host = host
			case profilePickerCreateNew:
				// Reject the names of existing profiles, including those the
				// picker hid and sections without a host, so that the profile
				// name prompt below cannot log in to an existing profile and
				// reuse its host or keys.
				takenProfileNames, err = databrickscfg.GetSectionNames(ctx, env.Get(ctx, "DATABRICKS_CONFIG_FILE"))
				if err != nil {
					return err
				}
			}
		}

		// If --skip-workspace is set and we already know the host, eagerly run
		// URL-param extraction and host discovery so getProfileName can suggest
		// ACCOUNT-<account-id> as the default name. Without this, AccountID is
		// only populated by setHostAndAccountId further down, which runs after
		// the profile-name prompt.
		if skipWorkspace && profileName == "" && authArguments.Host != "" && authArguments.AccountID == "" {
			if err := normalizeLoginHost(authArguments); err != nil {
				return err
			}
			runHostDiscovery(ctx, authArguments)
		}

		// If the user has not specified a profile name, prompt for one. Without
		// a profile, the non-interactive login stores the token under the host.
		if profileName == "" && !nonInteractive {
			var err error
			profileName = getProfileName(authArguments)
			if profileName == "" {
				profileName = "DEFAULT"
			}
			profileName, err = promptForProfile(ctx, profileName, takenProfileNames)
			if err != nil {
				return err
			}
		}
		if err := validateLoginProfileName(profileName); err != nil {
			return err
		}
		// A login that saves the profile DATABRICKS_CONFIG_PROFILE names counts
		// as naming it. The login itself does not read the variable, so only
		// the profile the picker or the name prompt set is compared with it.
		if envProfile := env.Get(ctx, "DATABRICKS_CONFIG_PROFILE"); envProfile != "" && profileName == envProfile {
			asksAboutAITools = false
		}

		// Load parameters from the existing profile if any.
		existingProfile, err := loadProfileByName(ctx, profileName, profile.DefaultProfiler)
		if err != nil {
			return err
		}
		if !groupIDChanged && !clearGroupID {
			groupID = u2mGroupIDFromProfile(existingProfile)
		}
		if useDeviceCode && groupID != "" {
			return fmt.Errorf("--use-device-code cannot be used with profile %s because it sets group_id. Log in without --use-device-code, or use --clear-group-id", profileName)
		}
		if clientID == "" {
			clientID = u2mClientIDFromProfile(existingProfile)
		}
		if len(resources) == 0 {
			resources = u2mResourcesFromProfile(existingProfile)
			// Device code login cannot scope the token to these resources, so
			// the profile would claim a scoping its token does not have.
			if useDeviceCode && len(resources) > 0 {
				return fmt.Errorf("--use-device-code cannot be used with profile %s because its login is scoped to resources. Log in without --use-device-code", profileName)
			}
		}

		// The non-interactive login cannot answer the host prompt of setHostAndAccountId.
		if nonInteractive && shouldUseDiscovery(authArguments.Host, args, existingProfile) {
			return errDeviceCodeNeedsHost
		}

		// If no host is available from any source, use the discovery flow
		// via login.databricks.com. Discovery opens a browser on this machine,
		// and device code login is meant for machines without one, so it skips
		// discovery and setHostAndAccountId resolves the host instead.
		if !useDeviceCode && shouldUseDiscovery(authArguments.Host, args, existingProfile) {
			if err := validateDiscoveryFlagCompatibility(cmd); err != nil {
				return err
			}
			err = discoveryLogin(ctx, discoveryLoginInputs{
				dc:              &defaultDiscoveryClient{},
				profileName:     profileName,
				timeout:         loginTimeout,
				scopes:          scopes,
				groupID:         groupID,
				clientID:        clientID,
				existingProfile: existingProfile,
				browserFunc:     getBrowserFunc(cmd),
				tokenStore:      tokenStore,
				mode:            mode,
			})
			if err != nil {
				return err
			}
			// discoveryLogin printed that the profile was saved.
			if asksAboutAITools {
				askAboutAITools(cmd, profileName)
			}
			return nil
		}

		err = setHostAndAccountId(ctx, existingProfile, authArguments, args)
		if err != nil {
			return err
		}

		authArguments.Profile = profileName

		var scopesList []string
		switch {
		case scopes != "":
			// Explicit --scopes flag takes precedence.
			scopesList = splitScopes(scopes)
		case existingProfile != nil && existingProfile.Scopes != "":
			// Preserve scopes from the existing profile so re-login
			// uses the same scopes the user previously configured.
			scopesList = splitScopes(existingProfile.Scopes)
		}

		oauthArgument, err := authArguments.ToOAuthArgument()
		if err != nil {
			return err
		}
		persistentAuthOpts := []u2m.PersistentAuthOption{
			u2m.WithOAuthArgument(oauthArgument),
			u2m.WithBrowser(getBrowserFunc(cmd)),
		}
		if !useDeviceCode && !nonInteractive && !completeLogin {
			workspace := isWorkspaceLogin(oauthArgument, authArguments, existingProfile, skipWorkspace, resources, profileName)
			persistentAuthOpts = append(persistentAuthOpts, landingPageOptions(ctx, profileName, realWorkspaceID(authArguments.WorkspaceID), workspace)...)
		}
		if clientID != "" {
			persistentAuthOpts = append(persistentAuthOpts, u2m.WithClientID(clientID))
		}
		if len(scopesList) > 0 {
			persistentAuthOpts = append(persistentAuthOpts, u2m.WithScopes(scopesList))
		}
		if len(resources) > 0 {
			persistentAuthOpts = append(persistentAuthOpts, u2m.WithResources(resources))
		}
		if groupID != "" {
			persistentAuthOpts = append(persistentAuthOpts, u2m.WithGroupID(groupID))
		}
		// Apply timeout before creating PersistentAuth so Challenge() respects it.
		ctx, cancel := context.WithTimeout(ctx, loginTimeout)
		defer cancel()

		persistentAuth, err := u2m.NewPersistentAuth(ctx, persistentAuthOpts...)
		if err != nil {
			return err
		}
		defer persistentAuth.Close()

		nonInteractiveLogin := nonInteractiveDeviceCodeLogin{
			persistentAuth: persistentAuth,
			tokenStore:     tokenStore,
			key:            pendingLoginKey(oauthArgument.GetCacheKey()),
			profile:        profileName,
			host:           (&config.Config{Host: authArguments.Host}).CanonicalHostName(),
			accountID:      oauthAccountID(oauthArgument),
			clientID:       clientID,
			scopes:         slices.Sorted(slices.Values(scopesList)),
		}
		var token *oauth2.Token
		switch {
		case completeLogin:
			token, err = nonInteractiveLogin.complete(ctx, userCode, confirmationCode)
		case nonInteractive:
			return nonInteractiveLogin.start(ctx)
		case useDeviceCode:
			token, err = deviceCodeLogin(ctx, persistentAuth)
		default:
			token, err = persistentAuth.Challenge()
		}
		if err != nil {
			return err
		}
		tokenSource := oauth2.StaticTokenSource(token)

		// At this point, an OAuth token has been successfully minted. The rest of
		// the command focuses on:
		// 1. Workspace selection for SPOG hosts (best-effort);
		// 2. Configuring cluster and serverless;
		// 3. Saving the profile.

		if shouldPromptWorkspace(authArguments, existingProfile, skipWorkspace) {
			// The non-interactive login never prompts, even when its second
			// step runs in a terminal.
			if nonInteractive {
				cmdio.LogString(ctx, workspaceIDHint)
			} else {
				wsID, wsErr := promptForWorkspaceSelection(ctx, authArguments, tokenSource)
				if wsErr != nil {
					log.Warnf(ctx, "Workspace selection failed: %v", wsErr)
				} else if wsID != "" {
					authArguments.WorkspaceID = wsID
				}
				// If wsID is empty, the user picked "Skip" — leave WorkspaceID empty.
				// SaveToProfile omits the workspace_id key entirely for account-level
				// profiles; MatchAccountProfiles treats absent workspace_id the same
				// as the legacy "none" sentinel.
			}
		}

		var clusterID, serverlessComputeID string

		// Keys to explicitly remove from the profile. OAuth login always
		// clears incompatible credential fields (PAT, basic auth, M2M) and
		// the deprecated experimental_is_unified_host key (routing now comes
		// from .well-known discovery, so stale values would be misleading).
		clearKeys := oauthLoginClearKeys()
		clearKeys = append(clearKeys, databrickscfg.ExperimentalIsUnifiedHostKey)

		switch {
		case configureCluster:
			// Create a workspace client to list clusters for interactive selection.
			// We use a custom CredentialsStrategy that wraps the token we just minted,
			// avoiding the need to spawn a child CLI process (which AuthType "databricks-cli" does).
			w, err := databricks.NewWorkspaceClient(&databricks.Config{
				Host:        authArguments.Host,
				AccountID:   authArguments.AccountID,
				WorkspaceID: authArguments.WorkspaceID,
				Credentials: config.NewTokenSourceStrategy("login-token", authconv.AuthTokenSource(tokenSource)),
			})
			if err != nil {
				return err
			}
			clusterID, err = cfgpickers.AskForCluster(ctx, w,
				cfgpickers.WithDatabricksConnect(minimalDbConnectVersion))
			if err != nil {
				return err
			}
			// Cluster and serverless are mutually exclusive.
			clearKeys = append(clearKeys, "serverless_compute_id")
		case configureServerless:
			serverlessComputeID = "auto"
			// Cluster and serverless are mutually exclusive.
			clearKeys = append(clearKeys, "cluster_id")
		default:
			// Neither flag: preserve both from existing profile via merge semantics.
		}

		if profileName != "" {
			// experimental_is_unified_host is no longer written to new profiles.
			// Routing now comes from .well-known discovery; stale keys on existing
			// profiles are cleaned up via clearKeys above.
			err := databrickscfg.SaveToProfile(ctx, &config.Config{
				Profile:             profileName,
				Host:                authArguments.Host,
				AuthType:            authTypeDatabricksCLI,
				AccountID:           authArguments.AccountID,
				WorkspaceID:         authArguments.WorkspaceID,
				ClusterID:           clusterID,
				ConfigFile:          env.Get(ctx, "DATABRICKS_CONFIG_FILE"),
				ServerlessComputeID: serverlessComputeID,
				Scopes:              scopesList,
				GroupID:             groupID,
				ClientID:            clientID,
			}, clearKeys...)
			if err != nil {
				return err
			}
			// TODO: resources is not supported in the SDK yet. This function is
			// a short-cut to add the property to the profile until it is supported
			// in the SDK.
			if err := databrickscfg.SaveResourcesToProfile(ctx, profileName, env.Get(ctx, "DATABRICKS_CONFIG_FILE"), resources); err != nil {
				return err
			}
		}

		if err := storeLoginToken(ctx, tokenStore, mode, oauthArgument, token); err != nil {
			return err
		}
		if profileName != "" {
			cmdio.LogString(ctx, fmt.Sprintf("Profile %s was successfully saved", profileName))
			if asksAboutAITools {
				askAboutAITools(cmd, profileName)
			}
		}

		return nil
	}

	return cmd
}

// loginAsksAboutAITools reports whether a login asks about installing
// Databricks AI tools after it saved the profile, given namedProfile, the
// profile that the command named with --profile or with a positional argument
// that resolved to one. Only a login that named no profile asks. The
// non-interactive device code login never asks. A login that saves the
// profile DATABRICKS_CONFIG_PROFILE names does not ask either; the caller
// checks that once the login has its profile name.
func loginAsksAboutAITools(namedProfile string, nonInteractive bool) bool {
	return namedProfile == "" && !nonInteractive
}

// askAboutAITools asks the user about installing Databricks AI tools, where
// that question applies. A login that showed it uploads its telemetry with
// profile, the profile it saved (see autoinstall.AskAtLogin). It never fails.
func askAboutAITools(cmd *cobra.Command, profile string) {
	if autoinstall.AskAtLogin != nil {
		autoinstall.AskAtLogin(cmd, profile)
	}
}

// shouldPromptWorkspace reports whether the login flow should ask the user to
// pick a workspace. We prompt when we have an account_id but no workspace_id
// and the user did not pass --skip-workspace, with two exceptions:
//   - Classic account console hosts (accounts.*) serve only account-level
//     APIs, so a selected workspace_id would be unusable against that host
//     and only misleads later commands.
//   - Re-login into an existing profile that's already account-only for the
//     SAME account (account_id matches and workspace_id is absent or the
//     legacy "none" sentinel) honors the user's prior "skip" choice instead
//     of re-prompting on every login. We require the account_id to match so
//     reusing a profile name against a different account still gets the
//     workspace prompt.
func shouldPromptWorkspace(authArguments *auth.AuthArguments, existingProfile *profile.Profile, skipWorkspace bool) bool {
	if authArguments.AccountID == "" || authArguments.WorkspaceID != "" || skipWorkspace {
		return false
	}
	if auth.IsClassicAccountHost((&config.Config{Host: authArguments.Host}).CanonicalHostName()) {
		return false
	}
	if existingProfile != nil &&
		existingProfile.AccountID == authArguments.AccountID &&
		(existingProfile.WorkspaceID == "" || existingProfile.WorkspaceID == profile.WorkspaceIDNone) {
		return false
	}
	return true
}

var errInvalidHost = errors.New("invalid host")

const exampleHost = "https://<databricks-instance>.cloud.databricks.com"

// normalizeLoginHost strips the trailing slash and the query params from the
// host and moves the workspace and account ID query params into WorkspaceID and
// AccountID unless they are set.
// It fails if the host is not a URL with a hostname, e.g. for "/", "?o=123",
// "https://" or "https://my workspace.test", because login would then use discovery
// or DATABRICKS_HOST, connect to a host named "https", or fail later.
func normalizeLoginHost(authArguments *auth.AuthArguments) error {
	params, err := parseLoginHost(authArguments.Host)
	if err != nil {
		// The host may come from a profile or DATABRICKS_HOST, so say what
		// shape is expected.
		return fmt.Errorf("%w. Expected a URL like %s", err, exampleHost)
	}
	authArguments.Host = params.Host
	if authArguments.WorkspaceID == "" {
		authArguments.WorkspaceID = params.WorkspaceID
	}
	if authArguments.AccountID == "" {
		authArguments.AccountID = params.AccountID
	}
	return nil
}

// trimLoginHost drops the spaces around host and a trailing slash, as login
// does before it reads the query.
func trimLoginHost(host string) string {
	return strings.TrimSuffix(strings.TrimSpace(host), "/")
}

// parseLoginHost trims host and extracts its query params. It returns
// errInvalidHost if host is not a URL with a hostname.
func parseLoginHost(host string) (auth.HostParams, error) {
	// Extract query parameters from the host URL (?o=workspace_id, ?a=account_id).
	// URL params from explicit --host override stale profile values.
	params := auth.ExtractHostQueryParams(trimLoginHost(host))
	if !hasHostname(params.Host) {
		return auth.HostParams{}, fmt.Errorf("%w %q", errInvalidHost, host)
	}
	return params, nil
}

// hasHostname reports whether host, with or without a scheme, is an http or
// https URL with a hostname.
func hasHostname(host string) bool {
	u, err := url.Parse(withHTTPSScheme(host))
	return err == nil && isHTTPScheme(u.Scheme) && u.Hostname() != ""
}

// withHTTPSScheme returns host as an https URL when it has no http or https
// scheme: url.Parse can't read a host without one, e.g. "localhost:8080". A
// host with "//" has a scheme, possibly a malformed one like in
// "https//x.test", so it is returned as is.
func withHTTPSScheme(host string) string {
	if u, err := url.Parse(host); (err != nil || !isHTTPScheme(u.Scheme)) && !strings.Contains(host, "//") {
		return "https://" + host
	}
	return host
}

func isHTTPScheme(scheme string) bool {
	return scheme == "http" || scheme == "https"
}

// setHostAndAccountId sets the host and, for account and unified hosts, the
// account ID of authArguments.
//
// The host is taken in this precedence:
// 1. [HOST] (first positional argument) or --host flag. Error if both are specified.
// 2. Profile host, if available.
// 3. Prompt the user for the host.
//
// The account ID is taken in this precedence:
// 1. --account-id flag.
// 2. account-id from the specified profile, if available.
// 3. Prompt the user for the account-id.
func setHostAndAccountId(ctx context.Context, existingProfile *profile.Profile, authArguments *auth.AuthArguments, args []string) error {
	// If both [HOST] and --host are provided, return an error.
	host := authArguments.Host
	if len(args) > 0 && host != "" {
		return errors.New("please only provide a host as an argument or a flag, not both")
	}

	// If the chosen profile has a hostname and the user hasn't specified a host, infer the host from the profile.
	if host == "" {
		if len(args) > 0 {
			// If [HOST] is provided, set the host to the provided positional argument.
			authArguments.Host = args[0]
		} else if existingProfile != nil && existingProfile.Host != "" {
			// If neither [HOST] nor --host are provided, and the profile has a host, use it.
			authArguments.Host = existingProfile.Host
		} else {
			// If neither [HOST] nor --host are provided, and the profile does not have a host,
			// then prompt the user for a host.
			hostName, err := promptForHost(ctx)
			if err != nil {
				return err
			}
			authArguments.Host = hostName
		}
	}

	if err := normalizeLoginHost(authArguments); err != nil {
		return err
	}

	// Inherit workspace_id from the existing profile AFTER URL param extraction.
	// This ensures URL params (?o=...) take precedence over stale profile values,
	// while explicit CLI flags (--workspace-id) still win (already set on authArguments).
	if authArguments.WorkspaceID == "" && existingProfile != nil && existingProfile.WorkspaceID != "" {
		authArguments.WorkspaceID = existingProfile.WorkspaceID
	}

	// Call discovery to populate account_id/workspace_id from the host's
	// .well-known/databricks-config endpoint. This is best-effort: failures
	// are logged as warnings and never block login.
	runHostDiscovery(ctx, authArguments)

	if needsAccountIDPrompt(authArguments.Host, authArguments.DiscoveryURL) && authArguments.AccountID == "" {
		if existingProfile != nil && existingProfile.AccountID != "" {
			authArguments.AccountID = existingProfile.AccountID
		} else {
			accountId, err := promptForAccountID(ctx)
			if err != nil {
				return err
			}
			authArguments.AccountID = accountId
		}
	}

	return nil
}

// needsAccountIDPrompt reports whether the target host requires an account ID
// for OAuth URL construction. True for classic account hosts (accounts.*) and
// for unified hosts detected via account-scoped DiscoveryURL.
func needsAccountIDPrompt(host, discoveryURL string) bool {
	canonicalHost := (&config.Config{Host: host}).CanonicalHostName()
	if auth.IsClassicAccountHost(canonicalHost) {
		return true
	}
	return auth.HasUnifiedHostSignal(discoveryURL)
}

// runHostDiscovery calls EnsureResolved() with a temporary config to fetch
// .well-known/databricks-config from the host. Populates account_id and
// workspace_id from discovery if not already set.
func runHostDiscovery(ctx context.Context, authArguments *auth.AuthArguments) {
	// Use only ConfigAttributes (env vars + struct tags), skip config file
	// loading to avoid interference from existing profiles.
	runHostDiscoveryWithLoaders(ctx, authArguments, []config.Loader{config.ConfigAttributes})
}

// discoveryLoginHostLoaders skip routing env vars such as DATABRICKS_ACCOUNT_ID
// for hosts that came from a login.databricks.com login. The SDK fills
// account_id from host metadata only when it is empty, so an exported account
// ID would otherwise replace the account the user picked in the browser and
// stay in the saved profile.
var discoveryLoginHostLoaders = []config.Loader{databrickscfg.ResolveNonAuthFromEnv}

func runHostDiscoveryWithLoaders(ctx context.Context, authArguments *auth.AuthArguments, loaders []config.Loader) {
	if authArguments.Host == "" {
		return
	}

	cfg := &config.Config{
		Host:               authArguments.Host,
		AccountID:          authArguments.AccountID,
		WorkspaceID:        authArguments.WorkspaceID,
		HTTPTimeoutSeconds: 5,
		Loaders:            loaders,
	}

	err := cfg.EnsureResolved()
	if err != nil {
		log.Warnf(ctx, "Host metadata discovery failed: %v", err)
		return
	}

	if authArguments.AccountID == "" && cfg.AccountID != "" {
		authArguments.AccountID = cfg.AccountID
	}
	if authArguments.WorkspaceID == "" && cfg.WorkspaceID != "" {
		authArguments.WorkspaceID = cfg.WorkspaceID
	}
	if authArguments.DiscoveryURL == "" && cfg.DiscoveryURL != "" {
		authArguments.DiscoveryURL = cfg.DiscoveryURL
	}
}

// getProfileName returns the default profile name for a given host/account ID.
// If the account ID is provided, the profile name is "ACCOUNT-<account-id>".
// Otherwise, the profile name is the first part of the host URL.
func getProfileName(authArguments *auth.AuthArguments) string {
	if authArguments.AccountID != "" {
		return "ACCOUNT-" + authArguments.AccountID
	}
	host := strings.TrimPrefix(authArguments.Host, "https://")
	split := strings.Split(host, ".")
	return split[0]
}

func loadProfileByName(ctx context.Context, profileName string, profiler profile.Profiler) (*profile.Profile, error) {
	if profileName == "" {
		return nil, nil
	}

	if profiler == nil {
		return nil, errors.New("profiler cannot be nil")
	}

	profiles, err := profiler.LoadProfiles(ctx, profile.WithName(profileName))
	// Tolerate ErrNoConfiguration here, as we will write out a configuration as part of the login flow.
	if err != nil && !errors.Is(err, profile.ErrNoConfiguration) {
		return nil, err
	}

	if len(profiles) > 0 {
		// LoadProfiles returns only one profile per name, even with multiple profiles in the config file with the same name.
		return &profiles[0], nil
	}
	return nil, nil
}

// shouldUseDiscovery returns true if the discovery flow should be used
// (no host available from any source).
func shouldUseDiscovery(hostFlag string, args []string, existingProfile *profile.Profile) bool {
	if hostFlag != "" {
		return false
	}
	if len(args) > 0 {
		return false
	}
	if existingProfile != nil && existingProfile.Host != "" {
		return false
	}
	return true
}

// discoveryIncompatibleFlags lists flags that require --host and are incompatible
// with the discovery login flow via login.databricks.com.
var discoveryIncompatibleFlags = []string{
	"account-id",
	"workspace-id",
	"configure-cluster",
	"configure-serverless",
	// A resource indicator scopes the login to a protected resource on a
	// specific workspace's /oidc, which the login.databricks.com discovery
	// flow does not target.
	"resource",
}

// validateDiscoveryFlagCompatibility returns an error if any flags that require
// --host were explicitly set. These flags are meaningless in discovery mode
// and could lead to incorrect profile configuration.
func validateDiscoveryFlagCompatibility(cmd *cobra.Command) error {
	for _, name := range discoveryIncompatibleFlags {
		if cmd.Flag(name).Changed {
			return fmt.Errorf("--%s requires --host to be specified", name)
		}
	}
	return nil
}

// discoveryLoginInputs groups the dependencies of discoveryLogin.
// See https://google.github.io/styleguide/go/best-practices#option-structure.
type discoveryLoginInputs struct {
	dc              discoveryClient
	profileName     string
	timeout         time.Duration
	scopes          string
	groupID         string
	clientID        string
	existingProfile *profile.Profile
	browserFunc     func(string) error
	tokenStore      storage.Store
	mode            storage.StorageMode
}

func landingPageOptions(ctx context.Context, profileName, workspaceID string, workspace bool) []u2m.PersistentAuthOption {
	return []u2m.PersistentAuthOption{
		u2m.WithLandingPageProfile(profileName),
		u2m.WithLandingPageWorkspaceID(workspaceID),
		u2m.WithLandingPageCard(cards.Select(ctx, cards.Options{
			Profile:   profileName,
			Workspace: workspace,
		})),
	}
}

// realWorkspaceID returns id unless it is empty or the legacy "none" sentinel
// used by account-only profiles.
func realWorkspaceID(id string) string {
	if id == profile.WorkspaceIDNone {
		return ""
	}
	return id
}

// isWorkspaceLogin reports whether a browser OAuth login produces a saved
// workspace-capable profile, so account-only and resource-scoped logins do not
// suggest workspace-only commands on the callback landing page.
func isWorkspaceLogin(
	oauthArg u2m.OAuthArgument,
	authArgs *auth.AuthArguments,
	existingProfile *profile.Profile,
	skipWorkspace bool,
	resources []string,
	profileName string,
) bool {
	if profileName == "" || len(resources) > 0 {
		return false
	}
	switch oauthArg.(type) {
	case u2m.AccountOAuthArgument:
		return false
	case u2m.UnifiedOAuthArgument:
		return realWorkspaceID(authArgs.WorkspaceID) != "" || shouldPromptWorkspace(authArgs, existingProfile, skipWorkspace)
	default:
		return true
	}
}

// discoveryLogin runs the login.databricks.com discovery flow. The user
// authenticates in the browser and selects a workspace. The CLI receives the
// workspace host from the OAuth callback's iss parameter, or, for a workspace on
// a SPOG host, an account-level token with the selected workspace in
// target_workspace_id.
func discoveryLogin(ctx context.Context, in discoveryLoginInputs) error {
	arg, err := in.dc.NewOAuthArgument(in.profileName)
	if err != nil {
		return discoveryErr("setting up login.databricks.com", err)
	}

	scopesList := splitScopes(in.scopes)
	if len(scopesList) == 0 && in.existingProfile != nil && in.existingProfile.Scopes != "" {
		scopesList = splitScopes(in.existingProfile.Scopes)
	}

	opts := append([]u2m.PersistentAuthOption{
		u2m.WithOAuthArgument(arg),
		u2m.WithBrowser(in.browserFunc),
		u2m.WithDiscoveryLogin(),
	}, landingPageOptions(ctx, in.profileName, "", in.profileName != "")...)
	if in.clientID != "" {
		opts = append(opts, u2m.WithClientID(in.clientID))
	}
	if len(scopesList) > 0 {
		opts = append(opts, u2m.WithScopes(scopesList))
	}
	if in.groupID != "" {
		opts = append(opts, u2m.WithGroupID(in.groupID))
	}
	discoveryHost := env.Get(ctx, discoveryHostEnvVar)
	if discoveryHost != "" {
		opts = append(opts, u2m.WithDiscoveryHost(discoveryHost))
	}

	// The timeout is for the browser step only, so PersistentAuth gets it and
	// the steps after Challenge() keep the command's context.
	challengeCtx, cancel := context.WithTimeout(ctx, in.timeout)
	defer cancel()

	persistentAuth, err := in.dc.NewPersistentAuth(challengeCtx, opts...)
	if err != nil {
		return discoveryErr("setting up login.databricks.com", err)
	}
	defer persistentAuth.Close()

	displayHost := "login.databricks.com"
	if discoveryHost != "" {
		displayHost = discoveryHost
	}
	cmdio.LogString(ctx, fmt.Sprintf("Opening %s in your browser...", displayHost))
	tok, err := persistentAuth.Challenge()
	if err != nil {
		return discoveryErr("login via login.databricks.com failed", err)
	}

	discoveredHost := arg.GetDiscoveredHost()
	if discoveredHost == "" {
		return discoveryErr("login succeeded but no workspace host was discovered", nil)
	}

	host := discoveredHost
	var accountID, workspaceID string
	var tokenArg u2m.OAuthArgument = arg
	spogProfile, err := resolveSpogProfile(ctx, in.dc, arg)
	if err != nil {
		return discoveryErr("could not save a profile for the workspace picked in the browser", err)
	}
	if spogProfile != nil {
		// The login picked a workspace on a SPOG host and the token is
		// account-level, so the profile points at the account's SPOG host
		// rather than at the iss host.
		host, accountID, workspaceID = spogProfile.Host, spogProfile.AccountID, spogProfile.WorkspaceID
		// Store the token under the keys later commands look it up with.
		spogProfile.Profile = in.profileName
		tokenArg, err = spogProfile.ToOAuthArgument()
		if err != nil {
			return discoveryErr("setting up the account token", err)
		}
	} else {
		if origin, ok := httpsOrigin(discoveredHost); ok && auth.IsClassicAccountHost(origin) {
			// The accounts host only issues account-level tokens, and without
			// target_workspace_id there is no workspace to save them for.
			return discoveryErr("login returned the accounts host "+discoveredHost+" without a workspace", nil)
		}
		// Run host metadata discovery on the discovered host to detect SPOG hosts
		// and populate account_id/workspace_id. This ensures profiles created via
		// login.databricks.com have the same metadata as profiles created via the
		// regular --host login path.
		hostArgs := &auth.AuthArguments{Host: discoveredHost}
		runHostDiscoveryWithLoaders(ctx, hostArgs, discoveryLoginHostLoaders)
		accountID = hostArgs.AccountID
		workspaceID = hostArgs.WorkspaceID

		// Best-effort introspection as a fallback for workspace_id when host
		// metadata discovery didn't return it (e.g. classic workspace hosts).
		introspection, err := in.dc.IntrospectToken(ctx, discoveredHost, tok.AccessToken)
		if err != nil {
			log.Debugf(ctx, "token introspection failed (non-fatal): %v", err)
		} else {
			if workspaceID == "" {
				workspaceID = introspection.WorkspaceID
			}
			if accountID == "" {
				accountID = introspection.AccountID
			}
		}
	}

	if in.existingProfile != nil && in.existingProfile.AccountID != "" && accountID != "" &&
		!strings.EqualFold(in.existingProfile.AccountID, accountID) {
		log.Warnf(ctx, "detected account ID %q differs from existing profile account ID %q",
			accountID, in.existingProfile.AccountID)
	}

	configFile := env.Get(ctx, "DATABRICKS_CONFIG_FILE")
	clearKeys := oauthLoginClearKeys()
	// Any previous routing metadata (is_unified_host, cluster_id,
	// serverless_compute_id) from a prior login to a different host type must
	// be cleared so it doesn't leak into the new profile. account_id and
	// workspace_id are re-added from the values resolved above.
	clearKeys = append(
		clearKeys,
		"account_id",
		"workspace_id",
		databrickscfg.ExperimentalIsUnifiedHostKey,
		"cluster_id",
		"serverless_compute_id",
	)
	err = databrickscfg.SaveToProfile(ctx, &config.Config{
		Profile:     in.profileName,
		Host:        host,
		AuthType:    authTypeDatabricksCLI,
		AccountID:   accountID,
		WorkspaceID: workspaceID,
		Scopes:      scopesList,
		GroupID:     in.groupID,
		ConfigFile:  configFile,
		ClientID:    in.clientID,
	}, clearKeys...)
	if err != nil {
		if configFile != "" {
			return fmt.Errorf("saving profile %q to %s: %w", in.profileName, configFile, err)
		}
		return fmt.Errorf("saving profile %q: %w", in.profileName, err)
	}
	if err := storeLoginToken(ctx, in.tokenStore, in.mode, tokenArg, tok); err != nil {
		return err
	}

	cmdio.LogString(ctx, fmt.Sprintf("Profile %s was successfully saved", in.profileName))
	return nil
}

// resolveSpogProfile returns the profile for a login that picked a workspace on
// a SPOG host, or nil when the callback has no target_workspace_id: the token
// is then workspace-level and the profile is for the iss host. With
// target_workspace_id the token is account-level and only works on the SPOG
// host, so an unusable per_account_url is an error: a profile for the iss host
// couldn't run commands in the workspace the user picked, and saving one would
// overwrite the profile they had.
//
// The account comes from the per_account_url host's own metadata, which isn't
// checked against the token: the CLI treats access tokens as opaque, and
// nothing it can read without sending the token says which hosts belong to an
// account (the accounts host's metadata doesn't). So a tampered
// per_account_url whose host serves SPOG metadata isn't caught; verifying it
// needs an account-level token introspection endpoint. per_account_url only
// arrives on the state-checked callback the issuer redirects the browser to.
func resolveSpogProfile(ctx context.Context, dc discoveryClient, arg u2m.DiscoveryOAuthArgument) (*auth.AuthArguments, error) {
	rawWorkspaceID := arg.GetTargetWorkspaceID()
	if rawWorkspaceID == "" {
		return nil, nil
	}
	workspaceID, err := strconv.ParseInt(rawWorkspaceID, 10, 64)
	if err != nil || workspaceID <= 0 {
		return nil, fmt.Errorf("target_workspace_id %q is not a workspace ID", rawWorkspaceID)
	}
	host, err := validatePerAccountURL(arg.GetPerAccountURL())
	if err != nil {
		return nil, err
	}
	accountID, discoveryURL, err := dc.HostAccountID(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("reading the metadata of %s: %w", host, err)
	}
	if accountID == "" || !auth.HasUnifiedHostSignal(discoveryURL) {
		return nil, fmt.Errorf("%s is not a SPOG host", host)
	}
	return &auth.AuthArguments{
		Host:         host,
		AccountID:    accountID,
		WorkspaceID:  strconv.FormatInt(workspaceID, 10),
		DiscoveryURL: discoveryURL,
	}, nil
}

// validatePerAccountURL returns the origin of a per-account URL. Tampering with
// per_account_url doesn't stop the code from being redeemed for a real token
// at iss, and the profile then sends that token to the per_account_url host,
// so it must be https. An accounts host is rejected here because it isn't a
// SPOG host, so it can't serve the workspace the user picked.
func validatePerAccountURL(perAccountURL string) (string, error) {
	if perAccountURL == "" {
		return "", errors.New("per_account_url is missing")
	}
	host, ok := httpsOrigin(perAccountURL)
	if !ok {
		return "", fmt.Errorf("per_account_url %q is not an https URL", perAccountURL)
	}
	if auth.IsClassicAccountHost(host) {
		return "", fmt.Errorf("per_account_url %q is an accounts host, not a SPOG host", perAccountURL)
	}
	return host, nil
}

// httpsOrigin returns the https origin of rawURL, lowercased and without a
// trailing dot or the default port, so the saved profile host is spelled one
// way and the accounts-host prefix check sees the canonical form. It returns
// false if rawURL isn't an https URL with a host.
func httpsOrigin(rawURL string) (string, bool) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if u.Scheme != "https" || host == "" {
		return "", false
	}
	if port := u.Port(); port != "" && port != "443" {
		return "https://" + net.JoinHostPort(host, port), true
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host, true
}

// splitScopes splits a comma-separated scopes string into a trimmed slice.
func splitScopes(scopes string) []string {
	var result []string
	for s := range strings.SplitSeq(scopes, ",") {
		scope := strings.TrimSpace(s)
		if scope == "" {
			continue
		}
		result = append(result, scope)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// oauthLoginClearKeys returns profile keys that should be explicitly removed
// when performing an OAuth login. Derives auth credential fields dynamically
// from the SDK's ConfigAttributes to stay in sync as new auth methods are added.
// Group selection is replaced along with the token, including when cleared.
func oauthLoginClearKeys() []string {
	return append(databrickscfg.AuthCredentialKeys(), "group_id")
}

// u2mClientIDFromProfile excludes client IDs belonging to other auth types.
func u2mClientIDFromProfile(p *profile.Profile) string {
	if p == nil || p.AuthType != authTypeDatabricksCLI {
		return ""
	}
	return p.ClientID
}

// u2mGroupIDFromProfile excludes group selection left by other auth types.
func u2mGroupIDFromProfile(p *profile.Profile) string {
	if p == nil || p.AuthType != authTypeDatabricksCLI {
		return ""
	}
	return p.GroupID
}

// u2mResourcesFromProfile returns the RFC 8707 resource indicators saved on a
// databricks-cli-auth profile, so `login`/`auth token` re-request the same ones.
func u2mResourcesFromProfile(p *profile.Profile) []string {
	if p == nil || p.AuthType != authTypeDatabricksCLI {
		return nil
	}
	return splitScopes(p.Resources)
}

// workspaceIDHint tells the user how to use workspace commands after an
// account-level login on a unified host.
const workspaceIDHint = "To use workspace commands, set workspace_id in your profile or pass --workspace-id."

// workspaceListTimeoutSeconds bounds the optional workspace lookup during login.
// It is a variable only so tests can shorten it.
var workspaceListTimeoutSeconds = 5

// promptForWorkspaceSelection lists workspaces for a SPOG account and lets the
// user pick one. Returns the selected workspace ID or empty string if skipped.
// This is best-effort: errors are returned to the caller for logging, not shown
// to the user.
func promptForWorkspaceSelection(ctx context.Context, authArguments *auth.AuthArguments, tokenSource oauth2.TokenSource) (string, error) {
	if !cmdio.IsPromptSupported(ctx) {
		cmdio.LogString(ctx, workspaceIDHint)
		return "", nil
	}

	a, err := databricks.NewAccountClient(&databricks.Config{
		Host:        authArguments.Host,
		AccountID:   authArguments.AccountID,
		Credentials: config.NewTokenSourceStrategy("login-token", authconv.AuthTokenSource(tokenSource)),

		// The workspace list is only a convenience with a manual fallback, so
		// don't spend the SDK's default 5 minute retry budget on a 503 here.
		HTTPTimeoutSeconds:  workspaceListTimeoutSeconds,
		RetryTimeoutSeconds: workspaceListTimeoutSeconds,
	})
	if err != nil {
		return "", err
	}

	cmdio.LogString(ctx, "Looking up workspaces for your account...")
	workspaces, err := a.Workspaces.List(ctx)
	if err != nil {
		log.Debugf(ctx, "Failed to load workspaces (this can happen if the user has no account-level access): %v", err)
		cmdio.LogString(ctx, "Could not list workspaces for this account. To skip this step, pass a host with the workspace ID, e.g. --host \"<host>?w=<workspace_id>\".")
		return promptForWorkspaceID(ctx)
	}

	if len(workspaces) == 0 {
		return "", nil
	}

	if len(workspaces) == 1 {
		wsID := strconv.FormatInt(workspaces[0].WorkspaceId, 10)
		cmdio.LogString(ctx, fmt.Sprintf("Auto-selected workspace %q (%s)", workspaces[0].WorkspaceName, wsID))
		return wsID, nil
	}

	items := make([]cmdio.Tuple, 0, len(workspaces)+1)
	for _, ws := range workspaces {
		items = append(items, cmdio.Tuple{
			Name: ws.WorkspaceName,
			Id:   strconv.FormatInt(ws.WorkspaceId, 10),
		})
	}
	// Allow skipping workspace selection for account-level access.
	items = append(items, cmdio.Tuple{
		Name: "Skip (account-level access only)",
		Id:   "",
	})

	idx, err := cmdio.RunSelect(ctx, cmdio.SelectOptions{
		Label:             "Select a workspace (search by name or ID)",
		Items:             items,
		HideSelected:      true,
		StartInSearchMode: true,
		Searcher:          newWorkspaceSearcher(items),
		Active:            `▸ {{if .Name}}{{.Name | bold}}{{if .Id}} ({{.Id | faint}}){{end}}{{else}}{{.Id | bold}}{{end}}`,
		Inactive:          `  {{if .Name}}{{.Name}}{{if .Id}} ({{.Id | faint}}){{end}}{{else}}{{.Id}}{{end}}`,
	})
	if err != nil {
		return "", err
	}
	return items[idx].Id, nil
}

// newWorkspaceSearcher gives exact workspace IDs precedence over substring matches.
func newWorkspaceSearcher(items []cmdio.Tuple) func(string, int) bool {
	ids := make(map[string]struct{}, len(items))
	names := make([]string, len(items))
	for idx, item := range items {
		names[idx] = strings.ToLower(item.Name)
		if item.Id != "" {
			ids[item.Id] = struct{}{}
		}
	}
	return func(input string, idx int) bool {
		input = strings.TrimSpace(input)
		if _, exact := ids[input]; exact {
			return items[idx].Id == input
		}
		return strings.Contains(names[idx], strings.ToLower(input)) || strings.Contains(items[idx].Id, input)
	}
}

// promptForWorkspaceID asks the user to manually enter a workspace ID.
// Returns empty string if the user provides no input.
func promptForWorkspaceID(ctx context.Context) (string, error) {
	result, err := cmdio.RunPrompt(ctx, cmdio.PromptOptions{
		Label: "Enter workspace ID (empty to skip)",
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(result), nil
}

// getBrowserFunc adapts libs/browser to the u2m.WithBrowser callback shape,
// overriding the BROWSER=none message with auth-specific phrasing.
func getBrowserFunc(cmd *cobra.Command) func(url string) error {
	return func(url string) error {
		ctx := cmd.Context()
		if browser.IsDisabled(ctx) {
			cmdio.LogString(ctx, "Please complete authentication by opening this link in your browser:\n"+url)
			return nil
		}
		return browser.Open(ctx, url)
	}
}

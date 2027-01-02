package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/databricks/cli/libs/auth/u2m"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/databricks/databricks-sdk-go/config"
	sdkgoapierr "github.com/databricks/sdk-go/core/apierr"
)

// Auth type names returned by credential providers.
const (
	AuthTypeDatabricksCli   = "databricks-cli"
	AuthTypePat             = "pat"
	AuthTypeBasic           = "basic"
	AuthTypeAzureCli        = "azure-cli"
	AuthTypeOAuthM2M        = "oauth-m2m"
	AuthTypeAzureMSI        = "azure-msi"
	AuthTypeAzureSecret     = "azure-client-secret"
	AuthTypeGoogleCreds     = "google-credentials"
	AuthTypeGoogleID        = "google-id"
	AuthTypeGitHubOIDC      = "github-oidc-azure"
	AuthTypeMetadataService = "metadata-service"
)

// authTypeDisplayNames maps auth type identifiers to human-readable names.
var authTypeDisplayNames = map[string]string{
	AuthTypeDatabricksCli:   "OAuth (databricks-cli)",
	AuthTypePat:             "Personal Access Token (pat)",
	AuthTypeBasic:           "Basic",
	AuthTypeAzureCli:        "Azure CLI (azure-cli)",
	AuthTypeOAuthM2M:        "OAuth Machine-to-Machine (oauth-m2m)",
	AuthTypeAzureMSI:        "Azure Managed Identity (azure-msi)",
	AuthTypeAzureSecret:     "Azure Client Secret (azure-client-secret)",
	AuthTypeGoogleCreds:     "Google Credentials (google-credentials)",
	AuthTypeGoogleID:        "Google Default Credentials (google-id)",
	AuthTypeGitHubOIDC:      "GitHub OIDC for Azure (github-oidc-azure)",
	AuthTypeMetadataService: "Metadata Service (metadata-service)",
}

// AuthTypeDisplayName returns a human-readable name for the given auth type.
// Falls back to the raw identifier if no display name is registered.
func AuthTypeDisplayName(authType string) string {
	if name, ok := authTypeDisplayNames[strings.ToLower(authType)]; ok {
		return name
	}
	return authType
}

type rewrittenAuthError struct {
	message string
	cause   error
}

func (e *rewrittenAuthError) Error() string {
	return e.message
}

func (e *rewrittenAuthError) Unwrap() error {
	return e.cause
}

// WithMessage replaces the message of err while keeping err in the unwrap chain
// for errors.Is and errors.AsType.
func WithMessage(err error, message string) error {
	return &rewrittenAuthError{message: message, cause: err}
}

// RewriteAuthError rewrites the error message for invalid refresh token error.
// It returns whether the error was rewritten and the rewritten error.
func RewriteAuthError(ctx context.Context, host, accountId, profile string, err error) (bool, error) {
	if _, ok := errors.AsType[*u2m.InvalidRefreshTokenError](err); ok {
		oauthArgument, argErr := AuthArguments{
			Host:      host,
			AccountID: accountId,
		}.ToOAuthArgument()
		if argErr != nil {
			return false, argErr
		}
		msg := `A new access token could not be retrieved because the refresh token is invalid. To reauthenticate, run the following command:
  $ ` + BuildLoginCommand(ctx, profile, oauthArgument)
		return true, WithMessage(err, msg)
	}
	return false, err
}

// EnrichAuthError appends identity context and remediation steps to 401/403 API errors
// of the classic SDK and of the modular one (github.com/databricks/sdk-go).
// For non-API errors or other status codes, the original error is returned unchanged.
func EnrichAuthError(ctx context.Context, cfg *config.Config, err error) error {
	statusCode := APIErrorStatusCode(err)
	if statusCode != http.StatusUnauthorized && statusCode != http.StatusForbidden {
		return err
	}

	var b strings.Builder

	// Identity context.
	if cfg.Profile != "" {
		fmt.Fprintf(&b, "\nProfile:   %s", cfg.Profile)
	}
	if cfg.Host != "" {
		fmt.Fprintf(&b, "\nHost:      %s", cfg.Host)
	}
	if cfg.AuthType != "" {
		fmt.Fprintf(&b, "\nAuth type: %s", AuthTypeDisplayName(cfg.AuthType))
	}

	fmt.Fprint(&b, "\n\nNext steps:")

	if statusCode == http.StatusUnauthorized {
		writeReauthSteps(ctx, cfg, &b)
	} else {
		fmt.Fprint(&b, "\n  - Verify you have the required permissions for this operation")
	}

	// Always suggest checking identity.
	fmt.Fprintf(&b, "\n  - Check your identity: %s", BuildDescribeCommand(cfg))

	// Nudge toward profiles when using env-var-based auth.
	if cfg.Profile == "" {
		fmt.Fprint(&b, "\n  - Consider setting up a profile: databricks auth login --profile <name>")
	}

	return fmt.Errorf("%w\n%s", err, b.String())
}

// APIErrorStatusCode returns the HTTP status code of the API error that err is or wraps, of
// either SDK, or -1 when err has none.
func APIErrorStatusCode(err error) int {
	if apiErr, ok := errors.AsType[*apierr.APIError](err); ok {
		return apiErr.StatusCode
	}
	if apiErr, ok := errors.AsType[*sdkgoapierr.APIError](err); ok {
		return apiErr.HTTPStatusCode()
	}
	return -1
}

// AppendAccountHostHint appends a note to errors from commands that ran with a
// workspace client configured against a classic account console host. Such
// hosts serve only account-level APIs, so a workspace command can never
// succeed there and the note is relevant for any error. The console's
// responses to workspace API paths are unstructured (HTML pages, bare-string
// 400s), so there is no reliable way to detect "this API is not served here"
// from the error itself; callers gate on the command type instead.
func AppendAccountHostHint(cfg *config.Config, err error) error {
	host := cfg.CanonicalHostName()
	if !IsClassicAccountHost(host) {
		return err
	}
	subject := "this configuration"
	scope := ""
	if cfg.Profile != "" {
		subject = fmt.Sprintf("profile %q", cfg.Profile)
		scope = " with this profile"
	}
	return fmt.Errorf("%w\n\nNote: %s points to a Databricks account console host (%s), which serves only account-level APIs.\nWorkspace commands need a workspace host: run `databricks auth login --host https://<workspace-url>`, or use `databricks account ...` commands%s", err, subject, host, scope)
}

// writeReauthSteps writes auth-type-aware re-authentication suggestions for 401 errors.
func writeReauthSteps(ctx context.Context, cfg *config.Config, b *strings.Builder) {
	switch strings.ToLower(cfg.AuthType) {
	case AuthTypeDatabricksCli:
		// When profile is set, BuildLoginCommand uses --profile and ignores
		// the OAuthArgument, so skip the conversion entirely.
		if cfg.Profile != "" {
			fmt.Fprintf(b, "\n  - Re-authenticate: databricks auth login --profile %s", cfg.Profile)
			return
		}
		oauthArg, argErr := AuthArguments{
			Host:         cfg.Host,
			AccountID:    cfg.AccountID,
			WorkspaceID:  cfg.WorkspaceID,
			DiscoveryURL: cfg.DiscoveryURL,
		}.ToOAuthArgument()
		if argErr != nil {
			fmt.Fprint(b, "\n  - Re-authenticate: databricks auth login")
			return
		}
		fmt.Fprintf(b, "\n  - Re-authenticate: %s", BuildLoginCommand(ctx, "", oauthArg))

	case AuthTypePat:
		if cfg.Profile != "" {
			fmt.Fprintf(b, "\n  - Regenerate your access token or run: databricks auth login --profile %s", cfg.Profile)
		} else {
			fmt.Fprint(b, "\n  - Regenerate your access token")
		}

	case AuthTypeBasic:
		if cfg.Profile != "" {
			fmt.Fprintf(b, "\n  - Check your username/password or run: databricks auth login --profile %s", cfg.Profile)
		} else {
			fmt.Fprint(b, "\n  - Check your username and password")
		}

	case AuthTypeAzureCli:
		fmt.Fprint(b, "\n  - Re-authenticate with Azure: az login")

	case AuthTypeOAuthM2M:
		fmt.Fprint(b, "\n  - Check your service principal client ID and secret")

	default:
		fmt.Fprint(b, "\n  - Check your authentication credentials")
	}
}

// BuildLoginCommand builds the login command for the given OAuth argument or profile.
func BuildLoginCommand(ctx context.Context, profile string, arg u2m.OAuthArgument) string {
	return strings.Join(loginCommandArgs(profile, arg), " ")
}

// BuildLoginCommandForResolvedConfig builds a shell-quoted login hint using
// the auth configuration already available to the caller. It skips discovery
// and returns an empty hint if it cannot safely name the profile or host.
func BuildLoginCommandForResolvedConfig(goos string, cfg *config.Config) string {
	var arg u2m.OAuthArgument
	if cfg.Profile == "" {
		var err error
		arg, err = oauthArgumentForConfig(cfg, cfg.AccountID, "")
		if err != nil {
			return ""
		}
	}

	args := loginCommandArgs(cfg.Profile, arg)
	for i, value := range args {
		quoted, ok := shellquote.Arg(goos, value)
		if !ok {
			return ""
		}
		args[i] = quoted
	}
	return strings.Join(args, " ")
}

func loginCommandArgs(profile string, arg u2m.OAuthArgument) []string {
	cmd := []string{
		"databricks",
		"auth",
		"login",
	}
	if profile != "" {
		cmd = append(cmd, "--profile", profile)
	} else {
		switch arg := arg.(type) {
		case u2m.UnifiedOAuthArgument:
			// Discovery handles unified-host routing from --host + --account-id,
			// so we no longer suggest --experimental-is-unified-host here.
			cmd = append(cmd, "--host", arg.GetHost(), "--account-id", arg.GetAccountId())
		case u2m.AccountOAuthArgument:
			cmd = append(cmd, "--host", arg.GetAccountHost(), "--account-id", arg.GetAccountId())
		case u2m.WorkspaceOAuthArgument:
			cmd = append(cmd, "--host", arg.GetWorkspaceHost())
		}
	}
	return cmd
}

// BuildDescribeCommand builds the describe command for the given config.
// When a profile is set, it uses --profile. Otherwise it emits a bare command
// since `databricks auth describe` resolves env vars (DATABRICKS_HOST, etc.)
// automatically.
func BuildDescribeCommand(cfg *config.Config) string {
	if cfg.Profile != "" {
		return "databricks auth describe --profile " + cfg.Profile
	}
	return "databricks auth describe"
}

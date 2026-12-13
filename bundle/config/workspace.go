package config

import (
	"context"
	"strconv"

	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/liteswap"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/marshal"
	"github.com/databricks/databricks-sdk-go/service/iam"
)

// Workspace defines configurables at the workspace level.
type Workspace struct {
	// Unified authentication attributes.
	//
	// We omit sensitive attributes as they should never be hardcoded.
	// They must be specified through environment variables instead.
	//
	// For example: token, password, Google credentials, Azure client secret, etc.
	//

	// Generic attributes.
	Host               string `json:"host,omitempty"`
	Profile            string `json:"profile,omitempty"`
	AuthType           string `json:"auth_type,omitempty"`
	MetadataServiceURL string `json:"metadata_service_url,omitempty" bundle:"internal"`

	// OAuth specific attributes.
	ClientID string `json:"client_id,omitempty"`

	// Google specific attributes.
	GoogleServiceAccount string `json:"google_service_account,omitempty"`

	// Azure specific attributes.
	AzureResourceID  string `json:"azure_workspace_resource_id,omitempty"`
	AzureUseMSI      *bool  `json:"azure_use_msi,omitempty"`
	AzureClientID    string `json:"azure_client_id,omitempty"`
	AzureTenantID    string `json:"azure_tenant_id,omitempty"`
	AzureEnvironment string `json:"azure_environment,omitempty"`
	AzureLoginAppID  string `json:"azure_login_app_id,omitempty"`

	// Unified host specific attributes.
	//
	// ExperimentalIsUnifiedHost is a deprecated no-op. Unified hosts are now
	// detected automatically from /.well-known/databricks-config. The field is
	// retained so existing databricks.yml files using it still validate against
	// the bundle schema.
	ExperimentalIsUnifiedHost *bool  `json:"experimental_is_unified_host,omitempty"`
	AccountID                 string `json:"account_id,omitempty"`
	WorkspaceID               string `json:"workspace_id,omitempty"`

	// CurrentUser holds the current user.
	// This is set after configuration initialization.
	CurrentUser *User `json:"current_user,omitempty" bundle:"readonly"`

	// Remote workspace base path for deployment state, for artifacts, as synchronization target.
	// This defaults to "~/.bundle/${bundle.name}/${bundle.target}" where "~" expands to
	// the current user's home directory in the workspace (e.g. `/Workspace/Users/jane@doe.com`).
	RootPath string `json:"root_path,omitempty"`

	// Remote workspace path to synchronize local files to.
	// This defaults to "${workspace.root}/files".
	FilePath string `json:"file_path,omitempty"`

	// Remote workspace path for resources with a presence in the workspace.
	// These are kept outside [FilePath] to avoid potential naming collisions.
	// This defaults to "${workspace.root}/resources".
	ResourcePath string `json:"resource_path,omitempty"`

	// Remote workspace path for build artifacts.
	// This defaults to "${workspace.root}/artifacts".
	ArtifactPath string `json:"artifact_path,omitempty"`

	// Remote workspace path for deployment state.
	// This defaults to "${workspace.root}/state".
	StatePath string `json:"state_path,omitempty"`

	// SyncMode determines how bundle files are made available to deployed resources.
	// Unset means [SyncModeOverwrite], except for development deployments from the
	// Databricks Workspace, which default to [SyncModeInPlace].
	SyncMode SyncMode `json:"sync_mode,omitempty"`
}

type SyncMode string

const (
	// SyncModeOverwrite uploads bundle files to [Workspace.FilePath], replacing the
	// files of the previous deployment.
	SyncModeOverwrite SyncMode = "overwrite"

	// SyncModeInPlace skips the upload: deployed resources reference the source files
	// in the workspace directly (source-linked deployment). Works only in the Databricks Workspace.
	SyncModeInPlace SyncMode = "in-place"

	// SyncModeImmutable uploads bundle files and artifacts as a single immutable snapshot
	// and points [Workspace.FilePath] and [Workspace.ArtifactPath] at it.
	SyncModeImmutable SyncMode = "immutable"
)

// Values returns all valid SyncMode values.
func (SyncMode) Values() []SyncMode {
	return []SyncMode{
		SyncModeOverwrite,
		SyncModeInPlace,
		SyncModeImmutable,
	}
}

type User struct {
	// A short name for the user, based on the user's UserName.
	ShortName string `json:"short_name,omitempty" bundle:"readonly"`

	// A short name for the user that is stripped off of non-alphanumeric character
	// Can be used as a prefix for resources that use their name as part of their URL (e.g. Apps, Database Instances)
	DomainFriendlyName string `json:"domain_friendly_name,omitempty" bundle:"readonly"`

	*iam.User
}

func (s *User) UnmarshalJSON(b []byte) error {
	return marshal.Unmarshal(b, s)
}

func (s User) MarshalJSON() ([]byte, error) {
	return marshal.Marshal(s)
}

func (w *Workspace) Config(ctx context.Context) *config.Config {
	// Once bundle deploy started, old deployment is partially destroyed, so we should do utmost to complete it.
	// Having client-side timeouts that kill the deployment seems counter-productive. We should just keep on
	// trying and the user should be the one interrupting it if they decide so.
	// Default is 30s
	httpTimeout := 90
	if v, ok := env.HTTPTimeoutSeconds(ctx); ok {
		if n, err := strconv.Atoi(v); err == nil {
			httpTimeout = n
		}
	}

	cfg := &config.Config{
		HTTPTimeoutSeconds: httpTimeout,

		// Default is 5min
		RetryTimeoutSeconds: 15 * 60,

		// Generic
		Host:               w.Host,
		Profile:            w.Profile,
		AuthType:           w.AuthType,
		MetadataServiceURL: w.MetadataServiceURL,

		// OAuth
		ClientID: w.ClientID,

		// Google
		GoogleServiceAccount: w.GoogleServiceAccount,

		// Azure
		AzureResourceID:  w.AzureResourceID,
		AzureUseMSI:      IsExplicitlyEnabled(w.AzureUseMSI),
		AzureClientID:    w.AzureClientID,
		AzureTenantID:    w.AzureTenantID,
		AzureEnvironment: w.AzureEnvironment,
		AzureLoginAppID:  w.AzureLoginAppID, //nolint:staticcheck // SA1019: still accepted in bundle config; forwarded until the SDK drops the field

		// Unified host
		AccountID:   w.AccountID,
		WorkspaceID: w.WorkspaceID,
	}
	liteswap.Apply(ctx, cfg)

	for k := range config.ConfigAttributes {
		attr := &config.ConfigAttributes[k]
		if !attr.IsZero(cfg) {
			cfg.SetAttrSource(attr, config.Source{Type: config.SourceType("bundle")})
		}
	}

	return cfg
}

// NormalizeHostURL extracts query parameters from the host URL and populates
// the corresponding fields if not already set. This allows users to paste SPOG
// URLs (e.g. https://host.databricks.com/?o=12345) directly into their bundle
// config. Must be called before Config() so the extracted fields are included
// in the SDK config used for profile resolution and authentication.
func (w *Workspace) NormalizeHostURL() {
	params := auth.ExtractHostQueryParams(w.Host)
	w.Host = params.Host
	if w.WorkspaceID == "" {
		w.WorkspaceID = params.WorkspaceID
	}
	if w.AccountID == "" {
		w.AccountID = params.AccountID
	}
}

func (w *Workspace) Client(ctx context.Context) (*databricks.WorkspaceClient, error) {
	cfg := w.unresolvedConfig(ctx)

	// Resolve the configuration. This is done by [databricks.NewWorkspaceClient] as well, but here
	// we need to verify that a profile, if loaded, matches the host configured in the bundle.
	err := cfg.EnsureResolved()
	if err != nil {
		return nil, err
	}

	// Now that the configuration is resolved, we can verify that the host in the bundle configuration
	// is identical to the host associated with the selected profile.
	if w.Host != "" && w.Profile != "" {
		err := databrickscfg.ValidateConfigAndProfileHost(cfg, w.Profile)
		if err != nil {
			return nil, err
		}
	}

	// Set after EnsureResolved, so skip_verify from the profile is known. The token-refresh client
	// the SDK builds while resolving the config therefore still uses the SDK default.
	cfg.HTTPTransport = httptransport.HealthChecked(cfg.InsecureSkipVerify)
	httptransport.RetryReads(cfg)

	return databricks.NewWorkspaceClient((*databricks.Config)(cfg))
}

// FakeClient is [Workspace.Client] in fake workspace mode. It selects the workspace as Client
// does, including the check of the profile's host, and returns a client of the fake that
// stands in for it, keeping the fake's state under root. No request is sent and the
// credential the selection reads is dropped: the client holds only a dummy token.
func (w *Workspace) FakeClient(ctx context.Context, root string) (*databricks.WorkspaceClient, *fakeworkspace.Session, error) {
	cfg := w.unresolvedConfig(ctx)
	id, err := fakeworkspace.ResolveIdentity(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	// An inherited host is used without selecting a profile, so there is none to check.
	if w.Host != "" && w.Profile != "" && fakeworkspace.InheritedHost(ctx) == "" {
		err := databrickscfg.ValidateConfigAndProfileHost(cfg, w.Profile)
		if err != nil {
			return nil, nil, err
		}
	}

	// Real mode builds a client for such a host and fails at its first request, after the
	// configuration's own warnings. Fail the same way, without a fake.
	if _, err := fakeworkspace.NormalizeHost(id.Host); id.Host != "" && err != nil {
		cfg, err := fakeworkspace.UnusableHostConfig(id.Host)
		if err != nil {
			return nil, nil, err
		}
		client, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
		return client, nil, err
	}

	session, err := fakeworkspace.Open(ctx, id, root)
	if err != nil {
		return nil, nil, err
	}
	client, err := databricks.NewWorkspaceClient((*databricks.Config)(session.NewConfig()))
	if err != nil {
		return nil, nil, err
	}
	return client, session, nil
}

// unresolvedConfig returns the SDK configuration of the bundle's workspace with the loaders
// that select its profile, before they run.
func (w *Workspace) unresolvedConfig(ctx context.Context) *config.Config {
	// Extract query parameters (?o=, ?a=) from the host URL before building
	// the SDK config. This ensures workspace_id and account_id are available
	// for profile resolution during EnsureResolved().
	w.NormalizeHostURL()

	cfg := w.Config(ctx)

	switch {
	case env.StrictProfileMatch(ctx) && (w.Host != "" || w.WorkspaceID != ""):
		// The target's host and workspace ID must match a profile, even when
		// auth env vars are set. A target with neither has nothing to match, so
		// it resolves as without strict mode.
		cfg.Loaders = databrickscfg.StrictProfileLoaders
	case w.Profile != "":
		// An explicit profile wins over auth env vars (#5096).
		// ValidateConfigAndProfileHost still checks host agreement after resolving.
		cfg.Loaders = databrickscfg.ProfileAuthLoaders
	case w.Host != "":
		// If only the host is configured, we try and unambiguously match it to
		// a profile in the user's databrickscfg file. Override the default loaders.
		cfg.Loaders = []config.Loader{
			// Load auth creds from env vars
			config.ConfigAttributes,

			// Our loader that resolves a profile from the host alone.
			// This only kicks in if the above loaders don't configure auth.
			databrickscfg.ResolveProfileFromHost,
		}
	}
	return cfg
}

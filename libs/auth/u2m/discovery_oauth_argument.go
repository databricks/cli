package u2m

import "errors"

// DiscoveryOAuthArgument is an OAuthArgument for bootstrapping the
// login.databricks.com discovery flow. Unlike other OAuthArgument types, it
// has no host at construction time. The host is discovered from the iss
// parameter in the OAuth callback after the user authenticates and selects a
// workspace.
//
// DiscoveryOAuthArgument is only intended for use with [WithDiscoveryLogin]
// during [PersistentAuth.Challenge]. Once the host has been discovered,
// callers should construct the usual host-based OAuthArgument for future
// PersistentAuth instances: a [WorkspaceOAuthArgument] for the discovered
// host, or, when GetTargetWorkspaceID is set, a [UnifiedOAuthArgument] for the
// host from GetPerAccountURL.
type DiscoveryOAuthArgument interface {
	OAuthArgument

	// SetDiscoveredHost stores the host derived from the iss callback
	// parameter.
	SetDiscoveredHost(host string)

	// GetDiscoveredHost returns the host derived from the callback's iss, or
	// empty string if not yet discovered. It is the workspace host for a
	// workspace-level token and the account-level issuer's host (the accounts
	// host) when GetTargetWorkspaceID is set.
	GetDiscoveredHost() string

	// SetTargetWorkspace stores the target_workspace_id and per_account_url
	// callback parameters. They are set when the login picked a workspace on a
	// SPOG host and the token is account-level.
	SetTargetWorkspace(workspaceID, perAccountURL string)

	// GetTargetWorkspaceID returns the workspace the user picked when the token
	// is account-level, or empty string for a workspace-level token.
	GetTargetWorkspaceID() string

	// GetPerAccountURL returns the account's SPOG host from the callback, or
	// empty string if the server didn't return one.
	GetPerAccountURL() string
}

// BasicDiscoveryOAuthArgument is a basic implementation of
// [DiscoveryOAuthArgument] that uses the profile name as the cache key during
// discovery login bootstrap.
type BasicDiscoveryOAuthArgument struct {
	profile           string
	discoveredHost    string
	targetWorkspaceID string
	perAccountURL     string
}

// NewBasicDiscoveryOAuthArgument creates a new [BasicDiscoveryOAuthArgument].
// The profile name is required and used as the cache key during discovery
// login. Use it with [WithDiscoveryLogin]. After discovery, construct the
// usual host-based OAuthArgument for the host the profile uses: a
// [UnifiedOAuthArgument] for the per-account URL when GetTargetWorkspaceID is
// set, otherwise a [WorkspaceOAuthArgument] for the discovered host.
func NewBasicDiscoveryOAuthArgument(profile string) (*BasicDiscoveryOAuthArgument, error) {
	if profile == "" {
		return nil, errors.New("profile name must not be empty for discovery login")
	}
	return &BasicDiscoveryOAuthArgument{profile: profile}, nil
}

// GetCacheKey returns the profile name as the cache key.
func (a *BasicDiscoveryOAuthArgument) GetCacheKey() string {
	return a.profile
}

// SetDiscoveredHost stores the host derived from the iss callback parameter.
func (a *BasicDiscoveryOAuthArgument) SetDiscoveredHost(host string) {
	a.discoveredHost = host
}

// GetDiscoveredHost returns the host derived from the callback's iss, or empty
// string if not yet discovered. It is the account-level issuer's host (the
// accounts host) when GetTargetWorkspaceID is set.
func (a *BasicDiscoveryOAuthArgument) GetDiscoveredHost() string {
	return a.discoveredHost
}

// SetTargetWorkspace stores the target_workspace_id and per_account_url
// callback parameters.
func (a *BasicDiscoveryOAuthArgument) SetTargetWorkspace(workspaceID, perAccountURL string) {
	a.targetWorkspaceID = workspaceID
	a.perAccountURL = perAccountURL
}

// GetTargetWorkspaceID returns the workspace the user picked when the token is
// account-level, or empty string for a workspace-level token.
func (a *BasicDiscoveryOAuthArgument) GetTargetWorkspaceID() string {
	return a.targetWorkspaceID
}

// GetPerAccountURL returns the account's SPOG host from the callback, or empty
// string if the server didn't return one.
func (a *BasicDiscoveryOAuthArgument) GetPerAccountURL() string {
	return a.perAccountURL
}

var _ DiscoveryOAuthArgument = &BasicDiscoveryOAuthArgument{}

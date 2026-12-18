package u2m

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPersistentAuthGroupID(t *testing.T) {
	workspace, err := NewBasicWorkspaceOAuthArgument("https://workspace.test")
	require.NoError(t, err)
	account, err := NewBasicAccountOAuthArgument("https://accounts.test", "account-id")
	require.NoError(t, err)
	unified, err := NewBasicUnifiedOAuthArgument("https://unified.test", "account-id")
	require.NoError(t, err)

	for _, tc := range []struct {
		name     string
		arg      OAuthArgument
		opts     []PersistentAuthOption
		want     url.Values
		endpoint string
	}{
		{
			name:     "workspace group only",
			arg:      workspace,
			opts:     []PersistentAuthOption{WithGroupID("group-id")},
			want:     url.Values{"assume_group": {"group-id"}},
			endpoint: "https://workspace.test/oidc/v1/",
		},
		{
			name:     "account group only",
			arg:      account,
			opts:     []PersistentAuthOption{WithGroupID("group-id")},
			want:     url.Values{"assume_group": {"group-id"}},
			endpoint: "https://accounts.test/oidc/accounts/account-id/v1/",
		},
		{
			name:     "unified escaped group only",
			arg:      unified,
			opts:     []PersistentAuthOption{WithGroupID("group +/&?=%")},
			want:     url.Values{"assume_group": {"group +/&?=%"}},
			endpoint: "https://unified.test/oidc/accounts/account-id/v1/",
		},
		{
			name:     "resources only",
			arg:      workspace,
			opts:     []PersistentAuthOption{WithResources([]string{"https://resource.test/r"})},
			want:     url.Values{"resource": {"https://resource.test/r"}},
			endpoint: "https://workspace.test/oidc/v1/",
		},
		{
			name: "group with resources",
			arg:  workspace,
			opts: []PersistentAuthOption{
				WithGroupID("group-id"),
				WithResources([]string{"https://a.test/r", "https://b.test/r"}),
			},
			want: url.Values{
				"assume_group": {"group-id"},
				"resource":     {"https://a.test/r", "https://b.test/r"},
			},
			endpoint: "https://workspace.test/oidc/v1/",
		},
		{
			name:     "default",
			arg:      workspace,
			endpoint: "https://workspace.test/oidc/v1/",
		},
		{
			name:     "empty",
			arg:      workspace,
			opts:     []PersistentAuthOption{WithGroupID("")},
			endpoint: "https://workspace.test/oidc/v1/",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := NewPersistentAuth(t.Context(), append([]PersistentAuthOption{
				WithOAuthArgument(tc.arg),
				WithOAuthEndpointSupplier(MockOAuthEndpointSupplier{}),
				WithScopes([]string{"sql", "all-apis"}),
			}, tc.opts...)...)
			require.NoError(t, err)

			cfg, err := p.oauth2Config(t.Context())
			require.NoError(t, err)
			u, err := url.Parse(cfg.AuthCodeURL("state"))
			require.NoError(t, err)
			assert.Equal(t, tc.want["assume_group"], u.Query()["assume_group"])
			assert.Equal(t, tc.want["resource"], u.Query()["resource"])
			assert.Equal(t, "offline_access sql all-apis", u.Query().Get("scope"))
			assert.Equal(t, tc.endpoint+"authorize", u.Scheme+"://"+u.Host+u.Path)
			assert.Equal(t, tc.endpoint+"token", cfg.Endpoint.TokenURL)
		})
	}
}

func TestAppendAuthorizationParamsGroupID(t *testing.T) {
	want := url.Values{
		"assume_group": {"group +/&?=%"},
		"audience":     {"a+b", "c"},
		"prompt":       {"login"},
		"resource":     {"https://existing.test/r", "https://added.test/r?x=1&y=2"},
	}
	for _, tc := range []struct {
		name  string
		query string
		want  url.Values
	}{
		{
			name:  "unrelated parameters",
			query: "prompt=login&resource=https%3A%2F%2Fexisting.test%2Fr&audience=a%2Bb&audience=c",
			want:  want,
		},
		{
			name:  "replace existing group",
			query: "prompt=login&resource=https%3A%2F%2Fexisting.test%2Fr&audience=a%2Bb&audience=c&assume_group=old&assume_group=duplicate",
			want:  want,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &PersistentAuth{
				groupID:   "group +/&?=%",
				resources: []string{"https://added.test/r?x=1&y=2"},
			}
			authURL, err := p.appendAuthorizationParams("https://workspace.test/authorize?" + tc.query)
			require.NoError(t, err)
			u, err := url.Parse(authURL)
			require.NoError(t, err)
			assert.Equal(t, tc.want, u.Query())
		})
	}
}

func TestDiscoveryGroupID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		opts    []PersistentAuthOption
		want    []string
		target  string
		wantTop url.Values
	}{
		{
			name:    "default",
			target:  "ACCOUNT",
			wantTop: url.Values{"target": {"ACCOUNT"}},
		},
		{
			name:    "empty",
			opts:    []PersistentAuthOption{WithGroupID("")},
			target:  "ACCOUNT",
			wantTop: url.Values{"target": {"ACCOUNT"}},
		},
		{
			name:    "escaped account target",
			opts:    []PersistentAuthOption{WithGroupID("group +/&?=%")},
			want:    []string{"group +/&?=%"},
			target:  "ACCOUNT",
			wantTop: url.Values{"target": {"ACCOUNT"}},
		},
		{
			name:    "group without target",
			opts:    []PersistentAuthOption{WithGroupID("group +/&?=%")},
			want:    []string{"group +/&?=%"},
			wantTop: url.Values{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arg, err := NewBasicDiscoveryOAuthArgument("test-profile")
			require.NoError(t, err)
			p, err := NewPersistentAuth(t.Context(), append([]PersistentAuthOption{
				WithOAuthArgument(arg), WithDiscoveryLogin(), WithClientID("custom-client"),
				WithScopes([]string{"sql", "all-apis"}), WithDisableOfflineAccess(true),
			}, tc.opts...)...)
			require.NoError(t, err)
			p.redirectAddr = "localhost:8020"
			d := &discoveryTokenSource{pa: p, host: "https://login.test/", target: tc.target}
			pkce := PKCEParams{Challenge: "challenge", ChallengeMethod: "S256"}

			u, err := url.Parse(d.buildDiscoveryAuthorizeURL("state", pkce, p.resolveScopes(), true))
			require.NoError(t, err)
			assert.Equal(t, "https://login.test/", u.Scheme+"://"+u.Host+u.Path)
			topParams := u.Query()
			destinationURL := topParams.Get("destination_url")
			assert.Equal(t, []string{destinationURL}, topParams["destination_url"])
			topParams.Del("destination_url")
			assert.Equal(t, tc.wantTop, topParams)
			dest, err := url.Parse(destinationURL)
			require.NoError(t, err)
			assert.Equal(t, "/oidc/v1/authorize", dest.Path)
			q := dest.Query()
			assert.Equal(t, tc.want, q["assume_group"])
			q.Del("assume_group")
			assert.Equal(t, url.Values{
				"client_id":             {"custom-client"},
				"redirect_uri":          {"http://localhost:8020"},
				"response_type":         {"code"},
				"scope":                 {"sql all-apis"},
				"state":                 {"state"},
				"code_challenge":        {"challenge"},
				"code_challenge_method": {"S256"},
				"accept_account_token":  {"true"},
			}, q)
		})
	}
}

type failingWorkspaceEndpointSupplier struct{ MockOAuthEndpointSupplier }

func (failingWorkspaceEndpointSupplier) GetWorkspaceOAuthEndpoints(context.Context, string) (*OAuthAuthorizationServer, error) {
	return nil, errors.New("unexpected OAuth endpoint discovery")
}

func TestDeviceCodeGroupID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		opts    []PersistentAuthOption
		wantErr string
	}{
		{
			name: "empty",
			opts: []PersistentAuthOption{WithGroupID("")},
		},
		{
			name: "group rejected before discovery",
			opts: []PersistentAuthOption{
				WithGroupID("group-id"),
				WithOAuthEndpointSupplier(failingWorkspaceEndpointSupplier{}),
			},
			wantErr: "device code login does not support group assumption. Use browser login instead",
		},
		{
			name: "effective group cleared",
			opts: []PersistentAuthOption{WithGroupID("group-id"), WithGroupID("")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newDeviceCodeAuth(t, &fakeDeviceServer{}, true, tc.opts...)
			login, err := p.NewDeviceCodeLogin(t.Context())
			if tc.wantErr != "" {
				assert.EqualError(t, err, tc.wantErr)
				assert.Nil(t, login)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, login)
		})
	}
}

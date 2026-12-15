package auth

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolvePositionalArg(t *testing.T) {
	cases := []struct {
		name        string
		profiles    profile.Profiles
		arg         string
		wantProfile string
		wantHost    string
		wantErr     error
	}{
		{
			name: "matches profile",
			profiles: profile.Profiles{
				{Name: "logfood", Host: "https://logfood.cloud.databricks.com"},
			},
			arg:         "logfood",
			wantProfile: "logfood",
			wantHost:    "",
		},
		{
			name: "falls back to https host",
			profiles: profile.Profiles{
				{Name: "logfood", Host: "https://logfood.cloud.databricks.com"},
			},
			arg:         "https://other.cloud.databricks.com",
			wantProfile: "",
			wantHost:    "https://other.cloud.databricks.com",
		},
		{
			name:        "falls back to host with dot",
			profiles:    profile.Profiles{},
			arg:         "my-workspace.cloud.databricks.com",
			wantProfile: "",
			wantHost:    "my-workspace.cloud.databricks.com",
		},
		{
			name: "errors for non-host non-profile",
			profiles: profile.Profiles{
				{Name: "logfood", Host: "https://logfood.cloud.databricks.com"},
			},
			arg:     "e2-logfood",
			wantErr: errNoProfileFound,
		},
		{
			name:        "http prefix",
			profiles:    profile.Profiles{},
			arg:         "http://localhost:8080",
			wantProfile: "",
			wantHost:    "http://localhost:8080",
		},
		{
			name:        "host:port without dots or scheme",
			profiles:    profile.Profiles{},
			arg:         "localhost:8080",
			wantProfile: "",
			wantHost:    "localhost:8080",
		},
		{
			name:     "empty profiles error",
			profiles: profile.Profiles{},
			arg:      "myprofile",
			wantErr:  errNoProfileFound,
		},
		{
			name: "profile with dot in name",
			profiles: profile.Profiles{
				{Name: "default.dev", Host: "https://dev.cloud.databricks.com"},
			},
			arg:         "default.dev",
			wantProfile: "default.dev",
			wantHost:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			profiler := profile.InMemoryProfiler{Profiles: tc.profiles}
			profileName, host, err := resolvePositionalArg(ctx, tc.arg, profiler)
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantProfile, profileName)
			assert.Equal(t, tc.wantHost, host)
		})
	}
}

func TestResolveHostToProfileMatchesOneProfile(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "dev", Host: "https://dev.cloud.databricks.com", AuthType: "databricks-cli"},
			{Name: "staging", Host: "https://staging.cloud.databricks.com", AuthType: "databricks-cli"},
		},
	}

	resolved, err := resolveHostToProfile(ctx, "https://dev.cloud.databricks.com", profiler)
	require.NoError(t, err)
	assert.Equal(t, "dev", resolved)
}

func TestResolveHostToProfileMatchesMultipleProfiles(t *testing.T) {
	// Point at an isolated config file with no default_profile so the new
	// prefer-default branch doesn't pick up the caller's real .databrickscfg.
	cfgPath := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(cfgPath, []byte(""), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", cfgPath)

	ctx := cmdio.MockDiscard(t.Context())
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "dev1", Host: "https://shared.cloud.databricks.com", AuthType: "databricks-cli"},
			{Name: "dev2", Host: "https://shared.cloud.databricks.com", AuthType: "databricks-cli"},
		},
	}

	_, err := resolveHostToProfile(ctx, "https://shared.cloud.databricks.com", profiler)
	assert.ErrorContains(t, err, "multiple profiles found matching host")
	assert.ErrorContains(t, err, "dev1")
	assert.ErrorContains(t, err, "dev2")
}

func TestResolveHostToProfilePrefersConfiguredDefault(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(cfgPath, []byte(`
[__settings__]
default_profile = dev2

[dev1]
host = https://shared.cloud.databricks.com
auth_type = databricks-cli

[dev2]
host = https://shared.cloud.databricks.com
auth_type = databricks-cli
`), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", cfgPath)

	ctx := cmdio.MockDiscard(t.Context())
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "dev1", Host: "https://shared.cloud.databricks.com", AuthType: "databricks-cli"},
			{Name: "dev2", Host: "https://shared.cloud.databricks.com", AuthType: "databricks-cli"},
		},
	}

	resolved, err := resolveHostToProfile(ctx, "https://shared.cloud.databricks.com", profiler)
	require.NoError(t, err)
	assert.Equal(t, "dev2", resolved)
}

// A default_profile must not win over the profile spelled like the host when
// the other match differs only by the default port: `auth logout <host>
// --delete` would delete the wrong profile.
func TestResolveHostToProfilePrefersSameHostSpellingOverDefault(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), ".databrickscfg")
	err := os.WriteFile(cfgPath, []byte(`
[__settings__]
default_profile = prod

[prod]
host = https://h.test
auth_type = databricks-cli

[dev]
host = https://h.test:443
auth_type = databricks-cli
`), 0o600)
	require.NoError(t, err)
	t.Setenv("DATABRICKS_CONFIG_FILE", cfgPath)

	ctx := cmdio.MockDiscard(t.Context())
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "prod", Host: "https://h.test", AuthType: "databricks-cli"},
			{Name: "dev", Host: "https://h.test:443", AuthType: "databricks-cli"},
		},
	}

	resolved, err := resolveHostToProfile(ctx, "https://h.test:443", profiler)
	require.NoError(t, err)
	assert.Equal(t, "dev", resolved)

	resolved, err = resolveHostToProfile(ctx, "https://h.test", profiler)
	require.NoError(t, err)
	assert.Equal(t, "prod", resolved)
}

func TestResolveHostToProfileMatchesNothing(t *testing.T) {
	ctx := cmdio.MockDiscard(t.Context())
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "dev", Host: "https://dev.cloud.databricks.com", AuthType: "databricks-cli"},
			{Name: "staging", Host: "https://staging.cloud.databricks.com", AuthType: "databricks-cli"},
		},
	}

	_, err := resolveHostToProfile(ctx, "https://unknown.cloud.databricks.com", profiler)
	assert.ErrorContains(t, err, `no profile found matching host "https://unknown.cloud.databricks.com"`)
	assert.ErrorContains(t, err, "dev")
	assert.ErrorContains(t, err, "staging")
}

func TestResolveHostToProfileCanonicalizesHost(t *testing.T) {
	profiler := profile.InMemoryProfiler{
		Profiles: profile.Profiles{
			{Name: "dev", Host: "https://dev.cloud.databricks.com", AuthType: "databricks-cli"},
		},
	}

	cases := []struct {
		name string
		arg  string
	}{
		{name: "canonical URL", arg: "https://dev.cloud.databricks.com"},
		{name: "trailing slash", arg: "https://dev.cloud.databricks.com/"},
		{name: "no scheme", arg: "dev.cloud.databricks.com"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			resolved, err := resolveHostToProfile(ctx, tc.arg, profiler)
			require.NoError(t, err)
			assert.Equal(t, "dev", resolved)
		})
	}
}

func TestResolveHostToProfileHostParams(t *testing.T) {
	// No default_profile, so a choice between several matches is an error.
	cfgPath := filepath.Join(t.TempDir(), ".databrickscfg")
	require.NoError(t, os.WriteFile(cfgPath, []byte(""), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", cfgPath)

	spog := profile.Profiles{
		{Name: "ws1", Host: "https://spog.test", AccountID: "acc-1", WorkspaceID: "1001"},
		{Name: "ws2", Host: "https://spog.test", AccountID: "acc-1", WorkspaceID: "1002"},
		{Name: "acct", Host: "https://spog.test", AccountID: "acc-1", WorkspaceID: profile.WorkspaceIDNone},
		{Name: "other-acct", Host: "https://spog.test", AccountID: "acc-2"},
	}
	classic := profile.Profiles{
		{Name: "classic", Host: "https://adb-1001.test"},
	}
	staleAccount := profile.Profiles{
		{Name: "logfood", Host: "https://ws.test", AccountID: "stale-account"},
	}
	idInHost := profile.Profiles{
		{Name: "p1", Host: "https://spog.test/?o=1001"},
		{Name: "p2", Host: "https://spog.test/?o=1002"},
		{Name: "with-id", Host: "https://spog.test", WorkspaceID: "1003"},
	}
	accountOnly := profile.Profiles{
		{Name: "acct", Host: "https://spog.test", AccountID: "acc-1"},
		{Name: "acct2", Host: "https://spog.test", AccountID: "acc-2", WorkspaceID: profile.WorkspaceIDNone},
	}
	accountInHost := profile.Profiles{
		{Name: "a1", Host: "https://acct.test/?a=acc-1"},
		{Name: "a2", Host: "https://acct.test/?a=acc-2"},
	}
	connection := profile.Profiles{
		{Name: "conn", Host: "https://spog.test", AccountID: "acc-1", WorkspaceID: "my-conn"},
	}
	defaultPort := profile.Profiles{
		{Name: "port", Host: "https://h.test:443", WorkspaceID: "1002"},
		{Name: "plain", Host: "https://h.test", WorkspaceID: "1001"},
	}
	mixed := profile.Profiles{
		{Name: "no-id", Host: "https://mixed.test"},
		{Name: "with-id", Host: "https://mixed.test", WorkspaceID: "1002"},
	}

	cases := []struct {
		name     string
		profiles profile.Profiles
		arg      string
		want     string
		wantErr  string
	}{
		{
			name:     "workspace ID",
			profiles: spog,
			arg:      "https://spog.test?o=1002",
			want:     "ws2",
		},
		{
			name:     "workspace ID with trailing slash",
			profiles: spog,
			arg:      "https://spog.test/?o=1001",
			want:     "ws1",
		},
		{
			name:     "workspace ID without scheme",
			profiles: spog,
			arg:      "spog.test?o=1002",
			want:     "ws2",
		},
		{
			name:     "workspace ID as ?w=",
			profiles: spog,
			arg:      "https://spog.test?w=1002",
			want:     "ws2",
		},
		{
			name:     "workspace and account ID",
			profiles: spog,
			arg:      "https://spog.test?o=1002&a=acc-1",
			want:     "ws2",
		},
		{
			name:     "workspace ID of another account",
			profiles: spog,
			arg:      "https://spog.test?o=1002&a=acc-2",
			wantErr:  "no profile for host",
		},
		{
			name:     "unknown workspace ID skips account profiles",
			profiles: spog,
			arg:      "https://spog.test?o=9999",
			wantErr:  "no profile for host",
		},
		{
			name:     "account ID",
			profiles: spog,
			arg:      "https://spog.test?a=acc-2",
			want:     "other-acct",
		},
		{
			name:     "account ID shared by several profiles",
			profiles: spog,
			arg:      "https://spog.test?a=acc-1",
			wantErr:  "multiple profiles found",
		},
		{
			name:     "profile without workspace ID",
			profiles: classic,
			arg:      "https://adb-1001.test/?o=1001",
			want:     "classic",
		},
		{
			name:     "profile without account ID",
			profiles: classic,
			arg:      "https://adb-1001.test?a=acc-1",
			want:     "classic",
		},
		{
			name:     "only profile with a leftover account ID",
			profiles: staleAccount,
			arg:      "https://ws.test/?o=2001",
			want:     "logfood",
		},
		{
			name:     "workspace ID in the profile host",
			profiles: idInHost,
			arg:      "https://spog.test?o=1002",
			want:     "p2",
		},
		{
			name:     "workspace ID no profile records, with IDs in hosts",
			profiles: idInHost,
			arg:      "https://spog.test?o=1009",
			wantErr:  "no profile for host",
		},
		{
			name:     "account profiles when no profile records a workspace ID",
			profiles: accountOnly,
			arg:      "https://spog.test?o=1002&a=acc-1",
			want:     "acct",
		},
		{
			name:     "?w=none is no workspace ID",
			profiles: spog,
			arg:      "https://spog.test?w=none&a=acc-2",
			want:     "other-acct",
		},
		{
			name:     "host canonicalized as before",
			profiles: spog,
			arg:      "SPOG.test:443?o=1002",
			wantErr:  "no profile found matching host",
		},
		{
			name:     "account ID in the profile host",
			profiles: accountInHost,
			arg:      "https://acct.test?a=acc-2",
			want:     "a2",
		},
		{
			name:     "?w=none against a connection-style profile ID",
			profiles: connection,
			arg:      "https://spog.test?w=none",
			want:     "conn",
		},
		{
			name:     "connection-style workspace ID counts as unknown",
			profiles: connection,
			arg:      "https://spog.test/?o=1002",
			want:     "conn",
		},
		{
			name:     "connection-style URL ID and numeric profile IDs",
			profiles: spog,
			arg:      "https://spog.test/?w=my-conn",
			wantErr:  "multiple profiles found",
		},
		{
			name:     "host spelling first, then workspace ID",
			profiles: defaultPort,
			arg:      "https://h.test?o=1002",
			wantErr:  "no profile for host",
		},
		{
			name:     "host spelling with port, then workspace ID",
			profiles: defaultPort,
			arg:      "https://h.test:443?o=1002",
			want:     "port",
		},
		{
			name:     "recorded workspace ID wins",
			profiles: mixed,
			arg:      "https://mixed.test?o=1002",
			want:     "with-id",
		},
		{
			name:     "profile without workspace ID when none records it",
			profiles: mixed,
			arg:      "https://mixed.test?o=1001",
			want:     "no-id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := cmdio.MockDiscard(t.Context())
			resolved, err := resolveHostToProfile(ctx, tc.arg, profile.InMemoryProfiler{Profiles: tc.profiles})
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, resolved)
		})
	}
}

func TestResolveHostToProfileReadsProfileHostAsLogin(t *testing.T) {
	cases := []struct {
		name        string
		profileHost string
		otherHost   string
		host        string
		want        string
		wantErr     string
	}{
		{
			name:        "trailing slash names another workspace",
			profileHost: "https://h.test/?o=1002/",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "trailing slash names this workspace",
			profileHost: "https://h.test/?o=1002/",
			host:        "https://h.test/?o=1002",
			want:        "p",
		},
		{
			name:        "workspace ID that is not a number",
			profileHost: "https://h.test/?o=ws-1002",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "invalid escaping",
			profileHost: "https://h.test/?o=%zz",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "URL with a trailing slash names this workspace",
			profileHost: "https://h.test/?o=1002",
			otherHost:   "https://h.test/?o=1001",
			host:        "https://h.test/?o=1002/",
			want:        "p",
		},
		{
			name:        "URL with a workspace ID that is not a number",
			profileHost: "https://h.test/?o=1001",
			host:        "https://h.test/?o=ws-1002",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "repeated parameter hides the workspace in the profile host",
			profileHost: "https://h.test/?o=&o=1002/",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "repeated parameter hides the workspace in the URL",
			profileHost: "https://h.test/?o=1001",
			host:        "https://h.test/?o=&o=ws-1002",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "host without a scheme",
			profileHost: "10.0.0.5:8443",
			host:        "10.0.0.5:8443",
			want:        "p",
		},
		{
			name:        "host without a scheme names this workspace",
			profileHost: "10.0.0.5:8443/?o=1002",
			otherHost:   "10.0.0.5:8443/?o=1001",
			host:        "10.0.0.5:8443/?o=1002",
			want:        "p",
		},
		{
			name:        "bad escape in a pair that names no workspace",
			profileHost: "https://h.test/?x=100%",
			host:        "https://h.test/?o=1001",
			want:        "p",
		},
		{
			name:        "workspace in the fragment, not the query",
			profileHost: "https://h.test/?o=1001",
			host:        "https://h.test/#?o=1002",
			want:        "p",
		},
		{
			name:        "repeated parameter hides the account in the URL",
			profileHost: "https://h.test/?a=acc-1",
			host:        "https://h.test/?a=&a=acc-2",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "repeated parameter hides the account in the profile host",
			profileHost: "https://h.test/?a=&a=acc-2",
			host:        "https://h.test/?a=acc-1",
			wantErr:     "no profile for host",
		},
		{
			name:        "escaped key names the workspace in the URL",
			profileHost: "https://h.test/?o=1001",
			host:        "https://h.test/?%6F=ws-1002",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "escaped key names the workspace in the profile host",
			profileHost: "https://h.test/?%6F=ws-1002",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "repeated w parameter hides the workspace in the URL",
			profileHost: "https://h.test/?w=abc",
			host:        "https://h.test/?w=&w=xyz",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "workspace_id that is not a number in the URL",
			profileHost: "https://h.test/?o=1001",
			host:        "https://h.test/?workspace_id=ws-1002",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "repeated account_id parameter hides the account in the URL",
			profileHost: "https://h.test/?a=acc-1",
			host:        "https://h.test/?account_id=&account_id=acc-2",
			wantErr:     "cannot read the workspace or account ID",
		},
		{
			name:        "account profile next to a profile host whose workspace can't be read",
			profileHost: "https://h.test/?o=ws-1002",
			otherHost:   "https://h.test/?a=acc-1",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "profile host with a hidden account next to a profile host whose workspace can't be read",
			profileHost: "https://h.test/?o=ws-1002",
			otherHost:   "https://h.test/?a=&a=acc-1",
			host:        "https://h.test/?o=1001",
			wantErr:     "no profile for host",
		},
		{
			name:        "no workspace in the profile host",
			profileHost: "https://h.test",
			host:        "https://h.test/?o=1001",
			want:        "p",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profiles := profile.Profiles{{Name: "p", Host: tc.profileHost}}
			if tc.otherHost != "" {
				profiles = append(profiles, profile.Profile{Name: "other", Host: tc.otherHost})
			}
			profiler := profile.InMemoryProfiler{Profiles: profiles}
			got, err := resolveHostToProfile(t.Context(), tc.host, profiler)
			if tc.wantErr != "" {
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

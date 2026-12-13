package fakeworkspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChildEnviron(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HTTPS_PROXY=http://proxy.test:3128",
		"DATABRICKS_HOST=https://real.test",
		"DATABRICKS_TOKEN=dapi-secret",
		"DATABRICKS_CLIENT_SECRET=secret",
		"DATABRICKS_CONFIG_PROFILE=prod",
		"DATABRICKS_OIDC_TOKEN=oidc-secret",
		"DATABRICKS_CLI_PATH=/bin/databricks",
		"DATABRICKS_CONFIG_FILE=/home/me/custom.databrickscfg",
		"ARM_CLIENT_SECRET=registry-secret",
		"GOOGLE_CREDENTIALS={}",
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN=gh-token",
		EnvVar + "=",
	}
	got := ChildEnviron(base, Mode{Enabled: true, Name: InternalName}, Identity{Host: "https://real.test", WorkspaceID: "42"})

	assert.Contains(t, got, "PATH=/usr/bin")
	assert.Contains(t, got, "HTTPS_PROXY=http://proxy.test:3128")
	assert.Contains(t, got, EnvVar+"=internal")
	assert.Contains(t, got, "DATABRICKS_HOST="+DefaultHost)
	assert.Contains(t, got, "DATABRICKS_TOKEN="+DummyToken)
	assert.Contains(t, got, "DATABRICKS_AUTH_TYPE=pat")
	assert.Contains(t, got, "DATABRICKS_CLIENT_SECRET=")
	assert.Contains(t, got, "DATABRICKS_CONFIG_PROFILE=")
	assert.Contains(t, got, HostEnvVar+"=https://real.test")
	assert.Contains(t, got, "DATABRICKS_WORKSPACE_ID=42")
	assert.NotContains(t, got, "DATABRICKS_HOST=https://real.test")
	assert.NotContains(t, got, "DATABRICKS_TOKEN=dapi-secret")
	assert.NotContains(t, got, "DATABRICKS_CLIENT_SECRET=secret")
	assert.NotContains(t, got, "DATABRICKS_OIDC_TOKEN=oidc-secret")
	assert.Contains(t, got, "DATABRICKS_CLI_PATH=/bin/databricks")
	assert.Contains(t, got, "DATABRICKS_CONFIG_FILE=/home/me/custom.databrickscfg")
	// Cloud-generic variables serve builds and hooks too.
	assert.Contains(t, got, "ARM_CLIENT_SECRET=registry-secret")
	assert.Contains(t, got, "GOOGLE_CREDENTIALS={}")
	assert.Contains(t, got, "ACTIONS_ID_TOKEN_REQUEST_TOKEN=gh-token")

	// Each variable appears once, so the child cannot pick an earlier value.
	seen := map[string]bool{}
	for _, kv := range got {
		k, _, _ := strings.Cut(kv, "=")
		assert.False(t, seen[k], "duplicate %s", k)
		seen[k] = true
	}
}

func TestChildEnvironWithoutHostKeepsInheritedHost(t *testing.T) {
	got := ChildEnviron([]string{HostEnvVar + "=https://parent.test"}, Mode{Enabled: true, Name: InternalName}, Identity{})
	assert.Contains(t, got, HostEnvVar+"=https://parent.test")
}

func TestChildEnvBlanksEverySDKVariable(t *testing.T) {
	got := ChildEnv(Mode{Enabled: true, Name: InternalName}, Identity{Host: "https://real.test"})
	for _, attr := range config.ConfigAttributes {
		for _, name := range attr.EnvVars {
			v, ok := got[name]
			if childEnvPassThrough[attr.Name] || !strings.HasPrefix(name, "DATABRICKS_") {
				assert.False(t, ok, "%s is inherited", name)
				continue
			}
			require.True(t, ok, name)
			switch name {
			case "DATABRICKS_HOST":
				assert.Equal(t, DefaultHost, v)
			case "DATABRICKS_TOKEN":
				assert.Equal(t, DummyToken, v)
			case "DATABRICKS_AUTH_TYPE":
				assert.Equal(t, "pat", v)
			default:
				assert.Empty(t, v, name)
			}
		}
	}
}

func TestResolveIdentityHonorsHostVariable(t *testing.T) {
	s := newSentinel(t)
	writeConfigFile(t, "[p]\nhost = https://other.test\n")
	ctx := env.Set(t.Context(), HostEnvVar, "https://parent.test")

	id, err := ResolveIdentity(env.Set(ctx, EnvVar, ""), &config.Config{Profile: "p"})
	require.NoError(t, err)
	assert.Equal(t, Identity{Host: "https://parent.test"}, id)
	s.assertUntouched(t)

	ctx2 := env.Set(env.Set(ctx, HostEnvVar, "Parent.test/x"), "DATABRICKS_WORKSPACE_ID", "42")
	id, err = ResolveIdentity(env.Set(ctx2, EnvVar, ""), &config.Config{})
	require.NoError(t, err)
	assert.Equal(t, Identity{Host: "https://parent.test", WorkspaceID: "42"}, id)

	// Outside fake workspace mode the variable means nothing.
	id, err = ResolveIdentity(ctx, &config.Config{Profile: "p"})
	require.NoError(t, err)
	assert.Equal(t, "https://other.test", id.Host)
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"https://my-workspace.test":         "https://my-workspace.test",
		"https://My-Workspace.test/":        "https://my-workspace.test",
		"my-workspace.test":                 "https://my-workspace.test",
		" https://my-workspace.test/x?o=1 ": "https://my-workspace.test",
		"http://127.0.0.1:8080":             "http://127.0.0.1:8080",
	} {
		got, err := NormalizeHost(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	_, err := NormalizeHost("https://")
	assert.Error(t, err)
}

// envContext makes this process's environment environ, as a child started with it sees, and
// returns the test's context.
func envContext(t *testing.T, environ []string) context.Context {
	testutil.CleanupEnvironment(t)
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	return t.Context()
}

// A CLI that a child of a command on an external fake starts uses the same fake: the same
// mode, the same host, and the fake's profile from the same custom config file.
func TestNestedCLIFindsSameExternalFake(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.databrickscfg")
	require.NoError(t, os.WriteFile(path, []byte("[my-fake]\nhost = http://127.0.0.1:8080\n"), 0o600))

	parentMode := Mode{Enabled: true, Name: "my-fake"}
	parent := &Session{Mode: parentMode, Identity: Identity{Host: "https://ws.test", WorkspaceID: "7"}, Root: "/bundle"}
	environ := ChildEnviron([]string{"PATH=/usr/bin", "DATABRICKS_CONFIG_FILE=" + path}, parentMode, parent.Identity)
	assert.Contains(t, environ, "DATABRICKS_CONFIG_FILE="+path)

	ctx := envContext(t, environ)
	assert.Equal(t, parentMode, GetMode(ctx))

	id, err := ResolveIdentity(ctx, &config.Config{})
	require.NoError(t, err)
	assert.Equal(t, parent.Identity, id)
	assert.Equal(t, parent.Dir(), (&Session{Mode: GetMode(ctx), Identity: id, Root: "/bundle"}).Dir())

	// The external backend finds where the fake listens in the same file.
	fake, err := externalFakeURL(ctx, GetMode(ctx).Name)
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:8080", fake.String())
}

// A child answers as the service principal of the command that started it, or as a user when
// that command does, even if a principal was passed down from further up.
func TestChildEnvironPassesServicePrincipal(t *testing.T) {
	const appID = "aaaaaaaa-bbbb-4ccc-dddd-eeeeeeeeeeee"
	mode := Mode{Enabled: true, Name: InternalName}
	inherited := []string{PrincipalEnvVar + "=" + appID, "DATABRICKS_CLIENT_ID=" + appID}

	got := ChildEnviron(nil, mode, Identity{Host: "https://ws.test", ServicePrincipal: appID})
	assert.Contains(t, got, PrincipalEnvVar+"="+appID)
	assert.Contains(t, got, "DATABRICKS_CLIENT_ID=")

	ctx := envContext(t, got)
	id, err := ResolveIdentity(ctx, &config.Config{})
	require.NoError(t, err)
	assert.Equal(t, Identity{Host: "https://ws.test", ServicePrincipal: appID}, id)

	got = ChildEnviron(inherited, mode, Identity{Host: "https://ws.test"})
	assert.Contains(t, got, PrincipalEnvVar+"=")
	assert.NotContains(t, got, PrincipalEnvVar+"="+appID)
	assert.NotContains(t, got, "DATABRICKS_CLIENT_ID="+appID)

	// Before the fake is open the host is not known, and both stay as inherited.
	got = ChildEnviron(inherited, mode, Identity{})
	assert.Contains(t, got, PrincipalEnvVar+"="+appID)
}

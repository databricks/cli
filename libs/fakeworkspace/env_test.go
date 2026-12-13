package fakeworkspace

import (
	"strings"
	"testing"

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

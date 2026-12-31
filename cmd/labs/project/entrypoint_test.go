package project

import (
	"testing"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A bundle-aware command outside a bundle, with no login.json, uses auth from
// the environment like any other command.
func TestGetLoginConfigBundleAwareUsesEnvAuthOutsideBundle(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx := env.WithUserHomeDir(t.Context(), t.TempDir())
	ctx = env.Set(ctx, "DATABRICKS_HOST", "https://example.test")
	ctx = env.Set(ctx, "DATABRICKS_TOKEN", "dapi123")
	rootDir, err := PathInLabs(ctx, "blueprint")
	require.NoError(t, err)
	e := &Entrypoint{
		Project:       &Project{Name: "blueprint", rootDir: rootDir},
		IsBundleAware: true,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)

	_, cfg, err := e.getLoginConfig(cmd)
	require.NoError(t, err)
	assert.Equal(t, "https://example.test", cfg.Host)
}

func TestEnvOverridesAttributeHost(t *testing.T) {
	var host *config.ConfigAttribute
	for i := range config.ConfigAttributes {
		if config.ConfigAttributes[i].Name == "host" {
			host = &config.ConfigAttributes[i]
		}
	}
	require.NotNil(t, host)
	profileCfg := &config.Config{Host: "https://accounts.example.test/"}

	for _, same := range []string{"accounts.example.test", "https://ACCOUNTS.example.test:443", " https://accounts.example.test "} {
		assert.False(t, envOverridesAttribute(host, &config.Config{Host: same}, profileCfg), same)
	}
	assert.True(t, envOverridesAttribute(host, &config.Config{Host: "https://other.example.test"}, profileCfg))
}

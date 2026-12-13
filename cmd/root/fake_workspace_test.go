package root

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupFakeWorkspace turns fake workspace mode on with the built-in fake, in an empty working
// directory, with the given .databrickscfg, and with every connection refused. It returns the
// command and what the command writes to stderr.
func setupFakeWorkspace(t *testing.T, databricksCfg string) (*cobra.Command, *bytes.Buffer) {
	testutil.CleanupEnvironment(t)
	// No helper such as az may run.
	t.Setenv("PATH", "")
	dir := t.TempDir()
	t.Chdir(dir)

	configFile := filepath.Join(dir, ".databrickscfg")
	require.NoError(t, os.WriteFile(configFile, []byte(databricksCfg), 0o600))
	t.Setenv("DATABRICKS_CONFIG_FILE", configFile)
	t.Setenv(fakeworkspace.EnvVar, "")

	t.Cleanup(fakeworkspace.InstallBackstop())

	ctx, stderr := cmdio.NewTestContextWithStderr(t.Context())
	t.Cleanup(func() { _ = fakeworkspace.CloseAll(ctx) })
	return newRootCommand(ctx), stderr
}

func TestFakeWorkspaceMustWorkspaceClientUsesProfileHost(t *testing.T) {
	cmd, stderr := setupFakeWorkspace(t, `
[DEFAULT]
host = https://my-workspace.cloud.databricks.test
token = real-token
`)

	require.NoError(t, MustWorkspaceClient(cmd, nil))
	w := cmdctx.WorkspaceClient(cmd.Context())
	assert.Equal(t, "https://my-workspace.cloud.databricks.test", w.Config.Host)
	assert.Equal(t, fakeworkspace.DummyToken, w.Config.Token)
	assert.Same(t, w.Config, cmdctx.ConfigUsed(cmd.Context()))
	assert.Equal(t, `Using fake workspace "internal" in place of https://my-workspace.cloud.databricks.test`+"\n", stderr.String())

	// The fake answers, with the network refused.
	me, err := w.CurrentUser.Me(cmd.Context(), iam.MeRequest{})
	require.NoError(t, err)
	assert.Equal(t, "tester@databricks.com", me.UserName)
}

func TestFakeWorkspaceMustWorkspaceClientProfileFlag(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, `
[DEFAULT]
host = https://default.cloud.databricks.test
token = real-token

[other]
host = https://other.cloud.databricks.test
`)
	require.NoError(t, cmd.Flag("profile").Value.Set("other"))

	require.NoError(t, MustWorkspaceClient(cmd, nil))
	w := cmdctx.WorkspaceClient(cmd.Context())
	assert.Equal(t, "https://other.cloud.databricks.test", w.Config.Host)
	assert.Equal(t, fakeworkspace.DummyToken, w.Config.Token)
}

func TestFakeWorkspaceMustWorkspaceClientWithoutHost(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, "")

	require.NoError(t, MustWorkspaceClient(cmd, nil))
	w := cmdctx.WorkspaceClient(cmd.Context())
	assert.Equal(t, fakeworkspace.DefaultHost, w.Config.Host)
}

func TestFakeWorkspaceMustWorkspaceClientMissingProfile(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, "[DEFAULT]\nhost = https://my-workspace.cloud.databricks.test\n")
	require.NoError(t, cmd.Flag("profile").Value.Set("missing"))

	// As in real mode.
	err := MustWorkspaceClient(cmd, nil)
	assert.ErrorContains(t, err, "missing")
}

func TestFakeWorkspaceMustWorkspaceClientAccountHost(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, `
[DEFAULT]
host = https://accounts.cloud.databricks.com
account_id = 1111
token = real-token
`)

	err := MustWorkspaceClient(cmd, nil)
	assert.ErrorIs(t, err, errNotWorkspaceClient)
}

func TestFakeWorkspaceMustAccountClientRefuses(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, `
[DEFAULT]
host = https://accounts.cloud.databricks.com
account_id = 1111
token = real-token
`)

	err := MustAccountClient(cmd, nil)
	var notSupported fakeworkspace.NotSupportedError
	require.ErrorAs(t, err, &notSupported)
	assert.Equal(t, `"databricks" is not available in fake workspace mode (DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE is set): account-level commands are not supported`, err.Error())
}

func TestFakeWorkspaceMustAnyClientRefusesAccount(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, `
[DEFAULT]
host = https://accounts.cloud.databricks.com
account_id = 1111
token = real-token
`)

	isAccount, err := MustAnyClient(cmd, nil)
	assert.True(t, isAccount)
	assert.ErrorAs(t, err, &fakeworkspace.NotSupportedError{})
}

func TestFakeWorkspaceMustAnyClientWorkspace(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, "[DEFAULT]\nhost = https://my-workspace.cloud.databricks.test\n")

	isAccount, err := MustAnyClient(cmd, nil)
	require.NoError(t, err)
	assert.False(t, isAccount)
	assert.Equal(t, fakeworkspace.DummyToken, cmdctx.WorkspaceClient(cmd.Context()).Config.Token)
}

func TestFakeWorkspaceMustWorkspaceClientInsideBundle(t *testing.T) {
	cmd, _ := setupFakeWorkspace(t, `
[DEFAULT]
host = https://bundle-workspace.cloud.databricks.test
token = real-token
`)
	require.NoError(t, os.WriteFile("databricks.yml", []byte(`
bundle:
  name: fake
workspace:
  host: https://bundle-workspace.cloud.databricks.test
`), 0o600))

	require.NoError(t, MustWorkspaceClient(cmd, nil))
	w := cmdctx.WorkspaceClient(cmd.Context())
	assert.Equal(t, "https://bundle-workspace.cloud.databricks.test", w.Config.Host)
	assert.Equal(t, fakeworkspace.DummyToken, w.Config.Token)

	// Nothing that holds the real profile's token is left as the config used: child processes
	// and error messages read it.
	used := cmdctx.ConfigUsed(cmd.Context())
	assert.Same(t, w.Config, used)
	assert.Equal(t, fakeworkspace.DummyToken, used.Token)

	me, err := w.CurrentUser.Me(cmd.Context(), iam.MeRequest{})
	require.NoError(t, err)
	assert.Equal(t, "tester@databricks.com", me.UserName)
}

func TestFakeWorkspaceRootIsBundleRoot(t *testing.T) {
	testutil.CleanupEnvironment(t)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "databricks.yml"), []byte("bundle:\n  name: x\n"), 0o600))
	sub := filepath.Join(dir, "src", "nested")
	require.NoError(t, os.MkdirAll(sub, 0o700))

	t.Chdir(sub)
	root, err := fakeWorkspaceRoot(t.Context())
	require.NoError(t, err)
	assert.Equal(t, dir, root)

	outside := t.TempDir()
	t.Chdir(outside)
	root, err = fakeWorkspaceRoot(t.Context())
	require.NoError(t, err)
	assert.Equal(t, outside, root)
}

func TestRefuseInFakeWorkspace(t *testing.T) {
	testutil.CleanupEnvironment(t)
	cmd := newRootCommand(t.Context())
	assert.NoError(t, RefuseInFakeWorkspace(cmd, ""))

	t.Setenv(fakeworkspace.EnvVar, "")
	assert.EqualError(t, RefuseInFakeWorkspace(cmd, ""), `"databricks" is not available in fake workspace mode (DATABRICKS_EXPERIMENTAL_FAKE_WORKSPACE is set)`)
}

func TestFakeWorkspaceRealClientConstructorsRefuse(t *testing.T) {
	testutil.CleanupEnvironment(t)
	t.Setenv(fakeworkspace.EnvVar, "")
	ctx := t.Context()
	cfg := &config.Config{Host: "https://my-workspace.cloud.databricks.test", Token: "real-token", HTTPTransport: noNetworkTransport}

	w, err := workspaceClientOrPrompt(ctx, cfg, false)
	assert.Nil(t, w)
	assert.ErrorIs(t, err, errRealClientInFakeWorkspace)

	a, err := accountClientOrPrompt(ctx, cfg, false)
	assert.Nil(t, a)
	assert.ErrorIs(t, err, errRealClientInFakeWorkspace)
}

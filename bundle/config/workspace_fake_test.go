package config

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubBackend struct{}

func (stubBackend) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("stub backend")
}

func (stubBackend) Close(context.Context) error { return nil }

// newRoot returns a directory to keep fakes under. The sessions are closed before it is
// removed, as Windows does not remove a directory with an open lock file.
func newRoot(t *testing.T) string {
	root := t.TempDir()
	t.Cleanup(func() { _ = fakeworkspace.CloseAll(context.WithoutCancel(t.Context())) })
	return root
}

func setupFakeWorkspace(t *testing.T, configFile string) context.Context {
	testutil.CleanupEnvironment(t)
	if configFile != "" {
		path := filepath.Join(t.TempDir(), ".databrickscfg")
		require.NoError(t, os.WriteFile(path, []byte(configFile), 0o600))
		t.Setenv("DATABRICKS_CONFIG_FILE", path)
	}
	t.Cleanup(fakeworkspace.SetBackendForTesting(func(context.Context, fakeworkspace.BackendOptions) (fakeworkspace.Backend, error) {
		return stubBackend{}, nil
	}))
	t.Cleanup(func() { _ = fakeworkspace.CloseAll(context.WithoutCancel(t.Context())) })
	ctx := cmdio.MockDiscard(t.Context())
	return fakeworkspace.WithFixedMode(env.Set(ctx, fakeworkspace.EnvVar, ""))
}

func TestFakeClientProfileAndTargetAgree(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\ntoken = dapi-secret\n")
	w := &Workspace{Host: "https://a.test", Profile: "p"}

	client, session, err := w.FakeClient(ctx, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, "https://a.test", session.Identity.Host)
	assert.Equal(t, "https://a.test", client.Config.Host)
	assert.Equal(t, fakeworkspace.DummyToken, client.Config.Token)
	assert.Equal(t, "https://a.test", w.Host)
}

func TestFakeClientProfileAndTargetDisagree(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\ntoken = dapi-secret\n")
	w := &Workspace{Host: "https://b.test", Profile: "p"}

	_, _, err := w.FakeClient(ctx, newRoot(t))
	assert.ErrorContains(t, err, "doesn’t match the host configured in the bundle")
}

func TestFakeClientHostOnlyProfile(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\n")
	w := &Workspace{Profile: "p"}

	client, _, err := w.FakeClient(ctx, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, "https://a.test", client.Config.Host)
}

func TestFakeClientHostMatchesProfile(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\ntoken = dapi-secret\n[q]\nhost = https://b.test\nworkspace_id = 7\n")
	w := &Workspace{Host: "https://b.test"}

	client, _, err := w.FakeClient(ctx, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, "https://b.test", client.Config.Host)
	// Only the matched profile has this.
	assert.Equal(t, "7", client.Config.WorkspaceID)
	assert.Equal(t, fakeworkspace.DummyToken, client.Config.Token)
}

func TestFakeClientAmbiguousHost(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\n[q]\nhost = https://a.test\n")
	w := &Workspace{Host: "https://a.test"}

	_, _, err := w.FakeClient(ctx, newRoot(t))
	require.Error(t, err)
	names, ok := databrickscfg.AsMultipleProfiles(err)
	assert.True(t, ok)
	assert.Equal(t, []string{"p", "q"}, names)
}

func TestFakeClientNothingNamesAHost(t *testing.T) {
	ctx := setupFakeWorkspace(t, "")
	w := &Workspace{}

	client, session, err := w.FakeClient(ctx, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, fakeworkspace.DefaultHost, session.Identity.Host)
	assert.Equal(t, fakeworkspace.DefaultHost, client.Config.Host)
}

func TestFakeClientMissingProfile(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\n")
	w := &Workspace{Profile: "missing"}

	_, _, err := w.FakeClient(ctx, newRoot(t))
	assert.ErrorContains(t, err, "has no missing profile configured")
}

func TestFakeClientStrictProfileMatch(t *testing.T) {
	ctx := setupFakeWorkspace(t, "[p]\nhost = https://a.test\nworkspace_id = 1\n")
	ctx = env.Set(ctx, bundleenv.StrictProfileMatchVariable, "true")

	_, _, err := (&Workspace{Host: "https://a.test", WorkspaceID: "2"}).FakeClient(ctx, newRoot(t))
	assert.ErrorContains(t, err, "no profile for host https://a.test has workspace_id 2")

	client, _, err := (&Workspace{Host: "https://a.test?o=1"}).FakeClient(ctx, newRoot(t))
	require.NoError(t, err)
	assert.Equal(t, "1", client.Config.WorkspaceID)
}

// As in real mode, the client is built and its first request fails with the SDK's message.
func TestFakeClientUnusableHost(t *testing.T) {
	ctx := setupFakeWorkspace(t, "")
	w := &Workspace{Host: "${var.host}"}

	client, session, err := w.FakeClient(ctx, newRoot(t))
	require.NoError(t, err)
	assert.Nil(t, session)

	_, err = client.CurrentUser.Me(ctx, iam.MeRequest{})
	assert.ErrorContains(t, err, `failed during request visitor: parse "https://${var.host}"`)
}

package bundle

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/databricks/cli/libs/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubBackend struct{}

func (stubBackend) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("stub backend")
}

func (stubBackend) Close(context.Context) error { return nil }

func fakeBundle(t *testing.T) (context.Context, *Bundle) {
	testutil.CleanupEnvironment(t)
	// Created first, so that it is removed after the sessions are closed.
	root := t.TempDir()
	t.Cleanup(fakeworkspace.SetBackendForTesting(func(context.Context, fakeworkspace.BackendOptions) (fakeworkspace.Backend, error) {
		return stubBackend{}, nil
	}))
	t.Cleanup(func() { _ = fakeworkspace.CloseAll(context.WithoutCancel(t.Context())) })

	ctx := cmdio.MockDiscard(t.Context())
	ctx = fakeworkspace.WithFixedMode(env.Set(ctx, fakeworkspace.EnvVar, ""))
	// Credentials the CLI was started with, which no child may see.
	ctx = env.Set(ctx, "DATABRICKS_CLIENT_SECRET", "inherited-secret")
	ctx = env.Set(ctx, "DATABRICKS_CLIENT_ID", "inherited-id")
	ctx = env.Set(ctx, "HTTPS_PROXY", "http://proxy.test:3128")

	b := &Bundle{
		BundleRootPath: root,
		Config:         config.Root{Workspace: config.Workspace{Host: "https://my-workspace.test"}},
	}
	return ctx, b
}

// The Python mutator starts its process with process.Background, which copies this process's
// environment, and adds Bundle.AuthEnv on top.
func TestAuthEnvHidesInheritedCredentialsFromPython(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	ctx, b := fakeBundle(t)

	authEnv, err := b.AuthEnv(ctx)
	require.NoError(t, err)
	require.NotNil(t, b.FakeWorkspace())

	out, err := process.Background(ctx, []string{"sh", "-c", "env"}, process.WithEnvs(authEnv))
	require.NoError(t, err)
	vars := map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			vars[k] = v
		}
	}

	assert.Empty(t, vars["DATABRICKS_CLIENT_SECRET"])
	assert.Empty(t, vars["DATABRICKS_CLIENT_ID"])
	assert.Equal(t, fakeworkspace.DefaultHost, vars["DATABRICKS_HOST"])
	assert.Equal(t, fakeworkspace.DummyToken, vars["DATABRICKS_TOKEN"])
	assert.Equal(t, "pat", vars["DATABRICKS_AUTH_TYPE"])
	assert.Equal(t, "https://my-workspace.test", vars[fakeworkspace.HostEnvVar])
	assert.Equal(t, "http://proxy.test:3128", vars["HTTPS_PROXY"])
	assert.NotContains(t, out, "inherited-secret")
}

func TestChildProcessEnvOutsideFakeModeIsNil(t *testing.T) {
	testutil.CleanupEnvironment(t)
	b := &Bundle{}
	assert.Nil(t, b.ChildProcessEnv(fakeworkspace.WithFixedMode(t.Context())))
}

// bundle run appends a script's env: section, which can interpolate the real host or a
// credential, before it applies ChildProcessEnvFrom.
func TestChildProcessEnvFromOverridesScriptEnv(t *testing.T) {
	ctx, b := fakeBundle(t)
	_, err := b.AuthEnv(ctx)
	require.NoError(t, err)

	got := b.ChildProcessEnvFrom(ctx, []string{
		"PATH=/usr/bin",
		"DATABRICKS_HOST=https://my-workspace.test",
		"DATABRICKS_TOKEN=interpolated-secret",
		"MY_SETTING=kept",
	})
	assert.Contains(t, got, "DATABRICKS_HOST="+fakeworkspace.DefaultHost)
	assert.Contains(t, got, "DATABRICKS_TOKEN="+fakeworkspace.DummyToken)
	assert.Contains(t, got, fakeworkspace.EnvVar+"=internal")
	assert.Contains(t, got, fakeworkspace.HostEnvVar+"=https://my-workspace.test")
	assert.Contains(t, got, "MY_SETTING=kept")
	assert.NotContains(t, got, "DATABRICKS_TOKEN=interpolated-secret")
}

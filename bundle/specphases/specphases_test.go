package specphases

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/logdiag"
	sdkconfig "github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/experimental/mocks"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const specEngineVariable = "DATABRICKS_BUNDLE_ENABLE_EXPERIMENTAL_SPEC_ENGINE"

var specTestUser = &iam.User{UserName: "steve@example.test", DisplayName: "Steve", Id: "1"}

func specTestContext(t *testing.T) context.Context {
	ctx := logdiag.InitContext(cmdio.MockDiscard(t.Context()))
	logdiag.SetCollect(ctx, true)
	return env.Set(ctx, specEngineVariable, "1")
}

func specTestBundle(t *testing.T, files map[string]string) *bundle.Bundle {
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(text), 0o644))
	}
	b, err := bundle.Load(t.Context(), dir)
	require.NoError(t, err)
	return b
}

// specTestClient gives the bundle a client that needs no network, and the current user, so that
// initialize asks the workspace for nothing.
func specTestClient(t *testing.T, ctx context.Context, b *bundle.Bundle) {
	m := mocks.NewMockWorkspaceClient(t)
	m.WorkspaceClient.Config = &sdkconfig.Config{Host: "https://acme.test"}
	b.SetWorkpaceClient(m.WorkspaceClient)
	bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
		b.Config.Workspace.CurrentUser = &config.User{ShortName: "steve", User: specTestUser}
	})
}

const specSideStateBundle = `
bundle:
  name: side
  compute_id: c1
include:
  - resources/*.yml
variables:
  suffix:
    default: one
workspace:
  host: https://acme.test
targets:
  dev:
    default: true
    workspace:
      root_path: /Workspace/side/${var.suffix}
  prod:
    cluster_id: c2
`

const specSideStateJob = `
resources:
  jobs:
    a:
      name: job ${var.suffix}
      max_concurrent_runs: ${var.suffix}
`

func TestSpecLoadSideState(t *testing.T) {
	ctx := specTestContext(t)
	b := specTestBundle(t, map[string]string{
		"databricks.yml":  specSideStateBundle,
		"resources/a.yml": specSideStateJob,
	})
	LoadNamedTarget(ctx, b, "dev")
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))

	require.NotNil(t, b.SpecEngine)
	assert.Equal(t, []string{"resources/*.yml"}, b.IncludePatterns())
	assert.Equal(t, int64(2), b.Metrics.ConfigurationFileCount)
	assert.Equal(t, int64(2), b.Metrics.TargetCount)
	assert.Equal(t, []string{""}, b.ComputeIdWrittenIn)
	assert.Equal(t, []string{"prod"}, b.ClusterIdWrittenIn)
	require.NotNil(t, b.Target)
	assert.Equal(t, "/Workspace/side/${var.suffix}", b.Target.Workspace.RootPath)
	assert.NotNil(t, b.Bitmap)

	assert.Equal(t, "dev", b.Config.Bundle.Target)
	assert.Empty(t, b.Config.Targets)
	assert.Equal(t, []string{filepath.Join("resources", "a.yml")}, b.Config.Include)

	// The locations are those of the files, and a reference in a field that is not a string is
	// kept as text in the dynamic value.
	name := b.Config.GetLocation("resources.jobs.a.name")
	assert.Equal(t, filepath.Join(b.BundleRootPath, "resources", "a.yml"), name.File)
	assert.Equal(t, 5, name.Line)
	runs := b.Config.Value().Get("resources").Get("jobs").Get("a").Get("max_concurrent_runs")
	assert.Equal(t, "${var.suffix}", runs.MustString())
}

func TestSpecLoadKeepsTargets(t *testing.T) {
	ctx := specTestContext(t)
	b := specTestBundle(t, map[string]string{"databricks.yml": specSideStateBundle, "resources/a.yml": specSideStateJob})
	Load(ctx, b)
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))
	require.NotNil(t, b.SpecEngine)
	assert.Len(t, b.Config.Targets, 2)
	assert.Nil(t, b.Target)
}

// The rules of the load see the resources of every target, selected or not.
func TestSpecLoadChecksResourcesOfEveryTarget(t *testing.T) {
	const text = `
bundle:
  name: keys
variables:
  x:
    default: v
targets:
  dev:
    default: true
  prod:
    resources:
      jobs:
        "b_${var.x}":
          name: b
`
	for _, load := range []func(context.Context, *bundle.Bundle){Load, LoadDefaultTarget} {
		ctx := specTestContext(t)
		b := specTestBundle(t, map[string]string{"databricks.yml": text})
		load(ctx, b)
		require.True(t, logdiag.HasError(ctx))
		diags := logdiag.FlushCollected(ctx)
		require.Len(t, diags, 1)
		assert.Equal(t, `resource key "b_${var.x}" must not contain variable references`, diags[0].Summary)
	}
}

func TestSpecLoadIsOffByDefault(t *testing.T) {
	ctx := logdiag.InitContext(cmdio.MockDiscard(t.Context()))
	b := specTestBundle(t, map[string]string{"databricks.yml": specSideStateBundle, "resources/a.yml": specSideStateJob})
	LoadNamedTarget(ctx, b, "dev")
	require.False(t, logdiag.HasError(ctx))
	assert.Nil(t, b.SpecEngine)
	assert.Equal(t, "dev", b.Config.Bundle.Target)
}

// A bundle that loads resources from Python stays on the mutators: its phases run between the
// rules of initialize.
func TestSpecLoadPythonUsesMutators(t *testing.T) {
	ctx := specTestContext(t)
	b := specTestBundle(t, map[string]string{"databricks.yml": "bundle:\n  name: py\npython:\n  resources:\n    - 'resources:load_resources'\n"})
	LoadDefaultTarget(ctx, b)
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))
	assert.Nil(t, b.SpecEngine)
	assert.Equal(t, "default", b.Config.Bundle.Target)
}

func TestSpecLoadReportsDiagnostics(t *testing.T) {
	ctx := specTestContext(t)
	b := specTestBundle(t, map[string]string{"databricks.yml": "bundle:\n  name: x\n  nme: y\n"})
	LoadNamedTarget(ctx, b, "nope")
	require.True(t, logdiag.HasError(ctx))
	diags := logdiag.FlushCollected(ctx)
	require.NotEmpty(t, diags)
	assert.Equal(t, diag.Warning, diags[0].Severity)
	// The engine names a file as the old loader does, with the separators of the machine
	// (TestSpecLoadSideState reads one from the configuration). A logged diagnostic has
	// slashes on every machine: logdiag rewrites the file of every location it logs.
	assert.Equal(t, filepath.ToSlash(filepath.Join(b.BundleRootPath, "databricks.yml")), diags[0].Locations[0].File)
	assert.Equal(t, 3, diags[0].Locations[0].Line)
	assert.Equal(t, diag.Error, diags[len(diags)-1].Severity)
}

// Initialize gives the engine what the command set after the target was selected (the variables
// and the flags) and leaves the state the later phases read.
func TestSpecInitialize(t *testing.T) {
	ctx := specTestContext(t)
	b := specTestBundle(t, map[string]string{"databricks.yml": specSideStateBundle, "resources/a.yml": specSideStateJob})
	LoadNamedTarget(ctx, b, "dev")
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))
	specTestClient(t, ctx, b)

	b.SpecEngine.Vars = []string{"suffix=7"}
	b.SpecEngine.Command = "validate"
	bundle.ApplyFuncContext(ctx, b, func(_ context.Context, b *bundle.Bundle) {
		b.Config.Bundle.Force = true
		b.Config.Workspace.Profile = "p1"
	})
	Initialize(ctx, b)
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))

	assert.Equal(t, "/Workspace/side/7", b.Config.Workspace.RootPath)
	assert.Equal(t, "p1", b.Config.Workspace.Profile)
	assert.Equal(t, "steve@example.test", b.Config.Workspace.CurrentUser.UserName)
	assert.True(t, b.Config.Bundle.Force)
	job := b.Config.Resources.Jobs["a"]
	require.NotNil(t, job)
	assert.Equal(t, "job 7", job.Name)
	assert.Equal(t, 7, job.MaxConcurrentRuns)

	assert.Equal(t, b.BundleRootPath, b.SyncRootPath)
	assert.Equal(t, b.BundleRootPath, b.SyncRoot.Native())
	assert.Equal(t, b.BundleRootPath, b.WorktreeRoot.Native())
	require.NotNil(t, b.InGitRepo)
	assert.False(t, *b.InGitRepo)
	assert.False(t, b.RootPathIsNameTargetScoped)
	require.NotNil(t, b.Telemetry.PresetsNamePrefixIsSet)
	assert.False(t, *b.Telemetry.PresetsNamePrefixIsSet)
	require.NotNil(t, b.Telemetry.RunAsSet)
	assert.False(t, *b.Telemetry.RunAsSet)
	require.NotNil(t, b.Telemetry.UseLegacyRunAs)
	assert.False(t, *b.Telemetry.UseLegacyRunAs)
	// The value the engine resolved is still at the place the file wrote the reference.
	assert.Equal(t, 5, b.Config.GetLocation("resources.jobs.a.name").Line)
	assert.Equal(t, 6, b.Config.GetLocation("resources.jobs.a.max_concurrent_runs").Line)
}

// The preinit script runs before the includes are read, and the postinit one after the rules.
func TestSpecScriptsOrder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the scripts are written for sh")
	}
	ctx := specTestContext(t)
	b := specTestBundle(t, map[string]string{
		"databricks.yml": `
bundle:
  name: hooks
include:
  - generated/*.yml
workspace:
  host: https://acme.test
experimental:
  scripts:
    preinit: |
      mkdir -p generated
      printf 'resources:\n  jobs:\n    made:\n      name: made\n' > generated/job.yml
    postinit: touch postinit.done
`,
	})
	LoadDefaultTarget(ctx, b)
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))
	require.NotNil(t, b.SpecEngine)
	require.Contains(t, b.Config.Resources.Jobs, "made")
	assert.NoFileExists(t, filepath.Join(b.BundleRootPath, "postinit.done"))

	specTestClient(t, ctx, b)
	Initialize(ctx, b)
	require.False(t, logdiag.HasError(ctx), logdiag.FlushCollected(ctx))
	assert.FileExists(t, filepath.Join(b.BundleRootPath, "postinit.done"))
	assert.Equal(t, "made", b.Config.Resources.Jobs["made"].Name)
}

package artifacts

import (
	"path/filepath"
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	bundleenv "github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/fakeworkspace"
	"github.com/stretchr/testify/assert"
)

func TestCheckFakeWorkspaceOutputs(t *testing.T) {
	root := t.TempDir()
	tmp := t.TempDir()
	ctx := env.Set(t.Context(), bundleenv.TempDirVariable, tmp)
	fakeCtx := env.Set(ctx, fakeworkspace.EnvVar, "")

	newBundle := func(a *config.Artifact) *bundle.Bundle {
		return &bundle.Bundle{
			BundleRootPath: root,
			Config:         config.Root{Artifacts: config.Artifacts{"a": a}},
		}
	}

	ok := newBundle(&config.Artifact{
		Path:  root,
		Files: []config.ArtifactFile{{Source: filepath.Join(root, "dist", "x.whl")}},
	})
	assert.NoError(t, checkFakeWorkspaceOutputs(fakeCtx, ok))

	// The fake's own state is not a real deployment's.
	fakeState := newBundle(&config.Artifact{Path: filepath.Join(root, ".databricks", "fake-workspace", "internal", "h")})
	assert.NoError(t, checkFakeWorkspaceOutputs(fakeCtx, fakeState))

	inState := newBundle(&config.Artifact{Path: filepath.Join(root, ".databricks", "bundle", "dev")})
	assert.ErrorContains(t, checkFakeWorkspaceOutputs(fakeCtx, inState), "holds the local state of real deployments")

	outputInState := newBundle(&config.Artifact{
		Path:  root,
		Files: []config.ArtifactFile{{Source: filepath.Join(root, ".databricks", "bundle", "dev", "resources.json")}},
	})
	assert.ErrorContains(t, checkFakeWorkspaceOutputs(fakeCtx, outputInState), "holds the local state of real deployments")

	inTmp := newBundle(&config.Artifact{Path: root, Files: []config.ArtifactFile{{Source: filepath.Join(tmp, "dev", "out.tgz")}}})
	assert.ErrorContains(t, checkFakeWorkspaceOutputs(fakeCtx, inTmp), "holds the local state of real deployments")

	// Real mode is unchanged.
	assert.NoError(t, checkFakeWorkspaceOutputs(ctx, inState))
}

func TestIsWithin(t *testing.T) {
	assert.True(t, isWithin("/a/b", "/a/b"))
	assert.True(t, isWithin("/a/b", "/a/b/c"))
	assert.False(t, isWithin("/a/b", "/a/bc"))
	assert.False(t, isWithin("/a/b", "/a"))
	assert.False(t, isWithin("/a/b", "/a/..b"))
}

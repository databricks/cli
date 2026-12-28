package rules

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/resources"
	"github.com/databricks/cli/bundle/internal/bundletest"
	"github.com/databricks/cli/libs/diag"
	"github.com/databricks/databricks-sdk-go/service/jobs"
	"github.com/databricks/databricks-sdk-go/service/pipelines"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func development(b *bundle.Bundle) diag.Diagnostics {
	return checkDevelopmentMode(b.Config.Bundle.Mode, b.Config.Presets, b.Config.Workspace, b.Config.Workspace.CurrentUser)
}

func production(b *bundle.Bundle) diag.Diagnostics {
	return checkProductionMode(b.Config.Bundle.Mode, b.Target, b.Config.Workspace.CurrentUser, b.Config.Resources)
}

func TestValidateProductionPipelines(t *testing.T) {
	b := &bundle.Bundle{Config: config.Root{
		Bundle: config.Bundle{Mode: config.Production},
		Resources: config.Resources{Pipelines: map[string]*resources.Pipeline{
			"pipeline": {CreatePipeline: pipelines.CreatePipeline{Development: true}}, //nolint:staticcheck // SA1019: pipeline development is deprecated in the SDK but remains a supported bundle config field
		}},
	}}
	require.EqualError(t, production(b).Error(), "target with 'mode: production' cannot include a pipeline with 'development: true'")
}

// A production deployment must set its root path, unless all jobs run as another identity.
func TestProcessTargetModeProduction(t *testing.T) {
	b := bundletest.PresetsBundle(config.Production)
	require.ErrorContains(t, production(b).Error(), "A common practice is to use a username or principal name in this path, i.e. use\n\n  root_path: /Workspace/Users/lennart@company.com/.bundle/${bundle.name}/${bundle.target}")

	for _, key := range []string{"job1", "job2", "job3", "job4"} {
		b.Config.Resources.Jobs[key].RunAs = &jobs.JobRunAs{UserName: "user@company.com"}
	}
	diags := production(b)
	require.NoError(t, diags.Error())
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Recommendation, diags[0].Severity)
}

func TestProcessTargetModeProductionOkForPrincipal(t *testing.T) {
	b := bundletest.PresetsBundle(config.Production)
	b.Config.Workspace.CurrentUser.UserName = "6a3bfb6c-2c5d-4b86-9f63-0f8c39c4a6c1"
	require.NoError(t, production(b).Error())
}

func TestProcessTargetModeProductionOkWithRootPath(t *testing.T) {
	b := bundletest.PresetsBundle(config.Production)
	b.Target = &config.Target{Workspace: &config.Workspace{RootPath: "some-root-path"}}
	require.Empty(t, production(b))
}

func TestCheckTargetMode(t *testing.T) {
	require.Empty(t, checkTargetMode(config.Development))
	require.Empty(t, checkTargetMode(config.Production))
	require.EqualError(t, checkTargetMode("staging").Error(), "unsupported value 'staging' specified for 'mode': must be either 'development' or 'production'")
}

func TestValidateDevelopmentMode(t *testing.T) {
	b := bundletest.PresetsBundle(config.Development)
	require.NoError(t, development(b).Error())

	b = bundletest.PresetsBundle(config.Development)
	b.Config.Workspace.ArtifactPath = "/Volumes/catalog/schema/lennart/libs"
	require.NoError(t, development(b).Error())
	b.Config.Workspace.ArtifactPath = "/Volumes/catalog/schema/libs"
	require.ErrorContains(t, development(b).Error(), "artifact_path should contain the current username or ${workspace.current_user.short_name} to ensure uniqueness when using 'mode: development'")

	b = bundletest.PresetsBundle(config.Development)
	b.Config.Workspace.RootPath = "/Shared/.bundle/x/y/state"
	diags := development(b)
	require.ErrorContains(t, diags.Error(), "root_path must start with '~/' or contain the current username to ensure uniqueness when using 'mode: development'")
	assert.Equal(t, "workspace.root_path", diags[0].Paths[0].String())

	b = bundletest.PresetsBundle(config.Development)
	b.Config.Workspace.FilePath = resources.SnapshotFullPathRef + "/files"
	b.Config.Workspace.ArtifactPath = resources.SnapshotFullPathRef + "/artifacts"
	require.NoError(t, development(b).Error())

	b = bundletest.PresetsBundle(config.Development)
	b.Config.Presets.TriggerPauseStatus = config.Unpaused
	require.ErrorContains(t, development(b).Error(), "target with 'mode: development' cannot set trigger pause status to UNPAUSED by default")

	b = bundletest.PresetsBundle(config.Development)
	b.Config.Presets.NamePrefix = "[prod]"
	diags = development(b)
	require.Len(t, diags, 1)
	assert.Equal(t, diag.Error, diags[0].Severity)

	b = bundletest.PresetsBundle(config.Development)
	b.Config.Workspace.CurrentUser.DomainFriendlyName = "lennartfriendly"
	b.Config.Presets.NamePrefix = "[dev-lennartfriendly]"
	require.NoError(t, development(b).Error())

	for _, prefix := range []string{"[dev-lennart]", "[dev-lennart@company.com]"} {
		b = bundletest.PresetsBundle(config.Development)
		b.Config.Presets.NamePrefix = prefix
		require.NoError(t, development(b).Error(), prefix)
	}
}

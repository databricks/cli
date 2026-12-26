package rules_test

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/rules"
	"github.com/stretchr/testify/assert"
)

func TestArtifactsDynamicVersionPreset(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Presets: config.Presets{ArtifactsDynamicVersion: true},
			Artifacts: config.Artifacts{
				"wheel": {Type: config.ArtifactPythonWheel},
				"jar":   {Type: config.ArtifactJar},
				"nil":   nil,
			},
		},
	}
	rules.Artifacts(t.Context(), b)
	assert.Equal(t, new(true), b.Config.Artifacts["wheel"].DynamicVersion)
	assert.Nil(t, b.Config.Artifacts["jar"].DynamicVersion)
}

// Without the preset, a setting the user wrote is kept.
func TestArtifactsDynamicVersionWithoutPresetKeepsSetting(t *testing.T) {
	b := &bundle.Bundle{
		Config: config.Root{
			Artifacts: config.Artifacts{
				"wheel": {Type: config.ArtifactPythonWheel, DynamicVersion: new(false)},
				"other": {Type: config.ArtifactPythonWheel},
			},
		},
	}
	rules.Artifacts(t.Context(), b)
	assert.Equal(t, new(false), b.Config.Artifacts["wheel"].DynamicVersion)
	assert.Nil(t, b.Config.Artifacts["other"].DynamicVersion)
}

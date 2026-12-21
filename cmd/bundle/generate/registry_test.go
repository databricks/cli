package generate

import (
	"testing"

	"github.com/databricks/cli/bundle/config"
	"github.com/stretchr/testify/assert"
)

func TestGeneratorsAreRegisteredUnderResourceKeys(t *testing.T) {
	supported := config.SupportedResources()
	commands := make(map[string]string, len(generatorCommands))
	for resourceKey, newCommand := range generatorCommands {
		assert.Contains(t, supported, resourceKey, "generator registered under unknown resource key %q", resourceKey)
		commands[resourceKey] = newCommand().Use
	}
	assert.Equal(t, map[string]string{
		"alerts":       "alert",
		"apps":         "app",
		"dashboards":   "dashboard",
		"genie_spaces": "genie-space",
		"jobs":         "job",
		"pipelines":    "pipeline",
	}, commands)
}

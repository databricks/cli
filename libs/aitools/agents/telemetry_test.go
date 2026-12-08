package agents

import (
	"testing"

	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
)

// TestAgentTypeCoversRegistry fails when an agent is added to Registry
// without a matching telemetry enum in agents.AgentType. This is the guard against
// silently logging a new agent as UNSPECIFIED.
func TestAgentTypeCoversRegistry(t *testing.T) {
	for _, a := range Registry {
		assert.NotEqualf(t, protos.AitoolsAgentTypeUnspecified, AgentType(a.Name),
			"agent %q has no telemetry enum: add a case to agents.AgentType and a value to "+
				"AitoolsAgentType in enum.proto (Universe) + aitools_install.go (CLI)", a.Name)
	}
}

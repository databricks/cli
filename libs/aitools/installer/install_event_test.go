package installer

import (
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
)

func TestAgentResultsField(t *testing.T) {
	engineTestEnv(t)
	claude := &agents.Agent{Name: agents.NameClaudeCode}
	codex := &agents.Agent{Name: agents.NameCodex}
	cursor := &agents.Agent{Name: agents.NameCursor}

	outcomes := []AgentOutcome{
		// Successful agents produce no entry; production leaves errorCategory unset.
		{Agent: cursor, Status: OutcomeInstalled},
		{Agent: codex, Status: OutcomeFailed, ErrorCategory: protos.AitoolsErrorCategoryPluginInstallFailed},
		{Agent: claude, Status: OutcomeSkipped, ErrorCategory: protos.AitoolsErrorCategoryUnsupportedScope},
	}

	// Sorted by agent enum, only non-successful agents included.
	want := []protos.AitoolsAgentResult{
		{Agent: protos.AitoolsAgentTypeClaudeCode, ErrorCategory: protos.AitoolsErrorCategoryUnsupportedScope},
		{Agent: protos.AitoolsAgentTypeCodex, ErrorCategory: protos.AitoolsErrorCategoryPluginInstallFailed},
	}
	assert.Equal(t, want, agentResultsField(outcomes))

	assert.Nil(t, agentResultsField(nil))
}

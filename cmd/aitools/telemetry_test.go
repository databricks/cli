package aitools

import (
	"testing"

	"github.com/databricks/cli/libs/aitools/agents"
	"github.com/databricks/cli/libs/aitools/installer"
	"github.com/databricks/cli/libs/telemetry/protos"
	"github.com/stretchr/testify/assert"
)

func TestAgentsField(t *testing.T) {
	cases := []struct {
		name string
		plan []installer.AgentPlanItem
		want []protos.AitoolsAgentType
	}{
		{
			name: "empty plan",
			plan: nil,
			want: nil,
		},
		{
			name: "single agent",
			plan: []installer.AgentPlanItem{{Agent: &agents.Agent{Name: agents.NameClaudeCode}}},
			want: []protos.AitoolsAgentType{protos.AitoolsAgentTypeClaudeCode},
		},
		{
			name: "multiple agents are sorted",
			plan: []installer.AgentPlanItem{
				{Agent: &agents.Agent{Name: agents.NameCursor}},
				{Agent: &agents.Agent{Name: agents.NameClaudeCode}},
				{Agent: &agents.Agent{Name: agents.NameCodex}},
			},
			want: []protos.AitoolsAgentType{
				protos.AitoolsAgentTypeClaudeCode,
				protos.AitoolsAgentTypeCodex,
				protos.AitoolsAgentTypeCursor,
			},
		},
		{
			name: "duplicates are deduplicated",
			plan: []installer.AgentPlanItem{
				{Agent: &agents.Agent{Name: agents.NameClaudeCode}},
				{Agent: &agents.Agent{Name: agents.NameClaudeCode}},
			},
			want: []protos.AitoolsAgentType{protos.AitoolsAgentTypeClaudeCode},
		},
		{
			name: "nil agent entries are skipped",
			plan: []installer.AgentPlanItem{
				{Agent: nil},
				{Agent: &agents.Agent{Name: agents.NameCursor}},
			},
			want: []protos.AitoolsAgentType{protos.AitoolsAgentTypeCursor},
		},
		{
			name: "unknown agent maps to unspecified",
			plan: []installer.AgentPlanItem{{Agent: &agents.Agent{Name: "future-agent"}}},
			want: []protos.AitoolsAgentType{protos.AitoolsAgentTypeUnspecified},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := installer.AgentsField(tc.plan)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestScopeType(t *testing.T) {
	assert.Equal(t, protos.AitoolsInstallScopeGlobal, installer.ScopeType(installer.ScopeGlobal))
	assert.Equal(t, protos.AitoolsInstallScopeProject, installer.ScopeType(installer.ScopeProject))
	assert.Equal(t, protos.AitoolsInstallScopeUnspecified, installer.ScopeType(""))
}

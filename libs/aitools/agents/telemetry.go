package agents

import "github.com/databricks/cli/libs/telemetry/protos"

// AgentType maps a CLI agent registry name to its telemetry enum. Every agent
// in Registry must have a case here; TestAgentTypeCoversRegistry fails
// if one is missing. The default maps genuinely unknown names to Unspecified
// so an older proto never drops an install.
func AgentType(name string) protos.AitoolsAgentType {
	switch name {
	case NameClaudeCode:
		return protos.AitoolsAgentTypeClaudeCode
	case NameCursor:
		return protos.AitoolsAgentTypeCursor
	case NameCodex:
		return protos.AitoolsAgentTypeCodex
	case NameOpenCode:
		return protos.AitoolsAgentTypeOpenCode
	case NameCopilot:
		return protos.AitoolsAgentTypeCopilot
	case NameAntigravity:
		return protos.AitoolsAgentTypeAntigravity
	case NamePi:
		return protos.AitoolsAgentTypePi
	case NameGemini:
		return protos.AitoolsAgentTypeGemini
	case NameGoose:
		return protos.AitoolsAgentTypeGoose
	case NameKiro:
		return protos.AitoolsAgentTypeKiro
	default:
		return protos.AitoolsAgentTypeUnspecified
	}
}

// CallingAgentType returns the agent that drives the CLI, Unspecified when none is detected. The skills commands
// report it as their calling agent too.
func CallingAgentType() protos.AitoolsAgentType {
	a := CallingAgent()
	if a == nil {
		return protos.AitoolsAgentTypeUnspecified
	}
	return AgentType(a.Name)
}

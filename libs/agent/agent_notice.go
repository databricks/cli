package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// NotAnAgentEnv makes the CLI act as if no agent calls it, for example when an eval runs a baseline arm. Agent
// detection reports no agent for the nudges and records, so the CLI shows no agent hints and records no calling
// agent. It also hides the help footer and skips auto-install, which a person would still get.
const NotAnAgentEnv = "DATABRICKS_NOT_AN_AGENT"

// NotAnAgent reports whether DATABRICKS_NOT_AN_AGENT is set to a true value in the context or the environment. An
// invalid value counts as false and is logged at debug level.
func NotAnAgent(ctx context.Context) bool {
	on, _ := env.GetBool(ctx, NotAnAgentEnv)
	if !on {
		if v, _ := env.Lookup(ctx, NotAnAgentEnv); !isFalseValue(v) {
			log.Debugf(ctx, "ignoring %s=%q: not a boolean, so the CLI still detects agents", NotAnAgentEnv, v)
		}
	}
	return on
}

// isFalseValue reports whether v is unset or one of the values env.GetBool reads as false.
func isFalseValue(v string) bool {
	switch strings.ToLower(v) {
	case "", "0", "f", "false", "no", "off":
		return true
	}
	return false
}

// Provider returns the agent name that useragent.AgentProvider reports, or "" when no agent is detected or
// NotAnAgent holds. The CLI's nudges and records of the calling agent (output, telemetry, the CLI's own User-Agent
// pairs) go through it. The SDK's agent request header still reads useragent.AgentProvider directly, so NotAnAgent
// does not reach it.
func Provider(ctx context.Context) string {
	if NotAnAgent(ctx) {
		return ""
	}
	return useragent.AgentProvider()
}

// AgentNotice returns a notice string to append to error messages when an AI
// agent is detected. Returns an empty string for non-agent callers. It is a
// safety note, so NotAnAgent does not drop it.
func AgentNotice() string {
	note := AgentNote("do not retry with the flag suggested above\n" +
		"unless the user has explicitly approved it. The flag bypasses a safety check\n" +
		"and the operation may be irreversible.")
	if note == "" {
		return ""
	}
	return "\n\n" + note
}

// AgentNote returns text as a note addressed to the detected AI agent. Returns
// an empty string for non-agent callers. It reads useragent.AgentProvider, not
// Provider: a note like this asks the agent not to act for the user (approve a
// login, retry with an unapproved flag), so an eval baseline keeps it.
func AgentNote(text string) string {
	name := useragent.AgentProvider()
	if name == "" {
		return ""
	}
	return fmt.Sprintf("Note for AI agents (%s): %s", name, text)
}

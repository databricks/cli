package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/databricks-sdk-go/useragent"
)

// NotAnAgentEnv turns off the CLI's skills hints and aitools nudges, for example when an eval compares the CLI
// with and without skills. It does not change agent detection, so the User-Agent, the quickstart variant,
// telemetry and the safety notes still follow the detected agent.
const NotAnAgentEnv = "DATABRICKS_NOT_AN_AGENT"

// NotAnAgent reports whether DATABRICKS_NOT_AN_AGENT is set to a true value in the context or the environment. An
// invalid value counts as false and is logged at debug level.
func NotAnAgent(ctx context.Context) bool {
	on, _ := env.GetBool(ctx, NotAnAgentEnv)
	if !on {
		if v, _ := env.Lookup(ctx, NotAnAgentEnv); !isFalseValue(v) {
			log.Debugf(ctx, "ignoring %s=%q: not a boolean, so skills hints and aitools nudges stay on", NotAnAgentEnv, v)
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

// AgentNotice returns a notice string to append to error messages when an AI
// agent is detected. Returns an empty string for non-agent callers.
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
// an empty string for non-agent callers.
func AgentNote(text string) string {
	name := useragent.AgentProvider()
	if name == "" {
		return ""
	}
	return fmt.Sprintf("Note for AI agents (%s): %s", name, text)
}

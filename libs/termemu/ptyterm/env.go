package ptyterm

import "strings"

// agentEnvVars are the variables that the Databricks SDK and the CLI read for
// agent detection. The keys are what that detection reads, not all of them
// change prompts and hints: some name a harness, and AIDEVKIT_HOME names an
// installed tool whose version goes into the user agent. The whole list is
// scrubbed so that none of them decides a test's output by accident. The SDK
// names come from listKnownAgents and listKnownMetaHarnesses in the Databricks
// SDK for Go, v0.208.0 (the version in go.mod), and the rest are names the CLI
// and its tools read:
// https://github.com/databricks/databricks-sdk-go/blob/v0.208.0/useragent/agent.go
// https://github.com/databricks/databricks-sdk-go/blob/v0.208.0/useragent/meta_harness.go
// It also mirrors the agent unsets in acceptance/acceptance_test.go, the harness's
// own scrub list. TestScrubEnvMatchesAcceptanceHarness fails when the two lists
// disagree.
var agentEnvVars = map[string]bool{
	"AGENT":                                 true,
	"AI_AGENT":                              true,
	"AIDEVKIT_HOME":                         true,
	"AMP_CURRENT_THREAD_ID":                 true,
	"ANTIGRAVITY_AGENT":                     true,
	"AUGMENT_AGENT":                         true,
	"CLAUDECODE":                            true,
	"CLAUDE_CODE_CHILD_SESSION":             true,
	"CLAUDE_PID":                            true,
	"CLINE_ACTIVE":                          true,
	"CODEX_CI":                              true,
	"COPILOT_CLI":                           true,
	"CURSOR_AGENT":                          true,
	"DATABRICKS_CLI_DISABLE_AGENT_FEATURES": true,
	"DATABRICKS_NOT_AN_AGENT":               true,
	"DATABRICKS_SKILLS_INVOKED":             true,
	"GEMINI_CLI":                            true,
	"GOOSE_TERMINAL":                        true,
	"KIRO":                                  true,
	"OMNIGENT":                              true,
	"OPENCLAW_SHELL":                        true,
	"OPENCODE":                              true,
	"PI_CODING_AGENT":                       true,
	"VSCODE_AGENT":                          true,
	"WINDSURF_AGENT":                        true,
}

// ScrubEnv returns environ without the agent detection variables and without
// COLUMNS and LINES. A shell usually exports COLUMNS and LINES with the size
// of the window that started it, which would hide the size the PTY reports.
// Bash updates them when its checkwinsize option is set:
// https://www.gnu.org/software/bash/manual/bash.html#The-Shopt-Builtin
// Color and CI variables are not touched here. The ptytest binary removes them
// from the children it starts (acceptance/internal/ptytest, canonicalEnv), so a
// test sets them with --env.
func ScrubEnv(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		key, _, _ := strings.Cut(kv, "=")
		if agentEnvVars[key] || key == "COLUMNS" || key == "LINES" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

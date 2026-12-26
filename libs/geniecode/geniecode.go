// Package geniecode holds what the Databricks CLI says about Genie Code CLI, so
// every place that suggests it (the auth success page, the terminal tip,
// quickstart) uses the same install command and copy.
package geniecode

import (
	"context"
	"os/exec"
	"runtime"

	"github.com/databricks/cli/libs/skills"
)

const (
	// Binary is the executable Genie Code CLI puts on PATH.
	Binary = "genie"

	// InstallCommandUnix and InstallCommandWindows match the install steps in
	// the Genie Code CLI docs. Surfaces that can't know the reader's OS (the
	// browser page) show both behind a toggle.
	InstallCommandUnix    = "curl -fsSL https://github.com/databricks/genie-code-cli/releases/latest/download/install.sh | bash"
	InstallCommandWindows = `powershell -ExecutionPolicy Bypass -c "irm https://github.com/databricks/genie-code-cli/releases/latest/download/install.ps1 | iex"`

	DocsURL = "https://docs.databricks.com/aws/en/genie-code/genie-code-cli"

	// Pitch is the one-sentence description shared with the workspace UI.
	Pitch = "Try Genie Code CLI, a local coding agent specialized for data and AI work, with access to your business context. Use it to edit local files, build resources like apps and pipelines, and answer natural language questions about your data."
)

// InstallCommand returns the install command for the OS the CLI runs on.
func InstallCommand() string {
	if runtime.GOOS == "windows" {
		return InstallCommandWindows
	}
	return InstallCommandUnix
}

// Installed reports whether Genie Code CLI is on PATH.
func Installed() bool {
	_, err := exec.LookPath(Binary)
	return err == nil
}

// Disabled reports whether the user turned off the CLI's agent features, which
// also silences every Genie Code CLI suggestion.
func Disabled(ctx context.Context) bool {
	return skills.AgentFeaturesDisabled(ctx)
}

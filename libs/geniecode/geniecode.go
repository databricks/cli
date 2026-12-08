// Package geniecode holds what the Databricks CLI says about Genie Code CLI, so
// every place that suggests it (the auth success page, the terminal tip,
// quickstart) uses the same install command and copy.
package geniecode

import (
	"context"
	"os/exec"

	"github.com/databricks/cli/libs/skills"
)

const (
	// Binary is the executable Genie Code CLI puts on PATH.
	Binary = "genie"

	// InstallCommand is one command for macOS and Linux, so no surface needs
	// an OS switch.
	InstallCommand = "brew install genie"

	DocsURL = "https://docs.databricks.com/aws/en/genie-code/genie-code-cli"

	// Pitch is the one-sentence description shared with the workspace UI.
	Pitch = "Try Genie Code CLI, a local coding agent specialized for data and AI work. Use it to edit local files, build resources like apps and pipelines, and answer natural language questions about your data."
)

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

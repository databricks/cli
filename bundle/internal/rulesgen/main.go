package main

import (
	"fmt"
	"os"
	"path/filepath"
)

const rulesDir = "bundle/config/rules"

// This package is meant to be run from the root of the CLI repo. It reads the //spec: directives
// of the rules in bundle/config/rules (described in its README.md) and writes
// bundle/config/rules/rules_generated.go, which calls the rules in the order their inputs require.
func main() {
	src, err := generate(rulesDir)
	if err == nil {
		err = os.WriteFile(filepath.Join(rulesDir, "rules_generated.go"), src, 0o644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error generating rules: %v\n", err)
		os.Exit(1)
	}
}

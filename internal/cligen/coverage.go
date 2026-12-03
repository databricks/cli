package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// coverageFile lists whether each generated command can call the modular Go SDK, or why
// not: one sorted line per command, "<command>: modular" or "<command>: classic-only:
// <reason>", where the command is as typed after "databricks".
const coverageFile = ".codegen/sdk-go-coverage.txt"

// The services and methods that service.go.tmpl generates no command for.
var (
	excludedServices = []string{
		"command-execution",
		"statement-execution",
		"dbfs",
		"dbsql-permissions",
		"account-access-control-proxy",
		"files",
		"serving-endpoints-data-plane",
	}
	excludedMethods = []string{"put-secret", "upload-file"}
)

// coverage returns the lines of coverageFile for the commands of batch.
func coverage(batch *CommandsBlock, planner *modularPlanner) []string {
	var lines []string
	for _, s := range batch.Services {
		if slices.Contains(excludedServices, s.KebabName()) {
			continue
		}
		for _, m := range s.Methods {
			if slices.Contains(excludedMethods, m.KebabName()) {
				continue
			}
			status := "modular"
			if _, reason := planner.plan(s, m); reason != "" {
				status = "classic-only: " + string(reason)
			}
			lines = append(lines, s.commandGroup()+" "+m.KebabName()+": "+status)
		}
	}
	slices.Sort(lines)
	return lines
}

func writeCoverage(targetDir string, lines []string) error {
	path := filepath.Join(targetDir, coverageFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content := strings.Join(lines, "\n") + "\n"
	return os.WriteFile(path, []byte(content), 0o644)
}

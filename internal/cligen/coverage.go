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

// excludedMethods are the methods that service.go.tmpl generates no command for.
var excludedMethods = []string{"put-secret", "upload-file"}

// coverage returns the lines of coverageFile for the commands of services, the services
// that service.go.tmpl rendered.
func coverage(services []*ServiceJSON, planner *modularPlanner) []string {
	var lines []string
	for _, s := range services {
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

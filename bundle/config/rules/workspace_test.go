package rules

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWithWorkspacePrefix(t *testing.T) {
	for path, expected := range map[string]string{
		"/Users/test":                 "/Workspace/Users/test",
		"/Shared/test":                "/Workspace/Shared/test",
		"/Workspace/Users/test":       "/Workspace/Users/test",
		"/Volumes/Users/test":         "/Volumes/Users/test",
		"~/test":                      "~/test",
		"${workspace.file_path}/test": "${workspace.file_path}/test",
		// Only a path below /Workspace keeps its prefix.
		"/Workspace": "/Workspace/Workspace",
	} {
		assert.Equal(t, expected, withWorkspacePrefix(path), path)
	}
}

func TestRootPathIsNameTargetScoped(t *testing.T) {
	for root, scoped := range map[string]bool{
		"": true, // defaulted
		"~/.bundle/${bundle.name}/${bundle.target}":         true,
		"/Workspace/Shared/${bundle.name}/${bundle.target}": true,
		"~/.bundle/${bundle.name}/${bundle.target}/":        true,
		// Already-resolved segments are indistinguishable from a literal path that
		// happens to match, so they do not count.
		"~/.bundle/test/dev":                              false,
		"~/.bundle/${bundle.target}":                      false,
		"~/.bundle/${bundle.name}":                        false,
		"~/.bundle/${bundle.name}/${bundle.target}/inner": false,
		"/Workspace/Shared/some/path":                     false,
	} {
		assert.Equal(t, scoped, rootPathIsNameTargetScoped(root), root)
	}
}

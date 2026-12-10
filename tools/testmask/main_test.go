package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// taskfileFixture has the tasks LoadTargetMappings requires. Their sources match none of the
// files the tests below change.
const taskfileFixture = `version: '3'

tasks:
  test-exp-aitools:
    sources:
      - experimental/aitools/**
  test-exp-ssh:
    sources:
      - libs/ssh/**
  test-pipelines:
    sources:
      - cmd/pipelines/**
  test-sandbox:
    sources:
      - cmd/sandbox/**
`

// newRepoWithTests makes the current directory a repository whose main branch has an
// acceptance test that runs on cloud and one that does not, and returns a function that runs
// git in it.
func newRepoWithTests(t *testing.T) func(args ...string) {
	t.Helper()
	git := newTestRepo(t)

	writeFile(t, "Taskfile.yml", taskfileFixture)
	writeFile(t, "README.md", "readme\n")
	writeFile(t, "bundle/config.go", "package bundle\n")
	writeFile(t, "acceptance/bundle/cloud/script", "")
	writeFile(t, "acceptance/bundle/cloud/input.txt", "input\n")
	writeFile(t, "acceptance/bundle/cloud/out.test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/local/script", "")
	writeFile(t, "acceptance/bundle/local/out.test.toml", "Cloud = false\n")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	return git
}

func TestSelectTargets(t *testing.T) {
	tests := []struct {
		name        string
		file        string
		message     string
		pullRequest bool
		want        []string
	}{
		{
			name:        "local-only test",
			file:        "acceptance/bundle/local/output.txt",
			pullRequest: true,
			want:        []string{"test"},
		},
		{
			name:        "cloud test",
			file:        "acceptance/bundle/cloud/output.txt",
			pullRequest: true,
			want:        []string{"cloud-select", "test"},
		},
		{
			name: "cloud test outside a pull request",
			file: "acceptance/bundle/cloud/output.txt",
			want: []string{"cloud-select", "test"},
		},
		{
			name:        "code",
			file:        "bundle/config.go",
			pullRequest: true,
			want:        []string{"test"},
		},
		{
			name:        "docs",
			file:        "README.md",
			pullRequest: true,
			want:        []string{},
		},
		{
			name:        "docs with a commit message that names a test",
			file:        "README.md",
			message:     "cloud: TestAccept/bundle/cloud",
			pullRequest: true,
			want:        []string{"cloud-select", "test"},
		},
		{
			name:    "docs with a commit message that names a test, outside a pull request",
			file:    "README.md",
			message: "cloud: TestAccept/bundle/cloud",
			want:    []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			git := newRepoWithTests(t)
			git("checkout", "-q", "-b", "feature")
			writeFile(t, tt.file, "changed\n")
			git("add", ".")
			git("commit", "-q", "-m", "change\n\n"+tt.message)

			targets, err := selectTargets(".", "feature", "main", tt.pullRequest)
			require.NoError(t, err)
			assert.Equal(t, tt.want, targets)
		})
	}
}

func TestSelectTargetsFileMovedOutOfACloudTest(t *testing.T) {
	git := newRepoWithTests(t)
	git("checkout", "-q", "-b", "feature")
	git("mv", "acceptance/bundle/cloud/input.txt", "acceptance/bundle/local/input.txt")
	git("commit", "-q", "-m", "move")

	// The file is now in a local-only test, but the cloud test lost an input and may no
	// longer pass.
	targets, err := selectTargets(".", "feature", "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

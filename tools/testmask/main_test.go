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
// git in it. origin/main is at that commit, as if it had been fetched.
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
	git("update-ref", "refs/remotes/origin/main", "main")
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

// The tests below check out the merge commit GitHub creates for a pull request, as CI does.
// The cloud run tests that commit and selects the tests in which it differs from origin/main,
// which is not always what the pull request changes relative to its base.

func TestSelectTargetsStackedPullRequest(t *testing.T) {
	git := newRepoWithTests(t)

	git("checkout", "-q", "-b", "parent")
	writeFile(t, "acceptance/bundle/cloud/output.txt", "changed\n")
	git("add", ".")
	git("commit", "-q", "-m", "change a cloud test")

	git("checkout", "-q", "-b", "child")
	writeFile(t, "bundle/config.go", "package bundle // changed\n")
	git("add", ".")
	git("commit", "-q", "-m", "change code")

	// The pull request merges child into parent.
	git("checkout", "-q", "--detach", "parent")
	git("merge", "-q", "--no-ff", "-m", "merge", "child")

	// The cloud run of the child also runs the cloud test that its parent changed.
	targets, err := selectTargets(".", "child", "parent", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

func TestSelectTargetsTestRenamedOnMain(t *testing.T) {
	git := newRepoWithTests(t)

	git("checkout", "-q", "-b", "feature")
	writeFile(t, "acceptance/bundle/cloud/input.txt", "changed\n")
	git("add", ".")
	git("commit", "-q", "-m", "change a cloud test")

	git("checkout", "-q", "main")
	git("mv", "acceptance/bundle/cloud", "acceptance/bundle/renamed")
	git("commit", "-q", "-m", "rename the cloud test")
	git("update-ref", "refs/remotes/origin/main", "main")

	// The pull request merges feature into main, where its change lands in the renamed test.
	git("checkout", "-q", "--detach", "main")
	git("merge", "-q", "--no-ff", "-m", "merge", "feature")

	targets, err := selectTargets(".", "feature", "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

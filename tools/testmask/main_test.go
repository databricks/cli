package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
// acceptance test that runs on cloud and one that does not. origin/main is at that commit,
// as if it had been fetched.
func newRepoWithTests(t *testing.T) {
	t.Helper()
	newTestRepo(t)

	writeFile(t, "Taskfile.yml", taskfileFixture)
	writeFile(t, "README.md", "readme\n")
	writeFile(t, "bundle/config.go", "package bundle\n")
	writeFile(t, "acceptance/bundle/cloud/script", "")
	writeFile(t, "acceptance/bundle/cloud/input.txt", "input\n")
	writeFile(t, "acceptance/bundle/cloud/test.toml", "Cloud = true\n")
	writeFile(t, "acceptance/bundle/local/script", "")
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "base")
	git(t, "update-ref", "refs/remotes/origin/main", "main")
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
			want: []string{"test"},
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
			newRepoWithTests(t)
			git(t, "checkout", "-q", "-b", "feature")
			writeFile(t, tt.file, "changed\n")
			git(t, "add", ".")
			git(t, "commit", "-q", "-m", "change\n\n"+tt.message)

			targets, err := selectTargets(".", "feature", "main", tt.pullRequest)
			require.NoError(t, err)
			assert.Equal(t, tt.want, targets)
		})
	}
}

func TestSelectTargetsOldInvariantName(t *testing.T) {
	newRepoWithTests(t)
	git(t, "checkout", "-q", "-b", "feature")
	writeFile(t, "README.md", "changed\n")
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "change\n\naws: TestAccept/bundle/invariant/no_drift")

	_, err := selectTargets(".", "feature", "main", true)
	assert.ErrorContains(t, err, "TestAccept/bundle/invariant/no_drift is now TestInvariant/no_drift")

	// Outside a pull request the message is not read.
	_, err = selectTargets(".", "feature", "main", false)
	assert.NoError(t, err)
}

func TestSelectTargetsFileMovedOutOfACloudTest(t *testing.T) {
	newRepoWithTests(t)
	git(t, "checkout", "-q", "-b", "feature")
	git(t, "mv", "acceptance/bundle/cloud/input.txt", "acceptance/bundle/local/input.txt")
	git(t, "commit", "-q", "-m", "move")

	// The file is now in a local-only test, but the cloud test lost an input and may no
	// longer pass.
	targets, err := selectTargets(".", "feature", "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

func TestSelectTargetsStartsTheCloudRunWhenInDoubt(t *testing.T) {
	newRepoWithTests(t)
	git(t, "checkout", "-q", "-b", "feature")
	commitFile(t, "README.md", "changed\n")

	// Without origin/main there is no telling which tests the cloud run would select.
	git(t, "update-ref", "-d", "refs/remotes/origin/main")

	targets, err := selectTargets(".", "feature", "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select"}, targets)
}

func TestSelectTargetsTakesAnUnreadableCommitMessageToNameTests(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the git wrapper is a shell script")
	}
	newRepoWithTests(t)
	git(t, "checkout", "-q", "-b", "feature")
	commitFile(t, "README.md", "changed\n")

	// A git that cannot read the log and passes every other command on.
	realGit, err := exec.LookPath("git")
	require.NoError(t, err)
	bin := t.TempDir()
	wrapper := "#!/bin/sh\nif [ \"$1\" = log ]; then exit 1; fi\nexec '" + realGit + "' \"$@\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o700))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH")) //nolint:forbidigo // the tools module cannot import libs/env

	targets, err := selectTargets(".", "feature", "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

// The tests below check out the merge commit GitHub creates for a pull request, as CI does.
// The cloud run tests that commit and selects the tests in which it differs from origin/main,
// which is not always what the pull request changes relative to its base.

func TestSelectTargetsStackedPullRequest(t *testing.T) {
	newRepoWithTests(t)

	git(t, "checkout", "-q", "-b", "parent")
	commitFile(t, "acceptance/bundle/cloud/output.txt", "changed\n")

	git(t, "checkout", "-q", "-b", "child")
	commitFile(t, "bundle/config.go", "package bundle // changed\n")

	// The pull request merges child into parent.
	git(t, "checkout", "-q", "--detach", "parent")
	git(t, "merge", "-q", "--no-ff", "-m", "merge", "child")

	// The cloud run of the child also runs the cloud test that its parent changed.
	targets, err := selectTargets(".", "child", "parent", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

func TestSelectTargetsTestRenamedOnMain(t *testing.T) {
	newRepoWithTests(t)

	git(t, "checkout", "-q", "-b", "feature")
	commitFile(t, "acceptance/bundle/cloud/input.txt", "changed\n")

	git(t, "checkout", "-q", "main")
	git(t, "mv", "acceptance/bundle/cloud", "acceptance/bundle/renamed")
	git(t, "commit", "-q", "-m", "rename the cloud test")
	git(t, "update-ref", "refs/remotes/origin/main", "main")

	// The pull request merges feature into main, where its change lands in the renamed test.
	git(t, "checkout", "-q", "--detach", "main")
	git(t, "merge", "-q", "--no-ff", "-m", "merge", "feature")

	targets, err := selectTargets(".", "feature", "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"cloud-select", "test"}, targets)
}

func TestSelectTargetsMainMovedOnAfterTheMerge(t *testing.T) {
	newRepoWithTests(t)

	git(t, "checkout", "-q", "-b", "feature")
	commitFile(t, "acceptance/bundle/local/output.txt", "changed\n")

	// The pull request merges feature into main.
	git(t, "checkout", "-q", "--detach", "main")
	git(t, "merge", "-q", "--no-ff", "-m", "merge", "feature")
	git(t, "branch", "merged")

	// Another pull request then lands a change to the cloud test, and the checkout fetches it.
	git(t, "checkout", "-q", "main")
	commitFile(t, "acceptance/bundle/cloud/output.txt", "changed\n")
	git(t, "update-ref", "refs/remotes/origin/main", "main")
	git(t, "checkout", "-q", "--detach", "merged")

	// That change is not in the merge commit, so the cloud run does not select its test.
	targets, err := selectTargets(".", "feature", "merged^1", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"test"}, targets)
}

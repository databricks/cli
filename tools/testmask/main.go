// Command testmask reads Taskfile.yml to decide which CI jobs should run
// based on the set of files changed in a PR and on the tests its head commit
// message names. It also says whether the PR cloud run has a test to run.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "Usage: %s <head-ref> <base-ref>\n", os.Args[0])
		os.Exit(1)
	}

	headRef := os.Args[1]
	baseRef := os.Args[2]

	// Only pull requests read the commit message: a merge queue commit can carry the PR's
	// message, and its cloud run is skipped anyway. GITHUB_EVENT_NAME is set by GitHub Actions;
	// set it to pull_request to try this locally.
	readCommitMessage := os.Getenv("GITHUB_EVENT_NAME") == "pull_request" //nolint:forbidigo // the tools module cannot import libs/env

	targets, err := selectTargets("../..", headRef, baseRef, readCommitMessage)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	err = json.NewEncoder(os.Stdout).Encode(targets)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error encoding targets: %v\n", err)
		os.Exit(1)
	}
}

// mainRef is the branch the cloud run compares the checked-out commit with.
const mainRef = "origin/main"

// selectTargets returns the targets for the change from baseRef to headRef. root is the
// repository root, whose Taskfile.yml and acceptance tests are read from the working tree.
func selectTargets(root, headRef, baseRef string, readCommitMessage bool) ([]string, error) {
	mappings, err := LoadTargetMappings(filepath.Join(root, "Taskfile.yml"))
	if err != nil {
		return nil, fmt.Errorf("loading target mappings: %w", err)
	}

	changedFiles, err := GetChangedFiles(headRef, baseRef)
	if err != nil {
		return nil, fmt.Errorf("getting changed files: %w", err)
	}

	targets := GetTargets(changedFiles, mappings)

	// The cloud run selects tests by its own comparison, not by the diff of the pull request.
	cloudFiles, err := GetFilesChangedFromMain(mainRef)
	if err != nil {
		return nil, fmt.Errorf("getting files changed from %s: %w", mainRef, err)
	}
	cloud := SelectsCloudTests(root, cloudFiles)

	// Tests named in the head commit message run locally and on cloud, so they take the
	// "test" target and the cloud run even if the changed files alone would not. An
	// unreadable message is not worth failing the run over; the diff still decides.
	if readCommitMessage {
		message, err := GetCommitMessage(headRef)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: ignoring commit message: %v\n", err)
		} else if NamesTests(message) {
			cloud = true
			if !slices.Contains(targets, "test") {
				targets = append(targets, "test")
			}
		}
	}

	if cloud {
		targets = append(targets, cloudSelectTarget)
	}
	slices.Sort(targets)
	return targets, nil
}

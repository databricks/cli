package main

import (
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// commitTestLineRe matches the prefix of a commit message line that names acceptance tests to
// run on cloud, e.g. "aws: TestAccept/bundle/resources/jobs" or "aws: TestInvariant/no_drift".
// It mirrors the parser in acceptance/internal/selection/commit.go, which decides what such a
// line selects (the tools module cannot import it); testmask only needs to know that the line
// is there.
var commitTestLineRe = regexp.MustCompile(`^(aws|azure|gcp|cloud):(.*)$`)

// GetCommitMessage returns the message of the commit at ref.
func GetCommitMessage(ref string) (string, error) {
	out, err := exec.Command("git", "log", "-1", "--format=%B", ref).Output()
	if err != nil {
		return "", fmt.Errorf("failed to read commit message of %s: %w", ref, err)
	}
	return string(out), nil
}

// NamesTests reports whether message has a line naming acceptance tests to run on cloud: a
// cloud prefix followed only by go test names, at least one of them an acceptance test.
func NamesTests(message string) bool {
	return slices.ContainsFunc(commitTestNames(message), isAcceptanceTestName)
}

// RenamedInvariantNames returns a hint for each name in the commit test lines of message that
// the invariant suites had when TestAccept ran them, such as "TestAccept/bundle/invariant/no_drift
// is now TestInvariant/no_drift". Such a name selects nothing (selection.RenamedInvariantName).
func RenamedInvariantNames(message string) []string {
	var hints []string
	for _, name := range commitTestNames(message) {
		rest, ok := strings.CutPrefix(name, oldInvariantName)
		if ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			hints = append(hints, name+" is now TestInvariant"+rest)
		}
	}
	return hints
}

// oldInvariantName is what the invariant suites were named under when TestAccept ran them.
const oldInvariantName = "TestAccept/bundle/invariant"

// commitTestNames returns the go test names on the lines of message that name tests to run on
// cloud: a cloud prefix followed only by go test names.
func commitTestNames(message string) []string {
	var names []string
	for line := range strings.SplitSeq(message, "\n") {
		m := commitTestLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		words := strings.Fields(m[2])
		if slices.ContainsFunc(words, func(word string) bool { return !strings.HasPrefix(word, "Test") }) {
			continue
		}
		names = append(names, words...)
	}
	return names
}

// isAcceptanceTestName reports whether name is TestAccept or TestInvariant or one of their
// subtests, the tests the cloud run selects by name (selection.TestName).
func isAcceptanceTestName(name string) bool {
	for _, test := range []string{"TestAccept", "TestInvariant"} {
		if name == test || strings.HasPrefix(name, test+"/") {
			return true
		}
	}
	return false
}

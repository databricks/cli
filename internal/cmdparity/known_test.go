package cmdparity

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// knownDifference is one entry of the known-differences file, which the SDK-level wire report
// and this suite share. The wire report keys its entries by "method" and this suite by
// "command"; each checks only its own.
type knownDifference struct {
	Command string `json:"command,omitempty"`
	Method  string `json:"method,omitempty"`
	Case    string `json:"case"`
	// Part lists the parts of the run that differ.
	Part []string `json:"part"`
	// Difference says in words how the parts differ.
	Difference string `json:"difference"`
	// RootCause names the file and the behavior that cause the difference.
	RootCause string `json:"root_cause"`
	Fix       string `json:"fix"`
	Accepted  bool   `json:"accepted"`
	// Expected holds, for each listed part, the exact diff that the suite prints for it. An
	// entry that has one passes only that diff; one without passes any difference in the part.
	Expected map[string]string `json:"expected,omitempty"`
}

// suiteEntry reports whether the entry is one that this suite checks: a command's, for one of
// the suite's cases.
func (k knownDifference) suiteEntry() bool {
	return k.Command != "" && slices.Contains(caseNames, k.Case)
}

func loadKnown(path string) ([]knownDifference, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entries []knownDifference
	if err := json.Unmarshal(b, &entries); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var errs []error
	// Two entries for one part would let one of them go stale unnoticed while the other's
	// difference remains, so a part of a case has at most one entry.
	seen := map[[3]string]bool{}
	for i, e := range entries {
		if !e.suiteEntry() {
			continue
		}
		for _, p := range e.Part {
			key := [3]string{e.Command, e.Case, p}
			if seen[key] {
				errs = append(errs, fmt.Errorf("%s: entry %d (%s %s) lists %s, which another entry lists too; describe both differences in one entry", path, i, e.Command, e.Case, p))
			}
			seen[key] = true
		}
		if len(e.Part) == 0 {
			errs = append(errs, fmt.Errorf("%s: entry %d (%s %s) lists no part", path, i, e.Command, e.Case))
		}
		for _, p := range e.Part {
			if !slices.Contains(parts, p) {
				errs = append(errs, fmt.Errorf("%s: entry %d (%s %s) has unknown part %q, want one of %q", path, i, e.Command, e.Case, p, parts))
			}
		}
		for p := range e.Expected {
			if !slices.Contains(e.Part, p) {
				errs = append(errs, fmt.Errorf("%s: entry %d (%s %s) expects a diff of %s, which it doesn't list", path, i, e.Command, e.Case, p))
			}
		}
		if e.Difference == "" || e.RootCause == "" || e.Fix == "" {
			errs = append(errs, fmt.Errorf("%s: entry %d (%s %s) needs a difference, a root_cause and a fix", path, i, e.Command, e.Case))
		}
	}
	return entries, errors.Join(errs...)
}

// checkKnown returns a problem for each part that differs and that no entry for the command's
// case lists, and for each part that an entry lists and that doesn't differ.
func checkKnown(entries []knownDifference, command, caseName string, diffs map[string]string) []string {
	var problems []string
	listed := map[string]bool{}
	for _, e := range entries {
		if e.Command != command || e.Case != caseName {
			continue
		}
		for _, p := range e.Part {
			listed[p] = true
			diff, ok := diffs[p]
			switch want, expected := e.Expected[p]; {
			case !ok:
				problems = append(problems, fmt.Sprintf("stale known difference: %s %s lists %s, which is now the same with both SDKs: remove it from the known-differences file", command, caseName, p))
			case expected && diff != want:
				problems = append(problems, fmt.Sprintf("changed difference in %s of %s %s; fix it, or update the entry's difference, root cause, fix and expected diff, %s:\n%s", p, command, caseName, expectedJSON(p, diff), diff))
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(diffs)) {
		if !listed[p] {
			problems = append(problems, fmt.Sprintf("unlisted difference in %s of %s %s; fix it, or add an entry with its root cause, its fix and the expected diff, %s, to the known-differences file:\n%s", p, command, caseName, expectedJSON(p, diffs[p]), diffs[p]))
		}
	}
	return problems
}

// expectedJSON returns the "expected" member of an entry whose part has diff, ready to paste.
func expectedJSON(part, diff string) string {
	b, err := json.Marshal(map[string]map[string]string{"expected": {part: diff}})
	if err != nil {
		panic(err)
	}
	return strings.TrimSuffix(strings.TrimPrefix(string(b), "{"), "}")
}

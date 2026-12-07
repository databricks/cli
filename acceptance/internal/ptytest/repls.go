package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/databricks/cli/libs/testdiff"
)

// replsEntry is one line of the replacements file that the acceptance harness
// writes to $ACC_REPLS. The harness writes Old, a regular expression, and the
// acceptance scripts append Literal, a value to replace verbatim. See
// acceptance/acceptance_test.go.
type replsEntry struct {
	Old      *string
	Literal  *string
	New      string
	Order    int
	Distinct bool
}

// loadTextFilter returns the replacements of the file at path as a text filter
// for the screen. It returns nil when there is no path, or when the file holds no
// replacement. A path that cannot be read is an error: a missing file would
// otherwise let machine-specific values reach the goldens unreplaced.
//
// The filter is one Stream for the whole run, so a Distinct value is numbered in
// order of first appearance across every piece of output, the same numbering the
// report and the image show. Every Distinct value is indexed, even a lone one,
// which differs from the harness's post-hoc pass that leaves a lone value bare:
// the screen is final once it is written, so it cannot be renumbered later. The
// harness's pass finds nothing left to change in output.txt for that reason.
func loadTextFilter(path string) (func(string) string, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("replacements file: %w", err)
	}
	ctx, err := parseRepls(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(ctx.Repls) == 0 {
		return nil, nil
	}
	return ctx.NewStream().Replace, nil
}

// parseRepls builds the replacements from the JSON lines of a replacements file.
// The result keeps the file's Order values, and Replace applies them in order
// just as the harness does.
func parseRepls(content string) (*testdiff.ReplacementsContext, error) {
	ctx := &testdiff.ReplacementsContext{}
	for i, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e replsEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if e.Old == nil && e.Literal == nil {
			return nil, fmt.Errorf("line %d: neither Old nor Literal is set", i+1)
		}
		if e.Literal != nil {
			// The harness never writes a Distinct literal. Its numbering would need the
			// regular-expression form of the literal, which only the harness builds.
			if e.Distinct {
				return nil, fmt.Errorf("line %d: a Literal cannot be Distinct", i+1)
			}
			ctx.SetWithOrder(*e.Literal, e.New, e.Order)
			continue
		}
		re, err := regexp.Compile(*e.Old)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		ctx.Repls = append(ctx.Repls, testdiff.Replacement{Old: re, New: e.New, Order: e.Order, Distinct: e.Distinct})
	}
	return ctx, nil
}

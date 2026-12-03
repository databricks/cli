package sdkgoparity

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// The files that the suite checks and that -update writes.
const (
	knownDifferencesPath = "known_differences.json"
	reportPath           = "REPORT.md"
)

// knownDifference is one entry of known_differences.json, which this suite shares with the
// command-level parity suite. This suite owns the entries that name a method, the climod key
// of an sdk-go method. The others name a command.
type knownDifference struct {
	Method     string `json:"method"`
	Case       string `json:"case"`
	Part       string `json:"part"`
	Difference string `json:"difference"`
	RootCause  string `json:"root_cause"`
	Fix        string `json:"fix"`
	Accepted   bool   `json:"accepted"`
}

func (d knownDifference) key() string {
	return strings.Join([]string{d.Method, d.Case, d.Part, d.Difference}, "\x00")
}

// knownDifferences returns the entries that the measured findings give, one per method, case,
// part and difference. Two cli_v1 methods can share one sdk-go method, and then share entries.
func knownDifferences(findings []*finding) []knownDifference {
	seen := map[string]bool{}
	var out []knownDifference
	for _, f := range findings {
		d := knownDifference{
			Method:     f.method,
			Case:       f.caseName,
			Part:       f.diff.part,
			Difference: f.diff.detail,
			RootCause:  f.category.cause,
			Fix:        f.category.remedy,
		}
		if !seen[d.key()] {
			seen[d.key()] = true
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b knownDifference) int { return cmp.Compare(a.key(), b.key()) })
	return out
}

// knownDifferencesFile is known_differences.json, split into this suite's entries and the
// raw entries of the command-level suite.
type knownDifferencesFile struct {
	methods []knownDifference
	others  []json.RawMessage
}

func readKnownDifferences(path string) (*knownDifferencesFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &knownDifferencesFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	f := &knownDifferencesFile{}
	for _, entry := range raw {
		var probe struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal(entry, &probe); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if probe.Method == "" {
			f.others = append(f.others, entry)
			continue
		}
		var d knownDifference
		if err := json.Unmarshal(entry, &d); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		f.methods = append(f.methods, d)
	}
	return f, nil
}

// render writes one entry per line, so that a change shows as the lines of its entries.
func (f *knownDifferencesFile) render() ([]byte, error) {
	var lines []string
	for _, d := range f.methods {
		b, err := marshalNoEscape(d)
		if err != nil {
			return nil, err
		}
		lines = append(lines, "  "+string(b))
	}
	for _, raw := range f.others {
		var buf bytes.Buffer
		if err := json.Compact(&buf, raw); err != nil {
			return nil, err
		}
		lines = append(lines, "  "+buf.String())
	}
	return []byte("[\n" + strings.Join(lines, ",\n") + "\n]\n"), nil
}

// marshalNoEscape marshals v without escaping <, > and &, which the descriptions hold.
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// updated returns the file with this suite's entries replaced by measured, keeping the
// owner's acceptance of an entry that is still measured.
func (f *knownDifferencesFile) updated(measured []knownDifference) *knownDifferencesFile {
	accepted := map[string]bool{}
	for _, d := range f.methods {
		accepted[d.key()] = d.Accepted
	}
	out := &knownDifferencesFile{others: f.others}
	for _, d := range measured {
		d.Accepted = accepted[d.key()]
		out.methods = append(out.methods, d)
	}
	return out
}

// compareKnown returns the measured entries that the file doesn't hold, and the file's
// entries of this suite that the run no longer measures or describes otherwise.
func compareKnown(known, measured []knownDifference) (unlisted, stale []knownDifference) {
	byKey := map[string]knownDifference{}
	for _, d := range known {
		byKey[d.key()] = d
	}
	measuredKeys := map[string]bool{}
	for _, d := range measured {
		measuredKeys[d.key()] = true
		k, ok := byKey[d.key()]
		if !ok || k.RootCause != d.RootCause || k.Fix != d.Fix {
			unlisted = append(unlisted, d)
		}
	}
	for _, d := range known {
		if !measuredKeys[d.key()] {
			stale = append(stale, d)
		}
	}
	return unlisted, stale
}

// reportSources describes how the specs and modules that the report measures were made.
const reportSources = `The specs are the ones committed in this repository:

- cli_v1's ` + "`.codegen/cli.json`" + `, generated by genkit's ` + "`update-sdk`" + ` from the OpenAPI spec at the Universe commit in ` + "`.codegen/_openapi_sha`" + `.
- climod's ` + "`.codegen/climod/.codegen/cli.json`" + `, generated by genkit's ` + "`experimental-update-sdk --dir .codegen/climod`" + ` from the descriptor set of the public proto's CLI view at the Universe commit in ` + "`.codegen/climod/.codegen/_last_sha`" + `, or of its sdk-go view at a commit without the CLI view.

The classic SDK is the ` + "`github.com/databricks/databricks-sdk-go`" + ` version in ` + "`go.mod`" + `. The sdk-go modules are the versions of the sdk-go release generated at climod's ` + "`_last_sha`" + `.`

// renderReport writes REPORT.md from a run of the harness.
func renderReport(h *harness, pairs []*pair) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	w("# sdk-go wire parity report\n\n")
	w("Generated by `go test ./internal/sdkgoparity -update`. Do not edit it by hand: change the harness or its categories in `classify_test.go` and regenerate it.\n\n")
	w("For every method of cli_v1's `cli.json` that climod's `cli.json` pairs with an sdk-go method by its join key, the suite builds one input from one synthesized JSON value, sends it once through a classic `WorkspaceClient` or `AccountClient` and once through an sdk-go client from `libs/sdkgo`, to one recording server, and compares the bytes of the method, the path, the query, every header and the body. The User-Agent is compared as a set of segments apart from the ones that name an SDK, with the same first segment, and `traceparent` by its W3C format. It then decodes the same response bytes with both SDKs and compares the classic `json.Marshal` with sdk-go's `MarshalJSON`, the bytes that `-o json` prints.\n\n")
	w("The input sets every field of the classic request: path, query and body fields, nested messages, enums, maps, lists, int64 values above 2^53, timestamps, durations and field masks. Strings hold a space, so that the path and the query show their escaping. A field mask names every top-level field of the message it masks. The response sets every field of the classic type and of sdk-go's schema.\n\n")
	w("Each method runs these cases:\n\n")
	w("| Case | Input |\n| --- | --- |\n")
	w("| `%s` | Every field of the classic request. |\n", caseRequest)
	w("| `%s` | The same, with only the first member, by JSON name, of each oneof that sdk-go has. Runs when the request sets more than one. |\n", caseRequestOneofMember)
	w("| `%s` | The previous input, with a field mask that also names each oneof of the masked message's message fields, such as `spec.expiration`. Runs when there is such a oneof. |\n", caseRequestOneofGroup)
	w("| `%s` | A response with every field set. |\n", caseResponse)
	w("| `%s` | The same, with only the first member of each oneof. Runs when the response sets more than one. |\n", caseResponseOneofMember)
	w("| `%s` | Whether sdk-go's waiter gives %s. Runs for a method with a waiter. |\n\n", caseResponseWithoutWait, caseResponseNoWaitDetail)
	w("`known_differences.json` holds every difference, one entry per method, case, compared part and difference, with its short root cause and fix. The suite fails on a difference that the file doesn't hold, and on an entry it no longer measures.\n\n")

	w("## Sources\n\n%s\n\n", reportSources)

	paired := 0
	for _, p := range pairs {
		if p.climod != nil {
			paired++
		}
	}
	methods := map[string]bool{}
	for _, f := range h.findings {
		methods[f.name] = true
	}
	w("## Summary\n\n")
	w("Of %d cli_v1 methods, %d pair with an sdk-go method, and the harness finds the methods of both SDKs for %d of them (%d sdk-go methods, since two cli_v1 permission services share one). %d of those have at least one difference.\n\n", len(pairs), paired, h.calledMethods(), len(h.compared), len(methods))
	w("| Category | Differences | Methods | Examples |\n| --- | ---: | ---: | --- |\n")
	byCategory := map[*category][]*finding{}
	for _, f := range h.findings {
		byCategory[f.category] = append(byCategory[f.category], f)
	}
	ordered := slices.Clone(categories)
	slices.SortStableFunc(ordered, func(a, b *category) int { return cmp.Compare(len(byCategory[b]), len(byCategory[a])) })
	for _, c := range ordered {
		fs := byCategory[c]
		if len(fs) == 0 {
			continue
		}
		var examples []string
		for _, f := range examplesOf(fs, 3) {
			examples = append(examples, "`"+f.name+"`")
		}
		w("| [%s](#%s) | %d | %d | %s |\n", c.title, anchor(c.title), len(fs), distinctMethods(fs), strings.Join(examples, ", "))
	}
	w("\n")

	w("## Categories\n\n")
	for _, c := range ordered {
		fs := byCategory[c]
		if len(fs) == 0 {
			continue
		}
		w("### %s\n\n", c.title)
		w("%d differences in %d methods.\n\n", len(fs), distinctMethods(fs))
		w("**Root cause.** %s\n\n", c.rootCause)
		w("**Fix.** %s\n\n", c.fix)
		w("Examples:\n\n")
		for _, f := range examplesOf(fs, 5) {
			w("- `%s` (`%s`, %s, %s): %s\n", f.name, f.method, f.caseName, f.diff.part, inlineCode(shorten(f.diff.detail)))
		}
		w("\n")
	}

	w("## Methods the suite can't compare\n\n")
	w("Each line names a reason and the methods it applies to, with what it applies to in parentheses.\n\n")
	byReason := map[string][]*skip{}
	for _, s := range h.skips {
		byReason[s.reason] = append(byReason[s.reason], s)
	}
	for _, reason := range sortedKeys(byReason) {
		skips := byReason[reason]
		var names []string
		for _, s := range skips {
			name := "`" + s.name + "`"
			if s.detail != "" {
				name += " (" + inlineCode(s.detail) + ")"
			}
			names = append(names, name)
		}
		w("- %s, %d: %s.\n", reason, len(skips), strings.Join(names, ", "))
	}
	return b.String()
}

// calledMethods is the number of cli_v1 methods whose classic and sdk-go methods the harness
// found.
func (h *harness) calledMethods() int {
	n := 0
	for _, count := range h.compared {
		n += count
	}
	return n
}

func distinctMethods(fs []*finding) int {
	seen := map[string]bool{}
	for _, f := range fs {
		seen[f.name] = true
	}
	return len(seen)
}

// examplesOf returns up to n findings of distinct methods, in order.
func examplesOf(fs []*finding, n int) []*finding {
	seen := map[string]bool{}
	var out []*finding
	for _, f := range fs {
		if len(out) == n {
			break
		}
		if !seen[f.name] {
			seen[f.name] = true
			out = append(out, f)
		}
	}
	return out
}

// anchor returns the anchor that GitHub gives a heading.
func anchor(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// shorten cuts a long description for the report. known_differences.json holds it in full.
func shorten(s string) string {
	const limit = 300
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "..."
}

// inlineCode quotes a description as Markdown code, so that its paths and JSON read as is.
func inlineCode(s string) string {
	if strings.Contains(s, "`") {
		return s
	}
	return "`" + strings.ReplaceAll(s, "|", "\\|") + "`"
}

package internal

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/databricks/cli/libs/testserver"
	"github.com/stretchr/testify/require"
)

// Fault mode (-faultcount, -faultcountchanged, -fault) checks that the CLI and the tests survive a single backend error. Each
// test first runs as usual: its outputs must match and its requests are recorded. Then it runs again
// as subtests fault_1, fault_2, ..., each with one request failed (see testserver.RequestFaults),
// and must produce the same outputs. Retry warnings are suppressed by SuppressLines.warn_retry, and
// the failed attempt is dropped from out.requests.txt.
//
// A fault is a pair of a request and a kind (testserver.RequestFaultKinds). A request is named by
// its key (RequestKey) and its occurrence among the requests with that key. All pairs of the clean
// run are sorted by a hash of the seed, the test name and the pair, and fault_k gets the k-th. So
// the faults of a test are distinct, they don't depend on the order the test made its requests in,
// and fault_k is the same fault whatever the count. Requests with the same key are told apart only
// by their occurrence, so with concurrent requests to one key (several jobs/create at once), #n
// can be a different one of them on each run.

// FaultCountFlag is the -faultcount flag: the number of fault runs per test, or "all" for every
// pair. Empty or "0" means none.
var FaultCountFlag string

// FaultCountChangedFlag is the -faultcountchanged flag: like -faultcount, for the tests the branch
// changes (see the selection package). It applies when larger than -faultcount.
var FaultCountChangedFlag string

// FaultSeedFlag is the -faultseed flag: the seed of the draw. Empty means the current git commit.
var FaultSeedFlag string

// FaultFlag is the -fault flag: one fault to run, as "METHOD /path #occurrence kind", instead of a
// draw. Each fault run prints it in its rerun command.
var FaultFlag string

var (
	// faultCount and faultCountChanged are the parsed counts: 0 for none, -1 for all.
	faultCount        int
	faultCountChanged int
	faultSeed         string
	// fixedFault is -fault parsed.
	fixedFault *testserver.RequestFault
)

// faultSpec is the form of -fault and of the faults in the rerun commands.
// The path can contain spaces, so the occurrence and kind are taken from the right.
var faultSpec = regexp.MustCompile(`^(\S+ .+) #(\d+) (\S+)$`)

// FormatFault returns fault in the form -fault takes.
func FormatFault(fault testserver.RequestFault) string {
	return fmt.Sprintf("%s #%d %s", fault.Request, fault.Occurrence, fault.Kind)
}

func parseFaultCount(flag, value string) (int, error) {
	switch value {
	case "", "0":
		return 0, nil
	case "all":
		return -1, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a number of fault runs or \"all\", got %q", flag, value)
	}
	return n, nil
}

// ParseFaultFlags parses the fault flags. It must run before any test starts.
func ParseFaultFlags() error {
	var err error
	if faultCount, err = parseFaultCount("-faultcount", FaultCountFlag); err != nil {
		return err
	}
	if faultCountChanged, err = parseFaultCount("-faultcountchanged", FaultCountChangedFlag); err != nil {
		return err
	}
	fixedFault = nil
	if FaultFlag != "" {
		m := faultSpec.FindStringSubmatch(FaultFlag)
		if m == nil {
			return fmt.Errorf("-fault must be \"METHOD /path #occurrence kind\", got %q", FaultFlag)
		}
		occurrence, _ := strconv.Atoi(m[2])
		fixedFault = &testserver.RequestFault{Request: m[1], Occurrence: occurrence, Kind: m[3]}
		if faultCount != 0 || faultCountChanged != 0 || FaultSeedFlag != "" {
			return errors.New("-fault runs one fault and cannot be combined with -faultcount, -faultcountchanged or -faultseed")
		}
		return nil
	}
	if faultCount == 0 && faultCountChanged == 0 {
		if FaultSeedFlag != "" {
			return errors.New("-faultseed requires -faultcount or -faultcountchanged")
		}
		return nil
	}
	faultSeed = FaultSeedFlag
	if faultSeed == "" {
		out, err := exec.Command("git", "rev-parse", "--short=12", "HEAD").Output()
		if err != nil {
			return fmt.Errorf("-faultseed is not set and the git commit is unknown: %w", err)
		}
		faultSeed = strings.TrimSpace(string(out))
	}
	return nil
}

// FaultMode reports whether any fault flag is set. On the shared testserver, a test's requests
// are told apart by its token, so requests without one, such as host metadata or OAuth, are only
// failed for tests with a testserver of their own.
func FaultMode() bool {
	return faultCount != 0 || faultCountChanged != 0 || fixedFault != nil
}

// FaultModeSummary describes the fault flags in effect, for the log.
func FaultModeSummary() string {
	if fixedFault != nil {
		return "-fault '" + FormatFault(*fixedFault) + "'"
	}
	return fmt.Sprintf("-faultcount %q -faultcountchanged %q -faultseed %s", FaultCountFlag, FaultCountChangedFlag, faultSeed)
}

// SelectsChangedTests reports whether fault mode needs the tests the branch changes.
func SelectsChangedTests() bool {
	return faultCountChanged != 0
}

// FaultCount returns the number of fault runs (-1 for all) for a test, changed or not.
func FaultCount(changed bool) int {
	count := faultCount
	if changed && faultCountChanged != 0 && (faultCountChanged < 0 || (count >= 0 && faultCountChanged > count)) {
		count = faultCountChanged
	}
	return count
}

// These match ids that the output replacements do not cover, such as the testserver's job ids,
// which come from a counter shared by all tests: a path segment that is a number or a long hex
// string, or a long run of hex or of digits within a segment, as in "<sha256>.json" or
// "deploy-8795960485732011403".
var (
	longNumber     = regexp.MustCompile(`^\d{5,}$`)
	longHex        = regexp.MustCompile(`^[0-9a-f]{16,}$`)
	embeddedHex    = regexp.MustCompile(`[0-9a-f]{16,}`)
	embeddedNumber = regexp.MustCompile(`\d{10,}`)
)

// RequestKey names a request: its method, its path and the query values that name the object
// (queryNamesObject), with replace (the test's output replacements) applied and remaining ids
// generalized, so the same request has the same key in every run. Without the query values,
// concurrent reads such as GET /api/2.0/workspace/export of several files would differ only by
// their occurrence, which changes from run to run.
func RequestKey(replace func(string) string, method, path string, query url.Values) string {
	key := method + " " + generalizeIDs(replace(path))
	var params []string
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if !queryNamesObject(name) {
			continue
		}
		for _, value := range query[name] {
			params = append(params, name+"="+generalizeIDs(replace(value)))
		}
	}
	if len(params) > 0 {
		key += "?" + strings.Join(params, "&")
	}
	return key
}

// queryNamesObject reports whether a query parameter names the object of a request, such as path
// in GET /api/2.0/workspace/export?path=... or job_id in GET /api/2.2/jobs/get?job_id=...
// Others, such as page tokens or update masks, can change from run to run or say nothing about
// which request it is.
func queryNamesObject(name string) bool {
	return name == "path" || name == "name" || name == "id" || strings.HasSuffix(name, "_id") || strings.HasSuffix(name, "_name")
}

// generalizeIDs replaces the ids in the segments of a path (see longNumber and the others).
func generalizeIDs(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		switch {
		case longNumber.MatchString(segment):
			segments[i] = "[NUMID]"
		case longHex.MatchString(segment):
			segments[i] = "[HEXID]"
		default:
			segment = embeddedHex.ReplaceAllStringFunc(segment, func(id string) string {
				if strings.Trim(id, "0123456789") == "" {
					return "[NUMID]"
				}
				return "[HEXID]"
			})
			segments[i] = embeddedNumber.ReplaceAllString(segment, "[NUMID]")
		}
	}
	return strings.Join(segments, "/")
}

// FaultRun carries fault mode through a run of a test: the fault to inject, if any, and the
// request faults of the test's testserver, or of its scope on the shared one, once it has one.
type FaultRun struct {
	Planned *testserver.RequestFault
	faults  *testserver.RequestFaults
}

// attach arms the planned fault in faults, and reports whether a fault is planned. A nil run, as
// outside fault mode, does nothing.
func (r *FaultRun) attach(t *testing.T, faults *testserver.RequestFaults) bool {
	if r == nil {
		return false
	}
	r.faults = faults
	if r.Planned != nil {
		require.NoError(t, faults.Set(*r.Planned))
	}
	return r.Planned != nil
}

// AttachShared arms the run on s, a server shared by tests, for the requests made with token
// (see testserver.Server.RequestFaults), until the test ends.
func (r *FaultRun) AttachShared(t *testing.T, s *testserver.Server, token string) {
	r.attach(t, s.RequestFaults(token))
	t.Cleanup(func() { s.RemoveRequestFaults(token) })
}

// Arm makes the testserver name requests with RequestKey, using replace. It must run once the
// replacements are complete and before the test makes requests.
func (r *FaultRun) Arm(replace func(string) string) {
	if r != nil && r.faults != nil {
		r.faults.SetKey(func(method, path string, query url.Values) string {
			return RequestKey(replace, method, path, query)
		})
	}
}

// NoteProxyRequest tells the request faults about a request the proxy in front of the testserver
// answered itself (see testserver.RequestFaults.NoteTestserverRequest).
func (r *FaultRun) NoteProxyRequest(request *testserver.Request) {
	if r != nil && r.faults != nil {
		r.faults.NoteTestserverRequest(request.URL.Path)
	}
}

// Fired returns the request that the planned fault was injected into, or nil if no request
// matched it.
func (r *FaultRun) Fired() *testserver.FiredRequestFault {
	if r == nil || r.faults == nil {
		return nil
	}
	return r.faults.Fired()
}

// ErrNoFaults marks a test that fault mode leaves out; the error says why.
var ErrNoFaults = errors.New("no fault runs")

// ConfigAllowsFaults returns an error wrapping ErrNoFaults if a test's config leaves it out of
// fault mode, whatever requests it makes.
func ConfigAllowsFaults(config TestConfig) error {
	if config.FaultInjection != nil && !*config.FaultInjection {
		return fmt.Errorf("%w: FaultInjection = false", ErrNoFaults)
	}
	// Such a test asserts the retries it causes itself, so an extra retry changes its output.
	if pattern, set := config.SuppressLines["warn_retry"]; set && pattern == "" {
		return fmt.Errorf("%w: SuppressLines.warn_retry is off", ErrNoFaults)
	}
	return nil
}

// DrawFaults returns count faults (-1 for all) for a test after its clean run, or an error
// wrapping ErrNoFaults that says why it has none. With -fault, it returns that fault.
func DrawFaults(t *testing.T, config TestConfig, clean *FaultRun, count int) ([]testserver.RequestFault, error) {
	if fixedFault != nil {
		return []testserver.RequestFault{*fixedFault}, nil
	}
	if count == 0 {
		return nil, fmt.Errorf("%w: no fault count for this test", ErrNoFaults)
	}
	if err := ConfigAllowsFaults(config); err != nil {
		return nil, err
	}
	for _, entry := range config.FaultSkip {
		if err := checkFaultSkip(entry); err != nil {
			return nil, err
		}
	}
	var requests []string
	if clean != nil && clean.faults != nil {
		if clean.faults.SelfFaulted() {
			return nil, fmt.Errorf("%w: the test kills or fails requests itself through /__testserver/", ErrNoFaults)
		}
		requests = clean.faults.Keys()
	}
	faults := drawFaults(faultSeed, t.Name(), requests, config.FaultSkip, count)
	if len(faults) == 0 {
		return nil, fmt.Errorf("%w: no requests to fail", ErrNoFaults)
	}
	return faults, nil
}

// drawFaults returns the first count faults (all with -1) of the pairs of requests and kinds, in
// the order of their hash with seed and test. Pairs that match a skip entry (see skipsFault) are
// left out.
func drawFaults(seed, test string, requests, skip []string, count int) []testserver.RequestFault {
	type candidate struct {
		fault testserver.RequestFault
		hash  [sha256.Size]byte
	}
	var candidates []candidate
	occurrences := map[string]int{}
	for _, key := range requests {
		occurrences[key]++
		for _, kind := range testserver.RequestFaultKinds {
			if slices.ContainsFunc(skip, func(entry string) bool { return skipsFault(entry, key, kind) }) {
				continue
			}
			fault := testserver.RequestFault{Request: key, Occurrence: occurrences[key], Kind: kind}
			hash := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%d\x00%s", seed, test, key, fault.Occurrence, kind))
			candidates = append(candidates, candidate{fault: fault, hash: hash})
		}
	}
	slices.SortFunc(candidates, func(a, b candidate) int { return bytes.Compare(a.hash[:], b.hash[:]) })
	if count >= 0 && count < len(candidates) {
		candidates = candidates[:count]
	}
	faults := make([]testserver.RequestFault, len(candidates))
	for i, c := range candidates {
		faults[i] = c.fault
	}
	return faults
}

// requestPattern matches a request key or pattern: a method, then a path.
var requestPattern = regexp.MustCompile(`^\S+ /`)

// splitFaultSkip splits a FaultSkip entry into its request pattern and its kind pattern, "" for
// every kind. The last word is a kind pattern if it matches a kind and the rest is still a
// request pattern; otherwise it is part of the path, which can contain spaces.
func splitFaultSkip(entry string) (request, kind string) {
	if i := strings.LastIndex(entry, " "); i >= 0 && isKindPattern(entry[i+1:]) && requestPattern.MatchString(entry[:i]) {
		return entry[:i], entry[i+1:]
	}
	return entry, ""
}

// checkFaultSkip returns an error for a FaultSkip entry that can match no request.
func checkFaultSkip(entry string) error {
	if request, _ := splitFaultSkip(entry); !requestPattern.MatchString(request) {
		return fmt.Errorf("FaultSkip entry %q must be \"METHOD /path\", optionally followed by a fault kind or a pattern of kinds", entry)
	}
	return nil
}

// skipsFault reports whether a FaultSkip entry covers the fault of kind on the request with key.
// The entry is a request pattern, optionally followed by a kind or a pattern of kinds, as in
// "POST /api/2.2/jobs/runs/submit *-after": a write the CLI must not repeat blindly can still get
// the faults it should survive. A request pattern without a query matches the request with any
// query (see RequestKey), so "GET /api/2.0/workspace/get-status" covers every path it reads.
func skipsFault(entry, key, kind string) bool {
	pattern, kindPattern := splitFaultSkip(entry)
	if kindPattern != "" {
		if matched, _ := path.Match(kindPattern, kind); !matched {
			return false
		}
	}
	if !strings.Contains(pattern, "?") {
		key, _, _ = strings.Cut(key, "?")
	}
	return testserver.MatchesRequestPattern(pattern, key)
}

// isKindPattern reports whether s is a fault kind or a pattern that matches one.
func isKindPattern(s string) bool {
	return slices.ContainsFunc(testserver.RequestFaultKinds, func(kind string) bool {
		matched, _ := path.Match(s, kind)
		return matched
	})
}

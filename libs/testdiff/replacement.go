package testdiff

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/databricks/cli/internal/testutil"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/service/iam"
	"golang.org/x/mod/semver"
)

const (
	testerName = "[USERNAME]"
)

var (
	uuidRegex = regexp.MustCompile(`[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}`)
	// Matches databricks-sdk-go/0.90.0
	sdkVersionRegex = regexp.MustCompile(`databricks-sdk-go/[0-9]+\.[0-9]+\.[0-9]+`)
	// Matches databricks-tf-provider/1.121.0
	tfProviderVersionRegex = regexp.MustCompile(`databricks-tf-provider/[0-9]+\.[0-9]+\.[0-9]+`)
)

type Replacement struct {
	Old      *regexp.Regexp
	New      string
	Order    int
	Distinct bool
}

type ReplacementsContext struct {
	Repls []Replacement
}

func (r *ReplacementsContext) Clone() ReplacementsContext {
	return ReplacementsContext{Repls: slices.Clone(r.Repls)}
}

func (r *ReplacementsContext) Replace(s string) string {
	return r.ReplaceParts([]string{s})[0]
}

// ReplaceParts applies the replacements to parts and returns the parts after them.
// The parts are one text for numbering, so a distinct value gets the same [N]
// suffix in every part, but a match is found within one part only. A caller that
// must keep some text out of the match, such as markup, splits the text into
// parts around it.
func (r *ReplacementsContext) ReplaceParts(parts []string) []string {
	// QQQ Should probably only replace whole words
	// Sort replacements stably by Order to guarantee deterministic application sequence.
	// A cloned slice is used to avoid mutating the original order held in the context.
	repls := slices.Clone(r.Repls)
	slices.SortStableFunc(repls, func(a, b Replacement) int {
		return cmp.Compare(a.Order, b.Order)
	})
	out := slices.Clone(parts)
	for _, repl := range repls {
		if !repl.Distinct {
			for i, s := range out {
				out[i] = repl.Old.ReplaceAllString(s, repl.New)
			}
			continue
		}

		// Assign a stable [N] suffix per distinct matched value, in order of first
		// appearance. Number only when there is more than one distinct value: a lone
		// value (even if repeated) stays unsuffixed, so the common single-match output
		// is identical to the non-distinct case.
		seen := make(map[string]int)
		for _, s := range out {
			for _, match := range repl.Old.FindAllString(s, -1) {
				if _, ok := seen[match]; !ok {
					seen[match] = len(seen)
				}
			}
		}
		if len(seen) <= 1 {
			for i, s := range out {
				out[i] = repl.Old.ReplaceAllString(s, repl.New)
			}
			continue
		}

		for i, s := range out {
			out[i] = replaceNumbered(repl, s, func(match string) int { return seen[match] })
		}
	}
	return out
}

// replaceNumbered replaces each match of repl in s with its expansion followed by
// "[N]", where N is number(match). The expansion reads the submatches of the
// match in s itself: matching the matched text alone would lose the context
// around it, which a pattern such as \B depends on.
func replaceNumbered(repl Replacement, s string, number func(match string) int) string {
	var out []byte
	last := 0
	for _, loc := range repl.Old.FindAllStringSubmatchIndex(s, -1) {
		out = append(out, s[last:loc[0]]...)
		out = repl.Old.ExpandString(out, repl.New, s, loc)
		out = append(out, "["+strconv.Itoa(number(s[loc[0]:loc[1]]))+"]"...)
		last = loc[1]
	}
	return string(append(out, s[last:]...))
}

// Stream applies replacements to text that arrives in pieces, such as the runs of
// a screen as the program writes them, and numbers Distinct values across all the
// pieces, in order of first appearance. A piece is final when Replace returns it,
// so every Distinct value gets an index, even a lone one: a later piece may show a
// second value, and the first could not be renumbered. ReplaceParts numbers a
// whole output after the fact, and leaves a lone value bare.
//
// A Stream is safe for concurrent use.
type Stream struct {
	mu    sync.Mutex
	repls []Replacement
	// numbers[i] numbers the matches of repls[i] when it is Distinct.
	numbers []map[string]int
}

// NewStream returns a Stream that applies r's replacements in their Order.
func (r *ReplacementsContext) NewStream() *Stream {
	repls := slices.Clone(r.Repls)
	slices.SortStableFunc(repls, func(a, b Replacement) int {
		return cmp.Compare(a.Order, b.Order)
	})
	numbers := make([]map[string]int, len(repls))
	for i, repl := range repls {
		if repl.Distinct {
			numbers[i] = make(map[string]int)
		}
	}
	return &Stream{repls: repls, numbers: numbers}
}

// Replace returns text with the replacements applied, numbering its Distinct
// matches after those of every earlier piece.
func (s *Stream) Replace(text string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, repl := range s.repls {
		if !repl.Distinct {
			text = repl.Old.ReplaceAllString(text, repl.New)
			continue
		}
		numbers := s.numbers[i]
		text = replaceNumbered(repl, text, func(match string) int {
			if n, ok := numbers[match]; ok {
				return n
			}
			numbers[match] = len(numbers)
			return numbers[match]
		})
	}
	return text
}

func (r *ReplacementsContext) append(pattern *regexp.Regexp, replacement string, order int) {
	r.Repls = append(r.Repls, Replacement{
		Old:   pattern,
		New:   replacement,
		Order: order,
	})
}

func (r *ReplacementsContext) appendLiteral(old, new string, order int) {
	// Transform the input strings such that they can be used as literal strings in regular expressions.
	pattern := regexp.QuoteMeta(old)
	// A short numeric id (Litebox allocates two-digit ones) would otherwise also match inside a
	// longer alphanumeric run, such as a UUID segment, and cut it up.
	if isAllDigits(old) {
		pattern = `\b` + pattern + `\b`
	}
	r.append(
		regexp.MustCompile(pattern),
		// Transform the replacement string such that `$` is interpreted as a literal dollar sign.
		// For more information about how the replacement string is used, see [regexp.Regexp.Expand].
		strings.ReplaceAll(new, `$`, `$$`),
		order,
	)
}

func isAllDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

func (r *ReplacementsContext) Set(old, new string) {
	r.SetWithOrder(old, new, 0)
}

func (r *ReplacementsContext) SetWithOrder(old, new string, order int) {
	if old == "" || new == "" {
		return
	}

	// Always include both verbatim and json version of replacement.
	// This helps when the string in question contains \ or other chars that need to be quoted.
	// In that case we cannot rely that json(old) == '"{old}"' and need to add it explicitly.

	encodedNew, err := json.Marshal(new)
	if err == nil {
		encodedOld, err := json.Marshal(old)
		if err == nil {
			encodedStrNew := trimQuotes(string(encodedNew))
			encodedStrOld := trimQuotes(string(encodedOld))
			if encodedStrNew != new || encodedStrOld != old {
				r.appendLiteral(encodedStrOld, encodedStrNew, order)
			}
		}
	}

	r.appendLiteral(old, new, order)
}

func trimQuotes(s string) string {
	if len(s) > 0 && s[0] == '"' {
		s = s[1:]
	}
	if len(s) > 0 && s[len(s)-1] == '"' {
		s = s[:len(s)-1]
	}
	return s
}

func (r *ReplacementsContext) SetPath(old, new string) {
	if old != "" && old != "." {
		// Converts C:\Users\DENIS~1.BIL -> C:\Users\denis.bilenko
		oldEvalled, err1 := filepath.EvalSymlinks(old)
		if err1 == nil && oldEvalled != old {
			r.SetPathNoEval(oldEvalled, new)
		}
	}

	r.SetPathNoEval(old, new)
}

func (r *ReplacementsContext) SetPathNoEval(old, new string) {
	r.Set(old, new)

	if runtime.GOOS != "windows" {
		return
	}

	// Support both forward and backward slashes
	m1 := strings.ReplaceAll(old, "\\", "/")
	if m1 != old {
		r.Set(m1, new)
	}

	m2 := strings.ReplaceAll(old, "/", "\\")
	if m2 != old && m2 != m1 {
		r.Set(m2, new)
	}
}

func (r *ReplacementsContext) SetPathWithParents(old, new string) {
	r.SetPath(old, new)
	r.SetPath(filepath.Dir(old), new+"_PARENT")
}

func PrepareReplacementsWorkspaceConfig(t testutil.TestingT, r *ReplacementsContext, cfg *config.Config) {
	t.Helper()
	// in some clouds (gcp) w.Config.Host includes "https://" prefix in others it's really just a host (azure)
	host := strings.TrimPrefix(strings.TrimPrefix(cfg.Host, "http://"), "https://")
	r.Set("https://"+host, "[DATABRICKS_URL]")
	r.Set("http://"+host, "[DATABRICKS_URL]")
	r.Set(host, "[DATABRICKS_HOST]")
	r.Set(cfg.ClusterID, "[DATABRICKS_CLUSTER_ID]")
	r.Set(cfg.WarehouseID, "[DATABRICKS_WAREHOUSE_ID]")
	r.Set(cfg.ServerlessComputeID, "[DATABRICKS_SERVERLESS_COMPUTE_ID]")
	r.Set(cfg.AccountID, "[DATABRICKS_ACCOUNT_ID]")
	r.Set(cfg.Username, "[DATABRICKS_USERNAME]")
	r.SetPath(cfg.Profile, "[DATABRICKS_CONFIG_PROFILE]")
	r.Set(cfg.ConfigFile, "[DATABRICKS_CONFIG_FILE]")
	r.Set(cfg.GoogleServiceAccount, "[DATABRICKS_GOOGLE_SERVICE_ACCOUNT]")
	r.Set(cfg.AzureResourceID, "[DATABRICKS_AZURE_RESOURCE_ID]")
	r.Set(cfg.AzureClientID, testerName)
	r.Set(cfg.AzureTenantID, "[ARM_TENANT_ID]")
	r.Set(cfg.AzureEnvironment, "[ARM_ENVIRONMENT]")
	r.Set(cfg.ClientID, "[DATABRICKS_CLIENT_ID]")
	r.SetPath(cfg.DatabricksCliPath, "[DATABRICKS_CLI_PATH]")
}

func PrepareReplacementsUser(t testutil.TestingT, r *ReplacementsContext, u iam.User) {
	t.Helper()
	// There could be exact matches or overlap between different name fields, so sort them by length
	// to ensure we match the largest one first and map them all to the same token

	r.Set(u.UserName, testerName)
	r.Set(u.DisplayName, testerName)
	if u.Name != nil {
		r.Set(u.Name.FamilyName, testerName)
		r.Set(u.Name.GivenName, testerName)
	}

	for _, val := range u.Emails {
		r.Set(val.Value, testerName)
	}

	r.Set(iamutil.GetShortUserName(&u), testerName)

	for _, val := range u.Groups {
		r.Set(val.Value, "[USERGROUP]")
	}

	r.Set(u.Id, "[USERID]")

	for _, val := range u.Roles {
		r.Set(val.Value, "[USERROLE]")
	}
}

// PrepareReplacementsUUID registers the UUID replacement. Distinct UUIDs in a single
// output are numbered ([UUID][0], [UUID][1], ...) so the golden pins which value
// appears where; a single distinct UUID stays [UUID], even if repeated.
func PrepareReplacementsUUID(t testutil.TestingT, r *ReplacementsContext) {
	t.Helper()
	r.Repls = append(r.Repls, Replacement{Old: uuidRegex, New: "[UUID]", Distinct: true})
}

func PrepareReplacementSdkVersion(t testutil.TestingT, r *ReplacementsContext) {
	t.Helper()
	r.append(sdkVersionRegex, "databricks-sdk-go/[SDK_VERSION]", 0)
}

func PrepareReplacementTfProviderVersion(t testutil.TestingT, r *ReplacementsContext) {
	t.Helper()
	r.append(tfProviderVersionRegex, "databricks-tf-provider/[TF_PROVIDER_VERSION]", 0)
}

func goVersion() string {
	gv := runtime.Version()
	ssv := strings.ReplaceAll(gv, "go", "v")
	sv := semver.Canonical(ssv)
	return strings.TrimPrefix(sv, "v")
}

func PrepareReplacementsGoVersion(t testutil.TestingT, r *ReplacementsContext) {
	t.Helper()
	r.Set(goVersion(), "[GO_VERSION]")
}

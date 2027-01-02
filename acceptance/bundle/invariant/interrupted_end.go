package invariant

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/databricks/cli/libs/testdiff"

	"github.com/stretchr/testify/require"
)

// end is what a run of deploys leaves behind: the fake server's workspace (none on cloud) and the
// direct engine's state, and what to normalize them by: the ids of the resources the run deployed,
// by resource key, and the run's unique name, which differs between runs on cloud.
type end struct {
	ids        map[string]string
	uniqueName string
	state      string

	// backendText and stateText are the workspace and state as assertSameEnd compares them. A reference
	// end is compared with the end of every cut or subtest, so capture makes them once.
	backendText, stateText string
}

func newEnd(v Variant) *end {
	return &end{ids: map[string]string{}, uniqueName: v.UniqueName()}
}

func statePath(v Variant) string {
	return filepath.Join(v.TmpDir(), ".databricks", "bundle", "default", "resources.json")
}

// stateWritten reports whether a deploy wrote the engine state.
func stateWritten(v Variant) bool {
	_, err := os.Stat(statePath(v))
	return err == nil
}

func readState(v Variant) []byte {
	raw, err := os.ReadFile(statePath(v))
	require.NoError(v.T(), err)
	return raw
}

// noteIDs adds the ids of the resources in the state. A resource that a later deploy deletes keeps
// its id here: what the server keeps of it after the delete is named by it. Call it before capture,
// which normalizes by the ids noted so far.
func (e *end) noteIDs(v Variant) {
	// A create interrupted before anything was created leaves no state.
	if _, err := os.Stat(statePath(v)); errors.Is(err, fs.ErrNotExist) {
		return
	}
	var db struct {
		State map[string]struct {
			ID string `json:"__id__"`
		} `json:"state"`
	}
	require.NoError(v.T(), json.Unmarshal(readState(v), &db))
	for key, entry := range db.State {
		e.ids[key] = entry.ID
	}
}

func (e *end) capture(v Variant) {
	var db struct {
		State json.RawMessage `json:"state"`
	}
	require.NoError(v.T(), json.Unmarshal(readState(v), &db))
	e.state = string(db.State)
	// The ids are noted before the capture, so the texts normalize them.
	if snapshot := v.WorkspaceSnapshot(); len(snapshot) > 0 {
		e.backendText = indentJSON(v.T(), decodeBackend(v.T(), string(snapshot), e))
	}
	e.stateText = indentJSON(v.T(), decodeNormalized(v.T(), e.state, e))
}

// placeholders return the patterns of what differs between two workspaces that did the same:
// generated ids, and times. normalizer.text skips strings with no digit, '-' or '"', so each pattern
// must need one of them.
var placeholders = sync.OnceValue(func() []placeholder {
	return []placeholder{
		{regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`), "[UUID]"},
		{regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`), "[TIMESTAMP]"},
		// Postgres uids, such as br-7a1903f2-4cb0-678c-7, which are made from the time.
		{regexp.MustCompile(`\b[a-z]{2}-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]+\b`), "[UID]"},
		{regexp.MustCompile(`\b\d{10,}\b`), "[NUMBER]"},
		// An etag or a deployment history version inside the resource state that the deployment
		// history service (DMS=true) keeps as a JSON string. See normalizer.value for why.
		{regexp.MustCompile(`"(etag|(?:last_|previous_)?version_id)":"[^"]*"`), `"$1":"[REVISION]"`},
	}
})

type placeholder struct {
	pattern *regexp.Regexp
	text    string
}

// normalizer replaces the ids of the resources with their keys, and other ids and times with
// placeholders, in the strings, numbers and object keys of a JSON value.
type normalizer struct {
	ids *strings.Replacer
}

func newNormalizer(ids map[string]string, uniqueName string) normalizer {
	keys := slices.Sorted(maps.Keys(ids))
	// Longer ids first, so an id that contains another is replaced whole.
	slices.SortStableFunc(keys, func(a, b string) int { return len(ids[b]) - len(ids[a]) })
	var pairs []string
	for _, key := range keys {
		// Generated ids, which differ between the runs, are long numbers or UUIDs. A short id, such
		// as a name, is the same in both runs and would also match inside unrelated text.
		if id := ids[key]; len(id) >= 8 {
			pairs = append(pairs, id, "["+key+".id]")
		}
	}
	// An empty old string would match between every two characters.
	if uniqueName != "" {
		pairs = append(pairs, uniqueName, "[UNIQUE_NAME]")
	}
	return normalizer{ids: strings.NewReplacer(pairs...)}
}

func (n normalizer) text(s string) string {
	s = n.ids.Replace(s)
	// Every placeholder pattern needs a digit, a '-' or a '"'; most strings of a workspace have none.
	if !strings.ContainsAny(s, "0123456789-\"") {
		return s
	}
	for _, p := range placeholders() {
		s = p.pattern.ReplaceAllString(s, p.text)
	}
	return s
}

func (n normalizer) value(v any) any {
	switch v := v.(type) {
	case map[string]any:
		// An etag is a revision the backend counts: the deploy that finishes an interrupted one
		// writes again, which counts one more.
		// The deployment history (DMS=true) counts deploys in versions the same way, and records
		// what the last one did to a resource: the finishing deploy updates what the interrupted
		// one created.
		for _, key := range []string{"etag", "version_id", "last_version_id", "last_action_type"} {
			if _, ok := v[key]; ok {
				v = maps.Clone(v)
				v[key] = "[" + strings.ToUpper(key) + "]"
			}
		}
		// Keys that differ only in a generated id, such as two objects keyed by their UUIDs, become
		// one; their values are kept as a list sorted by JSON, so an extra object still shows.
		grouped := map[string][]any{}
		for key, value := range v {
			key = n.text(key)
			grouped[key] = append(grouped[key], n.value(value))
		}
		out := make(map[string]any, len(grouped))
		for key, values := range grouped {
			if len(values) == 1 {
				out[key] = values[0]
				continue
			}
			slices.SortFunc(values, func(a, b any) int { return strings.Compare(marshal(a), marshal(b)) })
			out[key] = values
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = n.value(value)
		}
		return out
	case string:
		return n.text(v)
	case json.Number:
		return n.text(v.String())
	default:
		return v
	}
}

// decodeNormalized decodes raw, keeping numbers as they are written, and normalizes it.
func decodeNormalized(t require.TestingT, raw string, e *end) any {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var v any
	require.NoError(t, decoder.Decode(&v))
	return newNormalizer(e.ids, e.uniqueName).value(v)
}

// operationLogs are the parts of the workspace that record what was done rather than what there
// is: an interrupted deploy and the one that finishes it send other requests than one deploy.
var operationLogs = []string{"PostgresOperations"}

// deploymentHistory are the parts of a deployment in the deployment history service (DMS=true)
// that record each deploy. Its Resources, the state the service keeps, are compared.
var deploymentHistory = []string{"Versions", "Operations", "LastSuccessfulVersionID", "LeaseRenewed"}

// unorderedLists are the parts of the workspace that map an object to a set kept as a list: the
// grants of a securable and the ACLs of a secret scope. The fake server keeps them in the order the
// requests listed them, which can differ between two deploys of the same config.
var unorderedLists = []string{"Grants", "Acls"}

func decodeBackend(t require.TestingT, snapshot string, e *end) any {
	backend := decodeNormalized(t, snapshot, e).(map[string]any)
	for _, field := range operationLogs {
		delete(backend, field)
	}
	deployments, _ := backend["DmsDeployments"].(map[string]any)
	for _, deployment := range deployments {
		if deployment, ok := deployment.(map[string]any); ok {
			for _, field := range deploymentHistory {
				delete(deployment, field)
			}
			// The status is the outcome of the last version: a deploy that finishes an interrupted
			// one and has nothing left to record creates no version, so the interrupted version's
			// FAILED stays.
			if record, ok := deployment["Deployment"].(map[string]any); ok {
				delete(record, "status")
			}
		}
	}
	for _, field := range unorderedLists {
		lists, _ := backend[field].(map[string]any)
		for _, list := range lists {
			if items, ok := list.([]any); ok {
				slices.SortFunc(items, func(a, b any) int { return strings.Compare(marshal(a), marshal(b)) })
			}
		}
	}
	return backend
}

// sameNodeState reports whether stateFile holds node as the reference's end does. got is the run's
// end so far, to normalize by.
func sameNodeState(t require.TestingT, reference *end, stateFile []byte, got *end, node string) bool {
	var db struct {
		State map[string]json.RawMessage `json:"state"`
	}
	require.NoError(t, json.Unmarshal(stateFile, &db))
	var referenceState map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(reference.state), &referenceState))
	gotState, ok := db.State[node]
	if !ok {
		return false
	}
	want := decodeNormalized(t, string(referenceState[node]), reference)
	return marshal(want) == marshal(decodeNormalized(t, string(gotState), got))
}

// assertSameEnd checks that got left the same backend and direct engine state as reference.
// On cloud there is no backend to compare: the plan after the deploy checks it, and a duplicate the
// deploy created is not seen.
func assertSameEnd(t testing.TB, reference, got *end) {
	if reference.backendText != "" {
		testdiff.AssertEqualTexts(t, "backend without interruption", "backend after the interrupted deploy", reference.backendText, got.backendText)
	}
	testdiff.AssertEqualTexts(t, "direct engine state without interruption", "direct engine state after the interrupted deploy", reference.stateText, got.stateText)
}

// endDiff returns the unified diff of the ends assertSameEnd compares, or "" if they are the same.
func endDiff(reference, got *end) string {
	return testdiff.UnifiedDiff("backend without interruption", "backend after the interrupted deploy", reference.backendText, got.backendText) +
		testdiff.UnifiedDiff("direct engine state without interruption", "direct engine state after the interrupted deploy", reference.stateText, got.stateText)
}

// indentJSON prints v as indented JSON with sorted keys, so that a difference shows as a unified
// diff of the lines around it.
func indentJSON(t require.TestingT, v any) string {
	text, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return string(text)
}

func marshal(v any) string {
	// The values come from decoding JSON, so they marshal.
	b, _ := json.Marshal(v)
	return string(b)
}

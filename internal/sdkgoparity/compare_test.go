package sdkgoparity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// partDiff is one difference in one compared part of a request or a response.
type partDiff struct {
	// part is the compared part: "method", "path", "query", "header:<name>", "user-agent",
	// "traceparent", "body" or "json".
	part string
	// kind tells apart the differences of one part, such as "adds" and "drops" in a body.
	kind string
	// paths are the JSON paths or query keys that the difference is at, if any.
	paths  []string
	detail string
}

// The headers that compareRequests compares other than byte for byte.
const (
	userAgentHeader   = "User-Agent"
	traceparentHeader = "Traceparent"
)

// traceparentFormat is the W3C trace context format of the traceparent header.
var traceparentFormat = regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)

// compareRequests compares the request the classic SDK sent with the one sdk-go sent.
func compareRequests(classic, sdkGo recordedRequest) []partDiff {
	var diffs []partDiff
	if classic.Method != sdkGo.Method {
		diffs = append(diffs, partDiff{part: "method", kind: "method", detail: versus(classic.Method, sdkGo.Method)})
	}
	if classic.Path != sdkGo.Path {
		kind := "value"
		if a, err := url.PathUnescape(classic.Path); err == nil {
			if b, err := url.PathUnescape(sdkGo.Path); err == nil && a == b {
				kind = "escaping"
			}
		}
		diffs = append(diffs, partDiff{part: "path", kind: kind, detail: versus(classic.Path, sdkGo.Path)})
	}
	if classic.Query != sdkGo.Query {
		diffs = append(diffs, compareQueries(classic.Query, sdkGo.Query)...)
	}
	diffs = append(diffs, compareHeaders(classic.Header, sdkGo.Header)...)
	for _, d := range compareJSON(classic.Body, sdkGo.Body) {
		d.part = "body"
		diffs = append(diffs, d)
	}
	return diffs
}

// versus describes a value that differs between the SDKs.
func versus(classic, sdkGo string) string {
	return fmt.Sprintf("classic %s, sdk-go %s", quoteOrAbsent(classic), quoteOrAbsent(sdkGo))
}

func quoteOrAbsent(s string) string {
	if s == "" {
		return "(none)"
	}
	return fmt.Sprintf("%q", s)
}

// compareQueries compares two raw query strings: the values they hold, the order of the
// keys they share, and the encoding of the keys whose values are the same.
func compareQueries(classic, sdkGo string) []partDiff {
	a, errA := url.ParseQuery(classic)
	b, errB := url.ParseQuery(sdkGo)
	if errA != nil || errB != nil {
		return []partDiff{{part: "query", kind: "bytes", detail: versus(classic, sdkGo)}}
	}
	var drops, adds, changed, changes []string
	for _, key := range sortedKeys(a) {
		if _, ok := b[key]; !ok {
			drops = append(drops, key)
		} else if !slices.Equal(a[key], b[key]) {
			changed = append(changed, key)
			changes = append(changes, fmt.Sprintf("%s: classic %q, sdk-go %q", key, a[key], b[key]))
		}
	}
	for _, key := range sortedKeys(b) {
		if _, ok := a[key]; !ok {
			adds = append(adds, key)
		}
	}
	var diffs []partDiff
	if len(drops) > 0 {
		diffs = append(diffs, partDiff{part: "query", kind: "drops", paths: drops, detail: "sdk-go leaves out " + strings.Join(drops, ", ")})
	}
	if len(adds) > 0 {
		diffs = append(diffs, partDiff{part: "query", kind: "adds", paths: adds, detail: "sdk-go adds " + strings.Join(adds, ", ")})
	}
	if len(changes) > 0 {
		diffs = append(diffs, partDiff{part: "query", kind: "changes", paths: changed, detail: strings.Join(changes, "; ")})
	}
	pairsA, orderA := rawQueryPairs(classic)
	pairsB, orderB := rawQueryPairs(sdkGo)
	if sharedA, sharedB := sharedPairs(orderA, orderB), sharedPairs(orderB, orderA); !slices.Equal(sharedA, sharedB) {
		diffs = append(diffs, partDiff{part: "query", kind: "order", detail: fmt.Sprintf("keys in another order: classic %q, sdk-go %q", sharedA, sharedB)})
	}
	var encoded, encodings []string
	for _, key := range sortedKeys(a) {
		if slices.Equal(a[key], b[key]) && !slices.Equal(pairsA[key], pairsB[key]) {
			encoded = append(encoded, key)
			encodings = append(encodings, fmt.Sprintf("%s: classic %q, sdk-go %q", key, strings.Join(pairsA[key], "&"), strings.Join(pairsB[key], "&")))
		}
	}
	if len(encoded) > 0 {
		diffs = append(diffs, partDiff{part: "query", kind: "encoding", paths: encoded, detail: strings.Join(encodings, "; ")})
	}
	if len(diffs) == 0 {
		diffs = append(diffs, partDiff{part: "query", kind: "bytes", detail: versus(classic, sdkGo)})
	}
	return diffs
}

// rawQueryPairs returns the raw "key=value" pairs of a query by decoded key, and the decoded
// key of every pair, in order.
func rawQueryPairs(query string) (map[string][]string, []string) {
	pairs := map[string][]string{}
	var order []string
	for pair := range strings.SplitSeq(query, "&") {
		if pair == "" {
			continue
		}
		rawKey, _, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			key = rawKey
		}
		order = append(order, key)
		pairs[key] = append(pairs[key], pair)
	}
	return pairs, order
}

// sharedPairs returns the keys of order that other also holds, as many times as both hold
// them, in order.
func sharedPairs(order, other []string) []string {
	count := map[string]int{}
	for _, pair := range other {
		count[pair]++
	}
	var out []string
	for _, pair := range order {
		if count[pair] > 0 {
			count[pair]--
			out = append(out, pair)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// compareHeaders compares every header byte for byte, apart from the User-Agent, whose
// segments other than those that name an SDK may come in any order, and traceparent, which
// both must send in the W3C format.
func compareHeaders(classic, sdkGo http.Header) []partDiff {
	var diffs []partDiff
	names := map[string]bool{}
	for name := range classic {
		names[name] = true
	}
	for name := range sdkGo {
		names[name] = true
	}
	for _, name := range sortedKeys(names) {
		a, b := strings.Join(classic.Values(name), ", "), strings.Join(sdkGo.Values(name), ", ")
		switch name {
		case userAgentHeader:
			if d := compareUserAgents(a, b); d != "" {
				diffs = append(diffs, partDiff{part: "user-agent", kind: "segments", detail: d})
			}
		case traceparentHeader:
			if !traceparentFormat.MatchString(a) || !traceparentFormat.MatchString(b) {
				diffs = append(diffs, partDiff{part: "traceparent", kind: "format", detail: versus(a, b)})
			}
		default:
			if a != b {
				diffs = append(diffs, partDiff{part: "header:" + name, kind: "value", detail: versus(a, b)})
			}
		}
	}
	if classic.Get(traceparentHeader) == "" && sdkGo.Get(traceparentHeader) == "" {
		diffs = append(diffs, partDiff{part: "traceparent", kind: "format", detail: "neither SDK sends traceparent"})
	}
	return diffs
}

// isSDKSegment reports whether a User-Agent segment names an SDK, which the two paths name
// differently by design.
func isSDKSegment(segment string) bool {
	return strings.HasPrefix(segment, "databricks-sdk-go/") || strings.HasPrefix(segment, "sdk-go-")
}

// compareUserAgents returns how the segments of two User-Agents differ, or "" when they hold
// the same segments other than the SDK ones and start with the same one.
func compareUserAgents(classic, sdkGo string) string {
	segments := func(ua string) []string {
		var out []string
		for s := range strings.FieldsSeq(ua) {
			if !isSDKSegment(s) {
				out = append(out, s)
			}
		}
		return out
	}
	a, b := segments(classic), segments(sdkGo)
	first := func(s []string) string {
		if len(s) == 0 {
			return ""
		}
		return s[0]
	}
	var problems []string
	if first(strings.Fields(classic)) != first(strings.Fields(sdkGo)) {
		problems = append(problems, "first segment "+versus(first(strings.Fields(classic)), first(strings.Fields(sdkGo))))
	}
	sortedA, sortedB := slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	if !slices.Equal(sortedA, sortedB) {
		var drops, adds []string
		for _, s := range sortedA {
			if !slices.Contains(sortedB, s) {
				drops = append(drops, s)
			}
		}
		for _, s := range sortedB {
			if !slices.Contains(sortedA, s) {
				adds = append(adds, s)
			}
		}
		problems = append(problems, fmt.Sprintf("sdk-go leaves out %q and adds %q", drops, adds))
	}
	return strings.Join(problems, "; ")
}

// compareJSON compares two JSON documents: what they hold, the order of the keys that their
// objects share, and whether both are written as encoding/json writes JSON. It returns no
// difference when the bytes are the same.
func compareJSON(classic, sdkGo []byte) []partDiff {
	if bytes.Equal(classic, sdkGo) {
		return nil
	}
	if len(classic) == 0 || len(sdkGo) == 0 {
		return []partDiff{{kind: "presence", detail: versus(string(classic), string(sdkGo))}}
	}
	a, errA := decodeJSON(classic)
	b, errB := decodeJSON(sdkGo)
	if errA != nil || errB != nil {
		return []partDiff{{kind: "bytes", detail: versus(string(classic), string(sdkGo))}}
	}
	var diffs []partDiff
	if !reflect.DeepEqual(a, b) {
		var w jsonWalk
		w.walk(".", a, b)
		if len(w.drops) > 0 {
			diffs = append(diffs, partDiff{kind: "drops", paths: w.drops, detail: "sdk-go leaves out " + strings.Join(w.drops, ", ")})
		}
		if len(w.adds) > 0 {
			diffs = append(diffs, partDiff{kind: "adds", paths: w.adds, detail: "sdk-go adds " + strings.Join(w.adds, ", ")})
		}
		if len(w.changes) > 0 {
			diffs = append(diffs, partDiff{kind: "changes", paths: w.changed, detail: strings.Join(w.changes, "; ")})
		}
	}
	if paths := orderDifferences(classic, sdkGo); len(paths) > 0 {
		diffs = append(diffs, partDiff{kind: "order", paths: paths, detail: "the keys of " + strings.Join(paths, ", ") + " in another order"})
	}
	canonicalA, canonicalB := isCanonicalJSON(classic), isCanonicalJSON(sdkGo)
	switch {
	case len(diffs) == 0:
		diffs = append(diffs, partDiff{kind: "encoding", detail: "the same JSON in other bytes: " + versus(string(classic), string(sdkGo))})
	case !canonicalA && canonicalB:
		diffs = append(diffs, partDiff{kind: "encoding", detail: "classic doesn't write the JSON as encoding/json does"})
	case canonicalA && !canonicalB:
		diffs = append(diffs, partDiff{kind: "encoding", detail: "sdk-go doesn't write the JSON as encoding/json does"})
	}
	return diffs
}

// orderDifferences returns the JSON paths of the objects whose shared keys come in another
// order.
func orderDifferences(classic, sdkGo []byte) []string {
	orderA, orderB := keyOrders(classic), keyOrders(sdkGo)
	var paths []string
	for _, path := range sortedKeys(orderA) {
		keysB, ok := orderB[path]
		if !ok {
			continue
		}
		keysA := orderA[path]
		sharedA := slices.DeleteFunc(slices.Clone(keysA), func(k string) bool { return !slices.Contains(keysB, k) })
		sharedB := slices.DeleteFunc(slices.Clone(keysB), func(k string) bool { return !slices.Contains(keysA, k) })
		if !slices.Equal(sharedA, sharedB) {
			paths = append(paths, path)
		}
	}
	return paths
}

// isCanonicalJSON reports whether b is written as encoding/json writes its tokens, with no
// whitespace, in the order b gives its keys.
func isCanonicalJSON(b []byte) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var out bytes.Buffer
	var write func() error
	write = func() error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch tok := tok.(type) {
		case json.Delim:
			out.WriteRune(rune(tok))
			for first := true; d.More(); first = false {
				if !first {
					out.WriteByte(',')
				}
				if tok == '{' {
					key, err := d.Token()
					if err != nil {
						return err
					}
					k, _ := json.Marshal(key)
					out.Write(k)
					out.WriteByte(':')
				}
				if err := write(); err != nil {
					return err
				}
			}
			end, err := d.Token()
			if err != nil {
				return err
			}
			out.WriteRune(rune(end.(json.Delim)))
		case json.Number:
			out.WriteString(tok.String())
		default:
			v, _ := json.Marshal(tok)
			out.Write(v)
		}
		return nil
	}
	return write() == nil && bytes.Equal(out.Bytes(), b)
}

func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// jsonWalk collects the JSON paths at which two decoded documents differ.
type jsonWalk struct {
	drops, adds, changed, changes []string
}

func (w *jsonWalk) walk(path string, a, b any) {
	child := func(key string) string {
		if path == "." {
			return "." + key
		}
		return path + "." + key
	}
	switch a := a.(type) {
	case map[string]any:
		if b, ok := b.(map[string]any); ok {
			for _, key := range sortedKeys(a) {
				if _, ok := b[key]; !ok {
					w.drops = append(w.drops, child(key))
				} else {
					w.walk(child(key), a[key], b[key])
				}
			}
			for _, key := range sortedKeys(b) {
				if _, ok := a[key]; !ok {
					w.adds = append(w.adds, child(key))
				}
			}
			return
		}
	case []any:
		if b, ok := b.([]any); ok && len(a) == len(b) {
			for i := range a {
				w.walk(path+"[*]", a[i], b[i])
			}
			return
		}
	}
	if !reflect.DeepEqual(a, b) {
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		w.changed = append(w.changed, path)
		w.changes = append(w.changes, fmt.Sprintf("%s: classic %s, sdk-go %s", path, ja, jb))
	}
}

// keyOrders returns the order of the keys of each object in a JSON document, by JSON path,
// with each array element at its own index.
func keyOrders(b []byte) map[string][]string {
	orders := map[string][]string{}
	d := json.NewDecoder(bytes.NewReader(b))
	var walk func(path string) error
	walk = func(path string) error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			orders[path] = []string{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				k := key.(string)
				orders[path] = append(orders[path], k)
				next := path + "." + k
				if path == "." {
					next = "." + k
				}
				if err := walk(next); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case json.Delim('['):
			for i := 0; d.More(); i++ {
				if err := walk(fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		}
		return nil
	}
	_ = walk(".")
	return orders
}

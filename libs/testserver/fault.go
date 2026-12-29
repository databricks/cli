package testserver

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// faultRuleKey identifies a rule: a rule replaces only the one for the same
// token, host and pattern, so rules for the same pattern on different hosts
// stand side by side. A non-empty host limits the rule to requests to the
// named host (see Server.AddHost); an empty one matches every host.
type faultRuleKey struct {
	token   string
	host    string
	pattern string
}

// FaultRule describes a single injected fault: HTTP status, body, and remaining fire count.
type FaultRule struct {
	StatusCode int
	Body       string
	// AfterHandler keeps the handler's state change and replaces only its response.
	AfterHandler bool
	offset       int
	times        int
	pattern      *regexp.Regexp

	// bodyContains, if non-empty, additionally requires the request body to
	// contain this substring for the rule to fire. /workspace/import routes
	// every upload through the same method+path, so the only way to target a
	// single file's upload is by matching its multipart "path" form field.
	bodyContains string

	// Truncate sends the handler's response with its body cut halfway instead of answering with
	// StatusCode and Body.
	Truncate bool
}

// FaultRules holds the active fault injection rules for a test server.
type FaultRules struct {
	mu    sync.Mutex
	rules map[faultRuleKey]*FaultRule
}

// NewFaultRules returns an empty FaultRules.
func NewFaultRules() *FaultRules {
	return &FaultRules{rules: make(map[faultRuleKey]*FaultRule)}
}

// HandleRegistration shares the fake server's fault endpoint with the recording proxy,
// which serves only the workspace host and cannot cut an upstream response.
func (fr *FaultRules) HandleRegistration(testingT testing.TB, request Request) EncodedResponse {
	var options struct {
		Truncate bool `json:"truncate"`
	}
	// The shared handler below reports invalid JSON.
	if json.Unmarshal(request.Body, &options) == nil && options.Truncate {
		return normalizeResponse(testingT, Response{StatusCode: 400, Body: map[string]string{"error": "the proxy does not support truncate faults"}}, false)
	}
	onlyWorkspaceHost := func(name string) bool { return name == WorkspaceHost }
	return normalizeResponse(testingT, faultEndpointHandler(fr, onlyWorkspaceHost)(request), false)
}

// Set registers or replaces a fault rule for the given token and pattern.
func (fr *FaultRules) Set(token, pattern string, statusCode int, body string, offset, times int, bodyContains string) {
	fr.set(token, "", pattern, statusCode, body, offset, times, false, bodyContains, false)
}

// SetAfterHandler is like Set, but the handler runs first so its effect is kept.
func (fr *FaultRules) SetAfterHandler(token, pattern string, statusCode int, body string, offset, times int, bodyContains string) {
	fr.set(token, "", pattern, statusCode, body, offset, times, true, bodyContains, false)
}

// compileRequestPattern turns a "METHOD /path" pattern, in which "*" matches within a path segment
// and "**" across path segments, into a matcher for the whole request.
func compileRequestPattern(pattern string) *regexp.Regexp {
	// Escape regex characters so the pattern starts as literal text.
	escapedPattern := regexp.QuoteMeta(pattern)

	// Replace ** before * so a recursive wildcard stays intact.
	wildcards := strings.NewReplacer(
		`\*\*`, ".*", // ** can cross path segments.
		`\*`, "[^/]*", // * stays within one path segment.
	)

	// Anchor both ends to match the whole request.
	return regexp.MustCompile("^" + wildcards.Replace(escapedPattern) + "$")
}

func (fr *FaultRules) set(token, host, pattern string, statusCode int, body string, offset, times int, afterHandler bool, bodyContains string, truncate bool) {
	matcher := compileRequestPattern(pattern)

	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.rules[faultRuleKey{token: token, host: host, pattern: pattern}] = &FaultRule{
		StatusCode:   statusCode,
		Body:         body,
		AfterHandler: afterHandler,
		Truncate:     truncate,
		offset:       offset,
		times:        times,
		pattern:      matcher,
		bodyContains: bodyContains,
	}
}

// Check returns a matching fault rule and advances its counters, or nil if no rule matches.
// Pattern supports "*" within a path segment and "**" across path segments.
// Both wildcards match zero or more characters.
// A rule with a non-empty bodyContains only matches when body contains that substring.
func (fr *FaultRules) Check(method, path, token string, body []byte) *FaultRule {
	return fr.CheckHost(WorkspaceHost, method, path, token, body)
}

// CheckHost is Check for a request to the named host. A rule that names the
// host is checked before one that names none, so the two can share a pattern.
func (fr *FaultRules) CheckHost(host, method, path, token string, body []byte) *FaultRule {
	fr.mu.Lock()
	defer fr.mu.Unlock()

	if rule, ok := fr.checkLocked(host, method, path, token, body); ok {
		return rule
	}
	rule, _ := fr.checkLocked("", method, path, token, body)
	return rule
}

// checkLocked checks the rules that name host, or name none for an empty
// host. ok is false when no rule matched; a matched rule still waiting out its
// offset returns a nil rule with ok true. The caller must hold fr.mu.
func (fr *FaultRules) checkLocked(host, method, path, token string, body []byte) (*FaultRule, bool) {
	requestPattern := method + " " + path

	for key, rule := range fr.rules {
		if key.token != token || key.host != host {
			continue
		}
		if !rule.pattern.MatchString(requestPattern) {
			continue
		}
		// A non-matching body must not consume the rule's offset/times budget,
		// so this check precedes the counter updates below.
		if rule.bodyContains != "" && !bytes.Contains(body, []byte(rule.bodyContains)) {
			continue
		}
		if rule.offset > 0 {
			rule.offset--
			return nil, true
		}
		if rule.times <= 0 {
			delete(fr.rules, key)
			return nil, true
		}
		rule.times--
		if rule.times == 0 {
			delete(fr.rules, key)
		}
		result := *rule
		return &result, true
	}

	return nil, false
}

// faultEndpointHandler handles POST /__testserver/fault. knownHost reports
// whether a rule's host is one of the server's.
func faultEndpointHandler(fr *FaultRules, knownHost func(string) bool) HandlerFunc {
	return func(req Request) any {
		var body struct {
			Pattern      string `json:"pattern"`
			StatusCode   int    `json:"status_code"`
			Body         string `json:"body"`
			Offset       int    `json:"offset"`
			Times        int    `json:"times"`
			AfterHandler bool   `json:"after_handler"`
			BodyContains string `json:"body_contains"`
			Host         string `json:"host"`
			Truncate     bool   `json:"truncate"`
		}
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return Response{StatusCode: 400, Body: map[string]string{"error": err.Error()}}
		}
		if body.Host != "" && !knownHost(body.Host) {
			return Response{StatusCode: 400, Body: map[string]string{"error": "unknown host " + body.Host}}
		}
		// A truncate rule runs the handler, since its response is what gets cut.
		fr.set(req.Token, body.Host, body.Pattern, body.StatusCode, body.Body, body.Offset, body.Times, body.AfterHandler || body.Truncate, body.BodyContains, body.Truncate)
		return Response{StatusCode: 200}
	}
}

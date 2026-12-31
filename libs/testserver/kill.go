package testserver

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"sync"
	"testing"
	"time"
)

type killRuleKey struct {
	token   string
	pattern string // "METHOD /path"
}

type killRule struct {
	pattern *regexp.Regexp
	offset  int
	times   int
}

type killRules struct {
	mu    sync.Mutex
	rules map[killRuleKey]*killRule
}

func newKillRules() *killRules {
	return &killRules{rules: make(map[killRuleKey]*killRule)}
}

func (kr *killRules) set(token, pattern string, offset, times int) {
	kr.mu.Lock()
	defer kr.mu.Unlock()
	kr.rules[killRuleKey{token: token, pattern: pattern}] = &killRule{pattern: compileRequestPattern(pattern), offset: offset, times: times}
}

// check returns true if the caller should be killed for this request.
// It also performs the kill. Patterns match as fault patterns do: "*" within a path
// segment and "**" across segments, e.g. to kill on a poll of an operation whose id
// the server picks.
func (kr *killRules) check(t testing.TB, method, path, token string, headers http.Header) bool {
	requestPattern := method + " " + path
	if !kr.take(token, requestPattern) {
		return false
	}
	killProcess(t, requestPattern, headers)
	return true
}

// take reports whether the request should kill the caller, and advances the counters of the rule
// that matches it. A rule for the exact request wins, so it behaves as it did before wildcards;
// among wildcard rules that overlap, which one fires is unspecified.
func (kr *killRules) take(token, requestPattern string) bool {
	kr.mu.Lock()
	defer kr.mu.Unlock()

	key := killRuleKey{token: token, pattern: requestPattern}
	rule := kr.rules[key]
	if rule == nil {
		for k, r := range kr.rules {
			if k.token == token && r.pattern.MatchString(requestPattern) {
				key, rule = k, r
				break
			}
		}
	}
	if rule == nil {
		return false
	}
	if rule.offset > 0 {
		rule.offset--
		return false
	}
	if rule.times <= 0 {
		delete(kr.rules, key)
		return false
	}
	rule.times--
	if rule.times == 0 {
		delete(kr.rules, key)
	}
	return true
}

func killProcess(t testing.TB, pattern string, headers http.Header) {
	pid := ExtractPidFromHeaders(headers)
	if pid == 0 {
		t.Errorf("kill rule matched %q but test-pid not found in User-Agent", pattern)
		return
	}

	process, err := os.FindProcess(pid)
	if err != nil {
		t.Errorf("Failed to find process %d: %s", pid, err)
		return
	}

	if err := process.Kill(); err != nil {
		t.Errorf("Failed to kill process %d: %s", pid, err)
		return
	}

	if !waitForProcessExit(pid, 2*time.Second) {
		t.Logf("kill: timed out waiting for PID %d to exit (pattern: %s)", pid, pattern)
	}
	t.Logf("kill: killed PID %d (pattern: %s)", pid, pattern)
}

// killEndpointHandler returns a HandlerFunc for POST /__testserver/kill.
func killEndpointHandler(kr *killRules) HandlerFunc {
	return func(req Request) any {
		var body struct {
			Pattern string `json:"pattern"`
			Offset  int    `json:"offset"`
			Times   int    `json:"times"`
		}
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return Response{StatusCode: 400, Body: map[string]string{"error": err.Error()}}
		}
		kr.set(req.Token, body.Pattern, body.Offset, body.Times)
		return Response{StatusCode: 200}
	}
}

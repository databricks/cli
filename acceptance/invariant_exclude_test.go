package acceptance_test

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

// subtestRules tracks the EnvMatrixExclude rules that name subtests (SUBTEST=...) and which of
// them excluded one. A rule that excludes nothing in a full run is stale: the failure it names is
// gone, and the rule must be deleted so that the subtest runs again.
type subtestRules struct {
	mu      sync.Mutex
	rules   map[string]bool
	matches map[string]bool
}

// add registers the SUBTEST rules of a suite whose variant runs. The check runs locally only, so
// rules for cloud runs (CONFIG_Cloud=true) are left out.
func (s *subtestRules) add(suite string, exclude map[string][]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, rule := range exclude {
		if slices.Contains(rule, "CONFIG_Cloud=true") {
			continue
		}
		if slices.ContainsFunc(rule, func(pair string) bool { return strings.HasPrefix(pair, "SUBTEST=") }) {
			if s.rules == nil {
				s.rules = map[string]bool{}
			}
			s.rules[suite+": EnvMatrixExclude."+name] = true
		}
	}
}

// matched records that the rule excluded a subtest of the suite.
func (s *subtestRules) matched(suite, rule string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.matches == nil {
		s.matches = map[string]bool{}
	}
	s.matches[suite+": EnvMatrixExclude."+rule] = true
}

// stale returns the registered rules that excluded no subtest, sorted.
func (s *subtestRules) stale() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var stale []string
	for rule := range s.rules {
		if !s.matches[rule] {
			stale = append(stale, rule)
		}
	}
	slices.Sort(stale)
	return stale
}

// runsEverySubtest reports whether the -run and -skip flags of go test run every variant and
// subtest of the suites they select: -run names at most TestInvariant and its suites, and -skip
// is empty. Only then does a rule that excluded nothing mean it is stale.
func runsEverySubtest(run, skip string) bool {
	return skip == "" && strings.Count(run, "/") <= 1
}

func TestSubtestRulesStale(t *testing.T) {
	var s subtestRules
	s.add("interrupted_create", map[string][]string{
		"jobs":    {"INPUT_CONFIG=job.yml", "SUBTEST=jobs.*/jobs-create/after"},
		"grants":  {"SUBTEST=*.grants/*/before"},
		"nocloud": {"CONFIG_Cloud=true"},
		// A cloud-only rule can't match locally, where the check runs.
		"cloud": {"CONFIG_Cloud=true", "SUBTEST=jobs.*/jobs-create/after"},
	})
	s.add("no_drift", map[string][]string{"nocloud": {"CONFIG_Cloud=true"}})
	assert.Equal(t, []string{"interrupted_create: EnvMatrixExclude.grants", "interrupted_create: EnvMatrixExclude.jobs"}, s.stale())

	s.matched("interrupted_create", "jobs")
	s.matched("interrupted_create", "jobs")
	assert.Equal(t, []string{"interrupted_create: EnvMatrixExclude.grants"}, s.stale())

	s.matched("interrupted_create", "grants")
	assert.Empty(t, s.stale())
}

func TestRunsEverySubtest(t *testing.T) {
	assert.True(t, runsEverySubtest("", ""))
	assert.True(t, runsEverySubtest("TestInvariant$", ""))
	assert.True(t, runsEverySubtest("TestInvariant$/^interrupted_create$", ""))
	assert.False(t, runsEverySubtest("TestInvariant$/^interrupted_create$/DMS=true", ""))
	assert.False(t, runsEverySubtest("TestInvariant", "TestInvariant/no_drift"))
}

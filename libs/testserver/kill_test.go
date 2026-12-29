package testserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKillRulesWildcardMatch(t *testing.T) {
	kr := newKillRules()
	kr.set("tok", "GET /api/2.0/postgres/projects/*/operations/*", 0, 1)

	assert.False(t, kr.take("tok", "GET /api/2.0/postgres/projects/p"))
	assert.False(t, kr.take("other", "GET /api/2.0/postgres/projects/p/operations/1"))
	assert.True(t, kr.take("tok", "GET /api/2.0/postgres/projects/p/operations/1"))
	assert.False(t, kr.take("tok", "GET /api/2.0/postgres/projects/p/operations/2")) // exhausted
}

// An exact rule is checked before wildcard ones, so overlapping rules do not depend on map order.
// Repeated because a wildcard rule picked first would fail only on some map orders.
func TestKillRulesExactRuleWins(t *testing.T) {
	for range 50 {
		kr := newKillRules()
		kr.set("tok", "GET /api/2.1/clusters/get", 1, 1)
		kr.set("tok", "GET /api/2.1/**", 0, 1)

		// The exact rule lets the first request through and kills on the second; the wildcard rule
		// is left for a request only it matches.
		assert.False(t, kr.take("tok", "GET /api/2.1/clusters/get"))
		assert.True(t, kr.take("tok", "GET /api/2.1/clusters/get"))
		assert.True(t, kr.take("tok", "GET /api/2.1/clusters/list"))
	}
}

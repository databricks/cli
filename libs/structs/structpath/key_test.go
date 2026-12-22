package structpath

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyStringRoundTrip(t *testing.T) {
	for _, s := range []string{
		"resources.jobs.foo",
		"resources.jobs.daily job",
		`resources.jobs.sample job's"quotes.permissions`,
		"resources.jobs.foo.tasks[0].task_key",
		"a[1][2]",
		"resources.jobs.foo[bar]",
		"resources.jobs.[x",
		"resources.jobs.foo['bar']",
	} {
		p, err := ParseKey(s)
		require.NoError(t, err, s)
		assert.Equal(t, s, p.KeyString())
	}
	p, err := ParseKey("resources.jobs.daily job")
	require.NoError(t, err)
	assert.Equal(t, "daily job", p.KeyAt(2))
}

func TestParseKeyErrors(t *testing.T) {
	for _, s := range []string{"", "a..b", "a."} {
		_, err := ParseKey(s)
		assert.Error(t, err, s)
	}
}

func TestParseKeyBrackets(t *testing.T) {
	p, err := ParseKey("resources.jobs.foo[bar]")
	require.NoError(t, err)
	assert.Equal(t, 3, p.Len())
	assert.Equal(t, "foo[bar]", p.KeyAt(2))

	p, err = ParseKey("resources.jobs.foo['bar']")
	require.NoError(t, err)
	assert.Equal(t, 3, p.Len())
	assert.Equal(t, "foo['bar']", p.KeyAt(2))

	p, err = ParseKey("resources.jobs.foo.tasks[0][1]")
	require.NoError(t, err)
	assert.Equal(t, 6, p.Len())
	idx, ok := p.Index()
	assert.True(t, ok)
	assert.Equal(t, 1, idx)
}

func TestAppendKeyStringMatchesString(t *testing.T) {
	for _, prefix := range []*PathNode{nil, NewPath(nil, "resources", "jobs"), NewPath(nil, "a", 0)} {
		for _, k := range []string{"x", "*job", "*", "daily job", "it's", "a.b", "a[0]", "{x}", ""} {
			assert.Equal(t, NewStringKey(prefix, k).String(), AppendKeyString(prefix.String(), k), "%s + %q", prefix, k)
		}
		assert.Equal(t, NewIndex(prefix, 7).String(), AppendIndexString(prefix.String(), 7))
	}
}

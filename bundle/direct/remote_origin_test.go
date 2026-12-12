package direct

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContainsReference(t *testing.T) {
	assert.True(t, containsReference("a-${x.y}", "${x.y}"))
	assert.False(t, containsReference("a-$${x.y}", "${x.y}"))
	assert.True(t, containsReference("$${x.y}-${x.y}", "${x.y}"))
	assert.False(t, containsReference("a-${x.z}", "${x.y}"))
}

func TestSubstituteTemplate(t *testing.T) {
	configured := map[string]string{"${jobs.a.name}": "job-a", "${jobs.b.name}": "has-${literal}", "${jobs.d.name}": "cost$"}
	remote := map[string]string{"${jobs.k.name}": "jobk2-${tag}", "${jobs.c.name}": "${jobs.a.name}"}
	substitute := func(template string) string {
		result, ok := substituteTemplate(template, configured, remote)
		assert.True(t, ok, template)
		return result
	}

	assert.Equal(t, "m-job-a-${tag.x}", substitute("m-${jobs.a.name}-${tag.x}"))
	// A field that took a remote value through another field gets that field's template.
	assert.Equal(t, "m-jobk2-${tag}", substitute("m-${jobs.k.name}"))
	// One pass: a substituted template is not substituted again.
	assert.Equal(t, "m-${jobs.a.name}", substitute("m-${jobs.c.name}"))
	// A configured value is escaped, so it reads as a literal.
	assert.Equal(t, "m-has-$${literal}", substitute("m-${jobs.b.name}"))
	// An escaped reference stays as it is.
	assert.Equal(t, "m-$${jobs.a.name}", substitute("m-$${jobs.a.name}"))
	assert.Equal(t, "plain", substitute("plain"))

	// A value ending in "$" would escape the reference after it.
	_, ok := substituteTemplate("${jobs.d.name}${tag.x}", configured, remote)
	assert.False(t, ok)
}

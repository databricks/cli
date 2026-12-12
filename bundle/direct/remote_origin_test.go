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
	configured := map[string]string{"${jobs.a.name}": "job-a", "${jobs.b.name}": "has-${literal}"}
	remote := map[string]string{"${jobs.k.name}": "jobk2-${tag}", "${jobs.c.name}": "${jobs.a.name}"}

	assert.Equal(t, "m-job-a-${tag.x}", substituteTemplate("m-${jobs.a.name}-${tag.x}", configured, remote))
	// A field that took a remote value through another field gets that field's template.
	assert.Equal(t, "m-jobk2-${tag}", substituteTemplate("m-${jobs.k.name}", configured, remote))
	// One pass: a substituted template is not substituted again.
	assert.Equal(t, "m-${jobs.a.name}", substituteTemplate("m-${jobs.c.name}", configured, remote))
	// A configured value is escaped, so it reads as a literal.
	assert.Equal(t, "m-has-$${literal}", substituteTemplate("m-${jobs.b.name}", configured, remote))
	// An escaped reference stays as it is.
	assert.Equal(t, "m-$${jobs.a.name}", substituteTemplate("m-$${jobs.a.name}", configured, remote))
	assert.Equal(t, "plain", substituteTemplate("plain", configured, remote))
}

package skills

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSkillName(t *testing.T) {
	for _, name := range []string{"a", "alpha", "databricks-core", "skill2", strings.Repeat("a", MaxSkillNameLength)} {
		assert.True(t, IsSkillName(name), name)
	}
	for _, name := range []string{"", "-foo", "a b", "Alpha", "a--b", "a_b", "a/b", "a.b", strings.Repeat("a", MaxSkillNameLength+1)} {
		assert.False(t, IsSkillName(name), name)
	}
}

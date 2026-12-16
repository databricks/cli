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

func TestIsWindowsDeviceName(t *testing.T) {
	for _, name := range []string{"con", "CON", "Con", "prn", "aux", "nul", "com1", "COM9", "lpt1", "Lpt9", "conin$", "com\u00b9"} {
		assert.True(t, IsWindowsDeviceName(name), name)
	}
	for _, name := range []string{"", "alpha", "con2", "com", "com0", "com10", "lpt", "lpt0", "console", "con.txt"} {
		assert.False(t, IsWindowsDeviceName(name), name)
	}
}

func TestIsWindowsDeviceFile(t *testing.T) {
	for _, name := range []string{"con", "CON.txt", "com1.md", "lpt1.tar.gz", "nul ", "aux .md"} {
		assert.True(t, IsWindowsDeviceFile(name), name)
	}
	for _, name := range []string{"SKILL.md", "console.md", "com10.md", "a.con", ".con"} {
		assert.False(t, IsWindowsDeviceFile(name), name)
	}
}

func TestSkillNameProblem(t *testing.T) {
	assert.Empty(t, SkillNameProblem("databricks-core"))
	for _, name := range []string{"-foo", "foo-", "a b", "Alpha", ""} {
		assert.Contains(t, SkillNameProblem(name), "lowercase letters and digits, with single hyphens only between them", name)
	}
	for _, name := range []string{"con", "com1", "lpt1", "nul"} {
		assert.Equal(t, "the name is a reserved Windows device name", SkillNameProblem(name), name)
	}
}

package build

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAgentSkillsFallbackVersion(t *testing.T) {
	orig := agentSkillsFallbackVersion
	t.Cleanup(func() { agentSkillsFallbackVersion = orig })

	for _, tc := range []struct {
		name  string
		built string
		want  string
	}{
		{name: "development build", built: "", want: checkedInAgentSkillsFallbackVersion},
		{name: "newer release at build time", built: "9.9.9", want: "9.9.9"},
		{name: "older release at build time", built: "0.0.1", want: checkedInAgentSkillsFallbackVersion},
		{name: "same release", built: checkedInAgentSkillsFallbackVersion, want: checkedInAgentSkillsFallbackVersion},
		{name: "not a version", built: "latest", want: checkedInAgentSkillsFallbackVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentSkillsFallbackVersion = tc.built
			assert.Equal(t, tc.want, AgentSkillsFallbackVersion())
		})
	}
}

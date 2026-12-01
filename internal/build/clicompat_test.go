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
		{name: "development build", built: "", want: ""},
		{name: "release at build time", built: "0.2.57", want: "0.2.57"},
		{name: "tag at build time", built: "v0.2.57", want: "0.2.57"},
		{name: "not a version", built: "latest", want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentSkillsFallbackVersion = tc.built
			assert.Equal(t, tc.want, AgentSkillsFallbackVersion())
		})
	}
}

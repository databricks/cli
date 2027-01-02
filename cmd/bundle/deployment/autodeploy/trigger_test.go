package autodeploy

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/gitwebhooks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInferProvider(t *testing.T) {
	tests := []struct {
		url      string
		provider gitwebhooks.GitProvider
		ok       bool
	}{
		{"https://GitHub.com/acme/repo.git", gitwebhooks.GitProviderGitHub, true},
		{"https://dev.azure.com/acme/project/_git/repo", gitwebhooks.GitProviderAzureDevOpsServices, true},
		// A GitHub Enterprise or self-managed GitLab host could be either.
		{"https://git.example.test/acme/repo", "", false},
	}
	for _, tc := range tests {
		provider, ok := inferProvider(tc.url)
		assert.Equal(t, tc.provider, provider, tc.url)
		assert.Equal(t, tc.ok, ok, tc.url)
	}
}

func TestParseGitProvider(t *testing.T) {
	provider, err := parseGitProvider("GITLAB")
	assert.NoError(t, err)
	assert.Equal(t, gitwebhooks.GitProviderGitLab, provider)

	_, err = parseGitProvider("gitea")
	assert.ErrorContains(t, err, "Supported values: gitHub,")
}

func TestResolveTriggerUnreadableRepository(t *testing.T) {
	_, err := resolveTrigger(&bundle.Bundle{})
	assert.ErrorContains(t, err, "could not read the bundle's Git repository")
}

func TestResolveTriggerSelectedConfigFile(t *testing.T) {
	inGitRepo := true
	b := &bundle.Bundle{InGitRepo: &inGitRepo, SelectedConfigFile: "project/custom.json"}
	b.Config.Bundle.Git.OriginURL = "https://github.com/org/repo"
	_, err := resolveTrigger(b)
	assert.EqualError(t, err, "auto-deploy does not support the configuration file custom.json that DATABRICKS_BUNDLE_ROOT selects. To use auto-deploy, move it to a directory of its own as databricks.yml")
}

func TestQuote(t *testing.T) {
	assert.Equal(t, `"a\"b\\c"`, quote(`a"b\c`))
}

// The fake rejects a trigger without push_event, so only a unit test reaches that path.
func TestTemplatesWithoutPushEvent(t *testing.T) {
	trigger := gitwebhooks.WebhookTrigger{TriggerConfig: &gitwebhooks.DeploymentTriggerConfig{
		DabsDeploy: &gitwebhooks.DabsDeployTarget{DeploymentMode: "dev"},
		TriggerID:  "t1",
	}}

	ctx, out := cmdio.NewTestContextWithStdout(t.Context())
	require.NoError(t, cmdio.RenderWithTemplate(ctx, trigger, "", getTemplate))
	assert.Contains(t, out.String(), "Branch:     \n")

	ctx, out = cmdio.NewTestContextWithStdout(t.Context())
	require.NoError(t, cmdio.RenderWithTemplate(ctx, []gitwebhooks.WebhookTrigger{trigger}, "", listTemplate))
	assert.Contains(t, out.String(), "t1")
}

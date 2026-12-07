package autodeploy

import (
	"testing"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/libs/gitwebhooks"
	"github.com/stretchr/testify/assert"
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

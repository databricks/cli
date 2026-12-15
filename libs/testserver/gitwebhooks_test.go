package testserver

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseGitWebhooksFilter(t *testing.T) {
	terms, err := parseGitWebhooksFilter(`repo_url = "https://github.com/acme/repo" AND trigger_config.dabs_deploy.bundle_yml_repo_path = "R AND D/\"x\"\\databricks.yml"`)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"repo_url": "https://github.com/acme/repo",
		"trigger_config.dabs_deploy.bundle_yml_repo_path": `R AND D/"x"\databricks.yml`,
	}, terms)

	// The service takes only \" and \\ as escapes.
	_, err = parseGitWebhooksFilter(`repo_url = "a\nb"`)
	assert.ErrorContains(t, err, "unsupported escape")

	_, err = parseGitWebhooksFilter(`repo_url = "a" AND repo_url = "b"`)
	assert.ErrorContains(t, err, "more than once")

	_, err = parseGitWebhooksFilter(`repo_url = "a" AND `)
	assert.ErrorContains(t, err, "expected a term")
}

package autodeploy

import (
	"encoding/json"
	"testing"

	"github.com/databricks/cli/libs/gitwebhooks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteRequestWithoutPushEvent(t *testing.T) {
	found := &gitwebhooks.WebhookTrigger{
		RepoURL:       "https://github.com/acme/repo",
		GitProvider:   gitwebhooks.GitProviderGitHub,
		TriggerConfig: &gitwebhooks.DeploymentTriggerConfig{DabsDeploy: &gitwebhooks.DabsDeployTarget{}},
	}
	body, err := json.Marshal(deleteRequest(found, trigger{bundlePath: "databricks.yml", target: "prod"}))
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"repo_url": "https://github.com/acme/repo",
		"git_provider": "GITHUB",
		"trigger_config": {
			"push_event": {},
			"dabs_deploy": {"bundle_yml_repo_path": "databricks.yml", "deployment_mode": "prod"}
		}
	}`, string(body))
}

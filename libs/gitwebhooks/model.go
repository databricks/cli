package gitwebhooks

// GitProvider is the Git provider of a repository.
type GitProvider string

const (
	GitProviderGitHub                  GitProvider = "GITHUB"
	GitProviderGitHubEnterprise        GitProvider = "GITHUB_ENTERPRISE"
	GitProviderGitLab                  GitProvider = "GITLAB"
	GitProviderGitLabEnterpriseEdition GitProvider = "GITLAB_ENTERPRISE_EDITION"
	GitProviderBitbucketCloud          GitProvider = "BITBUCKET_CLOUD"
	GitProviderBitbucketServer         GitProvider = "BITBUCKET_SERVER"
	GitProviderAzureDevOpsServices     GitProvider = "AZURE_DEV_OPS_SERVICES"
	GitProviderAwsCodeCommit           GitProvider = "AWS_CODE_COMMIT"
)

// PushEventConfig triggers on commits pushed to a branch.
type PushEventConfig struct {
	Branch string `json:"branch,omitempty"`
}

// DeployAsIdentity is the user or service principal a deploy runs as. Exactly one field is set.
type DeployAsIdentity struct {
	UserEmail                string `json:"user_email,omitempty"`
	ServicePrincipalClientID string `json:"service_principal_client_id,omitempty"`
}

// DabsDeployTarget deploys a bundle target. The service keys a DABs trigger on
// BundleYmlRepoPath and DeploymentMode, which is the bundle target.
type DabsDeployTarget struct {
	BundleYmlRepoPath string            `json:"bundle_yml_repo_path"`
	DeploymentMode    string            `json:"deployment_mode"`
	DeployAs          *DeployAsIdentity `json:"deploy_as,omitempty"`
}

// DeploymentTriggerConfig combines the event that triggers a deploy with what it deploys.
// The service also has app and job targets, which the CLI does not set up.
type DeploymentTriggerConfig struct {
	PushEvent  *PushEventConfig  `json:"push_event,omitempty"`
	DabsDeploy *DabsDeployTarget `json:"dabs_deploy,omitempty"`

	// TriggerID is output only.
	TriggerID string `json:"trigger_id,omitempty"`
}

// WebhookTrigger is a deployment trigger on the webhook of a repository.
type WebhookTrigger struct {
	// Name has the format webhook-triggers/{trigger_id}.
	Name          string                   `json:"name,omitempty"`
	RepoURL       string                   `json:"repo_url,omitempty"`
	GitProvider   GitProvider              `json:"git_provider,omitempty"`
	TriggerConfig *DeploymentTriggerConfig `json:"trigger_config,omitempty"`
}

type UpsertWebhookTrigger struct {
	RepoURL       string                   `json:"repo_url"`
	GitProvider   GitProvider              `json:"git_provider"`
	TriggerConfig *DeploymentTriggerConfig `json:"trigger_config"`
}

type UpsertWebhookTriggerResponse struct {
	WebhookID string `json:"webhook_id,omitempty"`
	TriggerID string `json:"trigger_id,omitempty"`
}

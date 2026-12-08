package autodeploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/gitwebhooks"
	"github.com/databricks/cli/libs/iamutil"
	"github.com/databricks/databricks-sdk-go/apierr"
	"github.com/spf13/cobra"
)

func newCreateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Deploy this bundle target on every push to a branch",
		Long: `Deploy this bundle target on every push to a branch.

Creates the auto-deploy trigger for the target, or updates it if the target
already has one. A new trigger also deploys the branch's latest commit right
away.

The trigger is for the bundle's origin URL, its path in the repository and the
target. The Git provider is inferred for github.com and dev.azure.com. For any
other host, pass --git-provider.

Examples:
  databricks bundle deployment auto-deploy create -t prod
  databricks bundle deployment auto-deploy create -t prod --branch release --deploy-as 692bc6d0-ffa3-11ed-be56-0242ac120002`,
		Args: root.NoArgs,
	}

	var branch string
	var deployAs string
	var providerFlag string
	cmd.Flags().StringVar(&branch, "branch", "", "Branch whose pushes deploy the target. Defaults to bundle.git.branch.")
	cmd.Flags().StringVar(&deployAs, "deploy-as", "", "Application ID of the service principal to deploy as, or your own email. Defaults to the trigger's service principal if it has one, otherwise to you.")
	cmd.Flags().StringVar(&providerFlag, "git-provider", "", "Git provider of the repository, for hosts other than github.com and dev.azure.com. Case insensitive. Supported values: gitHub, gitHubEnterprise, bitbucketCloud, bitbucketServer, azureDevOpsServices, gitLab, gitLabEnterpriseEdition, awsCodeCommit.")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("branch") && branch == "" {
			return errors.New("--branch is empty. Pass a branch name, or omit the flag to use git.branch or the current branch")
		}
		if cmd.Flags().Changed("deploy-as") && deployAs == "" {
			return errors.New("--deploy-as is empty. Pass a service principal application ID, or your own email to deploy as you. Omit the flag to keep the trigger's service principal")
		}
		var providerOverride gitwebhooks.GitProvider
		if providerFlag != "" {
			var err error
			providerOverride, err = parseGitProvider(providerFlag)
			if err != nil {
				return err
			}
		}

		// Whether the configuration sets the branch, before LoadGitDetails fills in the current one.
		var branchConfigured bool
		b, err := loadBundle(cmd, func(b *bundle.Bundle) {
			branchConfigured = b.Config.Bundle.Git.Branch != ""
		})
		if err != nil {
			return err
		}
		ctx := cmd.Context()

		if override := localVariableOverride(ctx, cmd, b); override != "" {
			return fmt.Errorf("auto-deploy deploys with the variable values in the configuration only, but %s overrides them here. Set the values as variable defaults or target overrides instead", override)
		}

		t, err := resolveTrigger(b)
		if err != nil {
			return err
		}
		provider, err := resolveProvider(t.repoURL, providerOverride)
		if err != nil {
			return err
		}

		// A git.branch that resolves to "" unsets it, which leaves the current branch.
		configuredBranch := b.Config.Bundle.Git.Branch
		if dynvar.ContainsVariableReference(configuredBranch) {
			return unresolvedGitReference("bundle.git.branch")
		}
		pinned := branchConfigured && configuredBranch != ""
		if branch == "" {
			branch = b.Config.Bundle.Git.ActualBranch
			if pinned {
				branch = configuredBranch
			}
		}
		if branch == "" {
			return errors.New("cannot determine the branch to deploy from. Pass it with --branch")
		}
		// A deploy fails when the pushed branch is not the configured one.
		if pinned && branch != configuredBranch {
			return fmt.Errorf("git.branch is %s for target %s, so a deploy from %s would fail. Omit --branch, or change git.branch", configuredBranch, t.target, branch)
		}

		api, err := gitwebhooks.New(b.WorkspaceClient(ctx))
		if err != nil {
			return err
		}
		identity := deployAsIdentity(deployAs)
		if identity == nil {
			// An upsert without deploy_as deploys as the caller, so an update that omits the flag
			// would move a trigger off its service principal. Reads show deploy_as only for a
			// service principal other than the caller, so a trigger that deploys as another user
			// still moves to the caller.
			existing, err := lookupTrigger(ctx, api, t)
			if err != nil {
				return err
			}
			if existing != nil {
				identity = existing.TriggerConfig.DabsDeploy.DeployAs
			}
		}
		resp, err := api.UpsertWebhookTrigger(ctx, gitwebhooks.UpsertWebhookTrigger{
			RepoURL:     t.repoURL,
			GitProvider: provider,
			TriggerConfig: &gitwebhooks.DeploymentTriggerConfig{
				PushEvent: &gitwebhooks.PushEventConfig{Branch: branch},
				DabsDeploy: &gitwebhooks.DabsDeployTarget{
					BundleYmlRepoPath: t.bundlePath,
					DeploymentMode:    t.target,
					DeployAs:          identity,
				},
			},
		})
		if err != nil {
			return withCredentialHint(err)
		}

		if root.OutputType(cmd) == flags.OutputJSON {
			return cmdio.Render(ctx, resp)
		}
		deploysAs := "you"
		if identity != nil {
			deploysAs = identity.ServicePrincipalClientID + identity.UserEmail
		}
		cmdio.LogString(ctx, fmt.Sprintf("Pushes to branch %s now deploy target %s as %s.\nTrigger ID: %s", branch, t.target, deploysAs, resp.TriggerID))
		return nil
	}

	return cmd
}

// localVariableOverride names the --var flag, environment variable or overrides file that sets a
// variable here, or returns "". The runner deploys from a clone, which has none of them.
func localVariableOverride(ctx context.Context, cmd *cobra.Command, b *bundle.Bundle) string {
	if cmd.Flags().Changed("var") {
		return "--var"
	}
	for _, name := range slices.Sorted(maps.Keys(b.Config.Variables)) {
		if _, ok := env.Lookup(ctx, mutator.VariableEnvPrefix+name); ok {
			return mutator.VariableEnvPrefix + name
		}
	}
	// Like SetVariables, count only file entries that set a defined variable. It ignores the
	// entry of a lookup variable.
	overrides := mutator.VariableOverridesPath(b.Config.Bundle.Target)
	data, err := os.ReadFile(filepath.Join(b.BundleRootPath, overrides))
	if err != nil {
		return ""
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(data, &values) != nil {
		return ""
	}
	for name, v := range b.Config.Variables {
		if value, ok := values[name]; ok && string(value) != "null" && v.Lookup == nil {
			return overrides
		}
	}
	return ""
}

// deployAsIdentity returns nil for an empty deployAs, so the service deploys as the caller.
func deployAsIdentity(deployAs string) *gitwebhooks.DeployAsIdentity {
	if deployAs == "" {
		return nil
	}
	// A service principal's application ID is a UUID.
	if iamutil.IsServicePrincipalName(deployAs) {
		return &gitwebhooks.DeployAsIdentity{ServicePrincipalClientID: deployAs}
	}
	return &gitwebhooks.DeployAsIdentity{UserEmail: deployAs}
}

// withCredentialHint adds the fix to an upsert error for a caller who has Git credentials, but none
// for the repository's provider.
func withCredentialHint(err error) error {
	apiErr, ok := errors.AsType[*apierr.APIError](err)
	if !ok {
		return err
	}
	info := apiErr.ErrorDetails().ErrorInfo
	if info == nil || info.Reason != "GIT_CREDENTIAL_PROVIDER_MISMATCHED" {
		return err
	}
	provider := info.Metadata["repositoryGitProvider"]
	if provider == "" {
		return err
	}
	return fmt.Errorf(`%w

Add a Git credential for %s, then run this command again:
  databricks git-credentials create %s --git-username <username> --personal-access-token <token>
Or switch a credential you have to %s:
  databricks git-credentials update <credential-id> %s --git-username <username> --personal-access-token <token>
You can also do this in Settings > Linked accounts`, err, provider, provider, provider, provider)
}

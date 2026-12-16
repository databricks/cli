package autodeploy

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/config"
	"github.com/databricks/cli/bundle/config/mutator"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/cmd/bundle/utils"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/dyn/dynvar"
	"github.com/databricks/cli/libs/gitwebhooks"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/shellquote"
	"github.com/databricks/databricks-sdk-go/listing"
	"github.com/spf13/cobra"
)

// trigger identifies the auto-deploy trigger of a bundle target.
type trigger struct {
	repoURL string

	// bundlePath is the repository-relative path to the bundle's configuration file.
	bundlePath string
	target     string

	// profile is the -p flag, which the commands that this one suggests need too.
	profile string
}

// Auto-deploy infers only these providers. Any other host takes --git-provider, since
// a host name does not tell, for example, GitHub Enterprise from GitLab self-managed.
var providersByHost = map[string]gitwebhooks.GitProvider{
	"github.com":    gitwebhooks.GitProviderGitHub,
	"dev.azure.com": gitwebhooks.GitProviderAzureDevOpsServices,
}

// loadBundle loads the bundle with only its Git details and variables, not the rest of Initialize.
// Initialize runs its checks and lookups as the caller, but the deploys run as --deploy-as: a
// mode: production target without workspace.root_path fails for a user, not a service principal.
// initFunc, if set, runs before the Git details are loaded.
func loadBundle(cmd *cobra.Command, initFunc func(*bundle.Bundle)) (*bundle.Bundle, error) {
	return utils.ProcessBundle(cmd, utils.ProcessOptions{
		InitFunc:       initFunc,
		SkipInitialize: true,
		PostInitFunc: func(ctx context.Context, b *bundle.Bundle) error {
			bundle.ApplySeqContext(ctx, b,
				// LoadGitDetails falls back to the sync root outside a Git repository.
				mutator.RewriteSyncPaths(),
				mutator.SyncDefaultPath(),
				mutator.SyncInferRoot(),
				mutator.LoadGitDetails(),
				mutator.SetVariables(),
				mutator.ResolveVariableReferencesInGit(),
			)
			if logdiag.HasError(ctx) {
				return root.ErrAlreadyPrinted
			}
			return nil
		},
	})
}

// resolveTrigger reads the trigger of the bundle's target from its Git details.
func resolveTrigger(b *bundle.Bundle) (trigger, error) {
	git := b.Config.Bundle.Git
	// LoadGitDetails leaves InGitRepo unset when it could not read the repository, and warns why.
	if b.InGitRepo == nil {
		return trigger{}, errors.New("auto-deploy could not read the bundle's Git repository. See the warning above")
	}
	if !*b.InGitRepo {
		return trigger{}, errors.New("auto-deploy needs the bundle in a clone of its Git repository, and this directory is not in one")
	}
	if git.OriginURL == "" {
		return trigger{}, errors.New("auto-deploy needs the bundle's Git repository to have an origin remote. To add one, run: git remote add origin <url>")
	}
	// The errors about the origin leave out its URL: LoadGitDetails strips credentials from a
	// discovered origin, but not from a configured one.
	if dynvar.ContainsVariableReference(git.OriginURL) {
		return trigger{}, unresolvedGitReference("bundle.git.origin_url")
	}
	u, err := url.Parse(git.OriginURL)
	if err == nil && u.User != nil {
		return trigger{}, errors.New("bundle.git.origin_url contains credentials. Remove the user name and password from it")
	}
	// The service keys webhooks on the HTTPS URL and clones over HTTPS. It cannot parse the
	// scp-like SSH form, and an ssh:// URL would be a different webhook than the HTTPS one.
	if err != nil || u.Scheme != "https" {
		return trigger{}, errors.New("auto-deploy needs the HTTPS URL of the repository, but the origin URL is not one. Set bundle.git.origin_url to the HTTPS URL")
	}

	// The trigger names the configuration file, and nothing confirms that the service deploys
	// one that directory discovery would not load, rather than the directory's own.
	if b.SelectedConfigFile != "" {
		return trigger{}, fmt.Errorf("auto-deploy does not support the configuration file %s that %s selects. To use auto-deploy, move it to a directory of its own as databricks.yml", filepath.Base(b.SelectedConfigFile), env.RootVariable)
	}

	configFile, err := config.FileNames.FindInPath(b.BundleRootPath)
	if err != nil {
		return trigger{}, err
	}

	return trigger{
		repoURL:    git.OriginURL,
		bundlePath: path.Join(git.BundleRootPath, filepath.Base(configFile)),
		target:     b.Config.Bundle.Target,
	}, nil
}

// unresolvedGitReference is the error for a bundle.git setting that keeps a reference after
// loadBundle. Such a reference needs a value that only the deploy, as its own identity, can resolve.
func unresolvedGitReference(field string) error {
	return fmt.Errorf("%s has a reference that auto-deploy cannot resolve. It resolves only ${bundle.*} and ${var.*} references in bundle.git", field)
}

// gitProviderNames are the --git-provider values that `apps` and `repos` take, in the order their
// help lists them, with the API value each one maps to.
var gitProviderNames = []struct {
	name     string
	provider gitwebhooks.GitProvider
}{
	{"gitHub", gitwebhooks.GitProviderGitHub},
	{"gitHubEnterprise", gitwebhooks.GitProviderGitHubEnterprise},
	{"bitbucketCloud", gitwebhooks.GitProviderBitbucketCloud},
	{"bitbucketServer", gitwebhooks.GitProviderBitbucketServer},
	{"azureDevOpsServices", gitwebhooks.GitProviderAzureDevOpsServices},
	{"gitLab", gitwebhooks.GitProviderGitLab},
	{"gitLabEnterpriseEdition", gitwebhooks.GitProviderGitLabEnterpriseEdition},
	{"awsCodeCommit", gitwebhooks.GitProviderAwsCodeCommit},
}

// parseGitProvider accepts a --git-provider value case insensitively, as `apps` and `repos` do.
func parseGitProvider(value string) (gitwebhooks.GitProvider, error) {
	names := make([]string, len(gitProviderNames))
	for i, p := range gitProviderNames {
		if strings.EqualFold(value, p.name) {
			return p.provider, nil
		}
		names[i] = p.name
	}
	return "", fmt.Errorf("--git-provider %s is not supported. Supported values: %s", value, strings.Join(names, ", "))
}

// loadTrigger loads the bundle and returns the trigger of its target, with the API to look it up.
func loadTrigger(cmd *cobra.Command) (trigger, *gitwebhooks.API, error) {
	b, err := loadBundle(cmd, nil)
	if err != nil {
		return trigger{}, nil, err
	}
	t, err := resolveTrigger(b)
	if err != nil {
		return trigger{}, nil, err
	}
	t.profile = profileFlag(cmd)
	api, err := gitwebhooks.New(b.WorkspaceClient(cmd.Context()))
	return t, api, err
}

// profileFlag returns the -p flag if it is set.
func profileFlag(cmd *cobra.Command) string {
	if f := cmd.Flag("profile"); f != nil && f.Changed {
		return f.Value.String()
	}
	return ""
}

// workspaceFlags are the -t and -p flags that make a suggested command use this command's workspace.
func (t trigger) workspaceFlags() string {
	flags := "-t " + shellquote.BashArg(t.target)
	if t.profile != "" {
		flags += " -p " + shellquote.BashArg(t.profile)
	}
	return flags
}

// createCommand is the command that creates the trigger of the bundle's target.
func (t trigger) createCommand() string {
	return "databricks bundle deployment auto-deploy create " + t.workspaceFlags()
}

// bundleFilter matches the triggers of every target of the bundle.
func (t trigger) bundleFilter() string {
	return fmt.Sprintf("repo_url = %s AND trigger_config.dabs_deploy.bundle_yml_repo_path = %s", quote(t.repoURL), quote(t.bundlePath))
}

// targetFilter matches the trigger of the bundle's target. The service has at most one.
func (t trigger) targetFilter() string {
	return t.bundleFilter() + " AND trigger_config.dabs_deploy.deployment_mode = " + quote(t.target)
}

// quote quotes s as an AIP-160 string. Not strconv.Quote: the filter takes only \" and \\ as escapes.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// lookupTrigger returns the trigger of the bundle's target, or nil if it has none that the caller
// can view.
func lookupTrigger(ctx context.Context, api *gitwebhooks.API, t trigger) (*gitwebhooks.WebhookTrigger, error) {
	// The first match is the only one, so stop there: the service pages over all of the
	// repository's triggers, and the page with the match can still have a next page.
	found, err := api.ListWebhookTriggers(ctx, gitwebhooks.ListWebhookTriggersRequest{Filter: t.targetFilter()}).Next(ctx)
	if errors.Is(err, listing.ErrNoMoreItems) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &found, nil
}

// findTrigger returns the trigger of the bundle's target, or an error if it has none.
func findTrigger(ctx context.Context, api *gitwebhooks.API, t trigger) (*gitwebhooks.WebhookTrigger, error) {
	found, err := lookupTrigger(ctx, api, t)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, fmt.Errorf("target %s has no auto-deploy trigger that you can view. Only a trigger's creator and workspace admins can view it. To create one, run: %s", t.target, t.createCommand())
	}
	return found, nil
}

// resolveProvider returns the provider flag if set, or the one inferred from the repository URL.
func resolveProvider(repoURL string, flag gitwebhooks.GitProvider) (gitwebhooks.GitProvider, error) {
	if flag != "" {
		return flag, nil
	}
	provider, ok := inferProvider(repoURL)
	if !ok {
		return "", fmt.Errorf("cannot infer the Git provider of %s. Pass it with --git-provider", repoURL)
	}
	return provider, nil
}

func inferProvider(repoURL string) (gitwebhooks.GitProvider, bool) {
	u, err := url.Parse(repoURL)
	if err != nil {
		return "", false
	}
	provider, ok := providersByHost[strings.ToLower(u.Hostname())]
	return provider, ok
}

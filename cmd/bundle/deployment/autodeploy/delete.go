package autodeploy

import (
	"errors"
	"fmt"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/agent"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/gitwebhooks"
	"github.com/spf13/cobra"
)

func newDeleteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Stop auto-deploying this bundle target",
		Long: `Stop auto-deploying this bundle target.

Deletes the target's auto-deploy trigger and the job that runs its deploys.
The service keeps the trigger's past attempts, but the attempts command can no
longer show them.

The command finds the trigger through the target in the bundle configuration.
Delete a target's trigger before you remove or rename the target, move the
bundle file or change its origin URL. If you already have, restore the old
configuration to delete it.`,
		Args: root.NoArgs,
	}

	var autoApprove bool
	cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip the confirmation prompt")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// Checked before the bundle loads: without a terminal, nothing else decides the outcome.
		if !autoApprove && !cmdio.IsPromptSupported(cmd.Context()) {
			return errors.New("this deletes the auto-deploy trigger of the bundle target and the job that runs its deploys. To proceed, use --auto-approve." + agent.AgentNotice())
		}

		t, api, err := loadTrigger(cmd)
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		found, err := lookupTrigger(ctx, api, t)
		if err != nil {
			return err
		}
		if found == nil {
			return fmt.Errorf("target %s has no auto-deploy trigger that you can view. Only a trigger's creator and workspace admins can view or delete it", t.target)
		}

		if !autoApprove {
			ok, err := cmdio.AskYesOrNo(ctx, fmt.Sprintf("Delete the auto-deploy trigger of target %s and the job that runs its deploys?", t.target))
			if err != nil {
				return err
			}
			if !ok {
				cmdio.LogString(ctx, "Delete canceled.")
				return nil
			}
		}

		err = api.DeleteWebhookTrigger(ctx, deleteRequest(found, t))
		if err != nil {
			return err
		}
		cmdio.LogString(ctx, fmt.Sprintf("Deleted the auto-deploy trigger of target %s.", t.target))
		return nil
	}

	return cmd
}

// deleteRequest identifies the trigger to delete by its repository, bundle path and target.
func deleteRequest(found *gitwebhooks.WebhookTrigger, t trigger) gitwebhooks.DeleteWebhookTrigger {
	// The service ignores the push event's value but rejects a request without one, and a trigger
	// for another event has none.
	pushEvent := found.TriggerConfig.PushEvent
	if pushEvent == nil {
		pushEvent = &gitwebhooks.PushEventConfig{}
	}
	return gitwebhooks.DeleteWebhookTrigger{
		RepoURL:     found.RepoURL,
		GitProvider: found.GitProvider,
		TriggerConfig: &gitwebhooks.DeploymentTriggerConfig{
			PushEvent: pushEvent,
			DabsDeploy: &gitwebhooks.DabsDeployTarget{
				BundleYmlRepoPath: t.bundlePath,
				DeploymentMode:    t.target,
			},
		},
	}
}

package autodeploy

import (
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

// The service omits deploy_as unless it is a service principal other than the caller, so an unset
// value is the caller or a user it doesn't show.
const deployAsUnset = "you or a user (not shown)"

const deployAsTemplate = `{{with .TriggerConfig.DabsDeploy.DeployAs}}{{or .ServicePrincipalClientID .UserEmail}}{{else}}` + deployAsUnset + `{{end}}`

// A trigger for another event has no push_event.
const branchTemplate = `{{with .TriggerConfig.PushEvent}}{{.Branch}}{{end}}`

const getTemplate = `Trigger ID: {{.TriggerConfig.TriggerID}}
Repository: {{.RepoURL}}
Bundle:     {{.TriggerConfig.DabsDeploy.BundleYmlRepoPath}}
Target:     {{.TriggerConfig.DabsDeploy.DeploymentMode}}
Branch:     ` + branchTemplate + `
Deploy as:  ` + deployAsTemplate + `
`

func newGetCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Show the auto-deploy trigger of this bundle target",
		Args:  root.NoArgs,
		Annotations: map[string]string{
			"template": getTemplate,
		},
	}

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		t, api, err := loadTrigger(cmd)
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		found, err := findTrigger(ctx, api, t)
		if err != nil {
			return err
		}
		return cmdio.Render(ctx, found)
	}

	return cmd
}

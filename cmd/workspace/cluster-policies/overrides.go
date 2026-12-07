package cluster_policies

import (
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/compute"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command, _ *compute.ListClusterPoliciesRequest) {
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{.PolicyId | green}}	{{.Name}}
	{{end}}`)
}

func getOverride(getCmd *cobra.Command, _ *compute.GetClusterPolicyRequest) {
	// Definition is optional in the response, and pretty_json fails on an empty string.
	getCmd.Annotations["template"] = cmdio.Heredoc(`{{with .Definition}}{{pretty_json .}}{{end}}`)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
	getOverrides = append(getOverrides, getOverride)
}

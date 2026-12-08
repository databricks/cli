package cluster_policies

import (
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/databricks-sdk-go/service/compute"
	clusterpolicies "github.com/databricks/sdk-go/clusterpolicies/v2"
	"github.com/spf13/cobra"
)

// The templates read the fields through value, so that they render the classic SDK's
// values and the pointer fields of the modular Go SDK's alike.
var (
	listTemplate = cmdio.Heredoc(`
	{{range .}}{{.PolicyId | value | green}}	{{.Name | value}}
	{{end}}`)
	// Definition is optional in the response, and pretty_json fails on an empty string.
	getTemplate = cmdio.Heredoc(`{{with value .Definition}}{{pretty_json .}}{{end}}`)
)

func listOverride(listCmd *cobra.Command, _ *compute.ListClusterPoliciesRequest) {
	listCmd.Annotations["template"] = listTemplate
}

func listModularOverride(listCmd *cobra.Command, _ *clusterpolicies.ListPoliciesRequest) {
	listCmd.Annotations["template"] = listTemplate
}

func getOverride(getCmd *cobra.Command, _ *compute.GetClusterPolicyRequest) {
	getCmd.Annotations["template"] = getTemplate
}

func getModularOverride(getCmd *cobra.Command, _ *clusterpolicies.GetPolicyRequest) {
	getCmd.Annotations["template"] = getTemplate
}

func init() {
	listOverrides = append(listOverrides, listOverride)
	listModularOverrides = append(listModularOverrides, listModularOverride)
	getOverrides = append(getOverrides, getOverride)
	getModularOverrides = append(getModularOverrides, getModularOverride)
}

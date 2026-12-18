package credentials

import (
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command) {
	// StsRole is nil when aws_credentials has no sts_role. The API always returns
	// aws_credentials, so AwsCredentials needs no guard.
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{.CredentialsId | green}}	{{.CredentialsName}}	{{with .AwsCredentials.StsRole}}{{.RoleArn}}{{end}}
	{{end}}`)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
}

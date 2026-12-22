package encryption_keys

import (
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command) {
	// AwsKeyInfo is nil on a key that has no aws_key_info, such as a Google Cloud key.
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{.CustomerManagedKeyId | green}}	{{range .UseCases}}{{.}} {{end}}	{{with .AwsKeyInfo}}{{.KeyArn}}{{end}}
	{{end}}`)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
}

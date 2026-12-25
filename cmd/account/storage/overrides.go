package storage

import (
	"github.com/databricks/cli/libs/cmdio"
	"github.com/spf13/cobra"
)

func listOverride(listCmd *cobra.Command) {
	// RootBucketInfo is nil when the API leaves root_bucket_info out.
	listCmd.Annotations["template"] = cmdio.Heredoc(`
	{{range .}}{{.StorageConfigurationId | green}}	{{.StorageConfigurationName}}	{{with .RootBucketInfo}}{{.BucketName}}{{end}}
	{{end}}`)
}

func init() {
	listOverrides = append(listOverrides, listOverride)
}

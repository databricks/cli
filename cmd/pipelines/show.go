package pipelines

import (
	"github.com/databricks/cli/cmd/root"
	"github.com/spf13/cobra"
)

func showCommand() *cobra.Command {
	var f queryFlags

	cmd := &cobra.Command{
		Use:   "show TABLE",
		Short: "Preview a table's columns and sample rows",
		Long: `Preview a table's columns and sample rows on a SQL warehouse.

TABLE is a fully-qualified name: catalog.schema.table (Unity Catalog) or
schema.table (legacy Hive metastore).`,
		Args:    root.ExactArgs(1),
		PreRunE: root.MustWorkspaceClient,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runQuery(cmd, f, queryTarget{preview: true, dataset: args[0]})
		},
	}
	f.register(cmd, defaultLimit, "Maximum number of rows to fetch.")

	return cmd
}

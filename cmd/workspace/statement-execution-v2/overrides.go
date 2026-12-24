package statement_execution_v2

import (
	"github.com/databricks/databricks-sdk-go/service/statementexecutionv2"
	"github.com/spf13/cobra"
)

// anyWarehouseHint names a command that runs SQL on every warehouse type,
// since the CLI has no command group for the v1 API.
const anyWarehouseHint = `

  To run SQL on a warehouse of any type, use 'databricks pipelines query',
  which uses the Statement Execution API (v1).`

func cmdOverride(cmd *cobra.Command) {
	cmd.Long += anyWarehouseHint
}

func executeStatementOverride(cmd *cobra.Command, _ *statementexecutionv2.ExecuteStatementRequest) {
	cmd.Long += anyWarehouseHint
}

func init() {
	cmdOverrides = append(cmdOverrides, cmdOverride)
	executeStatementOverrides = append(executeStatementOverrides, executeStatementOverride)
}

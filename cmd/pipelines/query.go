package pipelines

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/databrickscfg/cfgpickers"
	"github.com/databricks/cli/libs/exitcode"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/sqlexec"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/spf13/cobra"
)

func queryCommand() *cobra.Command {
	var f queryFlags
	var dataset string

	cmd := &cobra.Command{
		Use:   "query [flags] [SQL]",
		Short: "Run a SQL statement or preview a dataset",
		Long: `Run a SQL statement, or preview the columns and sample rows of a dataset, on a
SQL warehouse.

SQL is one statement. --dataset is a fully-qualified name: catalog.schema.table
(Unity Catalog) or schema.table (legacy Hive metastore); 'pipelines show TABLE'
is the same as --dataset TABLE. Text output shortens long values; --output json
shows them in full.`,
		Example: `  # Preview a dataset
  databricks pipelines query --dataset main.sales.orders

  # Run a query and print the rows as JSON
  databricks pipelines query "SELECT region, count(*) FROM main.sales.orders GROUP BY region" --output json`,
		Args: func(cmd *cobra.Command, args []string) error {
			// Changed, not the value, so that --dataset= counts as given.
			preview := cmd.Flags().Changed("dataset")
			switch {
			case len(args) > 0 && preview:
				return errors.New("pass either SQL or --dataset, not both")
			case len(args) == 0 && !preview:
				return errors.New("expected SQL or --dataset")
			case preview && dataset == "":
				return errors.New("--dataset must not be empty")
			case len(args) > 1:
				return errors.New("expected one SQL statement as a single argument; quote it")
			case len(args) == 1 && strings.TrimSpace(args[0]) == "":
				return errors.New("SQL must not be empty")
			}
			return nil
		},
		PreRunE: root.MustWorkspaceClient,
		RunE: func(cmd *cobra.Command, args []string) error {
			target := queryTarget{preview: cmd.Flags().Changed("dataset"), dataset: dataset}
			if !target.preview {
				target.statement = args[0]
			}
			if !cmd.Flags().Changed("limit") {
				f.limit = defaultQueryLimit
				if target.preview {
					f.limit = defaultLimit
				}
			}
			return runQuery(cmd, f, target)
		},
	}
	cmd.Flags().StringVar(&dataset, "dataset", "", "Dataset to preview instead of running SQL.")
	// The default depends on the mode, so the flag has none of its own.
	f.register(cmd, 0, "Maximum number of rows to fetch. Defaults to 10 for --dataset and 100 for SQL.")

	return cmd
}

const defaultLimit = 10

// defaultQueryLimit is the default --limit of pipelines query for SQL: more
// rows than a dataset preview, but still a page a terminal can show.
const defaultQueryLimit = 100

// maxQueryLimit is the largest row_limit a warehouse accepts.
const maxQueryLimit = math.MaxInt32 - 1

// queryFlags are the flags of pipelines query and pipelines show.
type queryFlags struct {
	warehouseID string
	limit       int
}

func (f *queryFlags) register(cmd *cobra.Command, limit int, limitUsage string) {
	cmd.Flags().StringVar(&f.warehouseID, "warehouse-id", "", "SQL warehouse to run the query on. Defaults to DATABRICKS_WAREHOUSE_ID or a workspace default.")
	cmd.Flags().IntVarP(&f.limit, "limit", "n", limit, limitUsage)
}

// queryTarget is what runQuery runs: a preview of a dataset, or SQL.
type queryTarget struct {
	preview   bool
	dataset   string
	statement string
}

// runQuery previews target.dataset, or runs target.statement, and renders at
// most f.limit rows.
func runQuery(cmd *cobra.Command, f queryFlags, target queryTarget) error {
	// The CLI root doesn't cancel ctx on signals, so Ctrl-C / kill would
	// otherwise leave Execute polling the warehouse until the query ends.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	w := cmdctx.WorkspaceClient(ctx)

	if f.limit <= 0 {
		return exitcode.AsUsage(errors.New("--limit must be a positive integer"))
	}
	// Warehouses reject a row_limit above 2^31-2.
	if f.limit > maxQueryLimit {
		return exitcode.AsUsage(fmt.Errorf("--limit must be at most %d", maxQueryLimit))
	}

	var quoted string
	if target.preview {
		var err error
		quoted, err = quoteTableName(target.dataset)
		if err != nil {
			return exitcode.AsUsage(err)
		}
	}

	warehouseID, err := resolveWarehouseID(ctx, w, f.warehouseID)
	if err != nil {
		return err
	}

	checkForMoreRows := root.OutputType(cmd) == flags.OutputText && !cmd.Flags().Changed("limit")
	queryLimit := f.limit
	if checkForMoreRows {
		queryLimit++
	}

	client := sqlexec.New(w.StatementExecution, warehouseID)
	var result *sqlexec.Result
	if target.preview {
		result, err = client.Execute(ctx, fmt.Sprintf("SELECT * FROM %s LIMIT %d", quoted, queryLimit))
	} else {
		// The row limit caps the result without changing the user's SQL.
		result, err = client.Execute(ctx, target.statement, func(req *sql.ExecuteStatementRequest) {
			req.RowLimit = int64(queryLimit)
		})
	}
	if err != nil {
		if ctx.Err() != nil {
			// Only waiting stops; SQL may change data, so say it may still run.
			message := "\nCanceled."
			if !target.preview {
				message = "\nStopped waiting; the statement may still be running on the warehouse."
			}
			fmt.Fprintln(cmd.ErrOrStderr(), message)
			return root.ErrAlreadyPrinted
		}
		// INLINE results are capped in bytes, and the error names a disposition
		// the command doesn't offer; fewer rows is what the user can change.
		// The service's own error is BAD_REQUEST and starts with this text; SQL
		// such as raise_error can produce the same words anywhere in a message.
		if stmtErr, ok := errors.AsType[*sqlexec.StatementError](err); ok &&
			stmtErr.Code == sql.ServiceErrorCodeBadRequest &&
			strings.HasPrefix(stmtErr.Message, "Inline byte limit exceeded") {
			return fmt.Errorf("the result is too large to return inline; lower --limit: %w", err)
		}
		return err
	}

	rows := result.Rows
	hasMoreRows := checkForMoreRows && len(rows) > f.limit
	if len(rows) > f.limit {
		rows = rows[:f.limit]
	}

	// JSON rows are objects keyed by column, so a repeated name would lose a
	// value. A dataset's columns are unique.
	if !target.preview && root.OutputType(cmd) == flags.OutputJSON {
		if name, ok := duplicateColumn(result.Columns); ok {
			return fmt.Errorf("duplicate column name %q in the result; give each column a unique alias", name)
		}
	}

	if err := render(ctx, cmd, result.Columns, rows); err != nil {
		return err
	}
	if hasMoreRows {
		hint := "Use --limit <n> to preview more rows."
		if !target.preview {
			hint = "Use --limit <n> to fetch more rows."
		}
		fmt.Fprintln(cmd.OutOrStdout(), hint)
	}
	return nil
}

// warehouse to query either --warehouse-id flag, DATABRICKS_WAREHOUSE_ID config,
// or the workspace default warehouse.
func resolveWarehouseID(ctx context.Context, w *databricks.WorkspaceClient, flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if w.Config.WarehouseID != "" {
		return w.Config.WarehouseID, nil
	}
	warehouse, err := cfgpickers.GetDefaultWarehouse(ctx, w)
	if errors.Is(err, cfgpickers.ErrNoCompatibleWarehouses) {
		return "", errors.New("no SQL warehouse available; pass --warehouse-id or set DATABRICKS_WAREHOUSE_ID")
	}
	if err != nil {
		return "", err
	}
	return warehouse.Id, nil
}

// writes the result as JSON (--output json) or a terminal-width-aware table.
func render(ctx context.Context, cmd *cobra.Command, columns []string, rows [][]string) error {
	out := cmd.OutOrStdout()
	switch root.OutputType(cmd) {
	case flags.OutputJSON:
		return renderJSON(out, columns, rows)
	case flags.OutputText:
		if len(columns) == 0 {
			return nil
		}
		return renderTable(ctx, columns, rows, detectWidth(out))
	default:
		return fmt.Errorf("unknown output type %s", root.OutputType(cmd))
	}
}

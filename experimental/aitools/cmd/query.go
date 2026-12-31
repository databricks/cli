package aitools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/experimental/aitools/lib/middlewares"
	"github.com/databricks/cli/experimental/aitools/lib/session"
	"github.com/databricks/cli/experimental/libs/sqlcli"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/sqlexec"
	"github.com/databricks/databricks-sdk-go/service/sql"
	"github.com/spf13/cobra"
)

const (
	// cancelTimeout is how long to wait for server-side cancellation.
	cancelTimeout = 10 * time.Second
)

type queryOutputMode int

const (
	queryOutputModeJSON queryOutputMode = iota
	queryOutputModeStaticTable
	queryOutputModeInteractiveTable
)

// selectQueryOutputMode picks the rendering mode for a single-query result.
// JSON is the only machine-readable option; static and interactive are
// table variants chosen by row count and TTY capabilities. Sharing only
// the threshold with sqlcli; the three-way decision is aitools-specific
// because the postgres command's renderers have a different shape.
func selectQueryOutputMode(format sqlcli.Format, stdoutInteractive, promptSupported bool, rowCount int) queryOutputMode {
	if format == sqlcli.OutputJSON {
		return queryOutputModeJSON
	}
	if !stdoutInteractive {
		return queryOutputModeJSON
	}
	// Interactive table browsing requires keyboard input from stdin.
	// If prompts are not supported, prefer static table output instead.
	if !promptSupported {
		return queryOutputModeStaticTable
	}
	if rowCount <= sqlcli.StaticTableThreshold {
		return queryOutputModeStaticTable
	}
	return queryOutputModeInteractiveTable
}

func newQueryCmd() *cobra.Command {
	var warehouseID string
	var filePaths []string
	var outputFormat string
	var concurrency int
	var paramFlags []string
	var params []sql.StatementParameterListItem

	cmd := &cobra.Command{
		Use:   "query [SQL | file.sql]...",
		Short: "Execute SQL against a Databricks warehouse",
		Long: `Execute one or more SQL statements against a Databricks SQL warehouse
and return results.

A single SQL can be provided as a positional argument, read from a file with
--file, or piped via stdin. If a positional argument ends in .sql and the
file exists, it is read as a SQL file automatically.

Pass multiple positional arguments and/or repeat --file to run several
queries in parallel against the warehouse. Multi-query output is always
JSON: an array of {sql, statement_id, state, elapsed_ms, columns, rows,
error} objects. Result order is: --file inputs first (in flag order),
then positional SQLs (in arg order). The exit code is non-zero if any
query failed.

The command auto-detects an available warehouse unless --warehouse is set
or the DATABRICKS_WAREHOUSE_ID environment variable is configured.

For a single query, output is JSON in non-interactive contexts. In
interactive terminals it renders tables, and large results open an
interactive table browser. Use --output csv to export results as CSV.

Pass named parameters with --param. Use ":name" markers in the SQL and
"--param name=value" (string) or "--param name:TYPE=value" (typed, e.g.
DATE, INT) to bind values. Positional "?" markers are not supported. In
multi-query mode, the same parameter set is applied to every statement.`,
		Example: `  databricks experimental aitools tools query "SELECT * FROM samples.nyctaxi.trips LIMIT 5"
  databricks experimental aitools tools query --warehouse abc123 "SELECT 1"
  databricks experimental aitools tools query --file report.sql
  databricks experimental aitools tools query report.sql
  databricks experimental aitools tools query --output csv "SELECT * FROM samples.nyctaxi.trips LIMIT 5"
  databricks experimental aitools tools query --output json "SELECT 1" "SELECT 2" "SELECT 3"
  databricks experimental aitools tools query --param name=alice "SELECT * FROM users WHERE name = :name"
  databricks experimental aitools tools query --param since:DATE=2026-01-01 "SELECT * FROM events WHERE ts > :since"
  echo "SELECT 1" | databricks experimental aitools tools query`,
		Args: cobra.ArbitraryArgs,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if concurrency <= 0 {
				return errInvalidBatchConcurrency
			}

			var err error
			params, err = parseParams(paramFlags)
			if err != nil {
				return err
			}

			return root.MustWorkspaceClient(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()

			// Resolve the effective format via sqlcli so the env-var
			// precedence and explicit-text-on-pipe handling stays in sync
			// across commands. We pass stdoutTTY=true to keep the original
			// aitools behavior of not auto-falling-back to JSON here; the
			// per-result render mode further down already handles the pipe
			// case via selectQueryOutputMode.
			format, err := sqlcli.ResolveFormat(ctx, outputFormat, cmd.Flag("output").Changed, true)
			if err != nil {
				return err
			}

			sqls, err := resolveSQLs(ctx, cmd, args, filePaths)
			if err != nil {
				return err
			}

			// Reject incompatible flag combinations before any API call so the
			// user sees the real error instead of an auth/warehouse failure.
			if len(sqls) > 1 && format != sqlcli.OutputJSON {
				return fmt.Errorf("multiple queries require --output json (got %q); pass --output json to receive a JSON array of per-statement results", outputFormat)
			}

			w := cmdctx.WorkspaceClient(ctx)

			wID, err := resolveWarehouseID(ctx, w, warehouseID)
			if err != nil {
				return err
			}

			if len(sqls) > 1 {
				return runBatch(ctx, cmd, w.StatementExecution, wID, sqls, params, concurrency)
			}

			client := sqlexec.New(w.StatementExecution, wID)

			stmt, err := executeAndPoll(ctx, client, sqls[0], params)
			if err != nil {
				return err
			}

			result, err := client.Results(ctx, stmt)
			if err != nil {
				return err
			}
			columns := result.Columns
			rows := result.Rows

			// CSV bypasses the normal output mode selection.
			if format == sqlcli.OutputCSV {
				if len(columns) == 0 && len(rows) == 0 {
					return nil
				}
				return renderCSV(cmd.OutOrStdout(), columns, rows)
			}

			if len(columns) == 0 && len(rows) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Query executed successfully (no results)")
				return nil
			}

			// Output format depends on stdout capabilities.
			// Interactive table browsing also requires prompt-capable stdin.
			stdoutInteractive := cmdio.SupportsColor(ctx, cmd.OutOrStdout())
			promptSupported := cmdio.IsPromptSupported(ctx)

			switch selectQueryOutputMode(format, stdoutInteractive, promptSupported, len(rows)) {
			case queryOutputModeJSON:
				return renderJSON(cmd.OutOrStdout(), columns, rows)
			case queryOutputModeStaticTable:
				return renderStaticTable(cmd.OutOrStdout(), columns, rows)
			default:
				return renderInteractiveTable(ctx, cmd.OutOrStdout(), columns, rows)
			}
		},
	}

	cmd.Flags().StringVarP(&warehouseID, "warehouse", "w", "", "SQL warehouse ID to use for execution")
	cmd.Flags().StringSliceVarP(&filePaths, "file", "f", nil, "Path to a SQL file to execute (repeatable; pair with positional SQLs to run a batch)")
	cmd.Flags().IntVar(&concurrency, "concurrency", defaultBatchConcurrency, "Maximum in-flight statements when running a batch of queries")
	cmd.Flags().StringArrayVar(&paramFlags, "param", nil, "Named parameter, repeatable. Format: name=value (STRING) or name:TYPE=value (e.g. name:DATE=2026-01-01). Empty value is sent as NULL.")
	// Local --output flag shadows the root command's persistent --output flag,
	// adding csv support for this command only.
	cmd.Flags().StringVarP(&outputFormat, "output", "o", string(sqlcli.OutputText), "Output format: text, json, or csv")
	cmd.RegisterFlagCompletionFunc("output", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		out := make([]string, len(sqlcli.AllFormats))
		for i, f := range sqlcli.AllFormats {
			out[i] = string(f)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	})

	return cmd
}

// resolveSQLs collects SQL statements from --file paths, positional args, and
// stdin via sqlcli.Collect, then runs each through cleanSQL (the warehouse
// statement API doesn't care about full-line comments, so we strip them up
// front to normalize the wire payload). Returns just the SQL strings so the rest of
// this command's flow stays unchanged; the Source labels sqlcli adds are
// dropped on the floor (this command surfaces statement_id, not source).
func resolveSQLs(ctx context.Context, cmd *cobra.Command, args, filePaths []string) ([]string, error) {
	inputs, err := sqlcli.Collect(ctx, cmd.InOrStdin(), args, filePaths, sqlcli.CollectOptions{Cleaner: cleanSQL})
	if err != nil {
		return nil, err
	}
	out := make([]string, len(inputs))
	for i, in := range inputs {
		out[i] = in.SQL
	}
	return out, nil
}

// runBatch executes multiple SQL statements in parallel and renders the result
// as a JSON array. Returns root.ErrAlreadyPrinted (so the exit code is non-zero
// without an extra error message) when any statement failed; the failure detail
// is already encoded in the printed JSON. The caller is responsible for
// rejecting incompatible output formats before invoking this.
//
// params, if non-nil, are applied to every statement in the batch.
func runBatch(ctx context.Context, cmd *cobra.Command, api sql.StatementExecutionInterface, warehouseID string, sqls []string, params []sql.StatementParameterListItem, concurrency int) error {
	results := executeBatch(ctx, api, warehouseID, sqls, params, concurrency)
	if err := renderBatchJSON(cmd.OutOrStdout(), results); err != nil {
		return err
	}

	for _, r := range results {
		if r.Error != nil {
			return root.ErrAlreadyPrinted
		}
	}
	return nil
}

// resolveWarehouseID returns the warehouse ID to use for query execution.
// Priority: explicit flag > middleware auto-detection (env var > server default > first running).
func resolveWarehouseID(ctx context.Context, w any, flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}

	sess := session.NewSession()
	sess.Set(middlewares.DatabricksClientKey, w)
	ctx = session.WithSession(ctx, sess)

	return middlewares.GetWarehouseID(ctx, true)
}

// executeAndPoll submits a SQL statement asynchronously and polls until completion.
// It shows a spinner in interactive mode and supports Ctrl+C cancellation.
func executeAndPoll(ctx context.Context, client *sqlexec.Client, statement string, params []sql.StatementParameterListItem) (*sqlexec.Statement, error) {
	// Submit asynchronously to get the statement ID immediately for cancellation.
	stmt, err := client.Submit(ctx, statement, sqlexec.WithParameters(params))
	if err != nil {
		return nil, err
	}

	statementID := stmt.ID

	// Set up Ctrl+C: signal cancels the poll context, cleanup is unified below.
	pollCtx, pollCancel := context.WithCancel(ctx)
	defer pollCancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	go func() {
		select {
		case <-sigCh:
			log.Infof(ctx, "Received interrupt, canceling query %s", statementID)
			pollCancel()
		case <-pollCtx.Done():
		}
	}()

	// cancelStatement performs best-effort server-side cancellation.
	// Called on any poll exit due to context cancellation (signal or parent).
	cancelStatement := func() {
		// Detach from any cancellation on the inbound ctx (the caller might
		// have canceled the parent before invoking this path): WithoutCancel
		// preserves values but drops cancellation so the cancel RPC actually
		// reaches the warehouse.
		cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelTimeout)
		defer cancel()
		if err := client.Cancel(cancelCtx, statementID); err != nil {
			log.Warnf(ctx, "Failed to cancel statement %s: %v", statementID, err)
		}
	}

	// Spinner for interactive feedback, updated every second via ticker.
	sp := cmdio.NewSpinner(pollCtx)
	defer sp.Close()
	start := time.Now()
	sp.Update("Executing query...")

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	go func() {
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				elapsed := time.Since(start).Truncate(time.Second)
				sp.Update(fmt.Sprintf("Executing query... (%s elapsed)", elapsed))
			}
		}
	}()

	stmt, err = client.Poll(pollCtx, stmt)
	if err != nil {
		if pollCtx.Err() != nil {
			cancelStatement()
			cmdio.LogString(ctx, "Query canceled.")
			return nil, root.ErrAlreadyPrinted
		}
		return nil, err
	}

	sp.Close()
	if err := presentQueryError(stmt.Err()); err != nil {
		return nil, err
	}
	return stmt, nil
}

// presentQueryError converts the engine's structured statement error into the
// CLI-facing message for the query and discover-schema commands. It returns nil
// for a nil error or any error that is not a *sqlexec.StatementError (the engine
// only produces the latter on terminal non-success states).
func presentQueryError(err error) error {
	if err == nil {
		return nil
	}
	se, ok := errors.AsType[*sqlexec.StatementError](err)
	if !ok {
		return err
	}

	switch se.State {
	case sql.StatementStateFailed:
		msg := "query failed"
		// The engine populates Code only when the backend returned a
		// ServiceError; otherwise Message is a synthesized state string we
		// don't surface here, matching the original "query failed" fallback.
		if se.Code != "" {
			msg = fmt.Sprintf("query failed: %s %s", se.Code, se.Message)
			if strings.Contains(se.Message, "UNRESOLVED_MAP_KEY") {
				msg += "\n\nHint: your shell may have stripped quotes from the SQL string. " +
					"Use single quotes for map keys (e.g. info['key']) or pass the query via --file."
			}
		}
		return errors.New(msg)
	case sql.StatementStateCanceled:
		return errors.New("query was canceled")
	case sql.StatementStateClosed:
		return errors.New("query was closed before results could be fetched")
	default:
		return err
	}
}

// cleanSQL removes surrounding quotes, empty lines, and full-line "--"
// comments (with the lines a trailing backslash continues them onto), and
// trims each line. Text inside a quoted literal, a quoted identifier or a
// $tag$ body is kept as written, line endings included, even where it spans
// lines that look empty, indented or commented
// (https://github.com/databricks/cli/issues/9318). Outside them, CRLF becomes
// LF unless that would continue a "--" comment.
func cleanSQL(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`)) ||
		(strings.HasPrefix(s, `'`) && strings.HasSuffix(s, `'`))) {
		s = s[1 : len(s)-1]
	}

	var scanner sqlQuoteScanner
	var out strings.Builder
	wrote := false
	pendingSep := ""
	// droppingComment: the "--" comment that the current line continues began
	// on a dropped line, so its continuation lines are dropped too.
	droppingComment := false
	for rest := s; rest != ""; {
		line, sep := splitSQLLine(rest)
		rest = rest[len(line)+len(sep):]

		startsQuoted := scanner.quote != 0
		startsInComment := scanner.commentDepth > 0
		startsInLineComment := scanner.lineComment
		scanner.scanLine(line)
		endsQuoted := scanner.quote != 0
		endsInLineComment := scanner.lineComment
		// Databricks SQL continues a "--" comment onto the next line when a
		// backslash directly precedes an LF; CRLF or CR ends it.
		endsWithBackslash := endsInLineComment && strings.HasSuffix(line, `\`)
		scanner.lineComment = endsWithBackslash && sep == "\n"

		if !startsQuoted {
			line = strings.TrimLeftFunc(line, unicode.IsSpace)
		}
		if !endsQuoted {
			trimmed := strings.TrimRightFunc(line, unicode.IsSpace)
			// Trimming "-- x \ " would make the comment swallow the next line.
			if !endsInLineComment || !strings.HasSuffix(trimmed, `\`) {
				line = trimmed
			}
		}

		// Inside a block comment, a "--" line can hold the closing */.
		drop := !startsQuoted && (line == "" || (!startsInComment && strings.HasPrefix(line, "--")))
		if startsInLineComment {
			drop = droppingComment
		}
		droppingComment = drop && scanner.lineComment
		if drop {
			continue
		}

		if wrote {
			out.WriteString(pendingSep)
		}
		out.WriteString(line)
		wrote = true
		pendingSep = sep
		// An LF after "-- x \" would continue the comment that CRLF ends.
		if sep == "\r\n" && !endsQuoted && !endsWithBackslash {
			pendingSep = "\n"
		}
	}

	return out.String()
}

// splitSQLLine returns the first line of s and the line ending after it: LF,
// CRLF, a bare CR (which also ends a "--" comment), or "" at the end of s.
func splitSQLLine(s string) (line, sep string) {
	i := strings.IndexAny(s, "\r\n")
	if i < 0 {
		return s, ""
	}
	if strings.HasPrefix(s[i:], "\r\n") {
		return s[:i], "\r\n"
	}
	return s[:i], s[i : i+1]
}

// sqlQuoteScanner tracks, line by line, whether Databricks SQL text is inside a
// quoted string, a quoted identifier, a $tag$ body or a comment, so cleanSQL
// knows which lines it may trim or drop. Comments are tracked so that quotes
// in them don't count, "--" lines in a block comment are kept, and a "--"
// comment continued onto the next line is dropped or kept as a whole.
// Double-quoted text is scanned as a string with backslash escapes, also where
// ANSI mode makes it an identifier.
type sqlQuoteScanner struct {
	// quote is the open quote character (', ", ` or $ for a $tag$ body), or 0
	// outside quotes.
	quote byte
	// dollarCloser closes the open $tag$ body ("$$" for $$).
	dollarCloser string
	// raw is set inside a raw string literal (r'...'), where a backslash
	// doesn't escape the quote.
	raw bool
	// commentDepth counts open /* */ comments; Databricks SQL nests them.
	commentDepth int
	// lineComment is set when the scanned text ends inside a "--" comment;
	// cleanSQL clears it at a line end that doesn't continue the comment.
	lineComment bool
}

func (sc *sqlQuoteScanner) scanLine(line string) {
	if sc.lineComment {
		return
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		var next byte
		if i+1 < len(line) {
			next = line[i+1]
		}
		switch {
		case sc.quote == '$':
			if c == '$' && strings.HasPrefix(line[i:], sc.dollarCloser) {
				sc.quote = 0
				i += len(sc.dollarCloser) - 1
			}
		case sc.quote != 0:
			if c == '\\' && sc.quote != '`' && !sc.raw {
				i++
			} else if c == sc.quote {
				sc.quote = 0
			}
		case sc.commentDepth > 0:
			if c == '*' && next == '/' {
				sc.commentDepth--
				i++
			} else if c == '/' && next == '*' {
				sc.commentDepth++
				i++
			}
		case c == '-' && next == '-':
			sc.lineComment = true
			return
		case c == '/' && next == '*':
			sc.commentDepth++
			i++
		case c == '$':
			if tag, after := sqlcli.ReadDollarTag(line, i, len(line)); after > i {
				sc.quote = '$'
				sc.dollarCloser = "$" + tag + "$"
				i = after - 1
			}
		case c == '\'' || c == '"' || c == '`':
			sc.quote = c
			sc.raw = isRawStringPrefix(line[:i])
		}
	}
}

// isRawStringPrefix reports whether the text before a quote ends with the r or
// R of a raw string literal, and not with a word such as OR.
func isRawStringPrefix(before string) bool {
	n := len(before)
	if n == 0 || (before[n-1] != 'r' && before[n-1] != 'R') {
		return false
	}
	if n == 1 {
		return true
	}
	p := before[n-2]
	return p != '_' && !unicode.IsLetter(rune(p)) && !unicode.IsDigit(rune(p))
}

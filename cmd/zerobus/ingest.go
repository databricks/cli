package zerobus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/bundle/env"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/auth/storage"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/diag"
	libenv "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	"github.com/databricks/cli/libs/process"
	zb "github.com/databricks/cli/libs/zerobus"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/databricks/databricks-sdk-go/useragent"
	"github.com/spf13/cobra"
)

const endpointDocsURL = "https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/README.md#1-connection-urls-and-workspace-id"

// m2mAuthType is the SDK's auth_type of an OAuth M2M profile.
const m2mAuthType = "oauth-m2m"

const m2mDocsURL = "https://docs.databricks.com/aws/en/dev-tools/cli/authentication#oauth-machine-to-machine-m2m-authentication"

type ingestResult struct {
	Table           string        `json:"table"`
	Records         int           `json:"records"`
	Bytes           int           `json:"bytes"`
	Batches         int           `json:"batches"`
	IngestMs        int64         `json:"ingest_ms"`
	MaybeDuplicated []ingestRange `json:"maybe_duplicated,omitempty"`
}

const ingestTemplate = `Ingested {{.Records}} record{{if ne .Records 1}}s{{end}} ({{.Bytes}} bytes) into {{.Table}} in {{.Batches}} batch{{if ne .Batches 1}}es{{end}} in {{.IngestMs}} ms.
`

// ingestJSONError is the JSON object that --output json prints to stdout for a
// failure raised inside the command.
type ingestJSONError struct {
	ExitCode int                `json:"exit_code"`
	Message  string             `json:"message"`
	Records  *ingestJSONRecords `json:"records,omitempty"`
	Batches  []ingestJSONBatch  `json:"batches,omitempty"`
}

// ingestJSONBatch describes one failed batch of a write, for one batch or many.
type ingestJSONBatch struct {
	Batch    int         `json:"batch"`
	Records  ingestRange `json:"records"`
	ExitCode int         `json:"exit_code"`
	Outcome  string      `json:"outcome"`
	Message  string      `json:"message"`
}

type ingestJSONErrorEnvelope struct {
	Error ingestJSONError `json:"error"`
}

// ingestJSONRecords describes the input records of a failed write, for one
// batch or many. Each field is a list of 1-based, inclusive record ranges, and
// a field is omitted when it is empty. Adjacent written, failed or not_sent
// ranges are merged; maybe_duplicated has one range per retried batch.
type ingestJSONRecords struct {
	Written         []ingestRange `json:"written,omitempty"`
	Failed          []ingestRange `json:"failed,omitempty"`
	NotSent         []ingestRange `json:"not_sent,omitempty"`
	MaybeDuplicated []ingestRange `json:"maybe_duplicated,omitempty"`
}

// ingestRange is a 1-based, inclusive record range, rendered as [first, last].
type ingestRange struct {
	First int
	Last  int
}

func (r ingestRange) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]int{r.First, r.Last})
}

// appendRange adds r to ranges, or extends the last range when r follows it.
func appendRange(ranges []ingestRange, r ingestRange) []ingestRange {
	if n := len(ranges); n > 0 && ranges[n-1].Last+1 == r.First {
		ranges[n-1].Last = r.Last
		return ranges
	}
	return append(ranges, r)
}

// recordsFromProgress reads the ranges from the progress of a single-batch write.
func recordsFromProgress(p zb.WriteProgress) *ingestJSONRecords {
	out := &ingestJSONRecords{}
	if p.Written > 0 {
		out.Written = []ingestRange{{First: 1, Last: p.Written}}
	}
	if p.Failed > 0 {
		out.Failed = []ingestRange{{First: p.Written + 1, Last: p.Written + p.Failed}}
	}
	if end := p.Written + p.Failed; end < p.Total {
		out.NotSent = []ingestRange{{First: end + 1, Last: p.Total}}
	}
	out.MaybeDuplicated = ingestRanges(p.MaybeDuplicated)
	return out
}

// batchesFromError lists the failed batches and the record ranges of a
// multi-batch write. The written ranges are the records between the failed
// batches and the batches not sent.
func batchesFromError(e *zb.BatchesError) ([]ingestJSONBatch, *ingestJSONRecords) {
	records := &ingestJSONRecords{MaybeDuplicated: ingestRanges(e.MaybeDuplicated)}
	batches := make([]ingestJSONBatch, 0, len(e.Failures))
	next := 1
	for _, failure := range e.Failures {
		if failure.First > next {
			records.Written = appendRange(records.Written, ingestRange{First: next, Last: failure.First - 1})
		}
		records.Failed = appendRange(records.Failed, ingestRange{First: failure.First, Last: failure.Last})
		next = failure.Last + 1
		batches = append(batches, ingestJSONBatch{
			Batch: failure.Batch, Records: ingestRange{First: failure.First, Last: failure.Last},
			ExitCode: failure.Code, Outcome: string(failure.Outcome), Message: failure.Message,
		})
	}
	if e.NotSent > 0 {
		if e.NotSentFirst > next {
			records.Written = appendRange(records.Written, ingestRange{First: next, Last: e.NotSentFirst - 1})
		}
		records.NotSent = []ingestRange{{First: e.NotSentFirst, Last: e.NotSentLast}}
		next = e.NotSentLast + 1
	}
	if next <= e.TotalRecords {
		records.Written = appendRange(records.Written, ingestRange{First: next, Last: e.TotalRecords})
	}
	return batches, records
}

func ingestRanges(ranges []zb.DuplicateRange) []ingestRange {
	if len(ranges) == 0 {
		return nil
	}
	out := make([]ingestRange, 0, len(ranges))
	for _, r := range ranges {
		out = append(out, ingestRange{First: r.First, Last: r.Last})
	}
	return out
}

func warnMaybeDuplicated(ctx context.Context, ranges []zb.DuplicateRange) {
	if len(ranges) == 0 {
		return
	}
	labels := make([]string, 0, len(ranges))
	for _, r := range ranges {
		label := fmt.Sprintf("records %d-%d (batch %d)", r.First, r.Last, r.Batch)
		if r.First == r.Last {
			label = fmt.Sprintf("record %d (batch %d)", r.First, r.Batch)
		}
		labels = append(labels, label)
	}
	batch := "the batch was"
	if len(ranges) > 1 {
		batch = "each batch was"
	}
	logdiag.LogDiag(ctx, diag.Warningf("%s may be in the table more than once: %s retried after an attempt that may have written it. Check the table for duplicates.", strings.Join(labels, ", "), batch)[0])
}

// ingestUnary is a variable so tests can replace the write to Zerobus.
var ingestUnary = zb.IngestUnary

var ingestSpec = root.CommandSpec{
	Use:   "ingest TABLE",
	Short: "Load JSON records into a Unity Catalog table, with no SQL warehouse",
	Build: buildCommand,
}

// inputFlagValue is a string flag that remembers a second value. StringVar
// keeps only the last value, so a repeated --path would drop a file with no
// message. Set records the repeat and PreRunE refuses it with exit 15; an
// error from Set would be a cobra flag error with exit 1.
type inputFlagValue struct {
	value    string
	set      bool
	repeated bool
}

func (f *inputFlagValue) Set(value string) error {
	if f.set {
		f.repeated = true
		return nil
	}
	f.value = value
	f.set = true
	return nil
}

func (f *inputFlagValue) String() string {
	return f.value
}

func (f *inputFlagValue) Type() string {
	return "string"
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	var path, records, format inputFlagValue
	cmd.Long = `Load JSON records into a Unity Catalog table with Zerobus, with no SQL
warehouse, cluster or Volume. TABLE is the full name of the table, catalog.schema.table.

Records are read from --records, --path, or stdin, as a JSON array or as JSON
Lines (one object per line). --path takes one file; folders are not supported
yet. With --path, the format is inferred from the .json, .jsonl, or .ndjson
extension, unless --format is set to json. Inline records and stdin use json.
Each record must be a JSON object; records are sent unchanged and the server
validates them against the table schema.

Records are sent with the Zerobus SDK unary client, packed into batches of up
to about 10 MB, one after another. Each batch lands completely or not at all,
so input up to 10 MB is all-or-nothing. A batch retried after a timeout or lost
connection can be written more than once. A retry prints a line like "batch 2
of 3: attempt 2 of 5" to stderr. Five attempts is the limit, and a second auth
rejection stops retries. If an earlier attempt may have written the batch, the
command warns and reports maybe_duplicated for the retried batch. If a batch
fails with code 15 or 17, the command tries the next batch. It stops after any
other failure. For multi-batch input, it prints one error line per failed batch,
then a summary. A rejected batch was not written. A failed batch may or may not
have been written; the error says which. Records are numbered from 1 in input
order; this is not the line number.

This command supports only OAuth machine-to-machine (M2M) profiles for now:
a profile in ~/.databrickscfg with the client ID and secret of a service
principal. User logins (databricks auth login) are not supported yet.
A client ID or secret from DATABRICKS_CLIENT_ID or DATABRICKS_CLIENT_SECRET
stops the command (exit 11). With --profile, the profile's own client ID and
secret win over these variables.
DATABRICKS_HOST behaves as in other commands.
The service principal needs USE CATALOG, USE SCHEMA, SELECT and MODIFY on the table.

  [SERVICE_PRINCIPAL]
  host             = https://<workspace-url>
  client_id        = <client-id>
  client_secret    = <client-secret>
  zerobus_endpoint = https://<workspace-id>.zerobus.<region>.<cloud domain>

  databricks zerobus ingest main.default.events --path events.jsonl --profile SERVICE_PRINCIPAL

The table-scoped token is cached with the CLI's login tokens, in the OS keyring
or ~/.databricks/token-cache.json, according to the token storage setting. The
default can fall back to the file if the keyring is unavailable. The token is
reused for the same workspace, service principal and table even after a secret
change, until it is about to expire (typically up to about 1 hour). To remove it,
delete its zerobus|v1| entry by hand from the databricks-cli keyring or the file.

The Zerobus endpoint comes from the required profile key zerobus_endpoint.
Find the workspace ID and region at:
  ` + endpointDocsURL + `

Exit codes:

  0   all records written
  1   unexpected error, a flag or argument error, or a failure that has no
      code below
  10  configuration error: the profile has no zerobus_endpoint, or it is not
      valid (not https, not a host that starts with a numeric workspace ID,
      or for another workspace than the profile's workspace_id); the config
      file or the profile can't be loaded, or the profile is an account
      profile, has no valid host, or (with DATABRICKS_HOST unset) no host;
      the workspace host is not found or its TLS certificate is not valid;
      --target or --environment is set; the command runs in a bundle
      directory without --profile; or the token storage setting
      (DATABRICKS_AUTH_STORAGE, or auth_storage in [__settings__]) is invalid
  11  the profile is not an OAuth M2M (service principal) profile, sets
      another auth_type, or a credential comes from an environment variable
  12  the service principal's client ID or secret was rejected; the command
      stops and does not send later batches
  13  the token request was denied (no grant on the table, or no such table),
      or Zerobus denied the service principal access to the table; the command
      stops and does not send later batches
  14  Zerobus reports that the table does not exist (rare: after a token was
      issued); the command stops and does not send later batches
  15  invalid input found before sending (parse error, unknown extension or
      --format, size or UTF-8 pre-check) stops the command with no records
      written; a batch rejected by the server for its records was not written,
      and the command tries later batches
  16  at least one batch was written and at least one failed or was not sent, or
      no batch was written and failed batches had different exit codes
  17  the service or token endpoint stayed unavailable, throttled or unreachable
      after retries; the command tries later batches, and the error reports the
      failed batch's outcome

  130 stopped by Ctrl-C, SIGTERM or the terminal closing (SIGHUP); earlier
      batches stay written, the batch in flight may or may not have been
      written, and later batches were not sent. After the report, the command
      ends by the signal, so a shell shows 128 plus the signal number
      (130 for Ctrl-C; always 130 on Windows)

Exit code 12 means no batch was confirmed written. A stop signal stays 130 in
the error's exit code, even after a written batch. Run the command with --debug
to see the underlying error.

With --output json, errors that the command reports go to stdout as a JSON
object. For a failed write, of one batch or many, error.batches lists each
failed batch with its record range, exit code, outcome and message. The
outcome is not_sent, rejected or unknown. error.records lists the 1-based
inclusive record ranges written, failed and not_sent. Adjacent ranges merge,
and an empty list is omitted. Unknown flags are printed as text, and warnings,
retry and batch error lines go to stderr.
maybe_duplicated lists record ranges that may have been written more than once.
It appears in records on errors and at the top level on success, and is omitted
when empty:

  {"table": "main.default.events", "records": 2500, "bytes": 212345,
   "batches": 3, "ingest_ms": 9120, "maybe_duplicated": [[1001, 2000]]}

Examples:

  databricks zerobus ingest main.default.events --records '{"id": 1, "name": "alice"}' -p SERVICE_PRINCIPAL
  databricks zerobus ingest main.default.events --path events.jsonl -p SERVICE_PRINCIPAL
  cat events.jsonl | databricks zerobus ingest main.default.events -p SERVICE_PRINCIPAL`
	// The arguments and the input flags are checked in PreRunE, not by cobra,
	// so they come before the profile check and follow --output json.
	cmd.Args = cobra.ArbitraryArgs
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if err := checkArgs(cmd, args); err != nil {
			return reportError(cmd, err)
		}
		if path.repeated {
			return reportError(cmd, zb.WithExit(zb.ExitInvalidInput, errors.New("--path is given more than once. Pass one file with --path, or join the records into one file")))
		}
		if records.repeated {
			return reportError(cmd, zb.WithExit(zb.ExitInvalidInput, errors.New("--records is given more than once. Pass all records in one --records value")))
		}
		if format.repeated {
			return reportError(cmd, zb.WithExit(zb.ExitInvalidInput, errors.New("--format is given more than once. Pass --format once")))
		}
		if path.value == "-" {
			return reportError(cmd, zb.WithExit(zb.ExitInvalidInput, errors.New("--path takes a file path. To read records from stdin, omit --path")))
		}
		return reportError(cmd, resolveClient(cmd))
	}
	cmd.Flags().Var(&path, "path", "Read records from this file")
	cmd.Flags().Var(&records, "records", "Records as an inline JSON object, array, or JSON Lines")
	cmd.Flags().Var(&format, "format", "Input format (json)")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return reportError(cmd, run(cmd, args, path.value, records.value, format.value))
	}
}

// checkArgs checks the table argument and the input flags.
func checkArgs(cmd *cobra.Command, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("expected one argument, the table name catalog.schema.table, but got %d. Run %s --help for usage", len(args), cmd.CommandPath())
	}
	if cmd.Flags().Changed("path") && cmd.Flags().Changed("records") {
		return errors.New("--path and --records can't be used together. Pass the records with only one of them")
	}
	return nil
}

// resolveClient loads the profile without authenticating it, as cmd/api/api.go does.
// root.MustWorkspaceClient authenticates first, so a user login or a wrong service
// principal secret would fail there with a generic error, before run can choose the
// exit code. The Zerobus token is minted in run, where a rejected secret gets exit 12.
func resolveClient(cmd *cobra.Command) error {
	ctx := logdiag.InitContext(cmd.Context())
	cmd.SetContext(ctx)

	cfg := &config.Config{}
	profileFlag := cmd.Flag("profile")
	hasProfileFlag := profileFlag != nil && profileFlag.Value.String() != ""
	if hasProfileFlag {
		cfg.Profile = profileFlag.Value.String()
		// As in root: an explicit profile wins over auth variables in the environment.
		cfg.Loaders = databrickscfg.ProfileAuthLoaders
	} else {
		auth.NormalizeDatabricksConfigFromEnv(ctx, cfg)
	}
	root.ResolveDefaultProfile(ctx, cfg)

	for _, name := range []string{"target", "environment"} {
		if flag := cmd.Flag(name); flag != nil && flag.Changed {
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("--%s is not supported: databricks zerobus ingest doesn't use bundle targets. Remove the flag", name))
		}
	}
	// Other commands in a bundle directory use the bundle's workspace; refuse so
	// ingest doesn't silently use another one. The bundle is not loaded, so its
	// content doesn't matter.
	if !hasProfileFlag {
		bundleRoot, diags := bundle.TryGetRoot(ctx)
		// An invalid DATABRICKS_BUNDLE_ROOT is a configuration error. Name the
		// variable, so the user doesn't read it as a bundle in the directory.
		if diags.HasError() {
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("%s. Fix %s to point to a bundle directory, or unset it", diags[0].Summary, env.RootVariable))
		}
		if bundleRoot != "" {
			return zb.WithExit(zb.ExitConfig, errors.New("databricks zerobus ingest doesn't use a bundle's workspace. Pass the profile with --profile, even if DATABRICKS_CONFIG_PROFILE is set, or run it outside the bundle directory"))
		}
	}

	if rt := httptransport.FromContext(ctx); rt != nil {
		cfg.HTTPTransport = rt
	}
	libenv.ApplyIsolated(ctx, cfg)
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	if err != nil {
		configFile, pathErr := configFilePath(ctx)
		if pathErr != nil {
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("%w. %w", err, pathErr))
		}
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("%w. Check the profile with `databricks auth profiles`, fix it in %s, or unset conflicting DATABRICKS_* variables", err, configFile))
	}
	// The SDK skips a config file that doesn't exist, even for a named profile,
	// which would then look like a profile with no credentials.
	if cfg.Profile != "" {
		if _, err := loadConfigFile(ctx, cfg.Profile); err != nil {
			return err
		}
	}
	ctx = cmdctx.SetConfigUsed(cmdctx.SetWorkspaceClient(ctx, w), cfg)
	cmd.SetContext(ctx)
	return nil
}

// reportError gives err the exit code that the zerobus package chose, so the
// process exits with it. With --output json, an error raised inside the command
// is printed to stdout as a JSON object with the exit code, and root prints no
// text; bundle diagnostics (already printed) and the flag and argument errors
// that cobra raises before this point stay text.
func reportError(cmd *cobra.Command, err error) error {
	if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
		return err
	}
	exitErr, hasExit := errors.AsType[*zb.ExitError](err)
	if root.OutputType(cmd) != flags.OutputJSON {
		if !hasExit {
			return err
		}
		return &root.ExitStatusError{Status: exitErr.Code, Err: err}
	}
	exit := 1
	if hasExit {
		exit = exitErr.Code
	}
	object := ingestJSONError{ExitCode: exit, Message: err.Error()}
	if w, ok := errors.AsType[*zb.WriteError](err); ok {
		object.Records = recordsFromProgress(w.Progress)
		if w.Progress.Failed > 0 {
			object.Batches = []ingestJSONBatch{{
				Batch: 1, Records: object.Records.Failed[0],
				ExitCode: exit, Outcome: string(w.Progress.Outcome), Message: object.Message,
			}}
		}
	} else if e, ok := errors.AsType[*zb.BatchesError](err); ok {
		object.Batches, object.Records = batchesFromError(e)
	}
	if rerr := cmdio.Render(cmd.Context(), ingestJSONErrorEnvelope{Error: object}); rerr != nil {
		return &root.ExitStatusError{Status: exit, Err: errors.Join(err, rerr)}
	}
	return errors.Join(root.ErrAlreadyPrinted, &root.ExitStatusError{Status: exit, Err: err})
}

func run(cmd *cobra.Command, args []string, path, records, format string) error {
	ctx := cmd.Context()
	w := cmdctx.WorkspaceClient(ctx)
	table := args[0]
	if err := zb.ValidateTable(table); err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
	}

	creds, credentialsSource, err := profileCredentials(ctx, w)
	if err != nil {
		return err
	}
	// The SDK adds the auth segment per request from the client config, but the
	// token request and the Zerobus SDK read the user agent from ctx.
	ctx = useragent.InContext(ctx, useragent.AuthKey, m2mAuthType)

	endpoint, err := profileValue(ctx, w.Config, "zerobus_endpoint")
	if err != nil {
		return err
	}
	workspaceID, err := checkEndpoint(endpoint, w.Config.Profile, w.Config.WorkspaceID)
	if err != nil {
		return zb.WithExit(zb.ExitConfig, err)
	}

	if err := rejectFolder(path); err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
	}
	if err := validateInputFormat(path, format, cmd.Flags().Changed("format")); err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
	}
	// ResolveStorageMode rejects an invalid setting (exit 10) before stdin is
	// read. A ResolveStore failure below is a cache failure, so the command continues.
	if _, err := storage.ResolveStorageMode(ctx, ""); err != nil {
		return zb.WithExit(zb.ExitConfig, err)
	}

	in, err := openInput(cmd, path, records)
	if err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
	}
	defer in.Close()
	rows, err := zb.ReadRecords(in)
	if err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
	}
	if len(rows) == 0 {
		return zb.WithExit(zb.ExitInvalidInput, errors.New("no records to ingest: the input is empty or an empty JSON array. Pass at least one record"))
	}

	store, mode, err := storage.ResolveStore(ctx, "")
	var cacheError func(context.Context, error)
	if err != nil {
		// The read resolver can fail to open only the file cache, including when
		// the default keyring falls back to the file.
		log.Debugf(ctx, "zerobus token cache: open: %v", err)
		if !cacheFileMissing(ctx) {
			(&cacheWarning{mode: storage.StorageModePlaintext}).report(ctx, err)
		}
	} else {
		cacheError = (&cacheWarning{mode: mode}).report
	}
	start := time.Now()
	tokens := &zb.TokenSource{Host: w.Config.Host, WorkspaceID: workspaceID, Table: table, Creds: creds, Source: credentialsSource, HTTPClient: tokenHTTPClient(w.Config), Store: store, CacheError: cacheError}
	ingestCtx, caught := catchStop(ctx)
	batches, maybeDuplicated, err := ingestUnary(ingestCtx, endpoint, w.Config.Host, tokens, rows, w.Config.InsecureSkipVerify, func(line string) {
		cmdio.LogString(ctx, line)
	}, func(message string) {
		logdiag.LogDiag(ctx, diag.Errorf("%s", message)[0])
	})
	// Root ends the CLI by the signal after the report.
	root.SetCaughtSignal(ctx, caught())
	if err != nil {
		if writeErr, ok := errors.AsType[*zb.WriteError](err); ok {
			warnMaybeDuplicated(ctx, writeErr.Progress.MaybeDuplicated)
		} else if batchErr, ok := errors.AsType[*zb.BatchesError](err); ok {
			warnMaybeDuplicated(ctx, batchErr.MaybeDuplicated)
		}
		return err
	}
	warnMaybeDuplicated(ctx, maybeDuplicated)

	// The records are already written, so say so: a user who reads only "failed"
	// would re-run the command and duplicate them. Exit 1 is kept, since the
	// failure is not an input or server error.
	err = cmdio.RenderWithTemplate(ctx, ingestResult{
		Table:           table,
		Records:         len(rows),
		Bytes:           zb.JSONArrayLen(rows),
		Batches:         batches,
		IngestMs:        time.Since(start).Milliseconds(),
		MaybeDuplicated: ingestRanges(maybeDuplicated),
	}, "", ingestTemplate)
	if err != nil {
		return fmt.Errorf("the records were written to %s, but printing the result failed: %w", table, err)
	}
	return nil
}

// catchStop returns a context that the first stop signal cancels: Ctrl-C,
// SIGTERM (a canceled CI job, `timeout`) or the terminal closing. The write
// then stops, so the command can still report which records were written. A
// second signal ends the process at once. caught stops catching and returns the
// signal that was caught, or nil.
func catchStop(parent context.Context) (ctx context.Context, caught func() os.Signal) {
	ctx, cancel := context.WithCancel(parent)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, process.InterruptSignals()...)
	got := make(chan os.Signal, 1)
	go func() {
		select {
		case sig := <-sigCh:
			signal.Stop(sigCh)
			got <- sig
			cancel()
		case <-ctx.Done():
			got <- nil
		}
	}()
	return ctx, func() os.Signal {
		cancel()
		signal.Stop(sigCh)
		if sig := <-got; sig != nil {
			return sig
		}
		// One that arrived as the write ended, before signal.Stop.
		select {
		case sig := <-sigCh:
			return sig
		default:
			return nil
		}
	}
}

// profileCredentials returns the service principal of the current OAuth M2M
// profile, and where it came from. It refuses an account-level profile or a
// profile with no host (exit 10), credentials set in environment variables (exit
// 11), and any other kind of profile, such as a user login from
// `databricks auth login` (exit 11): Zerobus needs a token scoped to the table,
// and only the client-credentials grant can issue one today.
func profileCredentials(ctx context.Context, w *databricks.WorkspaceClient) (zb.Credentials, string, error) {
	cfg := w.Config
	// An account console host serves no workspace, whatever workspace_id says.
	// Root's error path adds a note that names the host.
	if auth.IsClassicAccountHost(cfg.CanonicalHostName()) {
		name := "the current configuration"
		if cfg.Profile != "" {
			name = "profile " + cfg.Profile
		}
		return zb.Credentials{}, "", zb.WithExit(zb.ExitConfig, fmt.Errorf(
			"%s is for the account console, not a workspace. Pass --profile with a workspace profile", name))
	}
	// Same test as root's account-only check: an account profile has no workspace ID.
	if cfg.Profile != "" && cfg.AccountID != "" && (cfg.WorkspaceID == "" || cfg.WorkspaceID == profile.WorkspaceIDNone) {
		return zb.Credentials{}, "", zb.WithExit(zb.ExitConfig, fmt.Errorf(
			"profile %s has no workspace_id set (account-only); this command requires a workspace. "+
				"Edit the profile to set workspace_id to a real ID, or pass --profile with a workspace-scoped profile", cfg.Profile))
	}
	// The CLI-only sentinel must survive client initialization and the account check.
	if cfg.WorkspaceID == profile.WorkspaceIDNone {
		cfg.WorkspaceID = ""
	}
	if cfg.ClientID != "" && cfg.ClientSecret != "" {
		// Credentials from the environment are refused: the command reads the
		// service principal from the profile, so a stray variable can't pick it.
		// With --profile, root loads the profile's credentials first
		// (databrickscfg.ProfileAuthLoaders): the variables only fill a value the
		// profile lacks, and that value is refused too.
		details := cfg.GetAuthDetails().Configuration
		var fromEnv []string
		for _, name := range []string{"client_id", "client_secret"} {
			if attr, ok := details[name]; ok && attr.Source.Type == config.SourceEnv {
				fromEnv = append(fromEnv, attr.Source.Name)
			}
		}
		if len(fromEnv) > 0 {
			pronoun := "it"
			if len(fromEnv) > 1 {
				pronoun = "them"
			}
			return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
				"databricks zerobus ingest reads the service principal from a profile, but the environment sets %s. "+
					"Unset %s, and pass a profile that has client_id and client_secret with --profile", strings.Join(fromEnv, " and "), pronoun))
		}
		// The token is requested with the client ID and secret whatever auth_type
		// says, so another auth type is refused, not ignored.
		if cfg.AuthType != "" && cfg.AuthType != m2mAuthType {
			if name := authTypeEnvVar(cfg); name != "" {
				return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
					"the environment sets %s = %s, but databricks zerobus ingest authenticates with the client ID and secret (OAuth M2M). Unset %s, or set it to %s", name, cfg.AuthType, name, m2mAuthType))
			}
			return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
				"profile %s sets auth_type = %s, but databricks zerobus ingest authenticates with the client ID and secret (OAuth M2M). Remove auth_type from the profile, or set it to %s", cfg.Profile, cfg.AuthType, m2mAuthType))
		}
		if cfg.Host == "" {
			return zb.Credentials{}, "", zb.WithExit(zb.ExitConfig, fmt.Errorf(
				"profile %s has a client ID and secret, but no host. Add host = https://<workspace-url> to it", cfg.Profile))
		}
		if u, err := url.Parse(cfg.Host); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return zb.Credentials{}, "", zb.WithExit(zb.ExitConfig, fmt.Errorf(
				"the host of profile %s is not a valid URL. Set host to https://<workspace-url>", cfg.Profile))
		}
		return zb.Credentials{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret}, "profile " + cfg.Profile, nil
	}

	// What the current configuration is, for the message.
	current := "no profile is selected"
	switch name := authTypeEnvVar(cfg); {
	case name != "":
		current = fmt.Sprintf("the environment sets %s = %s", name, cfg.AuthType)
	case cfg.Profile != "" && cfg.AuthType != "":
		current = fmt.Sprintf("profile %s uses %s", cfg.Profile, cfg.AuthType)
	case cfg.Profile != "" && cfg.ClientID != "":
		current = fmt.Sprintf("profile %s has a client ID but no client secret", cfg.Profile)
	case cfg.Profile != "" && cfg.ClientSecret != "":
		current = fmt.Sprintf("profile %s has a client secret but no client ID", cfg.Profile)
	case cfg.Profile != "":
		current = fmt.Sprintf("profile %s has no client ID and no client secret", cfg.Profile)
	case cfg.AuthType != "":
		current = "the current configuration uses " + cfg.AuthType
	}
	// An empty host would leave the example without a value, so it shows the placeholder.
	host := cfg.Host
	if host == "" {
		host = "https://<workspace-url>"
	}
	example := "  [SERVICE_PRINCIPAL]\n  host             = " + host + "\n"
	if cfg.WorkspaceID != "" {
		example += "  workspace_id     = " + cfg.WorkspaceID + "\n"
	}
	example += "  client_id        = <client-id>\n  client_secret    = <client-secret>\n" +
		"  zerobus_endpoint = https://<workspace-id>.zerobus.<region>.<cloud domain>\n"
	unsupported := fmt.Sprintf("databricks zerobus ingest supports only OAuth M2M (service principal) profiles for now, and %s. "+
		"User logins (databricks auth login) are not supported yet", current)
	configFile, err := configFilePath(ctx)
	if err != nil {
		return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf("%s. %w", unsupported, err))
	}
	return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
		"%s. Add a profile with a service principal that has USE CATALOG, USE SCHEMA, SELECT and MODIFY on the table to %s, "+
			"and pass it with --profile SERVICE_PRINCIPAL:\n\n%s\nSee %s",
		unsupported, configFile, example, m2mDocsURL))
}

// authTypeEnvVar returns the environment variable that set auth_type, or "" when
// it doesn't come from the environment.
func authTypeEnvVar(cfg *config.Config) string {
	if attr, ok := cfg.GetAuthDetails().Configuration["auth_type"]; ok && attr.Source.Type == config.SourceEnv {
		return attr.Source.Name
	}
	return ""
}

// tokenHTTPClient returns the client for the token request. It takes the profile's
// transport settings, as the SDK does for its own clients, but not the authenticated
// workspace client, so the request carries only the Basic auth header.
func tokenHTTPClient(cfg *config.Config) *http.Client {
	timeout := time.Duration(cfg.HTTPTimeoutSeconds) * time.Second
	if timeout == 0 {
		// Match the SDK default; zero would mean no timeout.
		// https://github.com/databricks/databricks-sdk-go/blob/v0.212.0/httpclient/api_client.go
		timeout = 60 * time.Second
	}
	transport := cfg.HTTPTransport
	if transport == nil {
		transport = httptransport.NewDefault(cfg.InsecureSkipVerify)
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

// profileValue returns the value of key in the current profile. The SDK config
// only knows its own keys, so the file is read again for the Zerobus key.
func profileValue(ctx context.Context, cfg *config.Config, key string) (string, error) {
	if cfg.Profile == "" {
		return "", nil
	}
	file, err := loadConfigFile(ctx, cfg.Profile)
	if err != nil {
		return "", err
	}
	return file.Section(cfg.Profile).Key(key).String(), nil
}

// loadConfigFile reads the config file that has the profile, with exit 10 when
// it doesn't exist or can't be read.
func loadConfigFile(ctx context.Context, profileName string) (*config.File, error) {
	configFile, err := configFilePath(ctx)
	if err != nil {
		return nil, zb.WithExit(zb.ExitConfig, err)
	}
	file, err := profile.FileProfilerImpl{}.Get(ctx)
	if errors.Is(err, profile.ErrNoConfiguration) {
		return nil, zb.WithExit(zb.ExitConfig, fmt.Errorf("the config file %s doesn't exist, so the profile %s can't be loaded. Create the profile, or set DATABRICKS_CONFIG_FILE to the file that has it", configFile, profileName))
	}
	if err != nil {
		log.Debugf(ctx, "reading the config file: %v", err)
		return nil, zb.WithExit(zb.ExitConfig, fmt.Errorf("the config file %s can't be read. Fix the file, or run the command with --debug to see the error", configFile))
	}
	return file, nil
}

// configFilePath is the path of the config file, with forward slashes, for messages.
// It is DATABRICKS_CONFIG_FILE when set, the file that the SDK reads. Otherwise it
// is ~/.databrickscfg, which needs a known home directory.
func configFilePath(ctx context.Context) (string, error) {
	if configFile := libenv.Get(ctx, "DATABRICKS_CONFIG_FILE"); configFile != "" {
		return filepath.ToSlash(filepath.Clean(configFile)), nil
	}
	path, err := profile.FileProfilerImpl{}.GetPath(ctx)
	if err != nil {
		return "", fmt.Errorf("cannot find the config file: %w. Set DATABRICKS_CONFIG_FILE to the config file path", err)
	}
	return filepath.ToSlash(path), nil
}

// checkEndpoint checks the zerobus_endpoint of the profile and returns the
// workspace ID it starts with. The token and the records are sent over the
// endpoint, so a plain http endpoint would send them in the clear. The endpoint
// is printed with its password redacted, as url.URL.Redacted does.
func checkEndpoint(endpoint, profileName, profileWorkspaceID string) (string, error) {
	if endpoint == "" {
		return "", fmt.Errorf("the profile %s has no zerobus_endpoint. Add `zerobus_endpoint = https://<workspace-id>.zerobus.<region>.<cloud domain>` to it. Find the workspace ID and region at %s", profileName, endpointDocsURL)
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("the zerobus_endpoint in the profile %s is not a valid URL. Set it to https://<workspace-id>.zerobus.<region>.<cloud domain>", profileName)
	}
	shown := u.Redacted()
	if !strings.EqualFold(u.Scheme, "https") {
		return "", fmt.Errorf("the Zerobus endpoint %s must start with https://. Set zerobus_endpoint in the profile %s to a valid https URL", shown, profileName)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("the Zerobus endpoint %s must have only a host and an optional port. Set zerobus_endpoint in the profile %s to https://<workspace-id>.zerobus.<region>.<cloud domain>", shown, profileName)
	}
	workspaceID, ok := zb.WorkspaceIDFromEndpoint(endpoint)
	if !ok {
		return "", fmt.Errorf("the Zerobus endpoint %s does not start with a numeric workspace ID followed by a domain. Set zerobus_endpoint in the profile %s to https://<workspace-id>.zerobus.<region>.<cloud domain>", shown, profileName)
	}
	if profileWorkspaceID != "" && workspaceID != profileWorkspaceID {
		return "", fmt.Errorf("the Zerobus endpoint %s is for workspace %s, but the profile %s is for workspace %s. Set zerobus_endpoint in the profile %s to the endpoint for its workspace", shown, workspaceID, profileName, profileWorkspaceID, profileName)
	}
	return workspaceID, nil
}

// rejectFolder runs before the format check, so a folder gets this error and
// not one about its missing extension. Other Stat errors are left to openInput.
func rejectFolder(path string) error {
	if path == "" {
		return nil
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return fmt.Errorf("the --path value %s is a folder. Folders are not supported yet. Pass one file with --path, or send the records on stdin", filepath.ToSlash(path))
	}
	return nil
}

// validateInputFormat uses the file extension to infer the format unless --format is set.
func validateInputFormat(path, format string, formatSet bool) error {
	if formatSet {
		if format != "json" {
			return fmt.Errorf("unsupported format %q. Set --format to json (the only supported value)", format)
		}
		return nil
	}
	if path == "" {
		return nil
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".jsonl", ".ndjson":
		return nil
	default:
		return fmt.Errorf("cannot infer the format of %q. Set --format to json", filepath.ToSlash(path))
	}
}

// openInput returns the records source. An empty flag value is an error, not
// a request for stdin: `--records "$VAR"` with an unset VAR would otherwise read
// stdin without the user noticing.
func openInput(cmd *cobra.Command, path, records string) (io.ReadCloser, error) {
	switch {
	case cmd.Flags().Changed("records") && records == "":
		return nil, errors.New("the --records value is empty. Pass records with --records, or omit --records to read them from stdin")
	case cmd.Flags().Changed("records"):
		return io.NopCloser(strings.NewReader(records)), nil
	case cmd.Flags().Changed("path") && path == "":
		return nil, errors.New("the --path value is empty. Pass a file path, or omit --path to read from stdin")
	case path == "":
		return io.NopCloser(cmd.InOrStdin()), nil
	}
	f, err := os.Open(path)
	if err == nil {
		return f, nil
	}
	shown := filepath.ToSlash(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("the --path file %s doesn't exist. Check the path", shown)
	case errors.Is(err, fs.ErrPermission):
		return nil, fmt.Errorf("the --path file %s can't be read: permission denied. Check the file's permissions", shown)
	}
	// The path error repeats the path, so only its cause is shown.
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	return nil, fmt.Errorf("the --path file %s can't be opened: %w. Check that the path is a readable file", shown, err)
}

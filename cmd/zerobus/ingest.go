package zerobus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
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
	envlib "github.com/databricks/cli/libs/env"
	"github.com/databricks/cli/libs/flags"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	zb "github.com/databricks/cli/libs/zerobus"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
)

const endpointDocsURL = "https://github.com/databricks/zerobus-sdk/blob/purego/v0.2.0/README.md#1-connection-urls-and-workspace-id"

const m2mDocsURL = "https://docs.databricks.com/aws/en/dev-tools/cli/authentication#oauth-machine-to-machine-m2m-authentication"

type ingestResult struct {
	Table    string `json:"table"`
	Records  int    `json:"records"`
	Bytes    int    `json:"bytes"`
	Batches  int    `json:"batches"`
	IngestMs int64  `json:"ingest_ms"`
}

const ingestTemplate = `Ingested {{.Records}} record{{if ne .Records 1}}s{{end}} ({{.Bytes}} bytes) into {{.Table}} in {{.Batches}} batch{{if ne .Batches 1}}es{{end}} in {{.IngestMs}} ms.
`

// ingestJSONError is the JSON object that --output json prints to stdout for a
// failure raised inside the command.
type ingestJSONError struct {
	ExitCode int                `json:"exit_code"`
	Message  string             `json:"message"`
	Records  *ingestJSONRecords `json:"records,omitempty"`
}

type ingestJSONErrorEnvelope struct {
	Error ingestJSONError `json:"error"`
}

// ingestJSONRecords describes the input records of a failed write. The ranges
// are 1-based and inclusive, and a range is omitted when it is empty.
type ingestJSONRecords struct {
	Written       *ingestRange `json:"written,omitempty"`
	Failed        *ingestRange `json:"failed,omitempty"`
	FailedOutcome string       `json:"failed_outcome,omitempty"`
	NotSent       *ingestRange `json:"not_sent,omitempty"`
}

// ingestRange is a 1-based, inclusive record range, rendered as [first, last].
type ingestRange struct {
	First int
	Last  int
}

func (r ingestRange) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]int{r.First, r.Last})
}

// recordsFromProgress reads the ranges from the write's progress.
func recordsFromProgress(p zb.WriteProgress) *ingestJSONRecords {
	out := &ingestJSONRecords{}
	if p.Written > 0 {
		out.Written = &ingestRange{First: 1, Last: p.Written}
	}
	if p.Failed > 0 {
		out.Failed = &ingestRange{First: p.Written + 1, Last: p.Written + p.Failed}
		out.FailedOutcome = string(p.Outcome)
	}
	if end := p.Written + p.Failed; end < p.Total {
		out.NotSent = &ingestRange{First: end + 1, Last: p.Total}
	}
	return out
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

// endpointUnreachableBatches reports a multi-batch ingest that wrote nothing
// because every failed batch could not reach the endpoint.
func endpointUnreachableBatches(err error) bool {
	batchErr, ok := errors.AsType[*zb.BatchesError](err)
	if !ok || batchErr.Written > 0 {
		return false
	}
	for _, failure := range batchErr.Failures {
		if !zb.IsEndpointUnreachable(failure.Err) {
			return false
		}
	}
	return true
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	var path, records, format inputFlagValue
	cmd.Long = `Load JSON records into a Unity Catalog table with Zerobus, with no SQL
warehouse, cluster or Volume. TABLE is the full name of the table, catalog.schema.table.

Records are read from --records, --path, or stdin, as a JSON array or as JSON
Lines (one object per line). With --path, the format is inferred from the
.json, .jsonl, or .ndjson extension, unless --format is set to json. Inline
records and stdin use json. Each record must be a JSON object; records are
sent unchanged and the server validates them against the table schema.

Records are sent with the Zerobus SDK unary client, packed into batches of up
to about 10 MB, one after another. Each batch lands completely or not at all,
so input up to 10 MB is all-or-nothing. A batch retried after a timeout can be
written twice. If a batch fails with code 15 or 17, the command tries the next
batch. It stops after any other failure. For multi-batch input, it prints one
error line per failed batch, then a summary. A rejected batch was not written.
A service failure may or may not have been written; a token failure was not sent.
Records are numbered from 1 in input order; this is not the line number.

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
  1   unexpected error or flag error
  10  configuration error: the profile has no zerobus_endpoint, or it is not
      valid (not https, no numeric workspace ID first, or for another workspace
      than the profile's workspace_id); the profile can't be loaded, is an
      account profile, or is a service principal profile with no host (and
      DATABRICKS_HOST is not set); --target or --environment is set; the command
      runs in a bundle directory without --profile; or the token storage setting
      (DATABRICKS_AUTH_STORAGE, or auth_storage in [__settings__]) is invalid
  11  the profile is not an OAuth M2M (service principal) profile, or a
      credential comes from an environment variable
  12  the service principal's client ID or secret was rejected; the command
      stops and does not send later batches
  13  the token request was denied (no grant on the table, or no such table),
      or Zerobus rejected the request for the table; the command stops and
      does not send later batches
  14  Zerobus reports that the table does not exist (rare: after a token was
      issued); the command stops and does not send later batches
  15  invalid input found before sending (parse error, unknown extension or
      --format, size or UTF-8 pre-check) stops the command with no records
      written; a batch rejected by the server for its records was not written,
      and the command tries later batches
  16  at least one batch was written and at least one failed or was not sent, or
      no batch was written and failed batches had different exit codes
  17  the service or token endpoint stayed unavailable, throttled or unreachable
      after retries; the command tries later batches, but a service failure may
      or may not have written that batch, while a token failure was not sent

Exit code 12 means no batch was confirmed written.

With --output json, errors are printed to stdout as a JSON object with the exit
code; flag and argument errors are printed as text.

Examples:

  databricks zerobus ingest main.default.events --records '{"id": 1, "name": "alice"}' -p SERVICE_PRINCIPAL
  databricks zerobus ingest main.default.events --path events.jsonl -p SERVICE_PRINCIPAL
  cat events.jsonl | databricks zerobus ingest main.default.events -p SERVICE_PRINCIPAL`
	cmd.Args = cobra.ExactArgs(1)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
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
	cmd.MarkFlagsMutuallyExclusive("path", "records")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return reportError(cmd, run(cmd, args, path.value, records.value, format.value))
	}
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
		if flag := cmd.Flag(name); flag != nil && flag.Value.String() != "" {
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("--%s is not supported: databricks zerobus ingest doesn't use bundle targets. Remove the flag", name))
		}
	}
	if !hasProfileFlag {
		// An invalid DATABRICKS_BUNDLE_ROOT is a configuration error. Name the
		// variable, so the user doesn't read it as a bundle in the directory.
		if _, diags := bundle.TryGetRoot(ctx); diags.HasError() {
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("%s. Fix %s to point to a bundle directory, or unset it", diags[0].Summary, env.RootVariable))
		}
	}
	// Other commands in a bundle directory use the bundle's workspace; refuse so
	// ingest doesn't silently use another one.
	if !hasProfileFlag && bundle.TryLoad(ctx) != nil {
		return zb.WithExit(zb.ExitConfig, errors.New("databricks zerobus ingest doesn't use a bundle's workspace. Pass the profile with --profile, even if DATABRICKS_CONFIG_PROFILE is set, or run it outside the bundle directory"))
	}
	if logdiag.HasError(ctx) {
		return root.ErrAlreadyPrinted
	}

	if rt := httptransport.FromContext(ctx); rt != nil {
		cfg.HTTPTransport = rt
	}
	envlib.ApplyIsolated(ctx, cfg)
	httptransport.RetryReads(cfg)
	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	if err != nil {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("%w. Check the profile with `databricks auth profiles`, fix it in ~/.databrickscfg, or unset conflicting DATABRICKS_* variables", err))
	}
	ctx = cmdctx.SetConfigUsed(cmdctx.SetWorkspaceClient(ctx, w), cfg)
	cmd.SetContext(ctx)
	return nil
}

// reportError gives err the exit code that the zerobus package chose, so the
// process exits with it. With --output json, an error raised inside the command
// is printed to stdout as a JSON object with the exit code, and root prints no
// text; the flag and argument errors that cobra raises before this point stay
// text. In text output err is returned as before.
func reportError(cmd *cobra.Command, err error) error {
	if err == nil || errors.Is(err, root.ErrAlreadyPrinted) {
		return err
	}
	exit := 1
	if e, ok := errors.AsType[*zb.ExitError](err); ok {
		exit = e.Code
	}
	if root.OutputType(cmd) != flags.OutputJSON {
		return withExitStatus(err)
	}
	object := ingestJSONError{ExitCode: exit, Message: err.Error()}
	if w, ok := errors.AsType[*zb.WriteError](err); ok {
		object.Records = recordsFromProgress(w.Progress)
	}
	if rerr := cmdio.Render(cmd.Context(), ingestJSONErrorEnvelope{Error: object}); rerr != nil {
		return rerr
	}
	return errors.Join(root.ErrAlreadyPrinted, &root.ExitStatusError{Status: exit, Err: err})
}

// withExitStatus gives err the exit code that the zerobus package chose, so the
// process exits with it.
func withExitStatus(err error) error {
	if exit, ok := errors.AsType[*zb.ExitError](err); ok {
		return &root.ExitStatusError{Status: exit.Code, Err: err}
	}
	return err
}

func run(cmd *cobra.Command, args []string, path, records, format string) error {
	ctx := cmd.Context()
	w := cmdctx.WorkspaceClient(ctx)
	table := args[0]
	if err := zb.ValidateTable(table); err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
	}

	creds, credentialsSource, err := profileCredentials(w)
	if err != nil {
		return err
	}

	endpoint := profileValue(ctx, w.Config, "zerobus_endpoint")
	profile := w.Config.Profile
	if endpoint == "" {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the profile %s has no zerobus_endpoint. Add `zerobus_endpoint = https://<workspace-id>.zerobus.<region>.<cloud domain>` to it. Find the workspace ID and region at %s", profile, endpointDocsURL))
	}
	// The token and the records are sent over the endpoint, so a plain http endpoint
	// would send the table-scoped token and the records in the clear.
	u, err := url.Parse(endpoint)
	if err != nil {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s is not a valid URL: %w. Set zerobus_endpoint in the profile %s to a valid https URL", endpoint, err, profile))
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s must start with https://. Set zerobus_endpoint in the profile %s to a valid https URL", endpoint, profile))
	}
	workspaceID, ok := zb.WorkspaceIDFromEndpoint(endpoint)
	if !ok {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s does not start with a numeric workspace ID. Set zerobus_endpoint in the profile %s to https://<workspace-id>.zerobus.<region>.<cloud domain>", endpoint, profile))
	}
	if w.Config.WorkspaceID != "" && workspaceID != w.Config.WorkspaceID {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s is for workspace %s, but the profile %s is for workspace %s. Set zerobus_endpoint in the profile %s to the endpoint for its workspace", endpoint, workspaceID, profile, w.Config.WorkspaceID, profile))
	}

	if err := validateInputFormat(path, format, cmd.Flags().Changed("format")); err != nil {
		return zb.WithExit(zb.ExitInvalidInput, err)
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
		return zb.WithExit(zb.ExitInvalidInput, errors.New("no records to ingest"))
	}

	// ResolveStorageMode rejects an invalid setting (exit 10). A ResolveStore
	// failure below is a cache failure, so the command continues.
	if _, err := storage.ResolveStorageMode(ctx, ""); err != nil {
		return zb.WithExit(zb.ExitConfig, err)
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
	batches, err := ingestUnary(ctx, endpoint, w.Config.Host, tokens, rows, w.Config.InsecureSkipVerify, func(message string) {
		logdiag.LogDiag(ctx, diag.Errorf("%s", message)[0])
	})
	// A *zb.BatchesError does not unwrap to its causes, so it gets the hint only
	// when no batch was written and every failed batch was unreachable.
	if zb.IsEndpointUnreachable(err) || endpointUnreachableBatches(err) {
		return zb.WithHint(err, fmt.Sprintf("Check zerobus_endpoint in the profile %s. %s", profile, zb.EndpointFormatHint()))
	}
	if err != nil {
		return err
	}

	// The records are already written, so say so: a user who reads only "failed"
	// would re-run the command and duplicate them. Exit 1 is kept, since the
	// failure is not an input or server error.
	err = cmdio.RenderWithTemplate(ctx, ingestResult{
		Table:    table,
		Records:  len(rows),
		Bytes:    zb.JSONArrayLen(rows),
		Batches:  batches,
		IngestMs: time.Since(start).Milliseconds(),
	}, "", ingestTemplate)
	if err != nil {
		return fmt.Errorf("the records were written to %s, but printing the result failed: %w", table, err)
	}
	return nil
}

// profileCredentials returns the service principal of the current OAuth M2M
// profile, and where it came from. It refuses an account-level profile or a
// profile with no host (exit 10), credentials set in environment variables (exit
// 11), and any other kind of profile, such as a user login from
// `databricks auth login` (exit 11): Zerobus needs a token scoped to the table,
// and only the client-credentials grant can issue one today.
func profileCredentials(w *databricks.WorkspaceClient) (zb.Credentials, string, error) {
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
		if cfg.Host == "" {
			return zb.Credentials{}, "", zb.WithExit(zb.ExitConfig, fmt.Errorf(
				"profile %s has a client ID and secret, but no host. Add host = https://<workspace-url> to %s", cfg.Profile, cfg.Profile))
		}
		return zb.Credentials{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret}, "profile " + cfg.Profile, nil
	}

	name := "the current configuration"
	if cfg.Profile != "" {
		name = "profile " + cfg.Profile
	}
	authType := cfg.AuthType
	if authType == "" {
		authType = "an unknown auth type"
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
	return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
		"databricks zerobus ingest supports only OAuth M2M (service principal) profiles for now, and %s uses %s. "+
			"User logins (databricks auth login) are not supported yet. "+
			"Add a profile with a service principal that has USE CATALOG, USE SCHEMA, SELECT and MODIFY on the table to ~/.databrickscfg, "+
			"and pass it with --profile SERVICE_PRINCIPAL:\n\n%s\nSee %s",
		name, authType, example, m2mDocsURL))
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
func profileValue(ctx context.Context, cfg *config.Config, key string) string {
	if cfg.Profile == "" {
		return ""
	}
	file, err := config.LoadFile(cfg.ConfigFile)
	if err != nil {
		log.Debugf(ctx, "reading %s: %v", cfg.ConfigFile, err)
		return ""
	}
	return file.Section(cfg.Profile).Key(key).String()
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
	default:
		return os.Open(path)
	}
}

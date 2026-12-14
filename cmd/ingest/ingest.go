package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/databricks/cli/bundle"
	"github.com/databricks/cli/cmd/root"
	"github.com/databricks/cli/libs/auth"
	"github.com/databricks/cli/libs/cmdctx"
	"github.com/databricks/cli/libs/cmdio"
	"github.com/databricks/cli/libs/databrickscfg"
	"github.com/databricks/cli/libs/databrickscfg/profile"
	"github.com/databricks/cli/libs/httptransport"
	"github.com/databricks/cli/libs/log"
	"github.com/databricks/cli/libs/logdiag"
	zb "github.com/databricks/cli/libs/zerobus"
	"github.com/databricks/databricks-sdk-go"
	"github.com/databricks/databricks-sdk-go/config"
	"github.com/spf13/cobra"
)

const m2mDocsURL = "https://docs.databricks.com/aws/en/dev-tools/cli/authentication#oauth-machine-to-machine-m2m-authentication"

type ingestResult struct {
	Table             string `json:"table"`
	Records           int    `json:"records"`
	Bytes             int    `json:"bytes"`
	Batches           int    `json:"batches"`
	CredentialsSource string `json:"credentials_source"`
	Endpoint          string `json:"endpoint"`
	EndpointSource    string `json:"endpoint_source"`
	IngestMs          int64  `json:"ingest_ms"`
}

const ingestTemplate = `Ingested {{.Records}} records ({{.Bytes}} bytes) into {{.Table}} in {{.Batches}} unary batch(es) in {{.IngestMs}} ms (credentials: {{.CredentialsSource}}).
Endpoint: {{.Endpoint}} ({{.EndpointSource}}).
`

// GroupID is the root help group the ingest command is listed in.
const GroupID = "ingestion"

// ingestUnary is a variable so tests can replace the write to Zerobus.
var ingestUnary = zb.IngestUnary

// resolveEndpoint is a variable so tests can replace the endpoint lookups.
var resolveEndpoint = zb.ResolveEndpoint

// Spec declares the ingest command.
var Spec = root.CommandSpec{
	Use:     "ingest TABLE",
	Short:   "Load JSON records or a file into a Unity Catalog table, with no SQL warehouse",
	GroupID: GroupID,
	Build:   buildCommand,
}

func buildCommand(ctx context.Context, cmd *cobra.Command) {
	var file, jsonInput, endpoint, workspaceID, region, cloud string
	cmd.Long = `Load JSON records into a Unity Catalog table with Zerobus, with no SQL
warehouse, cluster or Volume. TABLE is the full name of the table, catalog.schema.table.

Records are read from --json, --file, or stdin, as a JSON array or as JSON
Lines (one object per line). Each record must be a JSON object; records are
sent unchanged and the server validates them against the table schema.

Records are sent with the Zerobus SDK unary client, packed into batches of up
to about 10 MB, one after another. Each batch lands completely or not at all, so
input up to 10 MB is all-or-nothing. A batch that is retried after a timeout can be
written twice. If a batch fails, the command stops and reports which records were
written, which batch failed, and which records were not sent.

This command supports only OAuth machine-to-machine (M2M) profiles for now:
a profile in ~/.databrickscfg with the client ID and secret of a service
principal. User logins (databricks auth login) are not supported yet.
The client ID and secret are not read from environment variables; DATABRICKS_HOST
behaves as in other commands.
The service principal needs USE CATALOG, USE SCHEMA, SELECT and MODIFY on the table.

  [SERVICE_PRINCIPAL]
  host             = https://<workspace-url>
  client_id        = <client-id>
  client_secret    = <client-secret>

  databricks ingest main.default.events --file events.jsonl --profile SERVICE_PRINCIPAL

The Zerobus endpoint is https://<workspace-id>.zerobus.<region>.<cloud domain>.
Pass it with --endpoint or the profile key zerobus_endpoint. --endpoint cannot
be combined with --workspace-id, --region or --cloud. Without an endpoint, the
CLI builds it from --workspace-id or the profile key workspace_id (or looks up
the workspace ID), --region or the profile key zerobus_region (or the
metastore), and --cloud or the profile key zerobus_cloud (or the workspace's
public config or the metastore). The flags --workspace-id, --region and --cloud
override a zerobus_endpoint in the profile. The profile keys workspace_id,
zerobus_region and zerobus_cloud do not.

If all three parts are set by flags or profile keys, the CLI does not look up
the workspace ID or the cloud, or query the metastore. The workspace ID and
metastore lookups need the service principal to have workspace access; without
it, set workspace_id, zerobus_region and zerobus_cloud in the profile. Building
works for public-cloud workspaces only: with private networking or in a
non-public cloud such as GovCloud, pass --endpoint.

Exit codes:

  0   all records written
  1   unexpected error
  10  configuration error: the endpoint is invalid or can't be built;
      --endpoint and --workspace-id, --region or --cloud are both set; a
      workspace ID is empty, not numeric or differs from the profile; the cloud
      is empty or invalid; the region is empty or invalid; the workspace host is
      not in a public Databricks cloud; the profile is an account profile or has
      no host; --target or --environment is set; the command runs in a bundle
      directory without --profile; or the profile can't be loaded
  11  the profile is not an OAuth M2M (service principal) profile, or the
      credentials are set in environment variables
  12  the service principal's client ID or secret was rejected
  13  the service principal may not write to the table, or the table doesn't exist
  14  the table doesn't exist (reported by Zerobus after the token was issued)
  15  invalid input, or the server rejected a record; nothing from the failed batch was written
  16  partially written: earlier batches were written, the failed batch was not written or
      may or may not have been written, and the rest were not sent
  17  the service, the token endpoint, or a workspace lookup stayed unavailable,
      throttled or unreachable after retries

Examples:

  databricks ingest main.default.events --json '{"id": 1, "name": "alice"}' -p SERVICE_PRINCIPAL
  databricks ingest main.default.events --file events.jsonl -p SERVICE_PRINCIPAL
  cat events.jsonl | databricks ingest main.default.events -p SERVICE_PRINCIPAL`
	cmd.Args = cobra.ExactArgs(1)
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		return withExitStatus(resolveClient(cmd))
	}
	cmd.Flags().StringVar(&file, "file", "", "Read records from this file (- for stdin)")
	cmd.Flags().StringVar(&jsonInput, "json", "", "Records as an inline JSON object, array, or JSON Lines")
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "Zerobus endpoint, e.g. https://<workspace-id>.zerobus.<region>.<cloud domain> (profile key "+zb.ProfileKeyEndpoint+"); built from endpoint parts if not set")
	cmd.Flags().StringVar(&workspaceID, "workspace-id", "", "Numeric workspace ID used to build the Zerobus endpoint (profile key "+zb.ProfileKeyWorkspaceID+")")
	cmd.Flags().StringVar(&region, "region", "", "Cloud region of the workspace, e.g. us-west-2, used to build the Zerobus endpoint (profile key "+zb.ProfileKeyRegion+")")
	cmd.Flags().StringVar(&cloud, "cloud", "", "Workspace cloud: aws, azure or gcp, used to build the Zerobus endpoint (profile key "+zb.ProfileKeyCloud+")")
	cmd.MarkFlagsMutuallyExclusive("file", "json")

	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return withExitStatus(run(cmd, args, file, jsonInput, endpoint, workspaceID, region, cloud))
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
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("--%s is not supported: databricks ingest doesn't use bundle targets. Remove the flag", name))
		}
	}
	// Without --profile, the bundle's workspace would replace the profile, so refuse
	// to run in a bundle. With --profile, the bundle is not loaded at all.
	if !hasProfileFlag && bundle.TryLoad(ctx) != nil {
		return zb.WithExit(zb.ExitConfig, errors.New("databricks ingest doesn't use a bundle's workspace. Pass the profile with --profile, or run it outside the bundle directory"))
	}
	if logdiag.HasError(ctx) {
		return root.ErrAlreadyPrinted
	}

	w, err := databricks.NewWorkspaceClient((*databricks.Config)(cfg))
	if err != nil {
		return zb.WithExit(zb.ExitConfig, err)
	}
	// The command accepts only M2M, so pick it when the profile has no auth_type.
	// With an explicit auth type the SDK keeps the typed token error, which run
	// maps to exit 12 or 17; the default chain would hide it behind a plain
	// ErrCannotConfigureDefault. Authentication is lazy (the SDK's
	// authenticateIfNeeded), so this takes effect before the first request.
	if cfg.AuthType == "" && cfg.ClientID != "" && cfg.ClientSecret != "" {
		cfg.AuthType = "oauth-m2m"
	}
	ctx = cmdctx.SetConfigUsed(cmdctx.SetWorkspaceClient(ctx, w), cfg)
	cmd.SetContext(ctx)
	return nil
}

// withExitStatus gives err the exit code that the zerobus package chose, so the
// process exits with it.
func withExitStatus(err error) error {
	if exit, ok := errors.AsType[*zb.ExitError](err); ok {
		return &root.ExitStatusError{Status: exit.Code, Err: err}
	}
	return err
}

func run(cmd *cobra.Command, args []string, file, jsonInput, endpoint, workspaceID, region, cloud string) error {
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

	// An empty value is refused, as openInput refuses an empty --json: an unset
	// variable in a flag would otherwise hide the value the user meant to pass.
	if cmd.Flags().Changed("endpoint") && endpoint == "" {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the %s value is empty. Pass the Zerobus endpoint with %s, or omit %s to build it", zb.FlagEndpoint, zb.FlagEndpoint, zb.FlagEndpoint))
	}
	if cmd.Flags().Changed("workspace-id") && workspaceID == "" {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the %s value is empty. Pass a numeric workspace ID with %s, or omit %s to use the profile or look it up", zb.FlagWorkspaceID, zb.FlagWorkspaceID, zb.FlagWorkspaceID))
	}
	if cmd.Flags().Changed("region") && region == "" {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the %s value is empty. Pass a region such as us-west-2 with %s, or omit %s to read the region from the profile or the workspace", zb.FlagRegion, zb.FlagRegion, zb.FlagRegion))
	}
	if cmd.Flags().Changed("cloud") && cloud == "" {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the %s value is empty. Pass aws, azure or gcp with %s, or omit %s to read the cloud from the profile or the workspace", zb.FlagCloud, zb.FlagCloud, zb.FlagCloud))
	}
	// Checked here, not with MarkFlagsMutuallyExclusive: cobra's error exits 1, not 10.
	if endpoint != "" {
		for _, part := range []struct {
			flag  string
			value string
		}{
			{flag: zb.FlagWorkspaceID, value: workspaceID},
			{flag: zb.FlagRegion, value: region},
			{flag: zb.FlagCloud, value: cloud},
		} {
			if part.value != "" {
				return zb.WithExit(zb.ExitConfig, fmt.Errorf("pass either %s (the full Zerobus endpoint) or %s (the CLI builds the endpoint from it), not both", zb.FlagEndpoint, part.flag))
			}
		}
	}

	parts := endpointSettings(ctx, w.Config, endpoint, workspaceID, region, cloud)
	if parts.endpoint == "" {
		if parts.workspaceID != "" && !zb.ValidWorkspaceID(parts.workspaceID) {
			return zb.WithExit(zb.ExitConfig, zb.InvalidWorkspaceIDError(parts.workspaceID, parts.workspaceIDSource))
		}
		if parts.workspaceIDSource == zb.FlagWorkspaceID && w.Config.WorkspaceID != "" && parts.workspaceID != w.Config.WorkspaceID {
			return zb.WithExit(zb.ExitConfig, mismatchedWorkspaceIDError(ctx, w.Config, parts.workspaceID))
		}
		if parts.region != "" && !zb.ValidRegion(parts.region) {
			return zb.WithExit(zb.ExitConfig, fmt.Errorf("the region %q (from %s) is not a cloud region name such as us-west-2 (AWS), westeurope (Azure) or us-east1 (GCP). Fix the region, or pass the full endpoint with %s, or set %s in the profile", parts.region, parts.regionSource, zb.FlagEndpoint, zb.ProfileKeyEndpoint))
		}
		if parts.cloud != "" && !zb.ValidCloud(parts.cloud) {
			return zb.WithExit(zb.ExitConfig, zb.InvalidCloudError(parts.cloud, parts.cloudSource))
		}
	}
	// The public well-known lookup and the token mint send raw requests to the
	// workspace host, so they share one client with the profile's transport settings.
	hc := rawHTTPClient(w.Config)
	var built zb.BuiltEndpoint
	endpoint, endpointSource := parts.endpoint, parts.endpointSource
	if endpoint == "" {
		built, err = resolveEndpoint(ctx, w, hc, zb.BuiltEndpoint{
			WorkspaceID:       parts.workspaceID,
			WorkspaceIDSource: parts.workspaceIDSource,
			Region:            parts.region,
			RegionSource:      parts.regionSource,
			Cloud:             parts.cloud,
			CloudSource:       parts.cloudSource,
		})
		if err != nil {
			return err
		}
		endpoint = built.Endpoint
		endpointSource = fmt.Sprintf("built, workspace ID from %s, cloud from %s, region from %s", built.WorkspaceIDSource, built.CloudSource, built.RegionSource)
	}
	// The token and the records are sent over the endpoint, so a plain http endpoint
	// would send the table-scoped token and the records in the clear.
	u, err := url.Parse(endpoint)
	if err != nil {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s (from %s) is not a valid URL: %w. Pass an https endpoint with %s, or set %s in the profile", endpoint, endpointSource, err, zb.FlagEndpoint, zb.ProfileKeyEndpoint))
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s (from %s) must start with https://. Pass an https endpoint with %s, or set %s in the profile", endpoint, endpointSource, zb.FlagEndpoint, zb.ProfileKeyEndpoint))
	}
	endpointWorkspaceID, err := zb.WorkspaceIDFromEndpoint(endpoint)
	if err != nil {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s (from %s) doesn't start with a workspace ID. Pass a full https://<workspace-id>.zerobus.<region>.<cloud domain> endpoint with %s, or set %s in the profile", endpoint, endpointSource, zb.FlagEndpoint, zb.ProfileKeyEndpoint))
	}
	if w.Config.WorkspaceID != "" && endpointWorkspaceID != w.Config.WorkspaceID {
		return zb.WithExit(zb.ExitConfig, fmt.Errorf("the Zerobus endpoint %s (from %s) is for workspace %s, but the profile is for workspace %s. Use the endpoint of the profile's workspace, or the profile of the endpoint's workspace", endpoint, endpointSource, endpointWorkspaceID, w.Config.WorkspaceID))
	}

	in, err := openInput(cmd, file, jsonInput)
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

	start := time.Now()
	tokens := &zb.TokenSource{Host: w.Config.Host, WorkspaceID: endpointWorkspaceID, Table: table, Creds: creds, Source: credentialsSource, HTTPClient: hc}
	batches, err := ingestUnary(ctx, endpoint, w.Config.Host, tokens, rows)
	// A token request that could not reach the token endpoint gets no endpoint hint:
	// the failing host is the workspace's token endpoint, not the Zerobus endpoint.
	if _, isTokenErr := errors.AsType[*zb.TokenError](err); err != nil && !isTokenErr && zb.IsUnavailable(err) {
		if built.Endpoint != "" {
			return zb.WithHint(err, zb.BuiltEndpointHint(built))
		}
		return zb.WithHint(err, fmt.Sprintf("Check the Zerobus endpoint %s (from %s). %s", endpoint, endpointSource, zb.EndpointFormatHint()))
	}
	if err != nil {
		return err
	}

	// The records are already written, so say so: a user who reads only "failed"
	// would re-run the command and duplicate them. Exit 1 is kept, since the
	// failure is not an input or server error.
	err = cmdio.RenderWithTemplate(ctx, ingestResult{
		Table:             table,
		Records:           len(rows),
		Bytes:             zb.JSONArrayLen(rows),
		Batches:           batches,
		CredentialsSource: credentialsSource,
		Endpoint:          endpoint,
		EndpointSource:    endpointSource,
		IngestMs:          time.Since(start).Milliseconds(),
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
	// Same test as root's account-only check: an account profile has no workspace ID.
	if cfg.Profile != "" && cfg.AccountID != "" && (cfg.WorkspaceID == "" || cfg.WorkspaceID == profile.WorkspaceIDNone) {
		return zb.Credentials{}, "", zb.WithExit(zb.ExitConfig, fmt.Errorf(
			"profile %s has no workspace_id set (account-only); this command requires a workspace. "+
				"Edit the profile to set workspace_id to a real ID, or pass --profile with a workspace-scoped profile", cfg.Profile))
	}
	if cfg.ClientID != "" && cfg.ClientSecret != "" {
		// Credentials from the environment are refused: the command reads the
		// service principal from the profile, so a stray variable can't pick it.
		details := cfg.GetAuthDetails().Configuration
		var fromEnv []string
		for _, name := range []string{"client_id", "client_secret"} {
			if attr, ok := details[name]; ok && attr.Source.Type == config.SourceEnv {
				fromEnv = append(fromEnv, attr.Source.String())
			}
		}
		if len(fromEnv) > 0 {
			return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
				"databricks ingest reads the service principal from a profile, but the environment sets %s. "+
					"Unset the variables, and pass the profile with --profile", strings.Join(fromEnv, ", ")))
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
	example += "  client_id        = <client-id>\n  client_secret    = <client-secret>\n"
	return zb.Credentials{}, "", zb.WithExit(zb.ExitNoCredentials, fmt.Errorf(
		"databricks ingest supports only OAuth M2M (service principal) profiles for now, and %s uses %s. "+
			"User logins (databricks auth login) are not supported yet. "+
			"Add a profile with a service principal that has USE CATALOG, USE SCHEMA, SELECT and MODIFY on the table to ~/.databrickscfg, "+
			"and pass it with --profile SERVICE_PRINCIPAL:\n\n%s\nSee %s",
		name, authType, example, m2mDocsURL))
}

// rawHTTPClient returns the client for requests sent without the workspace's
// authentication: the public well-known lookup and the token request. It takes
// the profile's transport settings, as the SDK does for its own clients, but not
// the authenticated workspace client, so these requests carry no bearer token.
func rawHTTPClient(cfg *config.Config) *http.Client {
	timeout := time.Duration(cfg.HTTPTimeoutSeconds) * time.Second
	if timeout == 0 {
		// Unset in the config, so the SDK default applies: defaultHTTPTimeout in
		// databricks-sdk-go httpclient/api_client.go. Zero would mean no timeout.
		timeout = 60 * time.Second
	}
	transport := cfg.HTTPTransport
	if transport == nil {
		transport = httptransport.NewDefault(cfg.InsecureSkipVerify)
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}

// endpointParts holds the endpoint, or the parts to build it from, with their
// sources.
type endpointParts struct {
	endpoint          string
	endpointSource    string
	workspaceID       string
	workspaceIDSource string
	region            string
	regionSource      string
	cloud             string
	cloudSource       string
}

// endpointSettings returns endpoint parts with their sources. A part flag wins
// over the profile and takes precedence over a profile endpoint, as --region did.
func endpointSettings(ctx context.Context, cfg *config.Config, endpoint, workspaceID, region, cloud string) endpointParts {
	if endpoint != "" {
		return endpointParts{endpoint: endpoint, endpointSource: zb.FlagEndpoint}
	}
	if workspaceID == "" && region == "" && cloud == "" {
		if v := profileValue(ctx, cfg, zb.ProfileKeyEndpoint); v != "" {
			return endpointParts{endpoint: v, endpointSource: zb.ProfileKeySource(zb.ProfileKeyEndpoint)}
		}
	}

	parts := endpointParts{}
	if workspaceID != "" {
		parts.workspaceID, parts.workspaceIDSource = workspaceID, zb.FlagWorkspaceID
	} else if cfg.WorkspaceID != "" {
		parts.workspaceID, parts.workspaceIDSource = cfg.WorkspaceID, configWorkspaceIDSource(ctx, cfg)
	}
	if region != "" {
		parts.region, parts.regionSource = region, zb.FlagRegion
	} else if v := profileValue(ctx, cfg, zb.ProfileKeyRegion); v != "" {
		parts.region, parts.regionSource = v, zb.ProfileKeySource(zb.ProfileKeyRegion)
	}
	if cloud != "" {
		parts.cloud, parts.cloudSource = cloud, zb.FlagCloud
	} else if v := profileValue(ctx, cfg, zb.ProfileKeyCloud); v != "" {
		parts.cloud, parts.cloudSource = v, zb.ProfileKeySource(zb.ProfileKeyCloud)
	}
	return parts
}

// configWorkspaceIDSource names where cfg.WorkspaceID came from. The SDK also
// sets it from the host metadata or from DATABRICKS_WORKSPACE_ID, so only the
// profile file shows whether the profile gave it.
func configWorkspaceIDSource(ctx context.Context, cfg *config.Config) string {
	if profileValue(ctx, cfg, zb.ProfileKeyWorkspaceID) == cfg.WorkspaceID {
		return zb.ProfileKeySource(zb.ProfileKeyWorkspaceID)
	}
	return zb.WorkspaceIDFromConfig
}

// mismatchedWorkspaceIDError is the exit 10 error for a --workspace-id that
// differs from the workspace ID of the configuration.
func mismatchedWorkspaceIDError(ctx context.Context, cfg *config.Config, flagID string) error {
	return fmt.Errorf("the workspace ID %s from %s does not match the workspace ID %s from %s. Remove %s, or use a profile for workspace %s", flagID, zb.FlagWorkspaceID, cfg.WorkspaceID, configWorkspaceIDSource(ctx, cfg), zb.FlagWorkspaceID, flagID)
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

// openInput returns the records source. An empty flag value is an error, not
// a request for stdin: `--json "$VAR"` with an unset VAR would otherwise read
// stdin without the user noticing.
func openInput(cmd *cobra.Command, file, jsonInput string) (io.ReadCloser, error) {
	switch {
	case cmd.Flags().Changed("json") && jsonInput == "":
		return nil, errors.New("the --json value is empty. Pass records with --json, or omit --json to read them from stdin")
	case cmd.Flags().Changed("json"):
		return io.NopCloser(strings.NewReader(jsonInput)), nil
	case cmd.Flags().Changed("file") && file == "":
		return nil, errors.New("the --file value is empty. Pass a file path, - for stdin, or omit --file to read from stdin")
	case file == "" || file == "-":
		return io.NopCloser(cmd.InOrStdin()), nil
	default:
		return os.Open(file)
	}
}
